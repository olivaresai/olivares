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

type sinkP60 struct {
	edges []model.EdgeObservation
	err   error
}

func (s *sinkP60) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if e, ok := obs.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func TestParseEncryptedAllRecipientTypesAndKeyGroupsP60(t *testing.T) {
	doc := `
secret_value: ENC[AES256_GCM,data:abc,type:str]
sops:
  age:
    - recipient: " age1primarykey00000000000000000000000000000000000000000000000 "
    - recipient: "   "
  kms:
    - arn: "arn:aws:kms:us-east-1:111122223333:key/11111111-2222-3333-4444-555555555555"
  gcp_kms:
    - resource_id: "projects/demo/locations/global/keyRings/ring/cryptoKeys/k1"
  azure_kv:
    - vault_url: "https://demo-vault.vault.azure.net///"
      name: "demo-key"
    - vault_url: ""
      name: ""
  hc_vault:
    - vault_address: "https://vault.example.internal"
      engine_path: "/transit"
      key_name: "sops-key"
    - vault_address: ""
      key_name: ""
  pgp:
    - fp: "AABBCCDD11223344556677889900AABBCCDD1122"
  key_groups:
    - age:
        - recipient: "age1primarykey00000000000000000000000000000000000000000000000"
        - recipient: "age1groupkey0000000000000000000000000000000000000000000000000"
`
	recips, ok := parseEncrypted([]byte(doc))
	if !ok {
		t.Fatal("parseEncrypted returned ok=false for valid SOPS document")
	}

	want := []recipient{
		{typ: recipientAge, ref: "sops.age:age1primarykey00000000000000000000000000000000000000000000000"},
		{typ: recipientKMS, ref: "sops.kms:arn:aws:kms:us-east-1:111122223333:key/11111111-2222-3333-4444-555555555555"},
		{typ: recipientGCPKMS, ref: "sops.gcp_kms:projects/demo/locations/global/keyRings/ring/cryptoKeys/k1"},
		{typ: recipientAzureKV, ref: "sops.azure_kv:https://demo-vault.vault.azure.net/demo-key"},
		{typ: recipientVault, ref: "sops.hc_vault:https://vault.example.internal/transit/sops-key"},
		{typ: recipientPGP, ref: "sops.pgp:AABBCCDD11223344556677889900AABBCCDD1122"},
		{typ: recipientAge, ref: "sops.age:age1groupkey0000000000000000000000000000000000000000000000000"},
	}
	if len(recips) != len(want) {
		t.Fatalf("got %d recipients %+v, want %d %+v", len(recips), recips, len(want), want)
	}
	for i := range want {
		if recips[i] != want[i] {
			t.Errorf("recipient[%d] = %+v, want %+v", i, recips[i], want[i])
		}
	}
}

func TestParseEncryptedInvalidAndMissingBlockP60(t *testing.T) {
	if _, ok := parseEncrypted([]byte("plain: true\n")); ok {
		t.Fatal("plain YAML without sops block must return ok=false")
	}
	if _, ok := parseEncrypted([]byte("sops: null\n")); ok {
		t.Fatal("null sops block must return ok=false")
	}
	if _, ok := parseEncrypted([]byte(":\t[invalid yaml")); ok {
		t.Fatal("malformed YAML must return ok=false")
	}

	jsonDoc := `{"sops":{"age":[{"recipient":"age1jsonrecipient"}]}}`
	recips, ok := parseEncrypted([]byte(jsonDoc))
	if !ok || len(recips) != 1 || recips[0].ref != "sops.age:age1jsonrecipient" {
		t.Fatalf("JSON SOPS doc = (%+v, %v), want 1 age recipient", recips, ok)
	}
}

func TestSplitListAndDedupeRecipientsP60(t *testing.T) {
	got := splitList(" age1a, age1b \n age1c\r\n, , ")
	want := []string{"age1a", "age1b", "age1c"}
	if len(got) != len(want) {
		t.Fatalf("splitList = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("splitList[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	if empty := splitList(" , \n "); len(empty) != 0 {
		t.Fatalf("empty splitList = %v, want empty", empty)
	}

	deduped := dedupeRecipients([]recipient{
		{typ: recipientAge, ref: "sops.age:a"},
		{typ: recipientKMS, ref: "sops.kms:k"},
		{typ: recipientAge, ref: "sops.age:a"},
	})
	if len(deduped) != 2 || deduped[0].ref != "sops.age:a" || deduped[1].ref != "sops.kms:k" {
		t.Fatalf("dedupeRecipients = %+v, want 2 unique in first-seen order", deduped)
	}
}

func TestIsCandidateAndRelRefP60(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{".sops.yaml", true},
		{"secrets.yaml", true},
		{"secrets.YML", true},
		{"config.JSON", true},
		{"README.md", false},
		{"app.env", false},
	}
	for _, tc := range cases {
		if got := isCandidate(tc.name); got != tc.want {
			t.Errorf("isCandidate(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}

	if got := relRef("/repo", "/repo/sub/dir/secret.yaml"); got != "sub/dir/secret.yaml" {
		t.Errorf("relRef = %q, want sub/dir/secret.yaml", got)
	}
	if got := relRef("relative/root", "/abs/file.yaml"); got != "file.yaml" {
		t.Errorf("relRef fallback = %q, want file.yaml", got)
	}
}

func TestSourceGatherErrorCancellationAndClockP60(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name || d.Type != sdk.TypeSource || len(d.ConfigFields) != 1 || d.ConfigFields[0].Key != "path" {
		t.Fatalf("unexpected descriptor: %+v", d)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "   "}}); err == nil {
		t.Fatal("Open with blank path must fail")
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	dir := t.TempDir()
	encFile := filepath.Join(dir, "enc.yaml")
	if err := os.WriteFile(encFile, []byte("sops:\n  age:\n    - recipient: age1test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ignore.txt"), []byte("sops:\n  age:\n    - recipient: age1skip\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	fixed := time.Date(2026, 5, 10, 14, 30, 0, 0, time.FixedZone("EST", -5*3600))
	s.now = func() time.Time { return fixed }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &sinkP60{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.edges) != 1 || !sink.edges[0].ObservedAt.Equal(fixed.UTC()) {
		t.Fatalf("got edges %+v, want 1 edge at %v", sink.edges, fixed.UTC())
	}

	// Sink error propagation.
	wantErr := errors.New("sink failed")
	if err := s.Gather(context.Background(), &sinkP60{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather sink error = %v, want %v", err, wantErr)
	}

	// Context cancellation.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, &sinkP60{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather canceled = %v, want context.Canceled", err)
	}

	// Nonexistent path.
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": filepath.Join(dir, "missing")}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Gather(context.Background(), &sinkP60{}); err == nil {
		t.Fatal("Gather on missing path must fail")
	}
}
