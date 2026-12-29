// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
)

func sessionsModelCatalogSchema() map[string]any {
	text := oas.Obj("type", "string")
	boolean := oas.Obj("type", "boolean")
	strings := oas.Obj("type", "array", "maxItems", 32, "items", text)
	entry := oas.Obj("type", "object", "required", []string{"id"}, "properties", oas.Obj(
		"id", text, "display_name", text, "effort_levels", strings, "default_effort", text,
		"is_default", boolean, "is_new", boolean, "is_legacy", boolean, "supports_fast_mode", boolean, "service_tiers", strings,
		"short_name", oas.Obj("type", "string", "description", "display_name without the vendor word the tool's own mark already says (Opus 5.5 for Claude Opus 5.5). Absent when there is nothing to take off: use display_name."),
		"launch_model", oas.Obj("type", "string", "description", "The exact model id a Claude Code selector launches on and a session records. Present only for a Claude Code selector on the tool's own sign-in."),
		"withheld", oas.Obj("type", "boolean", "description", "True when the reader may not run this model: the organization's model access (a grant for everyone, a role, a group or the person) leaves it out for them, so a picker does not offer it. Asked per reader with the launch's own question; absent when the reader may run it, or when the question could not be answered (the launch still refuses)."),
	))
	return oas.Obj("type", "object", "required", []string{"profile_ref", "driver", "state", "models", "default_model", "free_text", "checked_at", "refresh_interval_seconds"}, "properties", oas.Obj(
		"profile_ref", text, "driver", text, "state", oas.Obj("type", "string", "enum", oas.Enum("fresh", "unsupported", "failed")),
		"models", oas.Obj("type", "array", "maxItems", 1000, "items", entry),
		"default_model", oas.Obj("type", "string", "description", "Empty selects the installed tool's own default. Optional model markers and capabilities are present only when the tool reports them."),
		"profile_default_model", oas.Obj("type", "string", "description", "The model a new session of this profile starts on when its launch names none, as the profile declares it (default_model on PATCH /provider-profiles/{ref}). Absent when the profile declares none: default_model applies."),
		"profile_default_effort", oas.Obj("type", "string", "description", "The effort a new session of this profile runs at when its launch names none, as the profile declares it. Absent when the profile declares none: the model's own default_effort applies."),
		"free_text", boolean, "message", text, "checked_at", sessionsTimestampSchema(), "refresh_interval_seconds", oas.Obj("type", "integer"),
	))
}

func sessionsModelCatalogResponses() map[string]any {
	out := oas.Obj("400", oas.JSONResp("Invalid profile reference or refresh query"), "401", oas.JSONResp("Unauthenticated"), "403", oas.JSONResp("Profile read permission required"), "404", oas.JSONResp("Profile absent in this tenant"), "408", api.RequestAbandonedResponse(), "409", oas.JSONResp("Profile unavailable or changed during discovery"), "422", oas.JSONResp("Profile driver or authentication source is unavailable"), "429", oas.JSONResp("Rate limited"), "500", oas.JSONResp("Store or audit failure"), "503", oas.JSONResp("Required runtime wiring is unavailable, this server does not currently lead or is still taking over the data directory, or a session's start keeps the tool's home busy past the read's ten-second wait (try again after Retry-After)"))
	out["200"] = oas.JSONRespSchema("Live catalog from the profile's installed tool or bound provider. Cached per profile for two minutes; refresh=true bypasses the cache. Free text remains available. Vendor errors, paths and credentials are never returned.", oas.Overlay(oas.SchemaFor[ProfileModelCatalog](), sessionsModelCatalogSchema()))
	return out
}
