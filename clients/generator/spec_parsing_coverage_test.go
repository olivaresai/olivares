// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLoadValidationErrorsAndAllowedPathItemFields(t *testing.T) {
	t.Run("missing file returns error", func(t *testing.T) {
		if _, err := load(filepath.Join(t.TempDir(), "does-not-exist.json")); err == nil {
			t.Fatal("expected error for missing file, got nil")
		}
	})

	cases := []struct {
		name    string
		raw     string
		wantErr string
	}{
		{
			name:    "invalid json",
			raw:     `{not json`,
			wantErr: "parse ",
		},
		{
			name:    "missing openapi field",
			raw:     `{"info":{"version":"v1"},"paths":{"/healthz":{"get":{"summary":"ok"}}}}`,
			wantErr: "not an OpenAPI document",
		},
		{
			name:    "missing info version",
			raw:     `{"openapi":"3.1.0","info":{"title":"t"},"paths":{"/healthz":{"get":{"summary":"ok"}}}}`,
			wantErr: "not an OpenAPI document",
		},
		{
			name:    "empty paths map",
			raw:     `{"openapi":"3.1.0","info":{"version":"v1"},"paths":{}}`,
			wantErr: "not an OpenAPI document",
		},
		{
			name:    "path without leading slash",
			raw:     `{"openapi":"3.1.0","info":{"version":"v1"},"paths":{"v1/items":{"get":{"summary":"ok"}}}}`,
			wantErr: "must start with /",
		},
		{
			name:    "malformed operation object",
			raw:     `{"openapi":"3.1.0","info":{"version":"v1"},"paths":{"/v1/items":{"get":"not-an-object"}}}`,
			wantErr: "parse get /v1/items",
		},
		{
			name:    "unsupported sdk family",
			raw:     `{"openapi":"3.1.0","info":{"version":"v1"},"paths":{"/v1/items":{"get":{"summary":"ok","x-olivares-sdk-family":"unknown-family"}}}}`,
			wantErr: "unsupported x-olivares-sdk-family",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "spec.json")
			if err := os.WriteFile(p, []byte(tc.raw), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := load(p)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("load() err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}

	t.Run("standard path-item metadata and x- extensions are allowed", func(t *testing.T) {
		raw := `{
			"openapi": "3.1.0",
			"info": {"version": "v1"},
			"paths": {
				"/v1/items": {
					"summary": "Items resource",
					"description": "Manages items",
					"parameters": [],
					"servers": [],
					"x-custom-tag": true,
					"get": {"summary": "List items", "x-stability": "stable"}
				}
			}
		}`
		p := filepath.Join(t.TempDir(), "spec.json")
		if err := os.WriteFile(p, []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		doc, err := load(p)
		if err != nil {
			t.Fatalf("load() unexpected error: %v", err)
		}
		if len(doc.Operations) != 1 || doc.Operations[0].Path != "/v1/items" {
			t.Errorf("operations = %+v", doc.Operations)
		}
	})
}

func TestLoadUnionVersionMismatchAndSpecHashRotation(t *testing.T) {
	writeDoc := func(t *testing.T, name, version, summary string) string {
		t.Helper()
		raw := fmt.Sprintf(
			`{"openapi":"3.1.0","info":{"version":%q},"paths":{"/v1/%s":{"get":{"summary":%q,"x-stability":"stable"}}}}`,
			version, name, summary,
		)
		p := filepath.Join(t.TempDir(), name+".json")
		if err := os.WriteFile(p, []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	t.Run("rejects beta major version mismatch", func(t *testing.T) {
		stable := writeDoc(t, "stable", "v1", "Stable route")
		beta := writeDoc(t, "beta", "v2", "Beta route")
		_, err := loadUnion(stable, beta)
		if err == nil || !strings.Contains(err.Error(), "differs from stable") {
			t.Fatalf("loadUnion() err = %v, want major version mismatch error", err)
		}
	})

	t.Run("rotates SpecHash when either stable or beta changes", func(t *testing.T) {
		stable1 := writeDoc(t, "stable", "v1", "Stable one")
		stable2 := writeDoc(t, "stable", "v1", "Stable two")
		beta1 := writeDoc(t, "beta", "v1", "Beta one")
		beta2 := writeDoc(t, "beta", "v1", "Beta two")

		u11, err := loadUnion(stable1, beta1)
		if err != nil {
			t.Fatal(err)
		}
		u21, err := loadUnion(stable2, beta1)
		if err != nil {
			t.Fatal(err)
		}
		u12, err := loadUnion(stable1, beta2)
		if err != nil {
			t.Fatal(err)
		}
		if u11.SpecHash == u21.SpecHash {
			t.Errorf("SpecHash did not rotate on stable change: %s", u11.SpecHash)
		}
		if u11.SpecHash == u12.SpecHash {
			t.Errorf("SpecHash did not rotate on beta change: %s", u11.SpecHash)
		}
	})
}

func TestValidateCommentTextAndPathAndContentType(t *testing.T) {
	t.Run("validateCommentText", func(t *testing.T) {
		cases := []struct {
			name    string
			text    string
			wantErr bool
		}{
			{name: "clean text", text: "List active items (v1).", wantErr: false},
			{name: "empty text", text: "", wantErr: false},
			{name: "triple quote", text: `bad """ text`, wantErr: true},
			{name: "block comment end", text: "bad */ text", wantErr: true},
			{name: "backtick", text: "bad `text`", wantErr: true},
			{name: "template interpolation", text: "bad ${expr}", wantErr: true},
			{name: "backslash", text: `bad \ escape`, wantErr: true},
			{name: "newline", text: "line1\nline2", wantErr: true},
			{name: "carriage return", text: "line1\rline2", wantErr: true},
			{name: "nul control char", text: "bad\x00char", wantErr: true},
			{name: "tab control char", text: "bad\tchar", wantErr: true},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				err := validateCommentText("GET", "/v1/test", "summary", tc.text)
				if (err != nil) != tc.wantErr {
					t.Errorf("validateCommentText(%q) err = %v, wantErr = %t", tc.text, err, tc.wantErr)
				}
			})
		}
	})

	t.Run("isWholeSegmentParam and validatePath", func(t *testing.T) {
		paramCases := []struct {
			seg  string
			want bool
		}{
			{"{id}", true},
			{"{tenant_id}", true},
			{"{}", false},
			{"v{id}", false},
			{"{a}{b}", false},
			{"{unclosed", false},
			{"unopened}", false},
			{"plain", false},
		}
		for _, tc := range paramCases {
			if got := isWholeSegmentParam(tc.seg); got != tc.want {
				t.Errorf("isWholeSegmentParam(%q) = %t, want %t", tc.seg, got, tc.want)
			}
		}

		pathCases := []struct {
			path    string
			wantErr bool
		}{
			{"/v1/agents/{id}/runs", false},
			{"/v1/openapi.json", false},
			{"/v1/a_b-c~d.e", false},
			{"v1/no-leading-slash", true},
			{"/v1/files/{name}.json", true},
			{"/v1/space here", true},
			{"/v1/query?x=1", true},
		}
		for _, tc := range pathCases {
			err := validatePath(tc.path)
			if (err != nil) != tc.wantErr {
				t.Errorf("validatePath(%q) err = %v, wantErr = %t", tc.path, err, tc.wantErr)
			}
		}
	})

	t.Run("validateRequestContentType", func(t *testing.T) {
		cases := []struct {
			ct      string
			wantErr bool
		}{
			{"application/json", false},
			{"application/octet-stream", false},
			{"application/x-ndjson", false},
			{"", true},
			{"application/json; charset=utf-8", true},
			{"Application/JSON", true},
			{"application/*", true},
			{"*/*", true},
			{"not a media type / ;;;", true},
		}
		for _, tc := range cases {
			err := validateRequestContentType("POST", "/v1/upload", tc.ct)
			if (err != nil) != tc.wantErr {
				t.Errorf("validateRequestContentType(%q) err = %v, wantErr = %t", tc.ct, err, tc.wantErr)
			}
		}
	})
}

func TestRawRequestBodyUnmarshalJSON(t *testing.T) {
	t.Run("null marks present with empty content", func(t *testing.T) {
		var b rawRequestBody
		if err := json.Unmarshal([]byte("null"), &b); err != nil {
			t.Fatalf("Unmarshal(null) error = %v", err)
		}
		if !b.Present || b.Required || len(b.Content) != 0 {
			t.Errorf("rawRequestBody = %+v", b)
		}
	})

	t.Run("object populates required and content", func(t *testing.T) {
		var b rawRequestBody
		if err := json.Unmarshal([]byte(`{"required":true,"content":{"application/json":{"schema":{"type":"object"}}}}`), &b); err != nil {
			t.Fatalf("Unmarshal(object) error = %v", err)
		}
		if !b.Present || !b.Required || len(b.Content) != 1 {
			t.Errorf("rawRequestBody = %+v", b)
		}
	})

	t.Run("invalid type returns error", func(t *testing.T) {
		var b rawRequestBody
		if err := json.Unmarshal([]byte(`"bad"`), &b); err == nil {
			t.Fatal("expected error for string requestBody, got nil")
		}
	})
}

func TestResolveSchemaAndRefTrailBounds(t *testing.T) {
	doc := &Document{
		componentSchemas: map[string]json.RawMessage{
			"Leaf":   json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"}}}`),
			"Alias1": json.RawMessage(`{"$ref":"#/components/schemas/Leaf"}`),
			"Alias2": json.RawMessage(`{"$ref":"#/components/schemas/Alias1"}`),
			"LoopA":  json.RawMessage(`{"$ref":"#/components/schemas/LoopB"}`),
			"LoopB":  json.RawMessage(`{"$ref":"#/components/schemas/LoopA"}`),
		},
	}

	t.Run("resolves multi-hop component ref", func(t *testing.T) {
		got, err := doc.resolveSchema(json.RawMessage(`{"$ref":"#/components/schemas/Alias2"}`))
		if err != nil {
			t.Fatalf("resolveSchema() error = %v", err)
		}
		if string(got) != string(doc.componentSchemas["Leaf"]) {
			t.Errorf("resolved = %s, want %s", got, doc.componentSchemas["Leaf"])
		}
	})

	t.Run("passes through empty and inline schemas", func(t *testing.T) {
		if got, err := doc.resolveSchema(nil); err != nil || got != nil {
			t.Errorf("resolveSchema(nil) = (%s, %v)", got, err)
		}
		inline := json.RawMessage(`{"type":"string"}`)
		if got, err := doc.resolveSchema(inline); err != nil || string(got) != string(inline) {
			t.Errorf("resolveSchema(inline) = (%s, %v)", got, err)
		}
	})

	t.Run("rejects foreign, missing, cyclic, and over-deep ref chains", func(t *testing.T) {
		if _, err := doc.resolveSchema(json.RawMessage(`{"$ref":"external.json#/components/schemas/Leaf"}`)); err == nil ||
			!strings.Contains(err.Error(), "unsupported schema reference") {
			t.Errorf("foreign ref err = %v", err)
		}
		if _, err := doc.resolveSchema(json.RawMessage(`{"$ref":"#/components/schemas/Missing"}`)); err == nil ||
			!strings.Contains(err.Error(), "names no component") {
			t.Errorf("missing ref err = %v", err)
		}
		if _, err := doc.resolveSchema(json.RawMessage(`{"$ref":"#/components/schemas/LoopA"}`)); err == nil ||
			!strings.Contains(err.Error(), "recursive schemas are not supported") {
			t.Errorf("cyclic ref err = %v", err)
		}

		deepSchemas := map[string]json.RawMessage{
			"S0": json.RawMessage(`{"type":"string"}`),
		}
		for i := 1; i <= maxSchemaRefDepth+2; i++ {
			deepSchemas[fmt.Sprintf("S%d", i)] = json.RawMessage(
				fmt.Sprintf(`{"$ref":"#/components/schemas/S%d"}`, i-1),
			)
		}
		deepDoc := &Document{componentSchemas: deepSchemas}
		start := json.RawMessage(fmt.Sprintf(`{"$ref":"#/components/schemas/S%d"}`, maxSchemaRefDepth+2))
		if _, err := deepDoc.resolveSchema(start); err == nil || !strings.Contains(err.Error(), "exceeds") {
			t.Errorf("over-deep chain err = %v", err)
		}
	})

	t.Run("schemaRefTrail allows sibling reuse and enforces nesting depth", func(t *testing.T) {
		trail := newSchemaRefTrail()
		if err := trail.enter("Shared"); err != nil {
			t.Fatal(err)
		}
		if err := trail.enter("Shared"); err == nil || !strings.Contains(err.Error(), "references itself") {
			t.Fatalf("re-entering active component err = %v", err)
		}
		trail.leave("Shared")
		if err := trail.enter("Shared"); err != nil {
			t.Fatalf("re-entering after leave should succeed, got %v", err)
		}
		trail.leave("Shared")

		for range maxSchemaNestingDepth {
			if err := trail.descend("root"); err != nil {
				t.Fatalf("unexpected descend error within bound: %v", err)
			}
		}
		if err := trail.descend("root"); err == nil || !strings.Contains(err.Error(), "schema nesting exceeds") {
			t.Fatalf("descend past maxSchemaNestingDepth err = %v", err)
		}
		trail.ascend()
		if err := trail.descend("root"); err != nil {
			t.Fatalf("descend after ascend should succeed, got %v", err)
		}
	})
}

func TestNamingSanitizationDeprecationAndSentenceHelpers(t *testing.T) {
	t.Run("isASCIIAlnum and words", func(t *testing.T) {
		if !isASCIIAlnum('a') || !isASCIIAlnum('Z') || !isASCIIAlnum('7') {
			t.Error("ASCII alphanumeric runes must be accepted")
		}
		if isASCIIAlnum('-') || isASCIIAlnum('_') || isASCIIAlnum('\u00e9') {
			t.Error("punctuation and non-ASCII runes must be rejected")
		}
		got := words("server-info.v2_beta")
		want := []string{"server", "info", "v2", "beta"}
		if !slices.Equal(got, want) {
			t.Errorf("words() = %v, want %v", got, want)
		}
	})

	t.Run("goWord initialisms and camelWord", func(t *testing.T) {
		for in, want := range map[string]string{
			"id": "ID", "url": "URL", "api": "API", "json": "JSON",
			"uuid": "UUID", "urn": "URN", "scim": "SCIM", "sso": "SSO",
			"agent": "Agent",
		} {
			if got := goWord(in); got != want {
				t.Errorf("goWord(%q) = %q, want %q", in, got, want)
			}
		}
		if got := camelWord("uuid"); got != "Uuid" {
			t.Errorf("camelWord(uuid) = %q, want Uuid", got)
		}
	})

	t.Run("paramIdent edge cases", func(t *testing.T) {
		cases := []struct{ in, want string }{
			{"---", "param"},
			{"123", "p123"},
			{"func", "func_"},
			{"from", "from_"},
			{"typeof", "typeof_"},
			{"long", "long_"},
			{"true", "true_"},
			{"null", "null_"},
			{"workspace-id", "workspace_id"},
		}
		for _, tc := range cases {
			if got := paramIdent(tc.in); got != tc.want {
				t.Errorf("paramIdent(%q) = %q, want %q", tc.in, got, tc.want)
			}
		}
	})

	t.Run("docDeprecation combinations", func(t *testing.T) {
		cases := []struct {
			op   Operation
			want string
		}{
			{
				op:   Operation{DeprecatedAt: "2026-06-01"},
				want: "deprecated since 2026-06-01.",
			},
			{
				op:   Operation{DeprecatedAt: "2026-06-01", SunsetAt: "2027-06-01"},
				want: "deprecated since 2026-06-01, sunset 2027-06-01.",
			},
			{
				op:   Operation{DeprecatedAt: "2026-06-01", MigrationGuide: "https://docs.example/migrate"},
				want: "deprecated since 2026-06-01; migration guide: https://docs.example/migrate.",
			},
			{
				op:   Operation{DeprecatedAt: "2026-06-01", SunsetAt: "2027-06-01", MigrationGuide: "https://docs.example/migrate"},
				want: "deprecated since 2026-06-01, sunset 2027-06-01; migration guide: https://docs.example/migrate.",
			},
		}
		for _, tc := range cases {
			if got := tc.op.docDeprecation(); got != tc.want {
				t.Errorf("docDeprecation() = %q, want %q", got, tc.want)
			}
		}
	})

	t.Run("sentence and typedFieldName", func(t *testing.T) {
		for in, want := range map[string]string{
			"":              "(no summary).",
			"   ":           "(no summary).",
			"List widgets":  "List widgets.",
			"List widgets.": "List widgets.",
			"Probe (v1)":    "Probe (v1)",
		} {
			if got := sentence(in); got != want {
				t.Errorf("sentence(%q) = %q, want %q", in, got, want)
			}
		}

		for in, want := range map[string]string{
			"workspace_id":     "WorkspaceID",
			"refresh_after_ms": "RefreshAfterMS",
			"acl_etag_url":     "ACLETagURL",
			"api_json_uuid":    "APIJSONUUID",
			"sid-value":        "SIDValue",
		} {
			if got := typedFieldName(in); got != want {
				t.Errorf("typedFieldName(%q) = %q, want %q", in, got, want)
			}
		}
	})

	t.Run("isMutationMethod", func(t *testing.T) {
		for method, want := range map[string]bool{
			"GET": false, "POST": true, "PUT": true, "PATCH": true, "DELETE": true, "OPTIONS": false,
		} {
			if got := isMutationMethod(method); got != want {
				t.Errorf("isMutationMethod(%q) = %t, want %t", method, got, want)
			}
		}
	})
}
