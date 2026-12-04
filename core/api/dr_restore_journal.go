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
func writeConsoleRestoreJournal(dataDir, job, suffix string, stage *consoleRestoreStage, targets []dr.TreeTarget) error {
	j := consoleRestoreJournal{Job: job, Suffix: suffix, Keys: stage.keys}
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
			continue
		}
		_, err := os.Lstat(tg.Dest)
		j.Folders = append(j.Folders, consoleRestoreTree{Dest: tg.Dest, Existed: err == nil})
	}
	raw, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dataDir, "."+ConsoleRestoreJournal+".tmp-*")
	if err != nil {
		return err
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
		return err
	}
	return syncDir(dataDir)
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
// rollback that is itself cut short is finished by the next start.
func rollbackConsoleRestore(dataDir string, j consoleRestoreJournal) error {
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
		if err := dr.CopyFile(live+j.Suffix, tmp); err != nil {
			return fmt.Errorf("put back key %s: %w", name, err)
		}
		if err := os.Rename(tmp, live); err != nil {
			_ = os.Remove(tmp)
			return fmt.Errorf("put back key %s: %w", name, err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	db := filepath.Join(dataDir, "olivares.db")
	if err := promoteSQLiteSnapshot(ctx, db+j.Suffix, db); err != nil {
		return fmt.Errorf("put back the store: %w", err)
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
	return removeConsoleRestoreJournal(dataDir)
}
