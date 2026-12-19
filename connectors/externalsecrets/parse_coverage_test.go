// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package externalsecrets

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestStoreRefAndStoreRefForES(t *testing.T) {
	tests := []struct {
		name    string
		doc     document
		wantRef string
		wantOK  bool
	}{
		{
			name: "missing store name returns false",
			doc: document{
				Metadata: objectMeta{Name: "app-secret", Namespace: "prod"},
				Spec:     externalSecret{SecretStoreRef: secretStoreRef{Name: "   "}},
			},
			wantOK: false,
		},
		{
			name: "default kind and default namespace",
			doc: document{
				Metadata: objectMeta{Name: "app-secret"},
				Spec:     externalSecret{SecretStoreRef: secretStoreRef{Name: "vault-store"}},
			},
			wantRef: "eso.store:SecretStore:default:vault-store",
			wantOK:  true,
		},
		{
			name: "explicit namespaced SecretStore",
			doc: document{
				Metadata: objectMeta{Name: "app-secret", Namespace: "payments"},
				Spec:     externalSecret{SecretStoreRef: secretStoreRef{Name: "aws-sm", Kind: kindSecretStore}},
			},
			wantRef: "eso.store:SecretStore:payments:aws-sm",
			wantOK:  true,
		},
		{
			name: "ClusterSecretStore uses cluster scope",
			doc: document{
				Metadata: objectMeta{Name: "app-secret", Namespace: "payments"},
				Spec:     externalSecret{SecretStoreRef: secretStoreRef{Name: "global-vault", Kind: kindClusterSecretStore}},
			},
			wantRef: "eso.store:ClusterSecretStore:cluster:global-vault",
			wantOK:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := storeRefForES(tc.doc)
			if ok != tc.wantOK {
				t.Fatalf("storeRefForES() ok = %v, want %v", ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if got.ref() != tc.wantRef {
				t.Errorf("storeRef.ref() = %q, want %q", got.ref(), tc.wantRef)
			}
		})
	}
}

func TestNamespaceAndTargetSecretName(t *testing.T) {
	tests := []struct {
		name       string
		doc        document
		wantNS     string
		wantSecret string
	}{
		{
			name:       "defaults namespace and falls back to metadata name",
			doc:        document{Metadata: objectMeta{Name: "  db-creds  "}},
			wantNS:     defaultNamespace,
			wantSecret: "db-creds",
		},
		{
			name: "explicit namespace and target name",
			doc: document{
				Metadata: objectMeta{Name: "es-name", Namespace: "  team-alpha  "},
				Spec:     externalSecret{Target: target{Name: "  materialized-secret  "}},
			},
			wantNS:     "team-alpha",
			wantSecret: "materialized-secret",
		},
		{
			name: "whitespace target name falls back to metadata name",
			doc: document{
				Metadata: objectMeta{Name: "fallback-secret", Namespace: "ops"},
				Spec:     externalSecret{Target: target{Name: "   "}},
			},
			wantNS:     "ops",
			wantSecret: "fallback-secret",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := namespaceOf(tc.doc); got != tc.wantNS {
				t.Errorf("namespaceOf() = %q, want %q", got, tc.wantNS)
			}
			if got := targetSecretName(tc.doc); got != tc.wantSecret {
				t.Errorf("targetSecretName() = %q, want %q", got, tc.wantSecret)
			}
		})
	}
}

func TestRemoteKeysOf(t *testing.T) {
	tests := []struct {
		name string
		doc  document
		want []string
	}{
		{
			name: "empty spec returns nil",
			doc:  document{},
			want: nil,
		},
		{
			name: "collects data, extract, find path and find name in order",
			doc: document{
				Spec: externalSecret{
					Data: []dataEntry{
						{SecretKey: "user", RemoteRef: remoteRef{Key: "  prod/db/user  "}},
						{SecretKey: "blank", RemoteRef: remoteRef{Key: "   "}},
					},
					DataFrom: []dataFromEntry{
						{Extract: &extractRef{Key: "prod/app/bundle"}},
						{Find: &findRef{Path: "prod/app/prefix", Name: "ignored-when-path-set"}},
						{Find: &findRef{Name: "prod-pattern-*"}},
						{Extract: &extractRef{Key: "  "}, Find: &findRef{}},
					},
				},
			},
			want: []string{"prod/db/user", "prod/app/bundle", "prod/app/prefix", "prod-pattern-*"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := remoteKeysOf(tc.doc)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("remoteKeysOf() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestIsESODoc(t *testing.T) {
	tests := []struct {
		name string
		doc  document
		want bool
	}{
		{name: "v1 ExternalSecret", doc: document{APIVersion: "external-secrets.io/v1", Kind: kindExternalSecret}, want: true},
		{name: "v1beta1 SecretStore", doc: document{APIVersion: "external-secrets.io/v1beta1", Kind: kindSecretStore}, want: true},
		{name: "v1 ClusterSecretStore", doc: document{APIVersion: "external-secrets.io/v1", Kind: kindClusterSecretStore}, want: true},
		{name: "out-of-scope PushSecret", doc: document{APIVersion: "external-secrets.io/v1alpha1", Kind: "PushSecret"}, want: false},
		{name: "out-of-scope ClusterExternalSecret", doc: document{APIVersion: "external-secrets.io/v1", Kind: "ClusterExternalSecret"}, want: false},
		{name: "non-ESO ConfigMap", doc: document{APIVersion: "v1", Kind: "ConfigMap"}, want: false},
		{name: "empty document", doc: document{}, want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isESODoc(tc.doc); got != tc.want {
				t.Errorf("isESODoc(%+v) = %v, want %v", tc.doc, got, tc.want)
			}
		})
	}
}

func TestDeriveEdgesBranches(t *testing.T) {
	fixed := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)

	tests := []struct {
		name      string
		doc       document
		wantCount int
	}{
		{
			name: "creationPolicy None emits no edges",
			doc: document{
				Metadata: objectMeta{Name: "es1", Namespace: "prod"},
				Spec: externalSecret{
					SecretStoreRef: secretStoreRef{Name: "vault"},
					Target:         target{CreationPolicy: " none "},
					Data:           []dataEntry{{RemoteRef: remoteRef{Key: "k1"}}},
				},
			},
			wantCount: 0,
		},
		{
			name: "missing storeRef emits no edges",
			doc: document{
				Metadata: objectMeta{Name: "es2"},
				Spec: externalSecret{
					Data: []dataEntry{{RemoteRef: remoteRef{Key: "k1"}}},
				},
			},
			wantCount: 0,
		},
		{
			name: "missing target secret name emits no edges",
			doc: document{
				Metadata: objectMeta{Name: "   "},
				Spec: externalSecret{
					SecretStoreRef: secretStoreRef{Name: "vault"},
					Data:           []dataEntry{{RemoteRef: remoteRef{Key: "k1"}}},
				},
			},
			wantCount: 0,
		},
		{
			name: "no remote keys emits no edges",
			doc: document{
				Metadata: objectMeta{Name: "es3"},
				Spec: externalSecret{
					SecretStoreRef: secretStoreRef{Name: "vault"},
				},
			},
			wantCount: 0,
		},
		{
			name: "Merge policy emits one write edge per remote key",
			doc: document{
				Metadata: objectMeta{Name: "es4", Namespace: "staging"},
				Spec: externalSecret{
					SecretStoreRef: secretStoreRef{Name: "vault", Kind: kindSecretStore},
					Target:         target{Name: "app-sec", CreationPolicy: "Merge"},
					DataFrom: []dataFromEntry{
						{Find: &findRef{Path: "staging/app"}},
						{Find: &findRef{Name: "staging-shared"}},
					},
				},
			},
			wantCount: 2,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := deriveEdges(tc.doc, fixed)
			if len(got) != tc.wantCount {
				t.Fatalf("deriveEdges() len = %d, want %d", len(got), tc.wantCount)
			}
			for _, e := range got {
				if !e.ObservedAt.Equal(fixed) {
					t.Errorf("ObservedAt = %v, want %v", e.ObservedAt, fixed)
				}
				if e.Mode != model.ModeWrite || e.Source != signalESO {
					t.Errorf("unexpected edge mode/source: %+v", e)
				}
			}
		})
	}
}

func TestListFilesAndDecodeFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0o750); err != nil {
		t.Fatal(err)
	}
	yamlDoc := `
apiVersion: external-secrets.io/v1
kind: SecretStore
metadata:
  name: vault-backend
spec:
  provider:
    vault:
      server: https://vault.example
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: ignored
`
	jsonDoc := `{"apiVersion":"external-secrets.io/v1beta1","kind":"ExternalSecret","metadata":{"name":"jsec","namespace":"ns1"},"spec":{"secretStoreRef":{"name":"vault-backend"},"data":[{"secretKey":"k","remoteRef":{"key":"app/k"}}]}}`

	if err := os.WriteFile(filepath.Join(dir, "b.yml"), []byte(yamlDoc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.json"), []byte(jsonDoc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "readme.txt"), []byte("ignore me"), 0o600); err != nil {
		t.Fatal(err)
	}

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	files, err := s.listFiles()
	if err != nil {
		t.Fatalf("listFiles: %v", err)
	}
	if len(files) != 2 || !strings.HasSuffix(files[0], "a.json") || !strings.HasSuffix(files[1], "b.yml") {
		t.Fatalf("listFiles = %v, want sorted [a.json, b.yml]", files)
	}

	docs, err := s.readDocs()
	if err != nil {
		t.Fatalf("readDocs: %v", err)
	}
	if len(docs) != 2 {
		t.Fatalf("readDocs len = %d, want 2", len(docs))
	}

	// Malformed YAML returns an error.
	badFile := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(badFile, []byte(":\t:\n\t[unclosed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := decodeFile(badFile); err == nil {
		t.Fatal("decodeFile on malformed YAML: want error, got nil")
	}

	// Missing path returns an error.
	sMissing := New()
	sMissing.path = filepath.Join(dir, "does-not-exist.yaml")
	if _, err := sMissing.listFiles(); err == nil {
		t.Fatal("listFiles on missing path: want error, got nil")
	}
}

type noopSink struct {
	err error
}

func (n noopSink) Emit(context.Context, model.Observation) error { return n.err }

func TestSourceLifecycleAndContextCancellation(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name || d.Type != sdk.TypeSource || len(d.ConfigFields) != 1 || d.ConfigFields[0].Key != "path" {
		t.Fatalf("unexpected Descriptor: %+v", d)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if s.clock().IsZero() {
		t.Fatal("default clock returned zero time")
	}
	fixed := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return fixed }
	if !s.clock().Equal(fixed) {
		t.Fatalf("injected clock = %v, want %v", s.clock(), fixed)
	}

	// Canceled context stops Gather cleanly.
	dir := t.TempDir()
	manifest := filepath.Join(dir, "es.yaml")
	body := `
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata:
  name: canceled-es
spec:
  secretStoreRef:
    name: vault
  data:
    - secretKey: a
      remoteRef:
        key: app/a
`
	if err := os.WriteFile(manifest, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": manifest}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, noopSink{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather with canceled ctx = %v, want context.Canceled", err)
	}

	// Sink error propagates from Gather.
	wantErr := errors.New("sink boom")
	if err := s.Gather(context.Background(), noopSink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather sink error = %v, want %v", err, wantErr)
	}
}
