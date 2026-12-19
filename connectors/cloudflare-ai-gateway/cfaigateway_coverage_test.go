// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cfaigateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func i64ptr(v int64) *int64 { return &v }

func TestCoverageLoadConfigDefaultsAndOverrides(t *testing.T) {
	if _, err := loadConfig(sdk.Config{Settings: map[string]string{}}); err == nil || !strings.Contains(err.Error(), cfgAPIToken) {
		t.Fatalf("missing token err = %v", err)
	}
	if _, err := loadConfig(sdk.Config{Settings: map[string]string{cfgAPIToken: "tok"}}); err == nil || !strings.Contains(err.Error(), cfgAccountID) {
		t.Fatalf("missing account err = %v", err)
	}

	c, err := loadConfig(sdk.Config{Settings: map[string]string{
		cfgAPIToken:     "tok",
		cfgAccountID:    "acct-1",
		cfgAPIBase:      "https://api.example.invalid///",
		cfgTimeout:      "-5s",
		cfgMetadataKeys: " workspace , , env ",
	}})
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if c.apiBase != "https://api.example.invalid" {
		t.Errorf("apiBase = %q", c.apiBase)
	}
	if c.timeout != defaultTimeout {
		t.Errorf("non-positive timeout = %v, want %v", c.timeout, defaultTimeout)
	}
	if !c.allGateways() {
		t.Error("allGateways() = false when gateway_id is empty")
	}
	if len(c.metadataKeys) != 2 || c.metadataKeys[0] != "workspace" || c.metadataKeys[1] != "env" {
		t.Errorf("metadataKeys = %v, want [workspace env]", c.metadataKeys)
	}
}

func TestCoverageUsageLogHelpersAndBuildSample(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

	// Negative pointers are clamped to 0 and treated as no usage.
	neg := usageLog{Model: "gpt-4o", Tokens: i64ptr(-1), TokensOut: i64ptr(-2), Cost: i64ptr(-5)}
	if neg.inputTokens() != 0 || neg.outputTokens() != 0 || neg.hasUsage() {
		t.Fatalf("negative usageLog unexpectedly reported usage: %+v", neg)
	}
	if _, ok := neg.costMicroUSD(); ok {
		t.Fatal("negative cost should not report ok=true")
	}

	// Cost-only log with Unix millisecond Timestamp fallback -> billed provenance.
	billedLog := usageLog{
		Model:     "  claude-sonnet-4  ",
		Provider:  "  anthropic  ",
		Cost:      i64ptr(2500),
		Timestamp: "1700000000123",
		Metadata: map[string]string{
			"workspace":   "ws-1",
			"user":        "alice",
			"cost_center": "eng",
			"team":        "platform",
			"empty":       "",
		},
	}
	sample, ok := buildSample(billedLog, []string{"workspace", "user", "cost_center", "team", "empty", "missing"}, now)
	if !ok {
		t.Fatal("buildSample(billedLog) = false, want true")
	}
	if sample.ModelRef != "claude-sonnet-4" || sample.ProviderRef != "anthropic" ||
		sample.CostMicroUSD != 2500 || sample.Provenance != model.ProvenanceBilled ||
		sample.Gateway != GatewayCFAIGateway || sample.WorkspaceRef != "ws-1" ||
		sample.Actor != "alice" || sample.Labels["cost_center"] != "eng" ||
		sample.Labels["team"] != "platform" || sample.OccurredAt.UnixMilli() != 1700000000123 {
		t.Fatalf("billed sample = %+v", sample)
	}

	// Tokens-only log without timestamp -> estimated provenance + now fallback.
	estLog := usageLog{Model: "gpt-4o", Tokens: i64ptr(100), TokensOut: i64ptr(50)}
	est, ok := buildSample(estLog, nil, now)
	if !ok || est.Provenance != model.ProvenanceEstimated || !est.OccurredAt.Equal(now) {
		t.Fatalf("estimated sample = %+v ok=%v", est, ok)
	}

	// Unix seconds parsing.
	tsSec, ok := parseTime("1700000000")
	if !ok || tsSec.Unix() != 1700000000 || tsSec.Location() != time.UTC {
		t.Errorf("parseTime(seconds) = %v ok=%v", tsSec, ok)
	}
}

func TestCoverageDecodeRowsAndAPIFaultError(t *testing.T) {
	if rows, err := decodeRows(nil); err != nil || rows != nil {
		t.Fatalf("decodeRows(nil) = (%v, %v)", rows, err)
	}
	if rows, err := decodeRows(json.RawMessage("null")); err != nil || rows != nil {
		t.Fatalf("decodeRows(null) = (%v, %v)", rows, err)
	}
	if _, err := decodeRows(json.RawMessage(`{"not":"array"}`)); err == nil {
		t.Fatal("decodeRows(object) = nil, want error")
	}

	fErrs := &apiFault{status: 403, errs: []apiError{{Code: 1000, Message: "denied"}}}
	if !strings.Contains(fErrs.Error(), "1000: denied") {
		t.Errorf("apiFault(errs) = %q", fErrs.Error())
	}
	fMsg := &apiFault{status: 502, msg: "non-JSON error body"}
	if !strings.Contains(fMsg.Error(), "non-JSON error body") {
		t.Errorf("apiFault(msg) = %q", fMsg.Error())
	}
	fBare := &apiFault{status: 500}
	if fBare.Error() != "cfaigateway api error (status 500)" {
		t.Errorf("apiFault(bare) = %q", fBare.Error())
	}
}

func TestCoverageClientPaginationAndFailureModes(t *testing.T) {
	var pages []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Query().Get("page")
		pages = append(pages, p)
		switch r.URL.Path {
		case "/paged":
			if p == "" {
				_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"1"}],"result_info":{"page":1,"total_pages":2}}`))
				return
			}
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"2"}],"result_info":{"page":2,"total_pages":2}}`))
		case "/success-false":
			_, _ = w.Write([]byte(`{"success":false,"errors":[{"code":99,"message":"bad token"}]}`))
		case "/bad-json-200":
			_, _ = w.Write([]byte(`not-json`))
		}
	}))
	defer srv.Close()

	cl := newClient(srv.URL, "secret-tok", srv.Client())

	rows, err := cl.get(context.Background(), "/paged", nil)
	if err != nil || len(rows) != 2 {
		t.Fatalf("paged get = %d rows, err=%v", len(rows), err)
	}

	if _, err := cl.get(context.Background(), "/success-false", nil); err == nil {
		t.Fatal("success:false = nil, want apiFault")
	} else {
		var fault *apiFault
		if !errors.As(err, &fault) {
			t.Fatalf("success:false error type = %T, want *apiFault", err)
		}
	}

	if _, err := cl.get(context.Background(), "/bad-json-200", nil); err == nil {
		t.Fatal("bad-json-200 = nil, want decode error")
	}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := cl.get(canceledCtx, "/paged", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled get = %v, want context.Canceled", err)
	}
}

func TestCoverageSourceClockAndResolveGatewaysEdgeCases(t *testing.T) {
	s := New()
	if s.clock().IsZero() {
		t.Fatal("default clock returned zero")
	}
	fixed := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return fixed }
	if !s.clock().Equal(fixed) {
		t.Fatalf("custom clock = %v, want %v", s.clock(), fixed)
	}

	// resolveGateways skips entries with empty ID.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"","name":"blank"},{"id":"gw-1","name":"Primary"}]}`))
	}))
	defer srv.Close()

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgAPIToken:  "tok",
		cfgAccountID: "acct-1",
		cfgAPIBase:   srv.URL,
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	gws, err := s.resolveGateways(context.Background())
	if err != nil || len(gws) != 1 || gws[0].ID != "gw-1" {
		t.Fatalf("resolveGateways = %+v, err=%v", gws, err)
	}
}
