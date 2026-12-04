// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/dr"
)

// A backup reads every stored secret value to mask it out of the copies it carries of the
// tools' homes. It is one audited act: each backup, the console's
// and the scheduled one, records one ledger entry for itself, naming who, the bundle and how
// many stored values it read for masking (a count, never a name or a value), written before the
// bundle is published.

// drValuesRead is a TreeSources that carries nothing and reports n stored values read.
func drValuesRead(n int) func(context.Context, string) ([]dr.TreeSource, []dr.NotIncluded, dr.Masking, error) {
	return func(context.Context, string) ([]dr.TreeSource, []dr.NotIncluded, dr.Masking, error) {
		return nil, nil, dr.Masking{SecretValuesRead: n}, nil
	}
}

// drNoStoreKey is a TreeSources that had no store key: it left every data tree out.
func drNoStoreKey(context.Context, string) ([]dr.TreeSource, []dr.NotIncluded, dr.Masking, error) {
	return nil, []dr.NotIncluded{{Kind: dr.TreeKindData, Name: "profile-homes", Path: "/data/profile-homes", Reason: "no store key"}},
		dr.Masking{DataTreesLeftOut: []string{"profile-homes", "skills"}}, nil
}

// A backup the engine takes with no store key in effect (a console or a scheduled one) left the
// data trees out, and its one ledger entry says so, as the CLI's does.
func TestAnEngineBackupWithNoStoreKeyRecordsTheTreesItLeftOut(t *testing.T) {
	dir := t.TempDir()
	h := newHarnessOptsFromStoreSource(t, harnessStoreSource{borrowed: openDRStore(t, dir)}, func(o *api.Options) {
		o.Version = "1.9.0"
		o.DR = &api.DRConfig{DataDir: dir, EngineKind: "sqlite", TreeSources: drNoStoreKey}
	})
	admin := h.adminLogin()
	r := h.do("POST", "/v1/console/dr/backup", admin, map[string]any{"passphrase": drLedgerPassphrase}, nil)
	if r.code != http.StatusAccepted {
		t.Fatalf("trigger backup = %d %s", r.code, r.raw)
	}
	waitForDRJob(t, h, admin, r)
	if ran, err := h.srv.RunDueScheduledBackup(context.Background(), time.Date(2026, 10, 28, 2, 1, 0, 0, time.UTC)); err != nil || !ran {
		t.Fatalf("scheduled backup: %v %v", ran, err)
	}
	created := drSystemLedger(t, h, "dr.backup.created")
	if len(created) != 2 {
		t.Fatalf("ledger = %+v, want the console's and the scheduled backup's entries", created)
	}
	for _, e := range created {
		if fmt.Sprint(e.meta["data_trees_left_out"]) != "[profile-homes skills]" || e.meta["tool_homes_left_out"] != nil {
			t.Errorf("the entry of %s does not say the data trees were left out: %+v", e.actor, e.meta)
		}
	}
}

func TestAConsoleBackupRecordsItselfOnceWithTheValuesItRead(t *testing.T) {
	dir := t.TempDir()
	h := newHarnessOptsFromStoreSource(t, harnessStoreSource{borrowed: openDRStore(t, dir)}, func(o *api.Options) {
		o.Version = "1.9.0"
		o.DR = &api.DRConfig{DataDir: dir, EngineKind: "sqlite", TreeSources: drValuesRead(3)}
	})
	admin := h.adminLogin()
	actor := h.principalOf(admin).Actor()
	r := h.do("POST", "/v1/console/dr/backup", admin, map[string]any{"passphrase": drLedgerPassphrase}, nil)
	if r.code != http.StatusAccepted {
		t.Fatalf("trigger backup = %d %s", r.code, r.raw)
	}
	jobID, _ := r.body["job_id"].(string)
	waitForDRJob(t, h, admin, r)
	status, bundle := drJobStatus(t, h, admin, jobID)
	if status != "completed" || bundle == "" {
		t.Fatalf("backup = %s %q, want completed with a bundle", status, bundle)
	}
	created := drSystemLedger(t, h, "dr.backup.created")
	if len(created) != 1 || created[0].actor != actor || created[0].meta["bundle"] != bundle || created[0].meta["secret_values_read"] != float64(3) {
		t.Fatalf("ledger = %+v, want one dr.backup.created by %s naming %s and 3 values read", created, actor, bundle)
	}
}

func TestAScheduledBackupRecordsItselfOnceWithTheValuesItRead(t *testing.T) {
	dir := t.TempDir()
	h := newHarnessOptsFromStoreSource(t, harnessStoreSource{borrowed: openDRStore(t, dir)}, func(o *api.Options) {
		o.Version = "1.9.0"
		o.DR = &api.DRConfig{DataDir: dir, EngineKind: "sqlite", TreeSources: drValuesRead(2)}
	})
	if ran, err := h.srv.RunDueScheduledBackup(context.Background(), time.Date(2026, 10, 28, 2, 1, 0, 0, time.UTC)); err != nil || !ran {
		t.Fatalf("scheduled backup: %v %v", ran, err)
	}
	created := drSystemLedger(t, h, "dr.backup.created")
	if len(created) != 1 || created[0].actor != "backup-scheduler" || created[0].meta["bundle"] == "" || created[0].meta["bundle"] == nil ||
		created[0].meta["secret_values_read"] != float64(2) {
		t.Fatalf("ledger = %+v, want one dr.backup.created by backup-scheduler naming its bundle and 2 values read", created)
	}
}

// `olivares dr backup` beside the serving engine records its one entry through it, as the
// calling account; only a system administrator can, and the entry is a file name and a count.
func TestACLIBackupRecordsItsOneEntryThroughTheServingEngine(t *testing.T) {
	h, _ := drHarness(t)
	admin := h.adminLogin()
	actor := h.principalOf(admin).Actor()

	for _, bad := range []map[string]any{
		{"bundle": "../olivares.drbundle", "secret_values_read": 1},
		{"bundle": "", "secret_values_read": 1},
		{"bundle": "olivares.drbundle"},
		{"bundle": "olivares.drbundle", "secret_values_read": -1},
	} {
		if r := h.do("POST", "/v1/console/dr/backup/cli", admin, bad, nil); r.code != http.StatusBadRequest {
			t.Fatalf("record %v = %d %s, want 400", bad, r.code, r.raw)
		}
	}
	r := h.do("POST", "/v1/users", admin, map[string]any{"email": "member@x.io", "password": "supersecret2"}, nil)
	if r.code != http.StatusCreated {
		t.Fatalf("create member = %d %s", r.code, r.raw)
	}
	member := h.login("member@x.io", "supersecret2")
	if r := h.do("POST", "/v1/console/dr/backup/cli", member, map[string]any{"bundle": "olivares.drbundle", "secret_values_read": 1}, nil); r.code != http.StatusForbidden {
		t.Fatalf("a member recorded a backup: %d %s", r.code, r.raw)
	}
	if got := drSystemLedger(t, h, "dr.backup.created"); len(got) != 0 {
		t.Fatalf("a refused record wrote %+v", got)
	}

	r = h.do("POST", "/v1/console/dr/backup/cli", admin, map[string]any{"bundle": "olivares-2026-11-18.drbundle", "secret_values_read": 4}, nil)
	if r.code != http.StatusCreated {
		t.Fatalf("record = %d %s", r.code, r.raw)
	}
	if seq, _ := r.body["seq"].(float64); seq <= 0 {
		t.Fatalf("the answer names no ledger entry: %s", r.raw)
	}
	got := drSystemLedger(t, h, "dr.backup.created")
	if len(got) != 1 || got[0].actor != actor || got[0].meta["bundle"] != "olivares-2026-11-18.drbundle" ||
		got[0].meta["secret_values_read"] != float64(4) || got[0].meta["via"] != "cli" {
		t.Fatalf("ledger = %+v, want one dr.backup.created by %s naming the bundle, 4 values read, via cli", got, actor)
	}
	// A CLI backup that had no store key left the data trees out, and its entry names each one.
	r = h.do("POST", "/v1/console/dr/backup/cli", admin, map[string]any{"bundle": "no-key.drbundle", "secret_values_read": 0, "data_trees_left_out": []string{"profile-homes", "skills"}}, nil)
	if r.code != http.StatusCreated {
		t.Fatalf("record without a store key = %d %s", r.code, r.raw)
	}
	got = drSystemLedger(t, h, "dr.backup.created")
	if len(got) != 2 || fmt.Sprint(got[1].meta["data_trees_left_out"]) != "[profile-homes skills]" || got[0].meta["data_trees_left_out"] != nil {
		t.Fatalf("ledger = %+v, want the second entry to name the data trees left out, and only it", got)
	}
	// A tree is named by its name alone, never a path, and the old flag is not a field.
	for _, body := range []map[string]any{
		{"bundle": "b.drbundle", "secret_values_read": 0, "data_trees_left_out": []string{"../skills"}},
		{"bundle": "b.drbundle", "secret_values_read": 0, "data_trees_left_out": []string{""}},
		{"bundle": "b.drbundle", "secret_values_read": 0, "tool_homes_left_out": true},
	} {
		if r := h.do("POST", "/v1/console/dr/backup/cli", admin, body, nil); r.code != http.StatusBadRequest {
			t.Errorf("record %v = %d %s, want 400", body, r.code, r.raw)
		}
	}
	if got := drSystemLedger(t, h, "dr.backup.created"); len(got) != 2 {
		t.Fatalf("a refused record wrote an entry: %+v", got)
	}
}
