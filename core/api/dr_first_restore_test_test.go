// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/internal/store/sqlstore"
	"github.com/olivaresai/olivares/core/store"
)

// A restore test that comes due with no backup to test is a failure only when a backup was due.
func TestDRWeeklyVerificationWithNoBackupFailsOnlyWhenOneWasDue(t *testing.T) {
	ctx := context.Background()
	bundle, _ := buildTestBundle(t)
	sunday := time.Date(2026, 10, 25, 3, 0, 0, 0, time.UTC)
	seeded := drSchedule{
		drProtection: drProtection{VerifyCron: "0 3 * * 0"},
		Enabled:      true, Cron: "0 2 * * *",
		Since: "2026-10-25T02:30:00Z",
	}
	server := func(t *testing.T, sched drSchedule) *Server {
		t.Helper()
		dir := t.TempDir()
		st, err := sqlstore.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: filepath.Join(dir, "olivares.db")}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		if err := st.System(ctx, func(sys store.SystemScope) error { _, err := sys.EnsureSystemTenant(ctx); return err }); err != nil {
			t.Fatal(err)
		}
		pass := filepath.Join(dir, "pass")
		if err := os.WriteFile(pass, []byte("correct horse battery staple"), 0o600); err != nil {
			t.Fatal(err)
		}
		s := &Server{st: st, log: slog.New(slog.NewTextHandler(io.Discard, nil)), drSvc: newDRService(DRConfig{DataDir: dir, BackupDir: filepath.Dir(bundle), PassphraseFile: pass})}
		if err := s.saveDRSchedule(ctx, sched); err != nil {
			t.Fatal(err)
		}
		return s
	}

	t.Run("none was due yet: it waits and runs after the first one", func(t *testing.T) {
		s := server(t, seeded)
		for i := range 3 {
			if _, err := s.RunDueScheduledBackup(ctx, sunday.Add(time.Duration(i)*time.Minute)); err != nil {
				t.Fatalf("tick %d: %v", i, err)
			}
		}
		got := s.drSvc.scheduleSnapshot()
		if got.LastVerify != "" || got.LastVerifyStatus != "" || got.LastVerifyError != "" {
			t.Fatalf("restore test with nothing to test yet = %+v, want none recorded", got.drVerificationResult)
		}

		got.LastRun, got.LastRunStatus, got.LastBundle = "2026-10-26T02:00:00Z", drJobCompleted, filepath.Base(bundle)
		if err := s.saveDRSchedule(ctx, got); err != nil {
			t.Fatal(err)
		}
		if _, err := s.RunDueScheduledBackup(ctx, sunday.Add(23*time.Hour+time.Minute)); err != nil {
			t.Fatal(err)
		}
		if got = s.drSvc.scheduleSnapshot(); got.LastVerifyStatus != drJobCompleted || got.LastVerifyBundle != filepath.Base(bundle) {
			t.Fatalf("restore test after the first backup = %+v, want completed on its bundle", got.drVerificationResult)
		}
	})

	// What a 1.0.5 server stored on that Sunday.
	stored := seeded
	stored.LastVerify, stored.LastVerifyStatus, stored.LastVerifyError = "2026-10-25T03:00:00Z", drJobFailed, "no completed scheduled backup to verify"

	t.Run("an earlier release recorded it as failed: it is not shown", func(t *testing.T) {
		s := server(t, stored)
		if _, err := s.RunDueScheduledBackup(ctx, sunday.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		if got := s.drSvc.scheduleSnapshot(); got.LastVerify != "" || got.LastVerifyStatus != "" || got.LastVerifyError != "" {
			t.Fatalf("stored false failure = %+v, want none shown", got.drVerificationResult)
		}
	})

	t.Run("an earlier release recorded it as failed: after the first backup it gets a result", func(t *testing.T) {
		sched := stored
		sched.LastRun, sched.LastRunStatus, sched.LastBundle = "2026-10-26T02:00:00Z", drJobCompleted, filepath.Base(bundle)
		s := server(t, sched)
		if _, err := s.RunDueScheduledBackup(ctx, sunday.Add(24*time.Hour)); err != nil {
			t.Fatal(err)
		}
		if got := s.drSvc.scheduleSnapshot(); got.LastVerifyStatus != drJobCompleted || got.LastVerifyBundle != filepath.Base(bundle) {
			t.Fatalf("restore test after the update = %+v, want completed on the first bundle", got.drVerificationResult)
		}
	})

	for name, change := range map[string]func(*drSchedule){
		"a backup was due by its schedule": func(d *drSchedule) { d.Since = "2026-10-24T12:00:00Z" },
		"a backup had run and failed":      func(d *drSchedule) { d.LastRun, d.LastRunStatus = "2026-10-25T02:45:00Z", drJobFailed },
		"the backups are off":              func(d *drSchedule) { d.Enabled = false },
		"the test failed on a bundle":      func(d *drSchedule) { d.LastVerifyError = "verify scheduled backup: ledger continuity failed" },
	} {
		t.Run("a stored failure stays when "+name, func(t *testing.T) {
			sched := stored
			change(&sched)
			s := server(t, sched)
			if err := s.loadDRSchedule(ctx, false); err != nil {
				t.Fatal(err)
			}
			if got := s.drSvc.scheduleSnapshot(); got.LastVerifyStatus != drJobFailed || got.LastVerifyError != sched.LastVerifyError {
				t.Fatalf("stored failure = %+v, want it kept", got.drVerificationResult)
			}
		})
	}

	for name, change := range map[string]func(*drSchedule){
		"the first backup failed": func(d *drSchedule) {
			d.Since = "2026-10-24T12:00:00Z"
			d.LastRun, d.LastRunStatus, d.LastRunError = "2026-10-25T02:00:00Z", drJobFailed, "disk full"
		},
		"the backups are off": func(d *drSchedule) { d.Enabled = false },
	} {
		t.Run(name+": it fails", func(t *testing.T) {
			sched := seeded
			change(&sched)
			s := server(t, sched)
			_, err := s.RunDueScheduledBackup(ctx, sunday)
			if err == nil || !strings.Contains(err.Error(), "no completed scheduled backup to verify") {
				t.Fatalf("restore test with no backup = %v, want its failure", err)
			}
			if got := s.drSvc.scheduleSnapshot(); got.LastVerifyStatus != drJobFailed || got.LastVerifyError == "" {
				t.Fatalf("restore test with no backup = %+v, want failed", got.drVerificationResult)
			}
		})
	}
}
