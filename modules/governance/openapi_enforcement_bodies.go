// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
)

// governanceEnforcementResponses is the responses object of the agent identity binding,
// decision replay, the kill switch, agent risk profiles and session secrets (the guardian's are the
// R27 add-on's, guardianResponses): each
// body derived from the Go type its handler writes (oas.SchemaFor), with the statuses the
// handler answers. A create answers 201, a removal 204 with no body, and a kill switch
// re-enable that waits for a person's approval 202.
//
// Registering a session secret and granting it are Olivares AI Engineer (core/api
// edition_routes.go, session-secrets): a Community build refuses them with 403
// edition_required, which they publish beside their success (governanceEdition marks them).
//
// GET /emerging-identity-standards is not described: its handler writes a map literal, so there
// is no type to derive its body from.
func governanceEnforcementResponses(method, pattern string) (map[string]any, bool) {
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
	engineer := func() {
		responses["403"] = oas.JSONRespSchema("The caller lacks the permission, or the edition does not hold it: edition_required, with error.edition and error.capability naming the edition that does (session-secrets, Olivares AI Engineer).", governanceErrorSchema())
	}
	stop := oas.SchemaFor[killSwitchDTO]()
	risk := oas.SchemaFor[agentRiskProfileDTO]()
	secret := oas.SchemaFor[sessionSecretDTO]()
	switch method + " " + pattern {
	case http.MethodPost + " /agents/{agentID}/identity":
		ok("The agent bound to the identity, and how many agents share it", oas.SchemaFor[bindResponse]())
	case http.MethodDelete + " /agents/{agentID}/identity":
		removed("The agent was unbound; no body.")
	case http.MethodPost + " /decisions/replay", http.MethodGet + " /decisions/{id}/reconstruct":
		ok("The decision reconstructed from the ledger, and whether the policy then in force gives it again", oas.SchemaFor[ReconstructResult]())
	case http.MethodGet + " /killswitch":
		ok("A page of the kill switches", governancePage(stop))
	case http.MethodGet + " /killswitch/state":
		ok("The kill switches in force, and whether the whole estate is stopped", oas.SchemaFor[killSwitchStateDTO]())
	case http.MethodPost + " /killswitch":
		created("The kill switch engaged", stop)
	case http.MethodGet + " /killswitch/{id}", http.MethodPost + " /killswitch/{id}/review":
		ok("The kill switch", stop)
	case http.MethodPost + " /killswitch/{id}/reenable":
		ok("The kill switch, re-enabled", stop)
		responses["202"] = oas.JSONRespSchema("The re-enable waits for a person's approval: the approval opened, and the kill switch as it stands", oas.SchemaFor[reenablePendingDTO]())
	case http.MethodGet + " /killswitch/{id}/evidence":
		ok("The kill switch's evidence pack: its ledger entries, approvals and the chain's verification", oas.SchemaFor[ksEvidencePack]())
	case http.MethodGet + " /agent-risk-profiles":
		ok("A page of the agent risk profiles", governancePage(risk))
	case http.MethodPost + " /agent-risk-profiles/classify", http.MethodGet + " /agent-risk-profiles/{id}",
		http.MethodPut + " /agent-risk-profiles/{id}/tier", http.MethodPost + " /agent-risk-profiles/{id}/review":
		ok("The agent risk profile", risk)
	case http.MethodGet + " /session-secrets":
		ok("A page of the session secrets, by name: no value is ever returned", governancePage(secret))
	case http.MethodGet + " /session-secrets/{id}":
		ok("The session secret, by name: no value is ever returned", secret)
	case http.MethodPut + " /session-secrets":
		ok("An Olivares AI Engineer feature: the session secret registered, by name; no value is ever returned", secret)
		engineer()
	case http.MethodPut + " /session-secrets/{id}/grants":
		ok("An Olivares AI Engineer feature: the session secret with its grants; no value is ever returned. A grant to a group is Olivares AI Business (session-secret-groups)", secret)
		responses["403"] = oas.JSONRespSchema("The caller lacks the permission, or the edition does not hold it: edition_required, with error.edition and error.capability naming the edition that does (session-secrets, Olivares AI Engineer; for a grant to a group, session-secret-groups, Olivares AI Business).", governanceErrorSchema())
	case http.MethodDelete + " /session-secrets/{id}", http.MethodDelete + " /session-secrets/{id}/grants":
		removed("The secret's registration, or its grants, were removed; no body.")
	default:
		// The guardian rules' and actions' responses are the R27 add-on's, in the build that
		// mounts their routes. Without it, the stand-ins (guardian_refusal.go) are documented as
		// the add-on answers them, as their request bodies are (guardianStandInRequestBody).
		if guardianResponses != nil {
			return guardianResponses(method, pattern, responses)
		}
		rule := oas.SchemaFor[guardianRuleDTO]()
		switch method + " " + pattern {
		case http.MethodGet + " /guardian/rules":
			ok("A page of the guardian rules", governancePage(rule))
		case http.MethodPost + " /guardian/rules":
			created("The guardian rule made", rule)
		case http.MethodPut + " /guardian/rules/{id}":
			ok("The guardian rule as changed", rule)
		case http.MethodDelete + " /guardian/rules/{id}":
			removed("The guardian rule was removed; no body.")
		case http.MethodGet + " /guardian/actions":
			ok("A page of what the guardian did", governancePage(oas.SchemaFor[guardianActionDTO]()))
		default:
			return nil, false
		}
	}
	return responses, true
}
