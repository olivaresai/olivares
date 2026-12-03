// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// The sweep removes a run's directory and nothing else: a link named as a run is not
// followed out of the runs directory, and a name the engine does not mint stays.
func TestRunFilesSweepRemovesOnlyRunDirectories(t *testing.T) {
	t.Parallel()
	data := t.TempDir()
	root := filepath.Join(data, "run")
	run := filepath.Join(root, string(model.NewID()))
	outside := t.TempDir()
	write := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(run, "git-credential-1"))
	write(filepath.Join(outside, "kept"))
	write(filepath.Join(root, "notes"))
	write(filepath.Join(root, "keep-me", "file"))
	if err := os.Symlink(outside, filepath.Join(root, string(model.NewID()))); err != nil {
		t.Fatal(err)
	}
	removed, err := sweepRunRoot(root, nil)
	if removed != 1 || err == nil {
		t.Fatalf("sweep = %d, %v; want the one run directory removed and the rest named", removed, err)
	}
	if _, err := os.Stat(run); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the run's directory is still there: %v", err)
	}
	for _, kept := range []string{filepath.Join(outside, "kept"), filepath.Join(root, "notes"), filepath.Join(root, "keep-me", "file")} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("the sweep removed %s: %v", kept, err)
		}
	}
}

// TestRunSweepLeavesAnOlderEnginesLiveRuns: during a --reuse-port hand-over the engine that
// serves beside this one may be a 0.9 engine, which holds only the children's temporary root
// (<data>/tool-tmp.lock) and already keeps its live sessions' hook and MCP settings under
// <data>/run. This engine's start must remove none of them.
func TestRunSweepLeavesAnOlderEnginesLiveRuns(t *testing.T) {
	data := t.TempDir()
	live := filepath.Join(data, "run", string(model.NewID()), "pep-settings.json")
	if err := os.MkdirAll(filepath.Dir(live), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(live, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(data, "tool-tmp")
	confine.UseChildTempRoot(root)
	t.Cleanup(func() { confine.UseChildTempRoot("") })
	// The older engine's lock: flock belongs to an open file, so a second open conflicts.
	lock, err := os.OpenFile(root+".lock", os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Close() })
	m := New(WithClaudeHookPEP(data, "/bin/true"))
	m.sweepRunFiles()
	if _, err := os.Stat(live); err != nil {
		t.Fatalf("the older engine's live run lost its settings: %v", err)
	}
}
