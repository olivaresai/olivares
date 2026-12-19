// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSchemaCatalogValidationAndTypeMapping(t *testing.T) {
	t.Run("stringValueMap detection", func(t *testing.T) {
		cases := []struct {
			name string
			raw  string
			want bool
		}{
			{name: "string map", raw: `{"type":"object","additionalProperties":{"type":"string"}}`, want: true},
			{name: "closed object", raw: `{"type":"object","additionalProperties":false}`, want: false},
			{name: "object with properties", raw: `{"type":"object","properties":{"a":{"type":"string"}},"additionalProperties":{"type":"string"}}`, want: false},
			{name: "integer map", raw: `{"type":"object","additionalProperties":{"type":"integer"}}`, want: false},
			{name: "non-object", raw: `{"type":"string"}`, want: false},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var s rawSessionsCommunicationSchema
				if err := json.Unmarshal([]byte(tc.raw), &s); err != nil {
					t.Fatal(err)
				}
				if got := s.stringValueMap(); got != tc.want {
					t.Errorf("stringValueMap() = %t, want %t", got, tc.want)
				}
			})
		}
	})

	t.Run("validateTypedFamilySchema rejects invalid shapes", func(t *testing.T) {
		cases := []struct {
			name    string
			raw     json.RawMessage
			wantErr string
		}{
			{name: "empty", raw: nil, wantErr: "schema is required"},
			{name: "non-object", raw: json.RawMessage(`{"type":"string"}`), wantErr: "concrete object with properties"},
			{name: "empty properties", raw: json.RawMessage(`{"type":"object","properties":{}}`), wantErr: "concrete object with properties"},
			{name: "valid object", raw: json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"}}}`), wantErr: ""},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				err := validateTypedFamilySchema("POST", "/v1/auth/capabilities", "request", tc.raw)
				if tc.wantErr == "" && err != nil {
					t.Errorf("unexpected error: %v", err)
				}
				if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
					t.Errorf("err = %v, want substring %q", err, tc.wantErr)
				}
			})
		}
	})

	t.Run("parseType error cases and nullable anyOf", func(t *testing.T) {
		buildWithProp := func(propJSON string, required []string) (*sessionsCommunicationSchemaCatalog, error) {
			reqJSON, _ := json.Marshal(required)
			schema := json.RawMessage(`{"type":"object","required":` + string(reqJSON) + `,"properties":{"field":` + propJSON + `}}`)
			doc := &Document{
				Operations: []Operation{{
					Method:         "POST",
					Path:           "/v1/auth/capabilities",
					HasBody:        true,
					SDKFamily:      authCapabilitiesFamily,
					RequestSchema:  schema,
					ResponseSchema: json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}}}`),
				}},
			}
			return buildSessionsCommunicationSchemas(doc)
		}

		// Valid nullable string via anyOf.
		cat, err := buildWithProp(`{"anyOf":[{"type":"string"},{"type":"null"}]}`, []string{"field"})
		if err != nil {
			t.Fatalf("valid nullable anyOf failed: %v", err)
		}
		var found bool
		for _, obj := range cat.Types {
			if obj.Name == "AuthCapabilityQuestions" && len(obj.Fields) == 1 && obj.Fields[0].Type.Nullable && obj.Fields[0].Type.Kind == "string" {
				found = true
			}
		}
		if !found {
			t.Errorf("expected nullable string field on AuthCapabilityQuestions, got %+v", cat.Types)
		}

		errCases := []struct {
			name     string
			propJSON string
			required []string
			wantErr  string
		}{
			{
				name:     "unknown required property",
				propJSON: `{"type":"string"}`,
				required: []string{"missing_prop"},
				wantErr:  `requires unknown property "missing_prop"`,
			},
			{
				name:     "anyOf with three variants",
				propJSON: `{"anyOf":[{"type":"string"},{"type":"integer"},{"type":"null"}]}`,
				wantErr:  "only a value/null anyOf is supported",
			},
			{
				name:     "anyOf with two non-null variants",
				propJSON: `{"anyOf":[{"type":"string"},{"type":"integer"}]}`,
				wantErr:  "anyOf has multiple non-null alternatives",
			},
			{
				name:     "anyOf with two null variants",
				propJSON: `{"anyOf":[{"type":"null"},{"type":"null"}]}`,
				wantErr:  "anyOf must contain exactly one null alternative",
			},
			{
				name:     "array without items",
				propJSON: `{"type":"array"}`,
				wantErr:  "array items are required",
			},
			{
				name:     "array of primitives unsupported",
				propJSON: `{"type":"array","items":{"type":"string"}}`,
				wantErr:  "arrays of string are not supported",
			},
			{
				name:     "unsupported primitive type",
				propJSON: `{"type":"number"}`,
				wantErr:  `unsupported schema type "number"`,
			},
		}

		for _, tc := range errCases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := buildWithProp(tc.propJSON, tc.required)
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("err = %v, want substring %q", err, tc.wantErr)
				}
			})
		}
	})
}

func TestMultiLanguageTypeMappings(t *testing.T) {
	itemObj := sessionsCommunicationType{Kind: "object", Object: "ItemDTO"}
	cases := []struct {
		name     string
		typ      sessionsCommunicationType
		required bool
		wantGo   string
		wantTS   string
		wantPy   string
		wantJava string
	}{
		{
			name: "required string", typ: sessionsCommunicationType{Kind: "string"}, required: true,
			wantGo: "string", wantTS: "string", wantPy: "str", wantJava: "String",
		},
		{
			name: "optional string", typ: sessionsCommunicationType{Kind: "string"}, required: false,
			wantGo: "*string", wantTS: "string", wantPy: "str", wantJava: "String",
		},
		{
			name: "nullable required string", typ: sessionsCommunicationType{Kind: "string", Nullable: true}, required: true,
			wantGo: "*string", wantTS: "string | null", wantPy: "str | None", wantJava: "String",
		},
		{
			name: "required integer", typ: sessionsCommunicationType{Kind: "integer"}, required: true,
			wantGo: "int64", wantTS: "number", wantPy: "int", wantJava: "long",
		},
		{
			name: "optional integer", typ: sessionsCommunicationType{Kind: "integer"}, required: false,
			wantGo: "*int64", wantTS: "number", wantPy: "int", wantJava: "Long",
		},
		{
			name: "required boolean", typ: sessionsCommunicationType{Kind: "boolean"}, required: true,
			wantGo: "bool", wantTS: "boolean", wantPy: "bool", wantJava: "boolean",
		},
		{
			name: "optional boolean", typ: sessionsCommunicationType{Kind: "boolean"}, required: false,
			wantGo: "*bool", wantTS: "boolean", wantPy: "bool", wantJava: "Boolean",
		},
		{
			name: "string map", typ: sessionsCommunicationType{Kind: "map"}, required: false,
			wantGo: "map[string]string", wantTS: "Record<string, string>", wantPy: "dict[str, str]", wantJava: "Map<String, String>",
		},
		{
			name: "array of objects", typ: sessionsCommunicationType{Kind: "array", Items: &itemObj}, required: true,
			wantGo: "[]ItemDTO", wantTS: "ItemDTO[]", wantPy: "list[ItemDTO]", wantJava: "List<ItemDTO>",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := goSessionsCommunicationType(tc.typ, tc.required); got != tc.wantGo {
				t.Errorf("Go = %q, want %q", got, tc.wantGo)
			}
			if got := typeScriptSessionsCommunicationType(tc.typ); got != tc.wantTS {
				t.Errorf("TS = %q, want %q", got, tc.wantTS)
			}
			if got := pythonSessionsCommunicationType(tc.typ); got != tc.wantPy {
				t.Errorf("Py = %q, want %q", got, tc.wantPy)
			}
			if got := javaSessionsCommunicationType(tc.typ, tc.required); got != tc.wantJava {
				t.Errorf("Java = %q, want %q", got, tc.wantJava)
			}
		})
	}
}

func TestPythonIdentifierAndFunctionalTypedDictRendering(t *testing.T) {
	t.Run("validPythonIdentifier", func(t *testing.T) {
		for in, want := range map[string]bool{
			"":          false,
			"valid_1":   true,
			"_private":  true,
			"1leading":  false,
			"kebab-key": false,
			"with.dot":  false,
		} {
			if got := validPythonIdentifier(in); got != want {
				t.Errorf("validPythonIdentifier(%q) = %t, want %t", in, got, want)
			}
		}
	})

	t.Run("pythonSessionsCommunicationClassSyntaxFits", func(t *testing.T) {
		okFields := []sessionsCommunicationField{{Name: "id"}, {Name: "status_code"}}
		if !pythonSessionsCommunicationClassSyntaxFits(okFields) {
			t.Error("ordinary identifiers should fit class syntax")
		}
		kwFields := []sessionsCommunicationField{{Name: "id"}, {Name: "from"}}
		if pythonSessionsCommunicationClassSyntaxFits(kwFields) {
			t.Error("Python keyword field must require functional TypedDict")
		}
	})

	t.Run("emitPythonSessionsCommunicationFunctionalType shapes", func(t *testing.T) {
		req := []sessionsCommunicationField{{Name: "from", Required: true, Type: sessionsCommunicationType{Kind: "string"}}}
		opt := []sessionsCommunicationField{{Name: "count", Required: false, Type: sessionsCommunicationType{Kind: "integer"}}}

		var reqOnly strings.Builder
		emitPythonSessionsCommunicationFunctionalType(&reqOnly, "OnlyReq", req, nil)
		if !strings.Contains(reqOnly.String(), `OnlyReq = TypedDict(`) || strings.Contains(reqOnly.String(), "total=False") {
			t.Errorf("required-only functional TypedDict:\n%s", reqOnly.String())
		}

		var optOnly strings.Builder
		emitPythonSessionsCommunicationFunctionalType(&optOnly, "OnlyOpt", nil, opt)
		if !strings.Contains(optOnly.String(), `OnlyOpt = TypedDict(`) || !strings.Contains(optOnly.String(), "total=False,") {
			t.Errorf("optional-only functional TypedDict:\n%s", optOnly.String())
		}

		var mixed strings.Builder
		emitPythonSessionsCommunicationFunctionalType(&mixed, "MixedDTO", req, opt)
		for _, want := range []string{
			`_MixedDTORequired = TypedDict(`,
			`_MixedDTOOptional = TypedDict(`,
			`class MixedDTO(_MixedDTORequired, _MixedDTOOptional):`,
		} {
			if !strings.Contains(mixed.String(), want) {
				t.Errorf("mixed functional TypedDict missing %q:\n%s", want, mixed.String())
			}
		}
	})
}

func TestDeterministicRenderingUnderReorderedSpecKeys(t *testing.T) {
	specA := `{
		"openapi": "3.1.0",
		"info": {"version": "v1", "x-stability-policy": "https://docs.example/stability"},
		"paths": {
			"/v1/alpha": {
				"post": {"summary": "Create alpha", "x-stability": "stable"},
				"get": {"summary": "List alpha", "x-stability": "stable"}
			},
			"/v1/beta/{type}": {
				"delete": {"summary": "Delete beta", "x-stability": "beta"},
				"get": {"summary": "Get beta", "x-stability": "beta"}
			}
		}
	}`
	specB := `{
		"openapi": "3.1.0",
		"info": {"version": "v1", "x-stability-policy": "https://docs.example/stability"},
		"paths": {
			"/v1/beta/{type}": {
				"get": {"summary": "Get beta", "x-stability": "beta"},
				"delete": {"summary": "Delete beta", "x-stability": "beta"}
			},
			"/v1/alpha": {
				"get": {"summary": "List alpha", "x-stability": "stable"},
				"post": {"summary": "Create alpha", "x-stability": "stable"}
			}
		}
	}`

	dir := t.TempDir()
	pathA := filepath.Join(dir, "a.json")
	pathB := filepath.Join(dir, "b.json")
	if err := os.WriteFile(pathA, []byte(specA), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pathB, []byte(specB), 0o644); err != nil {
		t.Fatal(err)
	}

	docA, err := load(pathA)
	if err != nil {
		t.Fatal(err)
	}
	docB, err := load(pathB)
	if err != nil {
		t.Fatal(err)
	}
	// Normalize SpecHash because raw JSON formatting/key order differs by design;
	// rendered operation order and signatures must still be byte-identical.
	docA.SpecHash = "fixed-hash"
	docB.SpecHash = "fixed-hash"

	goA, err := emitGo(docA)
	if err != nil {
		t.Fatal(err)
	}
	goB, err := emitGo(docB)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(goA, goB) {
		t.Error("Go output differed when input JSON keys were reordered")
	}
	if _, err := parser.ParseFile(token.NewFileSet(), "operations.gen.go", goA, parser.ParseComments); err != nil {
		t.Fatalf("emitted Go failed to parse: %v", err)
	}
	if !strings.Contains(string(goA), "type_ string") {
		t.Errorf("reserved path param {type} was not sanitized in Go output:\n%s", goA)
	}

	if !bytes.Equal(emitPython(docA), emitPython(docB)) {
		t.Error("Python output differed when input JSON keys were reordered")
	}
	if !bytes.Equal(emitTypeScript(docA), emitTypeScript(docB)) {
		t.Error("TypeScript output differed when input JSON keys were reordered")
	}
	if !bytes.Equal(emitJava(docA), emitJava(docB)) {
		t.Error("Java output differed when input JSON keys were reordered")
	}
}

func TestGoBuildConstraintsAndVersionEmitters(t *testing.T) {
	doc := &Document{
		APIVersion: "v1",
		SpecHash:   "abc123",
		Operations: []Operation{{
			Method: "GET", Path: "/healthz", Summary: "Health check", Stability: "stable",
		}},
	}

	t.Run("emitGoFile build constraints", func(t *testing.T) {
		plain, err := emitGoFile(doc, "")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(plain), "//go:build") {
			t.Error("empty constraint must not emit //go:build")
		}

		comm, err := emitGoFile(doc, "!enterprise")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(string(comm), "//go:build !enterprise\n") {
			t.Errorf("!enterprise output missing build tag:\n%s", comm)
		}

		ent, err := emitGoFile(doc, "enterprise")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(ent), "SPDX-License-Identifier: LicenseRef-Olivares-Commercial") ||
			!strings.Contains(string(ent), "//go:build enterprise\n") {
			t.Errorf("enterprise output missing commercial SPDX or build tag:\n%s", ent)
		}
	})

	t.Run("version emitters with and without StabilityPolicy", func(t *testing.T) {
		withoutPolicy := &Document{APIVersion: "v1", SpecHash: "h1"}
		withPolicy := &Document{APIVersion: "v1", SpecHash: "h1", StabilityPolicy: "https://docs.example/policy"}

		goNoPol, err := emitGoVersion(withoutPolicy)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(goNoPol), "StabilityPolicy") {
			t.Error("emitGoVersion emitted StabilityPolicy when empty")
		}
		goWithPol, err := emitGoVersion(withPolicy)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(goWithPol), `const StabilityPolicy = "https://docs.example/policy"`) {
			t.Errorf("emitGoVersion missing StabilityPolicy:\n%s", goWithPol)
		}

		tsNoPol := string(emitTypeScriptVersion(withoutPolicy))
		if strings.Contains(tsNoPol, "STABILITY_POLICY") {
			t.Error("emitTypeScriptVersion emitted STABILITY_POLICY when empty")
		}
		tsWithPol := string(emitTypeScriptVersion(withPolicy))
		if !strings.Contains(tsWithPol, `export const STABILITY_POLICY = "https://docs.example/policy";`) {
			t.Errorf("emitTypeScriptVersion missing STABILITY_POLICY:\n%s", tsWithPol)
		}

		javaNoPol := string(emitJavaVersion(withoutPolicy))
		if strings.Contains(javaNoPol, "STABILITY_POLICY") {
			t.Error("emitJavaVersion emitted STABILITY_POLICY when empty")
		}
		javaWithPol := string(emitJavaVersion(withPolicy))
		if !strings.Contains(javaWithPol, `public static final String STABILITY_POLICY = "https://docs.example/policy";`) {
			t.Errorf("emitJavaVersion missing STABILITY_POLICY:\n%s", javaWithPol)
		}
	})
}
