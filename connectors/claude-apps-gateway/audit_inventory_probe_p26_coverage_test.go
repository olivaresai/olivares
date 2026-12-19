// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudeappsgateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

type p26Sink struct {
	obs []model.Observation
}

func (s *p26Sink) Emit(_ context.Context, obs model.Observation) error {
	s.obs = append(s.obs, obs)
	return nil
}

func TestAuditHelpersEventStringScrubAndFindingP26(t *testing.T) {
	m := map[string]any{
		"evt":    "  auth.denied  ",
		"code":   403,
		"reason": "user@example.com denied",
	}
	if got := eventString(m, "evt"); got != "auth.denied" {
		t.Fatalf("eventString(evt) = %q", got)
	}
	if got := eventString(m, "code"); got != "403" {
		t.Fatalf("eventString(code) = %q", got)
	}
	if got := eventString(m, "missing"); got != "" {
		t.Fatalf("eventString(missing) = %q, want empty", got)
	}

	if got := scrubReason("   "); got != "" {
		t.Fatalf("scrubReason(blank) = %q", got)
	}
	if got := scrubReason("alice@example.com failed"); got != "redacted_reason" {
		t.Fatalf("scrubReason(email) = %q, want redacted_reason", got)
	}
	longReason := strings.Repeat("a", 150)
	if got := scrubReason(longReason); len(got) != 120 {
		t.Fatalf("len(scrubReason(long)) = %d, want 120", len(got))
	}

	at := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)
	f := auditFinding("spend.blocked", model.SeverityMedium, "gw-1", `{"evt":"spend.blocked"}`, map[string]any{"reason": "budget exceeded"}, at)
	if f.Kind != "gateway_evt_spend_blocked" || f.Severity != model.SeverityMedium || f.Title != "spend.blocked: budget exceeded" || f.DetailHash == "" {
		t.Fatalf("unexpected auditFinding: %+v", f)
	}
}

func TestIngestAuditEventsP26(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "audit.jsonl")
	lines := strings.Join([]string{
		"",
		`{"evt":"auth.denied","reason":"invalid token"}`,
		`{"evt":"access.denied","reason":"user@example.com"}`,
		`{"evt":"admin.denied"}`,
		`{"evt":"spend.blocked","reason":"quota"}`,
		`{"evt":"inference","sub":"user-1","upstream":"anthropic"}`,
		`{"evt":"inference","sub":"user-2"}`,
		`{"evt":"session.mint","sub":"user-1"}`,
		`{"evt":"config.load"}`,
		`{"evt":"session.refresh"}`,
		`{"evt":"custom.other"}`,
		`{not-valid-json`,
	}, "\n") + "\n"
	if err := os.WriteFile(logPath, []byte(lines), 0o600); err != nil {
		t.Fatalf("write audit log: %v", err)
	}

	src := &Source{cfg: config{auditLogPath: logPath}}
	sink := &p26Sink{}
	at := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)
	if err := src.ingestAuditEvents(context.Background(), sink, "gw-prod", at); err != nil {
		t.Fatalf("ingestAuditEvents: %v", err)
	}

	var findings []model.FindingReport
	var edges []model.EdgeObservation
	metrics := map[string]int64{}
	for _, obs := range sink.obs {
		switch v := obs.(type) {
		case model.FindingReport:
			findings = append(findings, v)
		case model.EdgeObservation:
			edges = append(edges, v)
		case model.MetricSample:
			metrics[v.Dimensions["evt"]] = v.Value
		}
	}
	if len(findings) != 5 {
		t.Fatalf("got %d findings, want 5 (4 event findings + 1 unparsed): %+v", len(findings), findings)
	}
	if len(edges) != 2 {
		t.Fatalf("got %d edges, want 2 (1 inference + 1 session.mint): %+v", len(edges), edges)
	}
	if metrics["config.load"] != 1 || metrics["session.refresh"] != 1 || metrics["unknown"] != 1 {
		t.Fatalf("unexpected metric counts: %+v", metrics)
	}

	missingSrc := &Source{cfg: config{auditLogPath: filepath.Join(dir, "missing.jsonl")}}
	if err := missingSrc.ingestAuditEvents(context.Background(), sink, "gw-prod", at); err == nil {
		t.Fatal("expected error for missing audit_log_path")
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := src.ingestAuditEvents(canceled, sink, "gw-prod", at); err == nil {
		t.Fatal("expected context cancellation error")
	}
}

func TestInventoryEdgesAndHelpersP26(t *testing.T) {
	if got := policies(gatewayYAML{}); got != nil {
		t.Fatalf("policies(nil) = %v, want nil", got)
	}
	if got := policyOrigins(managedPolicy{Match: policyMatch{Groups: stringList{"zeta", "alpha"}}}); len(got) != 2 || got[0] != "alpha" || got[1] != "zeta" {
		t.Fatalf("policyOrigins(groups) = %v", got)
	}
	if got := policyOrigins(managedPolicy{Match: policyMatch{EmailDomain: " example.com "}}); len(got) != 1 || got[0] != "email-domain:example.com" {
		t.Fatalf("policyOrigins(domain) = %v", got)
	}
	if got := policyOrigins(managedPolicy{}); len(got) != 1 || got[0] != "*" {
		t.Fatalf("policyOrigins(default) = %v", got)
	}

	if got := availableModels(nil); got != nil {
		t.Fatalf("availableModels(nil) = %v", got)
	}
	if got := availableModels(map[string]any{"availableModels": []any{"b-model", " ", "a-model", 42}}); len(got) != 2 || got[0] != "a-model" || got[1] != "b-model" {
		t.Fatalf("availableModels([]any) = %v", got)
	}
	if got := availableModels(map[string]any{"availableModels": []string{"z", "a"}}); len(got) != 2 || got[0] != "a" {
		t.Fatalf("availableModels([]string) = %v", got)
	}
	if got := availableModels(map[string]any{"availableModels": " single-model "}); len(got) != 1 || got[0] != "single-model" {
		t.Fatalf("availableModels(string) = %v", got)
	}

	if got := urlHost("https://otlp.example.com:4318/v1/traces"); got != "otlp.example.com:4318" {
		t.Fatalf("urlHost(https) = %q", got)
	}
	if got := urlHost("collector.internal"); got != "collector.internal" {
		t.Fatalf("urlHost(path) = %q", got)
	}
	if got := urlHost("   "); got != "" {
		t.Fatalf("urlHost(blank) = %q", got)
	}

	var gw gatewayYAML
	gw.OIDC.Issuer = "https://idp.example.com"
	gw.Upstreams = []upstream{
		{Provider: "bedrock", Region: "us-east-1"},
		{Name: "vertex-fallback"},
		{},
	}
	gw.Telemetry.ForwardTo = []telemetryDestination{
		{URL: "https://otlp.example.com:4318/v1/logs"},
		{URL: ""},
	}
	gw.Managed = &managedBlock{
		Policies: []managedPolicy{
			{
				Match: policyMatch{Groups: stringList{"eng"}},
				CLI:   map[string]any{"availableModels": []string{"claude-sonnet-4"}},
			},
		},
	}

	at := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)
	edges := inventoryEdges(gw, "gw-1", at)
	// 1 OIDC issuer + 2 upstreams + 1 telemetry destination + 1 policy model = 5 edges.
	if len(edges) != 5 {
		t.Fatalf("len(inventoryEdges) = %d, want 5: %+v", len(edges), edges)
	}
	if edges[1].Labels["region"] != "us-east-1" {
		t.Fatalf("expected region label on bedrock upstream, got %+v", edges[1])
	}
}

func TestProbeAndFirstNonEmptyP26(t *testing.T) {
	if got := firstNonEmpty("a", "b"); got != "a" {
		t.Fatalf("firstNonEmpty(a,b) = %q", got)
	}
	if got := firstNonEmpty("", "b"); got != "b" {
		t.Fatalf("firstNonEmpty('',b) = %q", got)
	}

	at := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)

	t.Run("healthy and issuer mismatch", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("x-cc-gateway-version", "1.4.2")
			switch r.URL.Path {
			case "/.well-known/oauth-authorization-server":
				_, _ = w.Write([]byte(`{"issuer":"https://actual.example.com"}`))
			case "/protocol":
				_, _ = w.Write([]byte(`{"protocol":"1"}`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		gw := &gatewayYAML{}
		gw.Listen.PublicURL = "https://expected.example.com"
		src := &Source{cfg: config{endpoint: srv.URL}}
		sink := &p26Sink{}
		ver, err := src.probe(context.Background(), sink, gw, "gw-1", at)
		if err != nil {
			t.Fatalf("probe error: %v", err)
		}
		if ver != "1.4.2" {
			t.Fatalf("probe version = %q, want 1.4.2", ver)
		}
		hasMismatch := false
		hasMetric := false
		for _, obs := range sink.obs {
			if f, ok := obs.(model.FindingReport); ok && f.Kind == "gateway_issuer_mismatch" {
				hasMismatch = true
			}
			if m, ok := obs.(model.MetricSample); ok && m.Name == "claude_apps_gateway.probe.count" {
				hasMetric = true
			}
		}
		if !hasMismatch || !hasMetric {
			t.Fatalf("expected mismatch finding and probe metric, got %+v", sink.obs)
		}
	})

	t.Run("unreadable discovery json and non-200 protocol", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/.well-known/oauth-authorization-server":
				_, _ = w.Write([]byte(`{bad-json`))
			default:
				w.WriteHeader(http.StatusServiceUnavailable)
			}
		}))
		defer srv.Close()

		src := &Source{cfg: config{endpoint: srv.URL}}
		sink := &p26Sink{}
		if _, err := src.probe(context.Background(), sink, nil, "gw-1", at); err != nil {
			t.Fatalf("probe error: %v", err)
		}
		if len(sink.obs) != 1 {
			t.Fatalf("expected 1 unreadable finding, got %+v", sink.obs)
		}
		f, ok := sink.obs[0].(model.FindingReport)
		if !ok || f.Kind != "gateway_probe_unreachable" {
			t.Fatalf("unexpected observation: %+v", sink.obs[0])
		}
	})
}
