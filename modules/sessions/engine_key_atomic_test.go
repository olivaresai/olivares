// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// The adoption is one act: the record, the bind and its audit commit together or not at
// all, and a sealed value whose record did not land is withdrawn. A failure leaves the
// person where they were, the offer stands, and asking again works.

func adoptionHarness(t *testing.T) (*Module, *harness, *fakeVault, string, model.TenantID) {
	t.Helper()
	t.Setenv("ANTHROPIC_API_KEY", engineTestKey)
	t.Setenv("ANTHROPIC_BASE_URL", "")
	t.Setenv("OPENAI_API_KEY", "")
	m, h, vault := engineKeyHarness(t)
	m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, false, nil }
	root := h.adminLogin()
	return m, h, vault, root, h.createOrg(root, "atomic")
}

// leftNothing asserts a failed adoption left no record, no sealed value and no audit.
func leftNothing(t *testing.T, m *Module, vault *fakeVault, tenant model.TenantID) {
	t.Helper()
	if recs, _, err := m.ListProviderRecords(context.Background(), tenant, "", "", model.Query{Limit: 10}); err != nil || len(recs) != 0 {
		t.Fatalf("a failed adoption left records: %v %v", recs, err)
	}
	if n := vault.count(); n != 0 {
		t.Fatalf("a failed adoption left %d sealed values", n)
	}
	if got := engineKeyAudit(t, m, tenant); len(got) != 0 {
		t.Fatalf("a failed adoption was audited: %v", got)
	}
	if got := acctAuditsOf(t, m, tenant, "sessions.provider_record.create"); len(got) != 0 {
		t.Fatalf("a failed adoption left a record audit: %v", got)
	}
}

func TestAFailedBindLeavesNoKeyAndTheRetryWorks(t *testing.T) {
	m, h, vault, root, tenant := adoptionHarness(t)
	hdr := tenantHdr(tenant)
	m.engineKeyFault = func(step string) error {
		if step == "bind" {
			return errors.New("the bind failed")
		}
		return nil
	}
	if took := h.do("POST", "/v1/m/sessions/engine-keys/claude/adopt", root, hdr); took.code < 500 {
		t.Fatalf("adopt with a failing bind = %d %s, want a 5xx", took.code, took.raw)
	}
	leftNothing(t, m, vault, tenant)
	// The offer stands: the own account it made runs on nothing and is not signed in.
	offer := h.do("GET", "/v1/m/sessions/engine-keys", root, hdr)
	if items, _ := offer.body["items"].([]any); offer.code != http.StatusOK || len(items) != 1 {
		t.Fatalf("offer after a failed bind = %d %s, want the key offered again", offer.code, offer.raw)
	}

	m.engineKeyFault = nil
	took := h.do("POST", "/v1/m/sessions/engine-keys/claude/adopt", root, hdr)
	if took.code != http.StatusCreated {
		t.Fatalf("adopt again = %d %s, want 201", took.code, took.raw)
	}
	if recs, _, err := m.ListProviderRecords(context.Background(), tenant, "", "", model.Query{Limit: 10}); err != nil || len(recs) != 1 {
		t.Fatalf("records after the retry = %v %v, want exactly one", recs, err)
	}
	if n := vault.count(); n != 1 {
		t.Fatalf("sealed values after the retry = %d, want one", n)
	}
	if got := engineKeyAudit(t, m, tenant); len(got) != 1 {
		t.Fatalf("adoption audits after the retry = %v, want one", got)
	}
}

func TestARefusedAuditRollsTheAdoptionBack(t *testing.T) {
	m, h, vault, root, tenant := adoptionHarness(t)
	m.engineKeyFault = func(step string) error {
		if step == "audit" {
			return errors.New("the ledger refused the adoption")
		}
		return nil
	}
	took := h.do("POST", "/v1/m/sessions/engine-keys/claude/adopt", root, tenantHdr(tenant))
	if took.code < 500 {
		t.Fatalf("adopt with a refused audit = %d %s, want a 5xx", took.code, took.raw)
	}
	leftNothing(t, m, vault, tenant)
	accounts, _, err := m.ListProviderAccounts(context.Background(), tenant, ProviderAccountFilter{Driver: "claude"}, model.Query{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range accounts {
		if a.AuthSource != AuthSourceAccountHome || a.ProviderRecordRef != "" {
			t.Fatalf("an own account was left on a key: %+v", a.ProviderProfile)
		}
	}
}
