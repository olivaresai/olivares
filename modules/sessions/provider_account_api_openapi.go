// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"maps"
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/api/oas"
)

// provider_account_api_openapi.go documents creating a shared provider account, an Olivares AI
// Engineer feature (core/api edition_routes.go, shared_providers) whose handler is in
// provider_account_api.go. It is placed with it (ci/edition-paths.tsv, provider_account_api*,
// P5) and adds itself to sessionsPlacedOperations, so no Community file names it.

func init() {
	sessionsPlacedOperations = append(sessionsPlacedOperations, sessionsSharedProviderAccountCreate)
}

// sessionsSharedProviderAccountCreate is POST /provider-accounts: the 201 with the account the
// engine made, described as an Olivares AI Engineer feature, and the 403 edition_required a
// Community build answers, over the responses the Community documentation built.
func sessionsSharedProviderAccountCreate(method, pattern string, responses map[string]any) (map[string]any, map[string]any, bool) {
	if method != http.MethodPost || pattern != "/provider-accounts" {
		return nil, nil, false
	}
	if responses == nil {
		responses = api.GenericModuleResponses()
	}
	responses = maps.Clone(responses)
	delete(responses, "200")
	responses["201"] = oas.JSONRespSchema("An Olivares AI Engineer feature (preparing a person's own account with owner_id is Olivares AI Business): the provider account, and the home the engine built for it", oas.SchemaFor[providerAccountDTO]())
	responses["403"] = oas.JSONRespSchema("The caller lacks the permission, or the edition does not hold it: edition_required, with error.edition and error.capability naming the edition that does (shared_providers, Olivares AI Engineer; prepared-providers, Olivares AI Business).", oas.Obj("$ref", "#/components/schemas/Error"))
	return responses, map[string]any{"x-olivares-edition": "engineer"}, true
}
