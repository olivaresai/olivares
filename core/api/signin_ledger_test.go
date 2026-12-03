// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// ledgerEvents reads the organization's own record as token, optionally for one person.
func ledgerEvents(t *testing.T, h *harness, token string, tenant model.TenantID, actor string) []map[string]any {
	t.Helper()
	path := "/v1/audit?limit=500"
	if actor != "" {
		path += "&actor=" + actor
	}
	r := h.do("GET", path, token, nil, tenantHdr(tenant))
	if r.code != http.StatusOK {
		t.Fatalf("GET %s in %s = %d %s", path, tenant, r.code, r.raw)
	}
	items, _ := r.body["items"].([]any)
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		if m, ok := it.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// storedMeta is the stored canonical metadata of tenant's events of action ("" for every
// event), one per line, as the chain commits to it.
func storedMeta(t *testing.T, h *harness, tenant model.TenantID, action string) string {
	t.Helper()
	var out strings.Builder
	if err := h.st.View(context.Background(), tenant, func(sc store.Scope) error {
		walker, ok := sc.Audit().(store.CanonicalWalker)
		if !ok {
			t.Fatal("the audit log cannot walk its stored metadata")
		}
		return walker.WalkCanonical(context.Background(), 1, func(ev model.AuditEvent, meta string, _ []byte) error {
			if action == "" || ev.Action == action {
				out.WriteString(meta)
				out.WriteByte('\n')
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func actionsOf(events []map[string]any) []string {
	out := make([]string, 0, len(events))
	for _, e := range events {
		a, _ := e["action"].(string)
		out = append(out, a)
	}
	slices.Sort(out)
	return out
}

// eventOf is the first event of action, or nil.
func eventOf(events []map[string]any, action string) map[string]any {
	for _, e := range events {
		if e["action"] == action {
			return e
		}
	}
	return nil
}

// COURSE.md journey 8: the organization's administrator sees who signed in to the
// organization, who failed to and who signed out, in the organization's own record. It was
// written on the system chain alone, which only the superadmin reads. A failure by a name
// the server does not know stays there, and another organization's administrator never
// sees any of it. The record names the person, the method and the session, never the
// password or the token, and the chain still verifies.
func TestASignInIsInTheOrganizationsOwnRecord(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		super := h.elevatedAdmin()
		tA := h.createOrg(super, "ledger-a")
		tB := h.createOrg(super, "ledger-b")
		h.onboardPassword(super, tA, "admin@ledger-a.example", auth.RoleAdmin, consentPassword)
		h.onboardPassword(super, tB, "admin@ledger-b.example", auth.RoleAdmin, consentPassword)
		adminA := h.login("admin@ledger-a.example", consentPassword)
		adminB := h.login("admin@ledger-b.example", consentPassword)
		if h.principalOf(adminA).Superadmin {
			t.Fatal("the organization's administrator is the superadmin; the case needs one who is not")
		}
		member := h.onboardPassword(super, tA, "ana@ledger-a.example", auth.RoleViewer, consentPassword)
		person := "user:" + member.String()

		const wrong = "not-the-password-31415"
		if r := h.do("POST", "/v1/auth/login", "", map[string]any{"email": "ana@ledger-a.example", "password": wrong}, nil); r.code != http.StatusUnauthorized {
			t.Fatalf("a wrong password = %d %s, want 401", r.code, r.raw)
		}
		if r := h.do("POST", "/v1/auth/login", "", map[string]any{"email": "nobody@ledger-a.example", "password": wrong}, nil); r.code != http.StatusUnauthorized {
			t.Fatalf("an unknown name = %d %s, want 401", r.code, r.raw)
		}
		session := h.login("ana@ledger-a.example", consentPassword)
		sessionID := h.principalOf(session).CredID.String()
		if r := h.do("POST", "/v1/auth/logout", session, nil, nil); r.code != http.StatusNoContent {
			t.Fatalf("sign-out = %d %s, want 204", r.code, r.raw)
		}
		h.authr.WaitSignInRecords()

		// Rows 1-4: the organization's administrator reads them, filtered by the person.
		mine := ledgerEvents(t, h, adminA, tA, person)
		for _, action := range []string{"auth.login", "auth.login.failed", "auth.logout"} {
			if eventOf(mine, action) == nil {
				t.Errorf("the organization's record holds no %s of the person; it holds %v", action, actionsOf(mine))
			}
		}
		if login := eventOf(mine, "auth.login"); login != nil && login["target_id"] != member.String() {
			t.Errorf("the sign-in names %v, want the person %s", login["target_id"], member)
		}
		stored := storedMeta(t, h, tA, "auth.login")
		if !strings.Contains(stored, `"session":"`+sessionID+`"`) || !strings.Contains(stored, `"method":"pwd"`) {
			t.Errorf("the stored sign-in names %s, want the session %s and the method pwd", stored, sessionID)
		}
		if logout := eventOf(mine, "auth.logout"); logout != nil && logout["target_id"] != sessionID {
			t.Errorf("the sign-out names session %v, want %s", logout["target_id"], sessionID)
		}
		// The person filter holds: nobody else's events are in the person's answer.
		for _, e := range mine {
			if e["actor"] != person {
				t.Errorf("the person's answer holds an event of %v", e["actor"])
			}
		}

		whole := ledgerEvents(t, h, adminA, tA, "")
		for _, e := range whole {
			if e["action"] == "auth.login.failed" && e["actor"] != person {
				t.Errorf("the organization's record holds a failed sign-in of %v: a name the server does not know stays on the system chain", e["actor"])
			}
		}

		// Row 5: the other organization's administrator sees none of it.
		for _, e := range ledgerEvents(t, h, adminB, tB, "") {
			if e["actor"] == person || (e["action"] == "auth.login.failed" && e["actor"] == "anonymous") {
				t.Errorf("organization B's record holds %v by %v", e["action"], e["actor"])
			}
		}

		// The system chain keeps what it recorded before.
		system := h.do("GET", "/v1/audit/system?limit=500", super, nil, nil)
		if system.code != http.StatusOK || !strings.Contains(system.raw, `"auth.login.failed"`) || !strings.Contains(system.raw, `"auth.logout"`) {
			t.Fatalf("the system chain lost a sign-in act: %d", system.code)
		}

		// No password, no token, in either record, as answered or as stored.
		for name, raw := range map[string]string{
			"organization":        h.do("GET", "/v1/audit?limit=500", adminA, nil, tenantHdr(tA)).raw,
			"organization stored": storedMeta(t, h, tA, ""),
			"system":              system.raw,
		} {
			for _, secret := range []string{wrong, consentPassword, session} {
				if strings.Contains(raw, secret) {
					t.Errorf("the %s record carries a password or a token", name)
				}
			}
		}

		// Row 6: the organization's chain still verifies.
		if _, _, err := h.signer.Checkpoint(context.Background(), h.st, tA); err != nil {
			t.Fatal(err)
		}
		if r := h.do("GET", "/v1/audit/verify", adminA, nil, tenantHdr(tA)); r.code != http.StatusOK || r.body["ok"] != true {
			t.Fatalf("verify of the organization's chain = %d %s", r.code, r.raw)
		}
	})
}

// An account-scope session acts in every organization its account is a member of, so its
// sign-in is in each of their records and in no other; a session confined to one
// organization is in that one's alone.
func TestAnAccountScopeSignInIsInTheRecordOfEachOfItsOrganizations(t *testing.T) {
	onEachEngine(t, nil, func(t *testing.T, h *harness) {
		super := h.elevatedAdmin()
		tA := h.createOrg(super, "scope-a")
		tB := h.createOrg(super, "scope-b")
		tC := h.createOrg(super, "scope-c")
		for _, org := range []struct {
			tenant model.TenantID
			email  string
		}{{tA, "admin@scope-a.example"}, {tB, "admin@scope-b.example"}, {tC, "admin@scope-c.example"}} {
			h.onboardPassword(super, org.tenant, org.email, auth.RoleAdmin, consentPassword)
		}
		admins := map[model.TenantID]string{
			tA: h.login("admin@scope-a.example", consentPassword),
			tB: h.login("admin@scope-b.example", consentPassword),
			tC: h.login("admin@scope-c.example", consentPassword),
		}
		shared, _ := h.sharedAccount(super, "shared@scope.example", tA, tB)
		h.authr.WaitSignInRecords()
		person := "user:" + shared.String()
		for tenant, want := range map[model.TenantID]bool{tA: true, tB: true, tC: false} {
			got := eventOf(ledgerEvents(t, h, admins[tenant], tenant, person), "auth.login") != nil
			if got != want {
				t.Errorf("the sign-in of an account-scope session is in %s's record: %v, want %v", tenant, got, want)
			}
		}

		// A tenant-custody account: its session is confined to its organization.
		confined := h.onboardPassword(super, tA, "conf@scope-a.example", auth.RoleViewer, consentPassword)
		h.seedMembership(confined, tB, auth.RoleViewer)
		h.login("conf@scope-a.example", consentPassword)
		h.authr.WaitSignInRecords()
		if eventOf(ledgerEvents(t, h, admins[tA], tA, "user:"+confined.String()), "auth.login") == nil {
			t.Error("a confined session's sign-in is not in its organization's record")
		}
		if eventOf(ledgerEvents(t, h, admins[tB], tB, "user:"+confined.String()), "auth.login") != nil {
			t.Error("a session confined to organization A is in organization B's record")
		}
	})
}
