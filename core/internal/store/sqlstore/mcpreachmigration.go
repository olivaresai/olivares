// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sqlstore

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/olivaresai/olivares/core/internal/store/dialect"
	"github.com/olivaresai/olivares/core/migrate"
	"github.com/olivaresai/olivares/core/model"
)

// Core v33: an MCP server's reach is said, never implied. Data only, forward only.
//
// Until v33 a managed MCP server without a target reached every session of its
// organization. From v33 a server reaches a session only when its reach says
// everyone or a target names the session, so a server added with neither reaches
// nobody (core/auth mcp_gateway.go, cmd/olivares assignedToSession). This version
// keeps what an install already uses: in one transaction it gives every stored
// server that has no target the reach "everyone" and the mark that the upgrade,
// not an administrator, chose it. A server with targets is left as it is.
//
// The tracking row is what makes it run once: a second start changes nothing,
// and a server added afterwards with no target is never swept. A binary that
// predates v33 refuses to start on this store (preflightCoreMigrationVersion): it
// would read a marked list as unreadable and serve none of its servers.
const (
	coreMCPReachMigrationVersion = 33
	coreMCPReachMigrationName    = "mcp_server_reach_v1"
)

// The roster's place in the source roster, frozen here as v33 found it (core/auth
// mcp_gateway.go names the same row, the source roster's descriptor the same
// table). The migration reads no descriptor, so a later change to one cannot
// change what v33 is; a later rename needs its own migration.
const (
	mcpReachRosterTable = "source_defs"
	mcpReachRosterName  = "mcp-gateway"
	mcpReachRosterKind  = "olivares.mcp-gateway"
	mcpReachRosterKey   = "gateway_json"
)

func coreMCPReachMigration(dia dialect.Dialect) migrate.Migration {
	return migrate.Migration{Version: coreMCPReachMigrationVersion, Name: coreMCPReachMigrationName, Exec: func(ctx context.Context, tx *sql.Tx) error {
		return markUntargetedMCPServers(ctx, tx, dia)
	}}
}

// markUntargetedMCPServers rewrites each organization's server list in tx. A list
// it cannot read stops the migration, and with it the start: an unreadable list
// is never treated as "no servers", because its servers would silently change
// from reaching every session to reaching none.
func markUntargetedMCPServers(ctx context.Context, tx *sql.Tx, dia dialect.Dialect) error {
	have, err := dia.TableColumns(ctx, tx, mcpReachRosterTable)
	if err != nil {
		return fmt.Errorf("introspect %q: %w", mcpReachRosterTable, err)
	}
	if !have["config"] {
		return fmt.Errorf("%q is absent or lacks its config: refusing to record v%d", mcpReachRosterTable, coreMCPReachMigrationVersion)
	}
	// The source roster is an auth-partition table: its rows carry the system
	// tenant, and the organization is the scope column (reconcileCoreDataTx).
	if err := dia.BindTenant(ctx, tx, model.SystemTenantID); err != nil {
		return fmt.Errorf("bind auth partition: %w", err)
	}
	type roster struct{ id, organization, config string }
	var rosters []roster
	rows, err := tx.QueryContext(ctx, dia.Rebind("SELECT id, tenant, config FROM "+mcpReachRosterTable+" WHERE name = ? AND kind = ?"), // #nosec G202 -- internal constant
		mcpReachRosterName, mcpReachRosterKind)
	if err != nil {
		return fmt.Errorf("read MCP server lists: %w", err)
	}
	for rows.Next() {
		var (
			r      roster
			config sql.NullString
		)
		if err := rows.Scan(&r.id, &r.organization, &config); err != nil {
			_ = rows.Close()
			return fmt.Errorf("read MCP server lists: %w", err)
		}
		r.config = config.String
		rosters = append(rosters, r)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("read MCP server lists: %w", err)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read MCP server lists: %w", err)
	}
	for _, r := range rosters {
		marked, changed, err := markMCPRosterReach(r.config)
		if err != nil {
			return fmt.Errorf("the MCP server list of organization %s cannot be read (%w), so the upgrade cannot keep the reach of its servers and changed nothing. Restore that list from a backup, or remove it (table %s, name %s), then start again",
				r.organization, err, mcpReachRosterTable, mcpReachRosterName)
		}
		if !changed {
			continue
		}
		if _, err := tx.ExecContext(ctx, dia.Rebind("UPDATE "+mcpReachRosterTable+" SET config = ? WHERE id = ?"), marked, r.id); err != nil { // #nosec G202 -- internal constant
			return fmt.Errorf("mark the MCP servers of organization %s: %w", r.organization, err)
		}
	}
	return nil
}

// markMCPRosterReach returns config, the stored column of one server list, with
// reach "everyone" and the upgrade's mark on every server that has no target and
// states no reach. Every other member is kept as it was written. It reads only the
// shape it changes; what else makes a list valid stays the reader's (core/auth).
func markMCPRosterReach(config string) (string, bool, error) {
	var column map[string]string
	if err := json.Unmarshal([]byte(config), &column); err != nil {
		return "", false, fmt.Errorf("its stored settings are not a JSON object of strings: %w", err)
	}
	raw, ok := column[mcpReachRosterKey]
	if !ok {
		return "", false, fmt.Errorf("its stored settings lack %q", mcpReachRosterKey)
	}
	var list map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &list); err != nil || list == nil {
		return "", false, fmt.Errorf("it is not a JSON object")
	}
	var servers []map[string]json.RawMessage
	if err := json.Unmarshal(orJSONNull(list["servers"]), &servers); err != nil {
		return "", false, fmt.Errorf("its servers are not a list of objects")
	}
	changed := false
	for i, server := range servers {
		if server == nil {
			return "", false, fmt.Errorf("server %d is not an object", i+1)
		}
		var targets []json.RawMessage
		if err := json.Unmarshal(orJSONNull(server["targets"]), &targets); err != nil {
			return "", false, fmt.Errorf("the targets of server %d are not a list", i+1)
		}
		if _, said := server["reach"]; said || len(targets) > 0 {
			continue
		}
		server["reach"], server["reach_from_upgrade"] = json.RawMessage(`"everyone"`), json.RawMessage(`true`)
		changed = true
	}
	if !changed {
		return config, false, nil
	}
	var err error
	if list["servers"], err = marshalJSONAsWritten(servers); err != nil {
		return "", false, err
	}
	document, err := marshalJSONAsWritten(list)
	if err != nil {
		return "", false, err
	}
	column[mcpReachRosterKey] = string(document)
	out, err := marshalJSONAsWritten(column)
	if err != nil {
		return "", false, err
	}
	return string(out), true, nil
}

// orJSONNull reads an absent member as null, which decodes to an empty list.
func orJSONNull(raw json.RawMessage) []byte {
	if len(raw) == 0 {
		return []byte("null")
	}
	return raw
}

// marshalJSONAsWritten encodes v without the HTML escapes json.Marshal adds, so a
// kept value is stored with the bytes it had and the list does not grow by them.
func marshalJSONAsWritten(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}
