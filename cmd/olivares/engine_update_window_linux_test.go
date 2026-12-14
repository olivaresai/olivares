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
