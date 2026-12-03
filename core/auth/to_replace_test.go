// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// TestARemovalKeepsEachVaultThePersonCouldRead (enterprise): what a removed person could
// read is asked only while they are a member, so the leaver entry keeps each shared vault as the
// edition answered it: the vault, every share that reached the person with its role, and the
// names of its items. Read back from the stored entry, it is the same list, and the item names
// are the "<vault> / <item>" list the removal keeps already. An edition with no shared vaults
// keeps no vault list: its entry is the one it was.
func TestARemovalKeepsEachVaultThePersonCouldRead(t *testing.T) {
	ctx := context.Background()
	st := testStore(t)
	a := auth.NewAuthenticator(st, nil)
	super := mustSuperadmin(t, ctx, a)
	tenant := provisionTenant(t, st, "acme")
	member := func(email string) model.ID {
		t.Helper()
		u, err := a.CreateUser(ctx, super, auth.NewUser{Email: email, Password: "pw-" + model.NewID().String(), Tenant: tenant, Role: auth.RoleViewer})
		if err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	ana, luis := member("ana@acme.com"), member("luis@acme.com")

	vaults := []auth.VaultCouldRead{
		{ID: model.NewID().String(), Name: "Contabilidad", Items: []string{"banco", "hacienda"}, Through: []auth.VaultReadThrough{
			{Kind: "department", Name: "Contabilidad", SubjectRef: model.NewID().String(), Role: auth.RoleViewer, Workspace: model.NewID().String()},
			{Kind: "direct", Role: auth.RoleEditor},
		}},
		{ID: model.NewID().String(), Name: "Auditoria", Items: []string{}, Through: []auth.VaultReadThrough{
			{Kind: "group", Name: "Auditores", SubjectRef: model.NewID().String(), Role: auth.RoleEditor},
		}},
	}
	a.UseToReplace(func(_ context.Context, _ model.TenantID, user model.ID) (auth.ToReplace, error) {
		if user != ana {
			return auth.ToReplace{}, nil
		}
		return auth.ToReplace{Vaults: vaults, VaultItems: auth.VaultItemNames(vaults)}, nil
	})
	for _, id := range []model.ID{ana, luis} {
		if err := a.RemoveMember(ctx, super, tenant, id); err != nil {
			t.Fatalf("RemoveMember(%s) = %v", id, err)
		}
	}
	left := tenantEventsNamed(t, ctx, st, tenant, leaverAction)
	if len(left) != 2 {
		t.Fatalf("the tenant's record holds %d leaver entries, want 2", len(left))
	}

	list, unread, found := auth.ToReplaceOf(left[0].Meta)
	if !found || unread != "" {
		t.Fatalf("Ana's leaver entry keeps found=%v unread=%q, want her list", found, unread)
	}
	if !reflect.DeepEqual(list.Vaults, vaults) {
		t.Errorf("Ana's leaver entry keeps the vaults %+v, want %+v", list.Vaults, vaults)
	}
	if want := []string{"Contabilidad / banco", "Contabilidad / hacienda"}; !slices.Equal(list.VaultItems, want) {
		t.Errorf("Ana's leaver entry keeps the vault items %v, want %v", list.VaultItems, want)
	}

	// Luis's edition answered no vault list: his entry keeps none, as an entry did before.
	kept, _ := left[1].Meta["to_replace"].(map[string]any)
	if _, has := kept["vaults"]; has || kept == nil {
		t.Errorf("Luis's leaver entry keeps %v, want what to replace without a vault list", kept)
	}
	if list, _, found := auth.ToReplaceOf(left[1].Meta); !found || list.Vaults != nil {
		t.Errorf("Luis's list reads back as vaults %v (found %v), want none", list.Vaults, found)
	}
}

// Empty vaults still carry an array when the retained record is served as JSON.
func TestVaultCouldReadItemsIsAlwaysAnArray(t *testing.T) {
	for _, items := range [][]string{nil, {}, {"Service key"}} {
		data, err := json.Marshal(auth.VaultCouldRead{ID: "vault", Name: "Shared", Items: items})
		if err != nil {
			t.Fatal(err)
		}
		var wire map[string]json.RawMessage
		if err := json.Unmarshal(data, &wire); err != nil {
			t.Fatal(err)
		}
		if len(wire["items"]) == 0 || wire["items"][0] != '[' {
			t.Fatalf("vault items must be an array: %s", data)
		}
		var got []string
		if err := json.Unmarshal(wire["items"], &got); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, items) {
			t.Fatalf("vault item names changed: got %v, want %v", got, items)
		}
	}
}
