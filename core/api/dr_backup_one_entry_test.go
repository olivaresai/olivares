// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/internal/store/sqlstore"
	"github.com/olivaresai/olivares/core/store"
)

// A backup reads every stored secret value to mask it out of the copies it carries of the
// tools' homes. It is one audited act: each backup, the console's
// and the scheduled one, records one ledger entry for itself, naming who, the bundle and how
// many stored values it read for masking (a count, never a name or a value), written before the
// bundle is published.

// drValuesRead is a TreeSources that carries nothing and reports n stored values read.
func drValuesRead(n int) func(context.Context, string, []dr.KeyRef, *dr.LicenseCustody) ([]dr.TreeSource, []dr.NotIncluded, dr.Masking, error) {
	return func(context.Context, string, []dr.KeyRef, *dr.LicenseCustody) ([]dr.TreeSource, []dr.NotIncluded, dr.Masking, error) {
		return nil, nil, dr.Masking{SecretValuesRead: n}, nil
	}
}

// drNoStoreKey is a TreeSources that had no store key: it left every data tree out.
func drNoStoreKey(context.Context, string, []dr.KeyRef, *dr.LicenseCustody) ([]dr.TreeSource, []dr.NotIncluded, dr.Masking, error) {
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

// drUnknownContent is a TreeSources that found content of the data directory no version of the
// server declares, which the bundle does not carry.
func drUnknownContent(context.Context, string, []dr.KeyRef, *dr.LicenseCustody) ([]dr.TreeSource, []dr.NotIncluded, dr.Masking, error) {
	return nil, []dr.NotIncluded{{Kind: dr.NotIncludedUnknown, Name: "stray-notes.txt", Path: "/data/stray-notes.txt", Reason: "a file of the data directory that no version of the server declares"}},
		dr.Masking{}, nil
}

// openSignedDRStore opens a SQLite store in dir whose audit events are signed with the key it
// writes to dir/audit-signing.key, so a bundle of it carries the audit-role key a restore test
// checks the ledger with.
func openSignedDRStore(t *testing.T, dir string) (store.Store, *audit.Signer) {
	t.Helper()
	ctx := context.Background()
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := audit.NewSigner(key)
	if err != nil {
		t.Fatal(err)
	}
	st, err := sqlstore.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: filepath.Join(dir, "olivares.db"), SignEvent: signer.SignEvent}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.System(ctx, func(sys store.SystemScope) error { _, err := sys.EnsureSystemTenant(ctx); return err }); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "audit-signing.key"), []byte(base64.StdEncoding.EncodeToString(key)), 0o600); err != nil {
		t.Fatal(err)
	}
	return st, signer
}

// A backup that wrote its bundle without content of the data directory no version of the
// server declares ends as failed with failure_reason="unknown_content" (no new terminal status),
// keeps its bundle, and names each omitted path on the job, schedule, and restore test.
func TestAnEngineBackupWithUnknownContentFailsWithReasonAndKeepsBundle(t *testing.T) {
	dir := t.TempDir()
	st, signer := openSignedDRStore(t, dir)
	h := newHarnessOptsFromStoreSource(t, harnessStoreSource{borrowed: st}, func(o *api.Options) {
		o.Signer = signer
		o.Version = "1.9.0"
		o.DR = &api.DRConfig{DataDir: dir, EngineKind: "sqlite", TreeSources: drUnknownContent}
	})
	admin := h.adminLogin()
	r := h.do("POST", "/v1/console/dr/backup", admin, map[string]any{"passphrase": drLedgerPassphrase}, nil)
	if r.code != http.StatusAccepted {
		t.Fatalf("trigger backup = %d %s", r.code, r.raw)
	}
	jobID, _ := r.body["job_id"].(string)
	waitForDRJob(t, h, admin, r)
	jobs := h.do("GET", "/v1/console/dr/jobs", admin, nil, nil)
	var job map[string]any
	items, _ := jobs.body["items"].([]any)
	for _, it := range items {
		if m, ok := it.(map[string]any); ok && m["id"] == jobID {
			job = m
		}
	}
	if job["status"] != "failed" || job["failure_reason"] != "unknown_content" || job["bundle_id"] == nil || fmt.Sprint(job["unknown_content"]) != "[/data/stray-notes.txt]" {
		t.Fatalf("console backup job = %+v, want failed with failure_reason=unknown_content, bundle kept, and unknown path", job)
	}

	if ran, err := h.srv.RunDueScheduledBackup(context.Background(), time.Date(2026, 10, 28, 2, 1, 0, 0, time.UTC)); err != nil || !ran {
		t.Fatalf("scheduled backup: %v %v", ran, err)
	}
	sched := h.do("GET", "/v1/console/dr/schedule", admin, nil, nil)
	if sched.code != http.StatusOK || sched.body["last_run_status"] != "failed" || sched.body["last_run_failure_reason"] != "unknown_content" ||
		fmt.Sprint(sched.body["last_run_unknown_content"]) != "[/data/stray-notes.txt]" || sched.body["last_backup"] == nil {
		t.Fatalf("schedule after unknown_content run = %d %s, want failed+unknown_content naming the path, with its backup kept", sched.code, sched.raw)
	}

	// The scheduled restore test of that bundle ends as failed with failure_reason="unknown_content",
	// naming the paths and recording dr.verify.failed with failure_reason in the ledger.
	if r := h.do("PUT", "/v1/console/dr/schedule", admin, map[string]any{"enabled": true, "cron": "0 2 * * *", "retain_days": 30, "verify_cron": "0 3 * * *"}, nil); r.code != http.StatusOK {
		t.Fatalf("set the restore test = %d %s", r.code, r.raw)
	}
	if _, err := h.srv.RunDueScheduledBackup(context.Background(), time.Date(2026, 10, 28, 3, 1, 0, 0, time.UTC)); err != nil {
		t.Fatalf("scheduled restore test: %v", err)
	}
	sched = h.do("GET", "/v1/console/dr/schedule", admin, nil, nil)
	if sched.body["last_verify_status"] != "failed" || sched.body["last_verify_failure_reason"] != "unknown_content" ||
		fmt.Sprint(sched.body["last_verify_unknown_content"]) != "[/data/stray-notes.txt]" || sched.body["last_verify_rto_ms"] == nil {
		t.Fatalf("schedule after restore test of unknown_content bundle = %s, want failed+unknown_content naming the path, with restore time", sched.raw)
	}
	verified := drSystemLedger(t, h, "dr.verify.failed")
	if len(verified) != 1 || verified[0].meta["failure_reason"] != "unknown_content" || fmt.Sprint(verified[0].meta["unknown_content"]) != "[/data/stray-notes.txt]" {
		t.Fatalf("ledger = %+v, want one dr.verify.failed with failure_reason=unknown_content naming the path", verified)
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
