// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import "github.com/olivaresai/olivares/core/auth"

// tokenExchangeOperation publishes POST /v1/auth/token-exchange (handlers_tokenexchange.go) as it
// speaks: the OAuth wire contract of RFC 8693, a form in and OAuth JSON out, with the OAuth error
// object (RFC 6749 section 5.2) in place of the API's error envelope.
func tokenExchangeOperation(obj func(...any) map[string]any, arr func(...any) []any, bearer []any, tags []string) map[string]any {
	text := func(description string) map[string]any { return obj("type", "string", "description", description) }
	oauthError := func(description string, codes ...any) map[string]any {
		return obj("description", description, "content", obj("application/json", obj("schema", obj(
			"type", "object", "additionalProperties", false, "required", arr("error", "error_description"),
			"properties", obj(
				"error", obj("type", "string", "enum", arr(codes...)),
				"error_description", text("What was refused, in words; an internal fault is described as «internal error» only."),
			)))))
	}
	return obj(
		"operationId", "exchangeToken",
		"summary", "Exchange a subject token for a down-scoped, audience-bound delegated token (RFC 8693)",
		"tags", tags,
		"security", bearer,
		"requestBody", obj("required", true, "content", obj("application/x-www-form-urlencoded", obj("schema", obj(
			"type", "object", "additionalProperties", false, "required", arr("grant_type", "subject_token", "subject_token_type"),
			"properties", obj(
				"grant_type", obj("type", "string", "enum", arr(auth.GrantTypeTokenExchange)),
				"subject_token", text("The token to exchange, or browser-session for the caller's own cookie session."),
				"subject_token_type", text("The type of subject_token (RFC 8693 section 3), such as urn:ietf:params:oauth:token-type:access_token."),
				"actor_token", text("The token of the actor the delegated token acts for, when another party acts."),
				"actor_token_type", text("The type of actor_token."),
				"resource", obj("type", "array", "items", obj("type", "string"), "description", "The resources the token is for (RFC 8707); repeat the field for each."),
				"audience", obj("type", "array", "items", obj("type", "string"), "description", "The audiences the token is for; repeat the field for each."),
				"scope", text("Space-separated scopes, each no wider than the subject token's. Without one the token keeps the subject token's authority; a token that acts as an agent only reads."),
				"requested_token_type", text("The type of token asked for."),
				"name", text("A name for the delegated token, shown where its uses are recorded."),
				"requested_actor", text("The agent the delegated token acts as."),
			))))),
		"responses", obj(
			"200", obj("description", "The delegated token", "content", obj("application/json", obj("schema", obj(
				"type", "object", "additionalProperties", false,
				"required", arr("access_token", "issued_token_type", "token_type", "expires_in"),
				"properties", obj(
					"access_token", text("The delegated token. Kept in memory for the one call it is for; never stored."),
					"issued_token_type", text("The type of access_token (RFC 8693 section 3)."),
					"token_type", text("How to present it: Bearer."),
					"expires_in", obj("type", "integer", "minimum", 0, "description", "Seconds until it expires."),
					"scope", text("The scopes granted, space-separated, when they are not the ones asked for."),
				))))),
			"400", oauthError("The form, its grant type, its subject token or its target was refused",
				"invalid_request", "unsupported_grant_type", "invalid_target"),
			"401", oauthError("The caller is not authenticated", "invalid_client"),
			"403", oauthError("The subject or the agent may not be exchanged into this token, or the person's session needs the administrative step-up before it is exchanged for a token that administers (step_up_required)",
				"access_denied", "agent_blocked", "step_up_required"),
			// The transport's answer, not the exchange's: core/api abandoned.go runs in the global
			// middleware chain ahead of authenticate and answers a caller that went away with the
			// API's error envelope, not the OAuth error object.
			"408", obj("description", requestAbandonedDescription,
				"content", obj("application/json", obj("schema", obj("$ref", "#/components/schemas/Error")))),
			"500", oauthError("An internal fault; nothing was minted", "server_error"),
			"503", oauthError("The store, or what the administrative step-up asks, could not be read; try again after Retry-After", "temporarily_unavailable"),
		),
	)
}
