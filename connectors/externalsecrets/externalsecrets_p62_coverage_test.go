// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package externalsecrets

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p62ESOSink struct {
	edges []model.EdgeObservation
}

func (s *p62ESOSink) Emit(_ context.Context, obs model.Observation) error {
	if e, ok := obs.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func TestParseHelpersStoreRefAndRemoteKeysP62(t *testing.T) {
	// storeRefForES: empty store name -> false; default kind -> SecretStore in object namespace; ClusterSecretStore -> cluster scope.
	if _, ok := storeRefForES(document{}); ok {
		t.Error("expected !ok when secretStoreRef.name is empty")
	}
	ref, ok := storeRefForES(document{
		Metadata: objectMeta{Name: "app-es", Namespace: "payments"},
		Spec:     externalSecret{SecretStoreRef: secretStoreRef{Name: "vault-backend"}},
	})
	if !ok || ref.ref() != "eso.store:SecretStore:payments:vault-backend" {
		t.Errorf("namespaced storeRef = (%+v, %v)", ref, ok)
	}
	cref, ok := storeRefForES(document{
		Metadata: objectMeta{Name: "app-es"},
		Spec:     externalSecret{SecretStoreRef: secretStoreRef{Name: "global-aws", Kind: kindClusterSecretStore}},
	})
	if !ok || cref.ref() != "eso.store:ClusterSecretStore:cluster:global-aws" {
		t.Errorf("cluster storeRef = (%+v, %v)", cref, ok)
	}

	// namespaceOf and targetSecretName defaults.
	if ns := namespaceOf(document{}); ns != defaultNamespace {
		t.Errorf("namespaceOf empty = %q, want %q", ns, defaultNamespace)
	}
	es := document{Metadata: objectMeta{Name: "meta-name"}}
	if got := targetSecretName(es); got != "meta-name" {
		t.Errorf("targetSecretName fallback = %q, want meta-name", got)
	}
	es.Spec.Target.Name = "explicit-secret"
	if got := targetSecretName(es); got != "explicit-secret" {
		t.Errorf("targetSecretName explicit = %q, want explicit-secret", got)
	}

	// remoteKeysOf across data, dataFrom.extract, dataFrom.find.path, dataFrom.find.name.
	esKeys := document{
		Spec: externalSecret{
			Data: []dataEntry{
				{RemoteRef: remoteRef{Key: "db/password"}},
				{RemoteRef: remoteRef{Key: "  "}},
			},
			DataFrom: []dataFromEntry{
				{Extract: &extractRef{Key: "app/config"}},
				{Find: &findRef{Path: "services/billing/"}},
				{Find: &findRef{Name: "api-.*"}},
				{},
			},
		},
	}
	keys := remoteKeysOf(esKeys)
	want := []string{"db/password", "app/config", "services/billing/", "api-.*"}
	if len(keys) != len(want) {
		t.Fatalf("remoteKeysOf = %v, want %v", keys, want)
	}
	for i := range want {
		if keys[i] != want[i] {
			t.Errorf("keys[%d] = %q, want %q", i, keys[i], want[i])
		}
	}
}

func TestIsESODocAndDeriveEdgesP62(t *testing.T) {
	now := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)

	if !isESODoc(document{APIVersion: "external-secrets.io/v1", Kind: kindExternalSecret}) {
		t.Error("v1 ExternalSecret should be recognized")
	}
	if !isESODoc(document{APIVersion: "external-secrets.io/v1beta1", Kind: kindClusterSecretStore}) {
		t.Error("v1beta1 ClusterSecretStore should be recognized")
	}
	if isESODoc(document{APIVersion: "v1", Kind: "Secret"}) {
		t.Error("core k8s Secret must not be recognized as ESO doc")
	}
	if isESODoc(document{APIVersion: "external-secrets.io/v1", Kind: "PushSecret"}) {
		t.Error("PushSecret must not be recognized")
	}

	// creationPolicy=None emits zero edges.
	noneES := document{
		Metadata: objectMeta{Name: "s1", Namespace: "prod"},
		Spec: externalSecret{
			SecretStoreRef: secretStoreRef{Name: "vault"},
			Target:         target{CreationPolicy: " none "},
			Data:           []dataEntry{{RemoteRef: remoteRef{Key: "k1"}}},
		},
	}
	if edges := deriveEdges(noneES, now); len(edges) != 0 {
		t.Errorf("creationPolicy=None emitted %d edges, want 0", len(edges))
	}

	// Missing secret name or missing keys emits zero edges.
	noName := document{
		Spec: externalSecret{
			SecretStoreRef: secretStoreRef{Name: "vault"},
			Data:           []dataEntry{{RemoteRef: remoteRef{Key: "k1"}}},
		},
	}
	if edges := deriveEdges(noName, now); len(edges) != 0 {
		t.Errorf("missing target name emitted %d edges, want 0", len(edges))
	}

	// Valid Owner policy emits one write edge per remote key.
	validES := document{
		Metadata: objectMeta{Name: "app-creds", Namespace: "prod"},
		Spec: externalSecret{
			SecretStoreRef: secretStoreRef{Name: "aws-sm", Kind: kindClusterSecretStore},
			Target:         target{Name: "k8s-app-creds", CreationPolicy: "Owner"},
			Data:           []dataEntry{{RemoteRef: remoteRef{Key: "prod/api-key"}}},
			DataFrom:       []dataFromEntry{{Extract: &extractRef{Key: "prod/bundle"}}},
		},
	}
	edges := deriveEdges(validES, now)
	if len(edges) != 2 {
		t.Fatalf("deriveEdges = %d, want 2", len(edges))
	}
	if edges[0].OriginRef != "eso.store:ClusterSecretStore:cluster:aws-sm" || edges[0].ResourceRef != "prod/k8s-app-creds" || edges[0].ToolRef != "prod/api-key" {
		t.Errorf("unexpected edge[0]: %+v", edges[0])
	}
}

func TestDecodeMultiDocAndDirectoryGatherP62(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "nested.yaml"), 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ignored.txt"), []byte("not yaml"), 0o600); err != nil {
		t.Fatalf("write ignored: %v", err)
	}

	multiYAML := `---
apiVersion: v1
kind: ConfigMap
metadata:
  name: ignore-me
---
apiVersion: external-secrets.io/v1
kind: SecretStore
metadata:
  name: team-vault
  namespace: apps
spec:
  provider:
    vault:
      server: https://vault.example.test
---
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata:
  name: billing-es
  namespace: apps
spec:
  secretStoreRef:
    name: team-vault
  data:
    - secretKey: token
      remoteRef:
        key: billing/token
`
	if err := os.WriteFile(filepath.Join(dir, "01-multi.yaml"), []byte(multiYAML), 0o600); err != nil {
		t.Fatalf("write multi.yaml: %v", err)
	}
	jsonDoc := `{"apiVersion":"external-secrets.io/v1beta1","kind":"ExternalSecret","metadata":{"name":"json-es"},"spec":{"secretStoreRef":{"name":"global-store","kind":"ClusterSecretStore"},"dataFrom":[{"find":{"path":"shared/"}}]}}`
	if err := os.WriteFile(filepath.Join(dir, "02-extra.json"), []byte(jsonDoc), 0o600); err != nil {
		t.Fatalf("write extra.json: %v", err)
	}

	s := New()
	s.now = func() time.Time { return time.Date(2026, 6, 15, 11, 0, 0, 0, time.UTC) }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	sink := &p62ESOSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.edges) != 2 {
		t.Fatalf("Gather emitted %d edges, want 2", len(sink.edges))
	}
	if sink.edges[0].ResourceRef != "apps/billing-es" || sink.edges[1].ResourceRef != "default/json-es" {
		t.Errorf("unexpected edge order/refs: %+v", sink.edges)
	}
}

func TestOpenAndGatherErrorPathsP62(t *testing.T) {
	s := New()
	if err := s.Open(context.Background(), sdk.Config{}); err == nil {
		t.Error("Open with empty path should fail")
	}

	// Missing file fails on Gather.
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": filepath.Join(t.TempDir(), "missing.yaml")}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := s.Gather(context.Background(), &p62ESOSink{}); err == nil {
		t.Error("Gather on missing path should fail")
	}

	// Canceled context interrupts Gather.
	p := filepath.Join(t.TempDir(), "es.yaml")
	esYAML := "apiVersion: external-secrets.io/v1\nkind: ExternalSecret\nmetadata:\n  name: x\nspec:\n  secretStoreRef:\n    name: st\n  data:\n    - remoteRef:\n        key: k\n"
	if err := os.WriteFile(p, []byte(esYAML), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": p}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, &p62ESOSink{}); err == nil {
		t.Error("Gather with canceled ctx should fail")
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close: %v", err)
	}
}
