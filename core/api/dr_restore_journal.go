// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/olivaresai/olivares/core/dr"
)

// ConsoleRestoreJournal is the data-dir file a console restore writes before it
// replaces anything and removes once the store, the keys and the data folders are
// all in place. Its presence at start means a restore was cut between the two (a
// stop, a crash, an OOM kill), so the database and the keys may come from two
// different estates: RecoverInterruptedConsoleRestore puts the preserved previous
// state back before anything opens the store.
const ConsoleRestoreJournal = "console-restore.pending"

// consoleRestoreJournal names what a console restore replaces and where the state
// before it is preserved. Names and paths only: no key material.
type consoleRestoreJournal struct {
	Job    string `json:"job"`
	Suffix string `json:"suffix"`
	// Keys are the key files the restore writes; Previous those of them that
	// existed before, preserved as <name><Suffix>.
	Keys     []string `json:"keys"`
	Previous []string `json:"previous_keys"`
	// ErasureMarker reports whether dr.ErasureReplayMarker was there before, and
	// SessionsMarker whether dr.RestoredSessionsMarker was.
	ErasureMarker  bool                 `json:"erasure_marker_existed"`
	SessionsMarker bool                 `json:"sessions_marker_existed,omitempty"`
	Folders        []consoleRestoreTree `json:"data_folders"`
	// Ways are the destinations of the folders, each with its path without links as the restore was
	// planned: a rollback goes that way (dr.RestoredFolders).
	Ways []dr.TreeDest `json:"ways,omitempty"`
	// Staging is the restore's staging folder in the data directory (a copy of the live
	// store and the keys): a rollback removes it first, which gives back its room.
	Staging string `json:"staging,omitempty"`
	// RegisteredFolders are the registered folders the restore writes over, each with the
	// files and links it writes there: one it replaces is kept aside (dr.KeptPath with Suffix)
	// until the restore completes (dr.TreeTarget.Keep).
	RegisteredFolders []consoleRestoreFolder `json:"registered_folders,omitempty"`
}

// consoleRestoreFolder is a registered folder a console restore writes files into: the
// bundle's files and links under Dest, by their path under it, those of them that existed
// before, what the bundle has for each of the others, and the folders the restore would make
// (Dest, the folders above it and those of the bundle in it) that did not exist. Modes are the
// modes of the bundle's folders that did: the restore gives them the backup's.
type consoleRestoreFolder struct {
	Dest    string                         `json:"dest"`
	Files   []string                       `json:"files"`
	Existed []string                       `json:"existed,omitempty"`
	New     map[string]consoleRestoreEntry `json:"new,omitempty"`
	Made    []string                       `json:"made,omitempty"`
	Modes   []dr.TreeDirMode               `json:"modes,omitempty"`
}

// mapPaths is j with f applied to every path and link of its folders: dr.PathText where the journal is
// written, dr.ParsePathText where it is read. A name that is not UTF-8 would be another one once read, and
// the undo would leave this server's file in its copy.
func (j consoleRestoreJournal) mapPaths(f func(string) (string, error)) (consoleRestoreJournal, error) {
	var err error
	mapped := func(p string) string {
		if err == nil {
			p, err = f(p)
		}
		return p
	}
	list := func(paths []string) []string {
		paths = slices.Clone(paths)
		for i := range paths {
			paths[i] = mapped(paths[i])
		}
		return paths
	}
	j.Folders = slices.Clone(j.Folders)
	for i := range j.Folders {
		j.Folders[i].Dest = mapped(j.Folders[i].Dest)
	}
	j.Ways = slices.Clone(j.Ways)
	for i := range j.Ways {
		j.Ways[i].Dest, j.Ways[i].Real = mapped(j.Ways[i].Dest), mapped(j.Ways[i].Real)
	}
	j.RegisteredFolders = slices.Clone(j.RegisteredFolders)
	for i := range j.RegisteredFolders {
		r := &j.RegisteredFolders[i]
		r.Dest, r.Files, r.Existed, r.Made = mapped(r.Dest), list(r.Files), list(r.Existed), list(r.Made)
		r.Modes = slices.Clone(r.Modes)
		for m := range r.Modes {
			r.Modes[m].Path = mapped(r.Modes[m].Path)
		}
		entries := make(map[string]consoleRestoreEntry, len(r.New))
		for p, e := range r.New {
			e.Link = mapped(e.Link)
			entries[mapped(p)] = e
		}
		r.New = entries
	}
	return j, err
}

// consoleRestoreEntry is how a file or a link the restore wrote is told from one that another
// program wrote at the same name since: a file by its time, a link by what it points to.
type consoleRestoreEntry struct {
	ModTime int64  `json:"mod_time,omitempty"` // Unix seconds
	Link    string `json:"link,omitempty"`
}

// registeredFolderBefore records what a restore of entries to tg finds before it writes. A path
// that cannot be looked at is an error: the undo would take what is there for the restore's.
func registeredFolderBefore(tg dr.TreeTarget, entries []dr.TreeEntry) (consoleRestoreFolder, error) {
	f := consoleRestoreFolder{Dest: tg.Dest, New: map[string]consoleRestoreEntry{}}
	folders := &dr.RestoredFolders{Dests: []dr.TreeDest{{Dest: tg.Dest, Real: tg.Real}}}
	defer folders.Close()
	look := func(path string) (now dr.RestoredEntry, there bool, err error) {
		now, err = consoleRestoreLstat(folders, path)
		if errors.Is(err, dr.ErrFolderReplaced) {
			// A file there may be this server's: the rollback removes only what was not there before.
			return now, true, nil
		} else if nothingAt(err, true) {
			return now, false, nil
		}
		return now, err == nil, err
	}
	absent := map[string]bool{}
	noteDirs := func(dir string) error {
		for d := dir; d != filepath.Dir(d) && !absent[d]; d = filepath.Dir(d) {
			if _, there, err := look(d); there || err != nil {
				return err
			}
			absent[d] = true
			f.Made = append(f.Made, d)
		}
		return nil
	}
	if err := noteDirs(tg.Dest); err != nil {
		return f, err
	}
	for _, e := range entries {
		full := filepath.Join(tg.Dest, filepath.FromSlash(e.Path))
		if e.Dir {
			if err := noteDirs(full); err != nil {
				return f, err
			}
			now, _, err := look(full)
			if err != nil {
				return f, err
			}
			if mode, is := now.DirMode(full); is {
				f.Modes = append(f.Modes, mode)
			}
			continue
		}
		f.Files = append(f.Files, e.Path)
		if _, there, err := look(full); err != nil {
			return f, err
		} else if there {
			f.Existed = append(f.Existed, e.Path)
		} else if e.Link != "" {
			f.New[e.Path] = consoleRestoreEntry{Link: e.Link}
		} else {
			f.New[e.Path] = consoleRestoreEntry{ModTime: e.ModTime.Unix()}
		}
		if err := noteDirs(filepath.Dir(full)); err != nil {
			return f, err
		}
	}
	return f, nil
}

// wrote reports whether what is at p now, which was not there when the restore began, is the
// restore's. A journal of an earlier version says only that nothing was there.
func (f consoleRestoreFolder) wrote(folders *dr.RestoredFolders, p string) (bool, error) {
	now, err := consoleRestoreLstat(folders, filepath.Join(f.Dest, filepath.FromSlash(p)))
	if nothingAt(err, true) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	e, known := f.New[p]
	if !known {
		return true, nil
	}
	if e.Link != "" {
		return now.Link == e.Link, nil
	}
	// A filesystem may keep a file's time to two seconds only.
	return now.Mode.IsRegular() && max(now.ModTime.Unix()-e.ModTime, e.ModTime-now.ModTime.Unix()) <= 2, nil
}

// consoleRestoreTree is a data folder the restore replaces; one that existed is
// moved to <Dest><Suffix> before the restore writes it.
type consoleRestoreTree struct {
	Dest    string `json:"dest"`
	Existed bool   `json:"existed"`
}

func consoleRestoreJournalPath(dataDir string) string {
	return filepath.Join(dataDir, ConsoleRestoreJournal)
}

// writeConsoleRestoreJournal records the restore durably: temp, fsync, rename,
// fsync of the data directory. entries is what the bundle holds for each registered folder of
// targets, by its place there.
func writeConsoleRestoreJournal(dataDir, job, suffix string, stage *consoleRestoreStage, targets []dr.TreeTarget, entries [][]dr.TreeEntry) (consoleRestoreJournal, error) {
	j := consoleRestoreJournal{Job: job, Suffix: suffix, Keys: stage.keys, Staging: filepath.Base(stage.dir)}
	for _, name := range stage.keys {
		if stage.previous[name] {
			j.Previous = append(j.Previous, name)
		}
	}
	for _, tg := range targets {
		j.Ways = append(j.Ways, dr.TreeDest{Dest: tg.Dest, Real: tg.Real})
	}
	data := &dr.RestoredFolders{} // the data directory's, by their paths
	defer data.Close()
	var err error
	if j.ErasureMarker, err = something(data, filepath.Join(dataDir, dr.ErasureReplayMarker), false); err != nil {
		return j, err
	}
	if j.SessionsMarker, err = something(data, filepath.Join(dataDir, dr.RestoredSessionsMarker), false); err != nil {
		return j, err
	}
	for i, tg := range targets {
		if tg.Tree.Kind != dr.TreeKindData {
			before, err := registeredFolderBefore(tg, entries[i])
			if err != nil {
				return j, err
			}
			j.RegisteredFolders = append(j.RegisteredFolders, before)
			continue
		}
		existed, err := something(data, tg.Dest, false)
		if err != nil {
			return j, err
		}
		j.Folders = append(j.Folders, consoleRestoreTree{Dest: tg.Dest, Existed: existed})
	}
	text, err := j.mapPaths(func(p string) (string, error) { return dr.PathText(p), nil })
	if err != nil {
		return j, err
	}
	raw, err := json.MarshalIndent(text, "", "  ")
	if err != nil {
		return j, err
	}
	tmp, err := os.CreateTemp(dataDir, "."+ConsoleRestoreJournal+".tmp-*")
	if err != nil {
		return j, err
	}
	_, err = tmp.Write(append(raw, '\n'))
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), consoleRestoreJournalPath(dataDir))
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return j, err
	}
	return j, syncDir(dataDir)
}

// removeConsoleRestoreJournal is the restore's commit point, or the end of a
// failure that left the previous state in place.
func removeConsoleRestoreJournal(dataDir string) error {
	if err := os.Remove(consoleRestoreJournalPath(dataDir)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return syncDir(dataDir)
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	return d.Sync()
}

// consoleRestoreOwner is dr.AnotherAccounts; a test replaces it, to be root.
var consoleRestoreOwner = dr.AnotherAccounts

// readConsoleRestoreJournal reads the journal in dataDir. To take a restore back is to remove, rename and
// chmod what the journal names, so root does not do it when another account owns the data directory or the
// journal: that account, which can write any journal there, would say what root changes.
func readConsoleRestoreJournal(dataDir string) ([]byte, error) {
	data, err := os.OpenRoot(dataDir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = data.Close() }()
	ours := func(what string, info fs.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if uid, is := consoleRestoreOwner(info); is {
			return fmt.Errorf("root does not put back the state before a console restore for another account: uid %d owns %s. Nothing was changed. Start the engine as that account, which puts that state back (a package install: sudo systemctl start olivares), then run this command again. If root is who runs the engine here, make root the owner of %s first",
				uid, what, dataDir)
		}
		return nil
	}
	folder, err := data.Stat(".")
	if err := ours(dataDir, folder, err); err != nil {
		return nil, err
	}
	journal, err := data.Open(ConsoleRestoreJournal)
	if err != nil {
		return nil, err
	}
	defer func() { _ = journal.Close() }()
	info, err := journal.Stat()
	if err := ours(consoleRestoreJournalPath(dataDir), info, err); err != nil {
		return nil, err
	}
	return io.ReadAll(journal)
}

// stayIn keeps what a rollback of j removes and renames for the data directory inside dataDir. A restore
// makes each data folder directly in it, so a journal that names another place, a path through a link or
// more than a name is not one that a restore wrote there. The folders are then the ones of dataDir.
func (j *consoleRestoreJournal) stayIn(dataDir string) error {
	if name := "x" + j.Suffix; filepath.Base(name) != name {
		return fmt.Errorf("%q is not the end of a file name", j.Suffix)
	}
	for _, name := range slices.Concat(j.Keys, j.Previous) {
		if err := validRestoredKeyName(name); err != nil {
			return err
		}
	}
	data, err := os.Stat(dataDir)
	if err != nil {
		return err
	}
	for i, f := range j.Folders {
		name := filepath.Base(f.Dest)
		above, err := os.Stat(filepath.Dir(f.Dest))
		if err != nil || !os.SameFile(data, above) || name == "." || !filepath.IsLocal(name) {
			return fmt.Errorf("%s is not a folder of this data directory", f.Dest)
		}
		j.Folders[i].Dest = filepath.Join(dataDir, name)
	}
	return nil
}

// RecoverInterruptedConsoleRestore puts back the state a console restore
// preserved when its journal is still in dataDir, and reports whether it did.
// Serve calls it before it loads keys or opens the store. A data dir without the
// journal is left untouched. An error means the previous state could not be put
// back: the caller must not open the store, and the message names the preserved
// files.
func RecoverInterruptedConsoleRestore(dataDir string, log *slog.Logger) (bool, error) {
	if dataDir == "" {
		return false, nil
	}
	_, err := os.Lstat(consoleRestoreJournalPath(dataDir))
	if err == nil {
		_, err = readConsoleRestoreJournal(dataDir) // before the control, which makes files there
	}
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("read the console restore journal %s: %w", consoleRestoreJournalPath(dataDir), err)
	}
	// The same exclusive control the restore held: a restore still running in
	// another process is not rolled back underneath it.
	guard, err := acquireConsoleRestoreGuard(DRConfig{DataDir: dataDir, EngineKind: "sqlite"})
	if err != nil {
		return false, fmt.Errorf("an interrupted console restore left %s, and its previous state cannot be put back now: %w",
			consoleRestoreJournalPath(dataDir), err)
	}
	defer guard.release()
	raw, err := readConsoleRestoreJournal(dataDir)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	byHand := fmt.Sprintf("put back by hand, from their *.pre-restore-* copies, olivares.db, the keys and the folders in %s, and the files of each registered folder, then remove it", dataDir)
	var j consoleRestoreJournal
	err = json.Unmarshal(raw, &j)
	if err == nil {
		j, err = j.mapPaths(dr.ParsePathText)
	}
	if err != nil || j.Job == "" || j.Suffix == "" {
		return false, fmt.Errorf("the console restore journal %s cannot be read (%v); %s", consoleRestoreJournalPath(dataDir), err, byHand)
	}
	if err := j.stayIn(dataDir); err != nil {
		return false, fmt.Errorf("the console restore journal %s is not of this data directory: %w. Nothing was changed. If the data directory was moved since that restore, start the engine with it at its earlier path; otherwise %s",
			consoleRestoreJournalPath(dataDir), err, byHand)
	}
	if err := rollbackConsoleRestore(dataDir, j, log); err != nil {
		// The folders go back first: once the keys or the store are what fails, no copy of a
		// folder's is left, and removing the journal by hand strands none.
		var folder consoleRestoreFolderError
		if errors.As(err, &folder) {
			return false, fmt.Errorf("restore %s was interrupted and its previous state is not back yet: %w. Repair that and start the engine again: it finishes putting the state back. Do not remove %s: files of this server may still be in copies named *%s, and only that journal has them put back. If the disk of a registered folder is gone for good, unmount it and start the engine again",
				j.Job, err, consoleRestoreJournalPath(dataDir), j.Suffix)
		}
		return false, fmt.Errorf("restore %s was interrupted and its previous state could not be put back: %w; once that is repaired, start the engine again and it finishes putting it back. Only if it cannot be repaired: put back by hand olivares.db and the keys in %s from their *%s copies, then remove %s",
			j.Job, err, dataDir, j.Suffix, consoleRestoreJournalPath(dataDir))
	}
	if log != nil {
		log.Warn("dr: a console restore was interrupted before it finished; the state before it is back and the restore did not happen. Apply the bundle again.",
			"job", j.Job, "preserved", "*"+j.Suffix, "data_dir", dataDir)
	}
	return true, nil
}

// rollbackConsoleRestore returns dataDir to the state the journal's restore
// preserved, whichever step it stopped at. Every step is safe to repeat, so a
// rollback that is itself cut short is finished by the next start. It needs no room:
// on a full disk an earlier rollback stopped with «no space left on device» while it
// copied the preserved keys and store back, and the engine then refused to start. It
// first removes what the restore wrote (its staging folder, the folders and files it
// restored), which gives that room back, then copies each preserved file back as
// before; where a copy cannot be written, it puts the preserved file back under its
// name by a hard link and a rename, which write no data. Once the journal is gone the
// preserved copies are removed: they are back under their names. It logs the registered
// folders it does not put back, as something else is in their place (dr.RestoredFolders).
func rollbackConsoleRestore(dataDir string, j consoleRestoreJournal, log *slog.Logger) error {
	if err := rollbackConsoleRestoreFolders(dataDir, j, log); err != nil {
		return consoleRestoreFolderError{err}
	}
	previous := map[string]bool{}
	for _, name := range j.Previous {
		previous[name] = true
	}
	for _, name := range j.Keys {
		if err := validRestoredKeyName(name); err != nil {
			return err
		}
		live := filepath.Join(dataDir, name)
		if !previous[name] {
			if err := os.Remove(live); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("remove restored key %s: %w", name, err)
			}
			continue
		}
		tmp := filepath.Join(dataDir, "."+name+".rollback")
		err := dr.CopyFile(live+j.Suffix, tmp)
		if err == nil {
			err = os.Rename(tmp, live)
		}
		if err != nil {
			_ = os.Remove(tmp)
			if lerr := linkPreservedBack(live, j.Suffix); lerr != nil {
				return fmt.Errorf("put back key %s: %w; and by a link: %w", name, err, lerr)
			}
		}
	}
	db := filepath.Join(dataDir, "olivares.db")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	err := promoteSQLiteSnapshot(ctx, db+j.Suffix, db)
	cancel()
	if err != nil {
		// The restored store's write-ahead log and shared memory go first: left beside
		// the preserved store, SQLite would replay them into it.
		for _, side := range []string{"-wal", "-shm"} {
			if rerr := os.Remove(db + side); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
				return fmt.Errorf("put back the store: %w; and remove the restored olivares.db%s: %w", err, side, rerr)
			}
		}
		if lerr := linkPreservedBack(db, j.Suffix); lerr != nil {
			return fmt.Errorf("put back the store: %w; and by a link: %w", err, lerr)
		}
	}
	if !j.ErasureMarker {
		if err := os.Remove(filepath.Join(dataDir, dr.ErasureReplayMarker)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove the erasure replay marker: %w", err)
		}
	}
	// A restore put back before it committed brought no session back to stop.
	if !j.SessionsMarker {
		if err := os.Remove(filepath.Join(dataDir, dr.RestoredSessionsMarker)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove the restored sessions marker: %w", err)
		}
	}
	if err := removeConsoleRestoreJournal(dataDir); err != nil {
		return err
	}
	// The copies are back under their names: the store and the keys are the state
	// before the restore again, and a preserved name put back by a link is the live
	// file itself, which would change with it.
	_ = os.Remove(db + j.Suffix)
	for _, name := range j.Previous {
		_ = os.Remove(filepath.Join(dataDir, name) + j.Suffix)
	}
	return nil
}

// consoleRestoreFolderError is a rollback that stopped before every folder was back.
type consoleRestoreFolderError struct{ error }

func (e consoleRestoreFolderError) Unwrap() error { return e.error }

// rollbackConsoleRestoreFolders is the first part of rollbackConsoleRestore: it removes the staging
// folder, and puts back the data folders and the registered folders.
func rollbackConsoleRestoreFolders(dataDir string, j consoleRestoreJournal, log *slog.Logger) error {
	if err := checkRollbackMounts(j); err != nil {
		return err
	}
	if j.Staging != "" {
		if name := filepath.Base(j.Staging); strings.HasPrefix(name, ".dr-staging-") {
			// Only room: the restore's staging copies are not the state it preserved.
			_ = os.RemoveAll(filepath.Join(dataDir, name))
		}
	}
	data := &dr.RestoredFolders{} // the data directory's, by their paths
	defer data.Close()
	for _, f := range j.Folders {
		preserved, err := something(data, f.Dest+j.Suffix, false)
		if err != nil {
			return err
		}
		switch {
		case f.Existed && preserved:
			if err := os.RemoveAll(f.Dest); err != nil {
				return fmt.Errorf("remove restored folder %s: %w", f.Dest, err)
			}
			if err := os.Rename(f.Dest+j.Suffix, f.Dest); err != nil {
				return fmt.Errorf("put back folder %s: %w", f.Dest, err)
			}
		case !f.Existed:
			if err := os.RemoveAll(f.Dest); err != nil {
				return fmt.Errorf("remove restored folder %s: %w", f.Dest, err)
			}
		}
		// Existed and not yet moved aside: the restore never reached it.
	}
	// A log that a folder has without its database goes back in a second round: another of these
	// folders, inside it or around it, may have the database, and beside the restored one, still there,
	// the log would be taken for that one's and removed.
	folders := &dr.RestoredFolders{Dests: j.Ways}
	defer folders.Close()
	for _, logs := range []bool{false, true} {
		for _, f := range j.RegisteredFolders {
			if err := rollbackRegisteredFolder(folders, f, j.Suffix, logs); err != nil {
				return err
			}
		}
	}
	if left := folders.Left(); left != nil && log != nil {
		log.Warn("dr: a folder that an interrupted console restore wrote in is not as it was before", "job", j.Job, "err", left)
	}
	return nil
}

// linkPreservedBack puts live+suffix, the preserved copy, back as live without writing
// any data: a hard link to it, renamed over live. The preserved name stays until the
// rollback is complete, so a rollback cut short is repeated from it.
func linkPreservedBack(live, suffix string) error {
	tmp := filepath.Join(filepath.Dir(live), "."+filepath.Base(live)+".rollback")
	if err := os.Remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Link(live+suffix, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, live); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// consoleRestoreLstat looks at what is at a path; a test replaces it with a share or a disk that fails.
var consoleRestoreLstat = (*dr.RestoredFolders).Lstat

// nothingAt reports whether err, of a look at a path, says that nothing is there: the path does not
// exist, is too long, or has something else where it needs a folder. Any other error (a share that does
// not answer, a failing disk, a closed folder) does not say so. With closedIsNone it takes a folder this
// account cannot enter for one with nothing at the path: the restore could not write there either.
func nothingAt(err error, closedIsNone bool) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENAMETOOLONG) || errors.Is(err, syscall.ENOTDIR) ||
		closedIsNone && errors.Is(err, fs.ErrPermission)
}

// something reports whether there is anything at path (nothingAt).
func something(folders *dr.RestoredFolders, path string, closedIsNone bool) (bool, error) {
	_, err := consoleRestoreLstat(folders, path)
	if nothingAt(err, closedIsNone) {
		return false, nil
	}
	return err == nil, err
}

// checkRollbackMounts refuses to put the registered folders of j back while a mount point the system
// declares, with one of them in it, has nothing mounted: the folder that shows there is not the one
// the restore wrote, so nothing would be found to put back and the journal would go.
func checkRollbackMounts(j consoleRestoreJournal) error {
	var dests []dr.RestoreDestination
	for _, f := range j.RegisteredFolders {
		dests = append(dests, dr.RestoreDestination{What: "folder", Path: f.Dest, Folder: true})
	}
	var missing *dr.MissingMountError
	if err := dr.CheckRestoreMounts(dests); !errors.As(err, &missing) {
		return err
	}
	var errs []error
	for _, m := range missing.Missing {
		line := fmt.Sprintf("the registered folder %s cannot be put back: %s is a mount point in %s and is not mounted", m.Dest.Path, m.MountPoint, m.DeclaredBy)
		if m.Absent != "" {
			line += fmt.Sprintf("; the disk it names (%s) is not on this machine", m.Absent)
		}
		if m.Mount != "" {
			line += fmt.Sprintf("; mount it (%s), then start the engine again", m.Mount)
		}
		errs = append(errs, fmt.Errorf("%s; if that disk is gone for good: %s, then start the engine again", line, m.Undeclare))
	}
	return errors.Join(errs...)
}

// rollbackRegisteredFolder gives a registered folder back as the restore found it: each file
// and link it kept aside returns to its name, a database with the log it had; each one it
// wrote that was not there before is removed, and so is each folder it made, once empty; and
// each folder it gave the backup's mode takes its own again, first, as that mode may not let
// this account write in it. What another program wrote at such a name since is left, and so is
// a folder that holds something else now.
//
// Each copy and each file is looked at before it is renamed or removed: a rename or a removal
// of what is not there has other errors than «does not exist» (a read-only mount, a file where
// the bundle has a folder, a folder this account cannot enter), and an error here keeps the
// engine from starting. A path that cannot be looked at is another matter (nothingAt): a copy
// may be there, so the undo stops with the journal in place and the next start finishes it.
//
// With logs it gives back only the logs whose database f does not have, and without it all the rest.
func rollbackRegisteredFolder(folders *dr.RestoredFolders, f consoleRestoreFolder, suffix string, logs bool) error {
	existed := make(map[string]bool, len(f.Existed))
	for _, p := range f.Existed {
		existed[p] = true
	}
	listed := make(map[string]bool, len(f.Files))
	for _, p := range f.Files {
		listed[p] = true
	}
	made := append([]string(nil), f.Made...)
	sort.Slice(made, func(a, b int) bool { return len(made[a]) < len(made[b]) })
	folders.Reopen(f.Modes, made)
	remove := func(path string) error {
		if err := folders.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove %s, which the restore wrote: %w", path, err)
		}
		return nil
	}
	cleared := map[string]bool{}
	for _, p := range f.Files {
		if !filepath.IsLocal(filepath.FromSlash(p)) {
			return fmt.Errorf("the journal names %q under %s, which is not a path under it", p, f.Dest)
		}
		full := filepath.Join(f.Dest, filepath.FromSlash(p))
		if dir := filepath.Dir(full); !cleared[dir] {
			cleared[dir] = true
			at := dr.KeptPath(filepath.Join(dir, dr.UnfinishedTreeFile), suffix)
			if half, err := something(folders, at, true); err != nil {
				return err
			} else if half {
				if err := remove(at); err != nil {
					return err
				}
			}
		}
		if db := dr.SQLiteSideOf(p); db != "" && listed[db] {
			continue // with its database, below
		} else if (db != "") != logs {
			continue // in the other round
		}
		if err := rollbackRegisteredFile(folders, f, p, suffix, existed, listed, remove); err != nil {
			return err
		}
	}
	for i := len(made) - 1; i >= 0; i-- {
		_ = folders.Remove(made[i])
	}
	return nil
}

// rollbackRegisteredFile gives back the file or link p of f, and what SQLite keeps beside it when it
// is a database (dr.SQLiteSides). It looks at all of them before it changes any. A log beside a
// database the restore wrote is that database's, whoever wrote it, and goes first; the log set aside
// with this server's database returns after it. So a start that is cut here leaves neither log beside
// the other's database, and the next one can tell them apart.
func rollbackRegisteredFile(folders *dr.RestoredFolders, f consoleRestoreFolder, p, suffix string, existed, listed map[string]bool, remove func(string) error) error {
	full := filepath.Join(f.Dest, filepath.FromSlash(p))
	closedIsNone := !existed[p]
	aside, err := something(folders, dr.KeptPath(full, suffix), closedIsNone)
	if err != nil {
		return err
	}
	wrote := false
	if !aside && !existed[p] {
		if wrote, err = f.wrote(folders, p); err != nil {
			return err
		}
	}
	restoredDatabase := false
	if aside || wrote {
		if restoredDatabase, err = folders.IsSQLiteFile(full); err != nil {
			return err
		}
	}
	var gone, back []string // logs to remove, and to put back
	for _, side := range dr.SQLiteSides {
		there, err := something(folders, full+side, closedIsNone)
		if err != nil {
			return err
		}
		kept, err := something(folders, dr.KeptPath(full+side, suffix), closedIsNone)
		if err != nil {
			return err
		}
		if there && !restoredDatabase && !kept && listed[p+side] && !existed[p+side] {
			if there, err = f.wrote(folders, p+side); err != nil {
				return err
			}
		} else {
			there = there && restoredDatabase
		}
		if there {
			gone = append(gone, full+side)
		}
		if kept {
			back = append(back, full+side)
		}
	}
	for _, path := range gone {
		if err := remove(path); err != nil {
			return err
		}
	}
	if wrote {
		if err := remove(full); err != nil {
			return err
		}
	}
	if aside {
		back = append([]string{full}, back...)
	}
	for _, path := range back {
		if err := folders.Rename(dr.KeptPath(path, suffix), path); err != nil {
			return fmt.Errorf("put back %s: %w", path, err)
		}
	}
	return nil
}
