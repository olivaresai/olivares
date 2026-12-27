// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudemanagedagents

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

type roundTripFuncP53 func(*http.Request) (*http.Response, error)

func (f roundTripFuncP53) Do(req *http.Request) (*http.Response, error) {
	return f(req)
}

func jsonResponseP53(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestOutcomeEvaluationTerminalP53(t *testing.T) {
	cases := []struct {
		name string
		ev   OutcomeEvaluation
		want bool
	}{
		{"empty completed_at", OutcomeEvaluation{Result: "satisfied", CompletedAt: ""}, false},
		{"whitespace completed_at", OutcomeEvaluation{Result: "satisfied", CompletedAt: "   "}, false},
		{"pending with timestamp", OutcomeEvaluation{Result: "pending", CompletedAt: "2026-07-01T00:00:00Z"}, false},
		{"running with timestamp", OutcomeEvaluation{Result: "running", CompletedAt: "2026-07-01T00:00:00Z"}, false},
		{"evaluating with timestamp", OutcomeEvaluation{Result: "evaluating", CompletedAt: "2026-07-01T00:00:00Z"}, false},
		{"satisfied terminal", OutcomeEvaluation{Result: "satisfied", CompletedAt: "2026-07-01T00:00:00Z"}, true},
		{"failed terminal", OutcomeEvaluation{Result: "failed", CompletedAt: "2026-07-01T00:00:00Z"}, true},
		{"max_iterations_reached terminal", OutcomeEvaluation{Result: "max_iterations_reached", CompletedAt: "2026-07-01T00:00:00Z"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.ev.terminal(); got != tc.want {
				t.Fatalf("terminal() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSessionObservationsMemoryVaultAndOutcomesP53(t *testing.T) {
	fallback := time.Date(2026, 7, 2, 10, 0, 0, 0, time.UTC)
	sess := Session{
		ID:        "sess_123",
		CreatedAt: "not-a-timestamp",
		Resources: []SessionResource{
			{Type: "file", MemoryStoreID: "ignored"},
			{Type: "memory_store", MemoryStoreID: ""},
			{Type: "memory_store", MemoryStoreID: "mem_rw_default", Access: ""},
			{Type: "memory_store", MemoryStoreID: "mem_ro", Access: accessReadOnly},
		},
		VaultIDs: []string{"", "vault_1"},
		Outcomes: []OutcomeEvaluation{
			{OutcomeID: "out_pending", Result: "pending", CompletedAt: ""},
			{OutcomeID: "out_failed", Result: "failed", Iteration: 2, CompletedAt: "2026-07-02T11:00:00Z"},
		},
	}

	obs := sessionObservations(sess, fallback)
	var edges []model.EdgeObservation
	var findings []model.FindingReport
	for _, o := range obs {
		switch v := o.(type) {
		case model.EdgeObservation:
			edges = append(edges, v)
		case model.FindingReport:
			findings = append(findings, v)
		}
	}
	if len(edges) != 3 {
		t.Fatalf("edges len = %d, want 3 (2 memory mounts + 1 vault); edges=%+v", len(edges), edges)
	}
	if edges[0].ResourceRef != "mem_rw_default" || edges[0].Mode != model.ModeReadWrite || !edges[0].ObservedAt.Equal(fallback) {
		t.Fatalf("edge[0] = %+v, want mem_rw_default ModeReadWrite at fallback", edges[0])
	}
	if edges[1].ResourceRef != "mem_ro" || edges[1].Mode != model.ModeRead {
		t.Fatalf("edge[1] = %+v, want mem_ro ModeRead", edges[1])
	}
	if edges[2].ResourceKind != kindVault || edges[2].ResourceRef != "vault_1" || edges[2].Mode != model.ModeRead {
		t.Fatalf("edge[2] = %+v, want vault_1 ModeRead", edges[2])
	}
	if len(findings) != 2 {
		t.Fatalf("findings len = %d, want 2 (1 rw posture + 1 terminal outcome); findings=%+v", len(findings), findings)
	}
	if findings[0].Kind != findingPosture || findings[0].SubjectRef != "mem_rw_default" {
		t.Fatalf("finding[0] = %+v, want memory rw posture finding", findings[0])
	}
}

func TestClientFetchSessionAndActiveSessionsPaginationP53(t *testing.T) {
	var seenPaths []string
	var seenPages []string
	doer := roundTripFuncP53(func(req *http.Request) (*http.Response, error) {
		seenPaths = append(seenPaths, req.URL.Path)
		switch req.URL.Path {
		case "/v1/sessions/sess_1":
			return jsonResponseP53(http.StatusOK, `{"id":"sess_1","status":"running"}`), nil
		case "/v1/sessions":
			if store := req.URL.Query().Get("memory_store_id"); store != "" {
				return jsonResponseP53(http.StatusOK, `{"data":[{"id":"sess_mem","status":"idle"}]}`), nil
			}
			page := req.URL.Query().Get("page")
			seenPages = append(seenPages, page)
			if page == "" {
				return jsonResponseP53(http.StatusOK, `{"data":[{"id":"s1","status":"running"}],"next_page":"cur2"}`), nil
			}
			if page == "cur2" {
				return jsonResponseP53(http.StatusOK, `{"data":[{"id":"s2","status":"idle"}],"next_page":"cur3"}`), nil
			}
			return jsonResponseP53(http.StatusOK, `{"data":[{"id":"s3","status":"rescheduling"}]}`), nil
		default:
			return jsonResponseP53(http.StatusNotFound, `{}`), nil
		}
	})

	cfg := config{
		baseURL:  "https://api.example.test",
		apiKey:   "test-key",
		version:  defaultAnthropicVersion,
		beta:     defaultBetaHeader,
		maxPages: 2,
	}
	c := newClient(cfg, doer)

	got, err := c.fetchSession(context.Background(), "sess_1")
	if err != nil || got.ID != "sess_1" || got.Status != "running" {
		t.Fatalf("fetchSession = (%+v, %v), want sess_1 running", got, err)
	}

	active, err := c.fetchActiveSessions(context.Background())
	if !errors.Is(err, errListPageLimit) {
		t.Fatalf("fetchActiveSessions at maxPages=2 error = %v, want errListPageLimit", err)
	}
	if len(active) != 2 || active[0].ID != "s1" || active[1].ID != "s2" {
		t.Fatalf("fetchActiveSessions capped at maxPages=2 got %+v, want [s1 s2]", active)
	}
	if len(seenPages) != 2 || seenPages[0] != "" || seenPages[1] != "cur2" {
		t.Fatalf("seenPages = %v, want [\"\" \"cur2\"]", seenPages)
	}

	byStore, err := c.fetchSessionsByMemoryStore(context.Background(), "mem_1")
	if err != nil || len(byStore) != 1 || byStore[0].ID != "sess_mem" {
		t.Fatalf("fetchSessionsByMemoryStore = (%+v, %v), want [sess_mem]", byStore, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.fetchActiveSessions(ctx); err == nil {
		t.Fatalf("expected canceled context error from fetchActiveSessions")
	}
}

func TestClientFetchAwaitingConfirmationP53(t *testing.T) {
	cases := []struct {
		name         string
		status       int
		body         string
		wantBlocking int
		wantAwaiting bool
		wantErr      bool
	}{
		{
			name:         "latest status_idle requires_action",
			status:       http.StatusOK,
			body:         `{"data":[{"type":"agent.message"},{"type":"session.status_idle","stop_reason":{"type":"requires_action","event_ids":["ev1","ev2"]}},{"type":"session.status_idle","stop_reason":{"type":"end_turn"}}]}`,
			wantBlocking: 2,
			wantAwaiting: true,
		},
		{
			name:         "latest status_idle supersedes older requires_action",
			status:       http.StatusOK,
			body:         `{"data":[{"type":"session.status_idle","stop_reason":{"type":"end_turn"}},{"type":"session.status_idle","stop_reason":{"type":"requires_action","event_ids":["ev_old"]}}]}`,
			wantBlocking: 0,
			wantAwaiting: false,
		},
		{
			name:         "requires_action with empty event_ids is not awaiting",
			status:       http.StatusOK,
			body:         `{"data":[{"type":"session.status_idle","stop_reason":{"type":"requires_action","event_ids":[]}}]}`,
			wantBlocking: 0,
			wantAwaiting: false,
		},
		{
			name:         "no status_idle event in page",
			status:       http.StatusOK,
			body:         `{"data":[{"type":"agent.message"}]}`,
			wantBlocking: 0,
			wantAwaiting: false,
		},
		{
			name:    "http error",
			status:  http.StatusInternalServerError,
			body:    `{"error":"boom"}`,
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doer := roundTripFuncP53(func(_ *http.Request) (*http.Response, error) {
				return jsonResponseP53(tc.status, tc.body), nil
			})
			c := newClient(config{
				baseURL:  "https://api.example.test",
				apiKey:   "test-key",
				version:  defaultAnthropicVersion,
				beta:     defaultBetaHeader,
				maxPages: 5,
			}, doer)
			n, awaiting, err := c.fetchAwaitingConfirmation(context.Background(), "sess_42")
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if n != tc.wantBlocking || awaiting != tc.wantAwaiting {
				t.Fatalf("got (%d, %v), want (%d, %v)", n, awaiting, tc.wantBlocking, tc.wantAwaiting)
			}
		})
	}
}
