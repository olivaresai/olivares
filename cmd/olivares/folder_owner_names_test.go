// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"testing"

	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

// The folder listing names the owner of each person's folder from the account store: the
// name the person shows and their email, and nothing for an id no account holds.
func TestFolderOwnerNamesReadTheAccountStore(t *testing.T) {
	st, err := coreengine.Open(t.Context(), store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.System(t.Context(), func(sys store.SystemScope) error {
		_, err := sys.EnsureSystemTenant(t.Context())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var olivia, liam model.User
	if err := st.AuthMutate(t.Context(), func(as store.AuthScope) error {
		var err error
		if olivia, err = as.Users().Create(t.Context(), model.User{Email: "olivia.hayes@larkspur.example", DisplayName: "Olivia Hayes", Status: model.StatusActive}); err != nil {
			return err
		}
		liam, err = as.Users().Create(t.Context(), model.User{Email: "liam.foster@larkspur.example", Status: model.StatusActive})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	gone := model.NewID()
	names, err := folderOwnerNames(st)(t.Context(), model.TenantID(model.NewID()), []model.ID{olivia.ID, liam.ID, gone})
	if err != nil {
		t.Fatal(err)
	}
	want := map[model.ID]sessions.PersonName{
		olivia.ID: {DisplayName: "Olivia Hayes", Email: "olivia.hayes@larkspur.example"},
		liam.ID:   {Email: "liam.foster@larkspur.example"},
	}
	if len(names) != len(want) || names[olivia.ID] != want[olivia.ID] || names[liam.ID] != want[liam.ID] {
		t.Fatalf("owner names = %v, want %v", names, want)
	}
}

func TestFolderActorRolesReadTheAccountStore(t *testing.T) {
	st, err := coreengine.Open(t.Context(), store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var tenant model.TenantID
	if err := st.System(t.Context(), func(sys store.SystemScope) error {
		if _, err := sys.EnsureSystemTenant(t.Context()); err != nil {
			return err
		}
		org, err := sys.CreateOrg(t.Context(), model.Org{Name: "Roles", Slug: "roles", Status: model.StatusActive})
		tenant = org.TenantID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var root, admin, editor model.User
	if err := st.AuthMutate(t.Context(), func(as store.AuthScope) error {
		var err error
		if root, err = as.Users().Create(t.Context(), model.User{Email: "root@roles.example", Status: model.StatusActive, IsSuperadmin: true}); err != nil {
			return err
		}
		if admin, err = as.Users().Create(t.Context(), model.User{Email: "admin@roles.example", Status: model.StatusActive}); err != nil {
			return err
		}
		if editor, err = as.Users().Create(t.Context(), model.User{Email: "editor@roles.example", Status: model.StatusActive}); err != nil {
			return err
		}
		if _, err := as.Memberships().Create(t.Context(), model.Membership{UserID: admin.ID, TargetTenantID: tenant, Role: "admin"}); err != nil {
			return err
		}
		_, err = as.Memberships().Create(t.Context(), model.Membership{UserID: editor.ID, TargetTenantID: tenant, Role: "editor"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	gone := model.NewID()
	roles, err := folderActorRoles(st)(t.Context(), tenant, []model.ID{root.ID, admin.ID, editor.ID, gone})
	if err != nil {
		t.Fatal(err)
	}
	if roles[root.ID] != "superadmin" || roles[admin.ID] != "admin" || roles[editor.ID] != "editor" || roles[gone] != "" {
		t.Fatalf("actor roles = %v", roles)
	}
}
