// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

func openJobJournalRoot(t *testing.T, dir string) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatalf("os.OpenRoot: %v", err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}

func TestJobJournalSaveRecoverAndProgressCoverage(t *testing.T) {
	t.Run("save rejects nil files and oversized records, and persists valid records", func(t *testing.T) {
		tenant := model.NewTenantID()
		id := model.NewID()
		valid := &savedJob{
			Job: Job{
				ID:        id,
				Driver:    "codex",
				Version:   "1.0.0",
				State:     "succeeded",
				CreatedAt: time.Now().UTC(),
				UpdatedAt: time.Now().UTC(),
			},
			Tenant: tenant,
		}

		noFiles := &Module{jobs: map[model.ID]*savedJob{}}
		if err := noFiles.save(valid); err == nil || !strings.Contains(err.Error(), "unavailable") {
			t.Fatalf("nil files save err = %v, want unavailable", err)
		}

		dir := t.TempDir()
		m := &Module{files: openJobJournalRoot(t, dir), jobs: map[model.ID]*savedJob{}}

		oversized := *valid
		oversized.Receipt = strings.Repeat("a", maxJournalBytes+16)
		if err := m.save(&oversized); err == nil || !strings.Contains(err.Error(), "exceeds its bound") {
			t.Fatalf("oversized save err = %v, want exceeds its bound", err)
		}

		if err := m.save(valid); err != nil {
			t.Fatalf("save valid: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, id.String()+".json")); err != nil {
			t.Fatalf("expected persisted journal file: %v", err)
		}
	})

	t.Run("recover restores succeeded jobs, interrupts running jobs, and ignores temp files", func(t *testing.T) {
		for _, readOnly := range []bool{false, true} {
			name := "read-write"
			if readOnly {
				name = "read-only"
			}
			t.Run(name, func(t *testing.T) {
				dir := t.TempDir()
				tenant := model.NewTenantID()
				doneID := model.NewID()
				runID := model.NewID()

				writer := &Module{files: openJobJournalRoot(t, dir), jobs: map[model.ID]*savedJob{}}
				if err := writer.save(&savedJob{
					Job:    Job{ID: doneID, Driver: "claude", State: "succeeded"},
					Tenant: tenant,
				}); err != nil {
					t.Fatalf("save succeeded job: %v", err)
				}
				if err := writer.save(&savedJob{
					Job:    Job{ID: runID, Driver: "codex", State: "running"},
					Tenant: tenant,
				}); err != nil {
					t.Fatalf("save running job: %v", err)
				}
				// Interrupted temp file must be preserved and ignored by recover.
				tmpPath := filepath.Join(dir, runID.String()+".leftover.tmp")
				if err := os.WriteFile(tmpPath, []byte("partial"), 0o600); err != nil {
					t.Fatalf("write temp file: %v", err)
				}

				m := &Module{
					files:    openJobJournalRoot(t, dir),
					jobs:     map[model.ID]*savedJob{},
					readOnly: readOnly,
				}
				if err := m.recover(); err != nil {
					t.Fatalf("recover: %v", err)
				}
				if len(m.jobs) != 2 {
					t.Fatalf("recovered %d jobs, want 2", len(m.jobs))
				}
				if m.jobs[doneID].State != "succeeded" {
					t.Errorf("done job state = %q, want succeeded", m.jobs[doneID].State)
				}
				if m.jobs[runID].State != "interrupted" {
					t.Errorf("running job state = %q, want interrupted", m.jobs[runID].State)
				}
				if !strings.Contains(m.jobs[runID].Error, "server stopped") {
					t.Errorf("interrupted job error = %q", m.jobs[runID].Error)
				}

				// Check on-disk state matches readOnly behavior.
				raw, err := os.ReadFile(filepath.Join(dir, runID.String()+".json"))
				if err != nil {
					t.Fatalf("read running job file: %v", err)
				}
				var onDisk savedJob
				if err := json.Unmarshal(raw, &onDisk); err != nil {
					t.Fatalf("unmarshal on-disk job: %v", err)
				}
				wantDiskState := "interrupted"
				if readOnly {
					wantDiskState = "running"
				}
				if onDisk.State != wantDiskState {
					t.Errorf("on-disk state = %q, want %q", onDisk.State, wantDiskState)
				}
			})
		}
	})

	t.Run("recover rejects malformed journal entries", func(t *testing.T) {
		validID := model.NewID()
		otherID := model.NewID()
		tenant := model.NewTenantID()

		mismatchRaw, _ := json.Marshal(savedJob{Job: Job{ID: otherID, State: "succeeded"}, Tenant: tenant})
		zeroTenantRaw, _ := json.Marshal(savedJob{Job: Job{ID: validID, State: "succeeded"}})

		cases := []struct {
			name    string
			file    string
			content []byte
			wantErr string
		}{
			{
				name:    "non-ID json filename",
				file:    "not-an-id.json",
				content: []byte("{}"),
				wantErr: "invalid job journal entry",
			},
			{
				name:    "invalid json content",
				file:    validID.String() + ".json",
				content: []byte("{bad"),
				wantErr: "invalid job journal record",
			},
			{
				name:    "mismatched job ID inside record",
				file:    validID.String() + ".json",
				content: mismatchRaw,
				wantErr: "invalid job journal record",
			},
			{
				name:    "zero tenant ID inside record",
				file:    validID.String() + ".json",
				content: zeroTenantRaw,
				wantErr: "invalid job journal record",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, tc.file), tc.content, 0o600); err != nil {
					t.Fatalf("write %s: %v", tc.file, err)
				}
				m := &Module{files: openJobJournalRoot(t, dir), jobs: map[model.ID]*savedJob{}}
				err := m.recover()
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("recover err = %v, want substring %q", err, tc.wantErr)
				}
			})
		}
	})

	t.Run("progressWriter appends, truncates at 16 KiB, and surfaces journal errors", func(t *testing.T) {
		dir := t.TempDir()
		j := &savedJob{
			Job:    Job{ID: model.NewID(), Driver: "codex", State: "running"},
			Tenant: model.NewTenantID(),
		}
		m := &Module{files: openJobJournalRoot(t, dir), jobs: map[model.ID]*savedJob{}}
		pw := progressWriter{m: m, j: j}

		chunk := strings.Repeat("x", 10<<10)
		if n, err := pw.Write([]byte(chunk)); err != nil || n != len(chunk) {
			t.Fatalf("first Write: n=%d err=%v", n, err)
		}
		tail := strings.Repeat("y", 10<<10)
		if n, err := pw.Write([]byte(tail)); err != nil || n != len(tail) {
			t.Fatalf("second Write: n=%d err=%v", n, err)
		}
		if len(j.Progress) != 16<<10 {
			t.Fatalf("Progress length = %d, want %d", len(j.Progress), 16<<10)
		}
		if !strings.HasSuffix(j.Progress, tail) {
			t.Error("expected Progress to retain the newest tail")
		}
		if j.Error != "" {
			t.Fatalf("unexpected Error on healthy journal: %q", j.Error)
		}

		// When journal saving fails, progressWriter records a visible Error.
		m.files = nil
		if _, err := pw.Write([]byte("more")); err != nil {
			t.Fatalf("Write with unavailable journal returned error: %v", err)
		}
		if !strings.Contains(j.Error, "Progress could not be retained") {
			t.Fatalf("expected journal error on job, got %q", j.Error)
		}
	})
}
