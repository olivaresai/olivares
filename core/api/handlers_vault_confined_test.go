// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// confinedMember makes a member whose membership is placed in (confined to) a department of
// the fixture's organization, and returns their session and id.
func (f vaultFixture) confinedMember(email, role string) (string, model.ID) {
	f.h.t.Helper()
	ctx := context.Background()
	var dept model.ID
	if err := f.h.st.Mutate(ctx, f.tenant, func(sc store.Scope) error {
		ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: "Legal " + email, Slug: "legal-" + strings.ReplaceAll(strings.Split(email, "@")[0], ".", "-"), Status: model.StatusActive})
		dept = ws.ID
		return err
	}); err != nil {
		f.h.t.Fatalf("make the department: %v", err)
	}
	r := f.h.do("POST", "/v1/users", f.root, map[string]any{
		"email": email, "password": "fixturepass1", "tenant": f.tenant.String(), "role": role, "workspace_id": dept.String(),
	}, nil)
	if r.code != http.StatusCreated {
		f.h.t.Fatalf("create the confined member %s = %d %s", email, r.code, r.raw)
	}
	token := f.h.login(email, "fixturepass1")
	return token, f.h.principalOf(token).UserID
}

// A person placed in a department keeps a vault of their own, as every person does: the
// tenant scope admits them for vault names. It admits them for nothing else: the
// organization's mcp/, env/ and credential/ secrets stay refused (403, no value) and unlisted,
// for a confined administrator too, and another person's vault item stays theirs.
func TestAPersonPlacedInADepartmentKeepsTheirVaultAndReachesNoOrganizationSecret(t *testing.T) {
	f := newVaultFixture(t)
	f.put(f.alice, "env/GITHUB_TOKEN", "org-env-secret-0452")
	f.put(f.alice, "mcp/github", "org-mcp-secret-0452")
	aliceItem := f.item(f.aliceID, "bank")
	f.put(f.alice, aliceItem, bobValue)

	for _, role := range []string{auth.RoleViewer, auth.RoleAdmin} {
		token, id := f.confinedMember(role+"@legal.vault.io", role)
		own := f.item(id, "notary")
		if got := f.put(token, own, vaultValue); got.code != http.StatusOK {
			t.Fatalf("a confined %s keeping an item in their own vault = %d %s, want 200", role, got.code, got.raw)
		}
		if got := f.reveal(token, own); got.code != http.StatusOK || !strings.Contains(got.raw, vaultText) {
			t.Fatalf("a confined %s reading their own item = %d %s, want it", role, got.code, got.raw)
		}
		names := listed(t, f.list(token))
		if _, mine := names[own]; len(names) != 1 || !mine {
			t.Fatalf("a confined %s lists %v, want only their own item", role, names)
		}
		for _, name := range []string{"env/GITHUB_TOKEN", "mcp/github", "env/NEW", "credential/new", aliceItem} {
			for verb, got := range map[string]resp{
				"put":    f.put(token, name, "confined-value"),
				"delete": f.h.do("DELETE", vaultScopePath, token, map[string]any{"name": name}, tenantHdr(f.tenant)),
				"reveal": f.reveal(token, name),
			} {
				if got.code != http.StatusForbidden || strings.Contains(got.raw, "0452") || strings.Contains(got.raw, vaultText) {
					t.Errorf("a confined %s: %s %s = %d %s, want 403 without a value", role, verb, name, got.code, got.raw)
				}
			}
		}
	}
	if names := listed(t, f.list(f.alice)); len(names) != 3 {
		t.Fatalf("after the refusals the administrator lists %v, want the two organization secrets and her item", names)
	}
}

// A person holding the built-in member role (confined to a department) keeps a personal
// vault and reaches no organization secret: secretScope admits every tenant member via the
// member door while enforcing per-item vault ownership and tenant-admin checks.
func TestMemberRolePlacedInADepartmentKeepsTheirVaultAndReachesNoOrganizationSecret(t *testing.T) {
	f := newVaultFixture(t)
	f.h.authr.SetMemberRoleGate(func() error { return nil })
	f.put(f.alice, "env/GITHUB_TOKEN", "org-env-secret-0452")
	f.put(f.alice, "mcp/github", "org-mcp-secret-0452")
	aliceItem := f.item(f.aliceID, "bank")
	f.put(f.alice, aliceItem, bobValue)

	token, id := f.confinedMember("member@legal.vault.io", auth.RoleMember)
	own := f.item(id, "notary")
	if got := f.put(token, own, vaultValue); got.code != http.StatusOK {
		t.Fatalf("a confined member keeping an item in their own vault = %d %s, want 200", got.code, got.raw)
	}
	if got := f.reveal(token, own); got.code != http.StatusOK || !strings.Contains(got.raw, vaultText) {
		t.Fatalf("a confined member reading their own item = %d %s, want it", got.code, got.raw)
	}
	if got := f.h.do("POST", "/v1/console/secrets/generate?scope=tenant", token, map[string]any{}, tenantHdr(f.tenant)); got.code != http.StatusOK {
		t.Fatalf("a confined member generating a password = %d %s, want 200", got.code, got.raw)
	}
	names := listed(t, f.list(token))
	if _, mine := names[own]; len(names) != 1 || !mine {
		t.Fatalf("a confined member lists %v, want only their own item", names)
	}
	for _, name := range []string{"env/GITHUB_TOKEN", "mcp/github", "env/NEW", "credential/new", aliceItem} {
		for verb, got := range map[string]resp{
			"put":    f.put(token, name, "confined-value"),
			"delete": f.h.do("DELETE", vaultScopePath, token, map[string]any{"name": name}, tenantHdr(f.tenant)),
			"reveal": f.reveal(token, name),
		} {
			if got.code != http.StatusForbidden || strings.Contains(got.raw, "0452") || strings.Contains(got.raw, vaultText) {
				t.Errorf("a confined member: %s %s = %d %s, want 403 without a value", verb, name, got.code, got.raw)
			}
		}
	}
}
