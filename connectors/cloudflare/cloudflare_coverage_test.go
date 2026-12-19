// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cloudflare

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

func TestCloudflareCoverageLoadConfigBranches(t *testing.T) {
	t.Run("missing api_token", func(t *testing.T) {
		_, err := loadConfig(sdk.Config{Settings: map[string]string{
			cfgAccountID: "acct-1",
		}})
		if err == nil || !strings.Contains(err.Error(), cfgAPIToken) {
			t.Fatalf("expected api_token error, got %v", err)
		}
	})

	t.Run("missing account_id", func(t *testing.T) {
		_, err := loadConfig(sdk.Config{Settings: map[string]string{
			cfgAPIToken: "tok-1",
		}})
		if err == nil || !strings.Contains(err.Error(), cfgAccountID) {
			t.Fatalf("expected account_id error, got %v", err)
		}
	})

	t.Run("defaults and trailing slash trimming", func(t *testing.T) {
		c, err := loadConfig(sdk.Config{Settings: map[string]string{
			cfgAPIToken:  "tok-1",
			cfgAccountID: "acct-1",
			cfgAPIBase:   "https://example.test/v4///",
			cfgTimeout:   "-5s",
		}})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if c.apiBase != "https://example.test/v4" {
			t.Fatalf("apiBase = %q, want trimmed base", c.apiBase)
		}
		if c.timeout != defaultTimeout {
			t.Fatalf("timeout = %v, want %v", c.timeout, defaultTimeout)
		}
		if c.hasZone() {
			t.Fatal("expected hasZone=false when zone_id is empty")
		}
	})

	t.Run("default api_base and zone present", func(t *testing.T) {
		c, err := loadConfig(sdk.Config{Settings: map[string]string{
			cfgAPIToken:  "tok-1",
			cfgAccountID: "acct-1",
			cfgZoneID:    "zone-1",
			cfgTimeout:   "10s",
		}})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if c.apiBase != defaultAPIBase {
			t.Fatalf("apiBase = %q, want %q", c.apiBase, defaultAPIBase)
		}
		if c.timeout != 10*time.Second {
			t.Fatalf("timeout = %v, want 10s", c.timeout)
		}
		if !c.hasZone() {
			t.Fatal("expected hasZone=true when zone_id is set")
		}
	})
}

func TestCloudflareCoverageAPIFaultErrorVariants(t *testing.T) {
	multi := &apiFault{
		status: http.StatusForbidden,
		errs: []apiError{
			{Code: 10000, Message: "Authentication error"},
			{Code: 10001, Message: "Insufficient permissions"},
		},
	}
	gotMulti := multi.Error()
	if !strings.Contains(gotMulti, "status 403") || !strings.Contains(gotMulti, "10000: Authentication error; 10001: Insufficient permissions") {
		t.Fatalf("unexpected multi error string: %q", gotMulti)
	}

	withMsg := &apiFault{status: http.StatusBadGateway, msg: "non-JSON error body"}
	if got := withMsg.Error(); got != "cloudflare api error (status 502): non-JSON error body" {
		t.Fatalf("unexpected msg error string: %q", got)
	}

	statusOnly := &apiFault{status: http.StatusServiceUnavailable}
	if got := statusOnly.Error(); got != "cloudflare api error (status 503)" {
		t.Fatalf("unexpected status-only error string: %q", got)
	}
}

func TestCloudflareCoverageDecodeRows(t *testing.T) {
	rows, err := decodeRows(nil, nil)
	if err != nil || rows != nil {
		t.Fatalf("empty input: got (%v, %v), want (nil, nil)", rows, err)
	}

	rows, err = decodeRows(json.RawMessage("null"), nil)
	if err != nil || rows != nil {
		t.Fatalf("null input: got (%v, %v), want (nil, nil)", rows, err)
	}

	rows, err = decodeRows(json.RawMessage(`[{"id":"a"},{"id":"b"}]`), nil)
	if err != nil || len(rows) != 2 {
		t.Fatalf("valid array: got (%d rows, %v)", len(rows), err)
	}

	if _, err := decodeRows(json.RawMessage(`{"not":"array"}`), nil); err == nil {
		t.Fatal("expected decode error for non-array result")
	}

	sentinel := errors.New("unwrap failed")
	if _, err := decodeRows(json.RawMessage(`{}`), func(json.RawMessage) (json.RawMessage, error) {
		return nil, sentinel
	}); !errors.Is(err, sentinel) {
		t.Fatalf("expected sentinel unwrap error, got %v", err)
	}

	rows, err = decodeRows(json.RawMessage(`{"buckets":[{"name":"b1"}]}`), unwrapBuckets)
	if err != nil || len(rows) != 1 {
		t.Fatalf("unwrapped buckets: got (%d rows, %v)", len(rows), err)
	}
}

func TestCloudflareCoverageUnwrapBuckets(t *testing.T) {
	got, err := unwrapBuckets(json.RawMessage(" \t\r\n{\"buckets\":[{\"name\":\"b1\"}]}"))
	if err != nil || string(got) != `[{"name":"b1"}]` {
		t.Fatalf("whitespace object unwrap: got (%q, %v)", string(got), err)
	}

	arr := json.RawMessage(`[{"name":"b1"}]`)
	got, err = unwrapBuckets(arr)
	if err != nil || string(got) != string(arr) {
		t.Fatalf("array passthrough: got (%q, %v)", string(got), err)
	}

	got, err = unwrapBuckets(json.RawMessage("   "))
	if err != nil || string(got) != "   " {
		t.Fatalf("blank passthrough: got (%q, %v)", string(got), err)
	}

	if _, err := unwrapBuckets(json.RawMessage(`{"buckets":`)); err == nil {
		t.Fatal("expected error for malformed object")
	}
}

func TestCloudflareCoverageInventoryEdgeAndHealthFinding(t *testing.T) {
	at := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)
	edge := inventoryEdge(originAccount, "acct-1", resWorker, "worker-a", "tool-a", at)
	if edge.OriginKind != originAccount || edge.OriginRef != "acct-1" ||
		edge.ResourceKind != resWorker || edge.ResourceRef != "worker-a" ||
		edge.Mode != model.ModeUnknown || edge.Source != signalCloudflare ||
		edge.Confidence != model.ConfidenceAttributed || edge.ToolRef != "tool-a" ||
		!edge.ObservedAt.Equal(at) {
		t.Fatalf("unexpected inventoryEdge: %+v", edge)
	}

	rawErr := errors.New("sensitive-detail-xyz")
	finding := healthFinding(originZone, "zone-1", "list failed", rawErr, at)
	if finding.Kind != "health" || finding.Severity != model.SeverityMedium ||
		finding.SubjectKind != originZone || finding.SubjectRef != "zone-1" ||
		finding.Title != "list failed" || !finding.OccurredAt.Equal(at) {
		t.Fatalf("unexpected healthFinding: %+v", finding)
	}
	if finding.DetailHash == "" || strings.Contains(finding.DetailHash, "sensitive-detail-xyz") {
		t.Fatalf("DetailHash should be hashed, got %q", finding.DetailHash)
	}
}

func TestCloudflareCoverageClientFetchEdgeCases(t *testing.T) {
	t.Run("non-JSON 200 returns decode error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("not-json"))
		}))
		defer srv.Close()

		c := newClient(srv.URL, "tok", &http.Client{Timeout: 5 * time.Second})
		_, err := c.get(context.Background(), "/bad200", nil, nil)
		if err == nil || !strings.Contains(err.Error(), "decode /bad200") {
			t.Fatalf("expected decode error, got %v", err)
		}
	})

	t.Run("empty 200 body yields apiFault", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		c := newClient(srv.URL, "tok", &http.Client{Timeout: 5 * time.Second})
		_, err := c.get(context.Background(), "/empty200", nil, nil)
		var fault *apiFault
		if !errors.As(err, &fault) || fault.status != http.StatusOK {
			t.Fatalf("expected *apiFault with status 200, got %v", err)
		}
	})

	t.Run("canceled context before get returns ctx.Err", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		c := newClient("https://example.test", "tok", &http.Client{Timeout: 5 * time.Second})
		_, err := c.get(ctx, "/canceled", nil, nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	})
}

func TestCloudflareCoverageGatherSkipsEmptyAndHandlesBadRows(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/accounts/acct-1/workers/scripts":
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":""},{"id":"w-1"}]}`))
		case "/accounts/acct-1/r2/buckets":
			_, _ = w.Write([]byte(`{"success":true,"result":{"buckets":[{"name":""},{"name":"b-1"}]}}`))
		case "/accounts/acct-1/logpush/jobs":
			_, _ = w.Write([]byte(`{"success":true,"result":["not-an-object"]}`))
		case "/zones/zone-1/workers/routes":
			_, _ = w.Write([]byte(`{"success":true,"result":[{"id":"r0","pattern":"","script":"w-1"},{"id":"r1","pattern":"example.test/*","script":"w-1"}]}`))
		case "/zones/zone-1/logpush/jobs":
			_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	src := New()
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgAPIToken:  "tok-1",
		cfgAccountID: "acct-1",
		cfgZoneID:    "zone-1",
		cfgAPIBase:   srv.URL,
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &fakeSink{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}

	edges := sink.edges()
	if len(edges) != 3 {
		t.Fatalf("expected 3 non-empty edges (worker, bucket, route), got %d: %+v", len(edges), edges)
	}
	findings := sink.findings()
	if len(findings) != 1 || !strings.Contains(findings[0].Title, "account Logpush") {
		t.Fatalf("expected 1 account Logpush health finding for malformed row, got %+v", findings)
	}
}
