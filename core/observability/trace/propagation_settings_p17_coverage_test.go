// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package trace

import (
	"context"
	"math"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/baggage"
	"go.opentelemetry.io/otel/propagation"
)

func TestParseProviderBaggageP17(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		raw        string
		wantCount  int
		wantReject string
	}{
		{name: "empty", raw: "   ", wantCount: 0, wantReject: ""},
		{name: "over limit", raw: strings.Repeat(" ", maxProviderBaggageConfig+1), wantReject: "over_limit"},
		{name: "not an array", raw: `{"origin":"https://api.example.invalid"}`, wantReject: "invalid_json"},
		{name: "unknown field", raw: `[{"origin":"https://api.example.invalid","key":"k","values":["v"],"extra":1}]`, wantReject: "invalid_json"},
		{name: "trailing document", raw: `[] []`, wantReject: "invalid_json"},
		{name: "malformed json", raw: `[{"origin":`, wantReject: "invalid_json"},
		{name: "valid array", raw: `[{"origin":"https://api.example.invalid","key":"env","values":["prod","stage"]}]`, wantCount: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rules, reject := parseProviderBaggage(tc.raw)
			if reject != tc.wantReject {
				t.Fatalf("parseProviderBaggage() reject = %q, want %q", reject, tc.wantReject)
			}
			if len(rules) != tc.wantCount {
				t.Fatalf("parseProviderBaggage() len = %d, want %d", len(rules), tc.wantCount)
			}
		})
	}
}

func TestCompileProviderBaggageP17(t *testing.T) {
	t.Parallel()

	tooManyRules := make([]ProviderBaggageRule, maxProviderBaggageRules+1)
	for i := range tooManyRules {
		tooManyRules[i] = ProviderBaggageRule{Origin: "https://api.example.invalid", Key: "k", Values: []string{"v"}}
	}
	tooManyValues := make([]string, maxProviderBaggageValues+1)
	for i := range tooManyValues {
		tooManyValues[i] = "v"
	}

	cases := []struct {
		name       string
		rules      []ProviderBaggageRule
		parseRej   string
		wantState  baggagePolicyState
		wantReason string
	}{
		{name: "parse rejection propagates", parseRej: "invalid_json", wantState: baggagePolicyInvalid, wantReason: "invalid_json"},
		{name: "empty rules default deny", rules: nil, wantState: baggagePolicyDefaultDeny},
		{name: "too many rules", rules: tooManyRules, wantState: baggagePolicyInvalid, wantReason: "over_limit"},
		{name: "key exceeds token limit", rules: []ProviderBaggageRule{{Origin: "https://api.example.invalid", Key: strings.Repeat("k", maxProviderBaggageToken+1), Values: []string{"v"}}}, wantState: baggagePolicyInvalid, wantReason: "over_limit"},
		{name: "too many values", rules: []ProviderBaggageRule{{Origin: "https://api.example.invalid", Key: "env", Values: tooManyValues}}, wantState: baggagePolicyInvalid, wantReason: "over_limit"},
		{name: "value exceeds token limit", rules: []ProviderBaggageRule{{Origin: "https://api.example.invalid", Key: "env", Values: []string{strings.Repeat("v", maxProviderBaggageToken+1)}}}, wantState: baggagePolicyInvalid, wantReason: "over_limit"},
		{name: "empty key rejected", rules: []ProviderBaggageRule{{Origin: "https://api.example.invalid", Key: "", Values: []string{"v"}}}, wantState: baggagePolicyInvalid, wantReason: "invalid_rule"},
		{name: "wildcard key rejected", rules: []ProviderBaggageRule{{Origin: "https://api.example.invalid", Key: "env*", Values: []string{"v"}}}, wantState: baggagePolicyInvalid, wantReason: "invalid_rule"},
		{name: "empty values rejected", rules: []ProviderBaggageRule{{Origin: "https://api.example.invalid", Key: "env", Values: nil}}, wantState: baggagePolicyInvalid, wantReason: "invalid_rule"},
		{name: "origin with path rejected", rules: []ProviderBaggageRule{{Origin: "https://api.example.invalid/v1", Key: "env", Values: []string{"prod"}}}, wantState: baggagePolicyInvalid, wantReason: "invalid_rule"},
		{name: "origin with query rejected", rules: []ProviderBaggageRule{{Origin: "https://api.example.invalid?a=1", Key: "env", Values: []string{"prod"}}}, wantState: baggagePolicyInvalid, wantReason: "invalid_rule"},
		{name: "invalid control value rejected", rules: []ProviderBaggageRule{{Origin: "https://api.example.invalid", Key: "env", Values: []string{"prod value"}}}, wantState: baggagePolicyInvalid, wantReason: "invalid_rule"},
		{
			name: "duplicate origin and key rejected",
			rules: []ProviderBaggageRule{
				{Origin: "https://API.EXAMPLE.INVALID:443/", Key: "env", Values: []string{"prod"}},
				{Origin: "https://api.example.invalid", Key: "env", Values: []string{"stage"}},
			},
			wantState:  baggagePolicyInvalid,
			wantReason: "duplicate_rule",
		},
		{
			name: "valid multi-origin policy",
			rules: []ProviderBaggageRule{
				{Origin: "https://api.example.invalid", Key: "env", Values: []string{"prod", "stage"}},
				{Origin: "http://collector.example.invalid:8080/", Key: "tier", Values: []string{"a_1-2.3"}},
			},
			wantState: baggagePolicyValid,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pol := compileProviderBaggage(tc.rules, tc.parseRej)
			if pol.state != tc.wantState || pol.reason != tc.wantReason {
				t.Fatalf("compileProviderBaggage() = (state=%v, reason=%q), want (state=%v, reason=%q)", pol.state, pol.reason, tc.wantState, tc.wantReason)
			}
		})
	}
}

func TestProviderOriginAndControlValueP17(t *testing.T) {
	t.Parallel()

	originCases := []struct {
		name   string
		raw    string
		want   string
		wantOK bool
	}{
		{name: "https default port", raw: "HTTPS://API.EXAMPLE.INVALID", want: "https://api.example.invalid:443", wantOK: true},
		{name: "http default port", raw: "http://example.invalid", want: "http://example.invalid:80", wantOK: true},
		{name: "explicit port", raw: "https://api.example.invalid:8443", want: "https://api.example.invalid:8443", wantOK: true},
		{name: "ipv6 host", raw: "https://[::1]:443", want: "https://[::1]:443", wantOK: true},
		{name: "non-http scheme rejected", raw: "ftp://example.invalid", wantOK: false},
		{name: "userinfo rejected", raw: "https://user:pass@example.invalid", wantOK: false},
		{name: "opaque url rejected", raw: "https:opaque", wantOK: false},
		{name: "empty host rejected", raw: "https://", wantOK: false},
		{name: "wildcard host rejected", raw: "https://*.example.invalid", wantOK: false},
		{name: "port out of range rejected", raw: "https://example.invalid:70000", wantOK: false},
		{name: "trailing colon rejected", raw: "https://example.invalid:", wantOK: false},
	}

	if got, ok := providerOrigin(nil); ok || got != "" {
		t.Fatalf("providerOrigin(nil) = (%q, %v), want (\"\", false)", got, ok)
	}
	for _, tc := range originCases {
		t.Run("origin_"+tc.name, func(t *testing.T) {
			t.Parallel()
			u, err := url.Parse(tc.raw)
			if err != nil {
				t.Fatalf("url.Parse(%q): %v", tc.raw, err)
			}
			got, ok := providerOrigin(u)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("providerOrigin(%q) = (%q, %v), want (%q, %v)", tc.raw, got, ok, tc.want, tc.wantOK)
			}
		})
	}

	valCases := []struct {
		val  string
		want bool
	}{
		{val: "prod_1-2.3", want: true},
		{val: "Alpha9", want: true},
		{val: "", want: false},
		{val: "has space", want: false},
		{val: "semi;colon", want: false},
		{val: "slash/val", want: false},
	}
	for _, tc := range valCases {
		t.Run("val_"+tc.val, func(t *testing.T) {
			t.Parallel()
			if got := providerControlValue(tc.val); got != tc.want {
				t.Fatalf("providerControlValue(%q) = %v, want %v", tc.val, got, tc.want)
			}
		})
	}
}

func TestProviderBaggageFilterAndProviderRequestP17(t *testing.T) {
	t.Parallel()

	pol := compileProviderBaggage([]ProviderBaggageRule{
		{Origin: "https://api.example.invalid", Key: "env", Values: []string{"prod"}},
	}, "")
	p := &Provider{
		baggagePolicy: pol,
		propagator:    propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}),
	}

	mAllowed, err := baggage.NewMember("env", "prod")
	if err != nil {
		t.Fatalf("NewMember allowed: %v", err)
	}
	mDeniedVal, err := baggage.NewMember("env2", "secret")
	if err != nil {
		t.Fatalf("NewMember denied: %v", err)
	}
	bag, err := baggage.New(mAllowed, mDeniedVal)
	if err != nil {
		t.Fatalf("baggage.New: %v", err)
	}
	ctx := baggage.ContextWithBaggage(context.Background(), bag)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.example.invalid/v1/messages", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Baggage", "stale=1")
	req.Header.Set("Traceparent", "00-11111111111111111111111111111111-2222222222222222-01")
	req.Header.Set("Tracestate", "vendor=old")
	req.Header.Set("X-Keep", "yes")

	out := p.providerRequest(ctx, req)
	if out.Header.Get("X-Keep") != "yes" {
		t.Fatalf("X-Keep header lost: %q", out.Header.Get("X-Keep"))
	}
	if out.Header.Get("Traceparent") != "" || out.Header.Get("Tracestate") != "" {
		t.Fatalf("expected stale trace headers stripped, got traceparent=%q tracestate=%q", out.Header.Get("Traceparent"), out.Header.Get("Tracestate"))
	}
	gotBag := out.Header.Get("Baggage")
	if !strings.Contains(gotBag, "env=prod") || strings.Contains(gotBag, "secret") || strings.Contains(gotBag, "stale") {
		t.Fatalf("unexpected injected Baggage header: %q", gotBag)
	}

	// Non-matching origin strips all baggage.
	otherReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://other.example.invalid/", nil)
	otherReq.Header = nil
	otherOut := p.providerRequest(ctx, otherReq)
	if otherOut.Header.Get("Baggage") != "" {
		t.Fatalf("expected empty Baggage for non-matching origin, got %q", otherOut.Header.Get("Baggage"))
	}
}

func TestSettingsValidateP17(t *testing.T) {
	t.Parallel()

	if err := DefaultSettings().Validate(); err != nil {
		t.Fatalf("DefaultSettings().Validate() = %v, want nil", err)
	}

	se := SettingsError("fixed message")
	if se.Error() != "fixed message" || se.ClientMessage() != "fixed message" {
		t.Fatalf("SettingsError methods = (%q, %q)", se.Error(), se.ClientMessage())
	}

	cases := []struct {
		name    string
		mutate  func(*Settings)
		wantSub string
	}{
		{name: "valid https enabled", mutate: func(s *Settings) { s.Enabled = true; s.Endpoint = "https://otel.example.invalid:4317" }},
		{name: "valid host-only enabled", mutate: func(s *Settings) { s.Enabled = true; s.Endpoint = "otel.example.invalid:4317" }},
		{name: "valid http with insecure", mutate: func(s *Settings) {
			s.Enabled = true
			s.Protocol = ProtocolHTTP
			s.Endpoint = "http://otel.example.invalid:4318"
			s.Insecure = true
		}},
		{name: "invalid protocol", mutate: func(s *Settings) { s.Protocol = "udp" }, wantSub: "choose grpc or http/protobuf"},
		{name: "negative sample ratio", mutate: func(s *Settings) { s.SampleRatio = -0.1 }, wantSub: "sample ratio"},
		{name: "ratio above 1", mutate: func(s *Settings) { s.SampleRatio = 1.5 }, wantSub: "sample ratio"},
		{name: "NaN sample ratio", mutate: func(s *Settings) { s.SampleRatio = math.NaN() }, wantSub: "sample ratio"},
		{name: "Inf sample ratio", mutate: func(s *Settings) { s.SampleRatio = math.Inf(1) }, wantSub: "sample ratio"},
		{name: "empty service name", mutate: func(s *Settings) { s.ServiceName = "   " }, wantSub: "service name"},
		{name: "newline in service name", mutate: func(s *Settings) { s.ServiceName = "svc\nname" }, wantSub: "service name"},
		{name: "service name over 256", mutate: func(s *Settings) { s.ServiceName = strings.Repeat("a", 257) }, wantSub: "service name"},
		{name: "enabled without endpoint", mutate: func(s *Settings) { s.Enabled = true; s.Endpoint = "" }, wantSub: "enter the collector endpoint"},
		{name: "padded endpoint", mutate: func(s *Settings) { s.Endpoint = " https://otel.example.invalid " }, wantSub: "invalid collector endpoint"},
		{name: "oversized endpoint", mutate: func(s *Settings) { s.Endpoint = "https://otel.example.invalid/" + strings.Repeat("a", 4096) }, wantSub: "invalid collector endpoint"},
		{name: "non-http scheme", mutate: func(s *Settings) { s.Endpoint = "ftp://otel.example.invalid" }, wantSub: "HTTP(S) URL"},
		{name: "endpoint with credentials", mutate: func(s *Settings) { s.Endpoint = "https://u:p@otel.example.invalid" }, wantSub: "credentials"},
		{name: "endpoint with query", mutate: func(s *Settings) { s.Endpoint = "https://otel.example.invalid?k=v" }, wantSub: "query"},
		{name: "endpoint with fragment", mutate: func(s *Settings) { s.Endpoint = "https://otel.example.invalid#frag" }, wantSub: "fragment"},
		{name: "http without insecure", mutate: func(s *Settings) { s.Endpoint = "http://otel.example.invalid:4318"; s.Insecure = false }, wantSub: "enable plaintext"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := DefaultSettings()
			tc.mutate(&s)
			err := s.Validate()
			if tc.wantSub == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("Validate() err = %v, want substring %q", err, tc.wantSub)
			}
		})
	}
}

func TestVisibleSettingsRedactionP17(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		endpoint string
		want     string
	}{
		{name: "clean endpoint preserved", endpoint: "https://otel.example.invalid:4317", want: "https://otel.example.invalid:4317"},
		{name: "userinfo redacted", endpoint: "https://user:pass@otel.example.invalid:4317", want: "<redacted>"},
		{name: "query redacted", endpoint: "https://otel.example.invalid:4317?token=abc", want: "<redacted>"},
		{name: "fragment redacted", endpoint: "https://otel.example.invalid:4317#secret", want: "<redacted>"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := Config{
				Enabled:     true,
				Endpoint:    tc.endpoint,
				Protocol:    ProtocolHTTP,
				Insecure:    true,
				SampleRatio: 0.5,
				ServiceName: "custom-svc",
				GenAICompat: true,
			}
			got := VisibleSettings(cfg)
			if got.Endpoint != tc.want {
				t.Fatalf("VisibleSettings().Endpoint = %q, want %q", got.Endpoint, tc.want)
			}
			if !got.Enabled || got.Protocol != ProtocolHTTP || !got.Insecure || got.SampleRatio != 0.5 || got.ServiceName != "custom-svc" || !got.GenAICompat {
				t.Fatalf("VisibleSettings() altered non-endpoint fields: %+v", got)
			}
		})
	}
}
