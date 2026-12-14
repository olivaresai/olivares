// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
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
	// Staging is the restore's staging folder in the data directory (a copy of the live
	// store and the keys): a rollback removes it first, which gives back its room.
	Staging string `json:"staging,omitempty"`
	// RegisteredFolders are the registered folders the restore writes over, each with the
	// files it writes there: a file it replaces is kept as <file><Suffix> until the restore
	// completes (dr.TreeTarget.Keep).
	RegisteredFolders []consoleRestoreFolder `json:"registered_folders,omitempty"`
}

// consoleRestoreFolder is a registered folder a console restore writes files into: the
// bundle's files under Dest, by their path under it, those of them that existed before, and
// the folders the restore would make (Dest, the folders above it and the folders between it
// and the files) that did not.
type consoleRestoreFolder struct {
	Dest    string   `json:"dest"`
	Files   []string `json:"files"`
	Existed []string `json:"existed,omitempty"`
	Made    []string `json:"made,omitempty"`
}

// registeredFolderBefore records what a restore of tg finds before it writes.
func registeredFolderBefore(tg dr.TreeTarget) consoleRestoreFolder {
	f := consoleRestoreFolder{Dest: tg.Dest}
	absent := map[string]bool{}
	noteDirs := func(dir string) {
		for d := dir; d != filepath.Dir(d) && !absent[d]; d = filepath.Dir(d) {
			if _, err := os.Lstat(d); err == nil {
				return
			}
			absent[d] = true
			f.Made = append(f.Made, d)
		}
	}
	noteDirs(tg.Dest)
	for _, file := range tg.Tree.Files {
		f.Files = append(f.Files, file.Path)
		full := filepath.Join(tg.Dest, filepath.FromSlash(file.Path))
		if _, err := os.Lstat(full); err == nil {
			f.Existed = append(f.Existed, file.Path)
		}
		noteDirs(filepath.Dir(full))
	}
	return f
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
// fsync of the data directory.
func writeConsoleRestoreJournal(dataDir, job, suffix string, stage *consoleRestoreStage, targets []dr.TreeTarget) (consoleRestoreJournal, error) {
	j := consoleRestoreJournal{Job: job, Suffix: suffix, Keys: stage.keys, Staging: filepath.Base(stage.dir)}
	for _, name := range stage.keys {
		if stage.previous[name] {
			j.Previous = append(j.Previous, name)
		}
	}
	if _, err := os.Lstat(filepath.Join(dataDir, dr.ErasureReplayMarker)); err == nil {
		j.ErasureMarker = true
	}
	if _, err := os.Lstat(filepath.Join(dataDir, dr.RestoredSessionsMarker)); err == nil {
		j.SessionsMarker = true
	}
	for _, tg := range targets {
		if tg.Tree.Kind != dr.TreeKindData {
			j.RegisteredFolders = append(j.RegisteredFolders, registeredFolderBefore(tg))
			continue
		}
		_, err := os.Lstat(tg.Dest)
		j.Folders = append(j.Folders, consoleRestoreTree{Dest: tg.Dest, Existed: err == nil})
	}
	raw, err := json.MarshalIndent(j, "", "  ")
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
	if _, err := os.Lstat(consoleRestoreJournalPath(dataDir)); errors.Is(err, fs.ErrNotExist) {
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
	raw, err := os.ReadFile(consoleRestoreJournalPath(dataDir))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var j consoleRestoreJournal
	if err := json.Unmarshal(raw, &j); err != nil || j.Job == "" || j.Suffix == "" {
		return false, fmt.Errorf("the console restore journal %s cannot be read (%v); put back olivares.db and the keys from their *.pre-restore-* copies in %s by hand, then remove it",
			consoleRestoreJournalPath(dataDir), err, dataDir)
	}
	if err := rollbackConsoleRestore(dataDir, j); err != nil {
		return false, fmt.Errorf("restore %s was interrupted and its previous state could not be put back: %w; put back olivares.db and the keys from their *%s copies in %s by hand, then remove %s",
			j.Job, err, j.Suffix, dataDir, consoleRestoreJournalPath(dataDir))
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
// preserved copies are removed: they are back under their names.
func rollbackConsoleRestore(dataDir string, j consoleRestoreJournal) error {
	if j.Staging != "" {
		if name := filepath.Base(j.Staging); strings.HasPrefix(name, ".dr-staging-") {
			// Only room: the restore's staging copies are not the state it preserved.
			_ = os.RemoveAll(filepath.Join(dataDir, name))
		}
	}
	for _, f := range j.Folders {
		_, preserved := os.Lstat(f.Dest + j.Suffix)
		switch {
		case f.Existed && preserved == nil:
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
	for _, f := range j.RegisteredFolders {
		if err := rollbackRegisteredFolder(f, j.Suffix); err != nil {
			return err
		}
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

// rollbackRegisteredFolder gives a registered folder back as the restore found it: each
// file it kept aside returns to its name, each file it wrote that was not there before
// is removed, and so is each folder it made, once empty. A folder that holds something
// else now is left.
func rollbackRegisteredFolder(f consoleRestoreFolder, suffix string) error {
	existed := make(map[string]bool, len(f.Existed))
	for _, p := range f.Existed {
		existed[p] = true
	}
	for _, p := range f.Files {
		if !filepath.IsLocal(filepath.FromSlash(p)) {
			return fmt.Errorf("the journal names %q under %s, which is not a path under it", p, f.Dest)
		}
		full := filepath.Join(f.Dest, filepath.FromSlash(p))
		if _, err := os.Lstat(full + suffix); err == nil {
			if err := os.Rename(full+suffix, full); err != nil {
				return fmt.Errorf("put back %s: %w", full, err)
			}
			continue
		}
		if !existed[p] {
			if err := os.Remove(full); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("remove %s, which the restore wrote: %w", full, err)
			}
		}
	}
	made := append([]string(nil), f.Made...)
	sort.Slice(made, func(a, b int) bool { return len(made[a]) > len(made[b]) })
	for _, d := range made {
		_ = os.Remove(d)
	}
	return nil
}
