// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package trace

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSettingsValidateTable(t *testing.T) {
	validBase := DefaultSettings()

	cases := []struct {
		name    string
		mutate  func(*Settings)
		wantErr string
	}{
		{name: "default disabled settings valid", mutate: func(*Settings) {}},
		{name: "https endpoint enabled", mutate: func(s *Settings) { s.Enabled = true; s.Endpoint = "https://otel.example.com:4318" }},
		{name: "bare host:port enabled", mutate: func(s *Settings) { s.Enabled = true; s.Endpoint = "otel.example.com:4317" }},
		{name: "http endpoint allowed with insecure", mutate: func(s *Settings) {
			s.Enabled = true
			s.Endpoint = "http://collector.internal:4318"
			s.Insecure = true
			s.Protocol = ProtocolHTTP
		}},
		{name: "unknown protocol rejected", mutate: func(s *Settings) { s.Protocol = Protocol("udp") }, wantErr: "grpc or http/protobuf"},
		{name: "NaN sample ratio rejected", mutate: func(s *Settings) { s.SampleRatio = math.NaN() }, wantErr: "between 0 and 1"},
		{name: "Inf sample ratio rejected", mutate: func(s *Settings) { s.SampleRatio = math.Inf(1) }, wantErr: "between 0 and 1"},
		{name: "negative sample ratio rejected", mutate: func(s *Settings) { s.SampleRatio = -0.1 }, wantErr: "between 0 and 1"},
		{name: "sample ratio above 1 rejected", mutate: func(s *Settings) { s.SampleRatio = 1.5 }, wantErr: "between 0 and 1"},
		{name: "blank service name rejected", mutate: func(s *Settings) { s.ServiceName = "   " }, wantErr: "1 to 256"},
		{name: "service name over 256 rejected", mutate: func(s *Settings) { s.ServiceName = strings.Repeat("a", 257) }, wantErr: "1 to 256"},
		{name: "service name with newline rejected", mutate: func(s *Settings) { s.ServiceName = "svc\nname" }, wantErr: "1 to 256"},
		{name: "enabled without endpoint rejected", mutate: func(s *Settings) { s.Enabled = true; s.Endpoint = "" }, wantErr: "enter the collector endpoint"},
		{name: "endpoint with leading space rejected", mutate: func(s *Settings) { s.Endpoint = " https://otel.example.com" }, wantErr: "invalid collector endpoint"},
		{name: "endpoint with newline rejected", mutate: func(s *Settings) { s.Endpoint = "https://otel.example.com\n" }, wantErr: "invalid collector endpoint"},
		{name: "endpoint over 4096 rejected", mutate: func(s *Settings) { s.Endpoint = "https://example.com/" + strings.Repeat("a", 4096) }, wantErr: "invalid collector endpoint"},
		{name: "non-http scheme rejected", mutate: func(s *Settings) { s.Endpoint = "ftp://otel.example.com" }, wantErr: "HTTP(S) URL"},
		{name: "credentials in endpoint rejected", mutate: func(s *Settings) { s.Endpoint = "https://user:pass@otel.example.com" }, wantErr: "must not contain credentials"},
		{name: "query in endpoint rejected", mutate: func(s *Settings) { s.Endpoint = "https://otel.example.com?k=v" }, wantErr: "must not contain credentials"},
		{name: "fragment in endpoint rejected", mutate: func(s *Settings) { s.Endpoint = "https://otel.example.com#frag" }, wantErr: "must not contain credentials"},
		{name: "http without insecure rejected", mutate: func(s *Settings) { s.Endpoint = "http://otel.example.com" }, wantErr: "enable plaintext only"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := validBase
			tc.mutate(&s)
			err := s.Validate()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate() unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("Validate() = nil, want error containing %q", tc.wantErr)
			}
			var se SettingsError
			if !errors.As(err, &se) {
				t.Fatalf("Validate() error type = %T, want SettingsError", err)
			}
			if se.Error() != se.ClientMessage() || !strings.Contains(se.ClientMessage(), tc.wantErr) {
				t.Errorf("SettingsError = %q / %q, want substring %q", se.Error(), se.ClientMessage(), tc.wantErr)
			}
		})
	}
}

func TestVisibleSettingsRedactsSensitiveEndpoints(t *testing.T) {
	cases := []struct {
		name     string
		endpoint string
		want     string
	}{
		{name: "clean endpoint preserved", endpoint: "https://otel.example.com:4318", want: "https://otel.example.com:4318"},
		{name: "userinfo redacted", endpoint: "https://user:secret@otel.example.com", want: "<redacted>"},
		{name: "query redacted", endpoint: "https://otel.example.com?token=abc", want: "<redacted>"},
		{name: "fragment redacted", endpoint: "https://otel.example.com#secret", want: "<redacted>"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := VisibleSettings(Config{Endpoint: tc.endpoint, Protocol: ProtocolHTTP, SampleRatio: 0.5, ServiceName: "svc"})
			if got.Endpoint != tc.want {
				t.Errorf("VisibleSettings(%q).Endpoint = %q, want %q", tc.endpoint, got.Endpoint, tc.want)
			}
		})
	}
}

func TestConfigHelpersAndFromEnvParsing(t *testing.T) {
	t.Run("truthy and semconvOptIn and firstNonEmpty", func(t *testing.T) {
		for _, v := range []string{"1", "true", "TRUE", " yes ", "On"} {
			if !truthy(v) {
				t.Errorf("truthy(%q) = false, want true", v)
			}
		}
		for _, v := range []string{"", "0", "false", "no", "off", "maybe"} {
			if truthy(v) {
				t.Errorf("truthy(%q) = true, want false", v)
			}
		}
		if !semconvOptIn("http, gen_ai_latest_experimental , database", optInGenAILatest) {
			t.Error("semconvOptIn did not match whole token")
		}
		if semconvOptIn("gen_ai_latest_experimental_extra", optInGenAILatest) {
			t.Error("semconvOptIn matched substring")
		}
		if got := firstNonEmpty("", "   ", "chosen", "later"); got != "chosen" {
			t.Errorf("firstNonEmpty = %q, want chosen", got)
		}
		if got := firstNonEmpty("", "   "); got != "" {
			t.Errorf("firstNonEmpty all blank = %q, want empty", got)
		}
	})

	t.Run("FromEnv reads OLIVARES_OTEL overrides and ignores out-of-range sample ratio", func(t *testing.T) {
		t.Setenv("OLIVARES_OTEL_ENDPOINT", "https://otel.example.com:4318")
		t.Setenv("OLIVARES_OTEL_PROTOCOL", "http")
		t.Setenv("OLIVARES_OTEL_INSECURE", "yes")
		t.Setenv("OLIVARES_OTEL_SAMPLE_RATIO", "2.5") // invalid -> stays 1.0
		t.Setenv("OLIVARES_OTEL_SERVICE_NAME", "custom-engine")
		t.Setenv("OLIVARES_OTEL_GENAI_COMPAT", "1")
		t.Setenv("OTEL_SEMCONV_STABILITY_OPT_IN", optInGenAILatest)

		cfg := FromEnv("1.0.3")
		if !cfg.Enabled || cfg.Endpoint != "https://otel.example.com:4318" {
			t.Errorf("Enabled/Endpoint = (%v, %q)", cfg.Enabled, cfg.Endpoint)
		}
		if cfg.Protocol != ProtocolHTTP || !cfg.Insecure || !cfg.GenAICompat || !cfg.GenAILatest {
			t.Errorf("unexpected flags: %+v", cfg)
		}
		if cfg.SampleRatio != 1.0 {
			t.Errorf("SampleRatio = %v, want default 1.0 for out-of-range input", cfg.SampleRatio)
		}
		if cfg.ServiceName != "custom-engine" || cfg.ServiceVersion != "1.0.3" {
			t.Errorf("ServiceName/Version = (%q, %q)", cfg.ServiceName, cfg.ServiceVersion)
		}
	})

	t.Run("Settings.Resolve reports active env overrides", func(t *testing.T) {
		t.Setenv("OLIVARES_OTEL_SERVICE_NAME", "env-svc")
		t.Setenv("OLIVARES_OTEL_SAMPLE_RATIO", "0.25")
		s := DefaultSettings()
		s.ServiceName = "saved-svc"
		cfg, overrides := s.Resolve("1.0.3")
		if cfg.ServiceName != "env-svc" || cfg.SampleRatio != 0.25 {
			t.Errorf("Resolve = (%q, %v), want (env-svc, 0.25)", cfg.ServiceName, cfg.SampleRatio)
		}
		if len(overrides) < 2 {
			t.Errorf("overrides = %v, want at least 2 entries", overrides)
		}
	})
}

func TestContextFromEnrichAuditMetaAndNoOpMiddleware(t *testing.T) {
	t.Run("ContextFrom and EnrichAuditMeta with no span context", func(t *testing.T) {
		if tid, sid, ok := ContextFrom(context.Background()); ok || tid != "" || sid != "" {
			t.Fatalf("ContextFrom(bg) = (%q, %q, %v), want empty/false", tid, sid, ok)
		}
		orig := map[string]any{"actor": "alice"}
		out := EnrichAuditMeta(context.Background(), orig)
		if len(out) != 1 || out["actor"] != "alice" {
			t.Errorf("EnrichAuditMeta(bg) = %v, want unchanged", out)
		}
	})

	t.Run("HTTPMiddleware extracts W3C traceparent in no-op mode without mutating headers or caller meta", func(t *testing.T) {
		p, err := New(context.Background(), Config{Enabled: false})
		if err != nil {
			t.Fatalf("New no-op provider: %v", err)
		}
		if p.Enabled() {
			t.Fatal("no-op provider reported Enabled() == true")
		}

		const (
			wantTraceID = "4bf92f3577b34da6a3ce929d0e0e4736"
			wantSpanID  = "00f067aa0ba902b7"
			traceState  = "vendor=opaque"
		)
		var gotTraceID, gotSpanID string
		var gotOK bool
		callerMeta := map[string]any{"action": "read"}
		var enriched map[string]any

		h := p.HTTPMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotTraceID, gotSpanID, gotOK = ContextFrom(r.Context())
			enriched = EnrichAuditMeta(r.Context(), callerMeta)
			if r.Header.Get("Tracestate") != traceState {
				t.Errorf("Tracestate mutated to %q", r.Header.Get("Tracestate"))
			}
			w.WriteHeader(http.StatusNoContent)
		}))

		req := httptest.NewRequest(http.MethodGet, "/v1/health", nil)
		req.Header.Set("Traceparent", "00-"+wantTraceID+"-"+wantSpanID+"-01")
		req.Header.Set("Tracestate", traceState)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204", rec.Code)
		}
		if !gotOK || gotTraceID != wantTraceID || gotSpanID != wantSpanID {
			t.Fatalf("ContextFrom = (%q, %q, %v), want (%q, %q, true)", gotTraceID, gotSpanID, gotOK, wantTraceID, wantSpanID)
		}
		if enriched[MetaTraceID] != wantTraceID || enriched[MetaSpanID] != wantSpanID || enriched["action"] != "read" {
			t.Errorf("enriched = %v, want trace_id/span_id + action", enriched)
		}
		if _, leaked := callerMeta[MetaTraceID]; leaked {
			t.Error("EnrichAuditMeta mutated callerMeta map")
		}
	})
}
