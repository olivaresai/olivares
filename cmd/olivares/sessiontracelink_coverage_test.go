// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	oteltrace "go.opentelemetry.io/otel/trace"
)

func TestGatewayBearerTokenCoverage(t *testing.T) {
	tests := []struct {
		name    string
		auth    string
		xAPIKey string
		want    string
	}{
		{name: "standard bearer", auth: "Bearer tok-123", want: "tok-123"},
		{name: "lowercase bearer with spaces", auth: "bearer   tok-456  ", want: "tok-456"},
		{name: "uppercase bearer", auth: "BEARER tok-789", want: "tok-789"},
		{name: "bearer takes precedence over x-api-key", auth: "Bearer primary", xAPIKey: "secondary", want: "primary"},
		{name: "x-api-key fallback", xAPIKey: "  anth-key  ", want: "anth-key"},
		{name: "non-bearer auth falls back to x-api-key", auth: "Basic abc", xAPIKey: "fallback-key", want: "fallback-key"},
		{name: "short bearer prefix without token falls back", auth: "Bearer ", xAPIKey: "fallback-key", want: "fallback-key"},
		{name: "no headers", want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			if tc.auth != "" {
				req.Header.Set("Authorization", tc.auth)
			}
			if tc.xAPIKey != "" {
				req.Header.Set("x-api-key", tc.xAPIKey)
			}
			if got := gatewayBearerToken(req); got != tc.want {
				t.Fatalf("gatewayBearerToken() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLinkSessionTraceCoverage(t *testing.T) {
	validSC := oteltrace.NewSpanContext(oteltrace.SpanContextConfig{
		TraceID:    oteltrace.TraceID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16},
		SpanID:     oteltrace.SpanID{1, 2, 3, 4, 5, 6, 7, 8},
		TraceFlags: oteltrace.FlagsSampled,
		Remote:     true,
	})

	tests := []struct {
		name        string
		authHeader  string
		xAPIKey     string
		resolve     func(string) (oteltrace.SpanContext, string, bool)
		wantValidSC bool
		wantTraceID oteltrace.TraceID
		wantSpanID  oteltrace.SpanID
	}{
		{
			name:        "nil resolver leaves request untouched",
			authHeader:  "Bearer tok-1",
			resolve:     nil,
			wantValidSC: false,
		},
		{
			name: "missing token does not invoke resolver",
			resolve: func(string) (oteltrace.SpanContext, string, bool) {
				t.Error("resolve should not be called without a token")
				return validSC, "run-1", true
			},
			wantValidSC: false,
		},
		{
			name:       "unknown token leaves span context unset",
			authHeader: "Bearer unknown",
			resolve: func(tok string) (oteltrace.SpanContext, string, bool) {
				if tok != "unknown" {
					t.Errorf("unexpected token %q", tok)
				}
				return oteltrace.SpanContext{}, "", false
			},
			wantValidSC: false,
		},
		{
			name:       "known bearer token installs remote span context",
			authHeader: "Bearer live-tok",
			resolve: func(tok string) (oteltrace.SpanContext, string, bool) {
				if tok != "live-tok" {
					return oteltrace.SpanContext{}, "", false
				}
				return validSC, "run-42", true
			},
			wantValidSC: true,
			wantTraceID: validSC.TraceID(),
			wantSpanID:  validSC.SpanID(),
		},
		{
			name:    "known x-api-key token installs remote span context",
			xAPIKey: "api-key-live",
			resolve: func(tok string) (oteltrace.SpanContext, string, bool) {
				if tok != "api-key-live" {
					return oteltrace.SpanContext{}, "", false
				}
				return validSC, "run-99", true
			},
			wantValidSC: true,
			wantTraceID: validSC.TraceID(),
			wantSpanID:  validSC.SpanID(),
		},
		{
			name:       "invalid span context from resolver leaves context unchanged",
			authHeader: "Bearer invalid-sc",
			resolve: func(string) (oteltrace.SpanContext, string, bool) {
				return oteltrace.SpanContext{}, "run-0", true
			},
			wantValidSC: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var gotSC oteltrace.SpanContext
			called := false
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				gotSC = oteltrace.SpanContextFromContext(r.Context())
				w.WriteHeader(http.StatusNoContent)
			})

			req := httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			if tc.authHeader != "" {
				req.Header.Set("Authorization", tc.authHeader)
			}
			if tc.xAPIKey != "" {
				req.Header.Set("x-api-key", tc.xAPIKey)
			}
			rec := httptest.NewRecorder()
			linkSessionTrace(next, tc.resolve).ServeHTTP(rec, req)

			if !called {
				t.Fatal("next handler was not called")
			}
			if rec.Code != http.StatusNoContent {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusNoContent)
			}
			if gotSC.IsValid() != tc.wantValidSC {
				t.Fatalf("SpanContext.IsValid() = %v, want %v", gotSC.IsValid(), tc.wantValidSC)
			}
			if tc.wantValidSC {
				if gotSC.TraceID() != tc.wantTraceID || gotSC.SpanID() != tc.wantSpanID {
					t.Fatalf("SpanContext = (%s, %s), want (%s, %s)",
						gotSC.TraceID(), gotSC.SpanID(), tc.wantTraceID, tc.wantSpanID)
				}
			}
		})
	}
}
