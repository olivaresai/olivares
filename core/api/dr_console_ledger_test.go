// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"encoding/json"
	"net/http"
	"testing"
)

// The console's backup trigger, restore upload, apply, approve and the
// schedule changes other than retention wrote no ledger entry, only a log line.
// Each act now leaves one system-ledger entry naming the account and what it acted on.

const drLedgerPassphrase = "correct horse battery staple"

// drJobStatus reads a DR job's status and bundle from the job list.
func drJobStatus(t *testing.T, h *harness, token, jobID string) (status, bundle string) {
	t.Helper()
	r := h.do("GET", "/v1/console/dr/jobs", token, nil, nil)
	if r.code != http.StatusOK {
		t.Fatalf("list DR jobs = %d %s", r.code, r.raw)
	}
	items, _ := r.body["items"].([]any)
	for _, it := range items {
		if m, ok := it.(map[string]any); ok && m["id"] == jobID {
			status, _ = m["status"].(string)
			bundle, _ = m["bundle_id"].(string)
			return status, bundle
		}
	}
	t.Fatalf("DR job %s is not listed: %s", jobID, r.raw)
	return "", ""
}

// secondSuperadmin creates and signs in a distinct superadmin account.
func secondSuperadmin(t *testing.T, h *harness, admin string) string {
	t.Helper()
	r := h.do("POST", "/v1/users", admin, map[string]any{"email": "second@x.io", "password": "supersecret2", "superadmin": true}, nil)
	if r.code != http.StatusCreated {
		t.Fatalf("create second superadmin = %d %s", r.code, r.raw)
	}
	r = h.do("POST", "/v1/auth/login", "", map[string]any{"email": "second@x.io", "password": "supersecret2"}, nil)
	second, _ := r.body["token"].(string)
	if r.code != http.StatusOK || second == "" {
		t.Fatalf("login second admin = %d %s", r.code, r.raw)
	}
	return second
}

func TestDRConsoleBackupTriggerIsRecorded(t *testing.T) {
	h, _ := drHarness(t)
	admin := h.adminLogin()
	actor := h.principalOf(admin).Actor()

	r := h.do("POST", "/v1/console/dr/backup", admin, map[string]any{"passphrase": drLedgerPassphrase}, nil)
	if r.code != http.StatusAccepted {
		t.Fatalf("trigger backup = %d %s", r.code, r.raw)
	}
	jobID, _ := r.body["job_id"].(string)
	waitForDRJob(t, h, admin, r)
	status, bundle := drJobStatus(t, h, admin, jobID)

	got := drSystemLedger(t, h, "dr.backup.")
	if len(got) == 0 || got[0].action != "dr.backup.started" || got[0].actor != actor || got[0].meta["job"] != jobID {
		t.Fatalf("ledger entries = %+v, want dr.backup.started by %s for job %s", got, actor, jobID)
	}
	switch status {
	case "completed":
		if len(got) != 2 || got[1].action != "dr.backup.created" || got[1].actor != actor ||
			got[1].meta["job"] != jobID || got[1].meta["bundle"] != bundle || bundle == "" {
			t.Fatalf("ledger entries = %+v, want dr.backup.created by %s naming job %s and bundle %q", got, actor, jobID, bundle)
		}
	default:
		if len(got) != 1 {
			t.Fatalf("a backup that did not complete (%s) named a bundle: %+v", status, got)
		}
	}
}

func TestDRConsoleRestoreUploadIsRecorded(t *testing.T) {
	h, _ := drHarness(t)
	admin := h.adminLogin()
	bundle := restoreUploadBundle(t)

	code, raw := uploadRestoreBundle(h, admin, bundle)
	if code != http.StatusOK {
		t.Fatalf("upload = %d %s", code, raw)
	}
	var out struct {
		UploadID string `json:"upload_id"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out.UploadID == "" {
		t.Fatalf("decode upload %s: %v", raw, err)
	}

	got := drSystemLedger(t, h, "dr.restore.")
	if len(got) != 1 || got[0].action != "dr.restore.uploaded" || got[0].actor != h.principalOf(admin).Actor() ||
		got[0].meta["upload_id"] != out.UploadID || got[0].meta["size_bytes"] != float64(len(bundle)) {
		t.Fatalf("ledger entries = %+v, want one dr.restore.uploaded naming upload %s of %d bytes", got, out.UploadID, len(bundle))
	}
}

func TestDRConsoleRestoreApplyIsRecorded(t *testing.T) {
	h, dir := drHarness(t)
	admin := h.adminLogin()
	stageUpload(t, dir, "upload-1")

	r := h.do("POST", "/v1/console/dr/restore/upload-1/apply", admin, map[string]any{"passphrase": drLedgerPassphrase}, nil)
	if r.code != http.StatusAccepted {
		t.Fatalf("restore apply = %d %s", r.code, r.raw)
	}
	jobID, _ := r.body["job_id"].(string)
	waitForDRJob(t, h, admin, r)

	got := drSystemLedger(t, h, "dr.restore.")
	if len(got) != 1 || got[0].action != "dr.restore.started" || got[0].actor != h.principalOf(admin).Actor() ||
		got[0].meta["upload_id"] != "upload-1" || got[0].meta["job"] != jobID {
		t.Fatalf("ledger entries = %+v, want one dr.restore.started naming upload-1 and job %s", got, jobID)
	}
	if _, leaks := got[0].meta["passphrase"]; leaks {
		t.Fatalf("the entry carries the passphrase: %+v", got[0])
	}
}

func TestDRConsoleRestoreRequestAndApprovalAreRecorded(t *testing.T) {
	h, dir := drHarness(t)
	admin := h.adminLogin()
	enableDualControl(t, h, admin)
	second := secondSuperadmin(t, h, admin)
	requester, approver := h.principalOf(admin).Actor(), h.principalOf(second).Actor()
	stageUpload(t, dir, "upload-2")

	r := h.do("POST", "/v1/console/dr/restore/upload-2/apply", admin, map[string]any{}, nil)
	if r.code != http.StatusAccepted || r.body["awaiting_approval"] != true {
		t.Fatalf("held restore apply = %d %s", r.code, r.raw)
	}
	requestID, _ := r.body["request_id"].(string)
	got := drSystemLedger(t, h, "dr.restore.")
	if len(got) != 1 || got[0].action != "dr.restore.requested" || got[0].actor != requester ||
		got[0].meta["upload_id"] != "upload-2" || got[0].meta["request_id"] != requestID {
		t.Fatalf("ledger entries = %+v, want one dr.restore.requested by %s naming request %s", got, requester, requestID)
	}

	r = h.do("POST", "/v1/console/dr/restore/upload-2/approve", second, map[string]any{"request_id": requestID, "passphrase": drLedgerPassphrase}, nil)
	if r.code != http.StatusAccepted {
		t.Fatalf("approve = %d %s", r.code, r.raw)
	}
	jobID, _ := r.body["job_id"].(string)
	waitForDRJob(t, h, second, r)

	got = drSystemLedger(t, h, "dr.restore.")
	if len(got) != 2 || got[1].action != "dr.restore.approved" || got[1].actor != approver ||
		got[1].meta["request_id"] != requestID || got[1].meta["requested_by"] != requester || got[1].meta["job"] != jobID {
		t.Fatalf("ledger entries = %+v, want dr.restore.approved by %s of %s's request %s, job %s", got, approver, requester, requestID, jobID)
	}
}

func TestDRConsoleScheduleChangeIsRecorded(t *testing.T) {
	h, _ := drHarness(t)
	admin := h.adminLogin()
	enableDualControl(t, h, admin)

	got := drSystemLedger(t, h, "dr.schedule.")
	if len(got) != 1 || got[0].actor != h.principalOf(admin).Actor() || got[0].meta["dual_control"] != "armed" {
		t.Fatalf("ledger entries = %+v, want one entry by the session saying dual control was armed", got)
	}

	// A token's change that keeps retention needs no step-up and is recorded too.
	token := superadminToken(t, h, admin)
	change := map[string]any{"enabled": true, "cron": "0 4 * * *", "retain_days": 7}
	if r := h.do("PUT", "/v1/console/dr/schedule", token, change, nil); r.code != http.StatusOK {
		t.Fatalf("a token's cron change = %d %s", r.code, r.raw)
	}
	got = drSystemLedger(t, h, "dr.schedule.")
	if len(got) != 2 || got[1].action != "dr.schedule.changed" || got[1].actor != h.principalOf(token).Actor() ||
		got[1].meta["cron_to"] != "0 4 * * *" || got[1].meta["enabled_to"] != true {
		t.Fatalf("ledger entries = %+v, want dr.schedule.changed by the token naming the new cron", got)
	}

	// The same PUT again changes nothing and records nothing.
	if r := h.do("PUT", "/v1/console/dr/schedule", token, change, nil); r.code != http.StatusOK {
		t.Fatalf("the same PUT again = %d %s", r.code, r.raw)
	}
	if again := drSystemLedger(t, h, "dr.schedule."); len(again) != 2 {
		t.Fatalf("a PUT that changed nothing left an entry: %+v", again)
	}
}
