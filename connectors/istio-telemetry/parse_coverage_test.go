// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package istiotelemetry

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
	findings []model.FindingReport
	err      error
}

func (s *stubSink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if f, ok := obs.(model.FindingReport); ok {
		s.findings = append(s.findings, f)
	}
	return nil
}

func TestIsTelemetryDocAndRefsCoverage(t *testing.T) {
	tests := []struct {
		name    string
		doc     document
		wantDoc bool
		wantNS  string
		wantRef string
	}{
		{
			name:    "v1 telemetry explicit namespace",
			doc:     document{APIVersion: "telemetry.istio.io/v1", Kind: "Telemetry", Metadata: objectMeta{Name: "mesh", Namespace: "istio-system"}},
			wantDoc: true,
			wantNS:  "istio-system",
			wantRef: "istio-system/mesh",
		},
		{
			name:    "v1alpha1 telemetry omitted namespace",
			doc:     document{APIVersion: "telemetry.istio.io/v1alpha1", Kind: "Telemetry", Metadata: objectMeta{Name: "  app-tel  "}},
			wantDoc: true,
			wantNS:  defaultNamespace,
			wantRef: "default/app-tel",
		},
		{
			name:    "wrong kind",
			doc:     document{APIVersion: "telemetry.istio.io/v1", Kind: "VirtualService", Metadata: objectMeta{Name: "vs"}},
			wantDoc: false,
			wantNS:  defaultNamespace,
			wantRef: "default/vs",
		},
		{
			name:    "wrong api group",
			doc:     document{APIVersion: "networking.istio.io/v1", Kind: "Telemetry", Metadata: objectMeta{Name: "t", Namespace: "ns1"}},
			wantDoc: false,
			wantNS:  "ns1",
			wantRef: "ns1/t",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isTelemetryDoc(tc.doc); got != tc.wantDoc {
				t.Errorf("isTelemetryDoc = %v, want %v", got, tc.wantDoc)
			}
			if got := namespaceOf(tc.doc); got != tc.wantNS {
				t.Errorf("namespaceOf = %q, want %q", got, tc.wantNS)
			}
			if got := subjectRef(tc.doc); got != tc.wantRef {
				t.Errorf("subjectRef = %q, want %q", got, tc.wantRef)
			}
		})
	}
}

func TestBoolValueUnmarshalYAMLCoverage(t *testing.T) {
	type holder struct {
		Disabled boolValue `yaml:"disabled"`
	}
	tests := []struct {
		name     string
		input    string
		wantTrue bool
	}{
		{name: "bare true", input: "disabled: true\n", wantTrue: true},
		{name: "bare false", input: "disabled: false\n", wantTrue: false},
		{name: "wrapper true", input: "disabled:\n  value: true\n", wantTrue: true},
		{name: "wrapper false", input: "disabled:\n  value: false\n", wantTrue: false},
		{name: "absent", input: "{}\n", wantTrue: false},
		{name: "null", input: "disabled: null\n", wantTrue: false},
		{name: "unrecognized string", input: "disabled: maybe\n", wantTrue: false},
		{name: "unrecognized list", input: "disabled: [1, 2]\n", wantTrue: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var h holder
			if err := yaml.Unmarshal([]byte(tc.input), &h); err != nil {
				t.Fatalf("yaml.Unmarshal(%q): %v", tc.input, err)
			}
			if got := h.Disabled.True(); got != tc.wantTrue {
				t.Fatalf("Disabled.True() = %v, want %v", got, tc.wantTrue)
			}
		})
	}
}

func TestClassifyDocAndReorderCoverage(t *testing.T) {
	bTrue := boolValue{value: true, set: true}
	bFalse := boolValue{value: false, set: true}

	tests := []struct {
		name string
		spec telemetrySpec
		want []posture
	}{
		{
			name: "empty spec yields no postures",
			spec: telemetrySpec{},
			want: nil,
		},
		{
			name: "mixed enabled and disabled deduped and ordered disabled-first",
			spec: telemetrySpec{
				Metrics: []metrics{
					{Overrides: []metricOverride{{Disabled: bFalse}}},
					{Overrides: []metricOverride{{Disabled: bFalse}, {Disabled: bTrue}}},
					{Overrides: []metricOverride{{Disabled: bTrue}}},
				},
				Tracing: []tracing{
					{DisableSpanReporting: bFalse},
					{DisableSpanReporting: bTrue},
					{DisableSpanReporting: bTrue},
				},
				AccessLogging: []accessLogging{
					{Disabled: bFalse},
					{Disabled: bFalse},
				},
			},
			want: []posture{
				{signal: signalTracing, disabled: true},
				{signal: signalMetrics, disabled: true},
				{signal: signalAccessLogging, disabled: false},
				{signal: signalTracing, disabled: false},
				{signal: signalMetrics, disabled: false},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyDoc(document{Spec: tc.spec})
			if len(got) != len(tc.want) {
				t.Fatalf("len(classifyDoc) = %d (%+v), want %d (%+v)", len(got), got, len(tc.want), tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("posture[%d] = %+v, want %+v", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestSignalLabelAndScopeOfCoverage(t *testing.T) {
	labelTests := []struct {
		sig  string
		want string
	}{
		{signalAccessLogging, "access logging"},
		{signalTracing, "tracing"},
		{signalMetrics, "metrics"},
		{"custom_signal", "custom_signal"},
	}
	for _, tc := range labelTests {
		if got := signalLabel(tc.sig); got != tc.want {
			t.Errorf("signalLabel(%q) = %q, want %q", tc.sig, got, tc.want)
		}
	}

	scopeTests := []struct {
		name string
		doc  document
		want string
	}{
		{
			name: "no matchLabels uses namespace",
			doc:  document{Metadata: objectMeta{Name: "t", Namespace: "prod"}},
			want: "namespace prod",
		},
		{
			name: "matchLabels sorted alphabetically",
			doc: document{
				Metadata: objectMeta{Name: "t"},
				Spec: telemetrySpec{
					Selector: selector{MatchLabels: map[string]string{"version": "v1", "app": "api"}},
				},
			},
			want: "workloads {app=api,version=v1}",
		},
	}
	for _, tc := range scopeTests {
		t.Run(tc.name, func(t *testing.T) {
			if got := scopeOf(tc.doc); got != tc.want {
				t.Errorf("scopeOf = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBuildFindingsAndGatherErrorsCoverage(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return now }

	if d := s.Descriptor(); d.Name != Name || d.Type != sdk.TypeSource {
		t.Errorf("unexpected descriptor: %+v", d)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close = %v, want nil", err)
	}
	if !s.clock().Equal(now) {
		t.Errorf("clock = %v, want %v", s.clock(), now)
	}

	if got := s.buildFindings(document{Metadata: objectMeta{Name: "  "}}, now); got != nil {
		t.Errorf("unnamed doc findings = %+v, want nil", got)
	}
	if got := s.buildFindings(document{Metadata: objectMeta{Name: "empty-spec"}}, now); len(got) != 0 {
		t.Errorf("empty-spec doc findings = %+v, want empty", got)
	}

	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "readme.txt"), []byte("ignore"), 0o600); err != nil {
		t.Fatal(err)
	}
	jsonDoc := `{"apiVersion":"telemetry.istio.io/v1","kind":"Telemetry","metadata":{"name":"json-tel"},"spec":{"metrics":[{"providers":[{"name":"prometheus"}]}]}}`
	if err := os.WriteFile(filepath.Join(dir, "a.json"), []byte(jsonDoc), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatal(err)
	}
	files, err := s.listFiles()
	if err != nil {
		t.Fatalf("listFiles: %v", err)
	}
	if len(files) != 1 || filepath.Base(files[0]) != "a.json" {
		t.Fatalf("listFiles = %v, want [a.json]", files)
	}

	sink := &stubSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.findings) != 1 || sink.findings[0].Severity != model.SeverityInfo {
		t.Fatalf("unexpected findings: %+v", sink.findings)
	}

	wantErr := errors.New("emit error")
	if err := s.Gather(context.Background(), &stubSink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather sink err = %v, want %v", err, wantErr)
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
