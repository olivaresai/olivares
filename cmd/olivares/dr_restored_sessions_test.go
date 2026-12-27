// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The first start after a restore stops the sessions the backup brought back, and resumes none by
// itself. After dr restore --in-place it did not: the marker it reads was written in the staging
// folder, which goes with the restore.
func TestTheStartAfterEveryRestoreStopsTheRestoredSessions(t *testing.T) {
	stampedDRVersion(t)
	pf := drEntriesPassphrase(t)
	ctx := context.Background()
	src := t.TempDir()
	prepareCompositionTestBoot(t)
	eng, err := boot(ctx, bootConfig{DataDir: src, Engine: "sqlite", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	var tenant model.TenantID
	if err := eng.store.System(ctx, func(sys store.SystemScope) error {
		org, err := sys.CreateOrg(ctx, model.Org{Name: "Acme", Slug: "acme", Status: model.StatusActive})
		tenant = org.TenantID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// One still open when the backup was taken, and one the engine's own stop had ended.
	runs := map[string]string{model.NewID().String(): "running", model.NewID().String(): "stopped"}
	if err := eng.store.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext("sessions.run")
		if err != nil {
			return err
		}
		for ref, state := range runs {
			row := model.Record{
				"run_ref": ref, "transport": "stream-json", "permission_mode": "default", "isolation": "native",
				"state": state, "last_event_seq": int64(0), "agent_ref": "agent:restored",
			}
			if state == "stopped" {
				row["reason"] = "the engine stopped; resume the session to continue"
			}
			if _, err := repo.Create(ctx, row); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(t.TempDir(), "estate.drbundle")
	if out, err := runDR(t, "backup", "--data-dir", src, "--engine", "sqlite", "--out", bundle, "--passphrase-file", pf); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}

	for _, mode := range []string{"", "--force", "--in-place"} {
		t.Run("restore "+mode, func(t *testing.T) {
			dst := t.TempDir()
			args := []string{"restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf}
			if mode != "" {
				seedDataDir(t, dst)
				args = append(args, mode, "--operator", "IT", "--reason", "restore the sessions")
			}
			if out, err := runDR(t, args...); err != nil {
				t.Fatalf("restore: %v\n%s", err, out)
			}
			marker := filepath.Join(dst, dr.RestoredSessionsMarker)
			if _, err := os.Lstat(marker); err != nil {
				t.Errorf("the restore left no word that its sessions are to be stopped: %v", err)
			}
			prepareCompositionTestBoot(t)
			restarted, err := boot(ctx, bootConfig{DataDir: dst, Engine: "sqlite", Version: "test", ServeMode: true})
			if err != nil {
				t.Fatalf("the first start after the restore: %v", err)
			}
			defer func() { _ = restarted.Close() }()
			if err := restarted.store.View(ctx, tenant, func(sc store.Scope) error {
				repo, err := sc.Ext("sessions.run")
				if err != nil {
					return err
				}
				rows, _, err := repo.List(ctx, model.Query{Limit: 10})
				if len(rows) != len(runs) {
					t.Errorf("the restored store holds %d sessions, want %d", len(rows), len(runs))
				}
				for _, r := range rows {
					if state, reason := r.String("state"), r.String("reason"); state != "stopped" || reason != "restored from a backup; resume the session to continue" {
						t.Errorf("the session that was %s in the backup: state %q, reason %q after the first start", runs[r.String("run_ref")], state, reason)
					}
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(marker); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the marker is still there after the start that stopped the sessions: %v", err)
			}
		})
	}
}
