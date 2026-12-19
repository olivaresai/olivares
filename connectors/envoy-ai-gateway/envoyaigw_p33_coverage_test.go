// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package envoyaigw

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p33CaptureSink struct {
	obs     []model.Observation
	failAt  int
	failErr error
}

func (s *p33CaptureSink) Emit(_ context.Context, o model.Observation) error {
	if s.failErr != nil && len(s.obs) >= s.failAt {
		return s.failErr
	}
	s.obs = append(s.obs, o)
	return nil
}

func p33FindFinding(obs []model.Observation, kind, ref string) (model.FindingReport, bool) {
	for _, o := range obs {
		if f, ok := o.(model.FindingReport); ok && f.SubjectKind == kind && f.SubjectRef == ref {
			return f, true
		}
	}
	return model.FindingReport{}, false
}

func TestPresentAndDecodeObjectsP33(t *testing.T) {
	cases := []struct {
		name string
		raw  json.RawMessage
		want bool
	}{
		{name: "nil", raw: nil, want: false},
		{name: "empty", raw: json.RawMessage(""), want: false},
		{name: "null", raw: json.RawMessage("null"), want: false},
		{name: "padded_null", raw: json.RawMessage("  null \n"), want: false},
		{name: "empty_obj", raw: json.RawMessage("{}"), want: true},
		{name: "populated_obj", raw: json.RawMessage(`{"allow":["read"]}`), want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := present(tc.raw); got != tc.want {
				t.Fatalf("present(%q) = %v, want %v", string(tc.raw), got, tc.want)
			}
		})
	}

	if got := decodeObjects(nil); len(got) != 0 {
		t.Fatalf("decodeObjects(nil) = %d, want 0", len(got))
	}
	if got := decodeObjects([]byte("---\n---\n")); len(got) != 0 {
		t.Fatalf("decodeObjects(empty docs) = %d, want 0", len(got))
	}

	// List flattening + object without kind/name skipped + malformed trailing doc stops cleanly.
	stream := "" +
		"kind: List\nitems:\n  - kind: AIServiceBackend\n    metadata:\n      name: b1\n      namespace: ns1\n" +
		"---\n" +
		"other: value\n" +
		"---\n" +
		": [malformed\n"
	objs := decodeObjects([]byte(stream))
	if len(objs) != 1 || objs[0].Metadata.Name != "b1" {
		t.Fatalf("decodeObjects returned %+v, want 1 object b1", objs)
	}
}

func TestCrossNamespacePolicyQuotaAndSecuredMCPP33(t *testing.T) {
	objs := []k8sObject{
		{
			Kind:     "AIServiceBackend",
			Metadata: objMeta{Name: "b-cross", Namespace: "team-a"},
			Spec:     objSpec{Schema: &apiSchema{Name: "Anthropic"}},
		},
		{
			Kind:     "BackendSecurityPolicy",
			Metadata: objMeta{Name: "bsp-cross", Namespace: "platform"},
			Spec: objSpec{
				TargetRefs: []nameRef{{Name: "b-cross", Namespace: "team-a"}},
			},
		},
		{
			Kind:     "QuotaPolicy",
			Metadata: objMeta{Name: "qp-backend", Namespace: "team-a"},
			Spec: objSpec{
				TargetRefs: []nameRef{{Name: "b-cross"}},
			},
		},
		{
			Kind:     "AIGatewayRoute",
			Metadata: objMeta{Name: "r-via-backend-quota", Namespace: "team-a"},
			Spec: objSpec{
				Rules: []routeRule{
					{
						BackendRefs: []aiRouteBackendRef{
							{Name: "b-cross", ModelNameOverride: "claude-4"},
						},
					},
				},
			},
		},
		{
			Kind:     "MCPRoute",
			Metadata: objMeta{Name: "mcp-backend-secured", Namespace: "team-a"},
			Spec: objSpec{
				BackendRefs: []mcpBackendRef{
					{
						Name:           "tools-be",
						SecurityPolicy: json.RawMessage(`{"type":"APIKey"}`),
						ToolSelector:   json.RawMessage(`{"include":["search"]}`),
					},
				},
			},
		},
		{
			Kind:     "MCPRoute",
			Metadata: objMeta{Name: "mcp-empty-backends", Namespace: "team-a"},
			Spec: objSpec{
				SecurityPolicy: json.RawMessage(`{"type":"OAuth"}`),
			},
		},
	}

	f := aggregate(objs)
	src := New()
	src.approvedModels = parseSet("CLAUDE-4")
	obs := src.observations(f, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))

	for _, o := range obs {
		if rep, ok := o.(model.FindingReport); ok {
			if rep.Kind == "posture" {
				t.Fatalf("unexpected posture finding when all controls are satisfied: %+v", rep)
			}
		}
	}
	if _, ok := p33FindFinding(obs, subjectInventory, "gateway"); !ok {
		t.Fatal("expected inventory finding")
	}
}

func TestReadObjectsSingleFileCappedAndSinkErrorP33(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "subdir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("ignored"), 0o600); err != nil {
		t.Fatal(err)
	}
	singlePath := filepath.Join(dir, "backend.yml")
	manifest := "kind: AIServiceBackend\nmetadata:\n  name: solo-backend\n  namespace: default\n"
	if err := os.WriteFile(singlePath, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}

	src := New()
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"config_path": singlePath}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if src.clock().IsZero() {
		t.Fatal("default clock returned zero time")
	}

	sink := &p33CaptureSink{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if _, ok := p33FindFinding(sink.obs, subjectBackend, "solo-backend"); !ok {
		t.Fatal("expected unauthenticated finding for solo-backend")
	}

	wantErr := errors.New("emit failed")
	failSink := &p33CaptureSink{failAt: 0, failErr: wantErr}
	if err := src.Gather(context.Background(), failSink); !errors.Is(err, wantErr) {
		t.Fatalf("Gather error = %v, want %v", err, wantErr)
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Missing path yields zero observations.
	missing := New()
	_ = missing.Open(context.Background(), sdk.Config{Settings: map[string]string{"config_path": filepath.Join(dir, "missing.yaml")}})
	emptySink := &p33CaptureSink{}
	if err := missing.Gather(context.Background(), emptySink); err != nil {
		t.Fatalf("Gather missing: %v", err)
	}
	if len(emptySink.obs) != 0 {
		t.Fatalf("expected 0 observations for missing path, got %d", len(emptySink.obs))
	}

	// readCapped truncates and handles missing file.
	capped, ok := readCapped(singlePath, 8)
	if !ok || len(capped) != 8 {
		t.Fatalf("readCapped(8) = len %d ok=%v, want 8 true", len(capped), ok)
	}
	if _, ok := readCapped(filepath.Join(dir, "absent"), 8); ok {
		t.Fatal("readCapped on missing file should return false")
	}
}

func TestHelpersSortingAndParsersP33(t *testing.T) {
	if got := firstNonEmpty("", "  ", "ns-a", "ns-b"); got != "ns-a" {
		t.Fatalf("firstNonEmpty = %q, want ns-a", got)
	}
	if got := firstNonEmpty("", " "); got != "" {
		t.Fatalf("firstNonEmpty blank = %q, want empty", got)
	}
	if got := parseSet(" , "); got != nil {
		t.Fatalf("parseSet blank = %v, want nil", got)
	}
	if got := parseSet("Model-A, model-a, Model-B"); len(got) != 2 {
		t.Fatalf("parseSet len = %d, want 2", len(got))
	}

	ns := sortedNsNames([]nsName{{ns: "b", name: "z"}, {ns: "a", name: "y"}, {ns: "a", name: "x"}})
	if ns[0].key() != "a/x" || ns[1].key() != "a/y" || ns[2].key() != "b/z" {
		t.Fatalf("sortedNsNames = %+v", ns)
	}
	rts := sortedRoutes([]routeFact{{ns: "b", name: "r2"}, {ns: "a", name: "r1"}})
	if rts[0].name != "r1" || rts[1].name != "r2" {
		t.Fatalf("sortedRoutes = %+v", rts)
	}
	mcps := sortedMCP([]mcpFact{{ns: "b", name: "m2"}, {ns: "a", name: "m1"}})
	if mcps[0].name != "m1" || mcps[1].name != "m2" {
		t.Fatalf("sortedMCP = %+v", mcps)
	}
	for _, f := range []string{"x.json", "y.YAML", "z.yml"} {
		if !isConfigFile(f) {
			t.Fatalf("isConfigFile(%q) = false", f)
		}
	}
	for _, f := range []string{"x.txt", "y.xml"} {
		if isConfigFile(f) {
			t.Fatalf("isConfigFile(%q) = true", f)
		}
	}
}
