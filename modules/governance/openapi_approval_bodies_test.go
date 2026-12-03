// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/olivaresai/olivares/core/api/oas/oastest"
)

// The stable approval operations publish every success their handlers answer, each
// with the body the handler's Go type writes: a new request answers 201, never the generic
// 200, and no body is the empty object.
//
// GET /approvals/review-quality is not here: in this build its handler answers that the
// Business build is required (approval_reviewquality_noenterprise.go), and the body it writes
// in that build is a type of the private distribution, which this module does not import.
func TestTheApprovalOperationsPublishTheirBodies(t *testing.T) {
	approval := []reflect.Type{reflect.TypeFor[approvalDTO]()}
	oastest.CheckOperations(t, (&Module{}).OperationDocumentation, []oastest.Operation{
		{Method: http.MethodGet, Pattern: "/approvals", Bodies: map[string][]reflect.Type{"200": {reflect.TypeFor[listResponse[approvalReadDTO]]()}}},
		{Method: http.MethodPost, Pattern: "/approvals", Bodies: map[string][]reflect.Type{"201": approval}},
		{Method: http.MethodGet, Pattern: "/approvals/{id}", Bodies: map[string][]reflect.Type{"200": {reflect.TypeFor[approvalReadDTO]()}}},
		{Method: http.MethodPost, Pattern: "/approvals/{id}/decisions", Bodies: map[string][]reflect.Type{"200": approval}},
		{Method: http.MethodGet, Pattern: "/approvals/{id}/decisions", Bodies: map[string][]reflect.Type{"200": {reflect.TypeFor[listResponse[decisionDTO]]()}}},
		{Method: http.MethodPost, Pattern: "/approvals/{id}/cancel", Bodies: map[string][]reflect.Type{"200": approval}},
		{Method: http.MethodPost, Pattern: "/approvals/{id}/consume", Bodies: map[string][]reflect.Type{"200": {reflect.TypeFor[ApprovalConsumption]()}}},
		{Method: http.MethodPost, Pattern: "/approvals/sweep", Bodies: map[string][]reflect.Type{"200": {reflect.TypeFor[sweepReport]()}}},
	})
}
