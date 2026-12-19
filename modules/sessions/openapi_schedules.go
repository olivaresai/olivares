// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"

	"github.com/olivaresai/olivares/core/api/oas"
)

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
	return sessionsClosureClosedObject(oas.Obj(
		"name", oas.Obj("type", "string", "minLength", 1, "maxLength", maxScheduleNameBytes),
		"description", sessionsClosureOptionalString("Optional schedule description."),
		"workspace_ref", oas.Obj("type", "string", "minLength", 1),
		"driver", oas.Obj("type", "string", "minLength", 1),
		"provider_ref", sessionsClosureOptionalString("Optional provider profile reference."),
		"model", sessionsClosureOptionalString("Optional model identifier."),
		"template_ref", sessionsClosureOptionalString("Optional session template identifier."),
		"prompt", oas.Obj("type", "string", "minLength", 1, "maxLength", maxSchedulePromptBytes),
		"permission_mode", sessionsClosureOptionalString("Optional session permission mode."),
		"schedule_kind", oas.Obj("type", "string", "enum", oas.Enum(ScheduleKindCron, ScheduleKindInterval)),
		"cron_expr", sessionsClosureOptionalString("Validated 5-field POSIX cron expression when schedule_kind is cron."),
		"interval_seconds", sessionsClosureNullable(oas.Obj("type", "integer", "format", "int64")),
		"timezone", sessionsClosureOptionalString("Explicit IANA timezone identifier (e.g. UTC or Europe/Madrid)."),
		"overlap_policy", sessionsClosureOptionalString("Overlap policy: skip or cancel_previous."),
		"delivery_channel_id", sessionsClosureOptionalString("Optional channel identifier for completion output."),
		"run_on", sessionsClosureOptionalString("Remote fleet node target (requires Olivares AI Business)."),
	), "name", "workspace_ref", "driver", "prompt", "schedule_kind")
}

func sessionsUpdateScheduleSchema() map[string]any {
	return sessionsClosureClosedObject(oas.Obj(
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
	))
}
