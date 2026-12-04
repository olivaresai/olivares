// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/olivaresai/olivares/core/api/oas/oastest"
)

// The stable journey operations of this module beyond the runs, folders and accounts (provider
// profiles and providers) publish every success their handlers answer, each with the body the
// handler's Go type writes: a create answers 201, never the generic 200, and no body is the
// empty object. Usage, an Olivares AI Engineer feature, is checked in openapi_run_usage_test.go,
// placed with its handler.
func TestTheStableProviderOperationsPublishTheirBodies(t *testing.T) {
	profile := []reflect.Type{reflect.TypeFor[providerProfileDTO]()}
	record := []reflect.Type{reflect.TypeFor[providerRecordDTO]()}
	oastest.CheckOperations(t, (&Module{}).OperationDocumentation, []oastest.Operation{
		{Method: http.MethodGet, Pattern: "/provider-profiles", Bodies: map[string][]reflect.Type{"200": {reflect.TypeFor[listResponse[providerProfileDTO]]()}}},
		{Method: http.MethodPost, Pattern: "/provider-profiles", Bodies: map[string][]reflect.Type{"201": profile}},
		{Method: http.MethodGet, Pattern: "/provider-profiles/readiness", Bodies: map[string][]reflect.Type{"200": {reflect.TypeFor[struct {
			Tools []toolReadinessDTO `json:"tools"`
		}]()}}},
		{Method: http.MethodGet, Pattern: "/provider-profiles/resolve", Bodies: map[string][]reflect.Type{"200": {reflect.TypeFor[resolvePreviewResponse]()}}},
		{Method: http.MethodPost, Pattern: "/provider-profiles/resolve", Bodies: map[string][]reflect.Type{"200": {reflect.TypeFor[resolveProfileResponse]()}}},
		{Method: http.MethodGet, Pattern: "/provider-profiles/{ref}", Bodies: map[string][]reflect.Type{"200": profile}},
		{Method: http.MethodPatch, Pattern: "/provider-profiles/{ref}", Bodies: map[string][]reflect.Type{"200": profile}},
		{Method: http.MethodPost, Pattern: "/provider-profiles/{ref}/retire", Bodies: map[string][]reflect.Type{"200": profile}},
		{Method: http.MethodGet, Pattern: "/provider-profiles/{ref}/configuration", Bodies: map[string][]reflect.Type{"200": {reflect.TypeFor[providerProfileConfigurationDTO]()}}},
		{Method: http.MethodGet, Pattern: "/provider-profiles/{ref}/host-tools", Bodies: map[string][]reflect.Type{"200": {reflect.TypeFor[SessionHostTools]()}}},
		{Method: http.MethodGet, Pattern: "/provider-profiles/{ref}/launch-readiness", Bodies: map[string][]reflect.Type{"200": {reflect.TypeFor[SessionLaunchReadiness]()}}},
		{Method: http.MethodGet, Pattern: "/provider-profiles/{ref}/models", Bodies: map[string][]reflect.Type{"200": {reflect.TypeFor[ProfileModelCatalog]()}}},
		{Method: http.MethodGet, Pattern: "/providers", Bodies: map[string][]reflect.Type{"200": {reflect.TypeFor[listResponse[providerRecordDTO]]()}}},
		{Method: http.MethodPost, Pattern: "/providers", Bodies: map[string][]reflect.Type{"201": record}},
		{Method: http.MethodGet, Pattern: "/providers/{ref}", Bodies: map[string][]reflect.Type{"200": record}},
		{Method: http.MethodPatch, Pattern: "/providers/{ref}", Bodies: map[string][]reflect.Type{"200": record}},
		{Method: http.MethodPost, Pattern: "/providers/{ref}/test", Bodies: map[string][]reflect.Type{"200": record}},
		{Method: http.MethodPost, Pattern: "/providers/{ref}/revoke", Bodies: map[string][]reflect.Type{"200": record}},
	})
}
