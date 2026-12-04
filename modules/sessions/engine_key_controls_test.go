// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The two controls the adoption promises besides the owner rule: the step-up that adding a
// provider asks for, and «the only person on this server», decided for someone who is not
// a system administrator.

func TestAdoptingTheEngineKeyFollowsTheStepUpPolicy(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", engineTestKey)
	t.Setenv("ANTHROPIC_BASE_URL", "")
	m, h, vault := engineKeyHarness(t)
	if err := h.st.AuthMutate(context.Background(), func(as store.AuthScope) error {
		_, err := as.AuthPolicy().Create(context.Background(), model.AuthPolicy{AdminStepUp: auth.StepUpPasskey})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	root := h.adminLogin()
	tenant := h.createOrg(root, "strict")
	took := h.do("POST", "/v1/m/sessions/engine-keys/claude/adopt", root, tenantHdr(tenant))
	if took.code != http.StatusForbidden || took.body["error"].(map[string]any)["code"] != "step_up_required" {
		t.Fatalf("adopt without the passkey step-up = %d %s, want 403 step_up_required", took.code, took.raw)
	}
	if recs, _, err := m.ListProviderRecords(context.Background(), tenant, "", "", model.Query{Limit: 10}); err != nil || len(recs) != 0 {
		t.Fatalf("records = %v %v, want none", recs, err)
	}
	if n := vault.count(); n != 0 {
		t.Fatalf("sealed values = %d, want none", n)
	}
	accounts, _, err := m.ListProviderAccounts(context.Background(), tenant, ProviderAccountFilter{Driver: "claude"}, model.Query{Limit: 10})
	if err != nil || len(accounts) != 0 {
		t.Fatalf("own accounts = %v %v, want none made", accounts, err)
	}
	if got := engineKeyAudit(t, m, tenant); len(got) != 0 {
		t.Fatalf("a refused adoption was audited: %v", got)
	}
}

func TestTheOnlyPersonWhoIsNoAdministratorTakesTheEngineKeyUntilSomeoneJoins(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", engineTestKey)
	t.Setenv("ANTHROPIC_BASE_URL", "")
	t.Setenv("OPENAI_API_KEY", "")
	m, h, _ := engineKeyHarness(t)
	root := h.adminLogin()
	tenant := h.createOrg(root, "alone")
	hdr := tenantHdr(tenant)
	ana := h.userToken(root, tenant, "ana@alone.test", auth.RoleEditor)
	m.rt.ProfileAccess = toolForPeople(t, h, tenant, "claude", ana)
	// The person count is what decides: one person on the node, then two.
	people := 1
	m.ActiveUserCount = func(context.Context, int) (int, bool, error) { return people, false, nil }

	offer := h.do("GET", "/v1/m/sessions/engine-keys", ana, hdr)
	if items, _ := offer.body["items"].([]any); offer.code != http.StatusOK || len(items) != 1 || offer.body["per_person"] != false {
		t.Fatalf("offer to the only person = %d %s, want the key", offer.code, offer.raw)
	}
	if took := h.do("POST", "/v1/m/sessions/engine-keys/claude/adopt", ana, hdr); took.code != http.StatusCreated {
		t.Fatalf("adopt by the only person = %d %s, want 201", took.code, took.raw)
	}

	people = 2
	luis := h.userToken(root, tenant, "luis@alone.test", auth.RoleEditor)
	m.rt.ProfileAccess = toolForPeople(t, h, tenant, "claude", ana, luis)
	offer = h.do("GET", "/v1/m/sessions/engine-keys", luis, hdr)
	if items, _ := offer.body["items"].([]any); offer.code != http.StatusOK || len(items) != 0 || offer.body["per_person"] != true {
		t.Fatalf("offer once two people use the server = %d %s, want none and per-person sign-in", offer.code, offer.raw)
	}
	if took := h.do("POST", "/v1/m/sessions/engine-keys/claude/adopt", luis, hdr); took.code != http.StatusForbidden {
		t.Fatalf("adopt once two people use the server = %d %s, want 403", took.code, took.raw)
	}
}
