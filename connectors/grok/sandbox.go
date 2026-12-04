// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package grok

import (
	"time"

	"sort"
	"strings"

	"github.com/olivaresai/olivares/sdk/model"
)

// sandbox.go translates the observed sandbox profile into findings.
//
// The table comes verbatim from `docs.x.ai/build/features/sandbox`. The network block is documented
// «enforced on Linux only», and that travels in the finding instead of staying in a comment:
// a client that runs the agent on macOS has a different promise from the same profile.

// profileSpec describes what a profile grants, just as x.ai publishes it.
type profileSpec struct {
	writeAccess string
	network     bool // true = allowed
}

// perfiles is the documented CLOSED set. A profile outside it is not interpreted: it is
// reported as unknown, because guessing what a new name grants is exactly how a
// guarantee the agent does not give gets published.
var perfiles = map[string]profileSpec{
	"off":       {writeAccess: "unrestricted", network: true},
	"workspace": {writeAccess: "CWD, ~/.grok/, and temp", network: true},
	"devbox":    {writeAccess: "top-level directories except /data", network: true},
	"read-only": {writeAccess: "~/.grok/ and temp", network: false},
	"strict":    {writeAccess: "CWD, ~/.grok/, and temp", network: false},
}

// perfilesConocidos returns the sorted set, for messages and so that a cell can
// check coverage without importing the map.
func perfilesConocidos() []string {
	out := make([]string, 0, len(perfiles))
	for p := range perfiles {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// findings builds the observations of a run.
func (s *Source) findings(cfg grokConfig, state configState, req grokConfig, reqState configState, disabled []string, disabledState configState) []model.FindingReport {
	at := s.clock().UTC()
	out := make([]model.FindingReport, 0, 4)

	// ── 1 · IS THE PROFILE ENFORCED? It is now a MEASUREMENT, not a claim ────────────
	//
	// ⛔⛔ THIS FINDING WAS ALWAYS EMITTED AND CLAIMED SOMETHING FALSE. It said **«there is no
	//     documented administrative enforcement»**, and that was written by reading `docs.x.ai`. The
	//     repository is public and says otherwise (same commit pinned in `session/hook.go`,
	//     verified on 2026-08-19):
	//
	//       · `paths.rs:25-31`      → on unix the system directory is **`/etc/grok`**
	//       · `validation.rs:76-86` → reads **`requirements.toml`** there with `is_system: true`
	//       · `validation.rs`       → and a **macOS MDM** layer, «forced values only», put
	//                                 last «so it wins the deep-merge» and marked `is_system`
	//                                 «so security decisions trust it like the root-owned layer»
	//       · `config_layers.rs:65` → requirements and MDM **CLAMP**, not just merge, and
	//                                 are the HIGHEST layer: above the `GROK_CONFIG` overlay,
	//                                 the user's, `managed` and `system_managed`
	//
	//     ⇒ There IS administrator enforcement, and of the strong kind: a root file plus MDM.
	//     A governance product that tells an operator a control **does not exist** when it
	//     does is worse than not shipping the control: it removes their reason to set it.
	//
	//     The good finding is not «it cannot be enforced» but **«it can be and is NOT set»**, which
	//     is actionable; and when it is set, say so and lower the severity, because then
	//     `--sandbox off` and `GROK_SANDBOX=off` no longer rule.
	out = append(out, s.enforcementFinding(req, reqState, at))
	out = append(out, s.disabledHooksFinding(disabled, disabledState, at))

	// ── 1-ter · The MCP surface: what the session reaches and whether an admin has bounded it ────
	out = append(out, s.mcpFindings(cfg, state, req, reqState, at)...)

	// ── 1-bis · The Claude compatibility route, which is also enforcement ─────────
	//
	// `paths.rs:8-11,33-38`: Grok Build reads the `managed-settings.json` of **Claude Code**
	// —`/etc/claude-code/managed-settings.json` on Linux, `/Library/Application
	// Support/ClaudeCode/…` on macOS— «for settings compat». Whoever already governs Claude through that route
	// also governs this agent, and that is an inventory fact an operator wants to see.
	out = append(out, model.FindingReport{
		Kind:        "inventory",
		Severity:    model.SeverityInfo,
		SubjectKind: subjectManaged,
		SubjectRef:  s.agentRef,
		Title: "Grok Build reads Claude Code's managed-settings.json for compatibility " +
			"(/etc/claude-code/managed-settings.json on Linux): governing Claude through that path " +
			"also governs this agent",
		OccurredAt: at,
	})

	// ── 2 · The effective profile that could be observed ────────────────────────────────
	switch state {
	case configAbsent:
		out = append(out, model.FindingReport{
			Kind:        "inventory",
			Severity:    model.SeverityInfo,
			SubjectKind: subjectConfig,
			SubjectRef:  s.agentRef,
			Title:       "No Grok Build config.toml exists at the configured path: no sandbox profile was observed (the agent uses its default, and the other two paths remain available)",
			OccurredAt:  at,
		})
	case configUnreadable:
		// ⛔ UNREADABLE IS NOT ABSENT. The agent WILL read that file; we have not been able
		//    to. Reporting it as «not configured» would be a green over something that was not
		//    looked at, which is the only class of failure this repo does not forgive.
		out = append(out, model.FindingReport{
			Kind:        findingKindPosture,
			Severity:    model.SeverityMedium,
			SubjectKind: subjectConfig,
			SubjectRef:  s.agentRef,
			Title:       "Grok Build's config.toml exists and could NOT be read: no claim is made about its sandbox profile — this is not \"unconfigured\"",
			OccurredAt:  at,
		})
	case configRead:
		out = append(out, s.profileFinding(cfg.Sandbox.Profile, at))
	}

	// ── 3 · The surface that IS enforcement ─────────────────────────────────────────
	if s.managedPath == "" {
		out = append(out, model.FindingReport{
			Kind:        "coverage",
			Severity:    model.SeverityInfo,
			SubjectKind: subjectManaged,
			SubjectRef:  s.agentRef,
			Title:       "No managed_settings_path is configured: no claim is made about the managed-settings.json honored by Grok Build (permission rules and MCP allowlists)",
			OccurredAt:  at,
		})
	}
	return out
}

// profileFinding interprets the observed profile.
func (s *Source) profileFinding(name string, at time.Time) model.FindingReport {
	base := model.FindingReport{
		Kind:        findingKindPosture,
		SubjectKind: subjectSandbox,
		SubjectRef:  s.agentRef,
		OccurredAt:  at,
	}
	if name == "" {
		base.Severity = model.SeverityInfo
		base.Title = "Grok Build's config.toml does not set [sandbox] profile: the agent's default profile applies"
		return base
	}
	p, ok := perfiles[strings.ToLower(name)]
	if !ok {
		// A profile the documentation does not declare is not interpreted.
		base.Severity = model.SeverityMedium
		base.Title = "Unrecognized Grok Build sandbox profile: " + name + " (documented: " + strings.Join(perfilesConocidos(), ", ") + ") — no claim is made about what it grants"
		return base
	}
	netNote := "network BLOCKED (documented as \"enforced on Linux only\": not guaranteed on other systems)"
	base.Severity = model.SeverityInfo
	if p.network {
		netNote = "network ALLOWED"
		base.Severity = model.SeverityMedium
	}
	if strings.EqualFold(name, "off") {
		base.Severity = model.SeverityHigh
	}
	base.Title = "Observed Grok Build sandbox profile: " + name + " — write access: " + p.writeAccess + "; " + netNote
	return base
}

// enforcementFinding answers whether the sandbox profile is ENFORCED by the requirements layer.
//
// Three answers, and the third is the one this repository does not forgive omitting: «it exists and could not be
// read» is NOT «it is not set». The agent will read it; we have not been able to, and
// asserting absence over something not looked at is the only class of green that here is a
// defect.
func (s *Source) enforcementFinding(req grokConfig, state configState, at time.Time) model.FindingReport {
	base := model.FindingReport{
		Kind:        findingKindPosture,
		SubjectKind: subjectSandbox,
		SubjectRef:  s.agentRef,
		OccurredAt:  at,
	}
	switch state {
	case configRead:
		if profile := strings.TrimSpace(req.Sandbox.Profile); profile != "" {
			base.Severity = model.SeverityInfo
			base.Title = "Grok Build's sandbox profile is ENFORCED in " + s.requirementsPath +
				": " + profile + " — the requirements layer constrains it above the user, GROK_CONFIG, and --sandbox"
			return base
		}
		base.Severity = model.SeverityMedium
		base.Title = s.requirementsPath + " exists but does NOT set [sandbox] profile: the profile " +
			"is still selected by --sandbox, config.toml, and GROK_SANDBOX, and can be enforced by adding it there"
		return base
	case configUnreadable:
		base.Severity = model.SeverityMedium
		base.Title = s.requirementsPath + " exists and could NOT be read: no claim is made about " +
			"whether the sandbox profile is enforced — this is not \"not enforced\"; it is \"not measured\""
		return base
	default:
		base.Severity = model.SeverityMedium
		base.Title = "Grok Build's sandbox profile is NOT enforced and CAN be enforced: there is no " +
			s.requirementsPath + " (system layer that constrains it above --sandbox, config.toml, and GROK_SANDBOX)"
		return base
	}
}
