// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"slices"

	"github.com/olivaresai/olivares/cmd/olivares/internal/pepkit"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
)

// mcpmanagement_reach.go holds what an MCP server's reach asks beyond the roster:
// the edition each kind of target is authored and honored at, and the record of a
// call from a session the server does not reach.

// mcpPersonTarget reports whether kind names people (a person or a group) and not a
// node of the run's own tree.
func mcpPersonTarget(kind string) bool {
	return kind == auth.MCPTargetUser || kind == auth.MCPTargetGroup
}

// mcpTargetPlacement is the least edition that authors and honors a target of one kind,
// with the capability and the title its refusal names.
type mcpTargetPlacement struct{ edition, capability, title string }

// mcpTreeTargets places the kinds that name a node of the run's own tree: the MCP servers
// the administrators manage for sessions are Olivares AI Engineer (EDITIONS R14), and an
// agent group is Olivares AI Business, as the agent-groups route places its writes.
var mcpTreeTargets = map[string]mcpTargetPlacement{
	"workspace":   {license.EditionEngineer, "mcp-gateway", "MCP server management"},
	"folder":      {license.EditionEngineer, "mcp-gateway", "MCP server management"},
	"template":    {license.EditionEngineer, "mcp-gateway", "MCP server management"},
	"agent":       {license.EditionEngineer, "mcp-gateway", "MCP server management"},
	"session":     {license.EditionEngineer, "mcp-gateway", "MCP server management"},
	"agent_group": {license.EditionBusiness, "agent-groups", "Giving an MCP server to an agent group's sessions"},
}

// mcpTargetEdition places a target of kind. A kind that names people reads the one value
// every grant to people reads, the grant rules of modules/governance: a person from
// Olivares AI Engineer, a group from Olivares AI Business. A node of the run's tree is
// placed by mcpTreeTargets. A kind neither names is Business (EDITIONS rule 4: in doubt,
// the higher edition); the write validator accepts none.
func mcpTargetEdition(kind string) mcpTargetPlacement {
	if mcpPersonTarget(kind) {
		edition, ok := governance.GrantSubjectEdition(kind)
		if !ok {
			edition = license.EditionBusiness
		}
		if kind == auth.MCPTargetGroup {
			return mcpTargetPlacement{edition, "mcp-target-groups", "Giving an MCP server to a group or a department's people"}
		}
		return mcpTargetPlacement{edition, "mcp-gateway", "MCP server management"}
	}
	if placement, ok := mcpTreeTargets[kind]; ok {
		return placement
	}
	return mcpTargetPlacement{license.EditionBusiness, "mcp-gateway", "MCP server management"}
}

// mcpTargetOffered reports whether the running edition authors and honors a target of
// kind: the edition grants are authored at (editionPorts.grantEdition; nil is Community)
// holds the kind's placement (mcpTargetEdition).
func mcpTargetOffered(kind string) bool {
	edition := license.EditionCommunity
	if thisEdition.grantEdition != nil {
		edition = thisEdition.grantEdition()
	}
	return license.EditionCovers(edition, mcpTargetEdition(kind).edition)
}

// refuseUnofferedTargets refuses a write that adds a target the running edition does
// not author, with the edition refusal that names the edition that does. A target
// already stored on the server is not refused: what a higher edition stored stays
// listed and removable below it (and matches nothing there, assignedToSession). The
// caller holds the write gate, so the stored targets read here are the ones the
// write replaces; the version check of the write refuses any other.
func (m *mcpManagement) refuseUnofferedTargets(ctx context.Context, tenant model.TenantID, id string, targets []auth.MCPGatewayTarget) error {
	var stored []auth.MCPGatewayTarget
	read := false
	for _, target := range targets {
		if mcpTargetOffered(target.Kind) {
			continue
		}
		if !read && id != "" {
			snapshot, err := m.store.Get(ctx, tenant)
			if err != nil {
				return err
			}
			for _, row := range snapshot.Servers {
				if row.ID == id {
					stored = row.Targets
				}
			}
		}
		read = true
		if slices.Contains(stored, target) {
			continue
		}
		placement := mcpTargetEdition(target.Kind)
		return api.NewEditionRequired(placement.edition, placement.capability, placement.title)
	}
	return nil
}

// mcpOutOfReachAction is the record entry of a call to a server from a session it
// does not reach.
const mcpOutOfReachAction = "mcp.server.out_of_reach"

// recordOutOfReach writes that entry: the session, the person who started it, the
// server and the reason. The call is refused whether or not the entry is written; a
// write that fails is logged, as a refused tool call's is (mcpgateway.GateAuditor).
func (m *mcpManagement) recordOutOfReach(ctx context.Context, tenant model.TenantID, p auth.Principal, row auth.MCPGatewayServer) {
	if m.eng == nil || m.eng.store == nil {
		return
	}
	// The refusal's evidence outlives a caller that disconnects.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), pepkit.ReanchorTimeout)
	defer cancel()
	meta := map[string]any{
		"server_id": row.ID, "server_name": row.Name, "run_ref": p.SessionRunRef, "session": p.SessionIdentity,
		"allowed": false, "reason": "not in this server's reach",
	}
	err := m.eng.store.Mutate(ctx, tenant, func(sc store.Scope) error {
		if m.eng.sessionsMod != nil && p.SessionRunRef != "" {
			if launcher, err := m.eng.sessionsMod.RunLauncher(ctx, sc, p.SessionRunRef); err == nil && launcher.User != "" {
				meta["user_id"] = launcher.User
			}
		}
		_, err := sc.Audit().Append(ctx, model.AuditDraft{
			Actor: pepkit.FirstNonEmpty(p.SessionIdentity, model.ActorSystem), ActorKind: model.ActorAgent,
			Action: mcpOutOfReachAction, TargetKind: "mcp.server", TargetID: model.ID(row.ID), Meta: meta,
		})
		return err
	})
	if err != nil && m.eng.log != nil {
		m.eng.log.Warn("mcp: a call from a session outside a server's reach was refused but not recorded", "server_id", row.ID, "run_ref", p.SessionRunRef, "error", err.Error())
	}
}
