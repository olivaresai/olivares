// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

func TestBootstrapHTTPErrorCoverage(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		body        string
		wantCode    int
		wantContain []string
	}{
		{
			name:     "403 step-up returns Auth with step-up guidance",
			status:   http.StatusForbidden,
			body:     `{"error":{"code":"forbidden","message":"step-up authentication required"}}`,
			wantCode: exitcode.Auth,
			wantContain: []string{
				"the engine requires a person signed in",
				"olivares login",
				"olivares auth login --token-file <file>",
			},
		},
		{
			name:        "403 without step-up delegates to httpErr",
			status:      http.StatusForbidden,
			body:        `{"error":{"code":"forbidden","message":"missing permission"}}`,
			wantCode:    exitcode.Auth,
			wantContain: []string{"missing permission"},
		},
		{
			name:        "404 returns NotFound",
			status:      http.StatusNotFound,
			body:        `{"error":{"code":"not_found","message":"token not found"}}`,
			wantCode:    exitcode.NotFound,
			wantContain: []string{"token not found"},
		},
		{
			name:        "409 returns Conflict",
			status:      http.StatusConflict,
			body:        `{"error":{"code":"conflict","message":"already exists"}}`,
			wantCode:    exitcode.Conflict,
			wantContain: []string{"already exists"},
		},
		{
			name:        "500 returns Server",
			status:      http.StatusInternalServerError,
			body:        `internal error`,
			wantCode:    exitcode.Server,
			wantContain: []string{"internal error"},
		},
		{
			name:        "400 returns generic Err",
			status:      http.StatusBadRequest,
			body:        `bad request`,
			wantCode:    exitcode.Err,
			wantContain: []string{"bad request"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := bootstrapHTTPError(tc.status, []byte(tc.body))
			if err == nil {
				t.Fatal("expected non-nil error")
			}
			if gotCode := exitcode.From(err); gotCode != tc.wantCode {
				t.Errorf("exitcode.From(err) = %d, want %d (err=%v)", gotCode, tc.wantCode, err)
			}
			for _, sub := range tc.wantContain {
				if !strings.Contains(err.Error(), sub) {
					t.Errorf("err = %q, want substring %q", err.Error(), sub)
				}
			}
		})
	}
}

func TestTrimAPIErrorBodyCoverage(t *testing.T) {
	exact400 := strings.Repeat("a", 400)
	over400 := strings.Repeat("b", 450)

	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "empty", raw: "", want: ""},
		{name: "trims whitespace", raw: "  error body \n\t ", want: "error body"},
		{name: "exact 400 bytes unchanged", raw: exact400, want: exact400},
		{name: "over 400 bytes truncated with ellipsis", raw: over400, want: strings.Repeat("b", 400) + "…"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := trimAPIErrorBody([]byte(tc.raw)); got != tc.want {
				t.Fatalf("trimAPIErrorBody() len=%d, want len=%d", len(got), len(tc.want))
			}
		})
	}
}

func TestRedactCodedAndSafeErrorsCoverage(t *testing.T) {
	sentinel := errors.New("upstream failed with bearer tok_super_secret_value_12345")
	plainSentinel := errors.New("plain upstream failure")

	t.Run("nil error returns nil", func(t *testing.T) {
		if got := redactCoded(nil, "tok_super_secret_value_12345"); got != nil {
			t.Fatalf("redactCoded(nil) = %v, want nil", got)
		}
	})

	t.Run("preserves code and cause when secret not present", func(t *testing.T) {
		err := redactCoded(exitcode.New(exitcode.Auth, plainSentinel), "tok_super_secret_value_12345")
		if exitcode.From(err) != exitcode.Auth {
			t.Fatalf("exitcode = %d, want %d", exitcode.From(err), exitcode.Auth)
		}
		if !errors.Is(err, plainSentinel) {
			t.Fatal("expected errors.Is(err, plainSentinel) to be true")
		}
	})

	t.Run("scrubs secret while preserving exit code and Is/As identity", func(t *testing.T) {
		wrapped := exitcode.New(exitcode.Auth, sentinel)
		err := redactCoded(wrapped, "tok_super_secret_value_12345")
		if exitcode.From(err) != exitcode.Auth {
			t.Fatalf("exitcode = %d, want %d", exitcode.From(err), exitcode.Auth)
		}
		if strings.Contains(err.Error(), "tok_super_secret_value_12345") {
			t.Fatalf("redacted error still contains secret: %q", err.Error())
		}
		if !strings.Contains(err.Error(), "<redacted>") {
			t.Fatalf("redacted error missing <redacted>: %q", err.Error())
		}
		if !errors.Is(err, sentinel) {
			t.Fatal("expected errors.Is(err, sentinel) to be true")
		}
		var redacted *cliRedactedError
		if !errors.As(err, &redacted) {
			t.Fatal("expected errors.As(err, &cliRedactedError) to be true")
		}
	})

	t.Run("cliSafeError exposes message and Unwrap", func(t *testing.T) {
		safe := &cliSafeError{message: "safe text", cause: plainSentinel}
		if safe.Error() != "safe text" {
			t.Fatalf("Error() = %q, want %q", safe.Error(), "safe text")
		}
		if !errors.Is(safe, plainSentinel) {
			t.Fatal("expected errors.Is(safe, plainSentinel) to be true")
		}
	})
}

func TestRedactCodedServerCoverage(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		secret   string
		wantNil  bool
		wantCode int
	}{
		{
			name:    "nil error",
			err:     nil,
			wantNil: true,
		},
		{
			name:     "unclassified error promoted to Server and scrubbed",
			err:      errors.New("dial failed with secret_token_abcdef123456"),
			secret:   "secret_token_abcdef123456",
			wantCode: exitcode.Server,
		},
		{
			name:     "already classified Usage error is not overwritten",
			err:      exitcode.New(exitcode.Usage, errors.New("bad --pin-sha256")),
			wantCode: exitcode.Usage,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := redactCodedServer(tc.err, tc.secret)
			if tc.wantNil {
				if got != nil {
					t.Fatalf("got %v, want nil", got)
				}
				return
			}
			if got == nil {
				t.Fatal("expected non-nil error")
			}
			if code := exitcode.From(got); code != tc.wantCode {
				t.Errorf("exitcode = %d, want %d", code, tc.wantCode)
			}
			if tc.secret != "" && strings.Contains(got.Error(), tc.secret) {
				t.Errorf("error leaked secret: %q", got.Error())
			}
		})
	}
}

func TestDecodeBootstrapJSONCoverage(t *testing.T) {
	type payload struct {
		ID string `json:"id"`
	}

	tests := []struct {
		name        string
		surface     string
		raw         string
		wantID      string
		wantErrCode int
	}{
		{
			name:    "valid json",
			surface: "tokens",
			raw:     `{"id":"tok_123"}`,
			wantID:  "tok_123",
		},
		{
			name:        "invalid json returns Server exit code",
			surface:     "users",
			raw:         `{not-json`,
			wantErrCode: exitcode.Server,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out payload
			err := decodeBootstrapJSON(tc.surface, []byte(tc.raw), &out)
			if tc.wantErrCode != 0 {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				if exitcode.From(err) != tc.wantErrCode {
					t.Errorf("exitcode = %d, want %d", exitcode.From(err), tc.wantErrCode)
				}
				if !strings.Contains(err.Error(), "decode "+tc.surface+" response") {
					t.Errorf("err = %q, want surface %q", err.Error(), tc.surface)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if out.ID != tc.wantID {
				t.Errorf("out.ID = %q, want %q", out.ID, tc.wantID)
			}
		})
	}
}

func TestBootstrapPathIDCoverage(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "plain id", in: "tok_0123abcd", want: "tok_0123abcd"},
		{name: "escapes path traversal slashes", in: "../../system/orgs/t_x", want: "..%2F..%2Fsystem%2Forgs%2Ft_x"},
		{name: "escapes query separator", in: "id?admin=true", want: "id%3Fadmin=true"},
		{name: "escapes spaces", in: "id with space", want: "id%20with%20space"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := bootstrapPathID(tc.in); got != tc.want {
				t.Fatalf("bootstrapPathID(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
