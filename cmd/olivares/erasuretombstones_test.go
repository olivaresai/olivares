// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/store"
	complianceschema "github.com/olivaresai/olivares/modules/schema/compliance"
)

// Tombstones copied to another host without their key cannot be opened by a new
// key: Key refuses, names the missing file and mints nothing.
func TestErasureTombstoneKeyRefusesToMintBesideTombstones(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, erasureTombstoneFile), []byte(`{"tenant":"t"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l := &erasureTombstoneLog{dir: dir}
	if _, err := l.Key(); err == nil || !strings.Contains(err.Error(), erasureTombstoneKeyFile) {
		t.Fatalf("Key beside tombstones without a key = %v, want an error naming %s", err, erasureTombstoneKeyFile)
	}
	if _, err := os.Stat(filepath.Join(dir, erasureTombstoneKeyFile)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("key file after the refusal: %v, want none minted", err)
	}

	// The first erasure of a data dir still mints the key.
	fresh := &erasureTombstoneLog{dir: t.TempDir()}
	if k, err := fresh.Key(); err != nil || len(k) != 32 {
		t.Fatalf("Key on a fresh data dir = %d bytes err=%v, want a new 32-byte key", len(k), err)
	}
}

// A restore with no tombstone file says so, so an operator who restored on
// another host without copying it sees why nothing was reapplied.
func TestErasureReplayNamesAnAbsentTombstoneFile(t *testing.T) {
	dir := t.TempDir()
	if err := dr.MarkErasureReplay(dir); err != nil {
		t.Fatal(err)
	}
	records := complianceschema.NewRecords(nil, nil, nil, &erasureTombstoneLog{dir: dir})
	var said []string
	if err := replayErasures(context.Background(), records, dir, func(l string) { said = append(said, l) }); err != nil {
		t.Fatal(err)
	}
	want := "erasure replay: no erasure tombstones in " + dir
	if !slices.Contains(said, want) {
		t.Fatalf("said = %q, want %q", said, want)
	}
}

// unclearedFiles is a store whose own files cannot be cleared of what was erased until err is nil.
type unclearedFiles struct {
	store.ErasedSpaceReclaimer
	err error
}

func (u *unclearedFiles) ReclaimErasedSpace(context.Context) error { return u.err }

// The person is out of every table, but what the replay deleted may still be readable in the
// database's own files. The replay says so and leaves its marker without stopping the start, and
// the start that clears the files removes it.
func TestErasureReplayKeepsItsMarkerUntilTheFilesAreCleared(t *testing.T) {
	prevVersion := version
	version = "1.9.0" // the DR manifest refuses an unstamped producer (TestDRBackupVerifyRestoreCLI)
	t.Cleanup(func() { version = prevVersion })
	e := newErasedEstate(t, eraseAsStored)
	prepareCompositionTestBoot(t)
	defer prepareCompositionTestBoot(t)
	ctx := context.Background()
	eng, err := drBoot(ctx, drFlags{dataDir: e.dir, engineKind: "sqlite"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()
	if err := dr.MarkErasureReplay(e.dir); err != nil {
		t.Fatal(err)
	}
	files := &unclearedFiles{err: errors.New("something else is reading the database")}
	eng.erasureRecords.UseErasedSpace(files)
	replay := func() string {
		t.Helper()
		var said []string
		if err := replayErasures(ctx, eng.erasureRecords, e.dir, func(l string) { said = append(said, l) }); err != nil {
			t.Fatalf("the replay stops the start: %v", err)
		}
		return strings.Join(said, "\n")
	}
	marker := filepath.Join(e.dir, dr.ErasureReplayMarker)

	if said := replay(); !strings.Contains(said, "may still be readable in the database's own files (something else is reading the database)") ||
		!strings.Contains(said, "the next start tries to clear them again") {
		t.Errorf("the replay does not say what is left to do:\n%s", said)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("the marker went while the files are not cleared: %v", err)
	}
	files.err = nil
	if said := replay(); strings.Contains(said, "readable") {
		t.Errorf("the replay that cleared the files says otherwise:\n%s", said)
	}
	if _, err := os.Stat(marker); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the marker is still there after the files were cleared: %v", err)
	}
}

// An in-place restore replays the erasures in a staging directory and then promotes the store: a
// marker the replay left there goes with the store it speaks of.
func TestPromotingAStagedRestoreTakesItsReplayMarkerAlong(t *testing.T) {
	for _, pending := range []bool{true, false} {
		staging, live := t.TempDir(), t.TempDir()
		if err := os.WriteFile(filepath.Join(staging, "olivares.db"), []byte("the restored store"), 0o600); err != nil {
			t.Fatal(err)
		}
		if pending {
			if err := dr.MarkErasureReplay(staging); err != nil {
				t.Fatal(err)
			}
		}
		staged, err := dr.StageFiles(staging, live, promotedNames(staging, &dr.Manifest{}))
		if err != nil {
			t.Fatal(err)
		}
		defer staged.Close()
		if err := staged.Promote(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(live, "olivares.db")); err != nil {
			t.Fatalf("the store was not promoted: %v", err)
		}
		if _, err := os.Stat(filepath.Join(live, dr.ErasureReplayMarker)); (err == nil) != pending {
			t.Errorf("a marker in the live directory after a staged replay that left one = %t: %v", pending, err)
		}
	}
}
