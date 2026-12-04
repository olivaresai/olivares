// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api/oas/oastest"
)

// The stable git publication operations publish every success their handlers
// answer, each with the body the handler's Go type writes:
//   - a new target answers 201 and a removed one 204 with no body, never the generic 200;
//   - a publication, a reconcile and an abandon answer through WriteReceipt: 200 with the
//     intent, or 202 with either a ship held for approval or an intent whose outcome on the
//     host is not confirmed;
//   - a ship answers 200 when shipped and 202 otherwise, with the ship.
func TestTheGitPublicationOperationsPublishTheirBodies(t *testing.T) {
	target := []reflect.Type{reflect.TypeFor[targetDTO]()}
	intent := []reflect.Type{reflect.TypeFor[intentDTO]()}
	ship := []reflect.Type{reflect.TypeFor[shipDTO]()}
	receipt := map[string][]reflect.Type{"200": intent, "202": {reflect.TypeFor[shipDTO](), reflect.TypeFor[intentDTO]()}}
	page := func(row reflect.Type) []reflect.Type {
		return []reflect.Type{reflect.StructOf([]reflect.StructField{{Name: "Items", Type: reflect.SliceOf(row), Tag: `json:"items"`}})}
	}
	oastest.CheckOperations(t, (&Module{}).OperationDocumentation, []oastest.Operation{
		{Method: http.MethodGet, Pattern: "/targets", Bodies: map[string][]reflect.Type{"200": page(reflect.TypeFor[targetDTO]())}},
		{Method: http.MethodPost, Pattern: "/targets", Bodies: map[string][]reflect.Type{"201": target}},
		{Method: http.MethodGet, Pattern: "/targets/{id}", Bodies: map[string][]reflect.Type{"200": target}},
		{Method: http.MethodPut, Pattern: "/targets/{id}", Bodies: map[string][]reflect.Type{"200": target}},
		{Method: http.MethodDelete, Pattern: "/targets/{id}", Bodies: map[string][]reflect.Type{"204": nil}},
		{Method: http.MethodGet, Pattern: "/intents", Bodies: map[string][]reflect.Type{"200": page(reflect.TypeFor[intentDTO]())}},
		{Method: http.MethodGet, Pattern: "/intents/{id}", Bodies: map[string][]reflect.Type{"200": intent}},
		{Method: http.MethodGet, Pattern: "/intents/{id}/observations", Bodies: map[string][]reflect.Type{"200": page(reflect.TypeFor[observationDTO]())}},
		{Method: http.MethodPost, Pattern: "/intents/{id}/reconcile", Bodies: receipt},
		{Method: http.MethodPost, Pattern: "/intents/{id}/abandon", Bodies: receipt},
		{Method: http.MethodPost, Pattern: "/targets/{id}/pushes", Bodies: receipt},
		{Method: http.MethodPost, Pattern: "/targets/{id}/pull-requests", Bodies: receipt},
		{Method: http.MethodPost, Pattern: "/targets/{id}/merges", Bodies: receipt},
		{Method: http.MethodPost, Pattern: "/targets/{id}/issue-comments", Bodies: receipt},
		{Method: http.MethodPost, Pattern: "/targets/{id}/ships", Bodies: map[string][]reflect.Type{"200": ship, "202": ship}},
	})
}

// WriteReceipt answers a publication the host rejected with 409 and the intent; writeErr answers
// other conflicts (version_conflict, unresolved_intent, head_mismatch) with 409 and the error
// envelope. The 409 is published as both: one of its alternatives names every key the rejected
// intent writes, not only the generic error envelope.
func TestARejectedPublicationPublishesItsIntent(t *testing.T) {
	for _, pattern := range []string{"/targets/{id}/pushes", "/targets/{id}/pull-requests", "/targets/{id}/merges", "/targets/{id}/issue-comments", "/intents/{id}/reconcile", "/intents/{id}/abandon"} {
		doc, _ := (&Module{}).OperationDocumentation(http.MethodPost, pattern)
		body := oastest.Body(doc, "409")
		shapes := []any{body}
		if anyOf, ok := body["anyOf"].([]any); ok {
			shapes = anyOf
		}
		intent := false
		for _, shape := range shapes {
			s, _ := shape.(map[string]any)
			if oastest.HasContent(s) && len(oastest.UnpublishedKeys(t, s, reflect.TypeFor[intentDTO]())) == 0 {
				intent = true
			}
		}
		if !intent {
			t.Errorf("POST %s 409 = %v, want an alternative that names every key the rejected intent writes", pattern, body)
		}
	}
}

// The 409 of a publication, a reconcile and an abandon names the conflict codes those routes
// answer besides the rejected intent, operation_conflict and target_changed among them, so a
// client can tell them apart by code.
func TestThePublicationConflictNamesItsCodes(t *testing.T) {
	for _, pattern := range []string{"/targets/{id}/pushes", "/targets/{id}/pull-requests", "/targets/{id}/merges", "/targets/{id}/issue-comments", "/intents/{id}/reconcile", "/intents/{id}/abandon"} {
		doc, _ := (&Module{}).OperationDocumentation(http.MethodPost, pattern)
		conflict, _ := doc.Responses["409"].(map[string]any)
		description, _ := conflict["description"].(string)
		for _, code := range []string{"operation_conflict", "target_changed", "unresolved_intent", "head_mismatch"} {
			if !strings.Contains(description, code) {
				t.Errorf("POST %s 409 says %q, want it to name %s", pattern, description, code)
			}
		}
	}
}
