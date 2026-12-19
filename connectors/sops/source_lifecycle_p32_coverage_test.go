// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package sops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
	if d.Version == "" || d.APIVersion != sdk.APIVersion || d.Type != sdk.TypeSource {
		t.Fatalf("Descriptor metadata invalid: %+v", d)
	}
	if d.Title == "" || d.Description == "" {
		t.Fatalf("Descriptor title/description must be non-empty")
	}
	if len(d.ConfigFields) != 1 || d.ConfigFields[0].Key != "path" || !d.ConfigFields[0].Required {
		t.Fatalf("Descriptor.ConfigFields = %+v", d.ConfigFields)
	}

	if err := s.Open(context.Background(), sdk.Config{}); err == nil {
		t.Fatal("Open without path should error")
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "   "}}); err == nil {
		t.Fatal("Open with whitespace path should error")
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "  /tmp/repo  "}}); err != nil {
		t.Fatalf("Open with padded path: %v", err)
	}
	if s.path != "/tmp/repo" {
		t.Fatalf("Open path = %q, want trimmed", s.path)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestIsCandidateAndClockP32(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{".sops.yaml", true},
		{"secret.enc.yaml", true},
		{"secret.yml", true},
		{"secret.json", true},
		{"UPPER.YAML", true},
		{"MIXED.Json", true},
		{"README.md", false},
		{"notes.txt", false},
		{".env", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isCandidate(tc.name); got != tc.want {
			t.Errorf("isCandidate(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}

	s := New()
	before := time.Now().Add(-time.Second)
	got := s.clock()
	after := time.Now().Add(time.Second)
	if got.Before(before) || got.After(after) {
		t.Fatalf("default clock %v outside [%v, %v]", got, before, after)
	}
	fixed := time.Date(2026, 6, 15, 7, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return fixed }
	if !s.clock().Equal(fixed) {
		t.Fatalf("injected clock = %v, want %v", s.clock(), fixed)
	}
}

func TestRootRelRefAndListFilesP32(t *testing.T) {
	dir := t.TempDir()
	nested := filepath.Join(dir, "envs", "prod")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatalf("mkdirAll: %v", err)
	}
	for rel, content := range map[string]string{
		".sops.yaml":              "creation_rules: []\n",
		"envs/prod/app.enc.yaml":  "sops:\n  age:\n    - recipient: age1testkey\n",
		"envs/prod/notes.txt":     "ignored",
		"envs/prod/data.enc.json": `{"sops":{"age":[{"recipient":"age1jsonkey"}]}}`,
	} {
		full := filepath.Join(dir, rel)
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	s := New()
	s.path = dir
	r, err := s.root()
	if err != nil || r != dir {
		t.Fatalf("root(dir) = %q, %v; want %q, nil", r, err, dir)
	}

	files, err := s.listFiles()
	if err != nil {
		t.Fatalf("listFiles(dir): %v", err)
	}
	if len(files) != 3 {
		t.Fatalf("listFiles count = %d, want 3: %v", len(files), files)
	}
	if rel := relRef(dir, filepath.Join(nested, "app.enc.yaml")); rel != "envs/prod/app.enc.yaml" {
		t.Errorf("relRef nested = %q, want envs/prod/app.enc.yaml", rel)
	}

	single := filepath.Join(nested, "app.enc.yaml")
	s.path = single
	r, err = s.root()
	if err != nil || r != nested {
		t.Fatalf("root(file) = %q, %v; want %q, nil", r, err, nested)
	}
	singleList, err := s.listFiles()
	if err != nil || len(singleList) != 1 || singleList[0] != single {
		t.Fatalf("listFiles(file) = %v, %v", singleList, err)
	}

	s.path = filepath.Join(dir, "does-not-exist")
	if _, err := s.root(); err == nil {
		t.Fatal("root on missing path should error")
	}
	if _, err := s.listFiles(); err == nil {
		t.Fatal("listFiles on missing path should error")
	}
}

func TestGatherClockCancellationAndErrorsP32(t *testing.T) {
	dir := t.TempDir()
	encYAML := `api_key: ENC[AES256_GCM,data:abc,iv:def,tag:ghi,type:str]
sops:
  age:
    - recipient: age1alpha
      enc: ignored
    - recipient: age1beta
      enc: ignored
  version: 3.9.0
`
	if err := os.WriteFile(filepath.Join(dir, "secret.enc.yaml"), []byte(encYAML), 0o600); err != nil {
		t.Fatalf("write secret.enc.yaml: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plain.yaml"), []byte("hello: world\n"), 0o600); err != nil {
		t.Fatalf("write plain.yaml: %v", err)
	}

	fixed := time.Date(2026, 7, 20, 11, 30, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return fixed }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p32Sink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.edges) != 2 {
		t.Fatalf("got %d edges, want 2: %+v", len(sink.edges), sink.edges)
	}
	for i, e := range sink.edges {
		if !e.ObservedAt.Equal(fixed) {
			t.Errorf("edge[%d].ObservedAt = %v, want %v", i, e.ObservedAt, fixed)
		}
		if e.ResourceRef != "secret.enc.yaml" {
			t.Errorf("edge[%d].ResourceRef = %q, want secret.enc.yaml", i, e.ResourceRef)
		}
	}

	wantErr := errors.New("emit failed")
	if err := s.Gather(context.Background(), &p32Sink{errAt: 1, err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather sink error = %v, want %v", err, wantErr)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, &p32Sink{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather canceled = %v, want context.Canceled", err)
	}

	s.path = filepath.Join(dir, "missing")
	if err := s.Gather(context.Background(), &p32Sink{}); err == nil {
		t.Fatal("Gather on missing path should error")
	}
}
