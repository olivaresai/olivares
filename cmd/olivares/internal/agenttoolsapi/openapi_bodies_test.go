// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/olivaresai/olivares/core/api/oas/oastest"
)

// The stable installation and sign-in operations publish every success their handlers
// answer, each naming every key the handler's Go type writes: the job, a login in progress,
// the tool's login status, and the stopped login's acknowledgement.
func TestTheInstallAndSignInOperationsPublishTheirBodies(t *testing.T) {
	signIn := []reflect.Type{reflect.TypeFor[SignIn]()}
	oastest.CheckOperations(t, (&Module{}).OperationDocumentation, []oastest.Operation{
		{Method: http.MethodPost, Pattern: "/installs", Bodies: map[string][]reflect.Type{"202": {reflect.TypeFor[Job]()}}},
		{Method: http.MethodGet, Pattern: "/updates", Bodies: map[string][]reflect.Type{"200": {reflect.TypeFor[ToolUpdate]()}}},
		{Method: http.MethodPost, Pattern: "/updates", Bodies: map[string][]reflect.Type{"202": {reflect.TypeFor[Job]()}}},
		{Method: http.MethodGet, Pattern: "/sign-in", Bodies: map[string][]reflect.Type{"200": {reflect.TypeFor[SignInStatus]()}}},
		{Method: http.MethodPost, Pattern: "/sign-in", Bodies: map[string][]reflect.Type{"202": signIn}},
		{Method: http.MethodGet, Pattern: "/sign-in/{id}", Bodies: map[string][]reflect.Type{"200": signIn}},
		{Method: http.MethodPost, Pattern: "/sign-in/{id}/code", Bodies: map[string][]reflect.Type{"202": signIn}},
		{Method: http.MethodDelete, Pattern: "/sign-in/{id}", Bodies: map[string][]reflect.Type{"200": {reflect.TypeFor[struct {
			OK bool `json:"ok"`
		}]()}}},
	})
}
