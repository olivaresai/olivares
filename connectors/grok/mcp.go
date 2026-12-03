// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package grok

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

// mcp.go measures Grok Build's MCP surface: which servers a session can reach and whether an
// administrator has bounded it.
//
// ⛔ EVERYTHING IT CLAIMS COMES FROM THE PUBLIC SOURCE, not from the documentation — which has already failed us three
//    times in this very connector. Commit pinned in `session/hook.go`:
//
//    · `xai-grok-config/src/config_layers.rs:42-51` — the `GROK_CONFIG` overlay works by
//      ALLOWLIST, and **every dangerous table is outside it and is dropped by default**:
//      `mcp_servers`, `auth_provider`, `model_providers`, `plugins`, `auth`, `endpoints`,
//      `marketplace`… Its comment says so explicitly: «a newly added dangerous table stays out
//      until it is explicitly allowlisted», y «the overlay therefore cannot spawn a new command
//      sink, set auth policy, redirect [egress]».
//    · `config_layers.rs:244-264` — `reapply_requirements` merges the requirements again
//      AFTER the campaigns and the overlay, and MDM goes last. Its own test
//      (`effective_config_mdm_requirements_win_over_system_and_user`) puts it like this: «an
//      admin-forced value clamps the effective config».
//
//    ⇒ Two facts of OPPOSITE sign, and both must be given: the environment variable **cannot**
//    add an MCP server (good, and it is fail-closed by xAI's design), and the requirements file
//    **can** pin the list (good, and it is the administrator's lever). Counting
//    only the second would leave the operator believing they have to defend against a route that is already
//    closed.

// mcpFindings builds the observations of the MCP surface.
//
// `cfg` is the user's configuration and `req` the requirements one; their states go apart because
// «there is no file» and «there is a file and it could not be read» are different facts, and collapsing them
// would give a green over something not looked at.
func (s *Source) mcpFindings(cfg grokConfig, state configState, req grokConfig, reqState configState, at time.Time) []model.FindingReport {
	out := make([]model.FindingReport, 0, 3)

	// ── 1 · Which servers the session reaches ──────────────────────────────────────────
	base := model.FindingReport{
		Kind:        "inventory",
		SubjectKind: subjectMCP,
		SubjectRef:  s.agentRef,
		OccurredAt:  at,
	}
	switch state {
	case configRead:
		names := sortedNames(cfg.MCPServers)
		if len(names) == 0 {
			base.Severity = model.SeverityInfo
			base.Title = "Grok Build's config.toml declares no MCP servers: the session reaches none through that path"
		} else {
			// ⛔ THE LIST, NOT THE COUNT. «3 MCP servers» forces another session to go find out
			//    which, and the name is the only thing that lets you say whether any should not be there.
			base.Severity = model.SeverityInfo
			base.Title = "MCP servers declared in Grok Build's config.toml (" +
				strconv.Itoa(len(names)) + "): " + strings.Join(names, ", ")
		}
	case configUnreadable:
		base.Severity = model.SeverityMedium
		base.Title = "Grok Build's config.toml exists and could NOT be read: no claim is made " +
			"about which MCP servers the session can reach — this is not \"none\"; it is \"not measured\""
	default:
		base.Severity = model.SeverityInfo
		base.Title = "There is no Grok Build config.toml: no user-declared MCP servers were observed"
	}
	out = append(out, base)

	// ── 2 · Has an administrator pinned them? ──────────────────────────────────────────
	pinning := model.FindingReport{
		Kind:        findingKindPosture,
		SubjectKind: subjectMCP,
		SubjectRef:  s.agentRef,
		OccurredAt:  at,
	}
	switch reqState {
	case configRead:
		if names := sortedNames(req.MCPServers); len(names) > 0 {
			pinning.Severity = model.SeverityInfo
			pinning.Title = "MCP servers are PINNED in " + s.requirementsPath + " (" +
				strings.Join(names, ", ") + "): the requirements layer constrains them above the user"
		} else {
			pinning.Severity = model.SeverityMedium
			pinning.Title = s.requirementsPath + " exists but does NOT pin [mcp_servers]: the user " +
				"decides the server list, which can be constrained by adding it there"
		}
	case configUnreadable:
		pinning.Severity = model.SeverityMedium
		pinning.Title = s.requirementsPath + " exists and could NOT be read: no claim is made about " +
			"whether MCP servers are pinned — this is not \"not pinned\"; it is \"not measured\""
	default:
		pinning.Severity = model.SeverityMedium
		pinning.Title = "Grok Build MCP servers are NOT pinned and CAN be pinned: there is no " +
			s.requirementsPath + " (system layer that constrains them above the user's configuration)"
	}
	out = append(out, pinning)

	// ── 3 · The route that is ALREADY closed, and it has to be said ─────────────────────────────
	//
	// An operator who does not know this will spend effort defending a door that the agent itself
	// has closed by design, and —worse— may conclude that the environment variable is a hole
	// and distrust everything else.
	out = append(out, model.FindingReport{
		Kind:        "inventory",
		Severity:    model.SeverityInfo,
		SubjectKind: subjectMCP,
		SubjectRef:  s.agentRef,
		Title: "GROK_CONFIG cannot add an MCP server: the overlay uses an allowlist, and the " +
			"execution, auth, egress, and discovery tables are excluded, so they are dropped by " +
			"default (xAI's fail-closed behavior, not ours)",
		OccurredAt: at,
	})

	return out
}

// sortedNames returns the names in stable order. A finding whose text changes order between
// two runs produces a different digest for the same fact, and that breaks deduplication.
func sortedNames(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		if k = strings.TrimSpace(k); k != "" {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}
