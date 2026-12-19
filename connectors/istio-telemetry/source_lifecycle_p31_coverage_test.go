// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package istiotelemetry

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p31Sink struct {
	findings []model.FindingReport
	err      error
	limit    int
}

func (s *p31Sink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil && (s.limit == 0 || len(s.findings) >= s.limit) {
		return s.err
	}
	if f, ok := obs.(model.FindingReport); ok {
		s.findings = append(s.findings, f)
	}
	return nil
}

func TestDescriptorOpenCloseAndClockP31(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name || d.Type != sdk.TypeSource || d.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected descriptor: %+v", d)
	}
	if len(d.ConfigFields) != 1 || d.ConfigFields[0].Key != "path" || !d.ConfigFields[0].Required {
		t.Errorf("unexpected config fields: %+v", d.ConfigFields)
	}

	for _, bad := range []string{"", "   ", "\n"} {
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": bad}}); err == nil {
			t.Errorf("Open(%q) = nil, want error", bad)
		}
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "  /tmp/tel.yaml  "}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.path != "/tmp/tel.yaml" {
		t.Errorf("s.path = %q, want /tmp/tel.yaml", s.path)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close() = %v, want nil", err)
	}

	if s.clock().IsZero() {
		t.Error("default clock returned zero time")
	}
	fixed := time.Date(2026, 6, 20, 11, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return fixed }
	if !s.clock().Equal(fixed) {
		t.Errorf("injected clock = %v, want %v", s.clock(), fixed)
	}
}

func TestSignalLabelScopeOfAndFindingP31(t *testing.T) {
	labelCases := []struct {
		in   string
		want string
	}{
		{signalAccessLogging, "access logging"},
		{signalTracing, "tracing"},
		{signalMetrics, "metrics"},
		{"custom_signal", "custom_signal"},
	}
	for _, tc := range labelCases {
		if got := signalLabel(tc.in); got != tc.want {
			t.Errorf("signalLabel(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// Empty selector defaults to namespace scope.
	dDefaultNS := document{Metadata: objectMeta{Name: "t1"}}
	if got := scopeOf(dDefaultNS); got != "namespace default" {
		t.Errorf("scopeOf(default ns) = %q, want 'namespace default'", got)
	}
	dNamedNS := document{Metadata: objectMeta{Name: "t1", Namespace: "istio-system"}}
	if got := scopeOf(dNamedNS); got != "namespace istio-system" {
		t.Errorf("scopeOf(istio-system) = %q, want 'namespace istio-system'", got)
	}

	// Non-empty selector sorts matchLabels deterministically.
	dSel := document{
		Metadata: objectMeta{Name: "t2", Namespace: "prod"},
		Spec: telemetrySpec{
			Selector: selector{MatchLabels: map[string]string{"tier": "backend", "app": "api"}},
		},
	}
	if got := scopeOf(dSel); got != "workloads {app=api,tier=backend}" {
		t.Errorf("scopeOf(selector) = %q, want 'workloads {app=api,tier=backend}'", got)
	}

	// finding enabled vs disabled.
	now := time.Date(2026, 6, 20, 11, 0, 0, 0, time.UTC)
	fEn := finding("prod/t2", "namespace prod", posture{signal: signalMetrics, disabled: false}, now)
	fDis := finding("prod/t2", "namespace prod", posture{signal: signalMetrics, disabled: true}, now)
	if fEn.Severity != model.SeverityInfo || !strings.Contains(fEn.Title, "metrics enabled") {
		t.Errorf("enabled finding = %+v", fEn)
	}
	if fDis.Severity != model.SeverityMedium || !strings.Contains(fDis.Title, "metrics DISABLED") || !strings.Contains(fDis.Title, "blind spot") {
		t.Errorf("disabled finding = %+v", fDis)
	}
	if fEn.DetailHash == fDis.DetailHash {
		t.Error("enabled and disabled findings must have distinct DetailHash")
	}
}

func TestBuildFindingsBranchesP31(t *testing.T) {
	s := New()
	now := time.Date(2026, 6, 20, 11, 0, 0, 0, time.UTC)

	// Empty name yields nil.
	if got := s.buildFindings(document{Metadata: objectMeta{Name: "  "}}, now); got != nil {
		t.Fatalf("empty name yielded %+v, want nil", got)
	}

	// Resource with no signals yields empty slice.
	if got := s.buildFindings(document{Metadata: objectMeta{Name: "empty-spec"}}, now); len(got) != 0 {
		t.Fatalf("empty spec yielded %+v, want empty", got)
	}

	// Mixed disabled and enabled signals: disabled findings emitted before enabled.
	d := document{
		APIVersion: "telemetry.istio.io/v1",
		Kind:       kindTelemetry,
		Metadata:   objectMeta{Name: "mixed", Namespace: "mesh"},
		Spec: telemetrySpec{
			AccessLogging: []accessLogging{{Disabled: boolValue{value: false, set: true}}},
			Tracing:       []tracing{{DisableSpanReporting: boolValue{value: true, set: true}}},
			Metrics:       []metrics{{Overrides: []metricOverride{{Disabled: boolValue{value: true, set: true}}}}},
		},
	}
	fs := s.buildFindings(d, now)
	if len(fs) != 3 {
		t.Fatalf("got %d findings, want 3", len(fs))
	}
	if fs[0].Severity != model.SeverityMedium || !strings.Contains(fs[0].Title, "tracing DISABLED") {
		t.Errorf("fs[0] = %+v, want tracing DISABLED first", fs[0])
	}
	if fs[1].Severity != model.SeverityMedium || !strings.Contains(fs[1].Title, "metrics DISABLED") {
		t.Errorf("fs[1] = %+v, want metrics DISABLED second", fs[1])
	}
	if fs[2].Severity != model.SeverityInfo || !strings.Contains(fs[2].Title, "access logging enabled") {
		t.Errorf("fs[2] = %+v, want access logging enabled third", fs[2])
	}
}

func TestListFilesDecodeFileAndGatherP31(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "dir.yaml"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "skip.txt"), []byte("ignore"), 0o600); err != nil {
		t.Fatal(err)
	}
	f1 := filepath.Join(dir, "a.yml")
	f2 := filepath.Join(dir, "b.json")
	yamlDoc := "---\n\n---\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: cm\n---\n" +
		"apiVersion: telemetry.istio.io/v1\nkind: Telemetry\nmetadata:\n  name: mesh-tel\n  namespace: istio-system\n" +
		"spec:\n  accessLogging:\n    - disabled: \"not-a-bool\"\n"
	jsonDoc := `{"apiVersion":"telemetry.istio.io/v1alpha1","kind":"Telemetry","metadata":{"name":"quiet","namespace":"app"},"spec":{"tracing":[{"disableSpanReporting":{"value":true}}]}}`
	if err := os.WriteFile(f1, []byte(yamlDoc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte(jsonDoc), 0o600); err != nil {
		t.Fatal(err)
	}

	fixed := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return fixed }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	files, err := s.listFiles()
	if err != nil || len(files) != 2 || files[0] != f1 || files[1] != f2 {
		t.Fatalf("listFiles = %v, err=%v", files, err)
	}

	sk := &p31Sink{}
	if err := s.Gather(context.Background(), sk); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sk.findings) != 2 {
		t.Fatalf("got %d findings, want 2: %+v", len(sk.findings), sk.findings)
	}
	// Tolerant boolValue leaves unrecognized scalar as not-disabled (Info).
	if sk.findings[0].Severity != model.SeverityInfo || !sk.findings[0].OccurredAt.Equal(fixed) {
		t.Errorf("first finding = %+v", sk.findings[0])
	}
	if sk.findings[1].Severity != model.SeverityMedium || !strings.Contains(sk.findings[1].Title, "tracing DISABLED") {
		t.Errorf("second finding = %+v", sk.findings[1])
	}

	// Sink error propagation.
	wantErr := errors.New("sink boom")
	if err := s.Gather(context.Background(), &p31Sink{err: wantErr, limit: 1}); !errors.Is(err, wantErr) {
		t.Errorf("Gather sink error = %v, want %v", err, wantErr)
	}

	// Context cancellation.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, &p31Sink{}); !errors.Is(err, context.Canceled) {
		t.Errorf("Gather canceled = %v, want context.Canceled", err)
	}

	// Malformed YAML error.
	if err := os.WriteFile(filepath.Join(dir, "c.yaml"), []byte("spec: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Gather(context.Background(), &p31Sink{}); err == nil {
		t.Error("Gather malformed YAML = nil, want error")
	}

	// Missing file error.
	s.path = filepath.Join(dir, "missing.yaml")
	if err := s.Gather(context.Background(), &p31Sink{}); err == nil {
		t.Error("Gather missing path = nil, want error")
	}
}
