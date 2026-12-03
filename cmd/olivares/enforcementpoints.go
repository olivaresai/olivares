// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
)

// agentGatewayMounts records what the agent gateway mounted: the MCP Resource Server
// gate, and an A2A route (inbound SendMessage or the push receiver).
type agentGatewayMounts struct {
	mcp bool
	a2a bool
}

// agentHookMounts says which agent hook servers this node mounted: each is a point of its own.
type agentHookMounts struct {
	claude bool
	codex  bool
	grok   bool
}

func enforcementPoints(edition string, gateway agentGatewayMounts, hooks agentHookMounts, proxyListening bool) []api.EnforcementPoint {
	point := func(id, holds string, mounted bool, blocks ...api.BlockAction) api.EnforcementPoint {
		if !license.EditionCovers(edition, holds) {
			return api.EnforcementPoint{ID: id, State: api.EnforcementNotInEdition, Edition: holds}
		}
		state := api.EnforcementOff
		if mounted {
			state = api.EnforcementOn
		}
		return api.EnforcementPoint{ID: id, State: state, BlockActions: blocks}
	}
	proxy := license.EditionEngineer
	if spec, ok := moduleCatalog["inferenceproxy"]; ok {
		proxy = spec.Edition
	}
	// tallied is a point that keeps its refusals as a tally per day (refusalcount.go) instead
	// of a ledger record per refusal.
	tallied := func(p api.EnforcementPoint) api.EnforcementPoint {
		p.CountsRefusals = p.State != api.EnforcementNotInEdition
		return p
	}
	// The Claude Code hook's record targets the tool-use id and names the tool in its meta;
	// the Codex and Grok hooks write their refusal as an evidence claim; the MCP gate's
	// target is the refused tool. The inference proxy and the A2A gate refuse calls that can
	// come in floods and name no organization, so each keeps a tally per day instead.
	return []api.EnforcementPoint{
		point("claude_code_hook", license.EditionCommunity, hooks.claude, api.BlockAction{Action: "hook.tool.deny", ToolMeta: "tool"}),
		point("codex_hook", license.EditionCommunity, hooks.codex, api.BlockAction{Action: "codex.hook.deny.claim"}),
		point("grok_hook", license.EditionCommunity, hooks.grok, api.BlockAction{Action: "grok.hook.deny.claim"}),
		tallied(point(refusalPointInferenceProxy, proxy, proxyListening)),
		point("mcp_gate", license.EditionCommunity, gateway.mcp, api.BlockAction{Action: "mcp.tool.deny", ToolInTarget: true}),
		tallied(point(refusalPointA2AGate, license.EditionBusiness, gateway.a2a)),
	}
}
