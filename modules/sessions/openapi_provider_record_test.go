// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/modules/internal/oastest"
)

// The provider record every provider route answers with publishes the closed values the engine
// writes, so a console types its kind, state and connection test from the contract, and the
// create body says what the handler reads: every kind it accepts, the organization key, and an
// Ollama endpoint that takes no key.
func TestThePublishedProviderRecordCarriesTheValuesTheEngineWrites(t *testing.T) {
	enum := func(t *testing.T, schema map[string]any) []string {
		t.Helper()
		var names []string
		for _, v := range schema["enum"].([]any) {
			names = append(names, v.(string))
		}
		return names
	}
	for _, kind := range sessionsProviderKinds {
		if got, err := normalizeProviderKind(kind); err != nil || got != kind {
			t.Errorf("the published kind %q is not one the engine accepts: %q, %v", kind, got, err)
		}
	}
	for _, read := range []struct{ method, pattern, status string }{
		{http.MethodGet, "/providers", "200"},
		{http.MethodPost, "/providers", "201"},
		{http.MethodGet, "/providers/{ref}", "200"},
		{http.MethodPatch, "/providers/{ref}", "200"},
		{http.MethodPost, "/providers/{ref}/test", "200"},
		{http.MethodPost, "/providers/{ref}/revoke", "200"},
	} {
		responses, ok := sessionsResponses(read.method, read.pattern)
		if !ok {
			t.Fatalf("%s %s publishes no responses", read.method, read.pattern)
		}
		record := sessionsJSONBodyOf(t, responses[read.status])
		if read.pattern == "/providers" && read.method == http.MethodGet {
			record = sessionsItemsOf(record)
		}
		properties := record["properties"].(map[string]any)
		object := func(name string) map[string]any { return properties[name].(map[string]any) }
		if got := enum(t, object("kind")); !slices.Equal(got, sessionsProviderKinds) {
			t.Errorf("%s %s kind = %v, want %v", read.method, read.pattern, got, sessionsProviderKinds)
		}
		if got, want := enum(t, object("state")), []string{ProviderRecordActive, ProviderRecordDisabled, ProviderRecordRevoked}; !slices.Equal(got, want) {
			t.Errorf("%s %s state = %v, want %v", read.method, read.pattern, got, want)
		}
		if got, want := enum(t, object("probe_state")), []string{ProbeNever, ProbeOK, ProbeRefused, ProbeUnreachable}; !slices.Equal(got, want) {
			t.Errorf("%s %s probe_state = %v, want %v", read.method, read.pattern, got, want)
		}
	}

	create := sessionsCreateProviderSchema()
	properties := create["properties"].(map[string]any)
	if got := enum(t, properties["kind"].(map[string]any)); !slices.Equal(got, sessionsProviderKinds) {
		t.Errorf("the create body's kind = %v, want every kind the engine accepts %v", got, sessionsProviderKinds)
	}
	if organization, _ := properties["organization"].(map[string]any); organization["type"] != "boolean" {
		t.Errorf("the create body does not publish organization, which the handler reads: %v", properties["organization"])
	}
	if slices.Contains(oastest.Strings(create["required"]), "api_key") {
		t.Error("the create body requires api_key, which an Ollama provider refuses")
	}
	var listed []string
	for _, param := range sessionsParameters(http.MethodGet, "/providers") {
		listed = append(listed, param["name"].(string))
	}
	if want := []string{"state", "kind", "limit", "cursor"}; !slices.Equal(listed, want) {
		t.Errorf("GET /providers publishes the query %v, want what its handler reads %v", listed, want)
	}
	if patch := sessionsPatchProviderSchema()["properties"].(map[string]any); patch["shared"] == nil {
		t.Error("the change body does not publish shared, which the handler reads")
	}
}
