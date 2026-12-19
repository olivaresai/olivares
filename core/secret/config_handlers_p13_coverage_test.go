// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package secret

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestIsCredentialBearingConfigKeyP13(t *testing.T) {
	t.Parallel()

	cases := []struct {
		key  string
		want bool
	}{
		{"api_key", true},
		{"API-KEY", true},
		{"  x.api.key  ", true},
		{"aws_access_key_id", true},
		{"aws_secret_access_key", true},
		{"olivares_audit_signing_key", true},
		{"credential_ref", true},
		{"secret_ref", true},
		{"authorization", true},
		{"token", true},
		{"password", true},
		{"passwd", true},
		{"passphrase", true},
		{"secret", true},
		{"webhook_secret", true},
		{"oauth_token", true},
		{"db_password", true},
		{"ssh_private_key", true},
		{"provider_api_key", true},
		// Non-credential safe suffixes.
		{"cert_file", false},
		{"key_path", false},
		{"custom_ref", false},
		{"endpoint_url", false},
		{"service_uri", false},
		{"api_endpoint", false},
		{"user_name", false},
		{"tenant_id", false},
		{"password_hint", false},
		{"auth_type", false},
		{"retry_count", false},
		{"rate_limit", false},
		{"token_ttl", false},
		{"tls_enabled", false},
		{"region", false},
		{"", false},
	}

	for _, tc := range cases {
		if got := IsCredentialBearingConfigKey(tc.key); got != tc.want {
			t.Errorf("IsCredentialBearingConfigKey(%q) = %v, want %v", tc.key, got, tc.want)
		}
	}
}

func TestContainsInlineCredentialP13(t *testing.T) {
	t.Parallel()

	cases := []struct {
		val  string
		want bool
	}{
		{"", false},
		{"   ", false},
		{"https://api.example.com/v1/items", false},
		{"postgres://app@db.example.com:5432/app", false},
		{"postgres://app:@db.example.com:5432/app", false},
		{"postgres://app:hunter2@db.example.com:5432/app", true},
		{"https://:secretpass@proxy.example.com/path", true},
		{"db://user:secret@host/db", true},
		{"env:MY_API_TOKEN", false},
		{"file:/run/secrets/db_password", false},
		{"host=db.local password=supersecret sslmode=require", true},
		{"foo=1&api_key=abc123", true},
		{"client_secret=xyz", true},
		{"token=raw-inline-value", true},
		{"passwd=raw-inline-value", true},
		{"access_key=raw-inline-value", true},
		{"normal-non-secret-setting", false},
	}

	for _, tc := range cases {
		if got := ContainsInlineCredential(tc.val); got != tc.want {
			t.Errorf("ContainsInlineCredential(%q) = %v, want %v", tc.val, got, tc.want)
		}
	}
}

func TestEnvHandlerResolveAndReferencedP13(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	const varName = "OLIVARES_P13_TEST_ENV_SECRET_VAR"

	h := EnvHandler{
		Lookup: func(name string) (string, bool) {
			switch name {
			case varName:
				return "resolved-value", true
			case "EMPTY_VAR":
				return "", true
			default:
				return "", false
			}
		},
	}

	if _, err := h.Resolve(ctx, "MISSING_VAR"); err == nil || !strings.Contains(err.Error(), "not set") {
		t.Fatalf("missing var error = %v, want not set", err)
	}
	if _, err := h.Resolve(ctx, "EMPTY_VAR"); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("empty var error = %v, want empty", err)
	}

	got, err := h.Resolve(ctx, varName)
	if err != nil {
		t.Fatalf("Resolve(%q) unexpected error: %v", varName, err)
	}
	if string(got) != "resolved-value" {
		t.Fatalf("Resolve(%q) = %q, want resolved-value", varName, string(got))
	}
	if !EnvReferenced(varName) {
		t.Fatalf("EnvReferenced(%q) = false, want true", varName)
	}
}

func TestFileHandlerResolveP13(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	readErr := errors.New("permission denied")

	h := FileHandler{
		ReadFile: func(path string) ([]byte, error) {
			switch path {
			case "/err":
				return nil, readErr
			case "/empty":
				return []byte("\r\n"), nil
			case "/lf":
				return []byte("secret-lf\n"), nil
			case "/crlf":
				return []byte("secret-crlf\r\n"), nil
			case "/multi":
				return []byte("line1\nline2\n"), nil
			default:
				return []byte("verbatim"), nil
			}
		},
	}

	if _, err := h.Resolve(ctx, "/err"); !errors.Is(err, readErr) {
		t.Fatalf("Resolve(/err) = %v, want wrapped %v", err, readErr)
	}
	if _, err := h.Resolve(ctx, "/empty"); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("Resolve(/empty) = %v, want empty error", err)
	}

	cases := []struct {
		path string
		want string
	}{
		{"/lf", "secret-lf"},
		{"/crlf", "secret-crlf"},
		{"/multi", "line1\nline2"},
		{"/raw", "verbatim"},
	}
	for _, tc := range cases {
		got, err := h.Resolve(ctx, tc.path)
		if err != nil {
			t.Fatalf("Resolve(%q) unexpected error: %v", tc.path, err)
		}
		if string(got) != tc.want {
			t.Errorf("Resolve(%q) = %q, want %q", tc.path, string(got), tc.want)
		}
	}
}
