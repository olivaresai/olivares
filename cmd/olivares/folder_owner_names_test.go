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
