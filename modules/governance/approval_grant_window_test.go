// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
)

// grantWindowFixture boots the module at edition ("" is the Community build) with an
// organization, its administrator and an editor who asks.
func grantWindowFixture(t *testing.T, edition string) (h *harness, tenant model.TenantID, admin, editor string) {
	t.Helper()
	opts := harnessOpts{}
	if edition != "" {
		opts.grantEdition = func() string { return edition }
	}
	h = newHarnessWith(t, opts)
	admin = h.adminLogin()
	tenant = h.createOrg(admin, "acme")
	_, editor = h.roleUser(admin, tenant, "editor@x.io", "editor")
	return h, tenant, admin, editor
}

func (h *harness) approveFor(token string, tenant model.TenantID, id string, body map[string]any) resp {
	h.t.Helper()
	return h.do("POST", govPath+"/approvals/"+id+"/decisions", token, body, tenantHdr(tenant))
}

func (h *harness) openDeploy(t *testing.T, editor string, tenant model.TenantID, extra map[string]any) string {
	t.Helper()
	body := map[string]any{"subject_kind": "deployment", "subject_ref": "deploy-1", "action": "deploy"}
	for k, v := range extra {
		body[k] = v
	}
	r := h.createApproval(editor, tenant, body)
	if r.code != http.StatusCreated {
		t.Fatalf("create = %d %s", r.code, r.raw)
	}
	return r.body["id"].(string)
}

// The approver chooses how long the grant lasts (4 hours from the console's menu): the
// request is approved until then, reads as expired from that instant, and cannot be spent.
func TestApprovalGrantWindowChosenAtApprovalExpiresOnTime(t *testing.T) {
	h, tenant, admin, editor := grantWindowFixture(t, license.EditionBusiness)
	id := h.openDeploy(t, editor, tenant, nil)

	r := h.approveFor(admin, tenant, id, map[string]any{"decision": "approve", "expires_in_seconds": 4 * 3600})
	if r.code != http.StatusOK || r.body["status"] != "approved" {
		t.Fatalf("approve for 4 hours = %d %s", r.code, r.raw)
	}
	want := model.NewTimestamp(baseTime.Add(4 * time.Hour)).String()
	if r.body["grant_expires_at"] != want {
		t.Fatalf("grant_expires_at = %v, want %s", r.body["grant_expires_at"], want)
	}

	h.clk.advance(4*time.Hour - time.Second)
	if g := h.do("GET", govPath+"/approvals/"+id, admin, nil, tenantHdr(tenant)); g.body["status"] != "approved" {
		t.Fatalf("a second before the end: status = %v %s, want approved", g.body["status"], g.raw)
	}
	h.clk.advance(time.Second)
	if g := h.do("GET", govPath+"/approvals/"+id, admin, nil, tenantHdr(tenant)); g.body["status"] != "expired" {
		t.Fatalf("at the end: status = %v %s, want expired", g.body["status"], g.raw)
	}
	if c := h.consume(editor, tenant, id, "toolu_A"); c.code != http.StatusOK || c.body["granted"] != false || c.body["status"] != "expired" {
		t.Fatalf("spending an ended grant = %d %s, want not granted, expired", c.code, c.raw)
	}
}

// An approver can shorten what was asked, never lengthen it: a request asked for one hour
// and approved for four ends at the hour it asked for.
func TestApprovalGrantWindowNeverOutlastsTheRequest(t *testing.T) {
	h, tenant, admin, editor := grantWindowFixture(t, license.EditionBusiness)
	id := h.openDeploy(t, editor, tenant, map[string]any{"expires_in_seconds": 3600})

	r := h.approveFor(admin, tenant, id, map[string]any{"decision": "approve", "expires_in_seconds": 4 * 3600})
	if r.code != http.StatusOK {
		t.Fatalf("approve = %d %s", r.code, r.raw)
	}
	if want := model.NewTimestamp(baseTime.Add(time.Hour)).String(); r.body["grant_expires_at"] != want {
		t.Fatalf("grant_expires_at = %v, want the request's own end %s", r.body["grant_expires_at"], want)
	}
	h.clk.advance(time.Hour)
	if g := h.do("GET", govPath+"/approvals/"+id, admin, nil, tenantHdr(tenant)); g.body["status"] != "expired" {
		t.Fatalf("status at the request's end = %v, want expired", g.body["status"])
	}
}

// An approval without a chosen window keeps today's answer: approved, no grant end.
func TestApprovalWithoutGrantWindowIsUnchanged(t *testing.T) {
	h, tenant, admin, editor := grantWindowFixture(t, license.EditionBusiness)
	id := h.openDeploy(t, editor, tenant, nil)
	r := h.approveFor(admin, tenant, id, map[string]any{"decision": "approve"})
	if r.code != http.StatusOK || r.body["status"] != "approved" {
		t.Fatalf("approve = %d %s", r.code, r.raw)
	}
	if _, ok := r.body["grant_expires_at"]; ok {
		t.Fatalf("an approval without a window carries grant_expires_at: %s", r.raw)
	}
	h.clk.advance(30 * 24 * time.Hour)
	if g := h.do("GET", govPath+"/approvals/"+id, admin, nil, tenantHdr(tenant)); g.body["status"] != "approved" {
		t.Fatalf("status a month later = %v, want approved", g.body["status"])
	}
}

// Choosing how long an approval lasts is Business: Community and Engineer answer 403
// edition_required before anything is recorded, and the request stays pending.
func TestApprovalGrantWindowIsBusiness(t *testing.T) {
	for _, edition := range []string{"", license.EditionEngineer} {
		h, tenant, admin, editor := grantWindowFixture(t, edition)
		id := h.openDeploy(t, editor, tenant, nil)
		r := h.approveFor(admin, tenant, id, map[string]any{"decision": "approve", "expires_in_seconds": 3600})
		wantEditionRefusal(t, "approve for an hour at "+edition, r, license.EditionBusiness, "Business", "approval-grant-windows")
		if g := h.do("GET", govPath+"/approvals/"+id, admin, nil, tenantHdr(tenant)); g.body["status"] != "pending" {
			t.Fatalf("after the refusal at %q: status = %v, want pending", edition, g.body["status"])
		}
	}
}

// A window is a positive number of seconds up to a year, and only on an approval.
func TestApprovalGrantWindowRefusesBadWindows(t *testing.T) {
	h, tenant, admin, editor := grantWindowFixture(t, license.EditionBusiness)
	id := h.openDeploy(t, editor, tenant, nil)
	for _, body := range []map[string]any{
		{"decision": "approve", "expires_in_seconds": -1},
		{"decision": "approve", "expires_in_seconds": 31536001},
		{"decision": "reject", "expires_in_seconds": 3600},
	} {
		if r := h.approveFor(admin, tenant, id, body); r.code != http.StatusBadRequest {
			t.Fatalf("%v = %d %s, want 400", body, r.code, r.raw)
		}
	}
}
