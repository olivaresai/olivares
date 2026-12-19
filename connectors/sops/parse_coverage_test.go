// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package sops

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseEncryptedCoverage(t *testing.T) {
	tests := []struct {
		name     string
		doc      string
		wantOK   bool
		wantRefs []recipient
	}{
		{
			name:   "invalid_yaml",
			doc:    "sops: [\n  unclosed",
			wantOK: false,
		},
		{
			name:   "plain_yaml_without_sops_block",
			doc:    "apiVersion: v1\nkind: ConfigMap\n",
			wantOK: false,
		},
		{
			name:     "empty_sops_block",
			doc:      "sops: {}\n",
			wantOK:   true,
			wantRefs: nil,
		},
		{
			name: "all_six_recipient_types_and_key_groups_deduped",
			doc: `
secret_key: ENC[AES256_GCM,data:opaque]
sops:
  age:
    - recipient: " age1examplealpha "
      enc: "MUST_NOT_LEAK_AGE_KEY"
    - recipient: "   "
  kms:
    - arn: "arn:aws:kms:us-east-1:111122223333:key/example-1"
      enc: "MUST_NOT_LEAK_KMS_KEY"
  gcp_kms:
    - resource_id: "projects/p/locations/global/keyRings/r/cryptoKeys/k"
  azure_kv:
    - vault_url: "https://kv.example.invalid/"
      name: "sops-key"
    - vault_url: ""
      name: ""
  hc_vault:
    - vault_address: "https://vault.example.invalid:8200"
      engine_path: "/v1/transit"
      key_name: "sops-transit"
    - vault_address: ""
      key_name: ""
  pgp:
    - fp: "AAAABBBBCCCCDDDDEEEE11112222333344445555"
  key_groups:
    - age:
        - recipient: "age1examplealpha"
        - recipient: "age1examplebeta"
`,
			wantOK: true,
			wantRefs: []recipient{
				{typ: recipientAge, ref: "sops.age:age1examplealpha"},
				{typ: recipientKMS, ref: "sops.kms:arn:aws:kms:us-east-1:111122223333:key/example-1"},
				{typ: recipientGCPKMS, ref: "sops.gcp_kms:projects/p/locations/global/keyRings/r/cryptoKeys/k"},
				{typ: recipientAzureKV, ref: "sops.azure_kv:https://kv.example.invalid/sops-key"},
				{typ: recipientVault, ref: "sops.hc_vault:https://vault.example.invalid:8200/v1/transit/sops-transit"},
				{typ: recipientPGP, ref: "sops.pgp:AAAABBBBCCCCDDDDEEEE11112222333344445555"},
				{typ: recipientAge, ref: "sops.age:age1examplebeta"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseEncrypted([]byte(tc.doc))
			if ok != tc.wantOK {
				t.Fatalf("parseEncrypted() ok = %v, want %v (recips=%+v)", ok, tc.wantOK, got)
			}
			if !tc.wantOK {
				return
			}
			if len(tc.wantRefs) == 0 {
				if len(got) != 0 {
					t.Fatalf("parseEncrypted() = %+v, want empty", got)
				}
				return
			}
			if !reflect.DeepEqual(got, tc.wantRefs) {
				t.Fatalf("parseEncrypted() =\n %+v\nwant:\n %+v", got, tc.wantRefs)
			}
			for _, r := range got {
				if strings.Contains(r.ref, "MUST_NOT_LEAK") {
					t.Fatalf("encrypted data key leaked into recipient ref: %q", r.ref)
				}
			}
		})
	}
}

func TestSplitListCoverage(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []string
	}{
		{name: "empty", in: "", want: []string{}},
		{name: "commas_and_spaces", in: " a , b , , c ", want: []string{"a", "b", "c"}},
		{name: "newlines_and_crlf", in: "age1a\nage1b\r\nage1c\r\n", want: []string{"age1a", "age1b", "age1c"}},
		{name: "mixed_delimiters", in: "k1, k2\nk3,\r\n  k4  ", want: []string{"k1", "k2", "k3", "k4"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := splitList(tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("splitList(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestDedupeRecipientsCoverage(t *testing.T) {
	in := []recipient{
		{typ: recipientAge, ref: "sops.age:k1"},
		{typ: recipientPGP, ref: "sops.pgp:fp1"},
		{typ: recipientAge, ref: "sops.age:k1"},
		{typ: recipientKMS, ref: "sops.kms:arn1"},
		{typ: recipientPGP, ref: "sops.pgp:fp1"},
	}
	want := []recipient{
		{typ: recipientAge, ref: "sops.age:k1"},
		{typ: recipientPGP, ref: "sops.pgp:fp1"},
		{typ: recipientKMS, ref: "sops.kms:arn1"},
	}
	got := dedupeRecipients(in)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("dedupeRecipients() = %+v, want %+v", got, want)
	}
}
