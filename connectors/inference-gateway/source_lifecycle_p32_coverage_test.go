// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package inferencegateway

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

type p32Sink struct {
	edges []model.EdgeObservation
	errAt int
	err   error
}

func (s *p32Sink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil && len(s.edges) == s.errAt {
		return s.err
	}
	if e, ok := obs.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func TestDescriptorAndLifecycleP32(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name {
		t.Fatalf("Descriptor.Name = %q, want %q", d.Name, Name)
	}
	if d.Version == "" || d.APIVersion != sdk.APIVersion {
		t.Fatalf("Descriptor version/api = %q/%q", d.Version, d.APIVersion)
	}
	if d.Type != sdk.TypeSource {
		t.Fatalf("Descriptor.Type = %q, want %q", d.Type, sdk.TypeSource)
	}
	if d.Title == "" || d.Description == "" {
		t.Fatalf("Descriptor title/description must be non-empty")
	}
	if len(d.ConfigFields) != 1 || d.ConfigFields[0].Key != "path" || !d.ConfigFields[0].Required {
		t.Fatalf("Descriptor.ConfigFields = %+v", d.ConfigFields)
	}

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "   "}}); err == nil {
		t.Fatal("Open with whitespace path should error")
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "  /tmp/manifests.yaml  "}}); err != nil {
		t.Fatalf("Open with padded path: %v", err)
	}
	if s.path != "/tmp/manifests.yaml" {
		t.Fatalf("Open path = %q, want trimmed", s.path)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestClockAndSafeRefP32(t *testing.T) {
	s := New()
	before := time.Now().Add(-time.Second)
	got := s.clock()
	after := time.Now().Add(time.Second)
	if got.Before(before) || got.After(after) {
		t.Fatalf("default clock %v outside [%v, %v]", got, before, after)
	}

	fixed := time.Date(2026, 9, 10, 8, 15, 0, 0, time.UTC)
	s.now = func() time.Time { return fixed }
	if !s.clock().Equal(fixed) {
		t.Fatalf("injected clock = %v, want %v", s.clock(), fixed)
	}

	if clean := safeRef("vllm-llama3-pool"); clean != "vllm-llama3-pool" {
		t.Errorf("safeRef clean name = %q, want unchanged", clean)
	}
	if scrubbed := safeRef("pool-AKIA" + "IOSFODNN7EXAMPLE"); strings.Contains(scrubbed, "AKIA"+"IOSFODNN7EXAMPLE") {
		t.Errorf("safeRef did not scrub AWS access key: %q", scrubbed)
	}
}

func TestListFilesAndDecodeFileP32(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "subdir.yaml"), 0o755); err != nil {
		t.Fatalf("mkdir subdir: %v", err)
	}
	poolJSON := `{"apiVersion":"inference.networking.k8s.io/v1","kind":"InferencePool","metadata":{"name":"json-pool","namespace":"ai"},"spec":{"endpointPickerRef":{"name":"json-epp"}}}`
	multiYAML := `---
# comment-only document
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: ignored
---
apiVersion: inference.networking.k8s.io/v1
kind: InferenceObjective
metadata:
  name: obj-1
  namespace: ai
spec:
  poolRef:
    name: json-pool
`
	for name, content := range map[string]string{
		"02-obj.yml":   multiYAML,
		"01-pool.json": poolJSON,
		"readme.txt":   "ignored",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	s := New()
	s.path = dir
	files, err := s.listFiles()
	if err != nil {
		t.Fatalf("listFiles: %v", err)
	}
	wantFiles := []string{
		filepath.Join(dir, "01-pool.json"),
		filepath.Join(dir, "02-obj.yml"),
	}
	if len(files) != len(wantFiles) || files[0] != wantFiles[0] || files[1] != wantFiles[1] {
		t.Fatalf("listFiles = %v, want %v", files, wantFiles)
	}

	docs, err := s.readDocs()
	if err != nil {
		t.Fatalf("readDocs: %v", err)
	}
	if len(docs) != 2 {
		t.Fatalf("readDocs count = %d, want 2: %+v", len(docs), docs)
	}

	if _, err := decodeFile(filepath.Join(dir, "missing.yaml")); err == nil {
		t.Fatal("decodeFile on missing file should error")
	}

	badYAML := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(badYAML, []byte(":\n\t- [invalid"), 0o600); err != nil {
		t.Fatalf("write bad.yaml: %v", err)
	}
	if _, err := decodeFile(badYAML); err == nil {
		t.Fatal("decodeFile on malformed YAML should error")
	}
}

func TestGatherEmptyClockCancellationAndSinkErrorP32(t *testing.T) {
	emptyDir := t.TempDir()
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": emptyDir}}); err != nil {
		t.Fatalf("Open empty dir: %v", err)
	}
	sink := &p32Sink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather empty dir: %v", err)
	}
	if len(sink.edges) != 0 {
		t.Fatalf("empty dir produced %d edges, want 0", len(sink.edges))
	}

	dir := t.TempDir()
	manifest := `apiVersion: inference.networking.k8s.io/v1
kind: InferencePool
metadata:
  name: p1
  namespace: ns
spec:
  endpointPickerRef:
    name: epp-1
---
apiVersion: inference.networking.k8s.io/v1
kind: InferenceObjective
metadata:
  name: obj-1
  namespace: ns
spec:
  poolRef:
    name: p1
`
	if err := os.WriteFile(filepath.Join(dir, "all.yaml"), []byte(manifest), 0o600); err != nil {
		t.Fatalf("write all.yaml: %v", err)
	}

	fixed := time.Date(2026, 10, 5, 16, 45, 0, 0, time.UTC)
	s2 := New()
	s2.now = func() time.Time { return fixed }
	if err := s2.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink2 := &p32Sink{}
	if err := s2.Gather(context.Background(), sink2); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink2.edges) != 2 {
		t.Fatalf("got %d edges, want 2", len(sink2.edges))
	}
	for i, e := range sink2.edges {
		if !e.ObservedAt.Equal(fixed) {
			t.Errorf("edge[%d].ObservedAt = %v, want %v", i, e.ObservedAt, fixed)
		}
	}

	wantErr := errors.New("emit failed")
	if err := s2.Gather(context.Background(), &p32Sink{errAt: 1, err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather with failing sink = %v, want %v", err, wantErr)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s2.Gather(ctx, &p32Sink{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather with canceled ctx = %v, want context.Canceled", err)
	}
}
