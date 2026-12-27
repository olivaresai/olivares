// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Config.DirectoryChanged is told the tenants whose directory a committed transaction
// changed, or whose departments it did, with the change already readable, and nothing of a
// transaction that changed neither or did not commit.
func TestDirectoryChangedIsToldOfCommittedDirectoryWrites(t *testing.T) {
	ctx := context.Background()
	var st store.Store
	var user model.User
	var told [][]model.TenantID
	roles := make(chan []string, 1) // the person's roles, as what the call started reads them
	st, err := Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true,
		DirectoryChanged: func(tenants []model.TenantID) {
			told = append(told, tenants)
			if user.ID.IsZero() {
				return
			}
			go func(user model.ID) {
				var read []string
				if err := st.AuthView(ctx, func(as store.AuthScope) error {
					rows, _, err := as.Memberships().List(ctx, model.Query{Filters: []model.Filter{{Column: "user_id", Op: model.OpEq, Value: user.String()}}})
					for _, m := range rows {
						read = append(read, m.Role)
					}
					return err
				}); err != nil {
					t.Error(err)
				}
				roles <- read
			}(user.ID)
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	tenant, other := provisionTenant(t, st, "directory-told"), provisionTenant(t, st, "directory-not-told")
	write := func(fn func(store.AuthScope) error) error {
		told = nil
		return st.AuthMutate(ctx, fn)
	}
	expect := func(what string, tenants []model.TenantID, role string) {
		t.Helper()
		if len(tenants) == 0 {
			if len(told) != 0 {
				t.Errorf("%s: told of %v, want nothing", what, told)
			}
			return
		}
		if len(told) != 1 || !slices.Equal(told[0], tenants) {
			t.Errorf("%s: told of %v, want once of %v", what, told, tenants)
		}
		if len(told) == 0 {
			return
		}
		if read := <-roles; !slices.Equal(read, []string{role}) {
			t.Errorf("%s: the roles read from the call are %v, want the committed %q", what, read, role)
		}
	}

	if err := write(func(as store.AuthScope) error {
		var err error
		user, err = as.Users().Create(ctx, model.User{Email: "directory-told@example.test", Status: model.StatusActive})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	expect("an account in no organization", nil, "")

	var membership model.Membership
	if err := write(func(as store.AuthScope) error {
		var err error
		membership, err = as.Memberships().Create(ctx, model.Membership{UserID: user.ID, TargetTenantID: tenant, Role: "editor"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	expect("a membership", []model.TenantID{tenant}, "editor")

	membership.Role = "viewer"
	if err := write(func(as store.AuthScope) error {
		var err error
		membership, err = as.Memberships().Update(ctx, membership)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	expect("a role", []model.TenantID{tenant}, "viewer")

	abandoned := errors.New("abandoned")
	if err := write(func(as store.AuthScope) error {
		if err := as.Memberships().Delete(ctx, membership.ID); err != nil {
			return err
		}
		return abandoned
	}); !errors.Is(err, abandoned) {
		t.Fatalf("the abandoned write = %v", err)
	}
	expect("a write that was rolled back", nil, "")

	var above, below model.Workspace
	inTenant := func(fn func(store.Scope) error) {
		t.Helper()
		told = nil
		if err := st.Mutate(ctx, tenant, fn); err != nil {
			t.Fatal(err)
		}
	}
	inTenant(func(sc store.Scope) error {
		var err error
		if above, err = sc.Workspaces().Create(ctx, model.Workspace{Name: "above", Slug: "above", Status: model.StatusActive}); err != nil {
			return err
		}
		below, err = sc.Workspaces().Create(ctx, model.Workspace{Name: "below", Slug: "below", Status: model.StatusActive})
		return err
	})
	expect("a new department, which holds nothing yet", nil, "")
	inTenant(func(sc store.Scope) error {
		var err error
		below, err = sc.Workspaces().SetParent(ctx, below.ID, above.ID)
		return err
	})
	expect("a department moved", []model.TenantID{tenant}, "viewer")
	below.Status = model.StatusInactive
	inTenant(func(sc store.Scope) error {
		_, err := sc.Workspaces().Update(ctx, below)
		return err
	})
	expect("a department archived", []model.TenantID{tenant}, "viewer")
	inTenant(func(sc store.Scope) error { return sc.Workspaces().Delete(ctx, below.ID) })
	expect("a department deleted", []model.TenantID{tenant}, "viewer")

	told = nil
	if err := st.Mutate(ctx, other, func(sc store.Scope) error {
		_, err := sc.Resources().Create(ctx, model.Resource{Name: "accounting", Kind: "folder"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	expect("a row that is no part of the directory", nil, "")
}
