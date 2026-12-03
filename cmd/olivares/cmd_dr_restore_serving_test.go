// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// TestDRRestoreRefusesWhileAnEngineServesTheDataDirectory: a restore beside the
// engine that has the data directory open would change its files under it. With a
// listener at the address the engine recorded, the restore says what to do and
// changes nothing; once nothing answers there, the same command runs.
func TestDRRestoreRefusesWhileAnEngineServesTheDataDirectory(t *testing.T) {
	e := newRestoreEstate(t)
	args := e.howToRestore(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	if err := writeConsoleState(e.target, consoleState{
		Version: consoleStateVersion, BootedAt: time.Now().UTC(),
		Browse: "https://" + listener.Addr().String(), Listen: listener.Addr().String(),
	}); err != nil {
		t.Fatalf("record the address a serving engine records: %v", err)
	}
	before := estateFiles(t, e.target)
	db, err := os.ReadFile(filepath.Join(e.target, "olivares.db"))
	if err != nil {
		t.Fatal(err)
	}

	for _, mode := range [][]string{nil, {"--in-place"}} {
		out, err := runDR(t, append(append([]string(nil), args...), mode...)...)
		if err == nil {
			t.Fatalf("restore %v ran beside a serving engine:\n%s", mode, out)
		}
		if got := exitcode.From(err); got != exitcode.Conflict {
			t.Errorf("restore %v: exit code = %d, want %d (the request contradicts the current state)", mode, got, exitcode.Conflict)
		}
		msg := err.Error()
		for _, want := range []string{"an engine is serving this data directory", listener.Addr().String(), "sudo systemctl stop olivares", "sudo systemctl start olivares", "nothing was changed"} {
			if !strings.Contains(msg, want) {
				t.Errorf("restore %v: the refusal does not say %q: %q", mode, want, msg)
			}
		}
		after := estateFiles(t, e.target)
		if len(after) != len(before) {
			t.Errorf("restore %v: the refused restore changed the data directory: %d entries before, %d after", mode, len(before), len(after))
		}
		if now, err := os.ReadFile(filepath.Join(e.target, "olivares.db")); err != nil || string(now) != string(db) {
			t.Errorf("restore %v: the refused restore changed the store (%v)", mode, err)
		}
	}

	_ = listener.Close()
	if out, err := runDR(t, args...); err != nil {
		t.Fatalf("the restore once the engine stopped: %v\n%s", err, out)
	}
}
