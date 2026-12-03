// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Deleting or downloading a backup from the console needed no step-up, left
// no ledger entry, and a delete skipped the dual-control gate a restore obeys. A
// superadmin API token (AAL 0), such as the <data>/operator.token the engine writes
// at every start, could delete every backup and nothing would say who did.

const drTestBundle = "olivares-20261112-090000-sqlite.drbundle"

// drLedger is one system-ledger entry as the walker reads it.
type drLedger struct {
	action, actor string
	meta          map[string]any
}

// drSystemLedger reads the system tenant's ledger entries whose action starts with prefix.
func drSystemLedger(t *testing.T, h *harness, prefix string) []drLedger {
	t.Helper()
	var out []drLedger
	err := h.st.View(context.Background(), model.SystemTenantID, func(sc store.Scope) error {
		canonical, ok := sc.Audit().(store.CanonicalWalker)
		if !ok {
			t.Fatal("test store lacks canonical audit walker")
		}
		return canonical.WalkCanonical(context.Background(), 1, func(event model.AuditEvent, metaJSON string, _ []byte) error {
			if !strings.HasPrefix(event.Action, prefix) {
				return nil
			}
			e := drLedger{action: event.Action, actor: event.Actor}
			if metaJSON != "" {
				if err := json.Unmarshal([]byte(metaJSON), &e.meta); err != nil {
					t.Errorf("decode the metadata of %s: %v", event.Action, err)
				}
			}
			out = append(out, e)
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// superadminToken mints a superadmin API token, the kind the engine writes to
// <data>/operator.token.
func superadminToken(t *testing.T, h *harness, admin string) string {
	t.Helper()
	r := h.do("POST", "/v1/tokens", admin, map[string]any{"name": "ops", "superadmin": true}, nil)
	tok, _ := r.body["token"].(string)
	if r.code != http.StatusCreated || tok == "" {
		t.Fatalf("issue superadmin token = %d %s", r.code, r.raw)
	}
	return tok
}

func TestDRBackupDeleteAndDownloadNeedTheAdministrativeStepUp(t *testing.T) {
	h, dir := drHarness(t)
	admin := h.adminLogin()
	token := superadminToken(t, h, admin)
	stageUpload(t, dir, drTestBundle)
	bundle := filepath.Join(dir, drTestBundle)

	// A superadmin token carries no second factor, whatever the policy: under the
	// default policy it still may not take or destroy the server's backups.
	for _, c := range []struct{ method, path string }{
		{"GET", "/v1/console/dr/backups/" + drTestBundle + "/download"},
		{"DELETE", "/v1/console/dr/backups/" + drTestBundle},
	} {
		r := h.do(c.method, c.path, token, nil, nil)
		if r.code != http.StatusForbidden || !strings.Contains(r.raw, "step_up_required") {
			t.Fatalf("%s %s with a superadmin token = %d %s, want 403 step_up_required", c.method, c.path, r.code, r.raw)
		}
	}
	if _, err := os.Stat(bundle); err != nil {
		t.Fatalf("a superadmin token deleted the backup: %v", err)
	}

	// Under the totp policy a session that signed in with a password alone is asked
	// for its second factor before either act.
	h.requireStepUp(auth.StepUpTOTP)
	for _, c := range []struct{ method, path string }{
		{"GET", "/v1/console/dr/backups/" + drTestBundle + "/download"},
		{"DELETE", "/v1/console/dr/backups/" + drTestBundle},
	} {
		r := h.do(c.method, c.path, admin, nil, nil)
		if r.code != http.StatusForbidden || !strings.Contains(r.raw, "step_up_required") {
			t.Fatalf("%s %s at AAL1 under the totp policy = %d %s, want 403 step_up_required", c.method, c.path, r.code, r.raw)
		}
	}
	if _, err := os.Stat(bundle); err != nil {
		t.Fatalf("the backup was deleted without the step-up: %v", err)
	}
	if got := drSystemLedger(t, h, "dr.backup."); len(got) != 0 {
		t.Fatalf("a refused act left ledger entries: %+v", got)
	}

	// With the step-up both work.
	h.elevate(admin)
	if r := h.do("GET", "/v1/console/dr/backups/"+drTestBundle+"/download", admin, nil, nil); r.code != http.StatusOK || r.raw != "bundle" {
		t.Fatalf("download after the step-up = %d %q", r.code, r.raw)
	}
	if r := h.do("DELETE", "/v1/console/dr/backups/"+drTestBundle, admin, nil, nil); r.code != http.StatusNoContent {
		t.Fatalf("delete after the step-up = %d %s", r.code, r.raw)
	}
	if _, err := os.Stat(bundle); !os.IsNotExist(err) {
		t.Fatalf("the backup is still there after a delete: %v", err)
	}
}

func TestDRBackupDeleteAndDownloadLeaveOneLedgerEntryEach(t *testing.T) {
	h, dir := drHarness(t)
	admin := h.adminLogin()
	actor := h.principalOf(admin).Actor()
	stageUpload(t, dir, drTestBundle)

	if r := h.do("GET", "/v1/console/dr/backups/"+drTestBundle+"/download", admin, nil, nil); r.code != http.StatusOK {
		t.Fatalf("download = %d %s", r.code, r.raw)
	}
	if r := h.do("DELETE", "/v1/console/dr/backups/"+drTestBundle, admin, nil, nil); r.code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", r.code, r.raw)
	}
	got := drSystemLedger(t, h, "dr.backup.")
	if len(got) != 2 {
		t.Fatalf("ledger entries = %+v, want one for the download and one for the delete", got)
	}
	for i, want := range []string{"dr.backup.downloaded", "dr.backup.deleted"} {
		e := got[i]
		if e.action != want || e.actor != actor || e.meta["bundle"] != drTestBundle {
			t.Fatalf("ledger entry %d = %+v, want %s by %s naming %s", i, e, want, actor, drTestBundle)
		}
	}
	if got[0].meta["size_bytes"] == nil {
		t.Fatalf("the download entry does not say how much left the server: %+v", got[0])
	}
}

// With the dual-control gate armed, deleting a backup takes two accounts, as a
// restore does: the first DELETE is held, and the bundle goes only when a distinct
// administrator account deletes it too.
func TestDRBackupDeleteIsHeldByTheDualControlGate(t *testing.T) {
	h, dir := drHarness(t)
	admin := h.adminLogin()
	enableDualControl(t, h, admin)
	stageUpload(t, dir, drTestBundle)
	bundle := filepath.Join(dir, drTestBundle)

	r := h.do("DELETE", "/v1/console/dr/backups/"+drTestBundle, admin, nil, nil)
	requestID, _ := r.body["request_id"].(string)
	if r.code != http.StatusAccepted || r.body["awaiting_approval"] != true || requestID == "" {
		t.Fatalf("delete under dual control = %d %s, want 202 awaiting approval", r.code, r.raw)
	}
	if _, err := os.Stat(bundle); err != nil {
		t.Fatalf("one account deleted a backup under dual control: %v", err)
	}
	// Asking again with the same account is the same request, not an approval.
	r = h.do("DELETE", "/v1/console/dr/backups/"+drTestBundle, admin, nil, nil)
	if r.code != http.StatusAccepted || r.body["request_id"] != requestID {
		t.Fatalf("a second delete by the same account = %d %s, want the same pending request %s", r.code, r.raw, requestID)
	}
	if _, err := os.Stat(bundle); err != nil {
		t.Fatalf("the same account deleted the backup by asking twice: %v", err)
	}
	// The list says the delete is waiting, so another administrator can find it.
	r = h.do("GET", "/v1/console/dr/backups", admin, nil, nil)
	items, _ := r.body["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["delete_requested_by"] != h.principalOf(admin).Actor() {
		t.Fatalf("the backup list does not show the pending delete: %s", r.raw)
	}

	r = h.do("POST", "/v1/users", admin, map[string]any{"email": "second@x.io", "password": "supersecret2", "superadmin": true}, nil)
	if r.code != http.StatusCreated {
		t.Fatalf("create second superadmin = %d %s", r.code, r.raw)
	}
	r = h.do("POST", "/v1/auth/login", "", map[string]any{"email": "second@x.io", "password": "supersecret2"}, nil)
	second, _ := r.body["token"].(string)
	if r.code != http.StatusOK || second == "" {
		t.Fatalf("login second admin = %d %s", r.code, r.raw)
	}
	if r := h.do("DELETE", "/v1/console/dr/backups/"+drTestBundle, second, nil, nil); r.code != http.StatusNoContent {
		t.Fatalf("delete by a distinct account = %d %s, want 204", r.code, r.raw)
	}
	if _, err := os.Stat(bundle); !os.IsNotExist(err) {
		t.Fatalf("the backup is still there after two accounts deleted it: %v", err)
	}

	got := drSystemLedger(t, h, "dr.backup.")
	if len(got) != 2 || got[0].action != "dr.backup.delete_requested" || got[0].actor != h.principalOf(admin).Actor() ||
		got[1].action != "dr.backup.deleted" || got[1].actor != h.principalOf(second).Actor() ||
		got[1].meta["requested_by"] != h.principalOf(admin).Actor() || got[1].meta["request_id"] != requestID {
		t.Fatalf("ledger entries = %+v, want the request by the first account and the delete by the second naming it", got)
	}
}

// Restoring a backup replaces the live data, and asked for no step-up
// while deleting and downloading one did. Both legs of a restore now ask for the
// deployment's administrative step-up: the request (apply) and, under dual
// control, the second account's approval. A superadmin API token never meets it.
// Measured on main at f183dd022: the token's apply answered 202.
func TestDRRestoreNeedsTheAdministrativeStepUp(t *testing.T) {
	h, dir := drHarness(t)
	admin := h.adminLogin()
	token := superadminToken(t, h, admin)
	// Dual control holds an allowed request, so the apply below starts no restore.
	enableDualControl(t, h, admin)
	stageUpload(t, dir, "upload-1")
	apply := func(cred string) resp {
		return h.do("POST", "/v1/console/dr/restore/upload-1/apply", cred, map[string]any{}, nil)
	}
	approve := func(cred, requestID string) resp {
		return h.do("POST", "/v1/console/dr/restore/upload-1/approve", cred,
			map[string]any{"request_id": requestID, "passphrase": "correct horse battery staple"}, nil)
	}
	stepUpRequired := func(what string, r resp) {
		t.Helper()
		if r.code != http.StatusForbidden || !strings.Contains(r.raw, "step_up_required") {
			t.Fatalf("%s = %d %s, want 403 step_up_required", what, r.code, r.raw)
		}
	}

	// Under the default policy a superadmin token still may not restore.
	stepUpRequired("restore apply with a superadmin token", apply(token))
	stepUpRequired("restore approve with a superadmin token", approve(token, "drr_unknown"))
	if r := h.do("GET", "/v1/console/dr/restore/pending", admin, nil, nil); r.code != http.StatusOK || len(asItems(r)) != 0 {
		t.Fatalf("a refused apply left a pending restore: %d %s", r.code, r.raw)
	}

	// Under the totp policy a session that signed in with a password alone is asked
	// for its second factor before either leg.
	h.requireStepUp(auth.StepUpTOTP)
	stepUpRequired("restore apply at AAL1 under the totp policy", apply(admin))
	h.elevate(admin)
	r := apply(admin)
	requestID, _ := r.body["request_id"].(string)
	if r.code != http.StatusAccepted || r.body["awaiting_approval"] != true || requestID == "" {
		t.Fatalf("restore apply after the step-up = %d %s, want 202 awaiting approval", r.code, r.raw)
	}

	r = h.do("POST", "/v1/users", admin, map[string]any{"email": "second@x.io", "password": "supersecret2", "superadmin": true}, nil)
	if r.code != http.StatusCreated {
		t.Fatalf("create second superadmin = %d %s", r.code, r.raw)
	}
	second := h.login("second@x.io", "supersecret2")
	stepUpRequired("restore approve at AAL1 under the totp policy", approve(second, requestID))
	h.elevate(second)
	r = approve(second, requestID)
	if r.code != http.StatusAccepted {
		t.Fatalf("restore approve by a distinct account after the step-up = %d %s, want 202", r.code, r.raw)
	}
	waitForDRJob(t, h, second, r)
}

// asItems is the "items" list of a response, empty when there is none.
func asItems(r resp) []any {
	items, _ := r.body["items"].([]any)
	return items
}
