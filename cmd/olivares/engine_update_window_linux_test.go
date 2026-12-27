// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The first start of a binary (no record, or the record of another binary) is a start after an
// update: the window runs from the moment the binary was put at its path to this start, and the
// binary is recorded. The next start of the same binary gives no window.
func TestTheUpdateWindowIsGivenOnceForEachNewBinary(t *testing.T) {
	dir := t.TempDir()
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	now := time.Now().Add(time.Minute)

	from, to := engineUpdateWindow(dir, now, log)
	if from.IsZero() || !to.Equal(now) || !from.Before(to) {
		t.Fatalf("first start of this binary: window [%v, %v), want one that ends at this start (%v)", from, to, now)
	}
	path := filepath.Join(dir, engineStartRecordName)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("the start was not recorded: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("record mode %v, want 0600", info.Mode().Perm())
	}
	if from, to := engineUpdateWindow(dir, now.Add(time.Minute), log); !from.IsZero() || !to.IsZero() {
		t.Fatalf("a second start of the same binary gives the window [%v, %v), want none", from, to)
	}

	var rec engineStartRecord
	raw, _ := os.ReadFile(path)
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatal(err)
	}
	rec.Ino++
	raw, _ = json.Marshal(rec)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if from, _ := engineUpdateWindow(dir, now.Add(2*time.Minute), log); from.IsZero() {
		t.Fatal("the record of another binary gives no window: a start after an update would ask nothing again")
	}
	if from, _ := engineUpdateWindow(dir, now.Add(3*time.Minute), log); !from.IsZero() {
		t.Fatal("the binary was not recorded again after an update")
	}
	if logs.Len() != 0 {
		t.Fatalf("warnings on a readable, writable record: %s", logs.String())
	}
}

// Servers that share a data directory share the record, each with a binary of its own. That another
// server started last is no update here: otherwise each start would ask again what failed since this
// server's binary was installed, weeks ago. An update of this server's own binary still counts, and so
// does a record that names no server, which an earlier version wrote.
func TestAnotherServersStartIsNoUpdateHere(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, engineStartRecordName)
	log := slog.New(slog.DiscardHandler)
	now := time.Now().Add(time.Minute)
	window := func() bool {
		from, _ := engineUpdateWindow(dir, now, log)
		return !from.IsZero()
	}
	read := func() (rec engineStartRecord) {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &rec); err != nil {
			t.Fatal(err)
		}
		return rec
	}
	write := func(rec engineStartRecord) {
		t.Helper()
		raw, _ := json.Marshal(rec)
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	window()
	mine := read()
	if mine.Server == "" {
		t.Skip("this host has no name")
	}
	for _, c := range []struct {
		name   string
		server string
		ino    uint64
		want   bool
	}{
		{"another server's binary", "another-" + mine.Server, mine.Ino + 1, false},
		{"another server, the same file", "another-" + mine.Server, mine.Ino, false},
		{"an update of this server's binary", mine.Server, mine.Ino + 1, true},
		{"this binary, no server named", "", mine.Ino, false},
		{"another binary, no server named", "", mine.Ino + 1, true},
	} {
		rec := mine
		rec.Server, rec.Ino = c.server, c.ino
		write(rec)
		if got := window(); got != c.want {
			t.Errorf("after a start of %s: a window %v, want %v", c.name, got, c.want)
		}
		if got := read(); got != mine {
			t.Errorf("after a start of %s the record is %+v, want this server's: %+v", c.name, got, mine)
		}
	}
}

// A record that cannot be read gives no window and says so: launches are never asked again on a guess.
func TestAnUnreadableStartRecordGivesNoWindow(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, engineStartRecordName), 0o700); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	from, to := engineUpdateWindow(dir, time.Now().Add(time.Minute), slog.New(slog.NewTextHandler(&logs, nil)))
	if !from.IsZero() || !to.IsZero() {
		t.Fatalf("window [%v, %v) from an unreadable record, want none", from, to)
	}
	if !strings.Contains(logs.String(), "cannot be read") {
		t.Fatalf("the unreadable record is not said: %q", logs.String())
	}
}
