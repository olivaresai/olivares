// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package paperclip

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

type doerFuncP43 func(*http.Request) (*http.Response, error)

func (f doerFuncP43) Do(req *http.Request) (*http.Response, error) {
	return f(req)
}

type sinkP43 struct {
	obs []model.Observation
}

func (s *sinkP43) Emit(_ context.Context, obs model.Observation) error {
	s.obs = append(s.obs, obs)
	return nil
}

func jsonRespP43(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
}

func TestLoadEstateSortingDedupAndValidationP43(t *testing.T) {
	t.Run("sorts and deduplicates companies and agents", func(t *testing.T) {
		s := New()
		s.baseURL = "https://paperclip.example.test"
		s.doer = doerFuncP43(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Path {
			case "/api/companies":
				return jsonRespP43(http.StatusOK, `[{"id":"co-2","name":"Beta"},{"id":"co-1","name":"Alpha"},{"id":"co-1","name":"AlphaDup"}]`), nil
			case "/api/companies/co-1/agents":
				return jsonRespP43(http.StatusOK, `[{"id":"ag-b","name":"B"},{"id":"ag-a","name":"A"},{"id":"ag-a","name":"ADup"}]`), nil
			case "/api/companies/co-2/agents":
				return jsonRespP43(http.StatusForbidden, `{"error":"denied"}`), nil
			default:
				return jsonRespP43(http.StatusNotFound, `{}`), nil
			}
		})

		views, err := s.loadEstate(context.Background(), s.client(), true)
		if err != nil {
			t.Fatalf("loadEstate tolerate=true: %v", err)
		}
		if len(views) != 2 {
			t.Fatalf("views len = %d, want 2", len(views))
		}
		if views[0].company.ID != "co-1" || views[0].company.Name != "Alpha" || len(views[0].agents) != 2 {
			t.Fatalf("views[0] = %#v", views[0])
		}
		if views[0].agents[0].ID != "ag-a" || views[0].agents[1].ID != "ag-b" {
			t.Fatalf("agents not sorted: %#v", views[0].agents)
		}
		if views[1].company.ID != "co-2" || views[1].agentsErr == nil {
			t.Fatalf("views[1] expected tolerated agentsErr, got %#v", views[1])
		}

		if _, err := s.loadEstate(context.Background(), s.client(), false); err == nil {
			t.Fatalf("loadEstate tolerate=false should fail on 403")
		}
	})

	t.Run("rejects invalid company id and invalid reportsTo", func(t *testing.T) {
		s := New()
		s.baseURL = "https://paperclip.example.test"
		s.doer = doerFuncP43(func(*http.Request) (*http.Response, error) {
			return jsonRespP43(http.StatusOK, `[{"id":"../bad","name":"Bad"}]`), nil
		})
		if _, err := s.loadEstate(context.Background(), s.client(), true); !errors.Is(err, errShape) {
			t.Fatalf("bad company id err = %v, want errShape", err)
		}

		s.doer = doerFuncP43(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path == "/api/companies" {
				return jsonRespP43(http.StatusOK, `[{"id":"co-1","name":"Alpha"}]`), nil
			}
			return jsonRespP43(http.StatusOK, `[{"id":"ag-1","reportsTo":"bad/id"}]`), nil
		})
		if _, err := s.loadEstate(context.Background(), s.client(), true); !errors.Is(err, errShape) {
			t.Fatalf("bad reportsTo err = %v, want errShape", err)
		}
	})
}

func TestEmitCoverageP43(t *testing.T) {
	s := New()
	sink := &sinkP43{}
	at := time.Date(2026, 7, 5, 12, 0, 0, 0, time.UTC)
	co := company{ID: "co-9", Name: "Acme"}

	if err := s.emitCoverage(context.Background(), sink, co, "runs", "runs truncated", at); err != nil {
		t.Fatalf("emitCoverage: %v", err)
	}
	if len(sink.obs) != 1 {
		t.Fatalf("emitted %d obs, want 1", len(sink.obs))
	}
	f, ok := sink.obs[0].(model.FindingReport)
	if !ok {
		t.Fatalf("got %T, want FindingReport", sink.obs[0])
	}
	if f.Kind != "coverage" || f.Severity != model.SeverityInfo || f.SubjectKind != "paperclip.company" || f.SubjectRef != companyRef("co-9") {
		t.Fatalf("coverage finding = %#v", f)
	}
	if f.Title != "runs truncated" || f.DetailHash == "" || !f.OccurredAt.Equal(at) {
		t.Fatalf("coverage metadata = %#v", f)
	}
}

func TestGatherRunsTruncationAndFilteringP43(t *testing.T) {
	at := time.Date(2026, 7, 10, 14, 0, 0, 0, time.UTC)
	co := company{ID: "co-1", Name: "Alpha"}

	t.Run("skips in-flight and today, handles truncation cutoff", func(t *testing.T) {
		s := New()
		s.baseURL = "https://paperclip.example.test"
		s.lookbackDays = 3
		s.maxRuns = 3
		s.doer = doerFuncP43(func(*http.Request) (*http.Response, error) {
			// Oldest day is 2026-07-08, so truncation advances cutoff to 2026-07-09.
			return jsonRespP43(http.StatusOK, `[
				{"agentId":"ag-1","status":"succeeded","startedAt":"2026-07-08T10:00:00Z"},
				{"agentId":"ag-1","status":"succeeded","startedAt":"2026-07-09T11:00:00Z"},
				{"agentId":"ag-1","status":"running","startedAt":"2026-07-09T12:00:00Z"}
			]`), nil
		})
		sink := &sinkP43{}
		if err := s.gatherRuns(context.Background(), s.client(), sink, co, at); err != nil {
			t.Fatalf("gatherRuns: %v", err)
		}
		// Expect 1 coverage finding (runs-truncated) + 1 MetricSample for 2026-07-09 only.
		if len(sink.obs) != 2 {
			t.Fatalf("emitted %d obs, want 2: %#v", len(sink.obs), sink.obs)
		}
		if f, ok := sink.obs[0].(model.FindingReport); !ok || f.Kind != "coverage" || !strings.Contains(f.Title, "truncated") {
			t.Fatalf("first obs = %#v, want truncated coverage finding", sink.obs[0])
		}
		m, ok := sink.obs[1].(model.MetricSample)
		if !ok || m.Name != metricRuns || m.Value != 1 || m.SubjectRef != agentRef("ag-1") {
			t.Fatalf("second obs = %#v", sink.obs[1])
		}
		if !m.OccurredAt.Equal(time.Date(2026, 7, 9, 0, 0, 0, 0, time.UTC)) {
			t.Fatalf("metric day = %v, want 2026-07-09", m.OccurredAt)
		}
	})

	t.Run("rejects finished run without startedAt", func(t *testing.T) {
		s := New()
		s.baseURL = "https://paperclip.example.test"
		s.doer = doerFuncP43(func(*http.Request) (*http.Response, error) {
			return jsonRespP43(http.StatusOK, `[{"agentId":"ag-1","status":"succeeded"}]`), nil
		})
		if err := s.gatherRuns(context.Background(), s.client(), &sinkP43{}, co, at); !errors.Is(err, errShape) {
			t.Fatalf("missing startedAt err = %v, want errShape", err)
		}
	})
}

func TestGatherCostsMergingAndToleratedErrorP43(t *testing.T) {
	at := time.Date(2026, 7, 10, 14, 0, 0, 0, time.UTC)
	co := company{ID: "co-1", Name: "Alpha"}

	t.Run("merges rows and emits CostSample", func(t *testing.T) {
		s := New()
		s.baseURL = "https://paperclip.example.test"
		s.lookbackDays = 1
		s.doer = doerFuncP43(func(*http.Request) (*http.Response, error) {
			return jsonRespP43(http.StatusOK, `[
				{"agentId":"ag-1","provider":"openai","model":"gpt-4o","costCents":1.5,"inputTokens":100,"outputTokens":50},
				{"agentId":"ag-1","provider":"openai","model":"gpt-4o","costCents":2.5,"inputTokens":200,"outputTokens":25}
			]`), nil
		})
		sink := &sinkP43{}
		if err := s.gatherCosts(context.Background(), s.client(), sink, co, at); err != nil {
			t.Fatalf("gatherCosts: %v", err)
		}
		if len(sink.obs) != 1 {
			t.Fatalf("emitted %d obs, want 1", len(sink.obs))
		}
		cs := sink.obs[0].(model.CostSample)
		if cs.InputTokens != 300 || cs.OutputTokens != 75 || cs.CostMicroUSD != 40_000 || cs.CostType != CostType {
			t.Fatalf("CostSample = %#v", cs)
		}
		if cs.WorkspaceRef != companyRef("co-1") || cs.Actor != "agent:"+agentRef("ag-1") {
			t.Fatalf("attribution = (%q, %q)", cs.WorkspaceRef, cs.Actor)
		}
	})

	t.Run("tolerates 404 with coverage finding and fails on 500", func(t *testing.T) {
		s := New()
		s.baseURL = "https://paperclip.example.test"
		s.lookbackDays = 1
		s.doer = doerFuncP43(func(*http.Request) (*http.Response, error) {
			return jsonRespP43(http.StatusNotFound, `{}`), nil
		})
		sink := &sinkP43{}
		if err := s.gatherCosts(context.Background(), s.client(), sink, co, at); err != nil {
			t.Fatalf("gatherCosts 404: %v", err)
		}
		if len(sink.obs) != 1 {
			t.Fatalf("404 emitted %d obs, want 1 coverage finding", len(sink.obs))
		}

		s.doer = doerFuncP43(func(*http.Request) (*http.Response, error) {
			return jsonRespP43(http.StatusInternalServerError, `{}`), nil
		})
		if err := s.gatherCosts(context.Background(), s.client(), &sinkP43{}, co, at); err == nil {
			t.Fatalf("gatherCosts 500 expected error, got nil")
		}
	})
}
