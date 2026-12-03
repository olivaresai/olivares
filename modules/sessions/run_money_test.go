// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// denySpendTo withholds the money permission from the people it names, as a role without
// it does.
type denySpendTo map[string]bool

func (d denySpendTo) Evaluate(_ context.Context, req auth.Request) (auth.Decision, error) {
	if req.Permission == auth.Permission("finops:spend:read") && d[req.Principal.Email] {
		return auth.Decision{Allow: false, Reason: "no money", Class: auth.ClassPolicy}, nil
	}
	return auth.Decision{Allow: true}, nil
}

// costKeys lists the cost fields of a JSON answer, at any depth.
func costKeys(t *testing.T, raw string) []string {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("answer is not JSON: %v: %s", err, raw)
	}
	var found []string
	var walk func(any)
	walk = func(v any) {
		switch t := v.(type) {
		case map[string]any:
			for k, item := range t {
				if k == "cost" || strings.HasPrefix(k, "cost_") {
					found = append(found, k)
				}
				walk(item)
			}
		case []any:
			for _, item := range t {
				walk(item)
			}
		}
	}
	walk(v)
	return found
}

// linkLiveRow makes the observed session row sessionRef belong to the run runRef, as the
// plane's own row of a launched session does.
func linkLiveRow(t *testing.T, h *harness, tenant model.TenantID, sessionRef, runRef string) {
	t.Helper()
	ctx := context.Background()
	if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(liveKind)
		if err != nil {
			return err
		}
		rows, _, err := repo.List(ctx, model.Query{Filters: liveKeyFilters(sessionRef, ""), Limit: 1})
		if err != nil || len(rows) != 1 {
			t.Fatalf("live row %s: %d rows, %v", sessionRef, len(rows), err)
		}
		rows[0][colLiveRunRef] = runRef
		_, err = repo.Update(ctx, rows[0])
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// TestMoney_ACallerWithoutSpendReadSeesNoCostButTheirOwn: every session route that answers
// with what sessions cost gives the cost to a person holding finops:spend:read, and to the
// person who started the session, who reads their own session's tokens and cost in every
// edition, without it. Another person who reads the same session without
// finops:spend:read gets no cost field at all.
func TestMoney_ACallerWithoutSpendReadSeesNoCostButTheirOwn(t *testing.T) {
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()))
	const noMoney, overseerEmail = "no-money@acme.test", "overseer-no-money@acme.test"
	h := newHarnessWithPolicy(t, m, denySpendTo{noMoney: true, overseerEmail: true})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	person := h.userToken(admin, tenant, noMoney, auth.RoleViewer)
	overseer := h.userToken(admin, tenant, overseerEmail, auth.RoleAdmin)
	// In Community a session is its launcher's and a usage total is the caller's own runs:
	// the person without spend read launched the session and the run here, and the
	// administrators read them under Business oversight, one with spend read and one
	// without, so the three callers read the same rows and only the money differs.
	m.rt.SteerOthers = steerOthersLicensed
	m.rt.UsageOfOthers = usageOfOthersLicensed
	m.rt.CostOfOthers = costOfOthersLicensed

	ctx := context.Background()
	if err := m.onEdge(ctx, tenant.String(), sessEdge("sess-1", "file", "/a", sdkmodel.ModeRead, "Read", baseTime)); err != nil {
		t.Fatal(err)
	}
	if err := m.onCost(ctx, tenant.String(), sdkmodel.CostSample{SessionRef: "sess-1", InputTokens: 10, OutputTokens: 3, CostMicroUSD: 5, OccurredAt: baseTime}); err != nil {
		t.Fatal(err)
	}
	seedUsageRuns(t, h, tenant, []model.Record{{colRunUsageModelRef: "m", colRunInputTokens: int64(10), colRunCostMicroUSD: int64(7)}})
	launchedBy(t, h, tenant, person, "run-usage-0000")
	linkLiveRow(t, h, tenant, "sess-1", "run-usage-0000")
	live := h.do("GET", "/v1/m/sessions/live", admin, tenantHdr(tenant))
	items, _ := live.body["items"].([]any)
	if live.code != http.StatusOK || len(items) != 1 {
		t.Fatalf("live = %d %s", live.code, live.raw)
	}
	liveRef, _ := items[0].(map[string]any)["live_ref"].(string)

	for _, path := range []string{
		"/usage?group_by=model", "/runs", "/runs/run-usage-0000",
		"/live", "/live/sess-1", "/live/by-id/" + liveRef,
	} {
		t.Run(path, func(t *testing.T) {
			if strings.HasPrefix(path, "/usage") && !usagePageHeld {
				// The usage page is Engineer's (EDITIONS U2): a build without it refuses every
				// caller alike, naming Engineer, and so reads no money at all.
				for _, token := range []string{admin, person, overseer} {
					if r := h.do("GET", "/v1/m/sessions"+path, token, tenantHdr(tenant)); r.code != http.StatusForbidden || !strings.Contains(r.raw, `"edition":"engineer"`) {
						t.Errorf("/usage in a build without the usage page = %d %s, want 403 naming Engineer", r.code, r.raw)
					}
				}
				return
			}
			if r := h.do("GET", "/v1/m/sessions"+path, admin, tenantHdr(tenant)); r.code != http.StatusOK || len(costKeys(t, r.raw)) == 0 {
				t.Fatalf("with spend read = %d, cost fields %v: %s", r.code, costKeys(t, r.raw), r.raw)
			}
			if r := h.do("GET", "/v1/m/sessions"+path, person, tenantHdr(tenant)); r.code != http.StatusOK || len(costKeys(t, r.raw)) == 0 {
				t.Errorf("the person who started the session, without spend read = %d, cost fields %v: %s", r.code, costKeys(t, r.raw), r.raw)
			}
			r := h.do("GET", "/v1/m/sessions"+path, overseer, tenantHdr(tenant))
			if r.code != http.StatusOK {
				t.Fatalf("another person without spend read = %d %s", r.code, r.raw)
			}
			if keys := costKeys(t, r.raw); len(keys) != 0 {
				t.Errorf("another person without spend read gets %v: %s", keys, r.raw)
			}
		})
	}

	t.Run("/stream", func(t *testing.T) {
		ts := httptest.NewServer(h.srv.Handler())
		defer ts.Close()
		frame := func(token string) string {
			reader, stop := openSSE(t, ts, token, tenant, "")
			defer stop()
			data := make(chan string, 1)
			go func() {
				for {
					line, err := reader.ReadString('\n')
					if err != nil {
						return
					}
					if d, ok := strings.CutPrefix(line, "data: "); ok {
						data <- strings.TrimSpace(d)
						return
					}
				}
			}()
			if err := m.onCost(ctx, tenant.String(), sdkmodel.CostSample{SessionRef: "sess-1", InputTokens: 1, CostMicroUSD: 1, OccurredAt: baseTime.Add(time.Second)}); err != nil {
				t.Fatal(err)
			}
			select {
			case d := <-data:
				return d
			case <-time.After(5 * time.Second):
				t.Fatal("no session frame")
				return ""
			}
		}
		if keys := costKeys(t, frame(admin)); len(keys) == 0 {
			t.Fatal("with spend read the frame carries no cost")
		}
		if got := frame(person); len(costKeys(t, got)) == 0 {
			t.Errorf("the person who started the session, without spend read, gets a frame with no cost: %s", got)
		}
		if got := frame(overseer); len(costKeys(t, got)) != 0 {
			t.Errorf("another person without spend read gets a frame with %v: %s", costKeys(t, got), got)
		}
	})
}

// TestMoney_AttachGivesTheLauncherTheirOwnCost: the attach replay of a session reads whole
// for a caller with finops:spend:read and for the person who started it without it (their
// own session's tokens and cost, in every edition): a Claude Code result's total_cost_usd
// and costUSD, a tool call's own {"cost": 5} argument and a transcript entry's costUSD. No
// one else attaches to it.
func TestMoney_AttachGivesTheLauncherTheirOwnCost(t *testing.T) {
	fr := &fakeRunner{}
	m := New(WithRunner(fr), WithCredentialSource(staticCred()), WithSessionWorkspaceRoot(t.TempDir()))
	const noMoney, overseerEmail = "no-money-attach@acme.test", "overseer-no-money-attach@acme.test"
	h := newHarnessWithPolicy(t, m, denySpendTo{noMoney: true, overseerEmail: true})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme")
	person := h.userToken(admin, tenant, noMoney, auth.RoleEditor)
	overseer := h.userToken(admin, tenant, overseerEmail, auth.RoleAdmin)
	ref := launchHTTPRun(t, h, admin, tenant, map[string]any{"transport": "stream-json", "name": "money-attach"})
	// Nobody reads another person's session content: the administrator launches and
	// attaches first, with spend read; then the person is recorded as the launcher and
	// attaches without it, and reads their own session's cost.
	lr, ok := h.m.rt.getLive(tenant, ref)
	if !ok {
		t.Fatal("expected a live handle")
	}
	toolCall := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"quote","input":{"cost":5,"item":"desk"}}]}}`
	result := `{"type":"result","subtype":"success","total_cost_usd":0.25,"usage":{"input_tokens":10,"output_tokens":3,"cost_usd":0.25},` +
		`"modelUsage":{"claude-opus-5-5":{"inputTokens":10,"outputTokens":3,"costUSD":0.25}}}`
	entry := `{"type":"assistant","costUSD":0.01,"message":{"content":[{"type":"text","text":"done"}]}}`
	for _, line := range []string{toolCall, result, entry} {
		fr.lastProc().out <- OutputFrame{Stream: streamStdout, Data: []byte(line)}
	}
	waitFor(t, "three buffered frames", func() bool { return len(lr.ring.readFrom(0).frames) == 3 })

	ts := httptest.NewServer(h.srv.Handler())
	t.Cleanup(ts.Close)
	lines := func(token string) []map[string]any {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, "GET", ts.URL+"/v1/m/sessions/runs/"+ref+"/attach", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Olivares-Tenant", tenant.String())
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("attach = %d", res.StatusCode)
		}
		var out []map[string]any
		collectSSETimeout(t, res.Body, 5*time.Second, func(evts []sseEvt) bool {
			out = out[:0]
			for _, e := range evts {
				var f attachFrame
				if e.Event != "output" || json.Unmarshal([]byte(e.Data), &f) != nil {
					continue
				}
				var line map[string]any
				if json.Unmarshal([]byte(f.Line), &line) == nil { // a line that is not JSON leaves the count short
					out = append(out, line)
				}
			}
			return len(out) == 3
		})
		if len(out) != 3 {
			t.Fatalf("attach read %d tool lines, want 3", len(out))
		}
		return out
	}
	toolInput := func(line map[string]any) map[string]any {
		content := line["message"].(map[string]any)["content"].([]any)
		return content[0].(map[string]any)["input"].(map[string]any)
	}

	whole := lines(admin)
	if whole[1]["total_cost_usd"] == nil || whole[1]["modelUsage"].(map[string]any)["claude-opus-5-5"].(map[string]any)["costUSD"] == nil {
		t.Fatalf("with spend read the result line lost its cost: %v", whole[1])
	}
	launchedBy(t, h, tenant, person, ref)
	own := lines(person)
	if own[1]["total_cost_usd"] == nil || own[1]["modelUsage"].(map[string]any)["claude-opus-5-5"].(map[string]any)["costUSD"] == nil {
		t.Errorf("the person who started the session, without spend read, lost the result line's cost: %v", own[1])
	}
	if in := toolInput(own[0]); in["cost"] != float64(5) || in["item"] != "desk" {
		t.Errorf("the launcher's tool call input = %v, want {cost: 5, item: desk}", in)
	}
	if own[2]["message"] == nil || own[2]["costUSD"] == nil {
		t.Errorf("the launcher's transcript entry = %v, want its message and its costUSD", own[2])
	}
	// Another person, an administrator without spend read who did not start it, does not
	// attach to it at all: its content is its launcher's.
	req, _ := http.NewRequestWithContext(context.Background(), "GET", ts.URL+"/v1/m/sessions/runs/"+ref+"/attach", nil)
	req.Header.Set("Authorization", "Bearer "+overseer)
	req.Header.Set("X-Olivares-Tenant", tenant.String())
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Errorf("another person attaches to the session = %d, want 404", res.StatusCode)
	}
}
