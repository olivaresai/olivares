// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"

	"github.com/olivaresai/olivares/core/api/oas"
)

// sessionsBridgeBody declares the request-body disposition for every K3
// bidirectional thread bridge mutation route (bridge_api.go / bridge_noenterprise.go).
func sessionsBridgeBody(method, pattern string) (sessionsClosureRequestBodyDeclaration, bool) {
	switch method + " " + pattern {
	case http.MethodPost + " /bridges":
		return sessionsClosureBodyDeclaration(true, sessionsCreateBridgeSchema()), true
	case http.MethodPatch + " /bridges/{id}":
		return sessionsClosureBodyDeclaration(true, sessionsUpdateBridgeSchema()), true
	case http.MethodDelete + " /bridges/{id}",
		http.MethodPost + " /bridges/{id}/pause",
		http.MethodPost + " /bridges/{id}/resume":
		return sessionsClosureRequestBodyDeclaration{kind: sessionsClosureBodyless}, true
	}
	return sessionsClosureRequestBodyDeclaration{}, false
}

func sessionsCreateBridgeSchema() map[string]any {
	return sessionsClosureClosedObject(oas.Obj(
		"run_ref", oas.Obj("type", "string", "minLength", 1, "maxLength", bridgeMaxIdentifierBytes),
		"provider", oas.Obj("type", "string", "enum", oas.Enum(BridgeProviderSlack, BridgeProviderTeams, BridgeProviderWebhook)),
		"provider_config_name", oas.Obj("type", "string", "minLength", 1, "maxLength", 64),
		"external_workspace_id", oas.Obj("type", "string", "minLength", 1, "maxLength", bridgeMaxIdentifierBytes),
		"external_channel_id", oas.Obj("type", "string", "minLength", 1, "maxLength", bridgeMaxIdentifierBytes),
		"external_thread_id", oas.Obj("type", "string", "minLength", 1, "maxLength", bridgeMaxIdentifierBytes),
		"allow_cross_user", sessionsClosureNullable(oas.Obj("type", "boolean")),
		"max_inbound_per_hour", sessionsClosureNullable(oas.Obj("type", "integer", "format", "int64", "minimum", 1, "maximum", bridgeHardMaxInboundPerHour)),
		"ttl_seconds", sessionsClosureNullable(oas.Obj("type", "integer", "format", "int64")),
		"expires_at", sessionsClosureOptionalString("Mandatory RFC3339 UTC expiry timestamp for the thread bridge."),
	), "run_ref", "provider", "provider_config_name", "external_workspace_id", "external_channel_id", "external_thread_id")
}

func sessionsUpdateBridgeSchema() map[string]any {
	return sessionsClosureClosedObject(oas.Obj(
		"allow_cross_user", sessionsClosureNullable(oas.Obj("type", "boolean")),
		"max_inbound_per_hour", sessionsClosureNullable(oas.Obj("type", "integer", "format", "int64", "minimum", 1, "maximum", bridgeHardMaxInboundPerHour)),
		"expires_at", sessionsClosureOptionalString("Updated RFC3339 UTC expiry timestamp."),
		"state", sessionsClosureOptionalString("Updated lifecycle state: active, paused or closed."),
	))
}
