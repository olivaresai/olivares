// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// VerifiedCache remembers, in process memory only, the releases a full check found
// installed, so a read that asks which program a tool runs (the AI tools status, the
// resolve rule, a launch) does not re-hash the installed release every time
// (EU-CB07 on 09b: about 1.0 s for Claude Code and 0.5 s for Codex per read). Root,
// 2026-10-02:
//   - the key is the receipt's digest and the identity (device, inode, size, mtime,
//     ctime, mode) of every entry under the release directory — the executable, the
//     retained manifest, signature and key, every payload member — so a replaced file,
//     an in-place write or an added or removed entry changes it and the release is
//     fully checked again (hash and, for Claude, the pinned-key manifest) before use;
//   - a result is kept only when every entry last changed (its ctime) more than the
//     timestamp granularity before the check began (racyMargin): a later write inside
//     the same tick of the coarse clock that stamps files would leave every field of
//     the key as it was, so a release changed that recently is checked in full again
//     at its next read and kept once it has aged (git's "racy timestamp" rule);
//   - the identity shows a later write only where that write is sure to stamp another
//     change time; where it is not, a kept result fails closed (the release is checked
//     in full again), as the next three bullets say;
//   - a kept result (a verdict, or an executable's digest) lives at most verdictMaxAge,
//     on the monotonic clock: a write(2) that stalls mid-copy is stamped when it starts,
//     and a store through a shared memory mapping may not move the change time at all, so
//     bytes can land after the check under the change time the key holds; nothing can see
//     that, and this bounds how long such a result is used;
//   - a kept result is dropped when the wall clock stepped back since its check began
//     (the wall clock's elapsed time behind the monotonic clock's by more than
//     racyMargin): a later write could then be stamped with a change time the key holds;
//   - nothing is kept for a release on a filesystem whose change times the local kernel
//     does not stamp (localChangeTimes: FUSE, 9p and virtiofs, network filesystems, vfat,
//     where user space can set them), nor for one whose entries span more than one
//     filesystem;
//   - nothing is written to disk; an engine restart starts empty;
//   - an install, an update and a sign-in clear that tool's entries;
//   - only an installed result is kept as a verdict: a damaged or unverified release
//     is checked again at every read, and a refusal stays a refusal (the last bullet
//     says what else is kept);
//   - an entry holds only for the verification posture that established it (for
//     Claude Code, the signature verifier and the pinned key): the host observer's
//     unavailable verifier never reads the installing engine's verdict (SR-FH-CACHE-01);
//   - a symbolic link in the release counts with what it points at: a link to a
//     file adds that file's identity, and a link to a directory makes the release
//     uncacheable, because a check reads through it and the walk would not;
//   - what is kept for a release that is not installed is only the digest of its
//     executable, under the same identity but for every posture (it is a fact about
//     the bytes, not a verdict): the verdict (damaged, unverified) is decided again
//     at every read, but an executable that has not changed is not read again. The
//     host observer's Claude Code release is always unverified to it, so without
//     this every observation hashed the whole executable.
//
// An engine built without a cache (EngineOptions.Verified nil) checks every read,
// as before. Off Linux the identity is not read and nothing is cached.
type VerifiedCache struct {
	mu sync.Mutex
	m  map[string]*verifiedRelease // release directory → what was verified
	// clock reads the wall clock and a monotonic reading together (systemClock); a test
	// stands in for it.
	clock func() (wall time.Time, mono time.Duration)
	// localFS reports whether the release directory rel under root is on a filesystem
	// whose change times the local kernel stamps; a test stands in for it.
	localFS func(root *os.Root, rel string) bool
}

// verdictMaxAge is the longest a kept result (a verdict, or an executable's digest) is used
// before the release is checked in full again: the bound on a write the identity cannot show
// (VerifiedCache). It costs one full check of each release every five minutes of reads.
const verdictMaxAge = 5 * time.Minute

// fresh reports whether a result whose check began at keptWall on the wall clock and keptMono
// on the monotonic one may still be used: younger than verdictMaxAge, and with no step of
// the wall clock back since (its elapsed time is not behind the monotonic clock's by more
// than racyMargin; a step forward is safe, as a later write is then stamped later still).
func (c *VerifiedCache) fresh(keptWall time.Time, keptMono time.Duration) bool {
	wall, mono := c.clock()
	age := mono - keptMono
	return age <= verdictMaxAge && wall.Sub(keptWall) >= age-racyMargin
}

// processStart anchors systemClock's monotonic reading.
var processStart = time.Now()

// systemClock is the wall clock with no monotonic reading, and the time since the process
// started on the monotonic clock, which no step of the wall clock moves.
func systemClock() (time.Time, time.Duration) {
	now := time.Now()
	return now.Round(0), now.Sub(processStart)
}

type verifiedRelease struct {
	driver string
	admit  chan struct{}
	key    string
	in     Installed
	// keptWall and keptMono are the clock (VerifiedCache.clock) when the check that kept
	// in began.
	keptWall time.Time
	keptMono time.Duration
	// digestKey is the release identity under which exe was read; digestWall and
	// digestMono are the clock when that check began.
	digestKey  string
	exe        exeDigest
	digestWall time.Time
	digestMono time.Duration
}

// exeDigest is the sha256 and size of a release's executable as one read found them.
// set is false until a read has filled it.
type exeDigest struct {
	sum  string
	size int64
	set  bool
}

// read returns the digest d holds, or reads the executable and keeps its digest in d.
// A nil d reads every time.
func (d *exeDigest) read(root *os.Root, rel string) (string, int64, error) {
	if d != nil && d.set {
		return d.sum, d.size, nil
	}
	sum, size, err := fileSHA256Root(root, rel)
	if err == nil && d != nil {
		d.sum, d.size, d.set = sum, size, true
	}
	return sum, size, err
}

// NewVerifiedCache returns an empty cache; the composition makes one per process.
func NewVerifiedCache() *VerifiedCache {
	return &VerifiedCache{m: map[string]*verifiedRelease{}, clock: systemClock, localFS: localChangeTimes}
}

// Forget drops every entry of driver.
func (c *VerifiedCache) Forget(driver string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for dir, v := range c.m {
		if v.driver == driver {
			delete(c.m, dir)
		}
	}
}

func (c *VerifiedCache) entry(dir, driver string) *verifiedRelease {
	c.mu.Lock()
	defer c.mu.Unlock()
	v := c.m[dir]
	if v == nil {
		v = &verifiedRelease{driver: driver, admit: make(chan struct{}, 1)}
		c.m[dir] = v
	}
	return v
}

// ForgetVerified drops the cached verification of driver's releases (a sign-in
// changed what the tool uses). A no-op for an engine without a cache.
func (e *Engine) ForgetVerified(driver string) { e.verified.Forget(driver) }

// racyMargin is how long after an entry's last change (its ctime) a release may be kept.
// Linux stamps a file with the coarse realtime clock, which advances once per scheduler
// tick (10 ms at HZ=100, the coarsest common setting) and may lag the real clock by up
// to one tick; filesystems that keep sub-second times are at least that fine (exFAT
// 10 ms, NTFS and SMB 100 ns, ext4, XFS, Btrfs and tmpfs 1 ns). Once an entry's ctime is
// older than the check's start by more than tick, lag and granularity together (30 ms),
// a later write(2) stamps it with another ctime (VerifiedCache lists the exceptions and
// what covers them). 100 ms is more than three times that,
// and costs only one more full check of a release read within 100 ms of being written.
//
// racyMarginCoarseCtime is the margin for a ctime with no sub-second part: it may come
// from a filesystem that keeps whole seconds (ext4 with 128-byte inodes, ext3, HFS+) or
// two (FAT), where a later write within the same second, or two, keeps the same ctime.
// It covers two seconds plus the tick.
const (
	racyMargin            = 100 * time.Millisecond
	racyMarginCoarseCtime = 3 * time.Second
)

// keepableAfter is the moment after which a write(2) to a file whose ctime is changed
// stamps it with another ctime, on a filesystem whose ctime the local kernel stamps,
// while the wall clock does not step back, and for a write whose copy does not outlast
// the margin (VerifiedCache lists what covers each of those).
func keepableAfter(changed time.Time) time.Time {
	if changed.Nanosecond() == 0 {
		return changed.Add(racyMarginCoarseCtime)
	}
	return changed.Add(racyMargin)
}

// KeepableAfter is the moment after which a read may keep the release in releaseDir:
// its newest entry's change plus the racy margin (racyMargin). ok is false where nothing
// is kept (off Linux) or the release cannot be read. A test that counts a kept release
// waits for this moment, because a ctime cannot be set back.
func KeepableAfter(releaseDir string) (time.Time, bool) {
	root, err := os.OpenRoot(filepath.Dir(releaseDir))
	if err != nil {
		return time.Time{}, false
	}
	defer func() { _ = root.Close() }()
	_, keepable, ok := releaseIdentity(root, filepath.Base(releaseDir))
	return keepable, ok
}

// inspectReleaseCached is inspectRelease behind the cache. The release's identity is
// read before the full check and again after it: a result is kept only when nothing
// changed while it was being checked, and nothing had changed within racyMargin of the
// moment the check began (a write in the same timestamp tick would not show).
func (e *Engine) inspectReleaseCached(ctx context.Context, root *os.Root, rel, abs, driver string) Installed {
	if e.verified == nil {
		return e.inspectRelease(ctx, root, rel, abs, driver, nil)
	}
	// Share the first full check as well as later hits. Forget removes this
	// entry, so an in-flight check cannot restore an invalidated verdict.
	v := e.verified.entry(abs, driver)
	select {
	case v.admit <- struct{}{}:
		defer func() { <-v.admit }()
	case <-ctx.Done():
		return Installed{Driver: driver, ReleaseDir: abs, State: StateUnverified, Reason: ctx.Err().Error()}
	}
	// The verdict holds for the posture that made it; the executable's digest is a fact
	// about its bytes and holds for whoever asks. started is read before the identity,
	// from the realtime clock the kernel stamps files with (not the engine's clock), so
	// every stat below happens after it: when keepable is before started, a write after
	// any of those stats, during the check or later, stamps a ctime the key does not hold.
	started := time.Now()
	wall, mono := e.verified.clock()
	identity, keepable, ok := releaseIdentity(root, rel)
	ok = ok && e.verified.localFS(root, rel)
	key := e.verificationPosture(driver) + "\x00" + identity
	if ok && v.key == key {
		if e.verified.fresh(v.keptWall, v.keptMono) {
			return v.in
		}
		v.key = "" // too old, or the clock stepped back: checked in full below
	}
	// Only the v1 check (Claude Code) fills or reads the digest; v2 receipts check their
	// payload members themselves.
	var digest *exeDigest
	if ok {
		digest = &exeDigest{}
		if v.digestKey == identity && e.verified.fresh(v.digestWall, v.digestMono) {
			*digest = v.exe
		}
	}
	in := e.inspectRelease(ctx, root, rel, abs, driver, digest)
	settled := ok && started.After(keepable)
	if settled && (in.State == StateInstalled || digest.set) {
		if after, _, still := releaseIdentity(root, rel); still && after == identity {
			if in.State == StateInstalled {
				v.key, v.in, v.keptWall, v.keptMono = key, in, wall, mono
			}
			if digest.set {
				v.digestKey, v.exe, v.digestWall, v.digestMono = identity, *digest, wall, mono
			}
		}
	}
	return in
}

// verificationPosture names what this engine's full check of driver trusts: for
// a signed release (Claude Code), its signature verifier and pinned key; for the
// release archives, nothing beyond the receipt's official checksum (empty).
func (e *Engine) verificationPosture(driver string) string {
	p, err := e.v1Provider(driver)
	if err != nil {
		return ""
	}
	if v, ok := p.(interface{ verificationPosture() string }); ok {
		return v.verificationPosture()
	}
	return "v1 provider without a named posture"
}

// releaseIdentity is the digest of the release's receipt and every entry's identity
// under the release directory; a symbolic link also carries the identity of the file
// it points at. keepable is the latest keepableAfter of every ctime it read (each
// entry's, and each link target's). ok is false when any of it cannot be read, a link
// points at a directory, or an entry or a link's target is on another filesystem than the
// release directory, whose filesystem alone is judged (localChangeTimes): the release is
// then checked in full and not cached.
func releaseIdentity(root *os.Root, rel string) (identity string, keepable time.Time, ok bool) {
	receipt, err := readSmallFile(root, filepath.Join(rel, ReceiptFile), MaxReceiptBytes)
	if err != nil {
		return "", time.Time{}, false
	}
	note := func(changed time.Time) {
		if k := keepableAfter(changed); k.After(keepable) {
			keepable = k
		}
	}
	sum := sha256.Sum256(receipt)
	lines := []string{"receipt " + hex.EncodeToString(sum[:])}
	var home uint64 // the release directory's device, the first entry walked
	first := true
	sameFS := func(dev uint64) bool {
		if first {
			home, first = dev, false
		}
		return dev == home
	}
	walkErr := fs.WalkDir(root.FS(), rel, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := root.Lstat(path)
		if err != nil {
			return err
		}
		id, dev, changed, ok := fileIdentity(fi)
		if !ok {
			return fmt.Errorf("no identity for %s", path)
		}
		if !sameFS(dev) {
			return fmt.Errorf("%s is on another filesystem than the release", path)
		}
		note(changed)
		if fi.Mode()&fs.ModeSymlink != 0 {
			target, err := root.Stat(path)
			if err != nil || !target.Mode().IsRegular() {
				return fmt.Errorf("%s does not point at a regular file", path)
			}
			tid, tdev, tchanged, ok := fileIdentity(target)
			if !ok {
				return fmt.Errorf("no identity for the target of %s", path)
			}
			if !sameFS(tdev) {
				return fmt.Errorf("the target of %s is on another filesystem than the release", path)
			}
			note(tchanged)
			id += " -> " + tid
		}
		lines = append(lines, path+" "+id)
		return nil
	})
	if walkErr != nil {
		return "", time.Time{}, false
	}
	sort.Strings(lines)
	digest := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(digest[:]), keepable, true
}

// fileHashes counts the files hashed by fileSHA256Root and hashReader (tests).
var fileHashes atomic.Int64
