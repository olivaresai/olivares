// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Shared vaults are Business (EDITIONS X7) and the Community build does not carry them (rule 5,
// section 3.15). A shared vault a licensed server stored, with a person granted the read and the
// write right at its folder, opens nothing here. Writing, revealing, the authenticator code and
// removal answer 403 edition_required naming Olivares AI Business, without the value, and the
// list leaves the item out. The item stays stored,
// so the same server reads it again with a license. The person's own vault is untouched.
func TestCommunityOpensNoSharedVault(t *testing.T) {
	grants := &vaultGrants{}
	svc := (*auth.SecretStore)(nil)
	h := newHarnessOpts(t, func(o *api.Options) {
		svc = auth.NewSecretStore(o.Store, fakeSealer{})
		o.SecretStore = svc
		o.Authorizer = auth.NewAuthorizer(&vaultOverlay{}, auth.WithScopedGrants(grants))
	})
	root := h.adminLogin()
	tenant := h.createOrg(root, "community-vault-co")
	f := vaultFixture{h: h, root: root, tenant: tenant}
	ana := h.mkMember(root, "ana@community-vault.io", "fixturepass1", auth.RoleViewer, tenant)
	anaP := h.principalOf(ana)

	var vault model.ID
	if err := h.st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		v, err := sc.Resources().Create(context.Background(), model.Resource{Name: "team", Kind: "folder", URI: auth.SharedVaultURIPrefix + "team"})
		vault = v.ID
		return err
	}); err != nil {
		t.Fatalf("seed the shared vault: %v", err)
	}
	grants.set(anaP.UserID, "resource:read", vault, true)
	grants.set(anaP.UserID, "resource:write", vault, true)
	stored := f.item(vault, "bank")
	if _, err := svc.Put(context.Background(), anaP, tenant, stored, vaultValue, ""); err != nil {
		t.Fatalf("store the shared vault's item as a licensed server did: %v", err)
	}

	for what, got := range map[string]resp{
		"write a new item": f.put(ana, f.item(vault, "new"), vaultValue),
		"replace the item": f.put(ana, stored, vaultValue),
		"reveal the item":  f.reveal(ana, stored),
		"read the code":    f.code(ana, stored),
		"remove the item":  h.do("DELETE", vaultScopePath, ana, map[string]any{"name": stored}, tenantHdr(tenant)),
	} {
		e, _ := got.body["error"].(map[string]any)
		if got.code != http.StatusForbidden || e["code"] != "edition_required" || e["edition"] != "business" ||
			e["capability"] != "shared-vaults" || e["message"] != "A shared vault is part of Olivares AI Business." ||
			strings.Contains(got.raw, vaultText) {
			t.Errorf("%s of a shared vault in Community = %d %s, want 403 edition_required naming Olivares AI Business, without the value", what, got.code, got.raw)
		}
	}
	// Another person's item is not a shared vault's: it keeps the plain refusal, which names
	// no edition.
	other := h.mkMember(root, "other@community-vault.io", "fixturepass1", auth.RoleViewer, tenant)
	theirs := f.item(h.principalOf(other).UserID, "own")
	if got := f.put(other, theirs, vaultValue); got.code != http.StatusOK {
		t.Fatalf("a put into the other person's own vault = %d %s", got.code, got.raw)
	}
	if got := f.reveal(ana, theirs); got.code != http.StatusForbidden || strings.Contains(got.raw, "edition_required") || strings.Contains(got.raw, vaultText) {
		t.Errorf("reveal of another person's item = %d %s, want the plain 403 without an edition", got.code, got.raw)
	}
	if names := listed(t, f.list(ana)); len(names) != 0 {
		t.Errorf("the list in Community shows %v, want no item of a shared vault", names)
	}
	if _, ok, err := svc.Get(context.Background(), tenant, stored); err != nil || !ok {
		t.Errorf("the shared vault's item after the refusals: present=%v err=%v, want it still stored", ok, err)
	}
	if _, ok, _ := svc.Get(context.Background(), tenant, f.item(vault, "new")); ok {
		t.Error("the refused write stored a new item")
	}

	// The person's own vault works as before.
	mine := f.item(anaP.UserID, "own")
	if got := f.put(ana, mine, vaultValue); got.code != http.StatusOK {
		t.Fatalf("a put into the person's own vault = %d %s", got.code, got.raw)
	}
	if got := f.reveal(ana, mine); got.code != http.StatusOK || got.body["value"] != vaultValue {
		t.Errorf("reveal of the person's own item = %d %s", got.code, got.raw)
	}
}
