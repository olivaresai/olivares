// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// Creating a shared provider account is Olivares AI Engineer (core/api edition_routes.go,
// shared_providers; its handler in provider_account_api.go, P5, as this file is): it publishes
// its 201 with the body providerAccountDTO writes, says it is an Engineer feature, and publishes
// the 403 edition_required a Community build answers, with the shared Error schema.
func TestCreatingASharedProviderAccountSaysItsEdition(t *testing.T) {
	create := []journeyBody{{http.MethodPost, "/provider-accounts", "201", reflect.TypeFor[providerAccountDTO]()}}
	requireBodiesWithContent(t, create)
	requireBodiesNameWhatTheyWrite(t, create)
	doc, _ := (&Module{}).OperationDocumentation(http.MethodPost, "/provider-accounts")
	if got := doc.Extensions["x-olivares-edition"]; got != "engineer" {
		t.Errorf("x-olivares-edition = %v, want engineer", got)
	}
	created, _ := doc.Responses["201"].(map[string]any)
	if description, _ := created["description"].(string); !strings.Contains(description, "Olivares AI Engineer") {
		t.Errorf("the 201 says %q, want it to name Olivares AI Engineer", description)
	}
	refusal, _ := doc.Responses["403"].(map[string]any)
	description, _ := refusal["description"].(string)
	content, _ := refusal["content"].(map[string]any)
	media, _ := content["application/json"].(map[string]any)
	schema, _ := media["schema"].(map[string]any)
	if !strings.Contains(description, "edition_required") || schema["$ref"] != "#/components/schemas/Error" {
		t.Errorf("the 403 = %v, want edition_required with the shared Error schema", refusal)
	}
}
