// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/secure"
)

// A restore that cannot finish changes nothing. Its checks settle, before it writes, the room and the
// mounts of every filesystem it writes to; another program can still fill a disk while it writes. A
// SQLite restore that failed after it had replaced the store kept the store of the backup, the old one
// set aside as *.pre-restore-*, and its files half written. It now puts the state before it back: the
// *.pre-restore-<ts> copies of this run return to their names, what it wrote is removed, the files it
// replaced in a folder are put back (dr.TreeTarget.Keep), and it says so.

// drRestorePlanned runs once a restore has settled everything it checks and before it writes: a test
// stands there for another program that fills a disk while the restore runs.
var drRestorePlanned = func() {}

// restoreBefore is the data directory as a restore found it, taken before its first write.
type restoreBefore struct {
	dataDir string
	// existed says the data directory was there; names are its entries.
	existed bool
	names   map[string]bool
	// store is the database file a SQLite restore writes outside the data directory (--dsn), and
	// storeExisted whether it was there.
	store        string
	storeExisted bool
	// storeWritten is set by the restore as it writes the store.
	storeWritten bool
	// files are the regular files at the top of the data directory, other than the store's, with
	// their bytes, mode and owner: a restore that rewrites one (the engine it boots records its
	// process-view check) or retires it (the setup token) and then fails writes it back.
	files map[string]keptFile
}

// keptFile is a file of the data directory as the restore found it.
type keptFile struct {
	body     []byte
	mode     fs.FileMode
	uid, gid int
}

// keepFile reads the file at path, which info describes. The data directory is the engine's account's and the
// restore may run as root, so neither this nor writeBack follows a link there.
func keepFile(path string, info fs.FileInfo) (keptFile, error) {
	body, err := readRegularNoFollow(path)
	kf := keptFile{body: body, mode: info.Mode().Perm(), uid: -1, gid: -1}
	if uid, gid, known := infoOwnerGroup(info); known {
		kf.uid, kf.gid = uid, gid
	}
	return kf, err
}

// writeBack writes the file at path as it was, in place: its own blocks are freed before it is written again,
// so this needs no room on a disk another program filled.
func (kf keptFile) writeBack(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, kf.mode)
	if err != nil {
		return err
	}
	_, err = f.Write(kf.body)
	_ = f.Chmod(kf.mode)
	if kf.uid >= 0 {
		_ = f.Chown(kf.uid, kf.gid)
	}
	if err == nil {
		err = secure.SyncFile(f)
	}
	return errors.Join(err, f.Close())
}

// keptFileMax bounds the files restoreBefore keeps: the data directory's records and keys are
// kilobytes; the store, set aside by the restore, is not kept.
const keptFileMax = 1 << 20

func takeRestoreBefore(dataDir, storeFile string) (restoreBefore, error) {
	b := restoreBefore{dataDir: dataDir, names: map[string]bool{}, files: map[string]keptFile{}}
	entries, err := os.ReadDir(dataDir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return b, err
	default:
		b.existed = true
		for _, e := range entries {
			b.names[e.Name()] = true
			if !e.Type().IsRegular() || strings.HasPrefix(e.Name(), "olivares.db") {
				continue
			}
			info, err := e.Info()
			if err != nil || info.Size() > keptFileMax {
				continue
			}
			kf, err := keepFile(filepath.Join(dataDir, e.Name()), info)
			if err != nil {
				return b, err
			}
			b.files[e.Name()] = kf
		}
	}
	if storeFile != "" && filepath.Dir(storeFile) != filepath.Clean(dataDir) {
		b.store = storeFile
		_, err := os.Lstat(storeFile)
		b.storeExisted = err == nil
	}
	return b, nil
}

// putBack returns the data directory to b after a failed restore of run ts: what the restore wrote in
// the folders it restored is taken back (files, the files it replaced put back), each *.pre-restore-<ts>
// copy of this run returns to its name, every entry the data directory did not hold is removed, and a
// file of its top that the restore rewrote or removed (the setup token) is written back as it was. A
// *.pre-restore-* copy is never removed. It goes on past a step that fails and returns every failure,
// and whether it found anything to put back. The marker of the restore in progress goes last, and only
// when every step worked: until then the directory is neither estate, and no server may start on it.
func (b restoreBefore) putBack(ts string, trees dr.TreeRestoreReport) (changed bool, _ error) {
	suffix := ".pre-restore-" + ts
	var errs []error
	changed = len(trees.Wrote) > 0 || len(trees.Kept) > 0
	if err := dr.UndoTreeRestore(trees, suffix); err != nil {
		errs = append(errs, err)
	}
	entries, err := os.ReadDir(b.dataDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return true, errors.Join(append(errs, err)...)
	}
	for _, e := range entries {
		orig, ok := strings.CutSuffix(e.Name(), suffix)
		if !ok || orig == "" {
			continue
		}
		changed = true
		live := filepath.Join(b.dataDir, orig)
		if e.IsDir() {
			if err := os.RemoveAll(live); err != nil {
				errs = append(errs, fmt.Errorf("remove the restored %s: %w", live, err))
				continue
			}
		}
		if err := os.Rename(filepath.Join(b.dataDir, e.Name()), live); err != nil {
			errs = append(errs, fmt.Errorf("put back %s: %w", live, err))
		}
	}
	if entries, err = os.ReadDir(b.dataDir); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return true, errors.Join(append(errs, err)...)
	}
	for _, e := range entries {
		if b.names[e.Name()] || strings.Contains(e.Name(), ".pre-restore-") {
			continue
		}
		changed = true
		if e.Name() == dr.RestoreInProgressMarker {
			continue
		}
		if err := os.RemoveAll(filepath.Join(b.dataDir, e.Name())); err != nil {
			errs = append(errs, fmt.Errorf("remove %s, which the restore wrote: %w", filepath.Join(b.dataDir, e.Name()), err))
		}
	}
	if b.store != "" {
		_, err := os.Lstat(b.store)
		switch {
		case b.storeExisted && b.storeWritten:
			// A store outside the data directory is not set aside: --force replaces it.
			errs = append(errs, fmt.Errorf("%s, the store outside the data directory, was written over and the restore kept no copy of it", b.store))
		case b.storeExisted:
		case err == nil:
			changed = true
			for _, side := range []string{"", "-wal", "-shm", "-journal"} {
				if err := os.Remove(b.store + side); err != nil && !errors.Is(err, fs.ErrNotExist) {
					errs = append(errs, fmt.Errorf("remove %s, which the restore wrote: %w", b.store+side, err))
				}
			}
		}
	}
	for name, kf := range b.files {
		path := filepath.Join(b.dataDir, name)
		if now, err := readRegularNoFollow(path); err == nil && bytes.Equal(now, kf.body) {
			continue
		}
		changed = true
		if err := kf.writeBack(path); err != nil {
			errs = append(errs, fmt.Errorf("put back %s: %w", path, err))
		}
	}
	if len(errs) == 0 && !b.names[dr.RestoreInProgressMarker] {
		if err := dr.ClearRestoreInProgress(b.dataDir); err != nil {
			errs = append(errs, err)
		}
	}
	if !b.existed {
		_ = os.Remove(b.dataDir)
	} else if changed {
		// The keys and the store that are back keep their names through a power cut.
		if err := secure.SyncDir(b.dataDir); err != nil {
			errs = append(errs, err)
		}
	}
	return changed, errors.Join(errs...)
}

// restoreUndone is the error of a restore of run ts that failed with cause after it had written: the
// state before it is back (undoErr nil), or what could not be put back and where the copies are.
func restoreUndone(cause, undoErr error, dataDir, ts string) error {
	if undoErr != nil {
		return fmt.Errorf("%w; putting back the state before this restore failed too: %w; the state before it is kept as *.pre-restore-%s in %s", cause, undoErr, ts, dataDir)
	}
	return fmt.Errorf("nothing was restored: %w; the state before this restore is back (the copies it kept as *.pre-restore-%s are back under their names, and what it wrote is removed)", cause, ts)
}

// restoreWrites is what a restore writes in the data directory before its store is in place, noted
// before the first write: the data directory itself, its VCS exclusion, the bundle's keys, the two
// pending markers and the store file. A restore that stops before the store is in place takes back
// what it wrote (takeBack), so the target is left as it was found, on a full disk too.
type restoreWrites struct {
	paths    []string            // files the restore may write, each absent when noted
	dirs     []string            // directories the restore may make, each absent when noted, deepest first
	contents map[string]keptFile // small files the restore may change in place, as they were
}

// noteRestoreWrites notes what of the data directory the restore of m into it may write.
func noteRestoreWrites(dataDir string, m *dr.Manifest, storeFile string) *restoreWrites {
	w := &restoreWrites{contents: map[string]keptFile{}}
	files := []string{
		filepath.Join(dataDir, dr.ErasureReplayMarker),
		filepath.Join(dataDir, dr.RestoredSessionsMarker),
	}
	for _, k := range m.Keys {
		files = append(files, filepath.Join(dataDir, k.Name))
	}
	if storeFile != "" {
		files = append(files, storeFile)
	}
	// Last, as it is taken back: until then no server starts on what is left.
	files = append(files, filepath.Join(dataDir, dr.RestoreInProgressMarker))
	dirs := map[string]bool{}
	for _, f := range files {
		if _, err := os.Lstat(f); errors.Is(err, os.ErrNotExist) {
			w.paths = append(w.paths, f)
		}
		for d := filepath.Dir(f); ; d = filepath.Dir(d) {
			if _, err := os.Lstat(d); !errors.Is(err, os.ErrNotExist) {
				break
			}
			dirs[d] = true
			if d == filepath.Dir(d) {
				break
			}
		}
	}
	for d := range dirs {
		w.dirs = append(w.dirs, d)
	}
	// The deepest first, so each is empty when its turn comes.
	sort.Slice(w.dirs, func(i, j int) bool { return len(w.dirs[i]) > len(w.dirs[j]) })
	// The VCS exclusion the restore makes or completes before it writes a key (secure.EnsureDataDir).
	marker := filepath.Join(dataDir, ".gitignore")
	if info, err := os.Lstat(marker); errors.Is(err, os.ErrNotExist) {
		w.paths = append([]string{marker}, w.paths...)
	} else if err == nil {
		if kf, err := keepFile(marker, info); err == nil {
			w.contents[marker] = kf
		}
	}
	return w
}

// takeBack removes what the restore wrote of what was noted and puts back the small files it changed.
// It reports whether it took anything back.
func (w *restoreWrites) takeBack() bool {
	took := false
	for p, was := range w.contents {
		if now, err := readRegularNoFollow(p); err == nil && !bytes.Equal(now, was.body) {
			took = was.writeBack(p) == nil || took
		}
	}
	for _, p := range w.paths {
		if err := os.Remove(p); err == nil {
			took = true
		}
	}
	for _, d := range w.dirs {
		if os.Remove(d) == nil { // only an empty directory goes
			took = true
		}
	}
	return took
}

// restoreDiskFull says, for a write a full disk refused, which disk is full and what to do. Other errors,
// and one it already said, are returned as they are.
func restoreDiskFull(dir string, m *dr.Manifest, err error) error {
	var said diskFullError
	if err == nil || errors.As(err, &said) || (!errors.Is(err, syscall.ENOSPC) && !errors.Is(err, syscall.EDQUOT) &&
		!strings.Contains(strings.ToLower(err.Error()), "no space left on device")) {
		return err
	}
	return diskFullError{dir: dir, need: m.Store.SizeBytes, err: err}
}

// diskFullError is a restore a full disk stopped.
type diskFullError struct {
	dir  string
	need int64
	err  error
}

func (e diskFullError) Error() string {
	return fmt.Sprintf("the disk that holds %s is full (%v): the restore needs about %s there for the store and the keys this bundle carries; "+
		"free that space, or restore into a data directory on a disk with room, then run this restore again", e.dir, e.err, humanBytes(e.need))
}

func (e diskFullError) Unwrap() error { return e.err }

// humanBytes is n as a person reads a size: 1.4 GiB, 12 MiB, 812 KiB.
func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d bytes", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit && exp < 4; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTP"[exp])
}

// openRestoreTargetSQLite opens the SQLite store a restore would replace for reading only, and the
// returned close leaves the target as it was found. With no log beside the store (a store whose engine
// closed it), the file holds every committed page and no engine runs (the restore checked), so it is
// read immutable: SQLite takes no lock and makes neither a -wal nor a -shm, which a full disk would also
// refuse. With a log beside it, the log's pages are read too, and any file the read made is removed.
func openRestoreTargetSQLite(path string) (*sql.DB, func(), error) {
	sides := []string{"-wal", "-shm", "-journal"}
	had := map[string]bool{}
	for _, s := range sides {
		if _, err := os.Lstat(path + s); err == nil {
			had[s] = true
		}
	}
	query := "mode=ro"
	if !had["-wal"] && !had["-journal"] {
		query = "mode=ro&immutable=1"
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: path, RawQuery: query}).String())
	if err != nil {
		return nil, nil, err
	}
	return db, func() {
		_ = db.Close()
		for _, s := range sides {
			if !had[s] {
				_ = os.Remove(path + s)
			}
		}
	}, nil
}
