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

type stubSink struct {
	edges []model.EdgeObservation
	err   error
}

func (s *stubSink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if e, ok := obs.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func TestIsInferenceDocCoverage(t *testing.T) {
	tests := []struct {
		name string
		doc  document
		want bool
	}{
		{name: "GA InferencePool", doc: document{APIVersion: "inference.networking.k8s.io/v1", Kind: "InferencePool"}, want: true},
		{name: "GA InferenceObjective", doc: document{APIVersion: "inference.networking.k8s.io/v1", Kind: "InferenceObjective"}, want: true},
		{name: "alpha InferenceModel", doc: document{APIVersion: "inference.networking.x-k8s.io/v1alpha2", Kind: "InferenceModel"}, want: true},
		{name: "out of scope kind in GA group", doc: document{APIVersion: "inference.networking.k8s.io/v1", Kind: "InferencePoolImport"}, want: false},
		{name: "wrong api group", doc: document{APIVersion: "apps/v1", Kind: "Deployment"}, want: false},
		{name: "empty doc", doc: document{}, want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isInferenceDoc(tc.doc); got != tc.want {
				t.Fatalf("isInferenceDoc(%+v) = %v, want %v", tc.doc, got, tc.want)
			}
		})
	}
}

func TestNamespaceOfAndPoolOriginCoverage(t *testing.T) {
	nsTests := []struct {
		name string
		meta objectMeta
		want string
	}{
		{name: "explicit", meta: objectMeta{Namespace: "ml-serving"}, want: "ml-serving"},
		{name: "trimmed", meta: objectMeta{Namespace: "  gpu  "}, want: "gpu"},
		{name: "default when empty", meta: objectMeta{}, want: defaultNamespace},
	}
	for _, tc := range nsTests {
		t.Run("ns/"+tc.name, func(t *testing.T) {
			if got := namespaceOf(document{Metadata: tc.meta}); got != tc.want {
				t.Errorf("namespaceOf = %q, want %q", got, tc.want)
			}
		})
	}

	originTests := []struct {
		name   string
		doc    document
		want   string
		wantOK bool
	}{
		{
			name: "endpointPickerRef wins over extensionRef and metadata",
			doc: document{
				Metadata: objectMeta{Name: "pool-a"},
				Spec: spec{
					EndpointPickerRef: &objectRef{Name: "epp-ga"},
					ExtensionRef:      &objectRef{Name: "epp-alpha"},
				},
			},
			want:   "epp-ga",
			wantOK: true,
		},
		{
			name: "blank endpointPickerRef falls through to extensionRef",
			doc: document{
				Metadata: objectMeta{Name: "pool-a"},
				Spec: spec{
					EndpointPickerRef: &objectRef{Name: "   "},
					ExtensionRef:      &objectRef{Name: "  epp-alpha  "},
				},
			},
			want:   "epp-alpha",
			wantOK: true,
		},
		{
			name:   "falls back to metadata name",
			doc:    document{Metadata: objectMeta{Name: "pool-bare"}},
			want:   "pool-bare",
			wantOK: true,
		},
		{
			name:   "all missing returns false",
			doc:    document{},
			want:   "",
			wantOK: false,
		},
	}
	for _, tc := range originTests {
		t.Run("origin/"+tc.name, func(t *testing.T) {
			got, ok := poolOrigin(tc.doc)
			if got != tc.want || ok != tc.wantOK {
				t.Errorf("poolOrigin = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestModelIdentityAndPoolRefNameCoverage(t *testing.T) {
	idTests := []struct {
		name   string
		doc    document
		want   string
		wantOK bool
	}{
		{
			name:   "modelName wins over metadata name",
			doc:    document{Metadata: objectMeta{Name: "obj-a"}, Spec: spec{ModelName: "  llama-3  "}},
			want:   "llama-3",
			wantOK: true,
		},
		{
			name:   "falls back to metadata name",
			doc:    document{Metadata: objectMeta{Name: "  obj-b  "}},
			want:   "obj-b",
			wantOK: true,
		},
		{
			name:   "both empty returns false",
			doc:    document{},
			want:   "",
			wantOK: false,
		},
	}
	for _, tc := range idTests {
		t.Run("identity/"+tc.name, func(t *testing.T) {
			got, ok := modelIdentity(tc.doc)
			if got != tc.want || ok != tc.wantOK {
				t.Errorf("modelIdentity = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.wantOK)
			}
		})
	}

	if got := poolRefName(document{}); got != "" {
		t.Errorf("nil PoolRef = %q, want empty", got)
	}
	if got := poolRefName(document{Spec: spec{PoolRef: &poolRef{Name: "  pool-1  "}}}); got != "pool-1" {
		t.Errorf("poolRefName = %q, want pool-1", got)
	}
}

func TestBuildEdgeCoverage(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name        string
		doc         document
		wantOK      bool
		wantOrigin  string
		wantResKind string
		wantResRef  string
	}{
		{
			name: "valid InferencePool",
			doc: document{
				Kind:     kindInferencePool,
				Metadata: objectMeta{Name: "vllm-pool", Namespace: "ai"},
				Spec:     spec{EndpointPickerRef: &objectRef{Name: "vllm-epp"}},
			},
			wantOK:      true,
			wantOrigin:  "vllm-epp",
			wantResKind: resourcePool,
			wantResRef:  "ai/vllm-pool",
		},
		{
			name: "InferencePool missing metadata name skipped",
			doc: document{
				Kind: kindInferencePool,
				Spec: spec{EndpointPickerRef: &objectRef{Name: "vllm-epp"}},
			},
			wantOK: false,
		},
		{
			name:   "InferencePool missing origin and name skipped",
			doc:    document{Kind: kindInferencePool},
			wantOK: false,
		},
		{
			name: "valid InferenceModel",
			doc: document{
				Kind:     kindInferenceModel,
				Metadata: objectMeta{Name: "m-obj", Namespace: "ai"},
				Spec:     spec{ModelName: "claude-sonnet", PoolRef: &poolRef{Name: "vllm-pool"}},
			},
			wantOK:      true,
			wantOrigin:  "claude-sonnet",
			wantResKind: resourceModel,
			wantResRef:  "ai/claude-sonnet -> ai/vllm-pool",
		},
		{
			name: "InferenceObjective missing poolRef skipped",
			doc: document{
				Kind:     kindInferenceObjective,
				Metadata: objectMeta{Name: "obj-no-pool"},
			},
			wantOK: false,
		},
		{
			name: "InferenceObjective missing identity skipped",
			doc: document{
				Kind: kindInferenceObjective,
				Spec: spec{PoolRef: &poolRef{Name: "pool-1"}},
			},
			wantOK: false,
		},
		{
			name:   "unsupported kind skipped",
			doc:    document{Kind: "Service", Metadata: objectMeta{Name: "svc"}},
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			edge, ok := buildEdge(tc.doc, now)
			if ok != tc.wantOK {
				t.Fatalf("buildEdge ok = %v, want %v (edge=%+v)", ok, tc.wantOK, edge)
			}
			if !tc.wantOK {
				return
			}
			if edge.OriginRef != tc.wantOrigin || edge.ResourceKind != tc.wantResKind || edge.ResourceRef != tc.wantResRef {
				t.Errorf("edge = %+v, want origin=%q resKind=%q resRef=%q", edge, tc.wantOrigin, tc.wantResKind, tc.wantResRef)
			}
			if edge.Source != model.SignalPolicy || edge.Mode != model.ModeReadWrite || !edge.ObservedAt.Equal(now) {
				t.Errorf("unexpected edge contract fields: %+v", edge)
			}
		})
	}
}

func TestRawAnyAndGatherErrorsCoverage(t *testing.T) {
	// rawAny discards both flat maps and nested selectors without error.
	var d1, d2 document
	if err := yaml.Unmarshal([]byte("spec:\n  selector:\n    app: vllm\n"), &d1); err != nil {
		t.Fatalf("unmarshal flat selector: %v", err)
	}
	if err := yaml.Unmarshal([]byte("spec:\n  selector:\n    matchLabels:\n      app: vllm\n"), &d2); err != nil {
		t.Fatalf("unmarshal nested selector: %v", err)
	}

	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ignore.txt"), []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	jsonManifest := `{"apiVersion":"inference.networking.k8s.io/v1","kind":"InferencePool","metadata":{"name":"json-pool"}}`
	if err := os.WriteFile(filepath.Join(dir, "pool.json"), []byte(jsonManifest), 0o600); err != nil {
		t.Fatal(err)
	}

	s := New()
	s.now = func() time.Time { return now }
	if !s.clock().Equal(now) {
		t.Errorf("clock = %v, want %v", s.clock(), now)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatal(err)
	}
	files, err := s.listFiles()
	if err != nil {
		t.Fatalf("listFiles: %v", err)
	}
	if len(files) != 1 || filepath.Base(files[0]) != "pool.json" {
		t.Fatalf("listFiles = %v, want [pool.json]", files)
	}

	sink := &stubSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.edges) != 1 || sink.edges[0].ResourceRef != "default/json-pool" {
		t.Fatalf("unexpected edges: %+v", sink.edges)
	}

	wantErr := errors.New("emit error")
	if err := s.Gather(context.Background(), &stubSink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather sink err = %v, want %v", err, wantErr)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, &stubSink{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather canceled = %v, want context.Canceled", err)
	}

	badPath := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(badPath, []byte(":\n  - [broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := decodeFile(badPath); err == nil {
		t.Fatal("decodeFile malformed YAML = nil, want error")
	}

	missing := New()
	_ = missing.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": filepath.Join(dir, "missing.yaml")}})
	if err := missing.Gather(context.Background(), &stubSink{}); err == nil {
		t.Fatal("Gather missing path = nil, want error")
	}
}
