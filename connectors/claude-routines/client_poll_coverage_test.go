// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package clauderoutines

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type covDoerFunc func(*http.Request) (*http.Response, error)

func (f covDoerFunc) Do(r *http.Request) (*http.Response, error) { return f(r) }

type covSink struct {
	mu      sync.Mutex
	obs     []model.Observation
	onEmit  func(model.Observation) error
	emitErr error
}

func (s *covSink) Emit(_ context.Context, o model.Observation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.onEmit != nil {
		if err := s.onEmit(o); err != nil {
			return err
		}
	}
	if s.emitErr != nil {
		return s.emitErr
	}
	s.obs = append(s.obs, o)
	return nil
}

func covJSONResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestCoverage_ClaudeRoutinesSourceLifecycle(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name || d.Type != sdk.TypeSource || d.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected descriptor: %+v", d)
	}
	if s.clock().IsZero() {
		t.Error("default clock must return non-zero time")
	}
	fixed := time.Date(2026, 7, 1, 9, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return fixed }
	if !s.clock().Equal(fixed) {
		t.Errorf("clock = %v, want %v", s.clock(), fixed)
	}
	if err := s.Open(context.Background(), sdk.Config{}); err == nil {
		t.Error("Open without api_key must fail")
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgAPIKey: "sk-" + "ant-test-key",
	}}); err != nil {
		t.Fatalf("Open with api_key: %v", err)
	}
	if s.cl == nil {
		t.Fatal("Open must initialize client")
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close: %v", err)
	}
}

func TestCoverage_ClaudeRoutinesFetchTriggersPaginationAndBounds(t *testing.T) {
	var calls int
	var seenCursors []string
	var seenAPIKey string
	doer := covDoerFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		seenAPIKey = r.Header.Get("x-api-key")
		seenCursors = append(seenCursors, r.URL.Query().Get("cursor"))
		if calls == 1 {
			return covJSONResp(http.StatusOK, `{"triggers":[{"id":"trig_1","name":"Hourly","enabled":true}],"next_cursor":"cur_2"}`), nil
		}
		return covJSONResp(http.StatusOK, `{"triggers":[{"id":"trig_2","name":"Daily","enabled":true}],"next_cursor":""}`), nil
	})
	cl := newClient(config{
		apiKey:   "sk-" + "ant-page-test",
		baseURL:  "https://api.example.test",
		maxPages: 5,
	}, doer)

	got, err := cl.fetchTriggers(context.Background())
	if err != nil {
		t.Fatalf("fetchTriggers: %v", err)
	}
	if len(got) != 2 || got[0].ID != "trig_1" || got[1].ID != "trig_2" {
		t.Fatalf("triggers = %+v", got)
	}
	if seenAPIKey != "sk-"+"ant-page-test" {
		t.Errorf("x-api-key = %q", seenAPIKey)
	}
	if len(seenCursors) != 2 || seenCursors[0] != "" || seenCursors[1] != "cur_2" {
		t.Errorf("cursors = %v", seenCursors)
	}

	// Respect maxPages safety bound even if server always returns next_cursor.
	bounded := newClient(config{
		apiKey:   "sk-" + "ant-bound",
		baseURL:  "https://api.example.test",
		maxPages: 1,
	}, covDoerFunc(func(r *http.Request) (*http.Response, error) {
		return covJSONResp(http.StatusOK, `{"triggers":[{"id":"trig_a"}],"next_cursor":"more"}`), nil
	}))
	gotBounded, err := bounded.fetchTriggers(context.Background())
	if err != nil {
		t.Fatalf("bounded fetchTriggers: %v", err)
	}
	if len(gotBounded) != 1 {
		t.Errorf("len(gotBounded) = %d, want 1", len(gotBounded))
	}

	// Canceled context stops immediately.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := bounded.fetchTriggers(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled fetchTriggers err = %v, want context.Canceled", err)
	}
}

func TestCoverage_ClaudeRoutinesRefreshOnceAndDegrade(t *testing.T) {
	now := time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)

	// Happy path: routine triggers edge + cadence + review + anonymous name findings.
	s := New()
	s.now = func() time.Time { return now }
	s.doer = covDoerFunc(func(r *http.Request) (*http.Response, error) {
		return covJSONResp(http.StatusOK, `{
			"triggers": [{
				"id": "trig_fast",
				"name": "",
				"cron_expression": "*/5 * * * *",
				"enabled": true,
				"created_at": "2026-01-01T00:00:00Z",
				"prompt": "sensitive prompt body"
			}]
		}`), nil
	})
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgAPIKey:         "sk-" + "ant-test",
		cfgBaseURL:        "https://api.example.test",
		cfgOrganizationID: "org_42",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	sink := &covSink{}
	s.refreshOnce(context.Background(), sink)
	if len(sink.obs) < 2 {
		t.Fatalf("expected edge and governance findings, got %d observations", len(sink.obs))
	}
	if _, ok := sink.obs[0].(model.EdgeObservation); !ok {
		t.Errorf("first observation = %T, want EdgeObservation", sink.obs[0])
	}

	// Sink error short-circuits emit cleanly.
	errSink := &covSink{emitErr: errors.New("sink closed")}
	if s.emit(context.Background(), errSink, model.FindingReport{}) {
		t.Error("emit must return false when sink fails")
	}

	// HTTP error degrades to a self_audit finding instead of silence.
	sErr := New()
	sErr.now = func() time.Time { return now }
	sErr.doer = covDoerFunc(func(r *http.Request) (*http.Response, error) {
		return covJSONResp(http.StatusInternalServerError, `{"error":"boom"}`), nil
	})
	if err := sErr.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgAPIKey:  "sk-" + "ant-test",
		cfgBaseURL: "https://api.example.test",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	degradeSink := &covSink{}
	sErr.refreshOnce(context.Background(), degradeSink)
	if len(degradeSink.obs) != 1 {
		t.Fatalf("expected 1 degrade finding, got %d", len(degradeSink.obs))
	}
	f, ok := degradeSink.obs[0].(model.FindingReport)
	if !ok || f.Kind != findingSelfAudit || f.SubjectKind != connectorSubject || f.SubjectRef != "triggers" {
		t.Errorf("unexpected degrade finding: %+v", degradeSink.obs[0])
	}
}

func TestCoverage_ClaudeRoutinesGatherStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	s := New()
	s.now = func() time.Time { return time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC) }
	s.doer = covDoerFunc(func(r *http.Request) (*http.Response, error) {
		return covJSONResp(http.StatusOK, `{"triggers":[{"id":"trig_1","name":"Nightly","enabled":true,"created_at":"2026-07-10T00:00:00Z"}]}`), nil
	})
	if err := s.Open(ctx, sdk.Config{Settings: map[string]string{
		cfgAPIKey:  "sk-" + "ant-test",
		cfgBaseURL: "https://api.example.test",
		cfgRefresh: "1h",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	sink := &covSink{
		onEmit: func(model.Observation) error {
			cancel()
			return nil
		},
	}
	err := s.Gather(ctx, sink)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Gather err = %v, want context.Canceled", err)
	}
	if len(sink.obs) != 1 {
		t.Errorf("expected 1 emitted observation before cancel, got %d", len(sink.obs))
	}
}
