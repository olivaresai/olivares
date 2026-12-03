// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package consoleviews

import (
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
)

type consoleViewsRequestBodyKind uint8

const (
	consoleViewsBodyless consoleViewsRequestBodyKind = iota + 1
	consoleViewsBodyful
	consoleViewsBodyNoDerivable
	consoleViewsBodyPending
)

type consoleViewsRequestBodyDeclaration struct {
	kind   consoleViewsRequestBodyKind
	schema map[string]any
}

func consoleViewsRequestBody(method, pattern string) (map[string]any, bool) {
	decl, ok := consoleViewsRequestBodyDeclarationFor(method, pattern)
	if !ok || decl.kind != consoleViewsBodyful {
		return nil, false
	}
	return oas.Obj(
		"required", true,
		"description", "The handler decodes one strict JSON document, bounded at 1 MiB.",
		"content", oas.Obj("application/json", oas.Obj("schema", decl.schema)),
	), true
}

func consoleViewsRequestBodyDeclarationFor(method, pattern string) (consoleViewsRequestBodyDeclaration, bool) {
	switch method + " " + pattern {
	case http.MethodPost + " /views", http.MethodPut + " /views/{id}":
		return consoleViewsRequestBodyDeclaration{kind: consoleViewsBodyful, schema: consoleViewsInputSchema()}, true
	case http.MethodPost + " /access-requests":
		return consoleViewsRequestBodyDeclaration{kind: consoleViewsBodyful, schema: consoleViewsAccessRequestSchema()}, true
	case http.MethodPut + " /favorites":
		return consoleViewsRequestBodyDeclaration{kind: consoleViewsBodyful, schema: consoleViewsFavoritesSchema()}, true
	case http.MethodPut + " /ui-state":
		return consoleViewsRequestBodyDeclaration{kind: consoleViewsBodyful, schema: consoleViewsUIStateSchema()}, true
	case http.MethodDelete + " /views/{id}":
		return consoleViewsRequestBodyDeclaration{kind: consoleViewsBodyless}, true
	default:
		return consoleViewsRequestBodyDeclaration{}, false
	}
}

func consoleViewsInputSchema() map[string]any {
	return oas.Obj(
		"type", "object",
		"additionalProperties", false,
		"properties", oas.Obj(
			"feature_id", oas.Obj(
				"type", "string",
				"pattern", "^[a-z0-9][a-z0-9-]{0,63}$",
				"description", "Trimmed before validation; must be a lowercase console feature slug.",
			),
			"name", oas.Obj(
				"type", "string",
				"description", "After trimming, must be non-empty and at most 120 UTF-8 bytes.",
			),
			"description", oas.Obj(
				"anyOf", []any{oas.Obj("type", "string"), oas.Obj("type", "null")},
				"description", "Optional; JSON null decodes as empty. A string is trimmed and limited to 500 UTF-8 bytes.",
			),
			"params", oas.Obj(
				"type", "object",
				"additionalProperties", true,
				"description", "Console URL state. Its original JSON encoding must be at most 4096 bytes; the handler then trims surrounding whitespace.",
			),
			"shared", oas.Obj("anyOf", []any{oas.Obj("type", "boolean"), oas.Obj("type", "null")}),
		),
		"required", oas.Enum("feature_id", "name", "params"),
	)
}

// consoleViewsAccessRequestSchema mirrors accessRequestInput in modules/consoleviews/access_request.go.
func consoleViewsAccessRequestSchema() map[string]any {
	return oas.Obj(
		"type", "object",
		"additionalProperties", false,
		"properties", oas.Obj(
			"feature_id", oas.Obj(
				"type", "string",
				"pattern", "^[a-z0-9][a-z0-9-]{0,63}$",
				"description", "The console tab the person asks to open. Trimmed before validation; must be a lowercase tab slug.",
			),
			"note", oas.Obj(
				"anyOf", []any{oas.Obj("type", "string"), oas.Obj("type", "null")},
				"description", "Optional; why the person needs it. JSON null decodes as empty. A string is trimmed and limited to 500 UTF-8 bytes.",
			),
		),
		"required", oas.Enum("feature_id"),
	)
}

// consoleViewsAccessRequestRecordSchema mirrors accessRequestDTO in modules/consoleviews/access_request.go,
// which ships with Olivares AI Business; access_request_openapi_test.go holds the two equal there.
func consoleViewsAccessRequestRecordSchema() map[string]any {
	text := func(description string) map[string]any { return oas.Obj("type", "string", "description", description) }
	return oas.Obj(
		"type", "object",
		"properties", oas.Obj(
			"id", text("The request."),
			"feature_id", text("The console tab asked for."),
			"requester", text("The person who asked."),
			"note", text("Why the person needs it; absent when they wrote nothing."),
			"mine", oas.Obj("type", "boolean", "description", "The caller made this request."),
			"created_at", text("When the request was recorded."),
		),
		"required", oas.Enum("created_at", "feature_id", "id", "mine", "requester"),
	)
}

// consoleViewsFavoritesSchema mirrors favoritesBody in modules/consoleviews/favorites.go.
func consoleViewsFavoritesSchema() map[string]any {
	return oas.Obj(
		"type", "object",
		"properties", oas.Obj(
			"favorites", oas.Obj(
				"type", "array",
				"maxItems", 256,
				"description", "The caller's favorites in display order. The list replaces the stored one; an id may appear once.",
				"items", oas.Obj(
					"type", "object",
					"properties", oas.Obj(
						"kind", oas.Obj("type", "string", "enum", oas.Enum("feature", "utility")),
						"id", oas.Obj("type", "string", "pattern", "^[A-Za-z][A-Za-z0-9-]{0,63}$"),
					),
					"required", oas.Enum("kind", "id"),
				),
			),
		),
		"required", oas.Enum("favorites"),
	)
}

// consoleViewsUIStateSchema mirrors uiStateBody in modules/consoleviews/ui_state.go.
func consoleViewsUIStateSchema() map[string]any {
	return oas.Obj(
		"type", "object",
		"additionalProperties", false,
		"properties", oas.Obj(
			"sidebar", oas.Obj(
				"type", "string",
				"enum", oas.Enum("full", "rail"),
				"description", "The console sidebar width: full (with labels) or rail (icons).",
			),
			"show_edition_badge", oas.Obj(
				"type", "boolean",
				"description", "Show the active commercial edition badge. Defaults to true; omitted fields retain their saved value.",
			),
			"preferences", oas.Obj(
				"type", "object", "maxProperties", 11,
				"description", "The caller's console preferences, merged by key. Null deletes a key. Only console preference keys are accepted; credentials and drafts are never preferences.",
				"additionalProperties", oas.Obj("anyOf", []any{oas.Obj("type", "string", "maxLength", 16384), oas.Obj("type", "null")}),
			),
			"pane_widths", oas.Obj(
				"type", "object",
				"description", "Panel widths in pixels by pane id (lowercase letters, digits and dashes, up to 32 characters; at most 16 panes). Panes named here replace their saved width; a width of 0 puts a pane back to its default; panes not named keep theirs.",
				"minProperties", 1,
				"maxProperties", 16,
				"additionalProperties", oas.Obj("type", "integer", "minimum", 0, "maximum", 4000),
			),
			"quiet_hours", oas.Obj(
				"type", "object",
				"additionalProperties", false,
				"description", "The caller's quiet hours: a weekly window, in their own time zone, when the engine sends them no browser or email notification of their sessions; the console still shows each notice, marked. Replaced whole when named. The window belongs to the day it starts on, ends before its end minute, and is the whole day when start equals end. Off keeps the hours.",
				"properties", oas.Obj(
					"enabled", oas.Obj("type", "boolean"),
					"start", oas.Obj("type", "string", "pattern", "^([01][0-9]|2[0-3]):[0-5][0-9]$", "description", "24-hour start, HH:MM."),
					"end", oas.Obj("type", "string", "pattern", "^([01][0-9]|2[0-3]):[0-5][0-9]$", "description", "24-hour end, HH:MM."),
					"time_zone", oas.Obj("type", "string", "minLength", 1, "description", "An IANA time zone, such as Europe/Madrid or UTC."),
					"days", oas.Obj(
						"type", "array", "minItems", 1, "maxItems", 7, "uniqueItems", true,
						"description", "The weekdays a window starts on, 0 for Sunday to 6 for Saturday.",
						"items", oas.Obj("type", "integer", "minimum", 0, "maximum", 6),
					),
				),
				"required", oas.Enum("enabled", "start", "end", "time_zone", "days"),
			),
		),
		"anyOf", []any{
			oas.Obj("required", oas.Enum("sidebar")),
			oas.Obj("required", oas.Enum("show_edition_badge")),
			oas.Obj("required", oas.Enum("pane_widths")),
			oas.Obj("required", oas.Enum("preferences")),
			oas.Obj("required", oas.Enum("quiet_hours")),
		},
	)
}

// OperationDocumentation publishes the request body each mutation's handler decodes.
// A route this module has not classified stays unclassified.
func (*Module) OperationDocumentation(method, pattern string) (api.ModuleOperationDocumentation, bool) {
	decl, ok := consoleViewsRequestBodyDeclarationFor(method, pattern)
	if !ok {
		return api.ModuleOperationDocumentation{}, false
	}
	var doc api.ModuleOperationDocumentation
	switch decl.kind {
	case consoleViewsBodyful:
		doc.BodyKind = api.ModuleOperationJSONBody
		doc.RequestBody, _ = consoleViewsRequestBody(method, pattern)
	case consoleViewsBodyless:
		doc.BodyKind = api.ModuleOperationBodyless
	case consoleViewsBodyNoDerivable, consoleViewsBodyPending:
		// Undecided: published unclassified until the handler is read.
	}
	if method == http.MethodPost && pattern == "/access-requests" {
		request := consoleViewsAccessRequestRecordSchema()
		doc.SuccessResponses = map[string]any{
			"201": oas.JSONRespSchema("The request, recorded", request),
			"200": oas.JSONRespSchema("The request already recorded for the same tab", request),
		}
	}
	return doc, true
}
