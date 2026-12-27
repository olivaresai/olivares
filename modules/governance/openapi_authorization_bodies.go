// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
)

// governanceResponses is the responses object of every governance route whose bodies are
// derived from the Go types their handlers write: the approvals, the authorization routes and
// the enforcement routes.
func governanceResponses(method, pattern string) (map[string]any, bool) {
	if responses, ok := governanceApprovalResponses(method, pattern); ok {
		return responses, true
	}
	if responses, ok := governanceAuthorizationResponses(method, pattern); ok {
		return responses, true
	}
	if responses, ok := governanceNHILifecycleResponses(method, pattern); ok {
		return responses, true
	}
	if responses, ok := governanceAgentRegistrationResponses(method, pattern); ok {
		return responses, true
	}
	if responses, ok := governanceVaultResponses(method, pattern); ok {
		return responses, true
	}
	return governanceEnforcementResponses(method, pattern)
}

// governanceAuthorizationResponses is the responses object of the identity inventory, the
// policies, the policy decision point and RBAC: each body derived from the Go type its handler
// writes (oas.SchemaFor), with the status the handler answers. A create answers 201 and a
// removal 204 with no body, never the generic 200.
//
// The writes placed above Community say their edition (governanceEdition) and publish the
// refusal this build answers beside the success that edition writes:
//   - POST /rbac/grants is Olivares AI Engineer (core/api edition_routes.go, folder-grants): a
//     Community build refuses every grant with 403 edition_required;
//   - creating and changing a custom role or a permission group is Olivares AI Business: that
//     build answers with the Community customRoleDTO or permGroupDTO, and this one with 501
//     (rbac_authoring_noenterprise.go).
func governanceAuthorizationResponses(method, pattern string) (map[string]any, bool) {
	responses := api.GenericModuleResponses()
	ok := func(description string, schema map[string]any) {
		responses["200"] = oas.JSONRespSchema(description, schema)
	}
	created := func(description string, schema map[string]any) {
		delete(responses, "200")
		responses["201"] = oas.JSONRespSchema(description, schema)
	}
	removed := func(description string) {
		delete(responses, "200")
		responses["204"] = oas.Obj("description", description)
	}
	policy := oas.SchemaFor[policyDTO]()
	switch method + " " + pattern {
	case http.MethodGet + " /identities":
		ok("A page of the identities the inventory holds", governancePage(oas.SchemaFor[identityDTO]()))
	case http.MethodGet + " /groups":
		ok("A page of the groups the inventory holds", governancePage(oas.SchemaFor[groupDTO]()))
	case http.MethodGet + " /groups/{ref}/members":
		ok("The group's members; not_found when the group does not exist, truncated when a transitive walk was cut", oas.Overlay(oas.SchemaFor[membersResponse](), oas.Obj("properties", oas.Obj(
			"items", oas.Obj("type", "array", "items", oas.SchemaFor[memberDTO]())))))
	case http.MethodGet + " /bindings":
		ok("A page of the agent-to-identity bindings", governancePage(oas.SchemaFor[bindingDTO]()))
	case http.MethodGet + " /policies":
		ok("A page of the policies", governancePage(policy))
	case http.MethodPost + " /policies":
		created("The policy made", policy)
	case http.MethodGet + " /policies/{id}", http.MethodPut + " /policies/{id}":
		ok("The policy", policy)
	case http.MethodDelete + " /policies/{id}":
		removed("The policy was removed; no body.")
	case http.MethodPost + " /pdp/validate":
		ok("Whether the candidate policy is valid, with its diagnostics", oas.SchemaFor[pdpValidateResult]())
	case http.MethodPost + " /pdp/explain", http.MethodPost + " /pdp/dry-run":
		ok("The decision the candidate policy would make, and why", oas.SchemaFor[pdpDecision]())
	case http.MethodGet + " /pdp/versions":
		ok("A page of the policy revisions", governancePage(oas.SchemaFor[revisionDTO]()))
	case http.MethodGet + " /pdp/versions/{revision}":
		ok("The policy revision", oas.SchemaFor[revisionDTO]())
	case http.MethodGet + " /pdp/active":
		ok("The enforced policy: its authored, managed and adopted surfaces", oas.SchemaFor[pdpActivePolicy]())
	case http.MethodDelete + " /pdp/active", http.MethodPost + " /pdp/publish":
		ok("The revision now selected, and whether it is live", oas.SchemaFor[pdpPublishResult]())
	case http.MethodGet + " /pdp/tests":
		ok("The policy tests of the revision and their outcome", oas.SchemaFor[pdpTestStatus]())
	case http.MethodPost + " /pdp/rollback":
		ok("The revision rolled back to, and whether it is live", oas.SchemaFor[pdpRollbackResult]())
	case http.MethodGet + " /rbac/catalog":
		ok("The roles, permissions and scopes this node knows", oas.SchemaFor[catalogDTO]())
	case http.MethodGet + " /rbac/roles":
		ok("A page of the custom roles", governancePage(oas.SchemaFor[customRoleDTO]()))
	case http.MethodGet + " /rbac/roles/{name}":
		ok("The custom role", oas.SchemaFor[customRoleDTO]())
	case http.MethodDelete + " /rbac/roles/{name}":
		removed("The custom role was removed; no body.")
	case http.MethodGet + " /rbac/permission-groups":
		ok("A page of the permission groups", governancePage(oas.SchemaFor[permGroupDTO]()))
	case http.MethodGet + " /rbac/permission-groups/{name}":
		ok("The permission group", oas.SchemaFor[permGroupDTO]())
	case http.MethodDelete + " /rbac/permission-groups/{name}":
		removed("The permission group was removed; no body.")
	case http.MethodGet + " /rbac/grants":
		ok("A page of the scoped grants", governancePage(oas.SchemaFor[scopedGrantDTO]()))
	case http.MethodPost + " /rbac/grants":
		created("An Olivares AI Engineer feature: the folder granted to a person, or the helpdesk role given to one. Any other grant shape is Olivares AI Business.", oas.SchemaFor[scopedGrantDTO]())
		responses["403"] = oas.JSONRespSchema("The caller lacks the permission, or the edition does not hold the grant: edition_required, with error.edition and error.capability naming the edition that does (folder-grants and shared_providers, Olivares AI Engineer; any other grant shape, Olivares AI Business).", governanceErrorSchema())
	case http.MethodPost + " /rbac/roles":
		created("An Olivares AI Business feature: the custom role made", oas.SchemaFor[customRoleDTO]())
		responses["501"] = governanceRequiresBusiness()
	case http.MethodPut + " /rbac/roles/{name}":
		ok("An Olivares AI Business feature: the custom role as changed", oas.SchemaFor[customRoleDTO]())
		responses["501"] = governanceRequiresBusiness()
	case http.MethodPost + " /rbac/permission-groups":
		created("An Olivares AI Business feature: the permission group made", oas.SchemaFor[permGroupDTO]())
		responses["501"] = governanceRequiresBusiness()
	case http.MethodPut + " /rbac/permission-groups/{name}":
		ok("An Olivares AI Business feature: the permission group as changed", oas.SchemaFor[permGroupDTO]())
		responses["501"] = governanceRequiresBusiness()
	case http.MethodGet + " /rbac/grants/{id}":
		ok("The scoped grant", oas.SchemaFor[scopedGrantDTO]())
	case http.MethodDelete + " /rbac/grants/{id}":
		removed("The grant was revoked; no body.")
	case http.MethodGet + " /rbac/inheritance-filters":
		ok("A page of the inheritance filters", governancePage(oas.SchemaFor[inheritanceFilterDTO]()))
	case http.MethodPost + " /rbac/inheritance-filters":
		created("The inheritance filter made", oas.SchemaFor[inheritanceFilterDTO]())
	case http.MethodGet + " /rbac/inheritance-filters/{id}":
		ok("The inheritance filter", oas.SchemaFor[inheritanceFilterDTO]())
	case http.MethodDelete + " /rbac/inheritance-filters/{id}":
		removed("The inheritance filter was removed; no body.")
	case http.MethodGet + " /rbac/delegation-authority":
		ok("What the caller may delegate, by domain", oas.SchemaFor[delegationAuthorityDTO]())
	default:
		return nil, false
	}
	return responses, true
}

// governanceEdition is the edition that holds a governance operation placed above Community,
// or "" for one every edition answers.
func governanceEdition(method, pattern string) string {
	switch method + " " + pattern {
	case http.MethodPost + " /rbac/grants", http.MethodPut + " /session-secrets", http.MethodPut + " /session-secrets/{id}/grants":
		return "engineer"
	case http.MethodPost + " /rbac/roles", http.MethodPut + " /rbac/roles/{name}",
		http.MethodPost + " /rbac/permission-groups", http.MethodPut + " /rbac/permission-groups/{name}":
		return "business"
	}
	return ""
}

// governanceErrorSchema is the shared error envelope of the documents.
func governanceErrorSchema() map[string]any {
	return oas.Obj("$ref", "#/components/schemas/Error")
}

// governanceRequiresBusiness is the answer this build gives a write of a custom role or a
// permission group (authorizationRequiresBusiness).
func governanceRequiresBusiness() map[string]any {
	return oas.JSONRespSchema("This build does not hold it: «Editing custom policies, roles and grants requires Olivares AI Business.»", governanceErrorSchema())
}

// governancePage is a page as listResponse writes it, each row following row.
func governancePage(row map[string]any) map[string]any {
	return oas.Overlay(oas.SchemaFor[listResponse[struct{}]](), oas.Obj("properties", oas.Obj(
		"items", oas.Obj("type", "array", "items", row),
		"cursor", oas.Obj("type", "string", "description", "Present when more rows follow."),
	)))
}
