// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package dataowner

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestFinishSyncsGivenFilesAndParentDirsInOrderAndFailsOnCut verifies A1:
// Handover.Finish gives each newly created file/directory to the data directory's account,
// syncs every given non-symlink entry, and syncs every affected parent directory before reporting
// success. A simulated failure (power cut / I/O error) at Give, SyncFile, or SyncDir prevents
// Finish from reporting success.
func TestFinishSyncsGivenFilesAndParentDirsInOrderAndFailsOnCut(t *testing.T) {
	t.Run("exact order Give -> SyncFile -> SyncDir", func(t *testing.T) {
		dir := t.TempDir()
		var steps []string
		t.Cleanup(SetTestHost(Host{
			AsRoot:   func() bool { return true },
			DirOwner: func(string) (int, int, error) { return 64042, 64043, nil },
			Give: func(_ *os.Root, name string, uid, gid int) error {
				steps = append(steps, "give:"+name)
				return nil
			},
			SyncFile: func(_ *os.Root, name string) error {
				steps = append(steps, "syncfile:"+name)
				return nil
			},
			SyncDir: func(_ *os.Root, d string) error {
				steps = append(steps, "syncdir:"+d)
				return nil
			},
		}))

		h, err := Begin(dir, "olivares license install …")
		if err != nil || h == nil {
			t.Fatalf("Begin = %v, %v", h, err)
		}
		write(t, filepath.Join(dir, "license.key"))
		write(t, filepath.Join(dir, "public", "license.changed"))
		if err := h.Finish(nil, nil); err != nil {
			t.Fatalf("Finish: %v", err)
		}

		// Every given file must be followed immediately by its SyncFile, and SyncDir must follow
		// all Give/SyncFile steps for both "." and "public".
		wantOrder := []string{
			"give:license.key",
			"syncfile:license.key",
			"give:public",
			"syncfile:public",
			"give:public/license.changed",
			"syncfile:public/license.changed",
			"syncdir:.",
			"syncdir:public",
		}
		if !slices.Equal(steps, wantOrder) {
			t.Fatalf("steps =\n  %v\nwant:\n  %v", steps, wantOrder)
		}
	})

	for _, cutAt := range []string{"give", "syncfile", "syncdir"} {
		t.Run("cut_at_"+cutAt, func(t *testing.T) {
			dir := t.TempDir()
			boom := errors.New("simulated power cut at " + cutAt)
			t.Cleanup(SetTestHost(Host{
				AsRoot:   func() bool { return true },
				DirOwner: func(string) (int, int, error) { return 64042, 64043, nil },
				Give: func(_ *os.Root, name string, uid, gid int) error {
					if cutAt == "give" && name == "license.key" {
						return boom
					}
					return nil
				},
				SyncFile: func(_ *os.Root, name string) error {
					if cutAt == "syncfile" && name == "license.key" {
						return boom
					}
					return nil
				},
				SyncDir: func(_ *os.Root, d string) error {
					if cutAt == "syncdir" && d == "." {
						return boom
					}
					return nil
				},
			}))

			h, err := Begin(dir, "olivares license install …")
			if err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(dir, "license.key"))
			err = h.Finish(nil, nil)
			if !errors.Is(err, boom) {
				t.Fatalf("cut at %s: Finish = %v, want error wrapping %v", cutAt, err, boom)
			}
		})
	}
}

// TestMatchDirOwnerChownsBeforeSyncAndRename verifies A1: MatchDirOwner assigns the target
// directory's owner to a staged temp file before it is synced and renamed into place.
func TestMatchDirOwnerChownsBeforeSyncAndRename(t *testing.T) {
	dir := t.TempDir()
	var got [2]int
	t.Cleanup(SetTestHost(Host{
		AsRoot:   func() bool { return true },
		DirOwner: func(string) (int, int, error) { return 997, 996, nil },
		ChownFile: func(_ *os.File, uid, gid int) error {
			got = [2]int{uid, gid}
			return nil
		},
	}))
	tmp, err := os.CreateTemp(dir, ".license.key.tmp-*")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()
	if err := MatchDirOwner(tmp, filepath.Join(dir, "license.key")); err != nil {
		t.Fatalf("MatchDirOwner: %v", err)
	}
	if got != [2]int{997, 996} {
		t.Fatalf("MatchDirOwner chowned to %v, want [997 996]", got)
	}
	if !strings.HasPrefix(filepath.Base(tmp.Name()), ".license.key.tmp-") {
		t.Fatalf("unexpected temp name %s", tmp.Name())
	}
}
