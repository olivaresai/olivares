// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"encoding/json"
	"sort"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
)

// paidBetaModule stands in for a module that modules.json places above Community
// (finops is Business). Its route is described by the licensed build's beta document and by
// no Community one. Like betaTestModule, it is only registered: no handler runs.
type paidBetaModule struct{}

func (paidBetaModule) APINamespace() string { return "finops" }
func (paidBetaModule) Permissions() []auth.Permission {
	return []auth.Permission{"finops:spend:read"}
}

func (paidBetaModule) APIRoutes(reg api.RouteRegistrar) {
	reg.Handle("GET", "/spend", "finops:spend:read", nil)
}

// canonicalJSON is v as JSON with its keys in order, so two documents compare as the bytes
// a client reads, whatever Go types built them.
func canonicalJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	canonical, err := json.Marshal(decoded)
	if err != nil {
		t.Fatal(err)
	}
	return string(canonical)
}

// operationKeys lists "METHOD path" for the operations of a document, for a failure message.
func operationKeys(t *testing.T, canonical string) map[string]bool {
	t.Helper()
	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal([]byte(canonical), &doc); err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	for path, item := range doc.Paths {
		for method := range item {
			keys[strings.ToUpper(method)+" "+path] = true
		}
	}
	return keys
}

// onlyIn names up to ten operations the first document has and the second lacks.
func onlyIn(t *testing.T, first, second string) []string {
	t.Helper()
	other := operationKeys(t, second)
	var names []string
	for key := range operationKeys(t, first) {
		if !other[key] {
			names = append(names, key)
		}
	}
	sort.Strings(names)
	return names[:min(len(names), 10)]
}

// TestServedOpenAPIIsTheBuildsPublishedDocument holds what a running server answers at
// GET /openapi.json and GET /openapi.beta.json to what the same build prints with
// `olivares openapi` (the committed web/openapi documents, the web client and the SDKs are
// generated from that): the Community build serves the Community projection of both, the
// licensed build serves them whole. A Community server that described every paid operation,
// its schemas and its strings told a caller what the published Community document does not.
func TestServedOpenAPIIsTheBuildsPublishedDocument(t *testing.T) {
	h := newHarness(t, betaTestModule{}, paidBetaModule{})

	for _, tc := range []struct {
		name, route string
		whole       map[string]any
		paid, free  string
	}{
		{"stable", "/openapi.json", api.OpenAPIDocument(), "/v1/console/sso/test", "/v1/agents"},
		{"beta", "/openapi.beta.json", api.ModuleOpenAPIDocument([]api.Module{betaTestModule{}, paidBetaModule{}}),
			"/v1/m/finops/spend", "/v1/m/demoapi/things"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			served := decodeDoc(t, rawGet(h, tc.route, "", nil))
			got, want, whole := canonicalJSON(t, served), canonicalJSON(t, publishedForBuild(tc.whole)), canonicalJSON(t, tc.whole)
			if got != want {
				t.Errorf("%s is not this build's published document: %d bytes against %d; "+
					"served has operations the published one lacks: %v; lacks ones it has: %v",
					tc.route, len(got), len(want), onlyIn(t, got, want), onlyIn(t, want, got))
			}
			paths := served["paths"].(map[string]any)
			if _, ok := paths[tc.free]; !ok {
				t.Errorf("%s does not describe %s, which every build serves", tc.route, tc.free)
			}
			if _, ok := paths[tc.paid]; ok != buildPublishesPaid {
				t.Errorf("%s describes %s = %v; this build publishes paid operations = %v", tc.route, tc.paid, ok, buildPublishesPaid)
			}
			// The two builds differ here, so the equality above cannot pass on a document the
			// projection leaves alone.
			if (got == whole) != buildPublishesPaid {
				t.Errorf("%s equals the whole document = %v; this build publishes paid operations = %v", tc.route, got == whole, buildPublishesPaid)
			}
		})
	}
}
