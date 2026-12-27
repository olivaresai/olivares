// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
)

// The owner of a shared vault administers that vault, through the vault's own routes. Unlike the
// administrator of a folder, who may delegate inside it, they are given no permission to read or
// author the organization's grants: not a person, not the people of a group, and not by the
// projection an earlier release stored, which gave it to them.
func TestTheOwnerOfAVaultAdministersThatVaultOnly(t *testing.T) {
	for _, backend := range []store.Engine{store.EngineSQLite, store.EnginePostgres} {
		t.Run(string(backend), func(t *testing.T) {
			opts := harnessOpts{}
			if backend == store.EnginePostgres {
				pg := enginetest.IsolatedPostgres(t)
				opts = harnessOpts{engine: backend, dsn: pg.App, adminDSN: pg.Admin}
			}
			h := newHarnessWith(t, opts)
			ctx := t.Context()
			root := h.adminLogin()
			tenant := h.createOrg(root, "vault-owners")
			keeperID, keeper := h.roleUser(root, tenant, "keeper@acme.test", auth.RoleEditor)
			memberID, _ := h.roleUser(root, tenant, "member@acme.test", auth.RoleEditor)
			leadID, lead := h.roleUser(root, tenant, "lead@acme.test", auth.RoleEditor)
			team := h.createGroup(h.principalOf(root), tenant, "Payroll", "", memberID)
			member := relogin(t, h, "member@acme.test")

			var vault, folder model.Resource
			if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) (err error) {
				if vault, err = sc.Resources().Create(ctx, model.Resource{Name: "Payroll", Kind: "folder", URI: auth.SharedVaultURIPrefix + "Payroll"}); err != nil {
					return err
				}
				folder, err = sc.Resources().Create(ctx, model.Resource{Name: "reports", Kind: "folder", URI: model.FolderRegistryURIPrefix + "reports"})
				return err
			}); err != nil {
				t.Fatal(err)
			}
			grant := func(kind, ref string, at model.ID) model.Record {
				return model.Record{
					"subject_kind": kind, "subject_ref": ref, "grant_role": auth.RoleOwner, "role_custom": false,
					"scope_tree": "folder", "scope_ref": at.String(), "scope_class": "", "created_by": "test", "note": "",
				}
			}
			if err := governance.SeedStoredAuthorizationForTest(ctx, h.st, tenant, map[model.Kind][]model.Record{
				"governance.scoped_grant": {
					grant("user", keeperID, vault.ID), grant("group", team.String(), vault.ID), grant("user", leadID, folder.ID),
				},
			}); err != nil {
				t.Fatal(err)
			}

			tokens := auth.NewAuthorizer(h.gov.RequestEvaluator(), auth.WithScopedGrants(h.gov.ScopedGrants()))
			check := func(when string) {
				t.Helper()
				if err := h.gov.ReloadActivePDP(ctx, tenant); err != nil {
					t.Fatalf("%s: read the projection: %v", when, err)
				}
				for _, person := range []struct {
					who, id, token string
					at             model.ID
					delegates      bool
				}{
					{"the owner of the vault", keeperID, keeper, vault.ID, false},
					{"a member of the group that owns the vault", memberID, member, vault.ID, false},
					{"the owner of the folder", leadID, lead, folder.ID, true},
				} {
					if d := h.scoped(tenant, h.principalOf(person.token), "resource:admin", person.at); d.Effect != auth.EffectGrant {
						t.Errorf("%s: %s no longer administers it", when, person.who)
					}
					held, _ := whoamiPerms(t, h, person.token, tenant)
					for _, permission := range []string{"governance:rbac:read", "governance:rbac:admin"} {
						if hasPerm(held, permission) != person.delegates {
							t.Errorf("%s: %s holds %s = %t, want %t", when, person.who, permission, !person.delegates, person.delegates)
						}
					}
					want := http.StatusForbidden
					if person.delegates {
						want = http.StatusOK
					}
					if r := h.do("GET", govPath+"/rbac/roles", person.token, nil, tenantHdr(tenant)); r.code != want {
						t.Errorf("%s: %s reads the organization's roles = %d %s, want %d", when, person.who, r.code, r.raw, want)
					}
					// An API token keeps the grants made to its owner: it administers only for the folder's.
					if got := tokens.GrantsAdminister(ctx, model.ID(person.id), tenant, auth.RoleEditor); got != person.delegates {
						t.Errorf("%s: a token of %s administers = %t, want %t", when, person.who, got, person.delegates)
					}
				}
			}
			check("as this release stores it")

			for _, earlier := range []struct {
				stored string
				ids    int
			}{{"with the grants' ids", 3}, {"without the newest grant's id", 2}, {"from before the grants had ids", 0}} {
				if err := governance.StoreEarlierProjectionForTest(ctx, h.st, tenant, earlier.ids); err != nil {
					t.Fatal(err)
				}
				check("as an earlier release stored it, " + earlier.stored)
			}

			// The pass that ends lapsed grants projects what is left again.
			if _, err := h.gov.SweepGrantExpiry(ctx, tenant); err != nil {
				t.Fatal(err)
			}
			check("projected again")
		})
	}
}
