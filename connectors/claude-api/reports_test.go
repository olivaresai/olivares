// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claudeapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

// replyDoer answers each request with what the test decides and keeps the requests.
type replyDoer struct {
	reply func(path string, q url.Values) (int, string)
	reqs  []*http.Request
}

func (d *replyDoer) Do(req *http.Request) (*http.Response, error) {
	d.reqs = append(d.reqs, req)
	status, body := d.reply(req.URL.Path, req.URL.Query())
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
}

func openReply(t *testing.T, now time.Time, settings map[string]string, reply func(string, url.Values) (int, string)) (*Source, *replyDoer) {
	t.Helper()
	doer := &replyDoer{reply: reply}
	s := New()
	s.doer = doer
	s.now = func() time.Time { return now }
	settings["admin_key"] = "sk-ant-admin-test"
	if err := s.Open(context.Background(), sdk.Config{Settings: settings}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	return s, doer
}

func costsOf(sink *captureSink) []model.CostSample {
	var out []model.CostSample
	for _, o := range sink.obs {
		if cs, ok := o.(model.CostSample); ok {
			out = append(out, cs)
		}
	}
	return out
}

// TestGatherCost_AddsUpTheRowsOfOneModel: cost_report has a row for each kind of token.
// They are the same model, day and workspace, so they are one amount for a consumer that
// keeps one value for each.
func TestGatherCost_AddsUpTheRowsOfOneModel(t *testing.T) {
	row := func(amount, tokenType, geo string) string {
		return `{"amount":"` + amount + `","currency":"USD","workspace_id":"wrkspc_01","model":"claude-sonnet-4-6","service_tier":"standard","cost_type":"tokens","token_type":"` + tokenType + `","context_window":"0-200k","inference_geo":"` + geo + `"}`
	}
	s, _ := openReply(t, fixedClock(), map[string]string{}, func(_ string, q url.Values) (int, string) {
		if q.Get("page") == "" {
			return 200, `{"data":[{"starting_at":"2026-06-01T00:00:00Z","results":[` +
				row("100", "uncached_input_tokens", "global") + "," + row("700.5", "output_tokens", "global") + "," + row("9", "output_tokens", "us") +
				`]}],"has_more":true,"next_page":"p2"}`
		}
		return 200, `{"data":[{"starting_at":"2026-06-01T00:00:00Z","results":[` + row("20", "cache_read_input_tokens", "global") +
			`]},{"starting_at":"2026-06-02T00:00:00Z","results":[` + row("3", "output_tokens", "global") + `]}],"has_more":false}`
	})
	sink := &captureSink{}
	if err := s.gatherCost(context.Background(), sink); err != nil {
		t.Fatal(err)
	}
	var got []int64
	for _, cs := range costsOf(sink) {
		got = append(got, cs.CostMicroUSD)
	}
	// 100 + 700.5 + 20 cents; then the other geo; then the next day.
	if want := []int64{8_205_000, 90_000, 30_000}; !reflect.DeepEqual(got, want) {
		t.Fatalf("billed amounts = %v, want %v", got, want)
	}
}

// TestReports_AskForWholeBucketsAndTheWorkspace: a window that starts inside a bucket
// asks for that bucket from its start, and the filter has the documented name.
func TestReports_AskForWholeBucketsAndTheWorkspace(t *testing.T) {
	now := time.Date(2026, 6, 2, 15, 42, 7, 0, time.UTC)
	for width, want := range map[string]string{
		"1d": "2026-06-01T00:00:00Z", "1h": "2026-06-01T15:00:00Z", "1m": "2026-06-01T15:42:00Z",
	} {
		s, doer := openReply(t, now, map[string]string{"bucket_width": width, "workspace_id": "wrkspc_01"},
			func(string, url.Values) (int, string) { return 200, `{"data":[],"has_more":false}` })
		if err := s.gatherUsage(context.Background(), &captureSink{}); err != nil {
			t.Fatal(err)
		}
		if err := s.gatherCost(context.Background(), &captureSink{}); err != nil {
			t.Fatal(err)
		}
		usage, cost := doer.reqs[0].URL.Query(), doer.reqs[1].URL.Query()
		if got := usage.Get("starting_at"); got != want {
			t.Errorf("%s: usage starting_at = %q, want %q", width, got, want)
		}
		if usage.Get("workspace_ids[]") != "wrkspc_01" || usage.Has("workspace_id") {
			t.Errorf("%s: usage query = %v, want workspace_ids[]", width, usage)
		}
		if got := cost.Get("starting_at"); got != "2026-05-31T00:00:00Z" {
			t.Errorf("%s: cost starting_at = %q, want the start of its day", width, got)
		}
	}
}

// TestReports_SayThatMaxPagesCutThem: a report that did not fit is not silent.
func TestReports_SayThatMaxPagesCutThem(t *testing.T) {
	s, _ := openReply(t, fixedClock(), map[string]string{"max_pages": "2"},
		func(string, url.Values) (int, string) { return 200, `{"data":[],"has_more":true,"next_page":"more"}` })
	for name, gather := range map[string]func(context.Context, sdk.Sink) error{
		usageReportPath: s.gatherUsage,
		costReportPath:  s.gatherCost,
	} {
		sink := &captureSink{}
		if err := gather(context.Background(), sink); err != nil {
			t.Fatal(err)
		}
		if len(sink.obs) != 1 {
			t.Fatalf("%s: %d observations, want the one finding", name, len(sink.obs))
		}
		f, ok := sink.obs[0].(model.FindingReport)
		if !ok || f.SubjectRef != name || !strings.Contains(f.Title, "max_pages") {
			t.Errorf("%s: finding = %+v", name, sink.obs[0])
		}
	}
}

// TestGatherClaudeCode_AddsUpAnActorAndReadsYesterday: an actor has a record for each
// terminal and customer type, and the last hour of a day arrives on the next one.
func TestGatherClaudeCode_AddsUpAnActorAndReadsYesterday(t *testing.T) {
	rec := func(customer, terminal, cents string, sessions, input string) string {
		return `{"date":"2026-06-02T00:00:00Z","customer_type":"` + customer + `","terminal_type":"` + terminal +
			`","actor":{"type":"user_actor","email_address":"dev@example.com"},"core_metrics":{"num_sessions":` + sessions +
			`,"lines_of_code":{"added":10,"removed":1}},"tool_actions":{"edit_tool":{"accepted":2,"rejected":1}},"model_breakdown":[{"model":"claude-sonnet-4-6","tokens":{"input":` + input +
			`,"output":5,"cache_read":0,"cache_creation":0},"estimated_cost":{"amount":` + cents + `,"currency":"USD"}}]}`
	}
	s, doer := openReply(t, fixedClock(), map[string]string{"claude_code": "true"}, func(_ string, q url.Values) (int, string) {
		if q.Get("starting_at") == "2026-06-01" {
			return 200, `{"data":[` + strings.ReplaceAll(rec("subscription", "vscode", "7", "1", "1"), "2026-06-02", "2026-06-01") + `],"has_more":false}`
		}
		return 200, `{"data":[` + rec("subscription", "vscode", "100.5", "3", "1000") + "," + rec("subscription", "tmux", "50", "2", "200") + "," + rec("api", "tmux", "900", "4", "4000") + `],"has_more":false}`
	})
	sink := &captureSink{}
	if err := s.gatherClaudeCode(context.Background(), sink); err != nil {
		t.Fatal(err)
	}
	if len(doer.reqs) != 2 {
		t.Fatalf("requests = %d, want one for each day", len(doer.reqs))
	}

	costs := costsOf(sink)
	if len(costs) != 2 {
		t.Fatalf("cost samples = %d, want one for each day", len(costs))
	}
	if y := costs[0]; y.CostMicroUSD != 70_000 || y.OccurredAt.Format(claudeCodeDateLayout) != "2026-06-01" {
		t.Errorf("yesterday's cost = %+v", y)
	}
	// Both subscription records, and not the one billed to an API key.
	if d := costs[1]; d.CostMicroUSD != 1_505_000 || d.InputTokens != 1200 || d.OutputTokens != 10 {
		t.Errorf("today's cost = %+v, want 1505000 with 1200 in and 10 out", d)
	}

	got := map[string]int64{}
	for _, o := range sink.obs {
		if ms, ok := o.(model.MetricSample); ok && ms.OccurredAt.Equal(fixedClock()) {
			key := ms.Name + "/" + ms.Dimensions["type"] + ms.Dimensions["tool"] + ms.Dimensions["decision"]
			if _, twice := got[key]; twice {
				t.Errorf("%s emitted twice for one developer and day", key)
			}
			got[key] = ms.Value
		}
	}
	for key, want := range map[string]int64{
		metricSessionCount + "/":               9,
		metricLinesOfCode + "/added":           30,
		metricCodeEditDecision + "/Editaccept": 6,
		metricTokenUsage + "/input":            5200,
	} {
		if got[key] != want {
			t.Errorf("%s = %d, want %d", key, got[key], want)
		}
	}
}

// TestModelCapabilities_DocumentedShape reads the objects of /v1/models, and never loses
// a model to a capability of a shape it does not know.
func TestModelCapabilities_DocumentedShape(t *testing.T) {
	var got modelsResponse
	err := json.Unmarshal([]byte(`{"data":[
		{"id":"documented","capabilities":{
			"batch":{"supported":true},"structured_outputs":{"supported":false},
			"effort":{"supported":true,"max":{"supported":true},"high":{"supported":true},"low":{"supported":true},"medium":{"supported":true},"xhigh":null},
			"thinking":{"supported":true,"types":{"adaptive":{"supported":true},"enabled":{"supported":false}}},
			"context_management":{"supported":true,"clear_tool_uses_20250919":{"supported":true},"clear_thinking_20251015":{"supported":true},"compact_20260112":null}}},
		{"id":"unknown","capabilities":{"batch":"yes","effort":7,"thinking":{"types":[1]},"context_management":null}},
		{"id":"none","capabilities":null}]}`), &got)
	if err != nil {
		t.Fatalf("the list must not fail to decode: %v", err)
	}
	if len(got.Data) != 3 {
		t.Fatalf("models = %d, want 3", len(got.Data))
	}
	want := modelCapsWire{
		Batch:             true,
		Effort:            supportedListWire{"low", "medium", "high", "max"},
		Thinking:          supportedListWire{"adaptive"},
		ContextManagement: supportedListWire{"clear_thinking_20251015", "clear_tool_uses_20250919"},
	}
	if c := got.Data[0].Capabilities; c == nil || !reflect.DeepEqual(*c, want) {
		t.Errorf("capabilities = %+v, want %+v", c, want)
	}
	if c := got.Data[1].Capabilities; c == nil || bool(c.Batch) || len(c.Effort)+len(c.Thinking)+len(c.ContextManagement) != 0 {
		t.Errorf("unknown shapes = %+v, want nothing reported", c)
	}
	if got.Data[2].Capabilities != nil {
		t.Error("null capabilities must stay not reported")
	}
}

// TestSnapshot_AdminKeyRefusedByModels: /v1/models wants a workspace's key. An Admin key
// still gives the inventory it is for; any other failure is still a failure.
func TestSnapshot_AdminKeyRefusedByModels(t *testing.T) {
	for status, wantErr := range map[int]bool{401: false, 403: false, 500: true} {
		s, _ := openReply(t, fixedClock(), map[string]string{}, func(path string, q url.Values) (int, string) {
			switch path {
			case "/v1/models":
				return status, `{"type":"error","error":{"type":"authentication_error","message":"no"}}`
			case "/v1/organizations/api_keys":
				return 200, `{"data":[{"id":"apikey_1","status":"active","scope":{"type":"workspace","workspace_id":"wrkspc_9"}}],"has_more":false}`
			case externalKeysPath:
				if q.Get("page") == "" {
					return 200, `{"data":[{"id":"ekey_1","display_name":null,"attachment":{"type":"unattached"},"provider_config":{"type":"gcp"}}],"next_page":"p2"}`
				}
				return 200, `{"data":[{"id":"ekey_2","attachment":{"type":"attached"},"provider_config":{"type":"azure"}}],"next_page":null}`
			case rateLimitsPath:
				return 200, `{"data":[{"type":"rate_limit","group":{"type":"batch"},"limits":[]}],"next_page":null}`
			}
			return 200, `{"data":[],"has_more":false}`
		})
		cat, err := s.Snapshot(context.Background())
		if wantErr {
			if err == nil {
				t.Errorf("status %d: Snapshot succeeded, want the error", status)
			}
			continue
		}
		if err != nil {
			t.Errorf("status %d: Snapshot: %v", status, err)
			continue
		}
		if len(cat.Models) != len(declaredModelIDs) {
			t.Errorf("status %d: models = %d, want the declared ones", status, len(cat.Models))
		}
		if len(cat.Keys) != 1 || cat.Keys[0].WorkspaceRef != "wrkspc_9" {
			t.Errorf("status %d: keys = %+v", status, cat.Keys)
		}
		if len(cat.ExternalKeys) != 2 || cat.ExternalKeys[0].InUse || !cat.ExternalKeys[1].InUse || cat.ExternalKeys[1].Provider != "azure" {
			t.Errorf("status %d: external keys = %+v, want both pages", status, cat.ExternalKeys)
		}
		if len(cat.RateLimits) != 1 || cat.RateLimits[0].GroupType != "batch" {
			t.Errorf("status %d: rate limits = %+v", status, cat.RateLimits)
		}
	}
}
