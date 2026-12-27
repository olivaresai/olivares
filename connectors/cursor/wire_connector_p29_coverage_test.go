// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cursor

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/keyguard"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p29Sink struct {
	findings []model.FindingReport
	costs    []model.CostSample
	err      error
}

func (p *p29Sink) Emit(_ context.Context, obs model.Observation) error {
	if p.err != nil {
		return p.err
	}
	switch v := obs.(type) {
	case model.FindingReport:
		p.findings = append(p.findings, v)
	case model.CostSample:
		p.costs = append(p.costs, v)
	}
	return nil
}

type p29DoerFunc func(req *http.Request) (*http.Response, error)

func (f p29DoerFunc) Do(req *http.Request) (*http.Response, error) { return f(req) }

func TestWireClientBasicAuthAndDecodingP29(t *testing.T) {
	const testKey = "cur_p29_secret_key"
	var sawUser, sawPass, sawAccept, sawContentType, sawQuery string
	var sawBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawUser, sawPass, _ = r.BasicAuth()
		sawAccept = r.Header.Get("Accept")
		sawContentType = r.Header.Get("Content-Type")
		sawQuery = r.URL.RawQuery

		switch r.URL.Path {
		case "/ok-get":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"teamMembers":[{"id":"m1","email":"a@example.com","role":"owner"}]}`)
		case "/ok-post":
			_ = json.NewDecoder(r.Body).Decode(&sawBody)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"totalPages":1,"teamMemberSpend":[]}`)
		case "/ok-nil-out":
			w.WriteHeader(http.StatusNoContent)
		case "/bad-json":
			_, _ = io.WriteString(w, `{not-valid-json`)
		case "/err-echo":
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, "denied for key "+testKey)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := newClient(srv.URL+"/", testKey, srv.Client())
	if c.base != srv.URL {
		t.Fatalf("newClient did not trim trailing slash: %q", c.base)
	}

	// GET with query params.
	var mr membersResponse
	q := url.Values{"page": {"2"}}
	if err := c.getJSON(context.Background(), "/ok-get", q, &mr); err != nil {
		t.Fatalf("getJSON: %v", err)
	}
	if sawUser != testKey || sawPass != "" {
		t.Fatalf("BasicAuth = (%q, %q), want (%q, \"\")", sawUser, sawPass, testKey)
	}
	if sawAccept != "application/json" || sawQuery != "page=2" {
		t.Fatalf("headers/query = (%q, %q)", sawAccept, sawQuery)
	}
	if len(mr.TeamMembers) != 1 || mr.TeamMembers[0].ID != "m1" {
		t.Fatalf("decoded members = %+v", mr.TeamMembers)
	}

	// POST with JSON body.
	var sr spendResponse
	if err := c.postJSON(context.Background(), "/ok-post", spendRequest{Page: 1, PageSize: 50}, &sr); err != nil {
		t.Fatalf("postJSON: %v", err)
	}
	if sawContentType != "application/json" || sr.TotalPages != 1 {
		t.Fatalf("postJSON content-type=%q totalPages=%d", sawContentType, sr.TotalPages)
	}
	if sawBody["pageSize"] != float64(50) {
		t.Fatalf("posted body = %+v, want pageSize=50", sawBody)
	}

	// nil out drains body and succeeds.
	if err := c.getJSON(context.Background(), "/ok-nil-out", nil, nil); err != nil {
		t.Fatalf("getJSON(nil out): %v", err)
	}

	// Invalid JSON returns decode error.
	if err := c.getJSON(context.Background(), "/bad-json", nil, &mr); err == nil || !strings.Contains(err.Error(), "decode /bad-json") {
		t.Fatalf("getJSON(bad-json) = %v, want decode error", err)
	}

	// Non-2xx redacts credential from echoed body and surfaces status code.
	err := c.getJSON(context.Background(), "/err-echo", nil, &mr)
	if err == nil || !strings.Contains(err.Error(), "status 403") {
		t.Fatalf("getJSON(err-echo) = %v, want status 403", err)
	}
	if strings.Contains(err.Error(), testKey) {
		t.Fatalf("error leaked API key: %v", err)
	}
}

func TestWireClientTransportAndEncodeErrorsP29(t *testing.T) {
	// Default doer when nil.
	cDefault := newClient("https://api.cursor.com", "k", nil)
	if cDefault.doer != keyguard.DefaultClient {
		t.Fatal("newClient with nil doer did not default to http.DefaultClient")
	}

	// Unmarshalable POST body.
	c := newClient("https://api.cursor.com", "k", p29DoerFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("doer should not be called on marshal failure")
		return nil, nil
	}))
	if err := c.postJSON(context.Background(), "/x", make(chan int), nil); err == nil || !strings.Contains(err.Error(), "encode body") {
		t.Fatalf("postJSON(chan) = %v, want encode body error", err)
	}

	// Transport failure.
	wantErr := errors.New("connection reset")
	cErr := newClient("https://api.cursor.com", "k", p29DoerFunc(func(*http.Request) (*http.Response, error) {
		return nil, wantErr
	}))
	if err := cErr.getJSON(context.Background(), "/teams/members", nil, &membersResponse{}); !errors.Is(err, wantErr) {
		t.Fatalf("getJSON(transport err) = %v, want %v", err, wantErr)
	}
}

func TestSourceOfflineAndPlanGatedDegradationP29(t *testing.T) {
	// Offline mode when api_key is empty.
	s := New()
	if err := s.Open(context.Background(), sdk.Config{}); err != nil {
		t.Fatalf("Open(empty): %v", err)
	}
	sink := &p29Sink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather(offline): %v", err)
	}
	if len(sink.findings) != 0 || len(sink.costs) != 0 {
		t.Fatalf("offline Gather emitted findings=%d costs=%d, want 0", len(sink.findings), len(sink.costs))
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// 403/404 on every stream degrades cleanly to unavailable posture findings.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == membersPath {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	fixedNow := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)
	s2 := New()
	s2.doer = srv.Client()
	s2.now = func() time.Time { return fixedNow }
	if err := s2.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"api_key":   "cur_" + "admin_key",
		"base_url":  srv.URL,
		"lookback":  "12h",
		"page_size": "25",
		"max_pages": "3",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink2 := &p29Sink{}
	if err := s2.Gather(context.Background(), sink2); err != nil {
		t.Fatalf("Gather(plan-gated): %v", err)
	}
	// Expect 4 unavailable findings: Team Members, Usage Events, Spend, Audit Logs.
	if len(sink2.findings) != 4 {
		t.Fatalf("got %d findings, want 4: %+v", len(sink2.findings), sink2.findings)
	}
	for _, f := range sink2.findings {
		if f.Kind != "posture" || f.SubjectKind != subjectSurface || !f.OccurredAt.Equal(fixedNow) {
			t.Errorf("unexpected unavailable finding: %+v", f)
		}
	}
}

func TestSourceEndToEndGatherAndHelpersP29(t *testing.T) {
	fixedNow := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case membersPath:
			_, _ = io.WriteString(w, `{"teamMembers":[
				{"id":"usr_1","email":"Alice@Example.com","name":"Alice","role":"admin","isRemoved":false},
				{"id":"","email":"bob@example.com","name":"Bob","role":"","isRemoved":true}
			]}`)
		case usagePath:
			_, _ = io.WriteString(w, `{"usageEvents":[],"pagination":{"hasNextPage":false}}`)
		case spendPath:
			_, _ = io.WriteString(w, `{"totalPages":2,"teamMemberSpend":[
				{"userId":"usr_1","email":"alice@example.com","role":"admin","spendCents":1200,"overallSpendCents":8500,"monthlyLimitDollars":100},
				{"userId":"usr_2","email":"carol@example.com","role":"member","spendCents":15000,"overallSpendCents":15000,"monthlyLimitDollars":100},
				{"userId":"usr_3","email":"dave@example.com","role":"member","spendCents":100,"overallSpendCents":100,"monthlyLimitDollars":null}
			]}`)
		case auditPath:
			_, _ = io.WriteString(w, `{"events":[
				{"event_id":"ev_1","timestamp":"1781524800000","ip_address":"198.51.100.1","user_email":"alice@example.com","event_type":"member.login","event_data":{"ok":true}},
				{"event_id":"","timestamp":"0","event_type":"ignored"}
			],"pagination":{"hasNextPage":true}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	s := New()
	s.doer = srv.Client()
	s.now = func() time.Time { return fixedNow }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"api_key":   "cur_" + "admin_key",
		"base_url":  srv.URL,
		"max_pages": "1",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p29Sink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	// Members (2) + Spend budget findings (2) + Spend partial coverage (1) + Audit event (1) + Audit partial coverage (1) = 7.
	if len(sink.findings) != 7 {
		t.Fatalf("got %d findings, want 7: %+v", len(sink.findings), sink.findings)
	}

	// Verify helpers directly.
	if got := centsToMicroUSD(-5); got != 0 {
		t.Errorf("centsToMicroUSD(-5) = %d, want 0", got)
	}
	if got := centsToMicroUSD(math.NaN()); got != 0 {
		t.Errorf("centsToMicroUSD(NaN) = %d, want 0", got)
	}
	if got := centsToMicroUSD(20.18232); got != 201823 {
		t.Errorf("centsToMicroUSD(20.18232) = %d, want 201823", got)
	}
	if !millisTime("").IsZero() || !millisTime("not-a-num").IsZero() || !millisTime("-10").IsZero() {
		t.Error("millisTime should return zero time for empty/invalid/non-positive input")
	}
	if got := millisTime("1781524800000"); got.UnixMilli() != 1781524800000 {
		t.Errorf("millisTime valid = %v", got)
	}
	if firstNonEmpty("", "b", "c") != "b" || firstNonEmpty("", "") != "" {
		t.Error("firstNonEmpty mismatch")
	}
	if isUnavailable(nil) || isUnavailable(errors.New("status 500")) || !isUnavailable(errors.New("status 403")) || !isUnavailable(errors.New("status 404")) {
		t.Error("isUnavailable classification mismatch")
	}
}
