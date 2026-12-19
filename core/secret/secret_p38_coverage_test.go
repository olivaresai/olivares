// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secret

import (
	"reflect"
	"testing"
)

func TestIsCredentialNameHandlesAndSplittingP38(t *testing.T) {
	mustMatch := []string{
		"apiKey",
		"API_KEY",
		"authToken",
		"dbPassword",
		"client_secret",
		"--passphrase",
		"--bearer",
		"x-signature",
		"userPasswd",
		"session_credentials",
	}
	for _, name := range mustMatch {
		if !IsCredentialName(name) {
			t.Errorf("IsCredentialName(%q) = false, want true", name)
		}
	}

	mustNotMatch := []string{
		"",
		"---",
		"timeout",
		"region",
		"host_name",
		"--key-file",
		"SIG_PATH",
		"auth-mode",
		"token_ttl",
		"secret_enabled",
		"password_hint",
		"api_key_url",
		"credential_id",
		"passphrase_ref",
	}
	for _, name := range mustNotMatch {
		if IsCredentialName(name) {
			t.Errorf("IsCredentialName(%q) = true, want false", name)
		}
	}
}

func TestContainsNamedCredentialAndUserinfoP38(t *testing.T) {
	mustDetect := []string{
		"https://alice:demo-pw@example.test/path",
		"https://example.test/api?key=demo123",
		"--api-key=demo123",
		"API_KEY=demo123",
		"host=db.internal password=demo-pw",
	}
	for _, val := range mustDetect {
		if !ContainsNamedCredential(val) {
			t.Errorf("ContainsNamedCredential(%q) = false, want true", val)
		}
	}

	mustIgnore := []string{
		"",
		"https://example.test/path",
		"https://" + Redacted + "@example.test/path",
		"key=" + Redacted,
		"key=",
		"--key-file=/etc/olivares/key.pem",
		"auth-mode=oidc",
		"region=eu-west-1",
	}
	for _, val := range mustIgnore {
		if ContainsNamedCredential(val) {
			t.Errorf("ContainsNamedCredential(%q) = true, want false", val)
		}
	}
}

func TestRedactValueURLUserinfoQueryAndAssignmentsP38(t *testing.T) {
	inURL := "https://alice:demo-pw@host.test/v1?page=2&token=demo-tok#section"
	wantURL := "https://" + Redacted + "@host.test/v1?page=" + Redacted + "&token=" + Redacted + "#section"
	if got := RedactValue(inURL); got != wantURL {
		t.Fatalf("RedactValue(URL) = %q, want %q", got, wantURL)
	}
	if got := RedactValue(wantURL); got != wantURL {
		t.Fatalf("RedactValue not idempotent on URL: %q", got)
	}

	inKV := "host=db.local api_key=demo-key region=eu auth_mode=tls"
	wantKV := "host=db.local api_key=" + Redacted + " region=eu auth_mode=tls"
	if got := RedactValue(inKV); got != wantKV {
		t.Fatalf("RedactValue(KV) = %q, want %q", got, wantKV)
	}

	if got := RedactValue("plain-value-without-secrets"); got != "plain-value-without-secrets" {
		t.Fatalf("RedactValue altered plain value: %q", got)
	}
}

func TestRedactArgsAndCredentialArgumentP38(t *testing.T) {
	if got := RedactArgs(nil); got != nil {
		t.Fatalf("RedactArgs(nil) = %v, want nil", got)
	}

	args := []string{
		"--host", "db.local",
		"--api-key", "demo-val",
		"--token", "--verbose",
		"--key-file", "/etc/demo.pem",
		"https://u:p@host.test/x",
	}
	got := RedactArgs(args)
	want := []string{
		"--host", "db.local",
		"--api-key", Redacted,
		"--token", "--verbose",
		"--key-file", "/etc/demo.pem",
		"https://" + Redacted + "@host.test/x",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("RedactArgs = %v, want %v", got, want)
	}

	if idx := CredentialArgument([]string{"--host", "db", "--api-key", "demo-val"}); idx != 3 {
		t.Fatalf("CredentialArgument(flag value) = %d, want 3", idx)
	}
	if idx := CredentialArgument([]string{"--host", "db", "--api-key", Redacted}); idx != -1 {
		t.Fatalf("CredentialArgument(redacted) = %d, want -1", idx)
	}
	if idx := CredentialArgument([]string{"--key-file", "/tmp/key.pem", "--region", "us"}); idx != -1 {
		t.Fatalf("CredentialArgument(handle flag) = %d, want -1", idx)
	}
	if idx := CredentialArgument([]string{"https://u:p@host.test/x"}); idx != 0 {
		t.Fatalf("CredentialArgument(userinfo) = %d, want 0", idx)
	}
}

func TestKeepRedactedAndConfigKeyBackstopP38(t *testing.T) {
	if val, ok := KeepRedacted("new-client-value", "old-secret", Redacted); !ok || val != "new-client-value" {
		t.Fatalf("KeepRedacted(plain) = (%q, %v), want (new-client-value, true)", val, ok)
	}
	if val, ok := KeepRedacted(Redacted, "stored-secret", Redacted); !ok || val != "stored-secret" {
		t.Fatalf("KeepRedacted(exact redacted) = (%q, %v), want (stored-secret, true)", val, ok)
	}
	if val, ok := KeepRedacted("prefix-"+Redacted, "stored-secret", Redacted); ok || val != "" {
		t.Fatalf("KeepRedacted(partial mismatch) = (%q, %v), want (\"\", false)", val, ok)
	}
	if val, ok := KeepRedacted(Redacted, "stored-secret", ""); ok || val != "" {
		t.Fatalf("KeepRedacted(empty storedRedacted) = (%q, %v), want (\"\", false)", val, ok)
	}

	if !IsCredentialBearingConfigKey("aws-access-key-id") {
		t.Fatalf("expected aws-access-key-id to be credential-bearing")
	}
	if IsCredentialBearingConfigKey("api_endpoint") {
		t.Fatalf("expected api_endpoint not to be credential-bearing")
	}
	if !ContainsInlineCredential("postgres://user:demo-pw@db.local:5432/app") {
		t.Fatalf("expected inline authority credential to be detected")
	}
	if ContainsInlineCredential("https://db.local/health") {
		t.Fatalf("expected plain URL not to be flagged")
	}
}
