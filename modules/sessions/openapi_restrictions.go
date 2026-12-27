// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"slices"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
	"github.com/olivaresai/olivares/core/auth"
)

func init() {
	sessionsOperationContracts = append(sessionsOperationContracts, sessionsRestrictionsDocumentation)
}

// restrictionViewSchema is restrictionView: restrictions names the values its restriction takes.
func restrictionViewSchema(restrictions ...string) map[string]any {
	person := sessionsClosureClosedObject(oas.Obj(
		"user_id", oas.Obj("type", "string", "description", "The person's user id."),
		"name", oas.Obj("type", "string", "description", "The person's display name, when the account has one."),
		"email", oas.Obj("type", "string", "description", "The person's address, when the account has one."),
		"access", oas.Obj("type", "string", "enum", oas.Enum("work", "read", "use"), "description", "What the lift gives the person: work (read and change) or read in a folder, use on a provider."),
	), "user_id", "access")
	item := sessionsClosureClosedObject(oas.Obj(
		"kind", oas.Obj("type", "string", "enum", oas.Enum("folder", "provider_profile", "provider_key")),
		"ref", oas.Obj("type", "string", "description", "The folder's or the provider's reference."),
		"name", oas.Obj("type", "string"),
		"people", oas.Obj("type", "array", "items", person, "description", "The people the lift opens it to, administrators excepted: they reach it already."),
	), "kind", "ref", "people")
	stored := sessionsClosureClosedObject(oas.Obj(
		"kind", oas.Obj("type", "string", "description", "What is stored: require_sso, network_allow_cidr, managed_scim_target, tool_pin, approval_policy, dlp_ruleset, recorded_namespace or decoy_config."),
		"ref", oas.Obj("type", "string", "description", "Which one: the address range, the target, the tool, the policy, the namespace or the file."),
		"name", oas.Obj("type", "string", "description", "What else names it: the pinned fingerprint, the scope an assignment reaches, the file's digest."),
	), "kind", "ref")
	return sessionsClosureClosedObject(oas.Obj(
		"restriction", oas.Obj("type", "string", "enum", oas.Enum(restrictions...)),
		"edition", oas.Obj("type", "string", "enum", oas.Enum("engineer", "business"), "description", "The edition whose rule the restriction is."),
		"edition_in_force", oas.Obj("type", "boolean", "description", "True while that edition is in force, or this build enforces the stored control: it is then changed where it is configured, and a lift is refused."),
		"in_force", oas.Obj("type", "boolean", "description", "True while a restriction the organization stored applies, or a stored control refuses, below the edition."),
		"lifted", oas.Obj("type", "boolean", "description", "True once an administrator lifted it below the edition."),
		"opens", oas.Obj("type", "array", "items", item, "description", "Exactly what a lift opens, and to whom; empty when nothing is in force, and for a stored control."),
		"scope", oas.Obj("type", "string", "enum", oas.Enum("organization", "deployment"), "description", "A stored control's scope: organization, or deployment for a control only a superadmin reads and lifts."),
		"stored", oas.Obj("type", "array", "items", stored, "description", "What a stored control stored; empty when nothing is."),
		"refusal", oas.Obj("type", "string", "description", "What this build answers while the stored control is in force: what is stored, why this build cannot honor it, and the two ways out."),
	), "restriction", "edition", "edition_in_force", "in_force", "lifted", "opens")
}

// sessionsRestrictionsDocumentation publishes the stored restrictions and their lift
// (restriction_lift.go, stored_controls.go): GET /restrictions, GET /restrictions/{name} and
// POST /restrictions/{name}/lift, in every edition.
func sessionsRestrictionsDocumentation(method, pattern string) (api.ModuleOperationDocumentation, bool) {
	if method == http.MethodGet && pattern == "/restrictions" {
		return restrictionsListDocumentation(), true
	}
	var restriction string
	var lift bool
	switch method + " " + pattern {
	case http.MethodGet + " /restrictions/folders":
		restriction = restrictionFolders
	case http.MethodGet + " /restrictions/providers":
		restriction = restrictionProviders
	case http.MethodPost + " /restrictions/folders/lift":
		restriction, lift = restrictionFolders, true
	case http.MethodPost + " /restrictions/providers/lift":
		restriction, lift = restrictionProviders, true
	default:
		name, isLift := strings.CutSuffix(strings.TrimPrefix(pattern, "/restrictions/"), "/lift")
		if !strings.HasPrefix(pattern, "/restrictions/") || !slices.Contains(auth.StoredControlKeys, name) ||
			(isLift && method != http.MethodPost) || (!isLift && method != http.MethodGet) {
			return api.ModuleOperationDocumentation{}, false
		}
		return storedControlDocumentation(name, isLift), true
	}
	edition, permission, rule := "Olivares AI Engineer", "sessions:workspace:admin", "folders reached only through their grants"
	if restriction == restrictionProviders {
		edition, permission, rule = "Olivares AI Business", "sessions:profile:admin", "the legacy tenant-wide provider assignment row (provider access is now decided per key, profile and tool from stored bindings, so this preview lists nothing to open and lifting clears any legacy row left from an earlier release)"
	}
	view := restrictionViewSchema(restrictionFolders, restrictionProviders)
	responses := api.GenericModuleResponses()
	responses["403"] = oas.JSONResp("The caller is not an administrator of the organization (" + permission + " and the role admin or owner)")
	responses["503"] = oas.JSONResp("The store, or the organization's people, cannot be read here")
	doc := api.ModuleOperationDocumentation{}
	if !lift {
		doc.BodyKind = api.ModuleOperationBodyless
		responses["200"] = oas.JSONRespSchema("The stored restriction of "+rule+": whether it is in force below "+edition+" and exactly what a lift would open, and to whom", view)
		doc.Responses = responses
		return doc, true
	}
	return liftDocumentation(doc, responses, view,
		"Must be true: the lift opens what GET lists, for the whole organization, and only installing "+edition+" restores the restriction.",
		"The restriction of "+rule+" is lifted below "+edition+"; the audit log records it under the administrator",
		edition+" is in force (edition_in_force: change the restriction grant by grant), or nothing is restricted or it is already lifted (nothing_to_lift)"), true
}

// restrictionsListDocumentation is GET /restrictions.
func restrictionsListDocumentation() api.ModuleOperationDocumentation {
	all := append([]string{restrictionFolders, restrictionProviders}, auth.StoredControlKeys...)
	responses := api.GenericModuleResponses()
	responses["403"] = oas.JSONResp("The caller is not an administrator of the organization (sessions:workspace:admin and the role admin or owner)")
	responses["503"] = oas.JSONResp("The store, or the organization's people, cannot be read here")
	responses["200"] = oas.JSONRespSchema("Every stored restriction this administrator lifts, with what is in force: the folders, the providers and the stored controls; a control the deployment stored is listed to a superadmin only",
		sessionsClosureClosedObject(oas.Obj("restrictions", oas.Obj("type", "array", "items", restrictionViewSchema(all...))), "restrictions"))
	return api.ModuleOperationDocumentation{BodyKind: api.ModuleOperationBodyless, Responses: responses}
}

// storedControlDocumentation is GET /restrictions/{control} and POST /restrictions/{control}/lift.
func storedControlDocumentation(key string, lift bool) api.ModuleOperationDocumentation {
	who := "an administrator of the organization (sessions:workspace:admin and the role admin or owner)"
	if key == auth.ControlLoginPosture || key == auth.ControlDecoys {
		who = "a superadmin: the deployment stored this control"
	}
	view := restrictionViewSchema(key)
	responses := api.GenericModuleResponses()
	responses["403"] = oas.JSONResp("The caller is not " + who)
	responses["503"] = oas.JSONResp("What is stored, or its lift, cannot be read here")
	doc := api.ModuleOperationDocumentation{}
	if !lift {
		doc.BodyKind = api.ModuleOperationBodyless
		responses["200"] = oas.JSONRespSchema("The stored "+key+": what is stored, whether this build enforces it, and whether it refuses now, with the refusal it answers", view)
		doc.Responses = responses
		return doc
	}
	return liftDocumentation(doc, responses, view,
		"Must be true: the lift ends the refusal of what GET lists as stored; a change to what is stored, or installing Olivares AI Business, restores it.",
		"The stored "+key+" is lifted on this build; the audit log records it under the administrator",
		"This build enforces the control (edition_in_force: change it where it is configured), or nothing is stored or it is already lifted (nothing_to_lift)")
}

func liftDocumentation(doc api.ModuleOperationDocumentation, responses map[string]any, view map[string]any, confirm, ok, conflict string) api.ModuleOperationDocumentation {
	doc.BodyKind = api.ModuleOperationJSONBody
	doc.RequestBody = oas.Obj("required", true, "content", oas.Obj("application/json", oas.Obj("schema", sessionsClosureClosedObject(oas.Obj(
		"confirm", oas.Obj("type", "boolean", "description", confirm),
	), "confirm"))))
	responses["200"] = oas.JSONRespSchema(ok, view)
	responses["400"] = oas.JSONResp("The body does not confirm the lift: confirmation_required")
	responses["409"] = oas.JSONResp(conflict)
	doc.Responses = responses
	return doc
}
