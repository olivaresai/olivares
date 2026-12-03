// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// mcpTargetRetireAction is the record's entry of the offboard taking a person out of the
// targets of an organization's MCP servers.
const mcpTargetRetireAction = "mcp_gateway.target.retire"

// removeTenantMCPTargets takes the account out of the targets of every MCP server of t, in the
// offboard's own transaction. A target that names a person is a grant made to them
// as a person: while they are not a member it reaches nothing (MCPLauncher.Matches), and kept,
// it would reach them again the day they are re-admitted. A server whose last target this was
// reaches no session (cmd/olivares assignedToSession). A roster this file cannot read reaches
// no session at all, so it is left as it is.
func removeTenantMCPTargets(ctx context.Context, as store.AuthScope, actor Principal, user model.ID, t model.TenantID) error {
	rows, _, err := as.Sources().List(ctx, model.Query{Filters: []model.Filter{
		{Column: "scope", Op: model.OpEq, Value: t.String()},
		{Column: "name", Op: model.OpEq, Value: mcpGatewayRosterName},
	}, Limit: 1})
	if err != nil || len(rows) == 0 {
		return err
	}
	row := rows[0]
	cfg, err := decodeMCPGatewayRoster(row, t)
	if err != nil {
		return nil
	}
	person := MCPGatewayTarget{Kind: MCPTargetUser, ID: user.String()}
	removed := 0
	for i := range cfg.Servers {
		before := len(cfg.Servers[i].Targets)
		cfg.Servers[i].Targets = slices.DeleteFunc(cfg.Servers[i].Targets, func(target MCPGatewayTarget) bool { return target == person })
		removed += before - len(cfg.Servers[i].Targets)
	}
	if removed == 0 {
		return nil
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	row.Config = map[string]string{mcpGatewayRosterKey: string(raw)}
	if row, err = as.Sources().Update(ctx, row); err != nil {
		return err
	}
	return metaAudit(ctx, as, actor, mcpTargetRetireAction, sourceDefKind, row.ID, map[string]any{
		"tenant_id": t.String(), "user_id": user.String(), "targets": removed, "version": row.Version,
	})
}
