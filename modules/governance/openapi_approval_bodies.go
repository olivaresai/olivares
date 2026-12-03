// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
)

// governanceApprovalResponses is the responses object of the stable approval routes:
// each body derived from the Go type its handler writes (oas.SchemaFor), with the status the
// handler answers. A new request answers 201, never the generic 200.
//
// GET /approvals/review-quality is not described: in this build its handler answers that the
// Business build is required, and the body it writes there is a type of the private
// distribution, which this module does not import.
func governanceApprovalResponses(method, pattern string) (map[string]any, bool) {
	approval := oas.SchemaFor[approvalDTO]()
	page := governancePage
	responses := api.GenericModuleResponses()
	switch method + " " + pattern {
	case http.MethodGet + " /approvals":
		responses["200"] = oas.JSONRespSchema("A page of the approval requests the caller may read, each with what the caller may do", page(oas.SchemaFor[approvalReadDTO]()))
	case http.MethodPost + " /approvals":
		delete(responses, "200")
		responses["201"] = oas.JSONRespSchema("The approval request opened", approval)
	case http.MethodGet + " /approvals/{id}":
		responses["200"] = oas.JSONRespSchema("The approval request, with what the caller may do", oas.SchemaFor[approvalReadDTO]())
	case http.MethodPost + " /approvals/{id}/decisions":
		responses["200"] = oas.JSONRespSchema("The approval request after the decision", approval)
	case http.MethodGet + " /approvals/{id}/decisions":
		responses["200"] = oas.JSONRespSchema("The decisions recorded on the request", page(oas.SchemaFor[decisionDTO]()))
	case http.MethodPost + " /approvals/{id}/cancel":
		responses["200"] = oas.JSONRespSchema("The approval request after it was withdrawn or revoked", approval)
	case http.MethodPost + " /approvals/{id}/consume":
		responses["200"] = oas.JSONRespSchema("Whether the single use was granted, and the request's status", oas.SchemaFor[ApprovalConsumption]())
	case http.MethodPost + " /approvals/sweep":
		responses["200"] = oas.JSONRespSchema("What the sweep scanned, escalated and expired", oas.SchemaFor[sweepReport]())
	default:
		return nil, false
	}
	return responses, true
}
