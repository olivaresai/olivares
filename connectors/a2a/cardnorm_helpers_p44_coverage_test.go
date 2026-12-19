// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package a2a

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestIsProtoDefaultP44(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		val  any
		want bool
	}{
		{"nil", nil, true},
		{"empty string", "", true},
		{"non-empty string", "a2a", false},
		{"false", false, true},
		{"true", true, false},
		{"json.Number zero", json.Number("0"), true},
		{"json.Number neg zero float", json.Number("-0.0"), true},
		{"json.Number non-zero", json.Number("42"), false},
		{"json.Number invalid", json.Number("not-a-num"), false},
		{"float64 zero", float64(0), true},
		{"float64 non-zero", float64(1.25), false},
		{"empty slice", []any{}, true},
		{"non-empty slice", []any{"x"}, false},
		{"empty map", map[string]any{}, true},
		{"non-empty map", map[string]any{"k": "v"}, false},
		{"unsupported int type", 0, false},
	}

	for _, tc := range cases {
		if got := isProtoDefault(tc.val); got != tc.want {
			t.Errorf("%s: isProtoDefault(%#v) = %v, want %v", tc.name, tc.val, got, tc.want)
		}
	}
}

func TestNormalizeCardPresenceRulesP44(t *testing.T) {
	t.Parallel()

	raw := map[string]any{
		"name":               "agent-1",
		"description":        "",
		"version":            "1.0.0",
		"documentationUrl":   "",
		"defaultInputModes":  []any{},
		"defaultOutputModes": []any{},
		"skills":             []any{},
		"securitySchemes":    map[string]any{},
		"supportedInterfaces": []any{
			map[string]any{
				"url":             "https://agent.example.com",
				"protocolBinding": "JSONRPC",
				"protocolVersion": "1.0",
				"tenant":          "",
			},
		},
		"capabilities": map[string]any{
			"streaming": false,
			"extensions": []any{
				map[string]any{
					"uri":         "https://ext.example.com",
					"description": "",
					"required":    false,
					"params":      map[string]any{},
				},
			},
		},
		"x-custom-unknown": "",
	}

	norm := normalizeCard(raw)

	// Input map must not be mutated.
	if _, ok := raw["securitySchemes"]; !ok {
		t.Fatal("input raw map was mutated")
	}
	// Required empty fields are kept.
	if _, ok := norm["description"]; !ok {
		t.Fatal("expected required field description to be kept")
	}
	if _, ok := norm["skills"]; !ok {
		t.Fatal("expected required field skills to be kept")
	}
	// Explicit-presence fields are kept even at default values.
	if _, ok := norm["documentationUrl"]; !ok {
		t.Fatal("expected explicit field documentationUrl to be kept")
	}
	// Implicit-presence empty map is stripped.
	if _, ok := norm["securitySchemes"]; ok {
		t.Fatal("expected implicit empty securitySchemes to be stripped")
	}
	// Unknown property is kept verbatim.
	if v, ok := norm["x-custom-unknown"]; !ok || v != "" {
		t.Fatalf("expected unknown field preserved, got %v (%v)", v, ok)
	}
	// Nested interface drops implicit default tenant.
	ifaces := norm["supportedInterfaces"].([]any)
	iface0 := ifaces[0].(map[string]any)
	if _, ok := iface0["tenant"]; ok {
		t.Fatal("expected implicit empty tenant to be stripped from interface")
	}
	// Nested capabilities keeps explicit streaming=false and opaque params={}, drops implicit required=false & description="".
	caps := norm["capabilities"].(map[string]any)
	if v, ok := caps["streaming"]; !ok || v != false {
		t.Fatalf("expected explicit streaming=false preserved, got %v (%v)", v, ok)
	}
	ext0 := caps["extensions"].([]any)[0].(map[string]any)
	if _, ok := ext0["required"]; ok {
		t.Fatal("expected implicit required=false stripped from extension")
	}
	if _, ok := ext0["description"]; ok {
		t.Fatal("expected implicit empty description stripped from extension")
	}
	if _, ok := ext0["params"]; !ok {
		t.Fatal("expected explicit opaque params preserved on extension")
	}
}

func TestNormalizeNestedSecuritySchemesAndFlowsP44(t *testing.T) {
	t.Parallel()

	raw := map[string]any{
		"name": "sec-agent",
		"securitySchemes": map[string]any{
			"oauth": map[string]any{
				"oauth2SecurityScheme": map[string]any{
					"description":       "",
					"oauth2MetadataUrl": "",
					"flows": map[string]any{
						"authorizationCode": map[string]any{
							"authorizationUrl": "https://idp.example.com/auth",
							"tokenUrl":         "https://idp.example.com/token",
							"refreshUrl":       "",
							"pkceRequired":     false,
							"scopes":           map[string]any{},
						},
					},
				},
			},
			"nonMapPassthrough": "literal",
		},
		"securityRequirements": []any{
			map[string]any{
				"schemes": map[string]any{
					"oauth": map[string]any{
						"list": []any{},
					},
				},
			},
			"nonMapElement",
		},
	}

	norm := normalizeCard(raw)
	schemes := norm["securitySchemes"].(map[string]any)
	if schemes["nonMapPassthrough"] != "literal" {
		t.Fatalf("expected non-map map element passthrough, got %#v", schemes["nonMapPassthrough"])
	}
	oauth := schemes["oauth"].(map[string]any)["oauth2SecurityScheme"].(map[string]any)
	if _, ok := oauth["description"]; ok {
		t.Fatal("expected empty oauth description stripped")
	}
	authz := oauth["flows"].(map[string]any)["authorizationCode"].(map[string]any)
	if _, ok := authz["pkceRequired"]; ok {
		t.Fatal("expected implicit pkceRequired=false stripped")
	}
	if _, ok := authz["scopes"]; !ok {
		t.Fatal("expected required scopes kept even when empty")
	}

	reqs := norm["securityRequirements"].([]any)
	if reqs[1] != "nonMapElement" {
		t.Fatalf("expected non-map slice element passthrough, got %#v", reqs[1])
	}
	strList := reqs[0].(map[string]any)["schemes"].(map[string]any)["oauth"].(map[string]any)
	if _, ok := strList["list"]; ok {
		t.Fatal("expected implicit empty list stripped from StringList")
	}
}

func TestJCSCanonicalUnsupportedAndFloatP44(t *testing.T) {
	t.Parallel()

	got, err := jcsCanonical(map[string]any{
		"b":    nil,
		"a":    true,
		"c":    false,
		"html": "<a&b>",
		"num":  float64(1.5),
		"arr":  []any{float64(0), "ok"},
	})
	if err != nil {
		t.Fatalf("jcsCanonical error: %v", err)
	}
	want := `{"a":true,"arr":[0,"ok"],"b":null,"c":false,"html":"<a&b>","num":1.5}`
	if string(got) != want {
		t.Fatalf("jcsCanonical = %s, want %s", string(got), want)
	}

	if _, err := jcsCanonical(struct{}{}); err == nil || !strings.Contains(err.Error(), "unsupported value type") {
		t.Fatalf("expected unsupported type error, got %v", err)
	}

	// Verify normalizeValue passthrough when rule.msg is set on a non-map value.
	if v := normalizeValue("raw", fieldRule{msg: agentProviderSchema}); !reflect.DeepEqual(v, "raw") {
		t.Fatalf("expected non-map passthrough for rule.msg, got %#v", v)
	}
	if v := normalizeValue(42, fieldRule{elem: agentSkillSchema}); !reflect.DeepEqual(v, 42) {
		t.Fatalf("expected default passthrough for rule.elem, got %#v", v)
	}
}
