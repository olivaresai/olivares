// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"reflect"
	"testing"

	codexsession "github.com/olivaresai/olivares/connectors/codex/session"
	groksession "github.com/olivaresai/olivares/connectors/grok/session"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/modules/sessions/hookpep"
)

// TestEnforcementPointsByEdition holds the posture's figures and points at the composition root: the points in
// a fixed order, each on where it is mounted, off where its edition holds it and it is not
// mounted, and not in this edition where the running one does not hold it. The three agent
// hooks and the MCP gate name the ledger actions their refusals write, and where the record
// names what was refused; the inference proxy and the A2A gate write none and keep a tally
// per day instead, where the edition holds them.
func TestEnforcementPointsByEdition(t *testing.T) {
	community := enforcementPoints(license.EditionCommunity, agentGatewayMounts{}, agentHookMounts{claude: true, codex: true}, false)
	want := []api.EnforcementPoint{
		{ID: "claude_code_hook", State: api.EnforcementOn, BlockActions: []api.BlockAction{{Action: "hook.tool.deny", ToolMeta: "tool"}}},
		{ID: "codex_hook", State: api.EnforcementOn, BlockActions: []api.BlockAction{{Action: "codex.hook.deny.claim"}}},
		{ID: "grok_hook", State: api.EnforcementOff, BlockActions: []api.BlockAction{{Action: "grok.hook.deny.claim"}}},
		{ID: "inference_proxy", State: api.EnforcementNotInEdition, Edition: license.EditionEngineer},
		{ID: "mcp_gate", State: api.EnforcementOff, BlockActions: []api.BlockAction{{Action: "mcp.tool.deny", ToolInTarget: true}}},
		{ID: "a2a_gate", State: api.EnforcementNotInEdition, Edition: license.EditionBusiness},
	}
	if !reflect.DeepEqual(community, want) {
		t.Errorf("community points =\n%+v\nwant\n%+v", community, want)
	}

	// A mounted A2A route on a build that does not hold A2A is still not in this edition.
	if got := enforcementPoints(license.EditionCommunity, agentGatewayMounts{mcp: true, a2a: true}, agentHookMounts{claude: true}, false); got[4].State != api.EnforcementOn || got[5].State != api.EnforcementNotInEdition {
		t.Errorf("community with the MCP gate mounted = %+v", got)
	}

	engineer := enforcementPoints(license.EditionEngineer, agentGatewayMounts{}, agentHookMounts{grok: true}, true)
	if engineer[0].State != api.EnforcementOff || engineer[2].State != api.EnforcementOn {
		t.Errorf("hooks = %v, %v, want the Claude Code hook off without its server and the Grok hook on", engineer[0].State, engineer[2].State)
	}
	if engineer[3].State != api.EnforcementOn || engineer[3].Edition != "" || engineer[3].BlockActions != nil || !engineer[3].CountsRefusals {
		t.Errorf("engineer proxy = %+v, want on, no edition, no ledger refusals, a tally per day", engineer[3])
	}
	if engineer[5].State != api.EnforcementNotInEdition {
		t.Errorf("engineer a2a = %v, want not in this edition", engineer[5].State)
	}

	business := enforcementPoints(license.EditionBusiness, agentGatewayMounts{a2a: true}, agentHookMounts{claude: true}, false)
	if business[3].State != api.EnforcementOff || business[5].State != api.EnforcementOn || !business[5].CountsRefusals {
		t.Errorf("business points = %+v, want the proxy off and the A2A gate on with its tally", business)
	}
}

// TestEnforcementPointBlockActionsAreTheWritersOwn holds the names the posture counts to
// the writers: the Claude Code hook's action root and the tool-use target it names, and the
// Codex and Grok hooks' «<root>.deny» verb, which their evidence claim writes with «.claim».
func TestEnforcementPointBlockActionsAreTheWritersOwn(t *testing.T) {
	if hookpep.ActionCapability != "claude.tool.use" {
		t.Errorf("the Claude Code hook's target kind is %q: its target is the tool-use id, so the tool is read from its meta", hookpep.ActionCapability)
	}
	if got := codexLedgerAction(codexsession.Decision{Verdict: codexsession.VerdictDeny}) + ".claim"; got != "codex.hook.deny.claim" {
		t.Errorf("a Codex refusal claims %q, want codex.hook.deny.claim", got)
	}
	if got := engineLedgerAction(grokProfile, grokVerdictName(groksession.VerdictDeny), "deny") + ".claim"; got != "grok.hook.deny.claim" {
		t.Errorf("a Grok refusal claims %q, want grok.hook.deny.claim", got)
	}
}
