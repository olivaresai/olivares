// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudemanagedagents

import (
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/httpx"
	"github.com/olivaresai/olivares/sdk/model"
)

type stubDoerP44 func(*http.Request) (*http.Response, error)

func (f stubDoerP44) Do(r *http.Request) (*http.Response, error) { return f(r) }

func TestClientDreamsBetaAndListQueryP44(t *testing.T) {
	t.Parallel()

	if got := dreamsBeta(""); got != dreamsBetaSuffix {
		t.Fatalf("dreamsBeta empty = %q, want %q", got, dreamsBetaSuffix)
	}
	if got := dreamsBeta("managed-agents-2026-04-01"); got != "managed-agents-2026-04-01,"+dreamsBetaSuffix {
		t.Fatalf("dreamsBeta append = %q", got)
	}
	already := "managed-agents-2026-04-01," + dreamsBetaSuffix
	if got := dreamsBeta(already); got != already {
		t.Fatalf("dreamsBeta dedup = %q, want %q", got, already)
	}

	q1 := listQuery("after_id", "")
	if q1.Get("limit") != "100" || q1.Get("after_id") != "" {
		t.Fatalf("listQuery empty cursor = %v", q1)
	}
	q2 := listQuery("", "cur_1")
	if q2.Get("limit") != "100" || len(q2) != 1 {
		t.Fatalf("listQuery empty key = %v", q2)
	}
	q3 := listQuery("page", "p_2")
	if q3.Get("limit") != "100" || q3.Get("page") != "p_2" {
		t.Fatalf("listQuery with cursor = %v", q3)
	}

	var gotKey, gotVer, gotBeta string
	cli := newClient(config{
		apiKey:   "sk-" + "test-p44",
		baseURL:  "https://api.example.com",
		version:  "2023-06-01",
		beta:     "managed-agents-2026-04-01",
		maxPages: 2,
	}, stubDoerP44(func(r *http.Request) (*http.Response, error) {
		gotKey = r.Header.Get("x-api-key")
		gotVer = r.Header.Get("anthropic-version")
		gotBeta = r.Header.Get("anthropic-beta")
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
		}, nil
	}))

	var out map[string]bool
	if err := cli.getJSON(context.Background(), "/v1/ping", nil, &out); err != nil {
		t.Fatalf("getJSON: %v", err)
	}
	if !out["ok"] || gotKey != "sk-"+"test-p44" || gotVer != "2023-06-01" || gotBeta != "managed-agents-2026-04-01" {
		t.Fatalf("unexpected headers/body: key=%q ver=%q beta=%q out=%v", gotKey, gotVer, gotBeta, out)
	}
}

func TestDreamPredicatesAndFlattenersP44(t *testing.T) {
	t.Parallel()

	for _, status := range []string{"completed", "failed", "canceled"} {
		if !(Dream{Status: status}).terminal() {
			t.Errorf("expected status %q to be terminal", status)
		}
	}
	for _, status := range []string{"pending", "running", ""} {
		if (Dream{Status: status}).terminal() {
			t.Errorf("expected status %q to be non-terminal", status)
		}
	}

	d := Dream{
		Inputs: []DreamInput{
			{Type: "memory_store", MemoryStoreID: "ms_in_1"},
			{Type: "memory_store", MemoryStoreID: ""},
			{Type: "sessions", SessionIDs: []string{"ses_1", "ses_2"}},
			{Type: "other", MemoryStoreID: "ignored"},
		},
		Outputs: []DreamOutput{
			{Type: "memory_store", MemoryStoreID: "ms_out_1"},
			{Type: "memory_store", MemoryStoreID: ""},
			{Type: "other", MemoryStoreID: "ignored"},
		},
	}
	if got := d.inputStoreIDs(); !reflect.DeepEqual(got, []string{"ms_in_1"}) {
		t.Fatalf("inputStoreIDs = %v", got)
	}
	if got := d.inputSessionIDs(); !reflect.DeepEqual(got, []string{"ses_1", "ses_2"}) {
		t.Fatalf("inputSessionIDs = %v", got)
	}
	if got := d.outputStoreIDs(); !reflect.DeepEqual(got, []string{"ms_out_1"}) {
		t.Fatalf("outputStoreIDs = %v", got)
	}

	if !dreamsGated(&httpx.StatusError{Status: 403}) || !dreamsGated(&httpx.StatusError{Status: 404}) {
		t.Fatal("expected 403 and 404 to be classified as gated")
	}
	if dreamsGated(&httpx.StatusError{Status: 401}) || dreamsGated(&httpx.StatusError{Status: 500}) || dreamsGated(errors.New("plain")) {
		t.Fatal("expected 401, 500, and non-StatusError not to be gated")
	}
}

func TestDreamFindingsAndCostSampleP44(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)

	fg := dreamsGatedFinding(403, at)
	if fg.Severity != model.SeverityInfo || fg.SubjectRef != "dreams" {
		t.Fatalf("unexpected gated finding: %+v", fg)
	}

	d := Dream{ID: "drm_1", Status: "completed", SessionID: "ses_pipe"}
	d.Model.ID = "claude-sonnet-4-6"
	if _, ok := dreamAdmissionFinding(d, "", false, at); ok {
		t.Fatal("expected ok=false for empty storeID")
	}
	fAdmitted, ok := dreamAdmissionFinding(d, "ms_out_1", true, at)
	if !ok || fAdmitted.Severity != model.SeverityInfo || !strings.Contains(fAdmitted.Title, "ADMITTED") {
		t.Fatalf("unexpected admitted finding: (%+v, %v)", fAdmitted, ok)
	}
	fPending, ok := dreamAdmissionFinding(d, "ms_out_1", false, at)
	if !ok || fPending.Severity != model.SeverityMedium || len(fPending.OWASPASI) == 0 {
		t.Fatalf("unexpected pending finding: (%+v, %v)", fPending, ok)
	}

	fAttach := unadmittedAttachFinding("drm_1", "ms_out_1", Session{ID: "ses_prod", Status: "running"}, at)
	if fAttach.Severity != model.SeverityHigh || !fAttach.OccurredAt.Equal(at) {
		t.Fatalf("unexpected unadmitted attach finding: %+v", fAttach)
	}

	// Non-terminal or zero-token dreams yield no CostSample.
	if _, ok := dreamCostSample(Dream{Status: "running"}, at); ok {
		t.Fatal("expected no CostSample for running dream")
	}
	if _, ok := dreamCostSample(d, at); ok {
		t.Fatal("expected no CostSample for zero-token dream")
	}
	d.Usage.InputTokens = 1200
	d.Usage.OutputTokens = 300
	d.Usage.CacheReadInputTokens = 50
	d.Usage.CacheCreationInputTokens = 25
	cs, ok := dreamCostSample(d, at)
	if !ok || cs.CostType != dreamCostType || cs.Provenance != model.ProvenanceEstimated || cs.InputTokens != 1200 || cs.OutputTokens != 300 {
		t.Fatalf("unexpected dream CostSample: (%+v, %v)", cs, ok)
	}
}

func TestDreamObservationsAndFetchPaginationP44(t *testing.T) {
	t.Parallel()

	fallbackAt := time.Date(2026, 6, 10, 15, 0, 0, 0, time.UTC)
	d := Dream{
		ID:        "drm_fail",
		Status:    "failed",
		SessionID: "ses_pipe",
		Inputs: []DreamInput{
			{Type: "memory_store", MemoryStoreID: "ms_in"},
			{Type: "sessions", SessionIDs: []string{"ses_hist"}},
		},
		Outputs: []DreamOutput{
			{Type: "memory_store", MemoryStoreID: "ms_out"},
		},
	}
	d.Model.ID = "claude-sonnet-4-6"
	d.Usage.InputTokens = 500
	d.Error.Type = "rate_limit"

	obs := dreamObservations(d, "ws_1", map[string]bool{}, fallbackAt)
	edgeCount, findingCount, costCount := 0, 0, 0
	for _, o := range obs {
		switch o.(type) {
		case model.EdgeObservation:
			edgeCount++
		case model.FindingReport:
			findingCount++
		case model.CostSample:
			costCount++
		}
	}
	// Edges: ws->dream, ses->ms_in, ses->ses_hist, ws->ms_out, ses->ms_out (5)
	// Findings: pending admission + failed dream (2)
	// CostSample: 1
	if edgeCount != 5 || findingCount != 2 || costCount != 1 {
		t.Fatalf("dreamObservations counts: edges=%d findings=%d cost=%d", edgeCount, findingCount, costCount)
	}

	// Test fetchDreams multi-page pagination and dreaming beta header.
	var betas []string
	var pages []string
	cli := newClient(config{
		apiKey:   "sk-" + "test-p44",
		baseURL:  "https://api.example.com",
		version:  "2023-06-01",
		beta:     "managed-agents-2026-04-01",
		maxPages: 2,
	}, stubDoerP44(func(r *http.Request) (*http.Response, error) {
		betas = append(betas, r.Header.Get("anthropic-beta"))
		p := r.URL.Query().Get("page")
		pages = append(pages, p)
		body := `{"data":[{"id":"drm_1","status":"completed"}],"next_page":"p2"}`
		if p == "p2" {
			body = `{"data":[{"id":"drm_2","status":"pending"}],"next_page":""}`
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	}))

	dreams, err := cli.fetchDreams(context.Background())
	if err != nil {
		t.Fatalf("fetchDreams: %v", err)
	}
	if len(dreams) != 2 || dreams[0].ID != "drm_1" || dreams[1].ID != "drm_2" {
		t.Fatalf("unexpected dreams: %+v", dreams)
	}
	if !reflect.DeepEqual(pages, []string{"", "p2"}) {
		t.Fatalf("unexpected page cursors: %v", pages)
	}
	if len(betas) != 2 || !strings.Contains(betas[0], dreamsBetaSuffix) {
		t.Fatalf("expected dreaming beta header on requests, got %v", betas)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := cli.fetchDreams(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}
