// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api/oas"
	"github.com/olivaresai/olivares/core/model"
)

// The schemas the console types its people and administration pages from are published as
// their handlers write them: at every level of the answer, the published properties are the
// fields the Go type writes, and the required names are the ones it always writes. A field the
// type adds, drops or stops always writing fails here, before it reaches a person as an empty
// cell in a console typed from the contract.
func TestTheConsoleReadsArePublishedAsTheirHandlersWriteThem(t *testing.T) {
	doc := OpenAPIDocument()
	schemas := docAt(doc, "components", "schemas").(map[string]any)
	for _, c := range []struct {
		schema  string
		derived map[string]any
		// published only: names an earlier document published that the type never writes.
		published []string
		// written only: fields of the type no handler sets, so no answer carries them.
		written []string
	}{
		{"RosterMember", oas.SchemaFor[rosterMemberDTO](), nil, nil},
		{"User", oas.SchemaFor[UserDTO](), nil, nil},
		{"Token", oas.SchemaFor[TokenDTO](), nil, nil},
		{"Workspace", oas.SchemaFor[WorkspaceDTO](), nil, nil},
		{"Invite", oas.SchemaFor[InviteDTO](), nil, nil},
		{"SecretsList", oas.SchemaFor[secretsListDTO](), nil, nil},
		{"SetupStatus", oas.SchemaFor[setupStatusDTO](), nil, nil},
		{"HealthSummary", oas.SchemaFor[healthSummaryDTO](), nil, nil},
		{"KeyCustody", oas.SchemaFor[KeyCustodyInfo](), nil, nil},
		{"BusSnapshot", oas.SchemaFor[busSnapshotDTO](), nil, nil},
		{"EffectiveConfigResponse", oas.SchemaFor[effectiveConfigResponse](), nil, nil},
		{"SSOConfig", oas.SchemaFor[ssoConfigDTO](), nil, nil},
		{"ConnectorInfo", oas.SchemaFor[ConnectorInfo](), nil, nil},
		{"SourceRosterEntry", oas.SchemaFor[SourceRosterEntry](), nil, nil},
		{"SourceApplyResult", oas.SchemaFor[SourceApplyResult](), nil, nil},
		{"ConnectorApplyResult", oas.SchemaFor[SourceApplyResult](), nil, nil},
		{"SourceReloadReport", oas.SchemaFor[SourceReloadReport](), nil, nil},
		{"LicenseStatus", oas.SchemaFor[LicenseStatus](),
			[]string{".holder", ".valid"},
			// EDITIONS.md rule 6: no edition counts people; the type keeps the four fields of an
			// earlier answer and nothing sets them (license.go).
			[]string{".active_users", ".active_users_capped", ".seat_limit", ".seat_limited"}},
	} {
		published, _ := schemas[c.schema].(map[string]any)
		if published == nil {
			t.Errorf("%s is not published", c.schema)
			continue
		}
		got, want := objectShapes(schemas, published, ""), objectShapes(schemas, c.derived, "")
		if len(want) == 0 {
			t.Fatalf("%s: the type gave no object; this comparison would pass vacuously", c.schema)
		}
		for path, w := range want {
			g, ok := got[path]
			if !ok {
				t.Errorf("%s%s: the handler writes an object the contract does not publish: %v", c.schema, path, w.properties)
				continue
			}
			if d := missing(w.properties, g.properties, c.written, path); len(d) > 0 {
				t.Errorf("%s%s: the handler writes %v and the contract does not publish them", c.schema, path, d)
			}
			if d := missing(g.properties, w.properties, c.published, path); len(d) > 0 {
				t.Errorf("%s%s: the contract publishes %v and the handler never writes them", c.schema, path, d)
			}
			if !slices.Equal(g.required, w.required) {
				t.Errorf("%s%s requires %v; the handler always writes %v", c.schema, path, g.required, w.required)
			}
		}
	}
}

// The routes the console calls on these schemas answer with the status and body their handlers
// write: enabling or disabling an account answers the account, rotating a token answers 201 with
// the new token and the one it revoked, a grant answers the membership, a resent invitation the
// invitation's handle, and removing the license its status after the removal.
func TestTheConsoleWritesPublishTheAnswerTheirHandlersSend(t *testing.T) {
	doc := OpenAPIDocument()
	for _, c := range []struct {
		path, method, status, ref string
		required                  []string
	}{
		{"/v1/users/{id}/enable", "post", "200", "User", nil},
		{"/v1/users/{id}/disable", "post", "200", "User", nil},
		{"/v1/tokens", "post", "201", "", []string{"id", "name", "token"}},
		{"/v1/tokens/{id}/rotate", "post", "201", "", []string{"id", "name", "revoked_id", "token"}},
		{"/v1/memberships", "post", "201", "Membership", nil},
		{"/v1/invites/{id}/resend", "post", "202", "InviteHandle", nil},
		{"/v1/console/license", "delete", "200", "LicenseStatus", nil},
	} {
		schema, _ := docAt(doc, "paths", c.path, c.method, "responses", c.status, "content", "application/json", "schema").(map[string]any)
		if schema == nil {
			t.Errorf("%s %s publishes no %s JSON answer", strings.ToUpper(c.method), c.path, c.status)
			continue
		}
		if c.ref != "" {
			if got := schema["$ref"]; got != "#/components/schemas/"+c.ref {
				t.Errorf("%s %s %s answers %v; want the %s schema", strings.ToUpper(c.method), c.path, c.status, got, c.ref)
			}
			continue
		}
		if got := schemaRequiredNames(schema["required"]); !slices.Equal(got, c.required) {
			t.Errorf("%s %s %s requires %v; the handler always writes %v", strings.ToUpper(c.method), c.path, c.status, got, c.required)
		}
	}
	// A grant and an onboarding answer the same membership; the onboarding's invitation is the
	// handle a resend answers.
	onboard := docAt(doc, "components", "schemas", "OnboardResult", "properties").(map[string]any)
	for name, ref := range map[string]string{"membership": "Membership", "invite": "InviteHandle"} {
		if got := docAt(onboard, name, "$ref"); got != "#/components/schemas/"+ref {
			t.Errorf("OnboardResult.%s is %v; want the %s schema", name, got, ref)
		}
	}
	membership := oas.SchemaFor[struct {
		ID     string `json:"id"`
		UserID string `json:"user_id"`
		Tenant string `json:"tenant"`
		Role   string `json:"role"`
	}]()
	if got, want := schemaRequiredNames(docAt(doc, "components", "schemas", "Membership", "required")), schemaRequiredNames(membership["required"]); !slices.Equal(got, want) {
		t.Errorf("Membership requires %v; membershipBody always writes %v", got, want)
	}
	confined := model.Membership{UserID: model.NewID(), TargetTenantID: "acme", Role: "viewer", WorkspaceID: model.NewID()}
	confined.ID = model.NewID()
	for _, key := range slices.Sorted(maps.Keys(membershipBody(confined))) {
		if docAt(doc, "components", "schemas", "Membership", "properties", key) == nil {
			t.Errorf("membershipBody writes %q and the Membership schema does not publish it", key)
		}
	}
}

// objectShape is one object of a schema: its property names and its required names, sorted.
type objectShape struct {
	properties, required []string
}

// objectShapes maps each object of a schema, by its path of properties, list rows and nullable
// alternatives, to its shape; a reference is followed into the document's components.
func objectShapes(components map[string]any, v any, path string) map[string]objectShape {
	out := map[string]objectShape{}
	s, _ := v.(map[string]any)
	for depth := 0; s != nil && s["$ref"] != nil && depth < 8; depth++ {
		name := strings.TrimPrefix(s["$ref"].(string), "#/components/schemas/")
		s, _ = components[name].(map[string]any)
	}
	if s == nil {
		return out
	}
	if props, ok := s["properties"].(map[string]any); ok {
		out[path] = objectShape{slices.Sorted(maps.Keys(props)), schemaRequiredNames(s["required"])}
		for name, p := range props {
			maps.Copy(out, objectShapes(components, p, path+"."+name))
		}
	}
	if alternatives, ok := s["anyOf"].([]any); ok {
		for _, a := range alternatives {
			maps.Copy(out, objectShapes(components, a, path))
		}
	}
	maps.Copy(out, objectShapes(components, s["items"], path+"[]"))
	if extra, ok := s["additionalProperties"].(map[string]any); ok {
		maps.Copy(out, objectShapes(components, extra, path+"{}"))
	}
	return out
}

// missing is the names of a that b lacks, leaving out the known ones (each written as its
// object's path and the name, ".holder" for a top-level one).
func missing(a, b, known []string, path string) []string {
	var out []string
	for _, name := range a {
		if !slices.Contains(b, name) && !slices.Contains(known, path+"."+name) {
			out = append(out, name)
		}
	}
	return out
}
