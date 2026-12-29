// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"maps"
	"net/http"
	"slices"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
)

// openapi_journey_bodies.go publishes the bodies of the journey reads from the Go types their
// handlers write (oas.SchemaFor): a registered folder, a provider account and their lists. The
// published body is then the handler's, and a field added to the type is published with it.
// Where a hand-written schema says more of a field (an enum, a pattern, a description), it
// replaces the derived one for that field (sessionsWithProperties).

// sessionsPlacedOperation documents an operation whose handler sits in a file placed above
// Community: given the responses the Community documentation built for it (nil for none), it
// answers the operation's responses and its x- fields, and whether it is its operation.
type sessionsPlacedOperation func(method, pattern string, responses map[string]any) (map[string]any, map[string]any, bool)

// sessionsPlacedOperations are the documentation of the operations whose handlers sit in files
// placed above Community. Each such file adds its own here when the package starts (init), so
// the Community tree, which withholds those files, names nothing they define and documents
// none of their operations.
var sessionsPlacedOperations []sessionsPlacedOperation

// sessionsJourneyBodyResponses is the responses object of the journey reads this file owns.
func sessionsJourneyBodyResponses(method, pattern string) (map[string]any, bool) {
	if method != http.MethodGet {
		return nil, false
	}
	responses := api.GenericModuleResponses()
	switch pattern {
	case "/workspaces":
		responses["200"] = oas.JSONRespSchema("A page of the registered folders the caller may read", sessionsListSchema(sessionsWorkspaceSchema()))
	case "/provider-accounts":
		responses["200"] = oas.JSONRespSchema("A page of provider accounts, without their paths", sessionsListSchema(sessionsProviderAccountSchema()))
	case "/provider-accounts/mine":
		responses["200"] = oas.JSONRespSchema("A page of the caller's own provider accounts, without their paths", sessionsListSchema(sessionsProviderAccountSchema()))
	case "/provider-accounts/{ref}":
		responses["200"] = oas.JSONRespSchema("The provider account, without its paths", sessionsProviderAccountSchema())
	default:
		return nil, false
	}
	return responses, true
}

// sessionsWorkspaceSchema is a registered folder as its handlers write it (workspaceDTO), with
// the setup approval published as evidence.
func sessionsWorkspaceSchema() map[string]any {
	approval := sessionsClosureClosedObject(oas.Obj("sha256", oas.Obj("type", "string", "pattern", "^[0-9a-f]{64}$"), "actor", oas.Obj("type", "string"), "at", sessionsTimestampSchema()), "sha256", "actor", "at")
	return sessionsWithProperties(oas.SchemaFor[workspaceDTO](), oas.Obj(
		"setup_approval", approval,
		"setup_notice", oas.Obj("type", "string",
			"description", "Set after an upgrade when a setup command on a person's own folder was not set or approved by its owner and no longer counts until they approve or clear it."),
		"access", oas.Obj("type", "string", "enum", []any{folderAccessWork, folderAccessRead, folderAccessManage},
			"description", "Set on a listing: what the caller may do with the folder. work: a session of the caller may start in it; read: the caller may open and read it, but not start a session there; manage: the caller sees it only to administer it (another person's own folder), neither its files nor a session in it."),
		"owner_name", oas.Obj("type", "string",
			"description", "Set on a listing, for a folder a person owns: that person's name, or their email when they show no name and the caller may read the organization's people."),
		"personal_kind", oas.Obj("type", "string", "enum", []any{personalOwn, personalOther},
			"description", "Set on a listing, for a person's own folder (My files, personal true): own is the caller's, other is another person's."),
	))
}

// sessionsProviderAccountSchema is a provider account as its handlers write it
// (providerAccountDTO).
func sessionsProviderAccountSchema() map[string]any {
	return oas.SchemaFor[providerAccountDTO]()
}

// sessionsListSchema is a page of rows as listResponse writes it, each row following row.
func sessionsListSchema(row map[string]any) map[string]any {
	return sessionsWithProperties(oas.SchemaFor[listResponse[struct{}]](), oas.Obj(
		"items", oas.Obj("type", "array", "items", row),
		"cursor", oas.Obj("type", "string", "description", "Present in cursor mode when more rows follow."),
	))
}

// sessionsItemsSchema is body, a derived object, with its items published as a list of row:
// api.JSONArray writes its own JSON, so the derived schema says nothing of the rows.
func sessionsItemsSchema(body, row map[string]any) map[string]any {
	return sessionsWithProperties(body, oas.Obj("items", oas.Obj("type", "array", "items", row)))
}

// sessionsWithProperties is schema, a derived object, with the properties in over replacing
// its own of the same name and added where it has none; a property added is not required.
func sessionsWithProperties(schema, over map[string]any) map[string]any {
	properties := map[string]any{}
	if derived, ok := schema["properties"].(map[string]any); ok {
		maps.Copy(properties, derived)
	}
	maps.Copy(properties, over)
	out := maps.Clone(schema)
	out["properties"] = properties
	if required, ok := schema["required"].([]string); ok {
		out["required"] = slices.Clone(required)
	}
	return out
}
