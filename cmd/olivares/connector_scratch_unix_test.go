// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// A volume mounted at <data-dir>/tmp belongs to the account that made it: a pod's own
// folder over a data directory several servers share belongs to root. The server may
// write in it and may not change its mode, so the scratch stays there and is private
// itself. The host's /tmp is such a folder for every account but root.
func TestConnectorScratchUsesADataDirTempOfAnotherAccount(t *testing.T) {
	info, err := os.Stat("/tmp")
	if err != nil {
		t.Skip(err)
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || os.Geteuid() == 0 || int(owner.Uid) == os.Geteuid() || info.Mode().Perm() != 0o777 {
		t.Skip("needs a /tmp this account may write in and does not own")
	}
	t.Setenv("TMPDIR", "")
	dataDir := t.TempDir()
	dataTmp := filepath.Join(dataDir, "tmp")
	if err := os.Symlink("/tmp", dataTmp); err != nil {
		t.Fatal(err)
	}

	dir, err := newConnectorScratchDir(dataDir)
	if err != nil {
		t.Fatalf("newConnectorScratchDir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	if filepath.Dir(dir) != dataTmp || !strings.HasPrefix(filepath.Base(dir), "connectors-") {
		t.Fatalf("scratch dir = %q, want %s/connectors-<random>", dir, dataTmp)
	}
	if info, err = os.Stat(dir); err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o700 {
		t.Errorf("scratch mode = %#o, want 0700", got)
	}
}
