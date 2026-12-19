// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package redact

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestCleanJSONTable(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		wantErr string
		check   func(t *testing.T, out string)
	}{
		{
			name: "clean-preserves-exact-numbers-and-structure",
			raw:  `{"id":9007199254740993,"tags":["alpha","beta"],"active":true}`,
			check: func(t *testing.T, out string) {
				if !strings.Contains(out, "9007199254740993") || !strings.Contains(out, `"alpha"`) {
					t.Fatalf("unexpected cleaned JSON: %s", out)
				}
			},
		},
		{
			name: "masks-sensitive-key-string-and-nested-object",
			raw:  `{"api_key":"secret-value-1","password":{"nested":"secret-value-2"},"ok":"visible"}`,
			check: func(t *testing.T, out string) {
				var m map[string]any
				if err := json.Unmarshal([]byte(out), &m); err != nil {
					t.Fatalf("unmarshal: %v", err)
				}
				if m["api_key"] != Placeholder || m["password"] != Placeholder || m["ok"] != "visible" {
					t.Fatalf("unexpected masked map: %#v", m)
				}
			},
		},
		{
			name: "masks-secret-inside-array-element",
			raw:  `{"items":["safe","Bearer abcDEF123456_token"]}`,
			check: func(t *testing.T, out string) {
				if strings.Contains(out, "abcDEF123456_token") || !strings.Contains(out, Placeholder) {
					t.Fatalf("secret in array was not masked: %s", out)
				}
			},
		},
		{
			name:    "rejects-sensitive-key-name",
			raw:     `{"token=abcd1234":"value"}`,
			wantErr: "sensitive JSON key",
		},
		{
			name:    "rejects-invalid-json",
			raw:     `{"unterminated":`,
			wantErr: "unexpected EOF",
		},
		{
			name:    "rejects-trailing-json-value",
			raw:     `{"a":1}{"b":2}`,
			wantErr: "expected one JSON value",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := CleanJSON([]byte(tc.raw))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("CleanJSON err = %v, want substring %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("CleanJSON unexpected error: %v", err)
			}
			tc.check(t, string(out))
		})
	}
}

func TestReviewableJSONTable(t *testing.T) {
	passGuard := func(raw, repl string) (string, error) { return repl, nil }
	failGuard := func(raw, repl string) (string, error) { return "", errors.New("guard rejected") }

	cases := []struct {
		name    string
		raw     string
		guard   func(string, string) (string, error)
		wantErr string
		check   func(t *testing.T, out string)
	}{
		{
			name:    "nil-guard-rejected",
			raw:     `{"ok":"yes"}`,
			guard:   nil,
			wantErr: "review guard is required",
		},
		{
			name:  "clean-json-passes",
			raw:   `{"path":"/tmp/file","count":3}`,
			guard: passGuard,
			check: func(t *testing.T, out string) {
				if !strings.Contains(out, `"/tmp/file"`) {
					t.Fatalf("unexpected output: %s", out)
				}
			},
		},
		{
			name:  "literal-known-credential-in-credential-field-masked",
			raw:   `{"api_key":"olvs_` + `1234567890abcdef"}`,
			guard: passGuard,
			check: func(t *testing.T, out string) {
				if strings.Contains(out, "olvs_"+"1234567890abcdef") || !strings.Contains(out, Placeholder) {
					t.Fatalf("expected credential masked to placeholder, got %s", out)
				}
			},
		},
		{
			name:    "non-string-credential-field-rejected",
			raw:     `{"password":{"nested":true}}`,
			guard:   passGuard,
			wantErr: "not reviewable",
		},
		{
			name:    "non-credential-value-in-credential-field-rejected",
			raw:     `{"password":"echo hello && rm -rf /"}`,
			guard:   passGuard,
			wantErr: "hides nonsecret argument content",
		},
		{
			name:    "guard-error-propagated",
			raw:     `{"token":"custom-` + `opaque-string"}`,
			guard:   failGuard,
			wantErr: "guard rejected",
		},
		{
			name:    "control-char-in-bearer-rejected",
			raw:     `{"auth":"Bearer abcdef123456\nrm -rf /"}`,
			guard:   passGuard,
			wantErr: "hides nonsecret argument content",
		},
		{
			name:    "pem-header-not-treated-as-complete-literal",
			raw:     `{"secret":"-----BEGIN ` + `PRIVATE KEY-----"}`,
			guard:   passGuard,
			wantErr: "hides nonsecret argument content",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := ReviewableJSON([]byte(tc.raw), tc.guard)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("ReviewableJSON err = %v, want substring %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ReviewableJSON unexpected error: %v", err)
			}
			tc.check(t, string(out))
		})
	}
}

func TestLiteralJSONSecretTable(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want bool
	}{
		{"olivares-session", "olvs_" + "1234567890abcdef", true},
		{"bearer-token", "Bearer abcdef1234567890", true},
		{"bearer-with-newline", "Bearer abcdef1234567890\n", false},
		{"pem-header-excluded", "-----BEGIN " + "PRIVATE KEY-----", false},
		{"partial-match-rejected", "prefix olvs_" + "1234567890abcdef", false},
		{"plain-text", "hello-world", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := literalJSONSecret(tc.in); got != tc.want {
				t.Errorf("literalJSONSecret(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestHTTPErrorWebhookCookieURLAndBOM(t *testing.T) {
	req, err := http.NewRequest(http.MethodPost, "https://alice:urlpass99@api.invalid/v1/items?api_key=qsecret77&page=2", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Authorization", "Custom clientid88:clientsec99")
	req.AddCookie(&http.Cookie{Name: "sid", Value: "cookieval55"})

	webhook := "https://hooks.invalid/services/T0001/B0002/hookseg33?sig=hooksig44#hookfrag66"

	cases := []struct {
		name      string
		raw       string
		forbidden string
	}{
		{"webhook-path-segment", "failed calling hookseg33", "hookseg33"},
		{"webhook-query-value", "bad signature hooksig44", "hooksig44"},
		{"webhook-fragment", "ref hookfrag66", "hookfrag66"},
		{"cookie-value", "rejected cookieval55", "cookieval55"},
		{"url-userinfo-password", "auth urlpass99 failed", "urlpass99"},
		{"url-sensitive-query", "invalid qsecret77", "qsecret77"},
		{"auth-colon-pair", "bad clientsec99", "clientsec99"},
		{"utf8-bom-json", "\xef\xbb\xbf" + `{"code":401,"text":"rejected cookieval55"}`, "cookieval55"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := HTTPError([]byte(tc.raw), 256, req, webhook)
			if strings.Contains(out, tc.forbidden) {
				t.Errorf("HTTPError leaked %q in %q", tc.forbidden, out)
			}
		})
	}
}

func TestProtocolAndSensitiveHTTPFieldTables(t *testing.T) {
	protoCases := []struct {
		key  string
		want bool
	}{
		{"code", true},
		{"error_code", true},
		{"status", true},
		{"status_code", true},
		{"ok", true},
		{"success", true},
		{"error", true},
		{"errors", true},
		{"type", true},
		{"text", true},
		{"message", true},
		{"request_id", true},
		{"custom_field", false},
	}
	for _, tc := range protoCases {
		if got := protocolHTTPField(tc.key); got != tc.want {
			t.Errorf("protocolHTTPField(%q) = %v, want %v", tc.key, got, tc.want)
		}
	}

	sensCases := []struct {
		key  string
		want bool
	}{
		{"Authorization", true},
		{"Proxy-Authorization", true},
		{"Set-Cookie", true},
		{"X-Api-Key", true},
		{"client_secret", true},
		{"access_token", true},
		{"user_password", true},
		{"assertion", true},
		{"request_body", true},
		{"payload", true},
		{"debug", true},
		{"status_code", false},
		{"request_id", false},
	}
	for _, tc := range sensCases {
		if got := sensitiveHTTPField(tc.key); got != tc.want {
			t.Errorf("sensitiveHTTPField(%q) = %v, want %v", tc.key, got, tc.want)
		}
	}
}

func TestCleanContainsSecretAndDSNEdgeCases(t *testing.T) {
	if got := Clean("plain text"); got != "plain text" {
		t.Errorf("Clean(plain) = %q", got)
	}
	if !ContainsSecret("https://user:pass@host.invalid/p") {
		t.Error("ContainsSecret missed URL userinfo")
	}
	if !ContainsSecret("password=longenough") {
		t.Error("ContainsSecret missed kv secret")
	}
	dsn := SanitizeDSN("postgres://:onlypass@db.invalid:5432/app?sslmode=require#frag")
	if strings.Contains(dsn, "onlypass") || strings.Contains(dsn, "sslmode") || !strings.Contains(dsn, "db.invalid:5432/app") {
		t.Errorf("SanitizeDSN(empty-user) = %q", dsn)
	}
	if got := authority("host.invalid/path?q=1"); got != "host.invalid" {
		t.Errorf("authority = %q, want host.invalid", got)
	}
	if got := authority("barehost"); got != "barehost" {
		t.Errorf("authority(bare) = %q, want barehost", got)
	}
}
