// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
)

func dataownerWriteCoverageCmd() (*cobra.Command, *bytes.Buffer) {
	root := &cobra.Command{Use: "olivares"}
	sub := &cobra.Command{Use: "license"}
	leaf := &cobra.Command{Use: "install"}
	root.AddCommand(sub)
	sub.AddCommand(leaf)
	var stderr bytes.Buffer
	leaf.SetErr(&stderr)
	return leaf, &stderr
}

func TestDataownerWriteCoverage_WriteIntoDataDir(t *testing.T) {
	t.Run("owned_dir_runs_write_and_propagates_result", func(t *testing.T) {
		dir := t.TempDir()
		cmd, _ := dataownerWriteCoverageCmd()
		var called bool
		if err := writeIntoDataDir(cmd, dir, func() error {
			called = true
			return os.WriteFile(filepath.Join(dir, "written.txt"), []byte("ok"), 0o600)
		}); err != nil {
			t.Fatalf("writeIntoDataDir: %v", err)
		}
		if !called {
			t.Fatal("write callback was not invoked")
		}

		wantErr := errors.New("write failed")
		err := writeIntoDataDir(cmd, dir, func() error { return wantErr })
		if !errors.Is(err, wantErr) {
			t.Fatalf("writeIntoDataDir err = %v, want %v", err, wantErr)
		}
	})

	t.Run("non_root_mismatch_refuses_before_write", func(t *testing.T) {
		dir := t.TempDir()
		otherUID := os.Geteuid() + 1
		otherGID := os.Getegid() + 1
		restore := dataowner.SetTestHost(dataowner.Host{
			AsRoot:   func() bool { return false },
			DirOwner: func(string) (int, int, error) { return otherUID, otherGID, nil },
		})
		t.Cleanup(restore)

		cmd, _ := dataownerWriteCoverageCmd()
		var called bool
		err := writeIntoDataDir(cmd, dir, func() error {
			called = true
			return nil
		})
		if err == nil {
			t.Fatal("writeIntoDataDir succeeded for mismatched non-root account, want error")
		}
		if called {
			t.Fatal("write callback must not be invoked when Begin refuses")
		}
		if !strings.Contains(err.Error(), "olivares license install") {
			t.Fatalf("refusal error %q does not mention command path", err.Error())
		}
	})

	t.Run("root_handover_gives_newly_written_file", func(t *testing.T) {
		dir := t.TempDir()
		otherUID := os.Geteuid() + 1
		otherGID := os.Getegid() + 1
		var gave atomic.Int32
		restore := dataowner.SetTestHost(dataowner.Host{
			AsRoot:   func() bool { return true },
			DirOwner: func(string) (int, int, error) { return otherUID, otherGID, nil },
			Give: func(_ *os.Root, _ string, uid, gid int) error {
				if uid != otherUID || gid != otherGID {
					t.Errorf("Give got (%d, %d), want (%d, %d)", uid, gid, otherUID, otherGID)
				}
				gave.Add(1)
				return nil
			},
		})
		t.Cleanup(restore)

		cmd, _ := dataownerWriteCoverageCmd()
		if err := writeIntoDataDir(cmd, dir, func() error {
			return os.WriteFile(filepath.Join(dir, "new-entry.txt"), []byte("data"), 0o600)
		}); err != nil {
			t.Fatalf("writeIntoDataDir(root handover): %v", err)
		}
		if gave.Load() == 0 {
			t.Fatal("expected Give to be called for newly written file")
		}
	})
}

func TestDataownerWriteCoverage_RefuseDataDirWriter(t *testing.T) {
	t.Run("owned_and_missing_dirs_allowed", func(t *testing.T) {
		cmd, _ := dataownerWriteCoverageCmd()
		cases := []struct {
			name string
			dir  string
		}{
			{name: "owned_existing_dir", dir: t.TempDir()},
			{name: "missing_dir", dir: filepath.Join(t.TempDir(), "missing")},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if err := refuseDataDirWriter(cmd, tc.dir); err != nil {
					t.Fatalf("refuseDataDirWriter(%q): %v", tc.dir, err)
				}
			})
		}
	})

	t.Run("non_root_mismatch_refused_with_command_path", func(t *testing.T) {
		dir := t.TempDir()
		otherUID := os.Geteuid() + 1
		otherGID := os.Getegid() + 1
		restore := dataowner.SetTestHost(dataowner.Host{
			AsRoot:   func() bool { return false },
			DirOwner: func(string) (int, int, error) { return otherUID, otherGID, nil },
		})
		t.Cleanup(restore)

		cmd, _ := dataownerWriteCoverageCmd()
		err := refuseDataDirWriter(cmd, dir)
		if err == nil {
			t.Fatal("refuseDataDirWriter succeeded for mismatched non-root account, want error")
		}
		if !strings.Contains(err.Error(), "olivares license install") {
			t.Fatalf("refusal error %q does not mention command path", err.Error())
		}
	})
}
