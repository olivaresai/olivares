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
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/internal/store/sqlstore"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// stopOnClaim is a store whose server is told to stop as soon as a run has saved its claim.
type stopOnClaim struct {
	store.Store
	stop context.CancelFunc
}

func (s stopOnClaim) Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	defer s.stop()
	return s.Store.Mutate(ctx, tenant, fn)
}

// The weekly restore test cut short by a stop, or by an end without warning, is recorded and
// runs again once, as the backup is.
func TestAnInterruptedRestoreTestRunsAgainOnce(t *testing.T) {
	bundle, _ := buildTestBundle(t)
	due := time.Date(2026, 10, 25, 3, 0, 0, 0, time.UTC)
	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		killed bool
	}{{"stop", false}, {"kill", true}} {
		t.Run(tc.name, func(t *testing.T) {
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
			server := func(st store.Store) *Server {
				return &Server{st: st, log: slog.New(slog.NewTextHandler(io.Discard, nil)), drSvc: newDRService(DRConfig{DataDir: dir, BackupDir: filepath.Dir(bundle), PassphraseFile: pass})}
			}
			sched := drSchedule{drProtection: drProtection{VerifyCron: "0 3 * * 0"}, LastBundle: filepath.Base(bundle)}
			if tc.killed {
				sched.LastVerify, sched.LastVerifyStatus = due.Format(time.RFC3339), drJobRunning
			}
			s := server(st)
			if err := s.saveDRSchedule(ctx, sched); err != nil {
				t.Fatal(err)
			}
			if !tc.killed {
				stopCtx, stop := context.WithCancel(ctx)
				defer stop()
				if _, err := server(stopOnClaim{st, stop}).RunDueScheduledBackup(stopCtx, due); err == nil {
					t.Fatal("a restore test the stop cut short reported no error")
				}
			}

			// The next start.
			if err := s.SeedDefaultBackupSchedule(ctx); err != nil {
				t.Fatal(err)
			}
			got := s.drSvc.scheduleSnapshot()
			if got.LastVerifyStatus != drJobFailed || got.LastVerifyFailureReason != drFailureInterrupted || got.LastVerifyError == "" {
				t.Fatalf("interrupted restore test = %+v", got.drVerificationResult)
			}
			s.InterruptedRunsSettledForTest()
			for i, want := range []string{"2026-10-25T03:10:00Z", "2026-10-25T03:10:00Z"} {
				if _, err := s.RunDueScheduledBackup(ctx, due.Add(time.Duration(10+i)*time.Minute)); err != nil {
					t.Fatal(err)
				}
				got = s.drSvc.scheduleSnapshot()
				if got.LastVerifyStatus != drJobCompleted || got.LastVerifyFailureReason != "" || got.LastVerify != want {
					t.Fatalf("restore test after tick %d = %+v, want completed at %s", i, got.drVerificationResult, want)
				}
			}
		})
	}
}
