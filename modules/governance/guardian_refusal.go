// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
	"github.com/olivaresai/olivares/core/license"
)

// guardianRulesRefusal is the answer of a guardian route in a build without the R27 add-on:
// guardian rules are AI runtime security, Olivares AI Business (EDITIONS R27). Its capability
// key is the one the console names (guardian-rules) and the licensed build gates with.
var guardianRulesRefusal = api.NewEditionRequired(license.EditionBusiness, "guardian-rules", "Guardian rule management")

// guardianRulesRequired returns HTTP 403 with edition_required because guardian rules are part of Olivares AI Business; no rule or action is read or changed.
func guardianRulesRequired(w http.ResponseWriter, _ *http.Request, _ api.ModuleContext) {
	writeJSON(w, http.StatusForbidden, api.EditionRefusalBody(guardianRulesRefusal))
}

// guardianRefusalRoutes mounts the five guardian routes on the governance namespace with that
// refusal, in a build where the R27 add-on does not mount them (guardianRoutes nil), reads
// included. They are module routes like any other: the engine authenticates first, so an
// anonymous request gets its 401, then the route's permission and the edition gate; the
// security headers, the request id and the access log are the engine's. The Community
// documents describe none of them (core/api communityUndescribed).
func (m *Module) guardianRefusalRoutes(reg api.RouteRegistrar) {
	reg.Handle("GET", "/guardian/rules", permGuardianRead, guardianRulesRequired)
	reg.Handle("POST", "/guardian/rules", permGuardianAdmin, guardianRulesRequired)
	reg.Handle("PUT", "/guardian/rules/{id}", permGuardianAdmin, guardianRulesRequired)
	reg.Handle("DELETE", "/guardian/rules/{id}", permGuardianAdmin, guardianRulesRequired)
	reg.Handle("GET", "/guardian/actions", permGuardianRead, guardianRulesRequired)
}

// guardianStandInRequestBody documents the request bodies of those routes as the R27 add-on reads
// them (the bodies main's guardian.go declared), so the licensed clients generated from this
// tree's whole documents are written once for both builds, as the sharing stand-ins' are
// (modules/sessions share_routes_noenterprise.go). The Community documents leave the routes out
// (communityUndescribed); where the add-on is in the build, its own declaration answers first
// (guardianRequestBodyDeclaration).
func guardianStandInRequestBody(method, pattern string) (governanceRequestBodyDeclaration, bool) {
	switch method + " " + pattern {
	case http.MethodPost + " /guardian/rules":
		return governanceBodyDeclaration(guardianStandInCreateSchema()), true
	case http.MethodPut + " /guardian/rules/{id}":
		return governanceBodyDeclaration(guardianStandInUpdateSchema()), true
	case http.MethodDelete + " /guardian/rules/{id}":
		return governanceRequestBodyDeclaration{kind: governanceBodyless}, true
	}
	return governanceRequestBodyDeclaration{}, false
}

func guardianStandInCreateSchema() map[string]any {
	return governanceClosedObject(oas.Obj(
		"name", governanceNonBlankString("Trimmed rule name capped at 128 bytes."),
		"enabled", governanceNullable(oas.Obj("type", "boolean", "description", "Defaults to true when absent or null.")),
		"match_kinds", governanceOptionalString("Comma-separated finding kinds, capped at 4096 bytes; guardian self-finding prefixes are forbidden."),
		"min_severity", governanceOptionalString("Case-insensitive after trimming: info, low, medium, high, or critical; empty defaults to high."),
		"action", oas.Obj("type", "string", "description", "Case-insensitive after trimming: stop_agent, quarantine_nhi, stop_estate, or suspend_agent (Olivares AI Business)."),
		"mode", oas.Obj("type", "string", "description", "Case-insensitive after trimming: auto or approval; suspend_agent takes auto."),
		"agent_tier", governanceOptionalString("Case-insensitive after trimming: low, medium, high, critical, or empty for any."),
		"note", governanceOptionalString("Capped at 4096 bytes."),
		"threshold", guardianStandInCountSchema("Matching findings within window_seconds that fire a suspend_agent rule, 1 to 1000000; absent is 1. Olivares AI Business."),
		"window_seconds", guardianStandInCountSchema("The counting window in seconds, 1 to 86400; required when threshold is more than 1. Olivares AI Business."),
		"suspend_seconds", guardianStandInCountSchema("How long suspend_agent suspends the agent, 0 to 2592000 seconds; 0 or absent lasts until an administrator resets it. Olivares AI Business."),
	), "name", "action", "mode")
}

func guardianStandInUpdateSchema() map[string]any {
	return governanceNullable(governanceClosedObject(oas.Obj(
		"enabled", governanceNullable(oas.Obj("type", "boolean")),
		"match_kinds", governanceOptionalString("Comma-separated finding kinds, capped at 4096 bytes; guardian self-finding prefixes are forbidden."),
		"min_severity", governanceOptionalString("Case-insensitive after trimming: info, low, medium, high, or critical."),
		"action", governanceOptionalString("Case-insensitive after trimming: stop_agent, quarantine_nhi, stop_estate, or suspend_agent (Olivares AI Business)."),
		"mode", governanceOptionalString("Case-insensitive after trimming: auto or approval; suspend_agent takes auto."),
		"agent_tier", governanceOptionalString("Case-insensitive after trimming: low, medium, high, critical, or empty to clear."),
		"note", governanceOptionalString("Capped at 4096 bytes."),
		"threshold", guardianStandInCountSchema("Matching findings within window_seconds that fire a suspend_agent rule, 1 to 1000000. Olivares AI Business."),
		"window_seconds", guardianStandInCountSchema("The counting window in seconds, 1 to 86400. Olivares AI Business."),
		"suspend_seconds", guardianStandInCountSchema("How long suspend_agent suspends the agent, 0 to 2592000 seconds; 0 lasts until an administrator resets it. Olivares AI Business."),
	)))
}

// guardianStandInCountSchema is an optional count or duration of a suspend_agent rule.
func guardianStandInCountSchema(description string) map[string]any {
	return governanceNullable(oas.Obj("type", "integer", "format", "int64", "minimum", 0, "description", description))
}
