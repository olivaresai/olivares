// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package externalsecrets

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

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "   "}}); err == nil {
		t.Fatal("Open with whitespace path should error")
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "  /tmp/eso.yaml  "}}); err != nil {
		t.Fatalf("Open with padded path: %v", err)
	}
	if s.path != "/tmp/eso.yaml" {
		t.Fatalf("Open path = %q, want trimmed", s.path)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestClockAndDeriveEdgesCreationPoliciesP32(t *testing.T) {
	s := New()
	before := time.Now().Add(-time.Second)
	got := s.clock()
	after := time.Now().Add(time.Second)
	if got.Before(before) || got.After(after) {
		t.Fatalf("default clock %v outside [%v, %v]", got, before, after)
	}
	fixed := time.Date(2026, 9, 1, 8, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return fixed }
	if !s.clock().Equal(fixed) {
		t.Fatalf("injected clock = %v, want %v", s.clock(), fixed)
	}

	baseDoc := func(policy string) document {
		return document{
			APIVersion: "external-secrets.io/v1",
			Kind:       kindExternalSecret,
			Metadata:   objectMeta{Name: "app-es", Namespace: "prod"},
			Spec: externalSecret{
				SecretStoreRef: secretStoreRef{Name: "vault-prod", Kind: "SecretStore"},
				Target:         target{Name: "app-secret", CreationPolicy: policy},
				Data:           []dataEntry{{SecretKey: "k", RemoteRef: remoteRef{Key: "kv/app/db"}}},
			},
		}
	}

	cases := []struct {
		name      string
		doc       document
		wantCount int
	}{
		{"creationPolicy None lowercase with spaces", baseDoc(" none "), 0},
		{"creationPolicy Owner", baseDoc("Owner"), 1},
		{"creationPolicy Merge", baseDoc("Merge"), 1},
		{"creationPolicy Orphan", baseDoc("Orphan"), 1},
		{"missing store name", document{
			APIVersion: "external-secrets.io/v1",
			Kind:       kindExternalSecret,
			Metadata:   objectMeta{Name: "no-store"},
			Spec:       externalSecret{Data: []dataEntry{{RemoteRef: remoteRef{Key: "k"}}}},
		}, 0},
		{"empty target and metadata name", document{
			APIVersion: "external-secrets.io/v1",
			Kind:       kindExternalSecret,
			Spec: externalSecret{
				SecretStoreRef: secretStoreRef{Name: "vault-prod"},
				Data:           []dataEntry{{RemoteRef: remoteRef{Key: "k"}}},
			},
		}, 0},
	}
	for _, tc := range cases {
		edges := deriveEdges(tc.doc, fixed)
		if len(edges) != tc.wantCount {
			t.Errorf("%s: got %d edges, want %d (%+v)", tc.name, len(edges), tc.wantCount, edges)
		}
	}
}

func TestListFilesDecodeFileAndGatherErrorsP32(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "nested.yaml"), 0o755); err != nil {
		t.Fatalf("mkdir nested: %v", err)
	}
	storeDoc := `---
apiVersion: external-secrets.io/v1
kind: SecretStore
metadata:
  name: vault-store
  namespace: apps
spec:
  provider:
    vault:
      server: https://vault.local
`
	esJSON := `{"apiVersion":"external-secrets.io/v1","kind":"ExternalSecret","metadata":{"name":"es-1","namespace":"apps"},"spec":{"secretStoreRef":{"name":"vault-store"},"data":[{"secretKey":"pw","remoteRef":{"key":"apps/pw"}},{"secretKey":"tok","remoteRef":{"key":"apps/tok"}}]}}`
	for name, content := range map[string]string{
		"01-store.yml": storeDoc,
		"02-es.json":   esJSON,
		"ignore.txt":   "not a manifest",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	fixed := time.Date(2026, 9, 2, 15, 30, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return fixed }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	files, err := s.listFiles()
	if err != nil {
		t.Fatalf("listFiles: %v", err)
	}
	if len(files) != 2 || filepath.Base(files[0]) != "01-store.yml" || filepath.Base(files[1]) != "02-es.json" {
		t.Fatalf("listFiles = %v, want [01-store.yml, 02-es.json]", files)
	}

	sink := &p32Sink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	// SecretStore is skipped in Gather; ExternalSecret has 2 data entries -> 2 edges.
	if len(sink.edges) != 2 {
		t.Fatalf("got %d edges, want 2: %+v", len(sink.edges), sink.edges)
	}
	for i, e := range sink.edges {
		if !e.ObservedAt.Equal(fixed) {
			t.Errorf("edge[%d].ObservedAt = %v, want %v", i, e.ObservedAt, fixed)
		}
		if e.ResourceRef != "apps/es-1" {
			t.Errorf("edge[%d].ResourceRef = %q, want apps/es-1", i, e.ResourceRef)
		}
	}

	wantErr := errors.New("sink failed")
	if err := s.Gather(context.Background(), &p32Sink{errAt: 1, err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather sink error = %v, want %v", err, wantErr)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, &p32Sink{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather canceled = %v, want context.Canceled", err)
	}

	if _, err := decodeFile(filepath.Join(dir, "missing.yaml")); err == nil {
		t.Fatal("decodeFile on missing file should error")
	}
	bad := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(bad, []byte(":\n\t- [invalid"), 0o600); err != nil {
		t.Fatalf("write bad.yaml: %v", err)
	}
	if _, err := decodeFile(bad); err == nil {
		t.Fatal("decodeFile on malformed YAML should error")
	}
}
