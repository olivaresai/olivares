// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// The one-time setup token is a secret and the journal is a log the adm and wheel groups read:
// when the engine's output is the stream systemd connects to the journal, the panel withholds the
// token and names the command that mints one on a terminal. Any other output, a terminal or a
// redirect, still gets it, and the Token line keeps its place for every capture of the panel.
func TestSetupTokenStaysOutOfTheJournal(t *testing.T) {
	addr := declaredConsoleAddress(t, "https://olivares.example.com", false)
	dir := t.TempDir()
	stream, err := os.Create(filepath.Join(dir, "journal-stream"))
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	var st syscall.Stat_t
	if err := syscall.Fstat(int(stream.Fd()), &st); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JOURNAL_STREAM", fmt.Sprintf("%d:%d", st.Dev, st.Ino))
	read := func(f *os.File) string {
		t.Helper()
		raw, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}

	// The engine's own path: serve's announcement goes through runAnnouncement, which observes
	// the output through a writer of its own.
	announce := func(ctx context.Context, out io.Writer, eng *engine, addr consoleAddress) error {
		return announceSetup(ctx, out, eng, addr, false)
	}
	eng := newAnnounceTestEngine(t)
	if err := runAnnouncement(context.Background(), stream, eng, addr, announce); err != nil {
		t.Fatal(err)
	}
	panel := read(stream)
	want := "first-boot --new-token --data-dir " + shellQuote(eng.dataDir)
	if strings.Contains(panel, "olst_") || !strings.Contains(panel, "=== FIRST-BOOT SETUP ===") ||
		!strings.Contains(panel, "  Token:    not printed here") || !strings.Contains(panel, want) {
		t.Fatalf("the journal's first-boot panel:\n%s", panel)
	}
	// A restart before setup: the pending panel names the same command, never a restart.
	if err := runAnnouncement(context.Background(), stream, eng, addr, announce); err != nil {
		t.Fatal(err)
	}
	pending := strings.TrimPrefix(read(stream), panel)
	if !strings.Contains(pending, "=== SETUP STILL PENDING ===") || !strings.Contains(pending, want) || strings.Contains(pending, "restart: a fresh token") {
		t.Fatalf("the journal's pending panel:\n%s", pending)
	}

	// Another descriptor is no journal: a terminal, or the unit's output redirected, gets the
	// token, at the same distance from the header.
	other, err := os.Create(filepath.Join(dir, "terminal"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := runAnnouncement(context.Background(), other, newAnnounceTestEngine(t), addr, announce); err != nil {
		t.Fatal(err)
	}
	shown := read(other)
	if !strings.Contains(shown, "  Token:    olst_") {
		t.Fatalf("a terminal's first-boot panel has no token:\n%s", shown)
	}
	if a, b := linesBetween(panel, "=== FIRST-BOOT SETUP ===", "  Token:"), linesBetween(shown, "=== FIRST-BOOT SETUP ===", "  Token:"); a != b {
		t.Errorf("the header-to-Token distance is %d in the journal and %d on a terminal", a, b)
	}
}
