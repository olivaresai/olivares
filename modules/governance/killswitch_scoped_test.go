// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/governance"
)

// A9 row 9.2 (the Business distribution): a stop scoped to one person, one group,
// one provider or one node covers exactly the sessions of that subject, refuses nothing
// else, cancels no approval it cannot match, and is lifted only by the two-person re-enable.
func TestKillSwitchScopedStopsCoverOnlyTheirSessions(t *testing.T) {
	// The Business build: its license gate admits the scoped stops.
	h := newHarnessWith(t, harnessOpts{scopedStops: func() error { return nil }})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	marta, _ := h.roleUser(admin, tenant, "marta@x.io", "editor")
	luis, _ := h.roleUser(admin, tenant, "luis@x.io", "editor")
	_, approver1 := h.roleUser(admin, tenant, "ana@x.io", "admin")
	_, approver2 := h.roleUser(admin, tenant, "bea@x.io", "admin")

	// An approval keyed on an agent: a scoped stop of sessions cannot match it honestly,
	// so it stays pending (the stop gates deny its dispatch instead).
	pending := h.do("POST", "/v1/m/governance/approvals", admin, map[string]any{
		"action": "voice.session.open", "subject_kind": "agent", "subject_ref": "agent-a",
	}, tenantHdr(tenant))
	if pending.code != http.StatusCreated {
		t.Fatalf("open approval = %d %s", pending.code, pending.raw)
	}

	// Every scope needs its reference; a person is named by the account id.
	for _, kind := range []string{"person", "group", "provider", "node"} {
		if r := engage(h, admin, tenant, kind, "", "x"); r.code != http.StatusBadRequest {
			t.Fatalf("%s stop without a reference = %d %s", kind, r.code, r.raw)
		}
	}
	if r := engage(h, admin, tenant, "person", "marta@x.io", "x"); r.code != http.StatusBadRequest {
		t.Fatalf("person stop by email = %d %s", r.code, r.raw)
	}

	stops := map[string]string{}
	for kind, ref := range map[string]string{"person": marta, "group": "grp-compras", "provider": "codex", "node": "node-7"} {
		r := engage(h, admin, tenant, kind, ref, "contain "+kind)
		if r.code != http.StatusCreated {
			t.Fatalf("%s stop = %d %s", kind, r.code, r.raw)
		}
		if r.body["scope_kind"] != kind || r.body["scope_ref"] != ref {
			t.Fatalf("%s stop row = %v", kind, r.body)
		}
		if n := int(r.body["revoked_approvals"].(float64)); n != 0 {
			t.Fatalf("%s stop canceled %d approvals keyed on an agent", kind, n)
		}
		stops[kind] = r.body["id"].(string)
	}
	// One active stop per subject: the same person again conflicts and names the stop.
	if r := engage(h, admin, tenant, "person", marta, "again"); r.code != http.StatusConflict {
		t.Fatalf("second stop of the same person = %d %s", r.code, r.raw)
	}
	if r := h.do("GET", "/v1/m/governance/approvals/"+pending.body["id"].(string), admin, nil, tenantHdr(tenant)); r.body["status"] != "pending" {
		t.Fatalf("an agent-keyed approval was touched by a scoped stop: %v", r.body["status"])
	}

	state, err := h.gov.KillSwitchState(context.Background(), tenant)
	if err != nil {
		t.Fatal(err)
	}
	if state.EstateStopped || !state.Any() {
		t.Fatalf("scoped stops are not an estate stop, and they are stops: %+v", state)
	}
	if _, stopped := state.Stopped("agent-a"); stopped {
		t.Fatalf("a scoped stop of sessions must not stop an agent by its agent ref alone")
	}
	cases := []struct {
		name string
		sub  governance.StopSubject
		kind string
	}{
		{"marta's session", governance.StopSubject{PersonRef: marta, ProviderRefs: []string{"claude"}}, "person"},
		{"a member of the group", governance.StopSubject{PersonRef: luis, GroupRefs: []string{"grp-legal", "grp-compras"}, ProviderRefs: []string{"claude"}}, "group"},
		{"a codex session", governance.StopSubject{PersonRef: luis, ProviderRefs: []string{"codex", "profile-1"}}, "provider"},
		{"a session on node-7", governance.StopSubject{PersonRef: luis, ProviderRefs: []string{"claude"}, NodeRef: "node-7"}, "node"},
	}
	for _, c := range cases {
		id, kind, stopped := state.StoppedSubject(c.sub)
		if !stopped || kind != c.kind || id.String() != stops[c.kind] {
			t.Fatalf("%s: stopped=%v kind=%q id=%s, want the %s stop %s", c.name, stopped, kind, id, c.kind, stops[c.kind])
		}
	}
	// Luis on this engine, with claude, outside the group: nothing covers him.
	if _, _, stopped := state.StoppedSubject(governance.StopSubject{PersonRef: luis, GroupRefs: []string{"grp-legal"}, ProviderRefs: []string{"claude"}}); stopped {
		t.Fatalf("a session no scoped stop names was stopped")
	}

	// Resume needs two other people: the person's stop lifts only by the dual-control re-enable.
	if r := reenable(h, admin, tenant, stops["person"]); r.code != http.StatusAccepted {
		t.Fatalf("re-enable of a person stop phase 1 = %d %s", r.code, r.raw)
	}
	state, _ = h.gov.KillSwitchState(context.Background(), tenant)
	if _, _, stopped := state.StoppedSubject(governance.StopSubject{PersonRef: marta}); !stopped {
		t.Fatalf("a person stop lifted before two people approved")
	}
	liftStopFromOpen(h, admin, tenant, stops["person"], approver1, approver2)
	state, _ = h.gov.KillSwitchState(context.Background(), tenant)
	if _, _, stopped := state.StoppedSubject(governance.StopSubject{PersonRef: marta}); stopped {
		t.Fatalf("a person stop still covers her after the two-person re-enable")
	}
}

// liftStopFromOpen finishes a re-enable whose dual-control request the caller already opened.
func liftStopFromOpen(h *harness, admin string, tenant model.TenantID, stopID, approver1, approver2 string) {
	h.t.Helper()
	r := reenable(h, admin, tenant, stopID)
	if r.code != http.StatusAccepted {
		h.t.Fatalf("re-enable still open = %d %s", r.code, r.raw)
	}
	approvalID := r.body["approval"].(map[string]any)["id"].(string)
	for _, who := range []string{approver1, approver2} {
		if d := decide(h, who, tenant, approvalID, "approve"); d.code != http.StatusOK {
			h.t.Fatalf("approve = %d %s", d.code, d.raw)
		}
	}
	if r := reenable(h, admin, tenant, stopID); r.code != http.StatusOK || r.body["status"] != "reenabled" {
		h.t.Fatalf("re-enable flip = %d %s", r.code, r.raw)
	}
}

// Below Business a stop of one person's, group's, provider's or node's sessions is refused by
// the edition (EDITIONS.md O1: oversight of others is Business), before anything is written;
// the stop of every session (S7) and of one agent stay open. A stop the license gate refuses
// answers that gate's refusal and is not stored either.
func TestKillSwitchScopedStopsAreBusiness(t *testing.T) {
	h := newHarness(t) // the Community build: no scoped-stop gate
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	marta, _ := h.roleUser(admin, tenant, "marta@x.io", "editor")
	for kind, ref := range map[string]string{"person": marta, "group": "grp-compras", "provider": "codex", "node": "node-7"} {
		r := engage(h, admin, tenant, kind, ref, "contain "+kind)
		if r.code != http.StatusForbidden || !strings.Contains(string(r.raw), `"edition_required"`) {
			t.Fatalf("%s stop below Business = %d %s, want 403 edition_required", kind, r.code, r.raw)
		}
	}
	state, err := h.gov.KillSwitchState(context.Background(), tenant)
	if err != nil {
		t.Fatal(err)
	}
	if state.Any() {
		t.Fatalf("a refused scoped stop was stored: %+v", state)
	}
	if r := engage(h, admin, tenant, "agent", "agent-a", "contain one agent"); r.code != http.StatusCreated {
		t.Fatalf("an agent stop below Business = %d %s, want 201", r.code, r.raw)
	}

	lapsed := newHarnessWith(t, harnessOpts{scopedStops: func() error {
		return api.NewEditionRequired(license.EditionBusiness, "scoped-stops", "Stopping the sessions of one person, group, provider or node")
	}})
	admin = lapsed.adminLogin()
	tenant = lapsed.createOrg(admin, "acme")
	if r := engage(lapsed, admin, tenant, "group", "grp-compras", "contain"); r.code != http.StatusForbidden {
		t.Fatalf("a group stop the license refuses = %d %s, want 403", r.code, r.raw)
	}
	if st, err := lapsed.gov.KillSwitchState(context.Background(), tenant); err != nil || st.Any() {
		t.Fatalf("a stop the license refused was stored: %+v %v", st, err)
	}
}
