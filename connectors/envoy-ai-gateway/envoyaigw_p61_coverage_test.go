// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package envoyaigw

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p61EnvoySink struct {
	obs []model.Observation
}

func (s *p61EnvoySink) Emit(_ context.Context, o model.Observation) error {
	s.obs = append(s.obs, o)
	return nil
}

func TestDecodeObjectsFormatsAndPresentP61(t *testing.T) {
	if present(nil) || present(json.RawMessage("")) || present(json.RawMessage("null")) || present(json.RawMessage("  null  ")) {
		t.Fatal("expected present to return false for nil/empty/null")
	}
	if !present(json.RawMessage(`{"type":"apiKey"}`)) {
		t.Fatal("expected present to return true for non-null JSON")
	}

	// Kubernetes List flattening.
	listJSON := `{"apiVersion":"v1","kind":"List","items":[{"kind":"AIServiceBackend","metadata":{"name":"b1","namespace":"ns1"}},{"kind":"QuotaPolicy","metadata":{"name":"q1","namespace":"ns1"}}]}`
	listObjs := decodeObjects([]byte(listJSON))
	if len(listObjs) != 2 || listObjs[0].Metadata.Name != "b1" || listObjs[1].Metadata.Name != "q1" {
		t.Fatalf("unexpected List decode: %+v", listObjs)
	}

	// Multi-document YAML with empty doc and malformed trailing doc preserves earlier parsed docs.
	yamlStream := `---
---
kind: AIServiceBackend
metadata:
  name: openai-be
  namespace: prod
---
kind: [unclosed
`
	objs := decodeObjects([]byte(yamlStream))
	if len(objs) != 1 || objs[0].Metadata.Name != "openai-be" {
		t.Fatalf("unexpected multi-doc YAML decode: %+v", objs)
	}
}

func TestAggregateAllCRDKindsAndNamespaceFallbackP61(t *testing.T) {
	objs := []k8sObject{
		{
			Kind:     "AIServiceBackend",
			Metadata: objMeta{Name: "be-sec", Namespace: "ai"},
			Spec:     objSpec{Schema: &apiSchema{Name: "OpenAI"}},
		},
		{
			Kind:     "aiservicebackend",
			Metadata: objMeta{Name: "be-open", Namespace: "ai"},
		},
		{
			Kind:     "BackendSecurityPolicy",
			Metadata: objMeta{Name: "bsp-1", Namespace: "ai"},
			Spec: objSpec{
				TargetRefs: []nameRef{
					{Name: "be-sec"},                     // inherits "ai"
					{Name: "be-other", Namespace: "dmz"}, // explicit namespace
				},
			},
		},
		{
			Kind:     "QuotaPolicy",
			Metadata: objMeta{Name: "qp-1", Namespace: "ai"},
			Spec:     objSpec{TargetRefs: []nameRef{{Name: "rt-quota"}}},
		},
		{
			Kind:     "AIGatewayRoute",
			Metadata: objMeta{Name: "rt-quota", Namespace: "ai"},
			Spec: objSpec{
				Rules: []routeRule{{
					BackendRefs:     []aiRouteBackendRef{{Name: "be-sec", ModelNameOverride: "gpt-4o"}},
					LLMRequestCosts: []json.RawMessage{json.RawMessage(`{"metadataKey":"tokens"}`)},
				}},
			},
		},
		{
			Kind:     "MCPRoute",
			Metadata: objMeta{Name: "mcp-1", Namespace: "ai"},
			Spec: objSpec{
				SecurityPolicy: json.RawMessage(`{"oauth":{}}`),
				BackendRefs:    []mcpBackendRef{{Name: "tools-be", ToolSelector: json.RawMessage(`{"include":["read"]}`)}},
			},
		},
	}

	f := aggregate(objs)
	if len(f.backends) != 2 || f.backendSchema["ai/be-sec"] != "OpenAI" {
		t.Fatalf("unexpected backends/schema: %+v %+v", f.backends, f.backendSchema)
	}
	if _, ok := f.securedBackends["ai/be-sec"]; !ok {
		t.Fatal("expected ai/be-sec in securedBackends")
	}
	if _, ok := f.securedBackends["dmz/be-other"]; !ok {
		t.Fatal("expected dmz/be-other in securedBackends")
	}
	if _, ok := f.quotaTargets["ai/rt-quota"]; !ok {
		t.Fatal("expected ai/rt-quota in quotaTargets")
	}
	if len(f.routes) != 1 || !f.routes[0].hasCost {
		t.Fatalf("unexpected routes: %+v", f.routes)
	}
	if len(f.mcpRoutes) != 1 || !f.mcpRoutes[0].routeSecured {
		t.Fatalf("unexpected mcpRoutes: %+v", f.mcpRoutes)
	}
}

func TestObservationsPostureFindingsAndSuppressionP61(t *testing.T) {
	at := time.Date(2026, 7, 5, 10, 0, 0, 0, time.UTC)
	f := aggregate([]k8sObject{
		{Kind: "AIServiceBackend", Metadata: objMeta{Name: "unauth-be", Namespace: "ns"}},
		{Kind: "AIServiceBackend", Metadata: objMeta{Name: "auth-be", Namespace: "ns"}},
		{Kind: "BackendSecurityPolicy", Metadata: objMeta{Name: "bsp", Namespace: "ns"}, Spec: objSpec{TargetRefs: []nameRef{{Name: "auth-be"}}}},
		// MCPRoute secured at backend level, but missing toolSelector.
		{
			Kind:     "MCPRoute",
			Metadata: objMeta{Name: "mcp-backend-sec", Namespace: "ns"},
			Spec: objSpec{
				BackendRefs: []mcpBackendRef{{Name: "b1", SecurityPolicy: json.RawMessage(`{"apiKey":{}}`)}},
			},
		},
		// MCPRoute with no security policy and no backends (no toolSelector finding).
		{
			Kind:     "MCPRoute",
			Metadata: objMeta{Name: "mcp-empty", Namespace: "ns"},
		},
		// Route covered by backend-level QuotaPolicy (FinOps suppressed).
		{
			Kind:     "QuotaPolicy",
			Metadata: objMeta{Name: "q-be", Namespace: "ns"},
			Spec:     objSpec{TargetRefs: []nameRef{{Name: "auth-be"}}},
		},
		{
			Kind:     "AIGatewayRoute",
			Metadata: objMeta{Name: "rt-covered", Namespace: "ns"},
			Spec:     objSpec{Rules: []routeRule{{BackendRefs: []aiRouteBackendRef{{Name: "auth-be"}}}}},
		},
		// Route with neither cost nor quota (FinOps Low finding).
		{
			Kind:     "AIGatewayRoute",
			Metadata: objMeta{Name: "rt-blind", Namespace: "ns"},
			Spec:     objSpec{Rules: []routeRule{{BackendRefs: []aiRouteBackendRef{{Name: "unauth-be"}}}}},
		},
	})

	s := New()
	obs := s.observations(f, at)

	findingsByRef := map[string]model.FindingReport{}
	for _, o := range obs {
		if fr, ok := o.(model.FindingReport); ok {
			findingsByRef[fr.SubjectRef] = fr
		}
	}
	if _, ok := findingsByRef["unauth-be"]; !ok {
		t.Error("expected unauth-be finding")
	}
	if _, ok := findingsByRef["auth-be"]; ok {
		t.Error("secured backend auth-be should not produce finding")
	}
	if _, ok := findingsByRef["mcp-backend-sec/no-security-policy"]; ok {
		t.Error("backend-secured MCPRoute should not produce no-security-policy finding")
	}
	if _, ok := findingsByRef["mcp-backend-sec/no-tool-selector"]; !ok {
		t.Error("expected mcp-backend-sec/no-tool-selector finding")
	}
	if _, ok := findingsByRef["mcp-empty/no-security-policy"]; !ok {
		t.Error("expected mcp-empty/no-security-policy finding")
	}
	if _, ok := findingsByRef["mcp-empty/no-tool-selector"]; ok {
		t.Error("mcp-empty with 0 backends should not produce no-tool-selector finding")
	}
	if _, ok := findingsByRef["rt-covered/no-cost-or-quota"]; ok {
		t.Error("rt-covered should be suppressed by backend QuotaPolicy")
	}
	if fr, ok := findingsByRef["rt-blind/no-cost-or-quota"]; !ok || fr.Severity != model.SeverityLow {
		t.Errorf("expected Low FinOps finding for rt-blind, got ok=%v fr=%+v", ok, fr)
	}
}

func TestObservationsModelDriftAndRouteEdgesP61(t *testing.T) {
	at := time.Date(2026, 7, 5, 11, 0, 0, 0, time.UTC)
	f := aggregate([]k8sObject{{
		Kind:     "AIGatewayRoute",
		Metadata: objMeta{Name: "chat-rt", Namespace: "prod"},
		Spec: objSpec{
			Rules: []routeRule{{
				LLMRequestCosts: []json.RawMessage{json.RawMessage(`{"metadataKey":"cost"}`)},
				BackendRefs: []aiRouteBackendRef{
					{Name: "be-approved", ModelNameOverride: "GPT-4o"},
					{Name: "be-drift", ModelNameOverride: "rogue-model-x"},
					{Name: "be-no-override"},
				},
			}},
		},
	}})

	s := New()
	s.approvedModels = parseSet("gpt-4o, claude-sonnet")
	obs := s.observations(f, at)

	var edges []model.EdgeObservation
	var drifts []model.FindingReport
	for _, o := range obs {
		switch v := o.(type) {
		case model.EdgeObservation:
			edges = append(edges, v)
		case model.FindingReport:
			if v.SubjectKind == subjectModelPol {
				drifts = append(drifts, v)
			}
		}
	}
	if len(edges) != 3 {
		t.Fatalf("expected 3 route->backend edges, got %d", len(edges))
	}
	if edges[0].Source != model.SignalConfig || edges[0].Confidence != model.ConfidenceAttributed || edges[0].ResourceKind != resourceBackend {
		t.Fatalf("unexpected edge metadata: %+v", edges[0])
	}
	if len(drifts) != 1 || drifts[0].SubjectRef != "drift/rogue-model-x" || drifts[0].Severity != model.SeverityHigh {
		t.Fatalf("expected 1 High drift finding for rogue-model-x, got %+v", drifts)
	}
}

func TestSourceLifecycleDirectoryAndHelpersP61(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 2 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}

	// Empty config_path is a no-op.
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
		t.Fatalf("Open empty: %v", err)
	}
	sink := &p61EnvoySink{}
	if err := s.Gather(context.Background(), sink); err != nil || len(sink.obs) != 0 {
		t.Fatalf("Gather empty: err=%v obs=%d", err, len(sink.obs))
	}

	// Nonexistent path is a no-op.
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"config_path": filepath.Join(t.TempDir(), "does-not-exist")}}); err != nil {
		t.Fatalf("Open missing: %v", err)
	}
	if err := s.Gather(context.Background(), sink); err != nil || len(sink.obs) != 0 {
		t.Fatalf("Gather missing: err=%v obs=%d", err, len(sink.obs))
	}

	// Directory scan with mixed file types.
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "subdir"), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "readme.md"), []byte("# ignore"), 0o600); err != nil {
		t.Fatalf("write md: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "backend.yml"), []byte("kind: AIServiceBackend\nmetadata:\n  name: be1\n  namespace: default\n"), 0o600); err != nil {
		t.Fatalf("write yml: %v", err)
	}

	s.now = func() time.Time { return time.Date(2026, 7, 5, 12, 0, 0, 0, time.UTC) }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"config_path": dir}}); err != nil {
		t.Fatalf("Open dir: %v", err)
	}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather dir: %v", err)
	}
	if len(sink.obs) < 2 {
		t.Fatalf("expected inventory + backend findings, got %d", len(sink.obs))
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Helpers: isConfigFile, readCapped, parseSet, firstNonEmpty.
	if !isConfigFile("a.YAML") || !isConfigFile("b.json") || isConfigFile("c.ini") {
		t.Fatal("unexpected isConfigFile results")
	}
	capPath := filepath.Join(dir, "cap.yaml")
	if err := os.WriteFile(capPath, []byte("abcdefghij"), 0o600); err != nil {
		t.Fatalf("write capPath: %v", err)
	}
	b, ok := readCapped(capPath, 5)
	if !ok || string(b) != "abcde" {
		t.Fatalf("readCapped = (%q, %v), want ('abcde', true)", string(b), ok)
	}
	if _, ok := readCapped(filepath.Join(dir, "nope.yaml"), 5); ok {
		t.Fatal("expected readCapped missing file to return false")
	}
	if parseSet(" , ") != nil {
		t.Fatal("expected nil parseSet for blank CSV")
	}
	if got := firstNonEmpty("  ", "ns-a", "ns-b"); got != "ns-a" {
		t.Errorf("firstNonEmpty = %q, want ns-a", got)
	}
	if got := firstNonEmpty("", " "); got != "" {
		t.Errorf("firstNonEmpty blank = %q, want empty", got)
	}
}
