// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEngineUpdateWindowCoverage(t *testing.T) {
	t.Parallel()

	discardLog := slog.New(slog.NewTextHandler(io.Discard, nil))
	futureNow := time.Now().Add(time.Hour)

	t.Run("first_start_returns_window_and_records_binary", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()

		from, to := engineUpdateWindow(dir, futureNow, discardLog)
		if from.IsZero() || !to.Equal(futureNow) {
			t.Fatalf("first engineUpdateWindow = (%v, %v), want non-zero from and to=%v", from, to, futureNow)
		}
		if !futureNow.After(from) {
			t.Fatalf("expected to (%v) after from (%v)", to, from)
		}

		raw, err := os.ReadFile(filepath.Join(dir, engineStartRecordName))
		if err != nil {
			t.Fatalf("read %s: %v", engineStartRecordName, err)
		}
		var rec engineStartRecord
		if err := json.Unmarshal(raw, &rec); err != nil {
			t.Fatalf("unmarshal %s: %v", engineStartRecordName, err)
		}
		if rec.Version != version || rec.Size <= 0 {
			t.Fatalf("recorded start record = %+v, want version=%q and size>0", rec, version)
		}

		// Immediate second start with unchanged binary returns zero window.
		from2, to2 := engineUpdateWindow(dir, futureNow.Add(time.Minute), discardLog)
		if !from2.IsZero() || !to2.IsZero() {
			t.Fatalf("second engineUpdateWindow = (%v, %v), want zero window", from2, to2)
		}
	})

	t.Run("now_not_after_ctime_returns_zero_window", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		from, to := engineUpdateWindow(dir, time.Unix(0, 0), discardLog)
		if !from.IsZero() || !to.IsZero() {
			t.Fatalf("engineUpdateWindow with epoch now = (%v, %v), want zero window", from, to)
		}
	})

	t.Run("corrupt_or_mismatched_record_triggers_update_window", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name string
			seed string
		}{
			{name: "corrupt_json", seed: "{not-json"},
			{name: "different_version", seed: `{"version":"0.0.0-old","dev":1,"ino":2,"size":3,"ctime_ns":4}`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, engineStartRecordName), []byte(tc.seed), 0o600); err != nil {
					t.Fatalf("seed record: %v", err)
				}
				from, to := engineUpdateWindow(dir, futureNow, discardLog)
				if from.IsZero() || !to.Equal(futureNow) {
					t.Fatalf("engineUpdateWindow(%s) = (%v, %v), want non-zero from and to=%v", tc.name, from, to, futureNow)
				}
			})
		}
	})

	t.Run("unreadable_record_path_returns_zero_window", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, engineStartRecordName), 0o700); err != nil {
			t.Fatalf("mkdir at record path: %v", err)
		}
		from, to := engineUpdateWindow(dir, futureNow, discardLog)
		if !from.IsZero() || !to.IsZero() {
			t.Fatalf("engineUpdateWindow(directory record) = (%v, %v), want zero window", from, to)
		}
	})
}
