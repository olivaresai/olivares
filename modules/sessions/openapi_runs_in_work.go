// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"slices"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
)

// sessionsRunsInWorkResponses publishes GET /cockpit (runs_in_work.go): the caller's own
// runs in work, each the run as GET /runs answers it plus its attention, and the counts
// over all of them. Its 403 edition_required is the route gate's (core/api placedRoutes).
func sessionsRunsInWorkResponses(method, pattern string) (map[string]any, bool) {
	if method != http.MethodGet || pattern != "/cockpit" {
		return nil, false
	}
	count := func(description string) map[string]any {
		return oas.Obj("type", "integer", "minimum", 0, "description", description)
	}
	// The run as GET /runs publishes it (runInWorkDTO embeds runDTO), so a console types the card from the
	// contract, with the states a run in work can be in and its attention.
	run := sessionsRunWithFactsSchema()
	run["description"] = "A run as GET /runs answers it, with the field attention."
	properties := run["properties"].(map[string]any)
	properties["state"] = oas.Obj("type", "string", "enum", oas.Enum(statePending, stateRunning, stateIdle, stateWaitingApproval))
	properties["attention"] = oas.Obj("type", "string", "enum", oas.Enum(attentionNeedsYou, attentionWorking, attentionIdle),
		"description", "What the run needs from its person now: needs_you when its provider needs a sign-in, its launch or a tool call waits for an approval, or it stopped after repeated denials; working while it works; idle while it waits for the next message.")
	required, _ := run["required"].([]string)
	if !slices.Contains(required, "attention") {
		required = append(required, "attention")
	}
	slices.Sort(required)
	run["required"] = required
	responses := api.GenericModuleResponses()
	responses["200"] = oas.JSONRespSchema("The caller's own runs in work and their counts", sessionsClosureClosedObject(oas.Obj(
		"items", oas.Obj("type", "array", "items", run, "description", "The caller's own runs that are pending, running, idle or waiting for an approval, newest first. Another person's run is never listed, whatever the caller's role."),
		"counts", sessionsClosureClosedObject(oas.Obj(
			"sessions", count("Runs listed."),
			"working", count("Runs whose attention is working."),
			"idle", count("Runs whose attention is idle."),
			"needs_you", count("Runs whose attention is needs_you."),
		), "sessions", "working", "idle", "needs_you"),
		"has_more", oas.Obj("type", "boolean", "description", "True when the caller has more runs in work than one read scans; the counts are then over the runs listed."),
	), "items", "counts", "has_more"))
	return responses, true
}
