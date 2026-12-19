// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secret

import (
	"reflect"
	"testing"
)

func TestNameWordsAndIsNameByteP26(t *testing.T) {
	wordCases := []struct {
		in   string
		want []string
	}{
		{"", nil},
		{"---", nil},
		{"api_key", []string{"api", "key"}},
		{"apiKey", []string{"api", "key"}},
		{"--auth-token", []string{"auth", "token"}},
		{"oauth2Token", []string{"oauth2", "token"}},
		{"API_KEY_FILE", []string{"api", "key", "file"}},
	}
	for _, tc := range wordCases {
		got := nameWords(tc.in)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("nameWords(%q) = %#v, want %#v", tc.in, got, tc.want)
		}
	}

	validBytes := []byte{'a', 'z', 'A', 'Z', '0', '9', '_', '-', '.'}
	for _, b := range validBytes {
		if !isNameByte(b) {
			t.Errorf("isNameByte(%q) = false, want true", b)
		}
	}
	invalidBytes := []byte{' ', '=', '/', '?', '&', ';', '@', ':'}
	for _, b := range invalidBytes {
		if isNameByte(b) {
			t.Errorf("isNameByte(%q) = true, want false", b)
		}
	}
}

func TestAssignmentsP26(t *testing.T) {
	got := assignments("a=1&api_key=sec123;mode=fast,token=tok#frag")
	want := []struct {
		name string
		val  string
	}{
		{"a", "1"},
		{"api_key", "sec123"},
		{"mode", "fast"},
		{"token", "tok"},
	}
	if len(got) != len(want) {
		t.Fatalf("assignments len = %d, want %d (%#v)", len(got), len(want), got)
	}
	s := "a=1&api_key=sec123;mode=fast,token=tok#frag"
	for i, w := range want {
		if got[i].name != w.name || s[got[i].start:got[i].end] != w.val {
			t.Errorf("assignment[%d] = (%q, %q), want (%q, %q)", i, got[i].name, s[got[i].start:got[i].end], w.name, w.val)
		}
	}

	// Leading '=' with no name produces no assignment.
	if empty := assignments("=orphan"); len(empty) != 0 {
		t.Errorf("assignments(=orphan) = %#v, want empty", empty)
	}
}

func TestCredentialFlagP26(t *testing.T) {
	cases := []struct {
		arg  string
		want bool
	}{
		{"--api-key", true},
		{"-token", true},
		{"--password", true},
		{"--api-key=secret", false},
		{"--key-file", false},
		{"--auth-mode", false},
		{"api-key", false},
		{"--timeout", false},
	}
	for _, tc := range cases {
		if got := credentialFlag(tc.arg); got != tc.want {
			t.Errorf("credentialFlag(%q) = %v, want %v", tc.arg, got, tc.want)
		}
	}
}

func TestCanonicalSchemeAndIsReferenceP26(t *testing.T) {
	schemeCases := []struct {
		in   string
		want string
	}{
		{"db", SchemeStore},
		{"  DB ", SchemeStore},
		{"STORE", SchemeStore},
		{" Env ", SchemeEnv},
		{"Vault", SchemeVault},
		{"custom", "custom"},
	}
	for _, tc := range schemeCases {
		if got := canonicalScheme(tc.in); got != tc.want {
			t.Errorf("canonicalScheme(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	refCases := []struct {
		in   string
		want bool
	}{
		{"store:my-secret", true},
		{"db:my-secret", true},
		{"env:API_KEY", true},
		{"file:/run/secrets/key", true},
		{"vault:secret/data/app#key", true},
		{"aws-secretsmanager:prod/key", true},
		{"gcp-secretmanager:proj/key", true},
		{"azure-keyvault:vault/key", true},
		{"infisical:/prod/key", true},
		{"k8s-secret:ns/name/key", true},
		{"store:", false},
		{"store:   ", false},
		{"https://example.com/api", false},
		{"plain-literal", false},
		{"", false},
	}
	for _, tc := range refCases {
		if got := IsReference(tc.in); got != tc.want {
			t.Errorf("IsReference(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
