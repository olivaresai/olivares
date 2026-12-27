// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
)

// governanceNHILifecycleResponses is the responses object of the lifecycle actions on a non-human
// identity, which are Olivares AI Business. The build that holds Identity & Scale (enterprise &&
// addon_ids) answers each with the action's outcome: 200 when it ran or its source cannot act on it,
// 202 while a person's approval is pending (rotate, offboard, finalize), and 502 when the source was
// asked and did not do its part (every action but lifting a quarantine, which asks no source). Every
// build publishes those. Only a build without it answers 501, and only that build publishes the 501
// (nhiLifecycleUnavailable, one per side of the tag). The outcome's Go type ships with the Business
// build; nhi_openapi_test.go holds the published schema to it there.
func governanceNHILifecycleResponses(method, pattern string) (map[string]any, bool) {
	if method != http.MethodPost {
		return nil, false
	}
	asksApproval, asksSource := true, true
	switch pattern {
	case "/nhi/{ref}/rotate", "/nhi/{ref}/offboard", "/nhi/{ref}/offboard/finalize":
	case "/nhi/{ref}/restore":
		asksApproval = false
	case "/nhi/{ref}/quarantine/lift":
		asksApproval, asksSource = false, false
	default:
		return nil, false
	}
	outcome := governanceNHIOutcomeSchema()
	responses := api.GenericModuleResponses()
	responses["200"] = oas.JSONRespSchema("An Olivares AI Business feature: the action's outcome (done, or unavailable when the identity's source cannot act on it)", outcome)
	if asksApproval {
		responses["202"] = oas.JSONRespSchema("An Olivares AI Business feature: the action, waiting for a person's approval (pending; approval_ref names it)", outcome)
	}
	if asksSource {
		responses["502"] = oas.JSONResp("An Olivares AI Business feature: the identity's source was asked and did not do its part; the error says why, and what to send again")
	}
	nhiLifecycleUnavailable(responses)
	return responses, true
}

// governanceNHIOutcomeSchema mirrors the outcome the Business build writes for a lifecycle action.
func governanceNHIOutcomeSchema() map[string]any {
	text := func(description string) map[string]any { return oas.Obj("type", "string", "description", description) }
	return oas.Obj(
		"type", "object",
		"properties", oas.Obj(
			"status", text("What happened: done, unavailable, pending (a person must approve), or the approval gate's verdict (approved, rejected, expired, no_gate, break_glass)."),
			"approval_ref", text("The approval the action waits for or ran under; absent when none."),
			"at_source", text("What became of an offboarding, or of a restore, at the identity's source: done, or not_available when this server cannot act there and a person has to do it there; absent otherwise."),
			"detail", text("What the identity's source said, and what still blocks the identity; absent when nothing."),
			"new_secret", text("The new credential of a completed rotation, answered once and stored nowhere; absent otherwise."),
			"new_credential_ref", text("The reference of that new credential; absent otherwise."),
		),
		"required", oas.Enum("status"),
	)
}

// governanceAgentRegistrationResponses publishes what registering an agent identity answers: 201 when it
// creates the lifecycle row, 200 when it promotes an identity the roster already held, both without a body
// (the Business handler writes only the status), and the build that does not hold it answers 501.
func governanceAgentRegistrationResponses(method, pattern string) (map[string]any, bool) {
	if method != http.MethodPost || pattern != "/agents" {
		return nil, false
	}
	responses := api.GenericModuleResponses()
	responses["200"] = oas.Obj("description", "An Olivares AI Business feature: an identity the roster already held is now a registered agent; no body")
	responses["201"] = oas.Obj("description", "An Olivares AI Business feature: the agent identity is registered; no body")
	nhiLifecycleUnavailable(responses)
	return responses, true
}
