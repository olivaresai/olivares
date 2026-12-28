// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

// THE SNAPSHOT OF A SESSION'S FOLDER. The engine reads the folder itself, through the
// root it holds since the folder was judged: it lists the directories, reads each file and
// each link, and hands git the bytes. No git process stands in the folder or is given a path
// of it, so nothing git does on its own (it goes to its work tree by the path the kernel
// reports for it, a name) can read what the folder's name leads to by then. This is the same
// on every host: it needs no confinement, and the snapshot's git is given none. Only where
// SELinux keeps a link's text from the engine does another program read it (held_links.go).
//
// Git still decides one thing, which paths the folder's .gitignore files leave out, and it
// decides it on a copy of those files alone: the engine mirrors each .gitignore, and the
// directories around them, under the run's checkpoint directory, and asks `git check-ignore`
// there about names. Git reads names and patterns, never a file of the folder.
//
// A snapshot holds what `git add --all` held: every regular file and link the ignore rules
// do not leave out, a file an earlier snapshot of the session holds even when a rule names
// it since, the executable bit, and the place of a nested repository with the commit it is
// at (its contents are its own). Empty folders are not kept. A path that went away while the
// folder was read, or is no longer a file or a folder of it, is left out; a file or a folder
// the engine cannot read for any other reason ends the snapshot and none is kept, as
// `git add` kept none: a tree without it would say the turn deleted it.
//
// A large file is never copied: git is told the length the opened file has and is sent that
// many bytes, a piece at a time, and the snapshot's deadline is asked between pieces.
//
// A MESSAGE'S SNAPSHOT THAT GOES ON AFTER THE MESSAGE (a delayed checkpoint, run_checkpoints.go)
// reads a folder the tool may already be changing. Nothing it reads after the message went on
// is kept unless it is known to be as it was at that moment: a directory listed then is
// stat'ed before and after the listing, a file or link read then is stat'ed after the read,
// and each must be the one the walk saw, unchanged, with its last change (ctime, which no
// write and no utimes can leave behind) before the message's moment by more than
// checkpointRacyWindow, the reach of a coarse or rounded change time. A path that went away
// after the message is not known either. The first that fails ends the snapshot
// (errFolderMovedOn): the turn's checkpoint is then failed, never a tree of a later folder.
// What was read while the message waited is kept as any snapshot keeps it. So a message's
// snapshot reads the files it must read latest change first (readRecentFirst): those a late
// read could not keep are read while the message may still wait. The order changes no
// judgment.
//
// EVERY READ OF THE FOLDER A DELAYED SNAPSHOT MAKES, and what covers it once the message went
// on. "Judged" is: stat'ed after the read, through the handle the read used, with the stamp
// named (ctime, device, inode) and a last change older than the message by the window. Any
// miss ends the snapshot (errFolderMovedOn) and the turn is failed. A read with no line here
// is a bug.
//  1. walk: Stat "." of a held directory, before its listing: the baseline of 2 and 3.
//  2. walk: the listing (directoryNames). Judged: Stat "." after it, equal to 1.
//  3. walk: Lstat of each name in the held directory. A name gone fails (wentAway). What each
//     name is (a file, a directory, a link, or none of them, which is left out): judged by
//     Stat "." after all of them, equal to 1.
//  4. ignoreOracle.enter: the .gitignore, read through the held directory. Judged: its Lstat
//     after the read, equal to its stamp in 3.
//  5. nestedRepository: Lstat of <dir>/.git, and the read of a .git file, of .git/HEAD, of a
//     ref and of packed-refs, through the held directory. Judged, for either answer
//     (sameRepositoryAnswer): <dir> equal to its stamp in 3; <dir>/.git and <dir>/.git/HEAD
//     where they are; a read error other than absence fails. A .git that is a link makes
//     <dir> no repository whatever it leads to: only the link's own stamp is judged, and
//     nothing is read through it. A HEAD that is a link was read through it
//     (headLinkAsFound): Readlink, then its Lstat equal to the stamp judged; then each part
//     of the path it names under .git is Lstat'ed, never followed, and judged; a part not
//     there under a judged directory was not there at the message. A HEAD link that leads
//     out of .git or to another link fails: what it leads to would be read through a link
//     no stamp covers. So does a target that is not already clean or has a ".." part: the
//     read follows a linked part before it applies "..", so the parts judged by the
//     target's letters would not be the parts read. Only the commit of a submodule whose
//     .git file names a directory outside the held one is read by name from the root: it
//     changes the commit recorded, never which files the tree holds (limit below).
//  6. walk: OpenRoot of a child directory (it follows a link that stays in the folder).
//     Judged: device and inode equal to its stamp in 3; a stamp that cannot be read ends the
//     snapshot. The directory is then read only as 1 to 3.
//  7. walk: a file kept from the cache without a read. Judged: its stamp in 3.
//  8. blob, a file: opened by path, read, fstat'ed. Judged: the walk's stamp before the read
//     and between the pieces of a large file, and the opened file's fstat after the read,
//     equal to the walk's stamp. Gone, or no longer a regular file, fails (wentAway).
//  9. blob, a link: Readlink by path, then Lstat by path. Judged: the walk's stamp before,
//     the Lstat equal to it after. Gone fails (wentAway). Limit below. Where SELinux confines
//     the engine, readlink reads it with the other links of its directory (linkText); each is
//     judged the same way, after that read.
//  10. holdRunFolder (run_checkpoints.go) opens and judges the folder's root before the
//     snapshot waits for the repository. A hold that lands after the message went on
//     fails the turn (errHeldLate): it never vouches for the folder, since a directory
//     above the root swapped since leaves the root and its files unchanged. A hold made
//     before the message is the folder the message found; the root is then read only as
//     1 to 3.
// Nothing else of the folder is read: the ignore rules are asked of git on a mirror of the
// .gitignore files, and the cache, the turn index and the repository are the engine's own.
//
// ponytail: the commit a nested repository is at is read as it is. A change time is
// trusted to be this host's clock, on the same base as the message's moment: a network
// file system whose server clock runs behind by more than the window, or a wall clock
// stepped back by more than the window after the message, could pass a later change as
// older. A write through a shared memory mapping to a page already dirty may not move the
// change time until it is written back. A link is read, then checked, by its path, so a
// parent replaced and put back between the two is not seen (a file is safe: the opened file
// itself is checked). A rewind never writes inside a nested repository.
// Upgrade trigger: a delayed checkpoint on a network file system, or on a host whose clock
// is stepped.

const (
	checkpointIgnoreDir = "ignore"        // the mirror of the folder's directories and .gitignore files
	checkpointCacheFile = "snapshot.json" // what the last snapshot read, so unchanged files are not read again
	checkpointSnapRef   = "refs/olivares/snapshot"
	// checkpointNestedRepo stands for a nested repository whose commit the engine does not
	// read (a linked work tree, a branch kept packed): the snapshot records that it is there.
	checkpointNestedRepo = "0000000000000000000000000000000000005552"
	// checkpointIgnoreFileMax is the most of one .gitignore that is mirrored.
	checkpointIgnoreFileMax = 1 << 20
	// checkpointPackedRefsMax is the most that is read of a nested repository's packed-refs.
	checkpointPackedRefsMax = 1 << 20
	// checkpointHoldUnder: a file smaller than this is read whole before it is handed to
	// git, so its length is what was read whatever a writer does meanwhile. A larger one is
	// sent as it is read (blob).
	checkpointHoldUnder = 4 << 20
	// checkpointPiece is how much of a large file is read between two looks at the deadline.
	checkpointPiece = 1 << 20
	// checkpointRacyWindow: a file written this close to the moment it was read is read
	// again next time, as git does for an entry as young as its index.
	checkpointRacyWindow = 2 * time.Second
	// checkpointSeedLimit is how much is read of an index kept by a release that had no
	// cache file, to know which files that release's snapshots held.
	checkpointSeedLimit = 32 << 20
)

// errFolderMovedOn ends a message's snapshot that read, after the message went on, a part of
// the folder not known to be as the message found it.
var errFolderMovedOn = errors.New("the folder changed after the message went on, before its snapshot read it")

// snapshotWatch is what a message's snapshot is told: the moment the message went on
// without it (wentOn, unix nanoseconds; 0 while the message waits for it), and, for a test,
// a step to make slow: "hold" before the folder is held (run_checkpoints.go), "list" between
// a directory's listing and the stat of its names (name, its path), "dir" before a directory
// of the folder (name, its path) is judged, "read" between the walk and the read of the
// files, "file" before the read of one file (name, its path).
type snapshotWatch struct {
	wentOn *atomic.Int64
	step   func(stage, name string)
}

// at runs the test's slow step, if any.
func (w *snapshotWatch) at(stage, name string) {
	if w != nil && w.step != nil {
		w.step(stage, name)
	}
}

// snapshotEntry is one path of a snapshot: its mode and object in the tree, and what the
// file looked like when it was read, to know later that it did not change.
type snapshotEntry struct {
	Mode   string `json:"mode"`
	OID    string `json:"oid"`
	Size   int64  `json:"size,omitempty"`
	MTime  int64  `json:"mtime,omitempty"`
	Change string `json:"change,omitempty"`
	Seen   int64  `json:"seen,omitempty"`
}

// snapshotIgnoreRule records when a directory's .gitignore was last read and judged, so a
// later snapshot with identical ignore rules does not fork git check-ignore on unchanged paths.
type snapshotIgnoreRule struct {
	Change string `json:"change,omitempty"`
	Seen   int64  `json:"seen,omitempty"`
}

// snapshotCache is the last snapshot of a session's folder: its tree and its paths.
type snapshotCache struct {
	Tree         string                        `json:"tree,omitempty"`
	Entries      map[string]snapshotEntry      `json:"entries"`
	Ignores      map[string]snapshotIgnoreRule `json:"ignores,omitempty"`
	KeptDirs     map[string]bool               `json:"kept_dirs,omitempty"`
	IgnoredDirs  map[string]bool               `json:"ignored_dirs,omitempty"`
	IgnoredFiles map[string]bool               `json:"ignored_files,omitempty"`
}

func snapshotCacheEqual(a, b snapshotCache) bool {
	return a.Tree == b.Tree &&
		maps.Equal(a.Entries, b.Entries) &&
		maps.Equal(a.Ignores, b.Ignores) &&
		maps.Equal(a.KeptDirs, b.KeptDirs) &&
		maps.Equal(a.IgnoredDirs, b.IgnoredDirs) &&
		maps.Equal(a.IgnoredFiles, b.IgnoredFiles)
}

// checkpointIgnoreOracleStarts counts git check-ignore subprocesses started by snapshot walks,
// so unit tests can prove unchanged turns avoid unnecessary subprocess forks.
var checkpointIgnoreOracleStarts atomic.Int64

// hasDefaultExclude reports whether repo/info/exclude holds only checkpointDefaultExclude.
func hasDefaultExclude(repo string) bool {
	raw, err := os.ReadFile(filepath.Join(repo, "info", "exclude"))
	return err == nil && string(raw) == checkpointDefaultExclude()
}

// ignoreRuleNotRacy reports whether a .gitignore change stamp is older than seen by more than
// checkpointRacyWindow, matching file()'s racy-cache guard.
func ignoreRuleNotRacy(stamp string, seen int64) bool {
	if stamp == "" || seen <= 0 {
		return false
	}
	changed, ok := stampChangeTime(stamp)
	return ok && time.Duration(seen-changed.UnixNano()) > checkpointRacyWindow
}

// checkpointSnapshot records the held folder as a tree in repo, the run's checkpoint
// repository, and returns the tree's id. remember keeps what was read for the session's
// next snapshot and uses what the last one kept; a snapshot of another folder taken in the
// same repository (a fork's new worktree) passes false. The caller holds the run's
// checkpoint lock.
func checkpointSnapshot(ctx context.Context, repo string, folder *resolvedWorkspace, remember bool) (string, error) {
	return watchedSnapshot(ctx, repo, folder, remember, nil)
}

// watchedSnapshot is checkpointSnapshot for a message, whose snapshot may go on after the
// message went on (watch); nil for any other snapshot.
func watchedSnapshot(ctx context.Context, repo string, folder *resolvedWorkspace, remember bool, watch *snapshotWatch) (string, error) {
	if folder == nil || folder.root == nil {
		return "", errors.New("the session's folder is not held")
	}
	ctx, cancel := context.WithTimeout(ctx, worktreeGitTimeout)
	defer cancel()
	dir := filepath.Dir(repo)
	last := snapshotCache{}
	if remember {
		last = readSnapshotCache(ctx, dir, repo)
	}
	tree, now, err := snapshotFolder(ctx, dir, repo, folder.root, last, watch)
	if err != nil && (last.Tree != "" || len(last.Entries) > 0) && ctx.Err() == nil && !errors.Is(err, errFolderMovedOn) {
		// What the last snapshot kept may name an object the repository no longer has:
		// read the whole folder again.
		tree, now, err = snapshotFolder(ctx, dir, repo, folder.root, snapshotCache{}, watch)
	}
	if err != nil {
		return "", err
	}
	if remember && !snapshotCacheEqual(last, now) {
		writeSnapshotCache(dir, now)
	}
	return tree, nil
}

// mirrorFrame is an open directory on the current walk stack, kept so a lazy ignoreOracle can
// mirror its directories and .gitignore only if git check-ignore is actually needed below it.
type mirrorFrame struct {
	dir        string
	at         *os.Root
	dirs       map[string]bool
	rules      bool
	rulesStamp string
	entered    bool
}

// folderSnapshot reads one folder for one snapshot.
type folderSnapshot struct {
	dir, repo      string
	root           *os.Root
	defaultExclude bool
	ignores        *ignoreOracle
	mirrorStack    []mirrorFrame
	last           snapshotCache
	// lastDirs are the directories that hold a path of the last snapshot.
	lastDirs     map[string]bool
	entries      map[string]snapshotEntry
	ignoresNow   map[string]snapshotIgnoreRule
	keptDirs     map[string]bool
	ignoredDirs  map[string]bool
	ignoredFiles map[string]bool
	order        []string
	// read are the paths whose content must be handed to git.
	read []string
	// links are the texts of the links read apart from the engine, by path, and linksIn the
	// names of those still to read, by directory (linkText).
	links   map[string]string
	linksIn map[string][]string
	// nameLimit, when set, ends the walk once the names kept add up to it (snapshotNames).
	nameLimit, nameBytes int
	// watch is set for a message's snapshot.
	watch *snapshotWatch
}

func snapshotFolder(ctx context.Context, dir, repo string, root *os.Root, last snapshotCache, watch *snapshotWatch) (string, snapshotCache, error) {
	ctx = checkpointGit(ctx, repo)
	s := &folderSnapshot{
		dir:            dir,
		repo:           repo,
		root:           root,
		defaultExclude: hasDefaultExclude(repo),
		last:           last,
		lastDirs:       map[string]bool{},
		entries:        map[string]snapshotEntry{},
		ignoresNow:     map[string]snapshotIgnoreRule{},
		keptDirs:       map[string]bool{},
		ignoredDirs:    map[string]bool{},
		ignoredFiles:   map[string]bool{},
		watch:          watch,
	}
	defer func() { s.ignores.stop() }()
	for name := range last.Entries {
		for d := path.Dir(name); d != "." && !s.lastDirs[d]; d = path.Dir(d) {
			s.lastDirs[d] = true
		}
	}
	if err := s.walk(ctx, root, ".", false, false, last.Tree != ""); err != nil {
		return "", snapshotCache{}, err
	}
	s.ignores.stop()
	if watch != nil {
		s.readRecentFirst()
	}
	watch.at("read", "")
	tree := last.Tree
	if len(s.read) > 0 || tree == "" || !s.sameAsLast() {
		var err error
		if tree, err = s.write(ctx, dir, repo); err != nil {
			return "", snapshotCache{}, err
		}
	}
	// A ref keeps the tree out of any prune.
	if _, err := os.Stat(filepath.Join(repo, "refs", "trees", tree)); err != nil {
		if _, err := gitOK(ctx, repo, "--git-dir="+repo, "update-ref", "refs/trees/"+tree, tree); err != nil {
			return "", snapshotCache{}, err
		}
	}
	cache := snapshotCache{Tree: tree, Entries: s.entries}
	if len(s.ignoresNow) > 0 {
		cache.Ignores = s.ignoresNow
	}
	if len(s.keptDirs) > 0 {
		cache.KeptDirs = s.keptDirs
	}
	if len(s.ignoredDirs) > 0 {
		cache.IgnoredDirs = s.ignoredDirs
	}
	if len(s.ignoredFiles) > 0 {
		cache.IgnoredFiles = s.ignoredFiles
	}
	return tree, cache, nil
}

// snapshotNames lists the paths a first snapshot of the held folder would hold, in the
// order they are found, and reads no file's content: the listing of a folder by its ignore
// rules, for a caller that only needs the names. dir is a directory of the engine's own
// and repo a repository in it, as for a snapshot. The listing stops once the names add up
// to limit bytes, and capped says so.
func snapshotNames(ctx context.Context, dir, repo string, root *os.Root, limit int) (names []string, capped bool, err error) {
	s := &folderSnapshot{
		dir:            dir,
		repo:           repo,
		root:           root,
		defaultExclude: hasDefaultExclude(repo),
		lastDirs:       map[string]bool{},
		entries:        map[string]snapshotEntry{},
		nameLimit:      limit,
	}
	defer func() { s.ignores.stop() }()
	if err := s.walk(ctx, root, ".", false, false, false); err != nil && !errors.Is(err, errNamesFull) {
		return nil, false, err
	}
	return s.order, s.nameBytes >= limit, nil
}

// ensureIgnoreOracle lazily starts git check-ignore and mirrors every ancestor directory on
// the current walk stack that has not yet been entered.
func (s *folderSnapshot) ensureIgnoreOracle(ctx context.Context) error {
	if s.ignores == nil {
		o, err := startIgnoreOracle(ctx, s.dir, s.repo)
		if err != nil {
			return err
		}
		checkpointIgnoreOracleStarts.Add(1)
		s.ignores = o
	}
	for i := range s.mirrorStack {
		frame := &s.mirrorStack[i]
		if frame.entered {
			continue
		}
		if err := s.ignores.enter(frame.dir, frame.at, frame.dirs, frame.rules); err != nil {
			return err
		}
		if frame.rules && s.wentOn() {
			// The rules were read after the message went on: kept only as the message found them.
			if info, err := frame.at.Lstat(".gitignore"); err != nil || fileChangeStamp(info) != frame.rulesStamp || s.movedOn(frame.rulesStamp) {
				return errFolderMovedOn
			}
		}
		frame.entered = true
	}
	return nil
}

// errNamesFull ends the walk of a listing that reached its limit.
var errNamesFull = errors.New("the listing is full")

// readRecentFirst orders a message's reads by last change, the latest first: a file changed
// just before the message is one a read after the message went on cannot keep, so it is read
// first, while the message may still wait. Only the order changes: each read is judged as
// before, wherever it falls. A path with no change stamp comes first, since any read of it
// after the message went on fails.
func (s *folderSnapshot) readRecentFirst() {
	slices.SortStableFunc(s.read, func(a, b string) int {
		ta, okA := stampChangeTime(s.entries[a].Change)
		tb, okB := stampChangeTime(s.entries[b].Change)
		switch {
		case okA && okB:
			return tb.Compare(ta)
		case okA == okB:
			return 0
		case !okA:
			return -1
		default:
			return 1
		}
	})
}

// sameAsLast reports whether the folder holds the paths the last snapshot held, each with
// the object it had: its tree is then the last one's.
func (s *folderSnapshot) sameAsLast() bool {
	if len(s.entries) != len(s.last.Entries) {
		return false
	}
	for name, now := range s.entries {
		if old, ok := s.last.Entries[name]; !ok || old.Mode != now.Mode || old.OID != now.OID {
			return false
		}
	}
	return true
}

// wentOn reports whether the message whose snapshot this is went on without it.
func (s *folderSnapshot) wentOn() bool {
	return s.watch != nil && s.watch.wentOn.Load() > 0
}

// movedOn reports whether what was read of a path whose change stamp (fileChangeStamp,
// taken after the read) is stamp may not be what the message found: the message went on,
// and the path's last change is not known to be before that moment by checkpointRacyWindow.
// A system that gives no change stamp tells nothing, so nothing read then is kept.
func (s *folderSnapshot) movedOn(stamp string) bool {
	if !s.wentOn() {
		return false
	}
	changed, ok := stampChangeTime(stamp)
	return !ok || !changed.Before(time.Unix(0, s.watch.wentOn.Load()).Add(-checkpointRacyWindow))
}

// changedSince reports, once the message went on, whether the file read through f is no
// longer the one the walk saw with stamp walked, or not known to be as the message found it.
func (s *folderSnapshot) changedSince(f *os.File, walked string) bool {
	if !s.wentOn() {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return true
	}
	now := fileChangeStamp(info)
	return now != walked || s.movedOn(now)
}

// stampChangeTime is when the system last changed a path, read from its change stamp
// (fileChangeStamp: "<seconds>.<nanoseconds>:<device>:<inode>").
func stampChangeTime(stamp string) (time.Time, bool) {
	at, _, _ := strings.Cut(stamp, ":")
	sec, nsec, ok := strings.Cut(at, ".")
	secs, err1 := strconv.ParseInt(sec, 10, 64)
	nsecs, err2 := strconv.ParseInt(nsec, 10, 64)
	if !ok || err1 != nil || err2 != nil {
		return time.Time{}, false
	}
	return time.Unix(secs, nsecs), true
}

// stampIdentity is which file a change stamp (fileChangeStamp) is of: its device and inode.
func stampIdentity(stamp string) string {
	_, identity, _ := strings.Cut(stamp, ":")
	return identity
}

// heldStamp is the change stamp of the held directory at; "" when it cannot be read.
func heldStamp(at *os.Root) string {
	info, err := at.Stat(".")
	if err != nil {
		return ""
	}
	return fileChangeStamp(info)
}

// walkChild is a name of a directory being walked: its base name, its path in the folder, and
// what the walk's Lstat found.
type walkChild struct {
	base, name string
	info       fs.FileInfo
}

// walk reads the directory dir of the folder ("." is its root), held as at, and what is
// below it. kept is true inside a directory the ignore rules leave out: only what the last
// snapshot held is read there. parentHasRules reports whether any ancestor directory holds
// a .gitignore; rulesUnchanged reports whether every ancestor's .gitignore state matches
// s.last.Ignores outside the racy window.
func (s *folderSnapshot) walk(ctx context.Context, at *os.Root, dir string, kept, parentHasRules, rulesUnchanged bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.nameLimit > 0 && s.nameBytes >= s.nameLimit {
		return errNamesFull
	}
	var listed string
	if s.watch != nil {
		listed = heldStamp(at)
	}
	bases, err := directoryNames(at)
	if err != nil {
		if dir != "." && goneFromFolder(err) {
			return s.wentAway() // a directory that went away is left out, as git leaves it
		}
		return fmt.Errorf("the session's folder cannot be read at %q: %w", dir, err)
	}
	if s.wentOn() {
		// Listed after the message went on: the listing is the message's only if the
		// directory did not change while it was listed, nor since well before the message.
		if now := heldStamp(at); now != listed || s.movedOn(now) {
			return errFolderMovedOn
		}
	}
	s.watch.at("list", dir)
	var children []walkChild
	var ask []string
	var rulesStamp string
	dirs, rules := map[string]bool{}, false
	for _, base := range bases {
		if base == ".git" {
			continue // a repository's own directory is never part of a snapshot
		}
		// The directory is held: this asks about base in it, never about a path by name.
		info, err := at.Lstat(base)
		if err != nil {
			if goneFromFolder(err) {
				if err := s.wentAway(); err != nil {
					return err
				}
				continue // gone since the listing
			}
			return fmt.Errorf("the session's folder cannot be read at %q: %w", path.Join(dir, base), err)
		}
		name := base
		if dir != "." {
			name = dir + "/" + base
		}
		switch {
		case info.IsDir():
			dirs[base] = true
		case base == ".gitignore" && info.Mode().IsRegular():
			rules, rulesStamp = true, fileChangeStamp(info)
		}
		children = append(children, walkChild{base, name, info})
		ask = append(ask, name)
	}
	if s.wentOn() {
		// Each name was stat'ed after the message went on: what each one is (a file, a
		// directory, a link, or none of them, which is left out) is the message's only if
		// the directory has not changed since its listing, nor since well before the
		// message.
		if now := heldStamp(at); now != listed || s.movedOn(now) {
			return errFolderMovedOn
		}
	}
	dirHasRules := parentHasRules || rules
	dirRulesUnchanged := false
	if !kept && rulesUnchanged {
		oldRule, hadRule := s.last.Ignores[dir]
		switch {
		case !rules && !hadRule:
			dirRulesUnchanged = true
		case rules && hadRule && rulesStamp != "" && oldRule.Change == rulesStamp && ignoreRuleNotRacy(rulesStamp, oldRule.Seen):
			dirRulesUnchanged = true
			if s.ignoresNow != nil {
				s.ignoresNow[dir] = oldRule
			}
		}
	}
	if !kept && rules && s.ignoresNow != nil {
		if _, already := s.ignoresNow[dir]; !already {
			s.ignoresNow[dir] = snapshotIgnoreRule{Change: rulesStamp, Seen: time.Now().UnixNano()}
		}
	}
	if !kept {
		s.mirrorStack = append(s.mirrorStack, mirrorFrame{
			dir:        dir,
			at:         at,
			dirs:       dirs,
			rules:      rules,
			rulesStamp: rulesStamp,
		})
		defer func() { s.mirrorStack = s.mirrorStack[:len(s.mirrorStack)-1] }()
	}
	ignored := make([]bool, len(children))
	if !kept {
		resolved := false
		if s.defaultExclude && !dirHasRules {
			// No .gitignore applies here and repo/info/exclude holds only changesSkippedDirs/.
			for i, c := range children {
				ignored[i] = c.info.IsDir() && changesSkippedDirs[c.base]
			}
			resolved = true
		} else if s.defaultExclude && dirRulesUnchanged && s.last.Tree != "" {
			if rules && s.wentOn() {
				if info, err := at.Lstat(".gitignore"); err != nil || fileChangeStamp(info) != rulesStamp || s.movedOn(rulesStamp) {
					return errFolderMovedOn
				}
			}
			canReuse := true
			for i, c := range children {
				switch {
				case c.info.IsDir():
					if s.last.KeptDirs[c.name] {
						ignored[i] = false
					} else if s.last.IgnoredDirs[c.name] {
						ignored[i] = true
					} else {
						canReuse = false
					}
				case c.info.Mode().IsRegular(), c.info.Mode()&fs.ModeSymlink != 0:
					if s.inLast(c.name) {
						// Kept regardless of ignore rules (s.inLast overrides out below).
						ignored[i] = false
					} else if s.last.IgnoredFiles[c.name] {
						ignored[i] = true
					} else {
						canReuse = false
					}
				}
				if !canReuse {
					break
				}
			}
			resolved = canReuse
		}
		if !resolved {
			if err := s.ensureIgnoreOracle(ctx); err != nil {
				return err
			}
			if ignored, err = s.ignores.ignored(ask); err != nil {
				return err
			}
		}
		if s.keptDirs != nil {
			for i, c := range children {
				switch {
				case c.info.IsDir():
					if ignored[i] {
						s.ignoredDirs[c.name] = true
					} else {
						s.keptDirs[c.name] = true
					}
				case c.info.Mode().IsRegular(), c.info.Mode()&fs.ModeSymlink != 0:
					if ignored[i] && !s.inLast(c.name) {
						s.ignoredFiles[c.name] = true
					}
				}
			}
		}
	}
	for i, c := range children {
		out := kept || ignored[i]
		switch {
		case c.info.IsDir():
			if out && !s.lastDirs[c.name] && !s.inLast(c.name) {
				continue
			}
			s.watch.at("dir", c.name)
			oid, nested := nestedRepository(at, c.base, s.root, c.name)
			if s.wentOn() && !s.sameRepositoryAnswer(ctx, at, c) {
				return errFolderMovedOn
			}
			if nested {
				if !out || s.inLast(c.name) {
					s.keep(c.name, snapshotEntry{Mode: "160000", OID: oid})
				}
				continue
			}
			sub, err := at.OpenRoot(c.base)
			if err != nil {
				if goneFromFolder(err) {
					if err := s.wentAway(); err != nil {
						return err
					}
					continue // gone, or no longer a folder of the folder, since the listing
				}
				return fmt.Errorf("the session's folder cannot be read at %q: %w", c.name, err)
			}
			// OpenRoot follows a link that stays in the folder: the directory opened must be
			// the one the listing saw (its device and inode), or it is not this path's. One
			// whose stamp cannot be read while the listing gave one cannot be read.
			opened, saw := heldStamp(sub), fileChangeStamp(c.info)
			if opened == "" && saw != "" {
				_ = sub.Close()
				return fmt.Errorf("the session's folder cannot be read at %q", c.name)
			}
			if stampIdentity(opened) != stampIdentity(saw) {
				_ = sub.Close()
				if err := s.wentAway(); err != nil {
					return err
				}
				continue // no longer the directory the listing saw
			}
			err = s.walk(ctx, sub, c.name, out, dirHasRules, dirRulesUnchanged)
			_ = sub.Close()
			if err != nil {
				return err
			}
		case c.info.Mode().IsRegular(), c.info.Mode()&fs.ModeSymlink != 0:
			// A file kept from the last snapshot without a read is the message's only if
			// it was last changed well before the message (a file to read is judged when it
			// is read, by blob).
			if (!out || s.inLast(c.name)) && s.file(c.name, c.info) && s.movedOn(fileChangeStamp(c.info)) {
				return errFolderMovedOn
			}
		}
	}
	return nil
}

// sameRepositoryAnswer reports, once the message went on, whether what told if the child c
// of the held directory at is a repository is as the message found it: c itself (making or
// removing .git in it changes it), its .git and the HEAD in that .git (HEAD made or removed
// changes .git, not c), each unchanged since well before the message, read through at. A
// .git that is a link is judged by its own stamp alone: no question is asked through it. A
// HEAD that is a link is judged with what it leads to (headLinkAsFound).
// The commit HEAD names is a written limit; which files the tree holds is not.
func (s *folderSnapshot) sameRepositoryAnswer(ctx context.Context, at *os.Root, c walkChild) bool {
	info, err := at.Lstat(c.base)
	if err != nil || fileChangeStamp(info) != fileChangeStamp(c.info) || s.movedOn(fileChangeStamp(info)) {
		return false
	}
	gitDir := c.base + "/.git"
	for _, p := range []string{gitDir, gitDir + "/HEAD"} {
		info, err := at.Lstat(p)
		switch {
		case err == nil:
			if s.movedOn(fileChangeStamp(info)) {
				return false
			}
			if info.Mode()&fs.ModeSymlink == 0 {
				continue
			}
			if p == gitDir {
				// A .git that is a link makes c no repository, whatever it leads to
				// (nestedRepository): the link is judged as any link, by its own stamp, and
				// nothing is asked through it.
				return true
			}
			// A HEAD that is a link was read through it: the answer is what it leads to.
			return s.headLinkAsFound(ctx, at, gitDir, fileChangeStamp(info))
		case !goneFromFolder(err):
			return false // cannot be read: not known
		}
	}
	return true
}

// headLinkAsFound reports, once the message went on, whether what the link gitDir/HEAD
// (whose stamp, judged by the caller, is stamp) leads to is as the message found it, judged
// without following any link. The link is read, then stat'ed again: the same stamp is the
// same link, with the same target. Each part of the path it names under gitDir (judged by
// the caller) is then stat'ed, and must be unchanged since well before the message. A part
// that is not there, under a directory so judged, was not there at the message either. A
// link that leads out of gitDir, or to another link, is not judged.
//
// The target is judged as written, never cleaned: the read of HEAD follows each part that is
// a link before it applies "..", so p/../q is read where p leads, not at q. A target that is
// not already clean, or that has a ".." part, is not judged, and fails.
func (s *folderSnapshot) headLinkAsFound(ctx context.Context, at *os.Root, gitDir, stamp string) bool {
	target, err := readHeldLink(ctx, at, gitDir+"/HEAD")
	if err != nil || !filepath.IsLocal(target) {
		return false
	}
	target = filepath.ToSlash(target)
	if path.Clean(target) != target || slices.Contains(strings.Split(target, "/"), "..") {
		return false
	}
	if info, err := at.Lstat(gitDir + "/HEAD"); err != nil || fileChangeStamp(info) != stamp {
		return false
	}
	parts := strings.Split(target, "/")
	for i, dir := 0, gitDir; i < len(parts); i++ {
		p := dir + "/" + parts[i]
		info, err := at.Lstat(p)
		switch {
		case err != nil:
			return goneFromFolder(err) // not there: HEAD read nothing, at the message too
		case info.Mode()&fs.ModeSymlink != 0 || s.movedOn(fileChangeStamp(info)):
			return false
		case !info.IsDir():
			return true // a file, as at the message: what HEAD read, or a file where a folder was named
		}
		dir = p
	}
	return true
}

// wentAway is what a path that went away while the folder was read means: nothing, unless
// the message went on, when the folder it found is no longer known.
func (s *folderSnapshot) wentAway() error {
	if s.wentOn() {
		return errFolderMovedOn
	}
	return nil
}

func (s *folderSnapshot) inLast(name string) bool {
	_, ok := s.last.Entries[name]
	return ok
}

// directoryNames lists the names in the held directory at.
func directoryNames(at *os.Root) ([]string, error) {
	d, err := at.Open(".")
	if err != nil {
		return nil, err
	}
	defer d.Close()
	names, err := d.Readdirnames(-1)
	slices.Sort(names)
	return names, err
}

// nestedRepository reports whether the directory base of the held directory at is a
// repository of its own, and the commit it is at when files the folder holds say so. It is
// asked of the directory held, never by name from the folder's root, which a parent
// replaced since could lead elsewhere; name is base's path in the folder held as root.
func nestedRepository(at *os.Root, base string, root *os.Root, name string) (oid string, nested bool) {
	gitDir, reader := base+"/.git", at
	info, err := at.Lstat(gitDir)
	if err != nil {
		return "", false
	}
	if !info.IsDir() {
		if !info.Mode().IsRegular() {
			return "", false
		}
		// A submodule or a linked work tree names its repository in a file. One the folder
		// holds is read; any other is only known to be there.
		line, _ := heldLine(at, gitDir)
		rel, ok := strings.CutPrefix(line, "gitdir: ")
		if !ok || path.IsAbs(rel) {
			return checkpointNestedRepo, true
		}
		switch near, far := path.Join(base, rel), path.Join(name, rel); {
		case filepath.IsLocal(filepath.FromSlash(near)):
			gitDir = near
		case filepath.IsLocal(filepath.FromSlash(far)):
			// Only the commit a submodule is at is read by name from the folder's root:
			// whether it is a repository was asked of the directory held.
			gitDir, reader = far, root
		default:
			return checkpointNestedRepo, true
		}
	}
	head, ok := heldLine(reader, gitDir+"/HEAD")
	if !ok {
		// No HEAD: a folder that happens to be named .git, or a repository kept elsewhere.
		return checkpointNestedRepo, !info.IsDir()
	}
	if ref, isRef := strings.CutPrefix(head, "ref: "); isRef {
		if !strings.HasPrefix(ref, "refs/") || path.Clean(ref) != ref {
			return checkpointNestedRepo, true
		}
		if head, ok = heldLine(reader, gitDir+"/"+ref); !ok {
			head = packedRef(reader, gitDir, ref)
		}
	}
	if len(head) != 40 || !validGitObjectID(head) {
		return checkpointNestedRepo, true
	}
	return head, true
}

// packedRef is the commit the repository at gitDir keeps for ref in its packed-refs file,
// where git moves a branch's own file from time to time; "" when it names none.
func packedRef(root *os.Root, gitDir, ref string) string {
	raw, _ := heldFile(root, gitDir+"/packed-refs", checkpointPackedRefsMax)
	for _, line := range strings.Split(string(raw), "\n") {
		if oid, name, ok := strings.Cut(line, " "); ok && name == ref {
			return oid
		}
	}
	return ""
}

// heldFile is the start, at most limit bytes, of a regular file of the held folder. A path
// that is not one any more answers errNotAFile.
func heldFile(root *os.Root, name string, limit int64) ([]byte, error) {
	// O_NONBLOCK: a pipe put where the file was does not hold the open.
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, leftOut(err)
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil {
		return nil, err
	} else if !info.Mode().IsRegular() {
		return nil, errNotAFile
	}
	return io.ReadAll(io.LimitReader(f, limit))
}

// heldLine is the first line of a small regular file of the held folder.
func heldLine(root *os.Root, name string) (string, bool) {
	raw, err := heldFile(root, name, 512)
	line, _, _ := strings.Cut(string(raw), "\n")
	return strings.TrimSpace(line), err == nil
}

// goneFromFolder reports an error that says a path is not there to read: it does not exist,
// it is no longer a file or a folder (a link, a socket, a file where a folder was), or the
// name now leads out of the held folder, which os.Root refuses. Any other error is the
// engine failing to read something the folder has.
func goneFromFolder(err error) bool {
	var pathErr *fs.PathError
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENXIO) ||
		errors.As(err, &pathErr) && pathErr.Err.Error() == "path escapes from parent"
}

// leftOut turns an error that says a path is not there to read into errNotAFile, and leaves
// any other as it is.
func leftOut(err error) error {
	if goneFromFolder(err) {
		return errNotAFile
	}
	return err
}

// file keeps one regular file or link, with the object the last snapshot read for it when
// the file did not change since, and reports whether it did so (false: it is to be read).
func (s *folderSnapshot) file(name string, info fs.FileInfo) (reused bool) {
	now := snapshotEntry{Mode: "100644", Size: info.Size(), MTime: info.ModTime().UnixNano(), Change: fileChangeStamp(info), Seen: time.Now().UnixNano()}
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		now.Mode = "120000"
	case info.Mode().Perm()&0o100 != 0:
		now.Mode = "100755"
	}
	// Where the system gives no change stamp (fileChangeStamp), size and write time do not
	// tell a replaced file from the one that was read: every file is read again.
	if old, ok := s.last.Entries[name]; ok && old.OID != "" && old.Mode == now.Mode && old.Size == now.Size && old.MTime == now.MTime &&
		now.Change != "" && old.Change == now.Change && time.Duration(old.Seen-old.MTime) > checkpointRacyWindow {
		now.OID, now.Seen, reused = old.OID, old.Seen, true
	} else {
		s.read = append(s.read, name)
	}
	s.keep(name, now)
	return reused
}

func (s *folderSnapshot) keep(name string, entry snapshotEntry) {
	s.entries[name] = entry
	s.order = append(s.order, name)
	s.nameBytes += len(name) + 1
}

// write hands git the content of what changed and the list of everything, as one stream to
// `git fast-import` in the engine's repository, and returns the tree git made of it.
func (s *folderSnapshot) write(ctx context.Context, dir, repo string) (string, error) {
	ctx = checkpointGit(ctx, repo)
	marks := filepath.Join(dir, "marks.tmp")
	defer os.Remove(marks)
	cmd, release, err := gitCommand(ctx, repo, "", "--git-dir="+repo, "fast-import", "--quiet", "--force", "--date-format=raw", "--export-marks="+marks)
	if err != nil {
		return "", err
	}
	defer release()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return "", err
	}
	named, said := &cappedBuffer{limit: worktreeGitOutputLimit}, &cappedBuffer{limit: worktreeGitOutputLimit}
	cmd.Stdout, cmd.Stderr = named, said
	if err := startGit(ctx, cmd); err != nil {
		return "", err
	}
	out := bufio.NewWriterSize(stdin, 1<<16)
	commit := len(s.read) + 1 // the snapshot's own mark, after the files'
	mark := map[string]int{}
	sendErr := func() error {
		for i, name := range s.read {
			if err := ctx.Err(); err != nil {
				return err
			}
			entry := s.entries[name]
			s.watch.at("file", name)
			size, err := s.blob(ctx, out, name, entry.Mode == "120000", entry.Change, i+1)
			if errors.Is(err, errNotAFile) {
				if err := s.wentAway(); err != nil {
					return err
				}
				delete(s.entries, name)
				continue
			}
			if err != nil {
				return err
			}
			entry.Size = size
			s.entries[name], mark[name] = entry, i+1
		}
		fmt.Fprintf(out, "commit %s\nmark :%d\ncommitter Olivares <olivares@localhost> %d +0000\ndata 0\n\ndeleteall\n", checkpointSnapRef, commit, time.Now().Unix())
		for _, name := range s.order {
			entry, ok := s.entries[name]
			switch {
			case !ok:
			case mark[name] != 0:
				fmt.Fprintf(out, "M %s :%d %s\n", entry.Mode, mark[name], fastImportPath(name))
			default:
				fmt.Fprintf(out, "M %s %s %s\n", entry.Mode, entry.OID, fastImportPath(name))
			}
		}
		// The same git names the tree it made, so no second one is started to ask.
		fmt.Fprintf(out, "\nls :%d \"\"\n", commit)
		return out.Flush()
	}()
	closeErr := stdin.Close()
	runErr := cmd.Wait()
	if runErr != nil || sendErr != nil {
		// What a git that was stopped leaves in the engine's repository is not kept: its
		// report, and the part of a pack it had written (the caller holds the run's
		// checkpoint lock, so no other git writes a pack here).
		for _, pattern := range []string{"fast_import_crash_*", filepath.Join("objects", "pack", "tmp_pack_*")} {
			left, _ := filepath.Glob(filepath.Join(repo, pattern))
			for _, name := range left {
				_ = os.Remove(name)
			}
		}
	}
	switch {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case sendErr != nil && !errors.Is(sendErr, syscall.EPIPE):
		return "", fmt.Errorf("the folder's files were not handed to git: %w", sendErr)
	case runErr != nil || closeErr != nil || sendErr != nil:
		return "", errors.New(gitMessage(said.buf.String(), "git did not keep the snapshot"))
	}
	// The objects git made of what was read, for the next snapshot.
	made, err := os.ReadFile(marks)
	if err != nil {
		return "", err
	}
	byMark := map[int]string{}
	for _, line := range strings.Split(string(made), "\n") {
		if m, oid, ok := strings.Cut(strings.TrimPrefix(line, ":"), " "); ok {
			if n, err := strconv.Atoi(m); err == nil {
				byMark[n] = oid
			}
		}
	}
	for name, n := range mark {
		entry := s.entries[name]
		entry.OID = byMark[n]
		s.entries[name] = entry
	}
	// «040000 tree <id>», a tab and the path, which is empty for the snapshot's own tree.
	line, _, _ := strings.Cut(named.buf.String(), "\t")
	tree, ok := strings.CutPrefix(line, "040000 tree ")
	if !ok || !validGitObjectID(tree) {
		return "", errors.New("git did not name the snapshot")
	}
	return tree, nil
}

// errNotAFile is a path that is not a file of the folder when its turn comes: gone since
// the listing, no longer a file, or a link out of the folder put in its place. The snapshot
// leaves it out.
var errNotAFile = errors.New("not a file of the folder any more")

// errFileShrank is a large file that turned out shorter than the length git was told.
var errFileShrank = errors.New("a file of the folder got shorter while the snapshot read it")

// blob sends one file's content, or one link's text, to git as the blob with mark, read
// through the held root; walked is the change stamp the walk saw. It returns how many bytes
// it sent.
func (s *folderSnapshot) blob(ctx context.Context, out *bufio.Writer, name string, link bool, walked string, mark int) (int64, error) {
	if s.movedOn(walked) {
		return 0, errFolderMovedOn // changed too near the message to be known as it was
	}
	if link {
		to, err := s.linkText(ctx, name)
		if err != nil {
			if errors.Is(err, syscall.EINVAL) { // not a link any more
				return 0, errNotAFile
			}
			return 0, leftOut(err)
		}
		if s.wentOn() {
			if info, err := s.root.Lstat(name); err != nil || fileChangeStamp(info) != walked || s.movedOn(walked) {
				return 0, errFolderMovedOn
			}
		}
		_, err = fmt.Fprintf(out, "blob\nmark :%d\ndata %d\n%s\n", mark, len(to), to)
		return int64(len(to)), err
	}
	// O_NONBLOCK: a pipe put where the file was does not hold the open.
	f, err := s.root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return 0, leftOut(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, errNotAFile
	}
	if _, isKernel, _ := fileKernelVirtualFS(f); isKernel {
		return 0, errNotAFile
	}
	if info.Size() < checkpointHoldUnder {
		// Small enough to hold: its length is what was read, whatever a writer does meanwhile.
		data, err := io.ReadAll(io.LimitReader(f, checkpointHoldUnder))
		if err != nil {
			return 0, err
		}
		if s.changedSince(f, walked) {
			return 0, errFolderMovedOn
		}
		if _, err := fmt.Fprintf(out, "blob\nmark :%d\ndata %d\n", mark, len(data)); err != nil {
			return 0, err
		}
		if _, err := out.Write(data); err != nil {
			return 0, err
		}
		_, err = out.WriteString("\n")
		return int64(len(data)), err
	}
	// A large file is neither held nor copied into the engine's directory. Git is told the
	// length the opened file has now and is sent exactly that many bytes as they are read,
	// and the deadline is asked before each piece. One that turns out shorter ends the
	// snapshot: git was told a length, and a file that changes under `git add` ended it too.
	size := info.Size()
	if _, err := fmt.Fprintf(out, "blob\nmark :%d\ndata %d\n", mark, size); err != nil {
		return 0, err
	}
	piece := make([]byte, checkpointPiece)
	for left := size; left > 0; {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if s.movedOn(walked) {
			return 0, errFolderMovedOn
		}
		n, err := f.Read(piece[:min(int64(len(piece)), left)])
		if n > 0 {
			if _, werr := out.Write(piece[:n]); werr != nil {
				return 0, werr
			}
			left -= int64(n)
		}
		switch {
		case err == io.EOF && left > 0:
			return 0, errFileShrank
		case err != nil && err != io.EOF:
			return 0, err
		}
	}
	if s.changedSince(f, walked) {
		return 0, errFolderMovedOn
	}
	_, err = out.WriteString("\n")
	return size, err
}

// linkText is readHeldLink of a link the walk saw. Where a program reads links, it reads those
// of one directory together, when the first of them is asked for: a folder may hold thousands.
func (s *folderSnapshot) linkText(ctx context.Context, name string) (string, error) {
	if s.links == nil {
		s.links, s.linksIn = map[string]string{}, map[string][]string{}
		if selinuxEngineConfined() {
			for _, p := range s.read {
				if s.entries[p].Mode == "120000" {
					s.linksIn[path.Dir(p)] = append(s.linksIn[path.Dir(p)], path.Base(p))
				}
			}
		}
	}
	dir := path.Dir(name)
	for names := range slices.Chunk(s.linksIn[dir], heldLinksAtOnce) {
		for i, text := range readLinksApart(ctx, s.root, dir, names...) {
			s.links[path.Join(dir, names[i])] = text
		}
	}
	delete(s.linksIn, dir)
	if text, ok := s.links[name]; ok {
		return text, nil
	}
	return readHeldLink(ctx, s.root, name)
}

// fastImportPath is a path as `git fast-import` reads it: as it is, or quoted when it has a
// character the plain form cannot carry.
func fastImportPath(name string) string {
	if !strings.ContainsAny(name, "\"\\\n") {
		return name
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(name) + `"`
}

// readSnapshotCache is what the session's last snapshot kept. A repository of a release
// that kept no such file has an index instead: the paths it names are the ones that
// release's snapshots held, and every one of them is read again.
func readSnapshotCache(ctx context.Context, dir, repo string) snapshotCache {
	ctx = checkpointGit(ctx, repo)
	last := snapshotCache{Entries: map[string]snapshotEntry{}}
	raw, err := os.ReadFile(filepath.Join(dir, checkpointCacheFile))
	if err == nil {
		if json.Unmarshal(raw, &last) != nil || last.Entries == nil {
			last = snapshotCache{Entries: map[string]snapshotEntry{}}
		}
		return last
	}
	if _, err := os.Stat(filepath.Join(repo, "index")); err != nil {
		return last
	}
	listed, code, _, err := gitRunCapped(ctx, repo, "", checkpointSeedLimit, "--git-dir="+repo, "ls-files", "--stage", "-z")
	if err != nil || code != 0 {
		return last
	}
	records := strings.Split(listed, "\x00")
	for _, record := range records[:len(records)-1] { // what follows the last NUL is not a whole record
		if meta, name, ok := strings.Cut(record, "\t"); ok {
			if fields := strings.Fields(meta); len(fields) == 3 {
				last.Entries[name] = snapshotEntry{Mode: fields[0]}
			}
		}
	}
	return last
}

// writeSnapshotCache keeps what this snapshot read. A cache that cannot be written costs
// the next snapshot a full read, nothing else.
func writeSnapshotCache(dir string, now snapshotCache) {
	raw, err := json.Marshal(now)
	if err != nil {
		return
	}
	tmp := filepath.Join(dir, checkpointCacheFile+".tmp")
	if os.WriteFile(tmp, raw, 0o600) == nil {
		_ = os.Rename(tmp, filepath.Join(dir, checkpointCacheFile))
	}
}

// ignoreOracle answers which names a folder's ignore rules leave out. It runs
// `git check-ignore` on a mirror, under the run's checkpoint directory, of the folder's
// directories and .gitignore files; the folder itself is read only by the engine. Every
// caller holds the run's checkpoint lock, so the mirror is its own.
type ignoreOracle struct {
	mirror string
	stdin  io.WriteCloser
	reply  *bufio.Reader
	wait   func() error
	done   bool
}

func startIgnoreOracle(ctx context.Context, dir, repo string) (*ignoreOracle, error) {
	ctx = checkpointGit(ctx, repo)
	mirror := filepath.Join(dir, checkpointIgnoreDir)
	if err := os.MkdirAll(mirror, 0o700); err != nil {
		return nil, err
	}
	cmd, release, err := gitCommand(ctx, mirror, "", "--git-dir="+repo, "--work-tree="+mirror, "-c", "core.bare=false",
		"check-ignore", "--no-index", "--stdin", "-z", "--verbose", "--non-matching")
	if err != nil {
		return nil, err
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		release()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		release()
		return nil, err
	}
	if err := startGit(ctx, cmd); err != nil {
		release()
		return nil, err
	}
	return &ignoreOracle{mirror: mirror, stdin: stdin, reply: bufio.NewReaderSize(stdout, 1<<16), wait: func() error { err := cmd.Wait(); release(); return err }}, nil
}

// stop ends git. Its exit code says whether any name was left out, which is not an error.
func (o *ignoreOracle) stop() {
	if o == nil || o.done {
		return
	}
	o.done = true
	_ = o.stdin.Close()
	_, _ = io.Copy(io.Discard, o.reply)
	_ = o.wait()
}

// enter makes the mirror hold the folder's directory dir as it is now, before any name in
// it is asked about: its directories (dirs; a rule may name only directories) and its
// .gitignore (rules says it has one), read through at, which holds dir.
func (o *ignoreOracle) enter(dir string, at *os.Root, dirs map[string]bool, rules bool) error {
	here := filepath.Join(o.mirror, filepath.FromSlash(dir))
	have, err := os.ReadDir(here)
	if err != nil {
		return err
	}
	there := map[string]bool{}
	for _, entry := range have {
		name := entry.Name()
		switch {
		case name == ".gitignore" && entry.Type().IsRegular() && rules:
		case name != ".gitignore" && dirs[name] && entry.IsDir():
			there[name] = true
		default: // what the folder no longer has here
			if err := os.RemoveAll(filepath.Join(here, name)); err != nil {
				return err
			}
		}
	}
	for name := range dirs {
		if !there[name] && name != ".gitignore" {
			if err := os.Mkdir(filepath.Join(here, name), 0o700); err != nil {
				return err
			}
		}
	}
	if !rules {
		return nil
	}
	data, err := heldFile(at, ".gitignore", checkpointIgnoreFileMax)
	if errors.Is(err, errNotAFile) {
		return os.RemoveAll(filepath.Join(here, ".gitignore")) // gone, or no longer a file, since the listing
	}
	if err != nil {
		return fmt.Errorf("the folder's ignore rules cannot be read: %w", err)
	}
	if old, err := os.ReadFile(filepath.Join(here, ".gitignore")); err == nil && bytes.Equal(old, data) {
		return nil
	}
	return os.WriteFile(filepath.Join(here, ".gitignore"), data, 0o600)
}

// ignored asks about names, paths of the folder with "/" between their parts whose
// directory the mirror holds (enter), and answers for each, in order, whether the rules
// leave it out.
func (o *ignoreOracle) ignored(names []string) ([]bool, error) {
	out := make([]bool, len(names))
	const chunk = 64
	for start := 0; start < len(names); start += chunk {
		end := min(start+chunk, len(names))
		var ask bytes.Buffer
		for _, name := range names[start:end] {
			// "./" first: a name is a name, whatever characters it begins with.
			ask.WriteString("./" + name)
			ask.WriteByte(0)
		}
		sent := make(chan error, 1)
		go func() { _, err := o.stdin.Write(ask.Bytes()); sent <- err }()
		for i := start; i < end; i++ {
			// Git answers each name with four fields: where the rule is, its line, the
			// rule, the name. No rule, or one that starts with "!", keeps the name.
			var fields [4]string
			for f := range fields {
				field, err := o.reply.ReadString(0)
				if err != nil {
					return nil, fmt.Errorf("git did not say which files the folder ignores: %w", err)
				}
				fields[f] = strings.TrimSuffix(field, "\x00")
			}
			out[i] = fields[2] != "" && !strings.HasPrefix(fields[2], "!")
		}
		if err := <-sent; err != nil {
			return nil, fmt.Errorf("git did not say which files the folder ignores: %w", err)
		}
	}
	return out, nil
}

// folderKeeps reports whether a snapshot of the held folder would hold name, a regular file
// of it: the rule a snapshot applies, asked for one path. repo is the run's checkpoint
// repository, and the caller holds the run's checkpoint lock.
func folderKeeps(ctx context.Context, repo string, folder *resolvedWorkspace, name string) (bool, error) {
	if folder == nil || folder.root == nil {
		return false, errors.New("the session's folder is not held")
	}
	parts := strings.Split(name, "/")
	if slices.Contains(parts, ".git") {
		return false, nil
	}
	dir := filepath.Dir(repo)
	if _, held := readSnapshotCache(ctx, dir, repo).Entries[name]; held {
		return true, nil
	}
	o, err := startIgnoreOracle(ctx, dir, repo)
	if err != nil {
		return false, err
	}
	defer o.stop()
	// Each directory above the file, with its rules, then the file.
	at, here := folder.root, "."
	for i, part := range parts {
		bases, err := directoryNames(at)
		if err != nil {
			if goneFromFolder(err) {
				return false, nil // not there: nothing to keep
			}
			return false, err
		}
		dirs, rules := map[string]bool{}, false
		for _, base := range bases {
			info, err := at.Lstat(base)
			switch {
			case err != nil && !goneFromFolder(err):
				return false, err
			case err != nil || base == ".git":
			case info.IsDir():
				dirs[base] = true
			case base == ".gitignore" && info.Mode().IsRegular():
				rules = true
			}
		}
		if err := o.enter(here, at, dirs, rules); err != nil {
			return false, err
		}
		next := part
		if here != "." {
			next = here + "/" + part
		}
		out, err := o.ignored([]string{next})
		if err != nil {
			return false, err
		}
		if out[0] || i == len(parts)-1 {
			return !out[0], nil
		}
		if !dirs[part] {
			return false, nil // a link or a file: nothing below it is a path of a snapshot
		}
		if _, nested := nestedRepository(at, part, folder.root, next); nested {
			return false, nil // a nested repository's files are its own
		}
		sub, err := at.OpenRoot(part)
		if err != nil {
			if goneFromFolder(err) {
				return false, nil
			}
			return false, err
		}
		defer sub.Close()
		at, here = sub, next
	}
	return false, nil
}
