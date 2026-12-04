// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/internal/pgtest"
	"github.com/olivaresai/olivares/core/internal/store/dialect"
	"github.com/olivaresai/olivares/core/internal/store/sqlstore"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// mcpUpgradeStore is a store taken back to the moment before the upgrade that
// states every MCP server's reach: its server lists hold what an earlier release
// wrote, and the next open is the first one by this release.
type mcpUpgradeStore struct {
	t      *testing.T
	cfg    store.Config
	driver string
	dsn    string
}

func newMCPUpgradeStore(t *testing.T, engine store.Engine) (mcpUpgradeStore, store.Store) {
	t.Helper()
	u := mcpUpgradeStore{t: t, cfg: store.Config{Engine: engine, DSN: filepath.Join(t.TempDir(), "upgrade.db"), Debug: true}}
	u.driver, u.dsn = "sqlite", u.cfg.DSN
	if engine == store.EnginePostgres {
		dsns := pgtest.Isolate(t, sqlstore.ProvisionPostgres, pgtest.SplitOwner)
		u.cfg.DSN, u.cfg.OwnerDSN, u.cfg.AdminDSN = dsns.App, dsns.Owner, dsns.Admin
		u.driver, u.dsn = "pgx", u.cfg.OwnerDSN
	}
	return u, u.open()
}

func (u mcpUpgradeStore) open() store.Store {
	u.t.Helper()
	st, err := sqlstore.Open(context.Background(), u.cfg, nil)
	if err != nil {
		u.t.Fatal(err)
	}
	return st
}

// inAuthPartition runs fn in one transaction on the closed store's database, as
// its owner, bound to the auth partition as the store binds it: without the bind
// PostgreSQL's row-level security refuses a statement on the source roster.
func (u mcpUpgradeStore) inAuthPartition(fn func(*sql.Tx)) {
	u.t.Helper()
	db, err := sql.Open(u.driver, u.dsn)
	if err != nil {
		u.t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		u.t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after commit
	dia, ok := dialect.New(u.cfg.Engine)
	if !ok {
		u.t.Fatalf("no dialect for engine %q", u.cfg.Engine)
	}
	if err := dia.BindTenant(context.Background(), tx, model.SystemTenantID); err != nil {
		u.t.Fatal(err)
	}
	fn(tx)
	if err := tx.Commit(); err != nil {
		u.t.Fatal(err)
	}
}

// exec runs statements on the closed store's database.
func (u mcpUpgradeStore) exec(statements ...string) {
	u.t.Helper()
	u.inAuthPartition(func(tx *sql.Tx) {
		for _, statement := range statements {
			if _, err := tx.ExecContext(context.Background(), statement); err != nil {
				u.t.Fatalf("%s: %v", statement, err)
			}
		}
	})
}

// stored returns the stored column of every server list, by organization.
func (u mcpUpgradeStore) stored() map[string]string {
	u.t.Helper()
	out := map[string]string{}
	u.inAuthPartition(func(tx *sql.Tx) {
		rows, err := tx.QueryContext(context.Background(), "SELECT tenant, config FROM source_defs WHERE name = 'mcp-gateway'")
		if err != nil {
			u.t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var tenant, config string
			if err := rows.Scan(&tenant, &config); err != nil {
				u.t.Fatal(err)
			}
			out[tenant] = config
		}
		if err := rows.Err(); err != nil {
			u.t.Fatal(err)
		}
	})
	return out
}

// mcpBeforeTheUpgrade takes the closed store back to before core migration v33. The
// versions after it go too, since a store's history is a contiguous prefix of the plan;
// v34 only adds nullable columns and finds them there.
const mcpBeforeTheUpgrade = "DELETE FROM schema_migrations_core WHERE version>=33"

// mcpList09 is a server list as release 0.9 stored it: no server states a reach.
func mcpList09(t *testing.T, untargeted, targeted, workspace string) string {
	t.Helper()
	server := func(id, name string, targets string) string {
		return `{"name":"` + name + `","transport":"stdio","url":"","command":"npx","egress_cidrs":[]` + targets +
			`,"trust":{"resource":"","issuer":""},"allowed_tools":[],"enabled":false,"id":"` + id + `","probe":{"state":"never_tested","tools":[]}}`
	}
	list := `{"session_tools":true,"servers":[` + server(untargeted, "Untargeted", "") + `,` +
		server(targeted, "Targeted", `,"targets":[{"target_kind":"workspace","target_id":"`+workspace+`"}]`) + `]}`
	column, err := json.Marshal(map[string]string{"gateway_json": list})
	if err != nil {
		t.Fatal(err)
	}
	return string(column)
}

// The upgrade keeps what an install already uses: a server that had no target
// reached every session, and after the upgrade it says so; a server with targets
// is left as it was; a second start changes nothing; and a server added after the
// upgrade with no target reaches nobody.
func TestUpgradeMarksUntargetedMCPServersEverySession(t *testing.T) {
	for _, engine := range store.SupportedEngines() {
		t.Run(string(engine), func(t *testing.T) {
			ctx := context.Background()
			u, st := newMCPUpgradeStore(t, engine)
			tenant := provisionTenant(t, st, "acme")
			svc := auth.NewMCPGatewayStore(st)
			// The row is created by the product; its list is then the one 0.9 wrote.
			if _, err := svc.PutServer(ctx, adminActor(), tenant, 0, "", auth.MCPGatewayServerInput{Name: "Placeholder", Command: "npx"}); err != nil {
				t.Fatal(err)
			}
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}
			untargeted, targeted, workspace := model.NewID().String(), model.NewID().String(), model.NewID().String()
			u.exec("UPDATE source_defs SET config = '"+strings.ReplaceAll(mcpList09(t, untargeted, targeted, workspace), "'", "''")+"' WHERE name = 'mcp-gateway'", mcpBeforeTheUpgrade)

			st = u.open()
			svc = auth.NewMCPGatewayStore(st)
			version, servers := mcpStoredServers(t, svc, tenant)
			if len(servers) != 2 {
				t.Fatalf("the upgraded list holds %d servers, want the 2 it had", len(servers))
			}
			if servers[0]["id"] != untargeted || servers[0]["reach"] != "everyone" || servers[0]["reach_from_upgrade"] != true || servers[0]["targets"] != nil {
				t.Errorf("the server that had no target = %v, want reach everyone, marked by the upgrade", servers[0])
			}
			wantTargets := []any{map[string]any{"target_kind": "workspace", "target_id": workspace}}
			if got, _ := json.Marshal(servers[1]["targets"]); servers[1]["id"] != targeted || servers[1]["reach"] != nil || servers[1]["reach_from_upgrade"] != nil || string(got) != mustJSON(t, wantTargets) {
				t.Errorf("the server that had a target = %v, want its target and no reach", servers[1])
			}
			// A server added now, with no target, is not given a reach.
			if _, err := svc.PutServer(ctx, adminActor(), tenant, version, "", auth.MCPGatewayServerInput{Name: "Added after", Command: "npx"}); err != nil {
				t.Fatal(err)
			}
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}
			first := u.stored()

			// A second start changes nothing, the added server included.
			if err := u.open().Close(); err != nil {
				t.Fatal(err)
			}
			if second := u.stored(); len(second) != 1 || second[tenant.String()] != first[tenant.String()] {
				t.Errorf("a second start rewrote the list:\n first %s\nsecond %s", first[tenant.String()], second[tenant.String()])
			}
			st = u.open()
			defer st.Close()
			_, servers = mcpStoredServers(t, auth.NewMCPGatewayStore(st), tenant)
			if len(servers) != 3 || servers[2]["name"] != "Added after" || servers[2]["reach"] != nil || servers[2]["reach_from_upgrade"] != nil {
				t.Errorf("the server added after the upgrade = %v, want no reach", servers)
			}
			// The administrator's own choice ends the upgrade's mark.
			version, _ = mcpStoredServers(t, auth.NewMCPGatewayStore(st), tenant)
			if _, err := auth.NewMCPGatewayStore(st).PutServer(ctx, adminActor(), tenant, version, untargeted, mcpServerWrite(t, `{"name":"Untargeted","command":"npx","reach":"everyone"}`)); err != nil {
				t.Fatal(err)
			}
			if _, servers = mcpStoredServers(t, auth.NewMCPGatewayStore(st), tenant); servers[0]["reach"] != "everyone" || servers[0]["reach_from_upgrade"] != nil {
				t.Errorf("after the administrator chose every session the server = %v, want the reach without the upgrade's mark", servers[0])
			}
		})
	}
}

// A server list the upgrade cannot read stops the start with one sentence. It is
// never read as "no servers", which would take every server away from the sessions
// that had it.
func TestUpgradeStopsOnAnUnreadableMCPServerList(t *testing.T) {
	for _, engine := range store.SupportedEngines() {
		t.Run(string(engine), func(t *testing.T) {
			ctx := context.Background()
			u, st := newMCPUpgradeStore(t, engine)
			tenant := provisionTenant(t, st, "acme")
			if _, err := auth.NewMCPGatewayStore(st).PutServer(ctx, adminActor(), tenant, 0, "", auth.MCPGatewayServerInput{Name: "Placeholder", Command: "npx"}); err != nil {
				t.Fatal(err)
			}
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}
			unreadable := `{"gateway_json":"{\"session_tools\":true,\"servers\":\"all of them\"}"}`
			u.exec("UPDATE source_defs SET config = '"+unreadable+"' WHERE name = 'mcp-gateway'", mcpBeforeTheUpgrade)

			reopened, err := sqlstore.Open(ctx, u.cfg, nil)
			if err == nil {
				_ = reopened.Close()
				t.Fatal("the store opened over a server list it cannot read")
			}
			for _, want := range []string{"MCP server list of organization " + tenant.String(), "cannot be read", "changed nothing"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the refusal %q does not say %q", err, want)
				}
			}
			if got := u.stored()[tenant.String()]; got != unreadable {
				t.Errorf("the refused start changed the list to %s", got)
			}
			// Once the list is readable again the same start succeeds.
			u.exec("UPDATE source_defs SET config = '" + strings.ReplaceAll(mcpList09(t, model.NewID().String(), model.NewID().String(), model.NewID().String()), "'", "''") + "' WHERE name = 'mcp-gateway'")
			st = u.open()
			defer st.Close()
			if _, servers := mcpStoredServers(t, auth.NewMCPGatewayStore(st), tenant); len(servers) != 2 || servers[0]["reach"] != "everyone" {
				t.Errorf("after the repair the list = %v, want its untargeted server reaching every session", servers)
			}
		})
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
