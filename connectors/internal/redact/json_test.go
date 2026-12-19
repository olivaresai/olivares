// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package redact

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestCleanJSON(t *testing.T) {
	cases := []struct {
		name        string
		input       string
		wantErr     bool
		mustContain []string
		mustAbsent  []string
	}{
		{
			name:        "preserves_safe_values_and_exact_number_spelling",
			input:       `{"count":12345678901234567890,"ratio":1e5,"ok":true,"empty":null,"tags":["a","b"]}`,
			mustContain: []string{`12345678901234567890`, `1e5`, `"ok":true`, `"empty":null`},
		},
		{
			name:        "masks_sensitive_key_scalar_and_nested_structure",
			input:       `{"api_key":"top-secret-val","client_secret":{"nested":"hidden"},"password":["p1","p2"],"safe":"visible"}`,
			mustContain: []string{`"api_key":"[REDACTED]"`, `"client_secret":"[REDACTED]"`, `"password":"[REDACTED]"`, `"safe":"visible"`},
			mustAbsent:  []string{`top-secret-val`, `hidden`, `p1`, `p2`},
		},
		{
			name:        "masks_secret_bearing_string_in_ordinary_key",
			input:       `{"note":"using sk-` + `ant-` + `abcdefghijklmnopqrstuvwxyz012345","url":"https://alice:hunter2@db.example.invalid/app"}`,
			mustContain: []string{`"note":"[REDACTED]"`, `"url":"[REDACTED]"`},
			mustAbsent:  []string{`sk-ant-`, `hunter2`},
		},
		{
			name:        "masks_sensitive_assignment_inside_array_element",
			input:       `{"args":["--flag","token=secret` + `value12345","--verbose"]}`,
			mustContain: []string{`"--flag"`, `"[REDACTED]"`, `"--verbose"`},
			mustAbsent:  []string{`secretvalue12345`},
		},
		{
			name:    "rejects_secret_in_json_key_name",
			input:   `{"sk-` + `ant-` + `abcdefghijklmnopqrstuvwxyz012345":"val"}`,
			wantErr: true,
		},
		{
			name:    "rejects_sensitive_assignment_in_json_key_name",
			input:   `{"api_key=abc":"val"}`,
			wantErr: true,
		},
		{
			name:    "rejects_invalid_json",
			input:   `{"a":`,
			wantErr: true,
		},
		{
			name:    "rejects_trailing_json_value",
			input:   `{"a":1}{"b":2}`,
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := CleanJSON([]byte(tc.input))
			if tc.wantErr {
				if err == nil {
					t.Fatalf("CleanJSON(%s) succeeded with %s, want error", tc.input, string(got))
				}
				return
			}
			if err != nil {
				t.Fatalf("CleanJSON(%s) unexpected error: %v", tc.input, err)
			}
			out := string(got)
			for _, sub := range tc.mustContain {
				if !strings.Contains(out, sub) {
					t.Fatalf("CleanJSON output %s missing %q", out, sub)
				}
			}
			for _, sub := range tc.mustAbsent {
				if strings.Contains(out, sub) {
					t.Fatalf("CleanJSON output %s leaked %q", out, sub)
				}
			}
		})
	}
}

func TestReviewableJSON(t *testing.T) {
	allowGuard := func(text, placeholder string) (string, error) {
		return placeholder, nil
	}
	guardErr := errors.New("shell review refused")
	denyGuard := func(_, _ string) (string, error) {
		return "", guardErr
	}

	t.Run("nil_review_guard_rejected", func(t *testing.T) {
		if _, err := ReviewableJSON([]byte(`{"safe":"ok"}`), nil); err == nil {
			t.Fatal("ReviewableJSON with nil guard must fail")
		}
	})

	t.Run("safe_json_passes_unchanged", func(t *testing.T) {
		got, err := ReviewableJSON([]byte(`{"host":"api.example.invalid","port":443}`), allowGuard)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		var m map[string]any
		if err := json.Unmarshal(got, &m); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if m["host"] != "api.example.invalid" {
			t.Fatalf("unexpected host: %v", m["host"])
		}
	})

	t.Run("literal_known_secret_in_credential_field_masked", func(t *testing.T) {
		secret := "sk-" + "ant-" + "abcdefghijklmnopqrstuvwxyz012345"
		got, err := ReviewableJSON([]byte(`{"api_key":"`+secret+`","env":"prod"}`), allowGuard)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if strings.Contains(string(got), secret) {
			t.Fatalf("secret leaked: %s", string(got))
		}
		if !strings.Contains(string(got), `"api_key":"`+Placeholder+`"`) {
			t.Fatalf("expected placeholder in %s", string(got))
		}
	})

	t.Run("structured_value_in_credential_field_refused", func(t *testing.T) {
		_, err := ReviewableJSON([]byte(`{"api_key":{"cmd":"rm -rf /"}}`), allowGuard)
		if err == nil || !strings.Contains(err.Error(), "not reviewable") {
			t.Fatalf("expected not-reviewable error, got %v", err)
		}
	})

	t.Run("nonsecret_value_in_credential_field_refused", func(t *testing.T) {
		_, err := ReviewableJSON([]byte(`{"password":"plain-`+`text-command"}`), allowGuard)
		if err == nil || !strings.Contains(err.Error(), "nonsecret") {
			t.Fatalf("expected nonsecret masking refusal, got %v", err)
		}
	})

	t.Run("control_char_in_credential_field_refused", func(t *testing.T) {
		_, err := ReviewableJSON([]byte(`{"auth":"Bearer abcdefgh1234\nrm -rf /"}`), allowGuard)
		if err == nil {
			t.Fatal("credential containing newline must be refused")
		}
	})

	t.Run("pem_header_in_credential_field_refused", func(t *testing.T) {
		_, err := ReviewableJSON([]byte(`{"secret":"-----BEGIN `+`PRIVATE KEY-----"}`), allowGuard)
		if err == nil {
			t.Fatal("PEM header alone must not be treated as complete literal secret")
		}
	})

	t.Run("review_guard_error_propagates", func(t *testing.T) {
		_, err := ReviewableJSON([]byte(`{"cmd":"curl https://u:p@example.invalid"}`), denyGuard)
		if !errors.Is(err, guardErr) {
			t.Fatalf("got err %v, want %v", err, guardErr)
		}
	})
}
