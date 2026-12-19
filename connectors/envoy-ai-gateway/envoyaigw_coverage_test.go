// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package envoyaigw

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestPresentAndDecodeObjectsCoverage(t *testing.T) {
	presentTests := []struct {
		name string
		raw  json.RawMessage
		want bool
	}{
		{"nil", nil, false},
		{"empty", json.RawMessage{}, false},
		{"null literal", json.RawMessage("null"), false},
		{"padded null", json.RawMessage("  null  "), false},
		{"empty object", json.RawMessage("{}"), true},
		{"non-empty object", json.RawMessage(`{"type":"APIKey"}`), true},
	}
	for _, tc := range presentTests {
		t.Run("present/"+tc.name, func(t *testing.T) {
			if got := present(tc.raw); got != tc.want {
				t.Errorf("present(%q) = %v, want %v", tc.raw, got, tc.want)
			}
		})
	}

	t.Run("decodeObjects handles empty, List, and trailing malformed doc", func(t *testing.T) {
		if got := decodeObjects([]byte("")); len(got) != 0 {
			t.Fatalf("empty decodeObjects = %d, want 0", len(got))
		}
		listJSON := `{"apiVersion":"v1","kind":"List","items":[{"kind":"AIServiceBackend","metadata":{"name":"b1","namespace":"ns1"}},{"kind":"AIServiceBackend","metadata":{"name":"b2","namespace":"ns1"}}]}`
		items := decodeObjects([]byte(listJSON))
		if len(items) != 2 || items[0].Metadata.Name != "b1" || items[1].Metadata.Name != "b2" {
			t.Fatalf("List decode = %+v, want b1 and b2", items)
		}
		mixed := "kind: AIServiceBackend\nmetadata:\n  name: good-backend\n---\n:::bad: [yaml\n"
		got := decodeObjects([]byte(mixed))
		if len(got) != 1 || got[0].Metadata.Name != "good-backend" {
			t.Fatalf("mixed decode = %+v, want good-backend", got)
		}
	})
}

func TestMCPSecuredAndBackendQuotaCoverage(t *testing.T) {
	objs := []k8sObject{
		// Backend secured by cross-namespace BackendSecurityPolicy.
		{
			Kind:     "AIServiceBackend",
			Metadata: objMeta{Name: "be-1", Namespace: "ai"},
			Spec:     objSpec{Schema: &apiSchema{Name: "OpenAI"}},
		},
		{
			Kind:     "BackendSecurityPolicy",
			Metadata: objMeta{Name: "bsp-1", Namespace: "gateway"},
			Spec:     objSpec{TargetRefs: []nameRef{{Name: "be-1", Namespace: "ai"}}},
		},
		// QuotaPolicy targeting the backend covers any route pointing to that backend.
		{
			Kind:     "QuotaPolicy",
			Metadata: objMeta{Name: "qp-1", Namespace: "ai"},
			Spec:     objSpec{TargetRefs: []nameRef{{Name: "be-1"}}},
		},
		{
			Kind:     "AIGatewayRoute",
			Metadata: objMeta{Name: "route-with-backend-quota", Namespace: "ai"},
			Spec: objSpec{
				Rules: []routeRule{
					{BackendRefs: []aiRouteBackendRef{{Name: "be-1", ModelNameOverride: "gpt-4o"}}},
				},
			},
		},
		// MCPRoute secured at backend level with toolSelector present => no MCP findings.
		{
			Kind:     "MCPRoute",
			Metadata: objMeta{Name: "mcp-hardened", Namespace: "ai"},
			Spec: objSpec{
				BackendRefs: []mcpBackendRef{
					{
						Name:           "mcp-be",
						SecurityPolicy: json.RawMessage(`{"jwt":{}}`),
						ToolSelector:   json.RawMessage(`{"include":["search"]}`),
					},
				},
			},
		},
		// MCPRoute with route-level securityPolicy and zero backends => no MCP findings.
		{
			Kind:     "MCPRoute",
			Metadata: objMeta{Name: "mcp-route-secured", Namespace: "ai"},
			Spec: objSpec{
				SecurityPolicy: json.RawMessage(`{"oauth":{}}`),
			},
		},
	}

	s := New()
	s.approvedModels = parseSet("gpt-4o")
	f := aggregate(objs)
	obs := s.observations(f, s.clock().UTC())

	for _, o := range obs {
		fr, ok := o.(model.FindingReport)
		if !ok {
			continue
		}
		if fr.Kind == "posture" {
			t.Errorf("hardened config produced unexpected posture finding: %+v", fr)
		}
	}
}

func TestHelpersAndSingleFileGatherCoverage(t *testing.T) {
	t.Run("helpers", func(t *testing.T) {
		if !isConfigFile("manifest.YML") || !isConfigFile("a.yaml") || !isConfigFile("b.json") || isConfigFile("readme.md") {
			t.Error("isConfigFile returned unexpected result")
		}
		if got := firstNonEmpty("  ", "ns-a", "ns-b"); got != "ns-a" {
			t.Errorf("firstNonEmpty = %q, want ns-a", got)
		}
		if got := firstNonEmpty("", "   "); got != "" {
			t.Errorf("firstNonEmpty(blank) = %q, want empty", got)
		}
		if got := parseSet(" , "); got != nil {
			t.Errorf("parseSet(blank) = %v, want nil", got)
		}
		set := parseSet("Claude-Sonnet-4, gpt-4o")
		if len(set) != 2 {
			t.Fatalf("parseSet len = %d, want 2", len(set))
		}
		if _, ok := set["claude-sonnet-4"]; !ok {
			t.Error("parseSet must lowercase values")
		}
	})

	t.Run("single file gather, missing path, readCapped, close", func(t *testing.T) {
		dir := t.TempDir()
		single := filepath.Join(dir, "single.yaml")
		yaml := "kind: AIServiceBackend\nmetadata:\n  name: solo-be\n  namespace: default\n"
		if err := os.WriteFile(single, []byte(yaml), 0o600); err != nil {
			t.Fatal(err)
		}
		sink := gather(t, map[string]string{"config_path": single})
		if _, ok := findSubject(sink.findings(), subjectBackend, "solo-be"); !ok {
			t.Fatal("single-file config_path did not report solo-be")
		}

		missing := gather(t, map[string]string{"config_path": filepath.Join(dir, "missing.yaml")})
		if len(missing.obs) != 0 {
			t.Fatalf("missing path emitted %d observations, want 0", len(missing.obs))
		}

		capped, ok := readCapped(single, 10)
		if !ok || len(capped) != 10 {
			t.Fatalf("readCapped(limit=10) = (%d bytes, %v), want (10, true)", len(capped), ok)
		}
		if _, ok := readCapped(filepath.Join(dir, "absent"), 10); ok {
			t.Fatal("readCapped on absent file should return ok=false")
		}
		if err := New().Close(context.Background()); err != nil {
			t.Fatalf("Close: %v", err)
		}
	})
}
