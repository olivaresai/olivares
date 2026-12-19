// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package inferencegateway

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p61IGSink struct {
	obs []model.Observation
	err error
}

func (s *p61IGSink) Emit(_ context.Context, o model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.obs = append(s.obs, o)
	return nil
}

func TestIsInferenceDocAndNamespaceHelpersP61(t *testing.T) {
	cases := []struct {
		api  string
		kind string
		want bool
	}{
		{"inference.networking.k8s.io/v1", kindInferencePool, true},
		{"inference.networking.k8s.io/v1", kindInferenceObjective, true},
		{"inference.networking.x-k8s.io/v1alpha2", kindInferenceModel, true},
		{"inference.networking.k8s.io/v1", "InferencePoolImport", false},
		{"apps/v1", "Deployment", false},
		{"", kindInferencePool, false},
	}
	for _, tc := range cases {
		if got := isInferenceDoc(document{APIVersion: tc.api, Kind: tc.kind}); got != tc.want {
			t.Errorf("isInferenceDoc(%q, %q) = %v, want %v", tc.api, tc.kind, got, tc.want)
		}
	}

	if ns := namespaceOf(document{Metadata: objectMeta{Namespace: " ml-prod "}}); ns != "ml-prod" {
		t.Errorf("namespaceOf = %q, want ml-prod", ns)
	}
	if ns := namespaceOf(document{Metadata: objectMeta{Namespace: "   "}}); ns != defaultNamespace {
		t.Errorf("namespaceOf blank = %q, want %q", ns, defaultNamespace)
	}
}

func TestPoolOriginAndModelIdentityResolutionP61(t *testing.T) {
	// EndpointPickerRef takes precedence over ExtensionRef and Metadata.Name.
	d1 := document{
		Metadata: objectMeta{Name: "pool-a"},
		Spec: spec{
			EndpointPickerRef: &objectRef{Name: "epp-ga"},
			ExtensionRef:      &objectRef{Name: "epp-alpha"},
		},
	}
	if got, ok := poolOrigin(d1); !ok || got != "epp-ga" {
		t.Fatalf("poolOrigin(d1) = (%q, %v), want ('epp-ga', true)", got, ok)
	}

	// ExtensionRef takes precedence over Metadata.Name when EndpointPickerRef is empty.
	d2 := document{
		Metadata: objectMeta{Name: "pool-a"},
		Spec: spec{
			EndpointPickerRef: &objectRef{Name: "   "},
			ExtensionRef:      &objectRef{Name: "epp-alpha"},
		},
	}
	if got, ok := poolOrigin(d2); !ok || got != "epp-alpha" {
		t.Fatalf("poolOrigin(d2) = (%q, %v), want ('epp-alpha', true)", got, ok)
	}

	// Fallback to Metadata.Name, and false when all empty.
	if got, ok := poolOrigin(document{Metadata: objectMeta{Name: "pool-only"}}); !ok || got != "pool-only" {
		t.Fatalf("poolOrigin fallback = (%q, %v)", got, ok)
	}
	if _, ok := poolOrigin(document{}); ok {
		t.Fatal("expected poolOrigin empty to return false")
	}

	// modelIdentity precedence: Spec.ModelName > Metadata.Name > false.
	if got, ok := modelIdentity(document{Metadata: objectMeta{Name: "obj-name"}, Spec: spec{ModelName: "llama-70b"}}); !ok || got != "llama-70b" {
		t.Fatalf("modelIdentity spec = (%q, %v)", got, ok)
	}
	if got, ok := modelIdentity(document{Metadata: objectMeta{Name: "obj-name"}}); !ok || got != "obj-name" {
		t.Fatalf("modelIdentity meta = (%q, %v)", got, ok)
	}
	if _, ok := modelIdentity(document{}); ok {
		t.Fatal("expected modelIdentity empty to return false")
	}

	// poolRefName nil vs set.
	if poolRefName(document{}) != "" {
		t.Fatal("expected empty poolRefName for nil PoolRef")
	}
	if got := poolRefName(document{Spec: spec{PoolRef: &poolRef{Name: " gpu-pool "}}}); got != "gpu-pool" {
		t.Errorf("poolRefName = %q, want gpu-pool", got)
	}

	// rawAny discards both flat and nested YAML selector shapes without error.
	var parsed document
	rawYAML := "apiVersion: inference.networking.k8s.io/v1\nkind: InferencePool\nmetadata:\n  name: p1\nspec:\n  selector:\n    matchLabels:\n      app: vllm\n"
	if err := yaml.Unmarshal([]byte(rawYAML), &parsed); err != nil {
		t.Fatalf("yaml.Unmarshal rawAny failed: %v", err)
	}
}

func TestBuildEdgeAllKindsAndSkipsP61(t *testing.T) {
	now := time.Date(2026, 7, 4, 8, 0, 0, 0, time.UTC)

	// InferencePool missing name is skipped even if EPP is present.
	if _, ok := buildEdge(document{Kind: kindInferencePool, Spec: spec{EndpointPickerRef: &objectRef{Name: "epp"}}}, now); ok {
		t.Fatal("expected InferencePool without metadata.name to be skipped")
	}

	poolEdge, ok := buildEdge(document{
		Kind:     kindInferencePool,
		Metadata: objectMeta{Name: "vllm-pool", Namespace: "ai"},
		Spec:     spec{EndpointPickerRef: &objectRef{Name: "vllm-epp"}},
	}, now)
	if !ok || poolEdge.OriginRef != "vllm-epp" || poolEdge.ResourceKind != resourcePool || poolEdge.ResourceRef != "ai/vllm-pool" {
		t.Fatalf("unexpected poolEdge: ok=%v edge=%+v", ok, poolEdge)
	}
	if poolEdge.Source != model.SignalPolicy || poolEdge.Mode != model.ModeReadWrite || poolEdge.Confidence != model.ConfidenceAttributed || poolEdge.ToolRef != toolRef {
		t.Fatalf("unexpected poolEdge metadata: %+v", poolEdge)
	}

	// InferenceModel missing poolRef is skipped.
	if _, ok := buildEdge(document{Kind: kindInferenceModel, Spec: spec{ModelName: "m1"}}, now); ok {
		t.Fatal("expected InferenceModel without poolRef to be skipped")
	}

	// InferenceObjective uses metadata.name and default namespace.
	objEdge, ok := buildEdge(document{
		Kind:     kindInferenceObjective,
		Metadata: objectMeta{Name: "chat-objective"},
		Spec:     spec{PoolRef: &poolRef{Name: "vllm-pool"}},
	}, now)
	if !ok || objEdge.OriginRef != "chat-objective" || objEdge.ResourceKind != resourceModel || objEdge.ResourceRef != "default/chat-objective -> default/vllm-pool" {
		t.Fatalf("unexpected objective edge: ok=%v edge=%+v", ok, objEdge)
	}

	// Unknown kind is skipped.
	if _, ok := buildEdge(document{Kind: "Service", Metadata: objectMeta{Name: "s"}}, now); ok {
		t.Fatal("expected unknown kind to be skipped")
	}
}

func TestDecodeFileMultiDocYAMLAndJSONP61(t *testing.T) {
	dir := t.TempDir()

	multiPath := filepath.Join(dir, "manifests.yaml")
	multiYAML := `---
# comment-only document
---
apiVersion: v1
kind: Service
metadata:
  name: ignored-svc
---
apiVersion: inference.networking.k8s.io/v1
kind: InferencePool
metadata:
  name: pool-1
  namespace: prod
spec:
  endpointPickerRef:
    name: epp-1
---
apiVersion: inference.networking.x-k8s.io/v1alpha2
kind: InferenceModel
metadata:
  name: model-crd
  namespace: prod
spec:
  modelName: qwen-32b
  poolRef:
    name: pool-1
`
	if err := os.WriteFile(multiPath, []byte(multiYAML), 0o600); err != nil {
		t.Fatalf("write multiPath: %v", err)
	}
	docs, err := decodeFile(multiPath)
	if err != nil {
		t.Fatalf("decodeFile multi: %v", err)
	}
	if len(docs) != 2 {
		t.Fatalf("expected 2 inference docs, got %d", len(docs))
	}

	jsonPath := filepath.Join(dir, "obj.json")
	jsonDoc := `{"apiVersion":"inference.networking.k8s.io/v1","kind":"InferenceObjective","metadata":{"name":"obj-1"},"spec":{"poolRef":{"name":"pool-1"}}}`
	if err := os.WriteFile(jsonPath, []byte(jsonDoc), 0o600); err != nil {
		t.Fatalf("write jsonPath: %v", err)
	}
	jdocs, err := decodeFile(jsonPath)
	if err != nil || len(jdocs) != 1 {
		t.Fatalf("decodeFile json: err=%v docs=%d", err, len(jdocs))
	}

	badPath := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(badPath, []byte("spec: [unclosed"), 0o600); err != nil {
		t.Fatalf("write badPath: %v", err)
	}
	if _, err := decodeFile(badPath); err == nil {
		t.Fatal("expected error for malformed YAML")
	}
	if _, err := decodeFile(filepath.Join(dir, "missing.yaml")); err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestSourceOpenGatherDirectoryAndCancelP61(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 1 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err == nil {
		t.Fatal("expected error when path is missing")
	}

	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("ignored"), 0o600); err != nil {
		t.Fatalf("write txt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "01-pool.yml"), []byte("apiVersion: inference.networking.k8s.io/v1\nkind: InferencePool\nmetadata:\n  name: p1\n"), 0o600); err != nil {
		t.Fatalf("write yml: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "02-obj.json"), []byte(`{"apiVersion":"inference.networking.k8s.io/v1","kind":"InferenceObjective","metadata":{"name":"o1"},"spec":{"poolRef":{"name":"p1"}}}`), 0o600); err != nil {
		t.Fatalf("write json: %v", err)
	}

	s.now = func() time.Time { return time.Date(2026, 7, 4, 10, 0, 0, 0, time.UTC) }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatalf("Open dir: %v", err)
	}

	sink := &p61IGSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather dir: %v", err)
	}
	if len(sink.obs) != 2 {
		t.Fatalf("expected 2 edges, got %d", len(sink.obs))
	}

	// Context cancellation returns ctx.Err().
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(canceledCtx, &p61IGSink{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	// Sink error propagation.
	emitErr := errors.New("emit failed")
	if err := s.Gather(context.Background(), &p61IGSink{err: emitErr}); !errors.Is(err, emitErr) {
		t.Fatalf("expected emitErr, got %v", err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
