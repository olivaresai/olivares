// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
package api

import "github.com/olivaresai/olivares/core/api/oas"

// ModuleOperationDocumenter lets a composition-root module publish its owned
// wire schemas without moving feature contracts into the API package. It adds
// documentation only; route authorization and tenant/system scope stay fixed.
// A module is asked only about the routes it registered, by method and
// module-relative pattern.
type ModuleOperationDocumenter interface {
	OperationDocumentation(method, pattern string) (ModuleOperationDocumentation, bool)
}

// ModuleWildcardDocumenter names the concrete operation templates served below
// a registered wildcard. Suffixes are relative to the mount's fixed prefix.
// The module's real router still owns matching, authorization and scope.
type ModuleWildcardDocumenter interface {
	OpenAPIWildcardSuffixes(method, pattern string) []string
}

type ModuleOperationBodyKind string

const (
	ModuleOperationJSONBody ModuleOperationBodyKind = "schema-published"
	// ModuleOperationOpaqueBody publishes RequestBody for a handler that reads
	// the body without a schema of its own (raw JSON, NDJSON).
	ModuleOperationOpaqueBody ModuleOperationBodyKind = "opaque-body"
	ModuleOperationBodyless   ModuleOperationBodyKind = "bodyless"
)

type ModuleOperationDocumentation struct {
	BodyKind    ModuleOperationBodyKind
	RequestBody map[string]any
	// SuccessResponses are added to a fixed error set (moduleResponses).
	SuccessResponses map[string]any
	// Responses, when set, is the operation's whole responses object. Start
	// from GenericModuleResponses to change only some statuses.
	Responses map[string]any
	// Parameters precede the tenant header.
	Parameters []map[string]any
	// PathParameters replace the generated path parameter of the same name.
	PathParameters map[string]map[string]any
	// TrailingParameters follow the path parameters.
	TrailingParameters []map[string]any
	// Extensions are x- fields copied onto the operation; a field the core
	// already set (permission, assurance, scope, disposition) is not replaced.
	Extensions        map[string]any
	RequiredAssurance int
}

// GenericModuleResponses is the responses object of a module operation that
// declares none: the generic JSON envelope for success and for every error.
// Each call returns a new map.
func GenericModuleResponses() map[string]any {
	return oas.Obj(
		"400", oas.JSONResp("bad request"),
		"401", oas.JSONResp("unauthenticated"),
		"403", oas.JSONResp("forbidden"),
		"404", oas.JSONResp("not found"),
		"408", RequestAbandonedResponse(),
		"409", oas.JSONResp("conflict / setup required"),
		"429", oas.JSONResp("rate limited"),
		"200", oas.JSONResp("OK"),
	)
}

// requestAbandonedDescription is the one sentence both published documents give the
// 408 response.
const requestAbandonedDescription = "Request abandoned: the caller went away before the engine answered"

// RequestAbandonedResponse is the 408 of the module documents: the shared response sets
// (GenericModuleResponses, and moduleResponses for a module that declares only its success
// responses) and every response set a module publishes wholly on its own. The core's own
// sets carry the same sentence (errResponses and the core operations that build theirs).
// 408 request_abandoned is the transport's answer and not a route's: the engine can answer
// it on every route (abandoned.go sits in the global middleware chain, ahead of
// authenticate), so every operation of both documents lists it.
func RequestAbandonedResponse() map[string]any {
	return oas.JSONResp(requestAbandonedDescription)
}
