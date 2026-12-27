// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
)

func init() {
	sessionsOperationContracts = append(sessionsOperationContracts, sessionsUsageLimitsDocumentation)
}

// sessionsUsageLimitsDocumentation publishes the limits the server sets per person
// (usage_limits.go): GET and PUT /usage/limits and DELETE /usage/limits/{id}, Olivares AI
// Engineer.
func sessionsUsageLimitsDocumentation(method, pattern string) (api.ModuleOperationDocumentation, bool) {
	read := method == http.MethodGet && pattern == "/usage/limits"
	set := method == http.MethodPut && pattern == "/usage/limits"
	remove := method == http.MethodDelete && pattern == "/usage/limits/{id}"
	if !read && !set && !remove {
		return api.ModuleOperationDocumentation{}, false
	}
	cents := func(description string) map[string]any {
		return sessionsClosureNullable(oas.Obj("type", "string", "pattern", "^[0-9]+$", "description", description))
	}
	period := oas.Obj("type", "string", "enum", oas.Enum("daily", "weekly", "monthly"))
	person := oas.Obj("type", "string", "format", "uuid", "description", "The person's user id.")
	stored := sessionsClosureClosedObject(oas.Obj(
		"id", oas.Obj("type", "string", "pattern", "^spl_", "description", "The limit's id: what DELETE /usage/limits/{id} removes."),
		"user_id", person,
		"period", period,
		"amount", cents("The cap for the period, in US cents. Null is no cap: set by an administrator, it lifts any cap of the person's groups or the organization; set by the person for themself, it lifts none."),
		"currency", oas.Obj("type", "string", "enum", oas.Enum("USD")),
		"created_at", sessionsTimestampSchema(),
		"updated_at", sessionsTimestampSchema(),
	), "id", "user_id", "period", "amount", "currency", "created_at", "updated_at")
	responses := api.GenericModuleResponses()
	responses["403"] = oas.JSONRespSchema("Another person's limits, and removing one an administrator set, need sessions:run:admin; a session's agent changes none; or the edition does not hold it: edition_required, with error.edition and error.capability. Every verb is usage, Olivares AI Engineer; a limit set for another person is spend-limits-for-others, Olivares AI Business.", oas.Obj("$ref", "#/components/schemas/Error"))
	responses["409"] = oas.JSONResp("The person is being removed from the organization; the store refused the change with the fence's code")
	responses["503"] = oas.JSONResp("The spend-limit store is not configured or not available")
	doc := api.ModuleOperationDocumentation{Extensions: map[string]any{"x-olivares-edition": "engineer"}}
	switch {
	case read:
		row := sessionsClosureClosedObject(oas.Obj(
			"user_id", person,
			"period", period,
			"amount", cents("The cap that governs the person in the period, in US cents. Null is no cap."),
			"currency", oas.Obj("type", "string", "enum", oas.Enum("USD")),
			"source", sessionsClosureNullable(oas.Obj("type", "string", "enum", oas.Enum("user", "rbac_group", "organization"), "description", "What sets the cap that governs: the person's own limit, one of their groups' or the organization's. Null when none does.")),
			"rbac_group_id", oas.Obj("type", "string", "description", "The group whose limit governs, when source is rbac_group."),
			"spend_limit_id", sessionsClosureNullable(oas.Obj("type", "string", "pattern", "^spl_", "description", "The id of the limit that governs.")),
			"self_limit", sessionsClosureClosedObject(oas.Obj(
				"id", oas.Obj("type", "string", "pattern", "^spl_", "description", "Its id: what DELETE /usage/limits/{id} removes."),
				"amount", cents("Its cap for the period, in US cents. Null is no cap."),
			), "id", "amount"),
			"period_to_date_spend", sessionsClosureNullable(oas.Obj("type", "string", "pattern", "^-?[0-9]+(\\.[0-9]{1,4})?$", "description", "What the person spent in the period so far, in US cents, with up to four decimals. Null where the caller may not read it: another person's spend is their cost, Olivares AI Business.")),
		), "user_id", "period", "amount", "currency", "source", "spend_limit_id", "period_to_date_spend")
		responses["200"] = oas.JSONRespSchema("An Olivares AI Engineer feature: each person's limit for each period asked. self_limit is the limit the person set for themself, absent when they set none: it governs only where it is tighter than what is set for them", sessionsClosureClosedObject(oas.Obj(
			"items", oas.Obj("type", "array", "items", row),
		), "items"))
		doc.TrailingParameters = []map[string]any{
			oas.Param("user_id", "query", "A person whose limits to read; repeat it for several, at most 200. Without it the caller's own, or, for an administrator (sessions:run:admin), every person the store knows: those with a limit of their own and those with spend recorded in the period. Another person's limits need sessions:run:admin.", false, oas.Obj("type", "array", "items", oas.Obj("type", "string", "format", "uuid"))),
			oas.Param("period", "query", "A period to read; repeat it for several. Without it daily, weekly and monthly.", false, oas.Obj("type", "array", "items", period)),
		}
	case set:
		doc.BodyKind = api.ModuleOperationJSONBody
		doc.RequestBody = oas.Obj("required", true, "content", oas.Obj("application/json", oas.Obj("schema", sessionsClosureClosedObject(oas.Obj(
			"user_id", person,
			"period", period,
			"amount", cents("The cap for the period, in US cents, as a string. Null is no cap."),
		), "user_id", "period", "amount"))))
		responses["200"] = oas.JSONRespSchema("The person's limit for the period, created or replaced", stored)
	case remove:
		doc.BodyKind = api.ModuleOperationBodyless
		doc.PathParameters = map[string]map[string]any{
			"id": oas.Param("id", "path", "The limit's id (spl_...). A limit a group or the organization sets is not a person's: 404, as is another person's for a caller who does not administer them.", true, oas.Obj("type", "string", "pattern", "^spl_")),
		}
		responses["200"] = oas.JSONRespSchema("The limit that was removed", stored)
	}
	doc.Responses = responses
	return doc, true
}
