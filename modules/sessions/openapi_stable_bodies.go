// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
)

// openapi_stable_bodies.go publishes the bodies of the stable provider profile and provider
// routes, from the Go types their handlers write (oas.SchemaFor), and the success
// status each handler answers: a create answers 201, never the generic 200.

// sessionsStableBodyResponses is the responses object of the provider profile and provider
// routes this file owns.
func sessionsStableBodyResponses(method, pattern string) (map[string]any, bool) {
	profile := oas.SchemaFor[providerProfileDTO]()
	record := sessionsProviderRecordSchema()
	responses := api.GenericModuleResponses()
	created := func(description string, schema map[string]any) {
		delete(responses, "200")
		responses["201"] = oas.JSONRespSchema(description, schema)
	}
	switch method + " " + pattern {
	case http.MethodGet + " /provider-profiles":
		responses["200"] = oas.JSONRespSchema("A page of the provider profiles", sessionsListSchema(profile))
	case http.MethodPost + " /provider-profiles":
		created("The provider profile made", profile)
	case http.MethodGet + " /provider-profiles/readiness":
		responses["200"] = oas.JSONRespSchema("Whether each coding tool has something to run on", oas.SchemaFor[struct {
			Tools []toolReadinessDTO `json:"tools"`
		}]())
	case http.MethodGet + " /provider-profiles/resolve":
		responses["200"] = oas.JSONRespSchema("What a new session of the tool would run on; nothing is made", oas.SchemaFor[resolvePreviewResponse]())
	case http.MethodPost + " /provider-profiles/resolve":
		responses["200"] = oas.JSONRespSchema("The profile a new session of the tool runs on, reused or made", oas.SchemaFor[resolveProfileResponse]())
	case http.MethodGet + " /provider-profiles/{ref}", http.MethodPatch + " /provider-profiles/{ref}", http.MethodPost + " /provider-profiles/{ref}/retire":
		responses["200"] = oas.JSONRespSchema("The provider profile", profile)
	case http.MethodGet + " /provider-profiles/{ref}/configuration":
		responses["200"] = oas.JSONRespSchema("The provider profile's configuration", oas.SchemaFor[providerProfileConfigurationDTO]())
	case http.MethodGet + " /providers":
		responses["200"] = oas.JSONRespSchema("A page of the provider records, without their keys", sessionsListSchema(record))
	case http.MethodPost + " /providers":
		created("The provider record made, without its key", record)
	case http.MethodGet + " /providers/{ref}", http.MethodPatch + " /providers/{ref}", http.MethodPost + " /providers/{ref}/test", http.MethodPost + " /providers/{ref}/revoke":
		responses["200"] = oas.JSONRespSchema("The provider record, without its key", record)
	default:
		return nil, false
	}
	return responses, true
}

// providerRecordSchema aliases sessionsProviderRecordSchema for the provider contract tests.
func providerRecordSchema() map[string]any {
	return sessionsProviderRecordSchema()
}
