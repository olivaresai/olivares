// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"net/http"
	"reflect"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/internal/agenttoolsapi"
	"github.com/olivaresai/olivares/core/api/oas/oastest"
	"github.com/olivaresai/olivares/modules/sessions"
)

// The sessions module's own-account sign-in routes answer through the agent tools'
// handlers (agenttoolsapi.Module.OwnSignIn*), whose types the sessions module may not import,
// so it publishes their bodies by hand. The composition root sees both: each hand-written
// body names every key those types write.
func TestTheOwnAccountSignInBodiesNameWhatTheAgentToolsWrite(t *testing.T) {
	signIn := []reflect.Type{reflect.TypeFor[agenttoolsapi.SignIn]()}
	oastest.CheckOperations(t, (&sessions.Module{}).OperationDocumentation, []oastest.Operation{
		{Method: http.MethodGet, Pattern: "/provider-accounts/{ref}/sign-in", Bodies: map[string][]reflect.Type{"200": {reflect.TypeFor[agenttoolsapi.SignInStatus]()}}},
		{Method: http.MethodPost, Pattern: "/provider-accounts/{ref}/sign-in", Bodies: map[string][]reflect.Type{"202": signIn}},
		{Method: http.MethodGet, Pattern: "/provider-accounts/{ref}/sign-in/{id}", Bodies: map[string][]reflect.Type{"200": signIn}},
		{Method: http.MethodPost, Pattern: "/provider-accounts/{ref}/sign-in/{id}/code", Bodies: map[string][]reflect.Type{"202": signIn}},
		{Method: http.MethodDelete, Pattern: "/provider-accounts/{ref}/sign-in/{id}", Bodies: map[string][]reflect.Type{"200": {reflect.TypeFor[struct {
			OK bool `json:"ok"`
		}]()}}},
	})
}

// Deeper than the keys: the status's nested pending object names every key a login in progress
// writes, and each required list (the status's, pending's, a login's) is exactly what the
// agent tools' type always writes.
func TestTheOwnAccountSignInRequiredListsAndPendingMatchTheAgentTools(t *testing.T) {
	signInType := reflect.TypeFor[agenttoolsapi.SignIn]()
	statusType := reflect.TypeFor[agenttoolsapi.SignInStatus]()
	docOf := func(method, pattern string) map[string]any {
		doc, _ := (&sessions.Module{}).OperationDocumentation(method, pattern)
		status := "200"
		if method == http.MethodPost {
			status = "202"
		}
		return oastest.Body(doc, status)
	}
	status := docOf(http.MethodGet, "/provider-accounts/{ref}/sign-in")
	if got, want := oastest.Required(status), oastest.AlwaysWrittenKeys(t, statusType); !slices.Equal(got, want) {
		t.Errorf("the status requires %v, but SignInStatus always writes %v", got, want)
	}
	properties, _ := status["properties"].(map[string]any)
	pending, _ := properties["pending"].(map[string]any)
	for _, key := range oastest.UnpublishedKeys(t, pending, signInType) {
		t.Errorf("the status's pending does not publish %q, which a login in progress writes", key)
	}
	if got, want := oastest.Required(pending), oastest.AlwaysWrittenKeys(t, signInType); !slices.Equal(got, want) {
		t.Errorf("pending requires %v, but SignIn always writes %v", got, want)
	}
	for _, op := range [][2]string{{http.MethodPost, "/provider-accounts/{ref}/sign-in"}, {http.MethodGet, "/provider-accounts/{ref}/sign-in/{id}"}, {http.MethodPost, "/provider-accounts/{ref}/sign-in/{id}/code"}} {
		if got, want := oastest.Required(docOf(op[0], op[1])), oastest.AlwaysWrittenKeys(t, signInType); !slices.Equal(got, want) {
			t.Errorf("%s %s requires %v, but SignIn always writes %v", op[0], op[1], got, want)
		}
	}
}
