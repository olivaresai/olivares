// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/internal/pgtest"
	"github.com/olivaresai/olivares/core/internal/store/sqlstore"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestGroupTokenBackfillOnUpgrade(t *testing.T) {
	for _, engine := range store.SupportedEngines() {
		t.Run(string(engine), func(t *testing.T) {
			ctx := context.Background()
			cfg := store.Config{Engine: engine, DSN: filepath.Join(t.TempDir(), "upgrade.db"), Debug: true}
			if engine == store.EnginePostgres {
				dsns := pgtest.Isolate(t, sqlstore.ProvisionPostgres, pgtest.SplitOwner)
				cfg.DSN, cfg.OwnerDSN, cfg.AdminDSN = dsns.App, dsns.Owner, dsns.Admin
			}
			st, err := sqlstore.Open(ctx, cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			a := auth.NewAuthenticator(st, nil)
			super := mustSuperadmin(t, ctx, a)
			tenant := provisionTenant(t, st, "acme")
			uid, _ := mustMember(t, ctx, a, super, tenant, "group@acme.test", auth.RoleViewer)
			directID, direct := mustMember(t, ctx, a, super, tenant, "direct@acme.test", auth.RoleAdmin)
			group := authtest.Group(t, st, tenant, "Admins", "admins", uid, directID)
			authtest.Edit(t, st, group.Group.ID, func(g *model.UserGroup) { g.MappedRole = auth.RoleAdmin }) // the mapping writer is Business
			groupToken, groupRow, err := a.IssueToken(ctx, loginPrincipal(t, ctx, a, "group@acme.test"), auth.TokenSpec{
				Name: "legacy-group", BoundTenant: tenant, Role: auth.RoleAdmin,
			})
			if err != nil {
				t.Fatal(err)
			}
			lowerToken, lowerRow, err := a.IssueToken(ctx, loginPrincipal(t, ctx, a, "group@acme.test"), auth.TokenSpec{
				Name: "legacy-lower-role", BoundTenant: tenant, Role: auth.RoleEditor,
			})
			if err != nil {
				t.Fatal(err)
			}
			directToken, directRow, err := a.IssueToken(ctx, direct, auth.TokenSpec{
				Name: "legacy-direct", BoundTenant: tenant, Role: auth.RoleAdmin,
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}

			driver, dsn := "sqlite", cfg.DSN
			if engine == store.EnginePostgres {
				driver, dsn = "pgx", cfg.OwnerDSN
			}
			db, err := sql.Open(driver, dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			for _, stmt := range rewindCoreTo(t, engine, groupDerivedTokenRoleVersion) {
				if _, err := db.ExecContext(ctx, stmt); err != nil {
					t.Fatalf("%s: %v", stmt, err)
				}
			}

			reopened, err := sqlstore.Open(ctx, cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			a = auth.NewAuthenticator(reopened, nil)
			gotGroup, err := a.GetToken(ctx, groupRow.ID)
			if err != nil || !gotGroup.GroupDerivedRole {
				t.Fatalf("legacy group token provenance = %v, %v, want derived", gotGroup.GroupDerivedRole, err)
			}
			gotLower, err := a.GetToken(ctx, lowerRow.ID)
			if err != nil || !gotLower.GroupDerivedRole {
				t.Fatalf("legacy lower-role token provenance = %v, %v, want derived", gotLower.GroupDerivedRole, err)
			}
			gotDirect, err := a.GetToken(ctx, directRow.ID)
			if err != nil || gotDirect.GroupDerivedRole {
				t.Fatalf("legacy direct token provenance = %v, %v, want direct", gotDirect.GroupDerivedRole, err)
			}
			authtest.Delete(t, reopened, group.Group.ID)
			principal, err := a.Authenticate(ctx, groupToken)
			if err != nil {
				t.Fatal(err)
			}
			if role, ok := principal.RoleIn(tenant); !ok || role != auth.RoleViewer {
				t.Fatalf("upgraded group token role after group deletion = %q, %v, want viewer", role, ok)
			}
			principal, err = a.Authenticate(ctx, lowerToken)
			if err != nil {
				t.Fatal(err)
			}
			if role, ok := principal.RoleIn(tenant); !ok || role != auth.RoleViewer {
				t.Fatalf("upgraded lower-role token after group deletion = %q, %v, want viewer", role, ok)
			}
			principal, err = a.Authenticate(ctx, directToken)
			if err != nil {
				t.Fatal(err)
			}
			if role, ok := principal.RoleIn(tenant); !ok || role != auth.RoleAdmin {
				t.Fatalf("upgraded direct token role after group deletion = %q, %v, want admin", role, ok)
			}
		})
	}
}

// groupDerivedTokenRoleVersion is the core version that adds a token's group provenance and
// backfills it: the store is taken back to just before it.
const groupDerivedTokenRoleVersion = 29

// coreVersionUndo is the schema a rewound core version added that its reapplication must find
// absent to run its upgrade path again. A version without an entry reapplies over its schema
// as it is (it keeps a relation or column that is already there).
var coreVersionUndo = map[int][]string{
	39: {
		"ALTER TABLE users DROP COLUMN address_unconfirmed",
		"ALTER TABLE users DROP COLUMN sso_link_unconfirmed",
		"ALTER TABLE api_tokens DROP COLUMN step_up_owed",
	},
	34: {
		"ALTER TABLE secret_entries DROP COLUMN last_used_at",
		"ALTER TABLE secret_entries DROP COLUMN last_used_kind",
		"ALTER TABLE secret_entries DROP COLUMN last_used_person",
		"ALTER TABLE secret_entries DROP COLUMN last_used_session",
	},
	32: {"ALTER TABLE webauthn_credentials DROP COLUMN rp_id"},
	31: {"ALTER TABLE users DROP COLUMN password_change_required"},
	30: {"ALTER TABLE auth_sessions DROP COLUMN idp_session"},
	29: {"ALTER TABLE api_tokens DROP COLUMN group_derived_role"},
}

// rewindCoreTo is the statements that take a store back to just before core version target:
// every version the compiled plan registers from the newest down to target, each undone and
// its tracking row deleted, so the history stays a contiguous prefix of the plan whatever
// version comes next. The plan's permanent gaps (v12 reserved, v16 never registered) are not
// in it, so they are never rewound.
func rewindCoreTo(t *testing.T, engine store.Engine, target int) []string {
	t.Helper()
	plan, err := sqlstore.CompiledCoreMigrationVersions(engine)
	if err != nil {
		t.Fatal(err)
	}
	registered := map[int]bool{}
	for _, v := range plan {
		registered[v] = true
	}
	for v := range coreVersionUndo {
		if !registered[v] || v < target {
			t.Fatalf("the undo of core v%d is not a registered version from v%d on", v, target)
		}
	}
	var stmts []string
	for i := len(plan) - 1; i >= 0 && plan[i] >= target; i-- {
		stmts = append(stmts, coreVersionUndo[plan[i]]...)
		stmts = append(stmts, fmt.Sprintf("DELETE FROM schema_migrations_core WHERE version=%d", plan[i]))
	}
	return stmts
}
