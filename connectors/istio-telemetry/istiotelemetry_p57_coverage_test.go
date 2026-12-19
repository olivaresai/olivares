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

	"gopkg.in/yaml.v3"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type sinkP57 struct {
	findings []model.FindingReport
	err      error
}

func (s *sinkP57) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if f, ok := obs.(model.FindingReport); ok {
		s.findings = append(s.findings, f)
	}
	return nil
}

func TestDescriptorCloseAndClockP57(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || desc.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	if len(desc.ConfigFields) != 1 || desc.ConfigFields[0].Key != "path" || !desc.ConfigFields[0].Required {
		t.Fatalf("unexpected config fields: %+v", desc.ConfigFields)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	dir := t.TempDir()
	manifest := filepath.Join(dir, "t.yaml")
	body := "apiVersion: telemetry.istio.io/v1\nkind: Telemetry\nmetadata:\n  name: mesh-obs\nspec:\n  metrics:\n    - providers:\n        - name: prometheus\n"
	if err := os.WriteFile(manifest, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	fixed := time.Date(2026, 12, 15, 4, 5, 6, 0, time.UTC)
	s.now = func() time.Time { return fixed }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": manifest}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	sink := &sinkP57{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.findings) != 1 {
		t.Fatalf("findings = %d, want 1", len(sink.findings))
	}
	if !sink.findings[0].OccurredAt.Equal(fixed) || sink.findings[0].SubjectRef != "default/mesh-obs" {
		t.Fatalf("unexpected finding: %+v", sink.findings[0])
	}
}

func TestBoolValueUnmarshalShapesP57(t *testing.T) {
	cases := []struct {
		name     string
		yamlText string
		wantTrue bool
	}{
		{name: "bare true", yamlText: "disabled: true\n", wantTrue: true},
		{name: "bare false", yamlText: "disabled: false\n", wantTrue: false},
		{name: "wrapper true", yamlText: "disabled:\n  value: true\n", wantTrue: true},
		{name: "wrapper false", yamlText: "disabled:\n  value: false\n", wantTrue: false},
		{name: "unrecognized list", yamlText: "disabled: [1, 2]\n", wantTrue: false},
		{name: "unrecognized string", yamlText: "disabled: maybe\n", wantTrue: false},
		{name: "omitted", yamlText: "{}\n", wantTrue: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var holder struct {
				Disabled boolValue `yaml:"disabled"`
			}
			if err := yaml.Unmarshal([]byte(tc.yamlText), &holder); err != nil {
				t.Fatalf("yaml.Unmarshal: %v", err)
			}
			if holder.Disabled.True() != tc.wantTrue {
				t.Fatalf("True() = %v, want %v", holder.Disabled.True(), tc.wantTrue)
			}
		})
	}
}

func TestClassifyDocDedupReorderAndLabelsP57(t *testing.T) {
	doc := document{
		APIVersion: "telemetry.istio.io/v1",
		Kind:       "Telemetry",
		Metadata:   objectMeta{Name: "mixed", Namespace: "prod"},
		Spec: telemetrySpec{
			Metrics: []metrics{
				{Providers: []providerRef{{Name: "prom"}}},
				{Overrides: []metricOverride{{Disabled: boolValue{value: true, set: true}}}},
				{Overrides: []metricOverride{{Disabled: boolValue{value: true, set: true}}}},
			},
			Tracing: []tracing{
				{DisableSpanReporting: boolValue{value: false, set: true}},
				{DisableSpanReporting: boolValue{value: true, set: true}},
			},
			AccessLogging: []accessLogging{
				{Disabled: boolValue{value: false, set: true}},
				{Disabled: boolValue{value: false, set: true}},
				{Disabled: boolValue{value: true, set: true}},
			},
		},
	}

	got := classifyDoc(doc)
	want := []posture{
		{signal: signalAccessLogging, disabled: true},
		{signal: signalTracing, disabled: true},
		{signal: signalMetrics, disabled: true},
		{signal: signalAccessLogging, disabled: false},
		{signal: signalTracing, disabled: false},
		{signal: signalMetrics, disabled: false},
	}
	if len(got) != len(want) {
		t.Fatalf("postures = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("posture[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}

	// Unnamed document emits no findings.
	s := New()
	unnamed := doc
	unnamed.Metadata.Name = "   "
	if fs := s.buildFindings(unnamed, time.Now().UTC()); len(fs) != 0 {
		t.Fatalf("unnamed doc produced findings: %+v", fs)
	}

	if signalLabel(signalAccessLogging) != "access logging" ||
		signalLabel(signalTracing) != "tracing" ||
		signalLabel(signalMetrics) != "metrics" ||
		signalLabel("custom_sig") != "custom_sig" {
		t.Fatal("unexpected signalLabel mapping")
	}
}

func TestNamespaceScopeAndListFilesFilteringP57(t *testing.T) {
	dEmpty := document{Metadata: objectMeta{Name: "n1", Namespace: "  "}}
	if got := namespaceOf(dEmpty); got != defaultNamespace {
		t.Fatalf("namespaceOf = %q, want %q", got, defaultNamespace)
	}
	if got := scopeOf(dEmpty); got != "namespace default" {
		t.Fatalf("scopeOf(empty selector) = %q", got)
	}

	dSel := document{
		Metadata: objectMeta{Name: "n2", Namespace: "ai"},
		Spec: telemetrySpec{
			Selector: selector{MatchLabels: map[string]string{"z": "last", "a": "first"}},
		},
	}
	if got := scopeOf(dSel); got != "workloads {a=first,z=last}" {
		t.Fatalf("scopeOf(labels) = %q", got)
	}

	dir := t.TempDir()
	for _, f := range []string{"b.yml", "a.yaml", "c.json", "ignore.txt"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "nested.yaml"), 0o700); err != nil {
		t.Fatal(err)
	}

	s := &Source{path: dir}
	files, err := s.listFiles()
	if err != nil {
		t.Fatalf("listFiles: %v", err)
	}
	if len(files) != 3 ||
		filepath.Base(files[0]) != "a.yaml" ||
		filepath.Base(files[1]) != "b.yml" ||
		filepath.Base(files[2]) != "c.json" {
		t.Fatalf("listFiles = %v, want [a.yaml b.yml c.json]", files)
	}

	sMissing := &Source{path: filepath.Join(dir, "does-not-exist.yaml")}
	if _, err := sMissing.listFiles(); err == nil {
		t.Fatal("listFiles on missing path should error")
	}
}

func TestDecodeFileJSONInvalidYAMLAndSinkErrorP57(t *testing.T) {
	dir := t.TempDir()

	// Valid JSON manifest (subset of YAML).
	jsonPath := filepath.Join(dir, "telemetry.json")
	jsonManifest := `{"apiVersion":"telemetry.istio.io/v1alpha1","kind":"Telemetry","metadata":{"name":"json-pol","namespace":"ml"},"spec":{"tracing":[{"providers":[{"name":"otel"}]}]}}`
	if err := os.WriteFile(jsonPath, []byte(jsonManifest), 0o600); err != nil {
		t.Fatal(err)
	}
	docs, err := decodeFile(jsonPath)
	if err != nil || len(docs) != 1 || subjectRef(docs[0]) != "ml/json-pol" {
		t.Fatalf("decodeFile(json) = (%+v, %v)", docs, err)
	}

	// Sink error is propagated by Gather.
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": jsonPath}}); err != nil {
		t.Fatal(err)
	}
	wantErr := errors.New("emit-failed")
	if err := s.Gather(context.Background(), &sinkP57{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather sink err = %v, want %v", err, wantErr)
	}

	// Malformed YAML returns decode error.
	badPath := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(badPath, []byte("apiVersion: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": badPath}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Gather(context.Background(), &sinkP57{}); err == nil || !strings.Contains(err.Error(), "yaml") {
		t.Fatalf("Gather(bad yaml) err = %v, want yaml error", err)
	}
}
