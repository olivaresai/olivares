// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The engine's own environment key, offered at first run. Sessions never inherit the
// engine's environment; the one way such a key reaches a session is the person asking
// for it: the engine copies it server-side into the governed secret store, as a provider
// record, and the person's own account of the tool runs on it. Only a superadmin or the
// node's only person may, for themselves, and the act is audited.

const engineTestKey = "sk-ant-engine-environment-0123456789abcdef"

func engineKeyHarness(t *testing.T) (*Module, *harness, *fakeVault) {
	t.Helper()
	vault := newFakeVault()
	m := New(WithProviderSecretVault(vault))
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m)
	acctHomeRoot(t, m)
	return m, h, vault
}

// engineKeyAudit is the meta of every engine-key adoption the tenant's ledger holds.
func engineKeyAudit(t *testing.T, m *Module, tenant model.TenantID) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, ev := range acctAuditsOf(t, m, tenant, "sessions.engine_key.adopted") {
		out = append(out, ev.meta)
	}
	return out
}

// ledgerHolds reports whether any stored audit metadata of the tenant contains s.
func ledgerHolds(t *testing.T, m *Module, tenant model.TenantID, s string) bool {
	t.Helper()
	found := false
	ctx := context.Background()
	if err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		return sc.Audit().(store.CanonicalWalker).WalkCanonical(ctx, 1, func(_ model.AuditEvent, canonical string, _ []byte) error {
			found = found || strings.Contains(canonical, s)
			return nil
		})
	}); err != nil {
		t.Fatalf("walk audit: %v", err)
	}
	return found
}

func TestTheOnlyPersonTakesTheEngineKeyAsTheirOwnAccount(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", engineTestKey)
	t.Setenv("OPENAI_API_KEY", "")
	m, h, vault := engineKeyHarness(t)
	root := h.adminLogin()
	tenant := h.createOrg(root, "solo")
	hdr := tenantHdr(tenant)

	offer := h.do("GET", "/v1/m/sessions/engine-keys", root, hdr)
	if offer.code != http.StatusOK || strings.Contains(offer.raw, engineTestKey) {
		t.Fatalf("offer = %d %s", offer.code, offer.raw)
	}
	items, _ := offer.body["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["driver"] != "claude" ||
		items[0].(map[string]any)["variable"] != "ANTHROPIC_API_KEY" || offer.body["per_person"] != false {
		t.Fatalf("offer = %s, want Claude Code's key and no per-person sign-in", offer.raw)
	}
	// Reading made nothing.
	if recs, _, err := m.ListProviderRecords(context.Background(), tenant, "", "", model.Query{Limit: 10}); err != nil || len(recs) != 0 {
		t.Fatalf("the offer made records: %v %v", recs, err)
	}

	// The browser sends no key: the request has no body at all.
	took := h.do("POST", "/v1/m/sessions/engine-keys/claude/adopt", root, hdr)
	if took.code != http.StatusCreated || strings.Contains(took.raw, engineTestKey) {
		t.Fatalf("adopt = %d %s", took.code, took.raw)
	}
	ref, _ := took.body["account_ref"].(string)
	recordRef, _ := took.body["provider_record_ref"].(string)
	if took.body["owner_id"] == nil || took.body["owner_id"] == "" || took.body["auth_source"] != AuthSourceManagedInjection || recordRef == "" {
		t.Fatalf("adopt = %s, want the caller's own account on a key", took.raw)
	}
	rec, err := m.GetProviderRecord(context.Background(), tenant, recordRef)
	if err != nil || rec.Kind != ProviderKindAnthropic {
		t.Fatalf("record = %+v %v", rec, err)
	}
	if sealed, err := vault.Open(context.Background(), tenant, rec.SecretRef); err != nil || string(sealed) != engineTestKey {
		t.Fatalf("the vault holds %q (%v), want the engine's key", sealed, err)
	}
	prof, err := m.GetProfile(context.Background(), tenant, ref)
	if err != nil || prof.OwnerRef == "" || prof.ProviderRecordRef != recordRef {
		t.Fatalf("own account = %+v %v", prof, err)
	}

	audit := engineKeyAudit(t, m, tenant)
	if len(audit) != 1 || audit[0]["driver"] != "claude" || audit[0]["variable"] != "ANTHROPIC_API_KEY" ||
		audit[0]["provider_ref"] != recordRef || audit[0]["account_ref"] != ref {
		t.Fatalf("audit = %v, want one adoption naming the variable, the record and the account", audit)
	}
	if ledgerHolds(t, m, tenant, engineTestKey) {
		t.Fatal("the audit ledger carries the key")
	}

	// Taken once: no longer offered, and a second take changes nothing.
	again := h.do("GET", "/v1/m/sessions/engine-keys", root, hdr)
	if items, _ := again.body["items"].([]any); again.code != http.StatusOK || len(items) != 0 {
		t.Fatalf("offer after adopting = %d %s", again.code, again.raw)
	}
	if second := h.do("POST", "/v1/m/sessions/engine-keys/claude/adopt", root, hdr); second.code != http.StatusConflict {
		t.Fatalf("second adopt = %d %s, want 409", second.code, second.raw)
	}
	if len(engineKeyAudit(t, m, tenant)) != 1 {
		t.Fatal("a refused adopt was audited as an adoption")
	}
}

func TestOnASharedServerOnlyASuperadminTakesTheEngineKeyAndEachPersonSignsIn(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", engineTestKey)
	m, h, _ := engineKeyHarness(t)
	root := h.adminLogin()
	tenant := h.createOrg(root, "shared")
	hdr := tenantHdr(tenant)
	ana := h.userToken(root, tenant, "ana@shared.test", auth.RoleAdmin)

	offer := h.do("GET", "/v1/m/sessions/engine-keys", ana, hdr)
	if items, _ := offer.body["items"].([]any); offer.code != http.StatusOK || len(items) != 0 || offer.body["per_person"] != true {
		t.Fatalf("offer to a person on a shared server = %d %s, want none and per-person sign-in", offer.code, offer.raw)
	}
	if took := h.do("POST", "/v1/m/sessions/engine-keys/claude/adopt", ana, hdr); took.code != http.StatusForbidden {
		t.Fatalf("adopt by a person on a shared server = %d %s, want 403", took.code, took.raw)
	}
	if len(engineKeyAudit(t, m, tenant)) != 0 {
		t.Fatal("a refused adopt was audited as an adoption")
	}

	// The superadmin may, for themselves.
	offer = h.do("GET", "/v1/m/sessions/engine-keys", root, hdr)
	if items, _ := offer.body["items"].([]any); len(items) != 1 || offer.body["per_person"] != true {
		t.Fatalf("offer to the superadmin = %s", offer.raw)
	}
	if took := h.do("POST", "/v1/m/sessions/engine-keys/claude/adopt", root, hdr); took.code != http.StatusCreated {
		t.Fatalf("adopt by the superadmin = %d %s", took.code, took.raw)
	}
}

func TestTheEngineKeyIsRefusedClosed(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "")
	_, h, _ := engineKeyHarness(t)
	root := h.adminLogin()
	tenant := h.createOrg(root, "none")
	hdr := tenantHdr(tenant)

	if offer := h.do("GET", "/v1/m/sessions/engine-keys", root, hdr); offer.code != http.StatusOK {
		t.Fatalf("offer = %d %s", offer.code, offer.raw)
	} else if items, _ := offer.body["items"].([]any); len(items) != 0 {
		t.Fatalf("offer with no key in the environment = %s", offer.raw)
	}
	if took := h.do("POST", "/v1/m/sessions/engine-keys/claude/adopt", root, hdr); took.code != http.StatusNotFound {
		t.Fatalf("adopt with no key = %d %s, want 404", took.code, took.raw)
	}
	if took := h.do("POST", "/v1/m/sessions/engine-keys/grok/adopt", root, hdr); took.code != http.StatusBadRequest {
		t.Fatalf("adopt for a tool with no engine key = %d %s, want 400", took.code, took.raw)
	}
}

// A person whose own account of the tool is signed in keeps it: the key never replaces a login.
func TestTheEngineKeyNeverReplacesASignedInOwnAccount(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", engineTestKey)
	m, h, _ := engineKeyHarness(t)
	m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, true, nil }
	root := h.adminLogin()
	tenant := h.createOrg(root, "signed")
	hdr := tenantHdr(tenant)
	if own := h.doJSON("POST", "/v1/m/sessions/provider-accounts/mine", root, map[string]any{"driver": "claude"}, hdr); own.code != http.StatusCreated {
		t.Fatalf("own account = %d %s", own.code, own.raw)
	}
	if offer := h.do("GET", "/v1/m/sessions/engine-keys", root, hdr); offer.code != http.StatusOK {
		t.Fatalf("offer = %d %s", offer.code, offer.raw)
	} else if items, _ := offer.body["items"].([]any); len(items) != 0 {
		t.Fatalf("offered beside an own account = %s", offer.raw)
	}
	if took := h.do("POST", "/v1/m/sessions/engine-keys/claude/adopt", root, hdr); took.code != http.StatusConflict {
		t.Fatalf("adopt over a signed-in own account = %d %s, want 409", took.code, took.raw)
	}
}
