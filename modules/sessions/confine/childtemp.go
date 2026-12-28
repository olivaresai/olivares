// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// childTempRoot is the directory under which the engine makes each confined child's private TMPDIR. The composition root
// sets it once, to <data>/tool-tmp; unset (a test, a bare library use) ChildTempDir and PersonTempDir use a dedicated
// per-process 0700 subdirectory of os.TempDir() so privateTemp's tmpfs cover on filepath.Dir(TMPDIR) never hides sibling
// files in os.TempDir() while still hiding every other session's temp directory.
var childTempRoot atomic.Pointer[string]

var defaultChildRoots = struct {
	sync.Mutex
	byBase map[string]string
}{byBase: map[string]string{}}

// UseChildTempRoot sets the root of confined children's temporary directories, for the whole process. The release it
// returns puts back the root it replaced, unless a later call has set another one since: an engine that ends leaves no
// root in its data directory for the process's later children, and an engine started after it keeps its own.
func UseChildTempRoot(root string) (release func()) {
	mine := &root
	before := childTempRoot.Swap(mine)
	return func() { childTempRoot.CompareAndSwap(mine, before) }
}

func childRoot() string {
	if p := childTempRoot.Load(); p != nil {
		return *p
	}
	return ""
}

// made are the temporary directories this process made and has not removed: a sweep of their root
// leaves them alone, because their children may still run. Its lock is held while a directory is
// made, so no sweep meets one whose name is not here yet.
var made = struct {
	sync.Mutex
	dirs map[string]bool
}{dirs: map[string]bool{}}

func madeHere(dir string) bool {
	made.Lock()
	defer made.Unlock()
	return made.dirs[dir]
}

// makeChildTemp makes a directory (newChildTemp) and keeps its name in made.
func makeChildTemp(prefix string) (string, error) {
	made.Lock()
	defer made.Unlock()
	dir, err := newChildTemp(prefix)
	if err == nil {
		made.dirs[filepath.Clean(dir)] = true
	}
	return dir, err
}

// newChildTemp creates a 0700 directory with prefix under the explicit childTempRoot when
// configured, or under a dedicated 0700 subdirectory created under os.TempDir() via
// os.MkdirTemp when unset. Holding defaultChildRoots.Lock across both parent lookup/creation
// and child creation keeps a concurrent RemoveChildTemp from removing an empty unset-root
// parent while a new child directory is being created inside it.
func newChildTemp(prefix string) (string, error) {
	if root := childRoot(); root != "" {
		if err := os.MkdirAll(root, 0o700); err != nil {
			return "", err
		}
		return os.MkdirTemp(root, prefix)
	}
	base := os.TempDir()
	defaultChildRoots.Lock()
	defer defaultChildRoots.Unlock()
	if dir := defaultChildRoots.byBase[base]; dir != "" {
		if info, err := os.Lstat(dir); err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
			return os.MkdirTemp(dir, prefix)
		}
		delete(defaultChildRoots.byBase, base)
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(base, "olv-tmp-")
	if err != nil {
		return "", err
	}
	child, err := os.MkdirTemp(dir, prefix)
	if err != nil {
		_ = os.Remove(dir)
		return "", err
	}
	defaultChildRoots.byBase[base] = dir
	return child, nil
}

// ChildTempDir makes one confined child's private temporary directory (0700, s-*) under the child temporary root. The
// caller grants it to the child and removes it when the child has exited.
func ChildTempDir() (string, error) {
	return makeChildTemp("s-")
}

// persons are the temporary directories of the people whose confined children run in this engine
// (PersonTempDir), by person, with how many of the person's children hold each.
var persons = struct {
	sync.Mutex
	dirs map[string]*personTemp
}{dirs: map[string]*personTemp{}}

type personTemp struct {
	dir  string
	held int
}

// PersonTempDir is the temporary directory every confined child of one person shares on a server
// of two or more people, and release, which a child calls once it has exited. The first of the
// person's children in this engine makes it under the child temporary root, as ChildTempDir makes a
// child's (0700, the engine's user, the label the root's files get: olivares_tmp_t on the Server),
// named p-<n> as a child's is s-<n>; the last release removes it with what it holds. The name is
// short on purpose: the person's tools make their sockets in it (tmux: tmux-<uid>/default), and a
// Unix socket's whole path is at most 107 bytes on Linux. p-<32 hex digits>-<n> left a root of 48
// bytes no room for tmux's socket. person is the engine's name for the person (LaunchSpec.Person): the directory is
// found by it in this engine's memory only, so another person, the same OS user though every child
// runs as, is never given it, and another engine on the same root makes its own.
func PersonTempDir(person string) (dir string, release func(), err error) {
	if person == "" {
		return "", nil, errors.New("confine: a person's temporary directory needs the person")
	}
	persons.Lock()
	defer persons.Unlock()
	p := persons.dirs[person]
	if p == nil {
		made, err := makeChildTemp("p-")
		if err != nil {
			return "", nil, err
		}
		p = &personTemp{dir: made}
		persons.dirs[person] = p
	}
	p.held++
	var once sync.Once
	return p.dir, func() { once.Do(func() { releasePersonTemp(person, p) }) }, nil
}

// releasePersonTemp is one child's release of the person's directory p: the last one removes it.
// A child of the person that starts meanwhile makes a new one.
func releasePersonTemp(person string, p *personTemp) {
	persons.Lock()
	p.held--
	last := p.held == 0
	if last && persons.dirs[person] == p {
		delete(persons.dirs, person)
	}
	persons.Unlock()
	if last {
		RemoveChildTemp(p.dir)
	}
}

// personCacheKept is how long a person's cache directory stays after its last use.
const personCacheKept = 30 * 24 * time.Hour

// PersonCacheDir is the directory (0700) where the commands of one person's confined children keep
// what their package managers downloaded. It lies under the child temporary root for the label the
// root's files get, which commands may write (olivares_tmp_t on the Server), and unlike a
// PersonTempDir it outlives the person's children and the engine: the start-up sweep removes it once
// no child used it for personCacheKept. Its name, c-<32 hex digits>, is a digest of person, whom
// nothing on the disk names.
func PersonCacheDir(person string) (string, error) {
	root := childRoot()
	if person == "" || root == "" {
		return "", errors.New("confine: a person's cache directory needs the person and a child temporary root")
	}
	digest := sha256.Sum256([]byte(person))
	dir := filepath.Join(root, "c-"+hex.EncodeToString(digest[:16]))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	now := time.Now()
	return dir, os.Chtimes(dir, now, now)
}

// RemoveChildTemp removes a confined child's temporary directory once the child has exited. A failure is logged: the
// folder then waits for the next start-up sweep.
func RemoveChildTemp(dir string) {
	if err := removeChildTemp(dir); err != nil {
		slog.Warn("sessions: a confined child's temporary directory was not removed; the next start-up sweep removes it", "dir", dir, "err", err)
		return
	}
	pruneDefaultChildRoot(dir)
}

// pruneDefaultChildRoot removes the dedicated unset-root parent directory (olv-tmp-*) once its last
// child or person temporary directory has been removed, so a refused launch or completed test leaves
// no empty subdirectory behind in os.TempDir(). Non-recursive os.Remove leaves the parent intact
// whenever any concurrent session or person temporary directory still lives under it.
func pruneDefaultChildRoot(dir string) {
	if dir == "" {
		return
	}
	parent := filepath.Dir(filepath.Clean(dir))
	if !strings.HasPrefix(filepath.Base(parent), "olv-tmp-") {
		return
	}
	defaultChildRoots.Lock()
	defer defaultChildRoots.Unlock()
	for base, root := range defaultChildRoots.byBase {
		if filepath.Clean(root) == parent {
			if os.Remove(parent) == nil {
				delete(defaultChildRoots.byBase, base)
			}
			return
		}
	}
	if childRoot() == "" {
		_ = os.Remove(parent)
	}
}

// removeChildTemp removes dir, also when the child left folders there without the owner's write permission (Go's module
// cache is read-only): it gives each folder back to the owner, never through a symbolic link, and removes the tree.
func removeChildTemp(dir string) error {
	defer func() {
		made.Lock()
		defer made.Unlock()
		delete(made.dirs, filepath.Clean(dir))
	}()
	if os.RemoveAll(dir) == nil {
		return nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	_ = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			if info, ierr := d.Info(); ierr == nil {
				_ = root.Chmod(p, info.Mode().Perm()|0o700)
			}
		}
		return nil // remove what can be removed; RemoveAll reports the rest
	})
	return os.RemoveAll(dir)
}

// ErrChildTempHeld is the sweep's answer when another engine holds the child temporary root: it serves on the same data
// folder, its sessions' temporary folders are live, and nothing was removed.
var ErrChildTempHeld = errors.New("another engine holds the child temporary root; nothing was swept")

// held keeps, for the life of this process, the lock of each child temporary root this engine holds. The kernel drops
// it when the process ends, however it ends. waiting marks a root whose lock another engine still holds and this one
// waits for.
var held = struct {
	sync.Mutex
	locks   map[string]*os.File
	waiting map[string]bool
}{locks: map[string]*os.File{}, waiting: map[string]bool{}}

// holdChildTemp takes the root's lock (<root>.lock, beside the root) without waiting, once per process. When another
// engine holds it (a --reuse-port hand-over: this engine serves beside the previous one), it answers ErrChildTempHeld
// and keeps waiting for the lock in the background on the same file, so this engine holds the root as soon as the
// previous one exits and a later engine's sweep removes nothing of its sessions. It never sweeps then: its own
// sessions' folders are live, and what the previous engine left waits for the next cold start.
func holdChildTemp(root string) error {
	held.Lock()
	defer held.Unlock()
	if held.locks[root] != nil {
		return nil
	}
	if held.waiting[root] {
		return ErrChildTempHeld
	}
	if err := os.MkdirAll(filepath.Dir(root), 0o700); err != nil {
		return err
	}
	f, err := lockChildTemp(root + ".lock")
	if errors.Is(err, ErrChildTempHeld) && f != nil {
		held.waiting[root] = true
		go func() {
			werr := waitChildTemp(f)
			held.Lock()
			defer held.Unlock()
			delete(held.waiting, root)
			if werr != nil {
				_ = f.Close() // a later sweep tries again
				return
			}
			held.locks[root] = f
		}()
	}
	if err != nil {
		return err
	}
	held.locks[root] = f
	return nil
}

// SweepChildTemp removes the child temporary directories a previous engine left in the child temporary root: their
// children are gone. It removes only what ChildTempDir and PersonTempDir make there, direct s-<decimal> and
// p-<decimal> folders (and an engine's of 2026-11-16, p-<32 hex digits>-<decimal>) that are no link, and what
// PersonCacheDir makes once nobody used it for personCacheKept; it leaves anything else in place and logs it. It first
// holds the root for this engine, so a second engine on the same data folder (started by hand, about to fail on the busy port, or a --reuse-port hand-over serving beside the previous
// engine) removes nothing and gets ErrChildTempHeld; a serving one then holds the root once the previous engine exits.
func SweepChildTemp() error {
	root := childRoot()
	if root == "" {
		return nil
	}
	if err := holdChildTemp(root); err != nil {
		return err
	}
	return SweepRoot(root)
}

// SweepRoot is SweepChildTemp for a root its caller holds (TryHoldRoot), or whose storage keeps no locks.
func SweepRoot(root string) error {
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	resolved, rerr := filepath.EvalSymlinks(root)
	if rerr != nil {
		resolved = root
	}
	slog.Info("sessions: sweeping the confined children's temporary directories a previous engine left", "root", resolved)
	var errs []error
	for _, e := range entries {
		if e.IsDir() && personCacheName(e.Name()) {
			if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > personCacheKept {
				errs = append(errs, removeChildTemp(filepath.Join(root, e.Name())))
			}
			continue
		}
		if !e.IsDir() || !childTempName(e.Name()) { // ReadDir's type is the entry's own, so a link is no directory
			slog.Warn("sessions: the start-up sweep left an entry that is no child temporary directory", "root", resolved, "entry", e.Name())
			continue
		}
		if dir := filepath.Join(root, e.Name()); !madeHere(dir) {
			errs = append(errs, removeChildTemp(dir))
		}
	}
	return errors.Join(errs...)
}

// ErrNoChildTempRoot is HoldChildTemp's answer when this process names no child temporary
// root (a test, a bare library use): there is no lock another engine would hold, so nothing
// that engine may still use can be proved idle, and nothing is swept.
var ErrNoChildTempRoot = errors.New("this engine names no child temporary root; nothing was swept")

// HoldChildTemp holds the child temporary root for this engine, as SweepChildTemp does: the
// lock is <root>.lock, taken once per process and held for its life. Every engine that has
// written under its data directory, 0.9 included, holds it while it serves, so
// ErrChildTempHeld means another engine serves on the same data folder and its sessions'
// files there are live.
func HoldChildTemp() error {
	root := childRoot()
	if root == "" {
		return ErrNoChildTempRoot
	}
	return holdChildTemp(root)
}

// childTempName reports a name ChildTempDir gives ("s-" and os.MkdirTemp's decimal suffix) or
// PersonTempDir gives ("p-" and that suffix), and the name an engine from 2026-11-16 gave a
// person's directory ("p-", 32 hex digits, "-" and the suffix), which the start-up sweep still
// removes.
func childTempName(name string) bool {
	decimal := func(digits string) bool {
		_, err := strconv.ParseUint(digits, 10, 32)
		return err == nil
	}
	if rest, ok := strings.CutPrefix(name, "p-"); ok {
		digest, digits, legacy := strings.Cut(rest, "-")
		if !legacy {
			return decimal(rest)
		}
		return decimal(digits) && nameDigest(digest)
	}
	digits, ok := strings.CutPrefix(name, "s-")
	return ok && decimal(digits)
}

// personCacheName reports a name PersonCacheDir gives.
func personCacheName(name string) bool {
	digest, ok := strings.CutPrefix(name, "c-")
	return ok && nameDigest(digest)
}

// nameDigest reports the 32 lowercase hex digits a person's directory is named with.
func nameDigest(digest string) bool {
	_, err := hex.DecodeString(digest)
	return err == nil && len(digest) == 32 && strings.ToLower(digest) == digest
}
