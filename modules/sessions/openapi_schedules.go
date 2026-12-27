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

// scheduleStates, scheduleKinds, scheduleOverlapPolicies and scheduleOutcomes are the closed
// vocabularies a schedule and its history are written in (schedule_schema.go).
var (
	scheduleStates          = []string{ScheduleStateActive, ScheduleStatePaused, ScheduleStateOwnerRetired}
	scheduleKinds           = []string{ScheduleKindCron, ScheduleKindInterval}
	scheduleOverlapPolicies = []string{ScheduleOverlapSkip, ScheduleOverlapCancelPrevious}
	scheduleOutcomes        = []string{
		ScheduleOutcomeLaunched, ScheduleOutcomeSkippedOverlap, ScheduleOutcomeSkippedKillSwitch, ScheduleOutcomeSkippedEdition,
		ScheduleOutcomeSkippedRateLimit, ScheduleOutcomeSkippedConcurrencyLimit, ScheduleOutcomeSkippedBudget,
		ScheduleOutcomeSkippedCircuitOpen, ScheduleOutcomeDenied, ScheduleOutcomeError,
	}
)

// sessionsScheduleResponses is the answer of each session schedule route (schedule_api.go,
// mission_instantiate.go), taken from the types the handlers write.
func sessionsScheduleResponses(method, pattern string) (map[string]any, bool) {
	resp := api.GenericModuleResponses()
	created := func() {
		delete(resp, "200")
		resp["201"] = oas.JSONRespSchema("The schedule that was made, with its next starts. When the organization requires an approval it is made paused, with approval set", sessionsScheduleSchema())
		resp["422"] = oas.JSONResp("The request asks for more than the template or a routine policy allows; nothing was made")
		resp["503"] = oas.JSONResp("The routine policies could not be read; nothing was made")
	}
	switch method + " " + pattern {
	case http.MethodGet + " /schedules":
		resp["200"] = oas.JSONRespSchema("The caller's schedules, or every person's with owner=all", sessionsScheduleListOf[Schedule](sessionsScheduleSchema()))
	case http.MethodPost + " /schedules", http.MethodPost + " /templates/{id}/instantiate-schedule":
		created()
	case http.MethodGet + " /schedules/{id}":
		detail := sessionsScheduleSchema()
		detail["properties"].(map[string]any)["runs"] = oas.Obj("type", "array", "items", sessionsScheduleRunSchema(), "description", "The schedule's latest starts, newest first.")
		required := append(detail["required"].([]string), "runs")
		slices.Sort(required)
		detail["required"] = required
		resp["200"] = oas.JSONRespSchema("The schedule, its next starts and its latest ones", detail)
	case http.MethodPatch + " /schedules/{id}":
		resp["200"] = oas.JSONRespSchema("The schedule after the change. A change that needs an approval leaves it paused, with approval set", sessionsScheduleSchema())
		resp["422"] = oas.JSONResp("The change asks for more than the schedule's template or a routine policy allows; nothing was changed")
		resp["503"] = oas.JSONResp("The routine policies could not be read; nothing was changed")
	case http.MethodPost + " /schedules/{id}/pause":
		resp["200"] = oas.JSONRespSchema("The schedule after the change", sessionsScheduleSchema())
	case http.MethodPost + " /schedules/{id}/resume":
		resp["200"] = oas.JSONRespSchema("The schedule is active", sessionsScheduleSchema())
		resp["202"] = oas.JSONRespSchema("The schedule waits for the approval in approval and is not active. Resume it again once it is approved", sessionsScheduleSchema())
		resp["422"] = oas.JSONResp("A routine policy does not allow the schedule to be active; it was not resumed")
		resp["503"] = oas.JSONResp("The routine policies or the approvals could not be read; it was not resumed")
	case http.MethodDelete + " /schedules/{id}":
		resp["200"] = oas.JSONRespSchema("The schedule was deleted", oas.SchemaFor[scheduleDeletedResponse]())
	case http.MethodPost + " /schedules/{id}/run-now":
		resp["200"] = oas.JSONRespSchema("The record of the start: launched with its session, or skipped with its reason. A start that is refused answers the refusal's own status, and its record is in the schedule's runs", sessionsScheduleRunSchema())
		resp["429"] = oas.JSONResp("The schedule started too recently for a routine policy; Retry-After says when to try again")
		resp["503"] = oas.JSONResp("The routine policies could not be read; nothing was started")
	case http.MethodGet + " /schedules/{id}/runs":
		resp["200"] = oas.JSONRespSchema("The schedule's starts, newest first", sessionsScheduleListOf[ScheduleRun](sessionsScheduleRunSchema()))
	default:
		return nil, false
	}
	return resp, true
}

// sessionsScheduleListOf is a page of T, whose rows publish item.
func sessionsScheduleListOf[T any](item map[string]any) map[string]any {
	list := oas.SchemaFor[listResponse[T]]()
	list["properties"].(map[string]any)["items"] = oas.Obj("type", "array", "items", item)
	return list
}

func sessionsScheduleSchema() map[string]any {
	schema := oas.SchemaFor[Schedule]()
	properties := schema["properties"].(map[string]any)
	properties["state"] = oas.Obj("type", "string", "enum", oas.Enum(scheduleStates...),
		"description", "active starts at next_run_at; paused starts nothing until it is resumed; owner_retired starts nothing again, because its owner's account is gone.")
	properties["schedule_kind"] = oas.Obj("type", "string", "enum", oas.Enum(scheduleKinds...))
	properties["overlap_policy"] = oas.Obj("type", "string", "enum", oas.Enum(scheduleOverlapPolicies...))
	properties["last_outcome"] = oas.Obj("type", "string", "enum", oas.Enum(scheduleOutcomes...), "description", "What the latest start came to. Absent before the first one.")
	properties["last_detail"] = oas.Obj("type", "string", "description", "Why the latest start was refused or skipped, in the words the run history records. Absent when there is nothing to say.")
	properties["awaits_approval"] = oas.Obj("type", "boolean", "description", "True while the schedule is paused until a person approves it, as a routine policy requires. Absent otherwise.")
	approval := oas.SchemaFor[ScheduleApproval]()
	approval["properties"].(map[string]any)["status"] = oas.Obj("type", "string", "enum", oas.Enum(ScheduleApprovalPending, ScheduleApprovalUnavailable),
		"description", "pending waits for a person's decision; unavailable means the approval could not be requested, and resuming the schedule requests it again.")
	approval["description"] = "The approval the schedule waits for before it is active, in the answer of the request that asked for it. Absent when it waits for none."
	properties["approval"] = approval
	return schema
}

func sessionsScheduleRunSchema() map[string]any {
	schema := oas.SchemaFor[ScheduleRun]()
	properties := schema["properties"].(map[string]any)
	properties["outcome"] = oas.Obj("type", "string", "enum", oas.Enum(scheduleOutcomes...))
	properties["detail"] = oas.Obj("type", "string", "description", "Why the start was refused or skipped. Absent when there is nothing to say.")
	return schema
}

// sessionsScheduleLimit is one of the four limits a schedule may set on itself.
func sessionsScheduleLimit(description string) map[string]any {
	return sessionsClosureNullable(oas.Obj("type", "integer", "format", "int64", "minimum", 0, "description", description))
}

func sessionsScheduleLimits(properties map[string]any) map[string]any {
	properties["max_fires_per_day"] = sessionsScheduleLimit("Starts a day at most. 0 keeps the template's limit, or the server's.")
	properties["max_session_duration_minutes"] = sessionsScheduleLimit("Minutes a started session may run. 0 sets no limit of the schedule's own.")
	properties["max_concurrent_runs"] = sessionsScheduleLimit("Sessions of this schedule that may run at once. 0 keeps the template's limit, or the server's.")
	properties["max_cost_micro_usd"] = sessionsScheduleLimit("Cost a started session may reach, in millionths of a US dollar. 0 sets no limit of the schedule's own.")
	return properties
}

// sessionsScheduleBody declares the request-body disposition for every K3
// recurring session schedule mutation route (schedule_api.go).
func sessionsScheduleBody(method, pattern string) (sessionsClosureRequestBodyDeclaration, bool) {
	switch method + " " + pattern {
	case http.MethodPost + " /schedules":
		return sessionsClosureBodyDeclaration(true, sessionsCreateScheduleSchema()), true
	case http.MethodPatch + " /schedules/{id}":
		return sessionsClosureBodyDeclaration(true, sessionsUpdateScheduleSchema()), true
	case http.MethodDelete + " /schedules/{id}",
		http.MethodPost + " /schedules/{id}/pause",
		http.MethodPost + " /schedules/{id}/resume",
		http.MethodPost + " /schedules/{id}/run-now":
		return sessionsClosureRequestBodyDeclaration{kind: sessionsClosureBodyless}, true
	}
	return sessionsClosureRequestBodyDeclaration{}, false
}

func sessionsCreateScheduleSchema() map[string]any {
	return sessionsClosureClosedObject(sessionsScheduleLimits(oas.Obj(
		"name", oas.Obj("type", "string", "minLength", 1, "maxLength", maxScheduleNameBytes),
		"description", sessionsClosureOptionalString("Optional schedule description."),
		"workspace_ref", oas.Obj("type", "string", "minLength", 1),
		"driver", oas.Obj("type", "string", "minLength", 1),
		"provider_ref", sessionsClosureOptionalString("Optional provider profile reference."),
		"model", sessionsClosureOptionalString("Optional model identifier."),
		"template_ref", sessionsClosureOptionalString("Optional session template identifier."),
		"prompt", oas.Obj("type", "string", "minLength", 1, "maxLength", maxSchedulePromptBytes),
		"permission_mode", sessionsClosureOptionalString("Optional session permission mode."),
		"schedule_kind", oas.Obj("type", "string", "enum", oas.Enum(scheduleKinds...)),
		"cron_expr", sessionsClosureOptionalString("Validated 5-field POSIX cron expression when schedule_kind is cron."),
		"interval_seconds", sessionsClosureNullable(oas.Obj("type", "integer", "format", "int64")),
		"timezone", sessionsClosureOptionalString("Explicit IANA timezone identifier (e.g. UTC or Europe/Madrid)."),
		"overlap_policy", sessionsClosureOptionalString("Overlap policy: skip or cancel_previous."),
		"delivery_channel_id", sessionsClosureOptionalString("Optional channel identifier for completion output."),
		"run_on", sessionsClosureOptionalString("Remote fleet node target (requires Olivares AI Business)."),
	)), "name", "workspace_ref", "driver", "prompt", "schedule_kind")
}

func sessionsUpdateScheduleSchema() map[string]any {
	return sessionsClosureClosedObject(sessionsScheduleLimits(oas.Obj(
		"name", sessionsClosureOptionalString("Updated schedule name."),
		"description", sessionsClosureOptionalString("Updated schedule description."),
		"workspace_ref", sessionsClosureOptionalString("Updated workspace reference."),
		"driver", sessionsClosureOptionalString("Updated driver key."),
		"provider_ref", sessionsClosureOptionalString("Updated provider profile reference."),
		"model", sessionsClosureOptionalString("Updated model identifier."),
		"template_ref", sessionsClosureOptionalString("Updated session template identifier."),
		"prompt", sessionsClosureOptionalString("Updated initial turn prompt."),
		"permission_mode", sessionsClosureOptionalString("Updated permission mode."),
		"schedule_kind", sessionsClosureOptionalString("Updated cadence kind: cron or interval."),
		"cron_expr", sessionsClosureOptionalString("Updated 5-field POSIX cron expression."),
		"interval_seconds", sessionsClosureNullable(oas.Obj("type", "integer", "format", "int64")),
		"timezone", sessionsClosureOptionalString("Updated IANA timezone identifier."),
		"overlap_policy", sessionsClosureOptionalString("Updated overlap policy: skip or cancel_previous."),
		"delivery_channel_id", sessionsClosureOptionalString("Updated delivery channel identifier."),
		"run_on", sessionsClosureOptionalString("Remote fleet node target (requires Olivares AI Business)."),
	)))
}
