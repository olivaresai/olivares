// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package clauderoutines

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type doerFuncP70 func(*http.Request) (*http.Response, error)

func (f doerFuncP70) Do(req *http.Request) (*http.Response, error) { return f(req) }

type recordSinkP70 struct {
	obs      []model.Observation
	failAt   int // 1-based emit index to fail on; 0 disables
	failWith error
}

func (s *recordSinkP70) Emit(_ context.Context, o model.Observation) error {
	if s.failAt > 0 && len(s.obs)+1 == s.failAt {
		return s.failWith
	}
	s.obs = append(s.obs, o)
	return nil
}

func TestLoadConfigDefaultsAndNonPositiveFallbacksP70(t *testing.T) {
	if _, err := loadConfig(sdk.Config{Settings: map[string]string{cfgAPIKey: "   \t  "}}); err == nil {
		t.Fatal("expected whitespace-only api_key to be rejected")
	}

	c, err := loadConfig(sdk.Config{Settings: map[string]string{
		cfgAPIKey:            "  sk-" + "ant-p70  ",
		cfgBaseURL:           "   ",
		cfgOrganizationID:    "  org_p70  ",
		cfgRefresh:           "-1m",
		cfgMaxCadenceSeconds: "0",
		cfgReviewAfterDays:   "-7",
		cfgMaxPages:          "0",
	}})
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if c.apiKey != "sk-"+"ant-p70" || c.organizationID != "org_p70" {
		t.Errorf("trimmed fields mismatch: apiKey=%q org=%q", c.apiKey, c.organizationID)
	}
	if c.baseURL != defaultBaseURL {
		t.Errorf("baseURL = %q, want %q", c.baseURL, defaultBaseURL)
	}
	if c.refresh != defaultRefresh || c.maxCadenceSeconds != defaultMaxCadenceSeconds ||
		c.reviewAfterDays != defaultReviewAfterDays || c.maxPages != defaultMaxPages {
		t.Errorf("non-positive values did not fall back to defaults: %+v", c)
	}
}

func TestEstimateCronIntervalAndAtoiEdgeCasesP70(t *testing.T) {
	cronCases := []struct {
		expr string
		want int
	}{
		{expr: "*/5 * * * *", want: 300},
		{expr: "0 */2 * * *", want: 7200},
		{expr: "15 * * * *", want: 3600},
		{expr: "*/0 * * * *", want: 0},
		{expr: "*/abc * * * *", want: 0},
		{expr: "1,2 * * * *", want: 0},
		{expr: "0 9 * * *", want: 0},
		{expr: "* * * *", want: 0},
		{expr: "", want: 0},
	}
	for _, tc := range cronCases {
		if got := estimateCronInterval(tc.expr); got != tc.want {
			t.Errorf("estimateCronInterval(%q) = %d, want %d", tc.expr, got, tc.want)
		}
	}

	if got := atoi("42"); got != 42 {
		t.Errorf("atoi(42) = %d, want 42", got)
	}
	if got := atoi("12x"); got != 0 {
		t.Errorf("atoi(12x) = %d, want 0", got)
	}
	if got := atoi(""); got != 0 {
		t.Errorf("atoi('') = %d, want 0", got)
	}
}

func TestRoutineEdgeAndFindingsBoundaryConditionsP70(t *testing.T) {
	at := time.Date(2026, time.November, 15, 12, 0, 0, 0, time.UTC)

	edge := routineEdge(trigger{ID: "trig_1", Name: "   ", CreatedAt: "not-a-time"}, "", at)
	if edge.OriginRef != "organization" {
		t.Errorf("empty org fallback = %q, want organization", edge.OriginRef)
	}
	if !edge.ObservedAt.Equal(at) {
		t.Errorf("invalid CreatedAt fallback = %v, want %v", edge.ObservedAt, at)
	}
	if edge.ToolRef != "trig_1" {
		t.Errorf("blank name ToolRef = %q, want trig_1", edge.ToolRef)
	}

	// Cadence boundary: interval == maxCadenceSeconds is compliant; below raises finding.
	atFloor := trigger{ID: "trig_2", Name: "hourly", Enabled: true, CronExpression: "0 * * * *"}
	if _, ok := cadenceFinding(atFloor, 3600, at); ok {
		t.Errorf("interval equal to floor should not trigger cadenceFinding")
	}
	if f, ok := cadenceFinding(atFloor, 3601, at); !ok || f.Severity != model.SeverityHigh {
		t.Errorf("interval below floor should trigger HIGH cadenceFinding: ok=%v f=%+v", ok, f)
	}

	// Review boundary: exact 30-day age triggers; ended trigger does not.
	exact30 := trigger{
		ID:        "trig_3",
		Name:      "old-routine",
		Enabled:   true,
		CreatedAt: at.Add(-30 * 24 * time.Hour).Format(time.RFC3339),
	}
	if f, ok := reviewFinding(exact30, 30, at); !ok || f.Severity != model.SeverityMedium {
		t.Errorf("exact threshold age should trigger MEDIUM reviewFinding: ok=%v f=%+v", ok, f)
	}
	exact30.EndedReason = "completed"
	if _, ok := reviewFinding(exact30, 30, at); ok {
		t.Errorf("ended trigger must not trigger reviewFinding")
	}

	// Name finding triggers on whitespace-only name.
	if f, ok := nameFinding(trigger{ID: "trig_4", Name: " \t "}, at); !ok || f.Severity != model.SeverityLow {
		t.Errorf("whitespace-only name should trigger LOW nameFinding: ok=%v f=%+v", ok, f)
	}
}

func TestFetchTriggersPaginationMaxPagesAndContextCancelP70(t *testing.T) {
	calls := 0
	var seenKey string
	cl := newClient(config{
		apiKey:   "sk-" + "ant-page",
		baseURL:  "https://api.example.test",
		maxPages: 2,
	}, doerFuncP70(func(req *http.Request) (*http.Response, error) {
		calls++
		seenKey = req.Header.Get("x-api-key")
		var body string
		switch calls {
		case 1:
			body = `{"triggers":[{"id":"t1","enabled":true}],"next_cursor":"c2"}`
		case 2:
			body = `{"triggers":[{"id":"t2","enabled":true}],"next_cursor":"c3"}`
		default:
			t.Errorf("exceeded maxPages=2 with call %d", calls)
			body = `{"triggers":[]}`
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	}))

	got, err := cl.fetchTriggers(context.Background())
	if err != nil {
		t.Fatalf("fetchTriggers: %v", err)
	}
	if seenKey != "sk-"+"ant-page" {
		t.Errorf("x-api-key = %q, want sk-"+"ant-page", seenKey)
	}
	if calls != 2 || len(got) != 2 {
		t.Errorf("calls=%d len(got)=%d, want 2 and 2", calls, len(got))
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := cl.fetchTriggers(canceled); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled fetchTriggers err = %v, want context.Canceled", err)
	}
}

func TestRefreshOnceSinkStopAndDegradeSelfAuditP70(t *testing.T) {
	at := time.Date(2026, time.November, 20, 15, 0, 0, 0, time.UTC)
	oldCreated := at.Add(-45 * 24 * time.Hour).Format(time.RFC3339)

	// Trigger qualifying for edge + cadence + review + name = 4 observations.
	payload := `{"triggers":[{"id":"trig_all","name":"","cron_expression":"*/5 * * * *","enabled":true,"created_at":"` + oldCreated + `"}]}`
	s := New()
	s.now = func() time.Time { return at }
	s.doer = doerFuncP70(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(payload)),
		}, nil
	})
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgAPIKey:         "sk-" + "ant-test",
		cfgBaseURL:        "https://api.example.test",
		cfgOrganizationID: "org_p70",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	fullSink := &recordSinkP70{}
	s.refreshOnce(context.Background(), fullSink)
	if len(fullSink.obs) != 4 {
		t.Fatalf("expected 4 observations (edge + 3 findings), got %d", len(fullSink.obs))
	}

	// Sink failing on the 2nd emit stops further emission for that trigger.
	stopSink := &recordSinkP70{failAt: 2, failWith: errors.New("sink closed")}
	s.refreshOnce(context.Background(), stopSink)
	if len(stopSink.obs) != 1 {
		t.Errorf("expected early stop after 1st emit, got %d", len(stopSink.obs))
	}

	// Fetch error degrades to a self_audit finding rather than silence.
	sErr := New()
	sErr.now = func() time.Time { return at }
	sErr.doer = doerFuncP70(func(req *http.Request) (*http.Response, error) {
		return nil, errors.New("upstream timeout")
	})
	if err := sErr.Open(context.Background(), sdk.Config{Settings: map[string]string{
		cfgAPIKey:  "sk-" + "ant-test",
		cfgBaseURL: "https://api.example.test",
	}}); err != nil {
		t.Fatalf("Open sErr: %v", err)
	}
	degradeSink := &recordSinkP70{}
	sErr.refreshOnce(context.Background(), degradeSink)
	if len(degradeSink.obs) != 1 {
		t.Fatalf("expected 1 self_audit finding, got %d", len(degradeSink.obs))
	}
	f, ok := degradeSink.obs[0].(model.FindingReport)
	if !ok || f.Kind != findingSelfAudit || f.SubjectKind != connectorSubject || f.SubjectRef != "triggers" {
		t.Errorf("unexpected degrade observation: %+v", degradeSink.obs[0])
	}
}
