// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package trace

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	oteltrace "go.opentelemetry.io/otel/trace"
)

func TestConfigHelpersP24(t *testing.T) {
	t.Parallel()

	if got := firstNonEmpty("", "   ", "\t", "first", "second"); got != "first" {
		t.Fatalf("firstNonEmpty() = %q, want %q", got, "first")
	}
	if got := firstNonEmpty("", "  "); got != "" {
		t.Fatalf("firstNonEmpty(blanks) = %q, want empty", got)
	}

	truthyCases := []struct {
		in   string
		want bool
	}{
		{"1", true},
		{"true", true},
		{"TRUE", true},
		{" yes ", true},
		{"On", true},
		{"0", false},
		{"false", false},
		{"no", false},
		{"off", false},
		{"", false},
	}
	for _, tc := range truthyCases {
		if got := truthy(tc.in); got != tc.want {
			t.Fatalf("truthy(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}

	optInCases := []struct {
		list  string
		token string
		want  bool
	}{
		{"", optInGenAILatest, false},
		{"gen_ai_latest_experimental", optInGenAILatest, true},
		{"http, gen_ai_latest_experimental , database", optInGenAILatest, true},
		{"gen_ai_latest_experimental_extra", optInGenAILatest, false},
		{"not_gen_ai_latest_experimental", optInGenAILatest, false},
	}
	for _, tc := range optInCases {
		if got := semconvOptIn(tc.list, tc.token); got != tc.want {
			t.Fatalf("semconvOptIn(%q, %q) = %v, want %v", tc.list, tc.token, got, tc.want)
		}
	}
}

func TestFromEnvPrecedenceAndDefaultsP24(t *testing.T) {
	// Clear relevant env vars so defaults are deterministic.
	for _, k := range []string{
		"OLIVARES_OTEL_ENABLED",
		"OLIVARES_OTEL_ENDPOINT",
		"OTEL_EXPORTER_OTLP_ENDPOINT",
		"OLIVARES_OTEL_PROTOCOL",
		"OTEL_EXPORTER_OTLP_PROTOCOL",
		"OLIVARES_OTEL_INSECURE",
		"OLIVARES_OTEL_SAMPLE_RATIO",
		"OLIVARES_OTEL_SERVICE_NAME",
		"OLIVARES_OTEL_GENAI_COMPAT",
		"OTEL_SEMCONV_STABILITY_OPT_IN",
		"OLIVARES_OTEL_PROVIDER_BAGGAGE_ALLOWLIST",
	} {
		t.Setenv(k, "")
	}

	def := FromEnv("1.0.3")
	if def.Enabled || def.Protocol != ProtocolGRPC || def.SampleRatio != 1.0 ||
		def.ServiceName != defaultServiceName || def.ServiceVersion != "1.0.3" ||
		def.Insecure || def.GenAICompat || def.GenAILatest {
		t.Fatalf("FromEnv(defaults) = %+v", def)
	}

	// Standard OTel env vars are honored as fallback, and OLIVARES_OTEL_* takes precedence.
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://fallback:4318")
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "http/protobuf")
	t.Setenv("OLIVARES_OTEL_ENDPOINT", "  collector.local:4317  ")
	t.Setenv("OLIVARES_OTEL_PROTOCOL", "grpc")
	t.Setenv("OLIVARES_OTEL_INSECURE", "yes")
	t.Setenv("OLIVARES_OTEL_SAMPLE_RATIO", "0.25")
	t.Setenv("OLIVARES_OTEL_SERVICE_NAME", "olivares-engine")
	t.Setenv("OLIVARES_OTEL_GENAI_COMPAT", "1")
	t.Setenv("OTEL_SEMCONV_STABILITY_OPT_IN", "http, gen_ai_latest_experimental")

	cfg := FromEnv("1.0.3")
	if !cfg.Enabled || cfg.Endpoint != "collector.local:4317" || cfg.Protocol != ProtocolGRPC ||
		!cfg.Insecure || cfg.SampleRatio != 0.25 || cfg.ServiceName != "olivares-engine" ||
		!cfg.GenAICompat || !cfg.GenAILatest {
		t.Fatalf("FromEnv(overrides) = %+v", cfg)
	}

	// Out-of-range sample ratio keeps default 1.0.
	t.Setenv("OLIVARES_OTEL_SAMPLE_RATIO", "1.5")
	if got := FromEnv("1.0.3").SampleRatio; got != 1.0 {
		t.Fatalf("FromEnv(out-of-range ratio).SampleRatio = %v, want 1.0", got)
	}
}

func TestContextFromAndEnrichAuditMetaP24(t *testing.T) {
	t.Parallel()

	// Without span context, ContextFrom returns false and EnrichAuditMeta returns original map.
	baseCtx := context.Background()
	if tid, sid, ok := ContextFrom(baseCtx); ok || tid != "" || sid != "" {
		t.Fatalf("ContextFrom(bg) = (%q, %q, %v), want empty/false", tid, sid, ok)
	}
	orig := map[string]any{"action": "login"}
	if got := EnrichAuditMeta(baseCtx, orig); len(got) != 1 || got["action"] != "login" {
		t.Fatalf("EnrichAuditMeta(bg) = %v, want unchanged", got)
	}

	// With a valid remote span context, EnrichAuditMeta copies without mutating caller's map.
	tid, err := oteltrace.TraceIDFromHex("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("TraceIDFromHex: %v", err)
	}
	sid, err := oteltrace.SpanIDFromHex("0123456789abcdef")
	if err != nil {
		t.Fatalf("SpanIDFromHex: %v", err)
	}
	sc := oteltrace.NewSpanContext(oteltrace.SpanContextConfig{
		TraceID:    tid,
		SpanID:     sid,
		TraceFlags: oteltrace.FlagsSampled,
		Remote:     true,
	})
	tracedCtx := oteltrace.ContextWithRemoteSpanContext(baseCtx, sc)

	gotTID, gotSID, ok := ContextFrom(tracedCtx)
	if !ok || gotTID != tid.String() || gotSID != sid.String() {
		t.Fatalf("ContextFrom(traced) = (%q, %q, %v), want (%q, %q, true)", gotTID, gotSID, ok, tid, sid)
	}

	enriched := EnrichAuditMeta(tracedCtx, orig)
	if enriched["action"] != "login" || enriched[MetaTraceID] != tid.String() || enriched[MetaSpanID] != sid.String() {
		t.Fatalf("EnrichAuditMeta(traced, orig) = %v", enriched)
	}
	if _, mutated := orig[MetaTraceID]; mutated {
		t.Fatal("EnrichAuditMeta mutated caller's meta map")
	}

	nilEnriched := EnrichAuditMeta(tracedCtx, nil)
	if len(nilEnriched) != 2 || nilEnriched[MetaTraceID] != tid.String() || nilEnriched[MetaSpanID] != sid.String() {
		t.Fatalf("EnrichAuditMeta(traced, nil) = %v", nilEnriched)
	}
}

func TestBoundNameAgentSpanNilSafetyAndSessionTraceP24(t *testing.T) {
	t.Parallel()

	// boundName preserves short ASCII, caps at maxAgentNameBytes, and keeps valid UTF-8.
	if got := boundName("read_file"); got != "read_file" {
		t.Fatalf("boundName(short) = %q, want read_file", got)
	}
	longASCII := strings.Repeat("x", maxAgentNameBytes+20)
	if got := boundName(longASCII); len(got) != maxAgentNameBytes {
		t.Fatalf("len(boundName(longASCII)) = %d, want %d", len(got), maxAgentNameBytes)
	}
	// 2-byte runes spanning the 128-byte boundary must remain valid UTF-8.
	multiByte := "a" + strings.Repeat("\u00e9", 80)
	gotMB := boundName(multiByte)
	if len(gotMB) > maxAgentNameBytes || !utf8.ValidString(gotMB) {
		t.Fatalf("boundName(multibyte) len=%d validUTF8=%v", len(gotMB), utf8.ValidString(gotMB))
	}

	// Nil *AgentSpan and zero-span *AgentSpan are safe no-ops.
	var nilSpan *AgentSpan
	nilSpan.SetDecision("allow")
	nilSpan.RecordFailure()
	nilSpan.End()
	if nilSpan.SpanContext().IsValid() {
		t.Fatal("nil AgentSpan.SpanContext().IsValid() = true, want false")
	}
	emptySpan := &AgentSpan{}
	emptySpan.SetDecision("deny")
	emptySpan.RecordFailure()
	emptySpan.End()

	// Nil *Provider starters return nil.
	var nilProvider *Provider
	if nilProvider.InvokeAgent("agent", "conv") != nil ||
		nilProvider.ExecuteTool(oteltrace.SpanContext{}, "agent", "tool", "conv") != nil ||
		nilProvider.LoadSkill("conv", "skill") != nil {
		t.Fatal("nil Provider agent starters must return nil")
	}

	// ContextWithSessionTrace ignores invalid SpanContext and attaches valid one.
	base := context.Background()
	if got := ContextWithSessionTrace(base, oteltrace.SpanContext{}, "conv-1"); got != base {
		t.Fatal("ContextWithSessionTrace(invalid sc) altered context")
	}
	if cid, ok := conversationIDFrom(base); ok || cid != "" {
		t.Fatalf("conversationIDFrom(base) = (%q, %v), want empty/false", cid, ok)
	}

	tid, _ := oteltrace.TraceIDFromHex("abcdef0123456789abcdef0123456789")
	sid, _ := oteltrace.SpanIDFromHex("abcdef0123456789")
	sc := oteltrace.NewSpanContext(oteltrace.SpanContextConfig{
		TraceID: tid,
		SpanID:  sid,
		Remote:  true,
	})
	withSession := ContextWithSessionTrace(base, sc, "conv-42")
	if cid, ok := conversationIDFrom(withSession); !ok || cid != "conv-42" {
		t.Fatalf("conversationIDFrom(withSession) = (%q, %v), want (conv-42, true)", cid, ok)
	}
	if gotTID, _, ok := ContextFrom(withSession); !ok || gotTID != tid.String() {
		t.Fatalf("ContextFrom(withSession) = (%q, _, %v), want (%q, true)", gotTID, ok, tid)
	}
}
