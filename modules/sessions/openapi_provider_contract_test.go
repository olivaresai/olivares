// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/olivaresai/olivares/modules/internal/oastest"
)

// publishedDocument is a committed OpenAPI document of the repository, as integrators read it.
func publishedDocument(t *testing.T, name string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "web", "openapi", name))
	if err != nil {
		t.Fatalf("read the published document: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func publishedOperation(t *testing.T, doc map[string]any, path, method string) map[string]any {
	t.Helper()
	paths := oastest.Map(t, doc["paths"], "paths")
	item, ok := paths[path].(map[string]any)
	if !ok {
		t.Fatalf("the published document has no %s", path)
	}
	return oastest.Map(t, item[method], method+" "+path)
}

// TestThePublishedProviderContractCreatesWhatTheEngineCreates: journey 5. The create body
// of the stable document is the engine's rule: an Ollama provider is made with its endpoint
// and no key (a key is refused), and every other kind needs its key. A client built from the
// document makes the provider the console makes. The whole document is held to the same rule
// in openapi_provider_contract_whole_licensed_test.go, placed with it (ci/edition-paths.tsv).
func TestThePublishedProviderContractCreatesWhatTheEngineCreates(t *testing.T) {
	checkPublishedProviderCreateBody(t, "openapi.json")
}

// checkPublishedProviderCreateBody holds the create body of the named committed document to
// the engine's rule.
func checkPublishedProviderCreateBody(t *testing.T, name string) {
	t.Helper()
	op := publishedOperation(t, publishedDocument(t, name), "/v1/m/sessions/providers", "post")
	body := oastest.Map(t, oastest.Map(t, oastest.Map(t, op["requestBody"], "requestBody")["content"], "content")["application/json"], "json")["schema"]
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatalf("the published create body is no JSON Schema: %v", err)
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		t.Fatalf("resolve the published create body: %v", err)
	}
	for _, c := range []struct {
		name  string
		body  string
		valid bool
	}{
		{"a local Ollama endpoint, no key", `{"kind":"ollama","display_name":"local","base_url":"http://127.0.0.1:11434"}`, true},
		{"an Ollama endpoint with a key", `{"kind":"ollama","display_name":"local","base_url":"http://127.0.0.1:11434","api_key":"not-taken-here"}`, false},
		{"an Ollama endpoint without its address", `{"kind":"ollama","display_name":"local"}`, false},
		{"an Anthropic key", `{"kind":"anthropic","display_name":"work","api_key":"anthropic-test-value"}`, true},
		{"an organization Anthropic key", `{"kind":"anthropic","display_name":"org","api_key":"anthropic-test-value","organization":true}`, true},
		{"an organization Anthropic key created closed", `{"kind":"anthropic","display_name":"org-closed","api_key":"anthropic-test-value","organization":true,"shared":false}`, true},
		{"Anthropic without its key", `{"kind":"anthropic","display_name":"work"}`, false},
		{"a kind the engine does not know", `{"kind":"mistral","display_name":"x"}`, false},
	} {
		var instance any
		if err := json.Unmarshal([]byte(c.body), &instance); err != nil {
			t.Fatal(err)
		}
		if err := resolved.Validate(instance); (err == nil) != c.valid {
			t.Errorf("%s: valid=%v (%v), want valid=%v", c.name, err == nil, err, c.valid)
		}
	}
}

// TestThePublishedProviderReadsAreTheEngines: the list publishes the four reads of its
// handler, the vendor presets the console reads are in the stable document beside the
// providers, and a record's kind, state and probe outcome are the engine's closed sets.
func TestThePublishedProviderReadsAreTheEngines(t *testing.T) {
	doc := publishedDocument(t, "openapi.json")
	list := publishedOperation(t, doc, "/v1/m/sessions/providers", "get")
	var params []string
	for _, p := range list["parameters"].([]any) {
		if p := p.(map[string]any); p["in"] == "query" {
			params = append(params, p["name"].(string))
		}
	}
	if got := oastest.Strings(toAny(params)); !reflect.DeepEqual(got, []string{"cursor", "kind", "limit", "state"}) {
		t.Errorf("the provider list publishes the query parameters %v, want cursor, kind, limit and state", got)
	}
	publishedOperation(t, doc, "/v1/m/sessions/provider-presets", "get")

	record := providerRecordSchema()
	props := oastest.Map(t, record["properties"], "record properties")
	for field, want := range map[string][]string{
		"kind":        sessionsProviderKinds,
		"state":       {ProviderRecordActive, ProviderRecordRevoked, ProviderRecordDisabled},
		"probe_state": {ProbeNever, ProbeOK, ProbeRefused, ProbeUnreachable},
	} {
		got := oastest.Strings(oastest.Map(t, props[field], field)["enum"])
		if !reflect.DeepEqual(got, oastest.Strings(toAny(want))) {
			t.Errorf("the record publishes %s as %v, want the engine's %v", field, got, want)
		}
	}
}

func toAny(values []string) []any {
	out := make([]any, len(values))
	for i, v := range values {
		out[i] = v
	}
	return out
}
