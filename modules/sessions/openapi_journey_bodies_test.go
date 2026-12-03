// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/api/oas/oastest"
)

// journeyBodies are the journey operations whose answer the console reads: a session (one,
// the list, its turn checkpoints, its folder's git status), a registered folder (one, the
// list) and the provider-account sign-in flow (the accounts it starts from, the caller's own
// account it makes, and the sign-in itself). Each 2xx body is published with its schema, so
// the generated contract is not Record<string, never> there. typ is the Go type the handler
// writes, where this module writes it: the sign-in's body is written by the agent tools'
// module, which this one does not import, so its schema is checked for content only. The
// provider account reads and the caller's own account are a person's own accounts (P1, P2),
// Community rows; creating a shared provider account is Olivares AI Engineer and is checked in
// provider_account_api_openapi_test.go.
// journeyBody is one operation's 2xx body and the Go type its handler writes there (nil
// where another module writes it).
type journeyBody struct {
	method, pattern, status string
	typ                     reflect.Type
}

var journeyBodies = []journeyBody{
	{http.MethodGet, "/runs/{ref}", "200", reflect.TypeFor[runDTO]()},
	{http.MethodGet, "/runs", "200", reflect.TypeFor[listResponse[runDTO]]()},
	{http.MethodGet, "/runs/{ref}/checkpoints", "200", reflect.TypeFor[runCheckpointsDTO]()},
	{http.MethodGet, "/runs/{ref}/git", "200", reflect.TypeFor[runGitStatus]()},
	{http.MethodGet, "/workspaces/{ref}", "200", reflect.TypeFor[workspaceDTO]()},
	{http.MethodGet, "/workspaces", "200", reflect.TypeFor[listResponse[workspaceDTO]]()},
	{http.MethodGet, "/provider-accounts", "200", reflect.TypeFor[listResponse[providerAccountDTO]]()},
	{http.MethodGet, "/provider-accounts/mine", "200", reflect.TypeFor[listResponse[providerAccountDTO]]()},
	{http.MethodGet, "/provider-accounts/{ref}", "200", reflect.TypeFor[providerAccountDTO]()},
	{http.MethodPost, "/provider-accounts/mine", "200", reflect.TypeFor[providerAccountDTO]()},
	{http.MethodPost, "/provider-accounts/mine", "201", reflect.TypeFor[providerAccountDTO]()},
	{http.MethodGet, "/provider-accounts/{ref}/sign-in", "200", nil},
	{http.MethodPost, "/provider-accounts/{ref}/sign-in", "202", nil},
	{http.MethodGet, "/provider-accounts/{ref}/sign-in/{id}", "200", nil},
	{http.MethodPost, "/provider-accounts/{ref}/sign-in/{id}/code", "202", nil},
	{http.MethodDelete, "/provider-accounts/{ref}/sign-in/{id}", "200", nil},
}

// journeyBodySchema is the JSON schema the module publishes for an operation's status, or nil.
func journeyBodySchema(method, pattern, status string) map[string]any {
	doc, ok := (&Module{}).OperationDocumentation(method, pattern)
	if !ok {
		return nil
	}
	response, _ := doc.Responses[status].(map[string]any)
	content, _ := response["content"].(map[string]any)
	media, _ := content["application/json"].(map[string]any)
	schema, _ := media["schema"].(map[string]any)
	return schema
}

// schemaProperties is the properties a JSON object schema names.
func schemaProperties(schema map[string]any) map[string]any {
	properties, _ := schema["properties"].(map[string]any)
	return properties
}

// Every journey operation publishes a 2xx body with content: an object with the properties
// its handler writes, never the empty object the generated contract renders as
// Record<string, never>.
func TestEveryJourneyOperationPublishesItsBody(t *testing.T) {
	requireBodiesWithContent(t, journeyBodies)
}

// requireBodiesWithContent requires each operation's body to name properties.
func requireBodiesWithContent(t *testing.T, ops []journeyBody) {
	t.Helper()
	for _, op := range ops {
		schema := journeyBodySchema(op.method, op.pattern, op.status)
		if len(schemaProperties(schema)) == 0 {
			t.Errorf("%s %s %s publishes no body (%v): the generated contract reads Record<string, never> there", op.method, op.pattern, op.status, schema)
		}
	}
}

// The published body names every key the handler's Go type writes: the keys encoding/json
// writes for a value of it with every field set (oastest.Populated), and for a page every key
// of its row too. encoding/json is the oracle, not a second walk of the type's fields.
func TestEveryJourneyBodyNamesEveryFieldItsHandlerWrites(t *testing.T) {
	requireBodiesNameWhatTheyWrite(t, journeyBodies)
}

// requireBodiesNameWhatTheyWrite requires each operation's body to name every key its type
// writes, and a page's row every key of its first row.
func requireBodiesNameWhatTheyWrite(t *testing.T, ops []journeyBody) {
	t.Helper()
	for _, op := range ops {
		if op.typ == nil {
			continue
		}
		properties := schemaProperties(journeyBodySchema(op.method, op.pattern, op.status))
		for _, key := range oastest.WrittenKeys(t, op.typ) {
			if _, ok := properties[key]; !ok {
				t.Errorf("%s %s %s does not publish %q, which %s writes", op.method, op.pattern, op.status, key, op.typ)
			}
		}
		if _, isList := op.typ.FieldByName("Items"); !isList {
			continue
		}
		listed, _ := properties["items"].(map[string]any)
		row, _ := listed["items"].(map[string]any)
		rowProperties := schemaProperties(row)
		for _, key := range oastest.WrittenRowKeys(t, op.typ) {
			if _, ok := rowProperties[key]; !ok {
				t.Errorf("%s %s %s does not publish %q on an item, which %s writes", op.method, op.pattern, op.status, key, op.typ)
			}
		}
	}
}

// What the handlers really write: a registered folder, read alone and in the list, carries
// only keys its published body names.
func TestARegisteredFolderCarriesOnlyThePublishedFields(t *testing.T) {
	h := newHarness(t, New())
	admin := h.adminLogin()
	tenant := tenantHdr(h.createOrg(admin, "journey-bodies"))
	created := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": t.TempDir(), "name": "journey"}, tenant)
	ref, _ := created.body["workspace_ref"].(string)
	if created.code != http.StatusCreated || ref == "" {
		t.Fatalf("register = %d %s", created.code, created.raw)
	}
	published := func(method, pattern string, row bool) []string {
		properties := schemaProperties(journeyBodySchema(method, pattern, "200"))
		if row {
			listed, _ := properties["items"].(map[string]any)
			row, _ := listed["items"].(map[string]any)
			properties = schemaProperties(row)
		}
		names := make([]string, 0, len(properties))
		for name := range properties {
			names = append(names, name)
		}
		return names
	}
	check := func(what string, body map[string]any, names []string) {
		t.Helper()
		for key := range body {
			if !slices.Contains(names, key) {
				t.Errorf("%s carries %q, which its published body does not name", what, key)
			}
		}
	}
	one := h.do(http.MethodGet, "/v1/m/sessions/workspaces/"+ref, admin, tenant)
	if one.code != http.StatusOK {
		t.Fatalf("GET the folder = %d %s", one.code, one.raw)
	}
	check("GET /workspaces/{ref}", one.body, published(http.MethodGet, "/workspaces/{ref}", false))
	list := h.do(http.MethodGet, "/v1/m/sessions/workspaces", admin, tenant)
	if list.code != http.StatusOK {
		t.Fatalf("list the folders = %d %s", list.code, list.raw)
	}
	check("GET /workspaces", list.body, published(http.MethodGet, "/workspaces", false))
	var page struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal([]byte(list.raw), &page); err != nil || len(page.Items) == 0 {
		t.Fatalf("the folder list = %s (%v), want the registered folder", list.raw, err)
	}
	for _, item := range page.Items {
		check("an item of GET /workspaces", item, published(http.MethodGet, "/workspaces", true))
	}
}
