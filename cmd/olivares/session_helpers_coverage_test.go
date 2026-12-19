// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	oteltrace "go.opentelemetry.io/otel/trace"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/sensitivity"
	"github.com/olivaresai/olivares/modules/sessions"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

type stubProviderSecretVault struct {
	lastTenant  model.TenantID
	lastLocator string
	value       []byte
	err         error
}

func (v *stubProviderSecretVault) Seal(context.Context, auth.Principal, model.TenantID, string, []byte) (string, error) {
	return "", nil
}

func (v *stubProviderSecretVault) Open(_ context.Context, tenant model.TenantID, locator string) ([]byte, error) {
	v.lastTenant = tenant
	v.lastLocator = locator
	return v.value, v.err
}

func (v *stubProviderSecretVault) Revoke(context.Context, auth.Principal, model.TenantID, string) error {
	return nil
}

func TestSessionLimitsAndStartsOptionsCoverage(t *testing.T) {
	t.Run("sessionLimitsOption applies env overrides and rejects invalid caps", func(t *testing.T) {
		cases := []struct {
			name      string
			env       map[string]string
			wantLogs  []string
			wantError bool
		}{
			{
				name:     "defaults when unset",
				env:      map[string]string{},
				wantLogs: []string{"max_per_user=0", "memory_max=" + defaultSessionMemoryMax, "tasks_max=" + defaultSessionTasksMax},
			},
			{
				name: "valid custom overrides trimmed",
				env: map[string]string{
					envSessionMaxPerUser: "4",
					envSessionMemoryMax:  " 4G ",
					envSessionTasksMax:   " 4096 ",
				},
				wantLogs: []string{"max_per_user=4", "memory_max=4G", "tasks_max=4096"},
			},
			{
				name:      "negative max per user logs error and keeps zero",
				env:       map[string]string{envSessionMaxPerUser: "-2"},
				wantLogs:  []string{"max_per_user=0", "a cap is zero or more"},
				wantError: true,
			},
			{
				name:      "non-numeric max per user logs error and keeps zero",
				env:       map[string]string{envSessionMaxPerUser: "many"},
				wantLogs:  []string{"max_per_user=0", "per-person session cap is not applied"},
				wantError: true,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var buf bytes.Buffer
				log := slog.New(slog.NewTextHandler(&buf, nil))
				opt := sessionLimitsOption(func(k string) string { return tc.env[k] }, log)
				if opt == nil {
					t.Fatal("sessionLimitsOption returned nil")
				}
				_ = sessions.New(opt)
				out := buf.String()
				for _, want := range tc.wantLogs {
					if !strings.Contains(out, want) {
						t.Errorf("logs = %q, missing %q", out, want)
					}
				}
				hasErr := strings.Contains(out, "level=ERROR")
				if hasErr != tc.wantError {
					t.Errorf("hasErrorLog = %v, want %v (logs: %q)", hasErr, tc.wantError, out)
				}
			})
		}

		// Nil logger must not panic.
		if opt := sessionLimitsOption(func(string) string { return "-1" }, nil); opt == nil {
			t.Fatal("sessionLimitsOption with nil logger returned nil")
		}
	})

	t.Run("sessionStartsOption handles valid and invalid widths", func(t *testing.T) {
		cases := []struct {
			name      string
			val       string
			wantError bool
		}{
			{name: "unset uses host default", val: "", wantError: false},
			{name: "positive width accepted", val: "8", wantError: false},
			{name: "zero width accepted", val: "0", wantError: false},
			{name: "negative width logs error", val: "-3", wantError: true},
			{name: "non-numeric width logs error", val: "abc", wantError: true},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var buf bytes.Buffer
				log := slog.New(slog.NewTextHandler(&buf, nil))
				opt := sessionStartsOption(func(k string) string {
					if k == envSessionStartsAtOnce {
						return tc.val
					}
					return ""
				}, log)
				if opt == nil {
					t.Fatal("sessionStartsOption returned nil")
				}
				_ = sessions.New(opt)
				hasErr := strings.Contains(buf.String(), "level=ERROR")
				if hasErr != tc.wantError {
					t.Errorf("hasErrorLog = %v, want %v (logs: %q)", hasErr, tc.wantError, buf.String())
				}
			})
		}

		if opt := sessionStartsOption(func(string) string { return "-1" }, nil); opt == nil {
			t.Fatal("sessionStartsOption with nil logger returned nil")
		}
	})
}

func TestSecurityWorkspaceClassifierCoverage(t *testing.T) {
	var c securityWorkspaceClassifier

	hits, err := c.Classify("plain non-sensitive workspace text")
	if err != nil {
		t.Fatalf("Classify benign text error: %v", err)
	}
	if len(hits) != 0 {
		t.Errorf("Classify benign text = %+v, want empty", hits)
	}

	hits, err = c.Classify("Contact alice at a@b.example and bob at c@d.example.")
	if err != nil {
		t.Fatalf("Classify email text error: %v", err)
	}
	if len(hits) != 1 {
		t.Fatalf("len(hits) = %d, want 1 (%+v)", len(hits), hits)
	}
	if hits[0].Class != sensitivity.PIIContact || hits[0].Rule != "email" || hits[0].Count != 2 || hits[0].Severity != string(sdkmodel.SeverityMedium) {
		t.Errorf("hit = %+v, want email PIIContact count=2 medium", hits[0])
	}
}

func TestNewSessionCredentialDepsCoverage(t *testing.T) {
	tenant := model.TenantID("tenant-cred")

	t.Run("nil vault fails closed", func(t *testing.T) {
		deps := newSessionCredentialDeps("/var/lib/olivares", nil)
		if deps.DataDir != "/var/lib/olivares" {
			t.Errorf("DataDir = %q, want /var/lib/olivares", deps.DataDir)
		}
		if _, err := deps.Open(context.Background(), tenant, "github"); err == nil || !strings.Contains(err.Error(), "no sealed vault") {
			t.Errorf("Open with nil vault = %v, want no sealed vault error", err)
		}
	})

	t.Run("rejects traversal and empty credential names", func(t *testing.T) {
		vault := &stubProviderSecretVault{value: []byte("secret")}
		deps := newSessionCredentialDeps("/data", vault)
		for _, bad := range []string{"", ".", "..", "a/b", `a\b`, "../env/foo"} {
			if _, err := deps.Open(context.Background(), tenant, bad); err == nil {
				t.Errorf("Open(%q) = nil error, want error", bad)
			}
		}
		if vault.lastLocator != "" {
			t.Errorf("vault should not have been called for invalid names, got locator %q", vault.lastLocator)
		}
	})

	t.Run("prefixes valid credential name with credential namespace", func(t *testing.T) {
		vault := &stubProviderSecretVault{value: []byte(`{"k":"v"}`)}
		deps := newSessionCredentialDeps("/data", vault)
		got, err := deps.Open(context.Background(), tenant, "registry-auth")
		if err != nil {
			t.Fatalf("Open error: %v", err)
		}
		if string(got) != `{"k":"v"}` {
			t.Errorf("got = %q, want {\"k\":\"v\"}", got)
		}
		if vault.lastTenant != tenant || vault.lastLocator != credentialSecretPrefix+"registry-auth" {
			t.Errorf("vault called with (%q, %q), want (%q, %q)", vault.lastTenant, vault.lastLocator, tenant, credentialSecretPrefix+"registry-auth")
		}
	})

	t.Run("propagates vault error", func(t *testing.T) {
		wantErr := errors.New("vault sealed")
		vault := &stubProviderSecretVault{err: wantErr}
		deps := newSessionCredentialDeps("/data", vault)
		if _, err := deps.Open(context.Background(), tenant, "ssh"); !errors.Is(err, wantErr) {
			t.Errorf("Open error = %v, want %v", err, wantErr)
		}
	})
}

func TestGatewayBearerTokenAndLinkSessionTraceCoverage(t *testing.T) {
	t.Run("gatewayBearerToken extracts bearer or x-api-key", func(t *testing.T) {
		cases := []struct {
			name   string
			authz  string
			apiKey string
			want   string
		}{
			{name: "standard bearer", authz: "Bearer tok-123", want: "tok-123"},
			{name: "case-insensitive bearer with spaces", authz: "bearer   tok-456  ", want: "tok-456"},
			{name: "x-api-key fallback", apiKey: "  ant-key  ", want: "ant-key"},
			{name: "bearer takes precedence over x-api-key", authz: "Bearer primary", apiKey: "secondary", want: "primary"},
			{name: "non-bearer auth falls back to x-api-key", authz: "Basic dXNlcjpwYXNz", apiKey: "fallback", want: "fallback"},
			{name: "no headers returns empty", want: ""},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
				if tc.authz != "" {
					req.Header.Set("Authorization", tc.authz)
				}
				if tc.apiKey != "" {
					req.Header.Set("x-api-key", tc.apiKey)
				}
				if got := gatewayBearerToken(req); got != tc.want {
					t.Errorf("gatewayBearerToken = %q, want %q", got, tc.want)
				}
			})
		}
	})

	t.Run("linkSessionTrace installs span context when resolved and stays transparent otherwise", func(t *testing.T) {
		validSC := oteltrace.NewSpanContext(oteltrace.SpanContextConfig{
			TraceID:    oteltrace.TraceID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16},
			SpanID:     oteltrace.SpanID{1, 2, 3, 4, 5, 6, 7, 8},
			TraceFlags: oteltrace.FlagsSampled,
		})

		var gotSC oteltrace.SpanContext
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotSC = oteltrace.SpanContextFromContext(r.Context())
			w.WriteHeader(http.StatusOK)
		})

		// Nil resolve leaves request untouched.
		gotSC = oteltrace.SpanContext{}
		req := httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		req.Header.Set("Authorization", "Bearer live-token")
		linkSessionTrace(next, nil).ServeHTTP(httptest.NewRecorder(), req)
		if gotSC.IsValid() {
			t.Errorf("nil resolve should not install span context, got %v", gotSC)
		}

		// Resolved token installs remote span context.
		resolve := func(tok string) (oteltrace.SpanContext, string, bool) {
			if tok == "live-token" {
				return validSC, "run-99", true
			}
			return oteltrace.SpanContext{}, "", false
		}
		gotSC = oteltrace.SpanContext{}
		linkSessionTrace(next, resolve).ServeHTTP(httptest.NewRecorder(), req)
		if !gotSC.IsValid() || gotSC.TraceID() != validSC.TraceID() || gotSC.SpanID() != validSC.SpanID() {
			t.Errorf("resolved span context = %v, want %v", gotSC, validSC)
		}

		// Unknown token leaves request untouched.
		gotSC = oteltrace.SpanContext{}
		unknownReq := httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		unknownReq.Header.Set("x-api-key", "other-token")
		linkSessionTrace(next, resolve).ServeHTTP(httptest.NewRecorder(), unknownReq)
		if gotSC.IsValid() {
			t.Errorf("unknown token should not install span context, got %v", gotSC)
		}
	})
}
