// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

func TestComputeWindowPaceClassifiesBurnRateVsElapsedFraction(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	// 2.5 hours remaining in a 5-hour window => 50% elapsed.
	halfFiveHour := now.Add(150 * time.Minute)
	// 3.5 days remaining in a 7-day window => 50% elapsed.
	halfWeek := now.Add(84 * time.Hour)
	// Far future (> 7 days) => unknown pace below 100%.
	farFuture := now.Add(365 * 24 * time.Hour)

	cases := []struct {
		name     string
		window   string
		percent  float64
		resetsAt *time.Time
		wantPace string
	}{
		{"on track 5h", "five_hour", 52, &halfFiveHour, PaceOnTrack},
		{"ahead of pace 5h", "five_hour", 75, &halfFiveHour, PaceAhead},
		{"under pace 5h", "five_hour", 25, &halfFiveHour, PaceUnder},
		{"at limit 5h", "five_hour", 100, &halfFiveHour, PaceAtLimit},
		{"ahead of pace weekly", "seven_day", 68, &halfWeek, PaceAhead},
		{"on track weekly", "seven_day", 45, &halfWeek, PaceOnTrack},
		{"far future reset stays unknown", "five_hour", 40, &farFuture, PaceUnknown},
		{"missing reset stays unknown", "five_hour", 40, nil, PaceUnknown},
		{"at limit without reset is at_limit", "seven_day", 100, nil, PaceAtLimit},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pace, _, _ := ComputeWindowPace(tc.window, "", tc.percent, tc.resetsAt, now)
			if pace != tc.wantPace {
				t.Fatalf("ComputeWindowPace(%s, %v) = %q, want %q", tc.window, tc.percent, pace, tc.wantPace)
			}
		})
	}
}

func TestAntigravityGrokAndCursorQuotaWindowsPaceAndUnreportedFallback(t *testing.T) {
	_, m, home := newProvidersServer(t)
	ctx := context.Background()
	tenant := model.TenantID(filepath.Base(home))

	// 1. Prepare signed-in account homes for Antigravity, Grok, and Cursor with NO quota telemetry yet.
	agyCfg := filepath.Join(home, "antigravity", "ppf_agy", ".gemini")
	if err := os.MkdirAll(filepath.Join(agyCfg, "antigravity-acp"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agyCfg, "antigravity-acp", "settings.json"), []byte(`{"auth":{"type":"oauth-personal"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agyCfg, "antigravity-acp", "acp_token.json"), []byte(`{"access_token":"tok_never_read"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	grokCfg := filepath.Join(home, "grok", "ppf_grok", ".grok")
	if err := os.MkdirAll(grokCfg, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(grokCfg, "auth.json"), []byte(`{"session":"secret_never_opened"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	cursorHome := filepath.Join(home, "cursor", "ppf_cur")
	cursorCfg := filepath.Join(cursorHome, ".cursor")
	if err := os.MkdirAll(cursorCfg, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cursorHome, ".config", "cursor"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cursorHome, ".config", "cursor", "auth.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Unreported check: signed-in accounts with no quota telemetry return Status="unreported" without error
	// and never fabricate 0% utilization.
	for _, c := range []struct{ driver, ref string }{
		{"antigravity", "ppf_agy"},
		{"grok", "ppf_grok"},
		{"cursor", "ppf_cur"},
	} {
		rep := m.AccountQuotaReport(ctx, tenant, c.driver, c.ref, true)
		if rep.Status != QuotaStatusUnreported || len(rep.Windows) != 0 {
			t.Fatalf("%s unreported quota report = %+v, want status=%q with 0 windows", c.driver, rep, QuotaStatusUnreported)
		}
		if got := m.AccountUsage(ctx, tenant, c.driver, c.ref, true); len(got) != 0 {
			t.Fatalf("%s unreported AccountUsage = %+v, want empty", c.driver, got)
		}
	}

	// Neither Grok nor Antigravity spawned a binary during AccountUsage / AccountQuotaReport.
	for _, binName := range []string{"grok", "antigravity"} {
		runsFile := filepath.Join(filepath.Dir(m.program(binName)), binName+".runs")
		if _, err := os.Stat(runsFile); err == nil {
			t.Fatalf("%s subprocess was spawned during AccountUsage/AccountQuotaReport", binName)
		}
	}

	// Signed-out account returns Status="unknown".
	if rep := m.AccountQuotaReport(ctx, tenant, "antigravity", "ppf_absent", true); rep.Status != QuotaStatusUnknown {
		t.Fatalf("signed-out antigravity status = %q, want %q", rep.Status, QuotaStatusUnknown)
	}

	// 2. Emit proxy rate-limit headers for Antigravity and Grok, and local quota JSON for Cursor.
	now := time.Now().UTC()
	reset5h := now.Add(150 * time.Minute).Format(time.RFC3339) // 50% elapsed of 5h
	reset7d := now.Add(84 * time.Hour).Format(time.RFC3339)    // 50% elapsed of 7d

	agyHeaders := http.Header{}
	agyHeaders.Set("X-Goog-Quota-Plan", "gemini-ultra")
	agyHeaders.Set("X-Goog-Quota-5h-Utilization", "0.75") // 75% vs 50% elapsed => ahead_of_pace
	agyHeaders.Set("X-Goog-Quota-5h-Reset", reset5h)
	agyHeaders.Set("X-Goog-Quota-7d-Utilization", "0.48") // 48% vs 50% elapsed => on_track
	agyHeaders.Set("X-Goog-Quota-7d-Reset", reset7d)
	if !m.RecordQuotaHeaders("antigravity", agyCfg, agyHeaders, nil, now) {
		t.Fatal("RecordQuotaHeaders(antigravity) returned false")
	}

	grokHeaders := http.Header{}
	grokHeaders.Set("X-Grok-Plan", "supergrok")
	grokHeaders.Set("X-Grok-Ratelimit-5h-Limit", "200")
	grokHeaders.Set("X-Grok-Ratelimit-5h-Remaining", "0") // 100% => at_limit
	grokHeaders.Set("X-Grok-Ratelimit-5h-Reset", reset5h)
	grokHeaders.Set("X-Grok-Ratelimit-7d-Percent", "20") // 20% vs 50% elapsed => under_pace
	grokHeaders.Set("X-Grok-Ratelimit-7d-Reset", reset7d)
	if !m.RecordQuotaHeaders("grok", grokCfg, grokHeaders, nil, now) {
		t.Fatal("RecordQuotaHeaders(grok) returned false")
	}

	cursorDoc := `{
		"plan": "cursor-pro",
		"five_hour": {"percent": 50, "resets_at": "` + reset5h + `"},
		"seven_day": {"percent": 82, "resets_at": "` + reset7d + `"}
	}`
	if err := os.WriteFile(filepath.Join(cursorCfg, "quota.json"), []byte(cursorDoc), 0o600); err != nil {
		t.Fatal(err)
	}
	ageProviders(m)

	// Verify Antigravity AccountUsage, AccountPlan, and AccountQuotaReport pace.
	if gotPlan := m.AccountPlan(ctx, tenant, "antigravity", "ppf_agy", true); gotPlan != "gemini-ultra" {
		t.Fatalf("antigravity plan = %q, want gemini-ultra", gotPlan)
	}
	agyRep := m.AccountQuotaReport(ctx, tenant, "antigravity", "ppf_agy", true)
	if agyRep.Status != QuotaStatusReported || len(agyRep.Windows) != 2 {
		t.Fatalf("antigravity report = %+v", agyRep)
	}
	if agyRep.Windows[0].Window != "five_hour" || agyRep.Windows[0].Percent != 75 || agyRep.Windows[0].Pace != PaceAhead {
		t.Fatalf("antigravity 5h window = %+v, want 75%% ahead_of_pace", agyRep.Windows[0])
	}
	if agyRep.Windows[1].Window != "seven_day" || agyRep.Windows[1].Percent != 48 || agyRep.Windows[1].Pace != PaceOnTrack {
		t.Fatalf("antigravity 7d window = %+v, want 48%% on_track", agyRep.Windows[1])
	}

	// Verify Grok AccountUsage, AccountPlan, and AccountQuotaReport (still zero grok subprocesses!).
	if gotPlan := m.AccountPlan(ctx, tenant, "grok", "ppf_grok", true); gotPlan != "supergrok" {
		t.Fatalf("grok plan = %q, want supergrok", gotPlan)
	}
	grokUsage := m.AccountUsage(ctx, tenant, "grok", "ppf_grok", true)
	if len(grokUsage) != 2 || grokUsage[0].Utilization != 100 || grokUsage[1].Utilization != 20 {
		t.Fatalf("grok AccountUsage = %+v", grokUsage)
	}
	grokRep := m.AccountQuotaReport(ctx, tenant, "grok", "ppf_grok", true)
	if grokRep.Status != QuotaStatusReported || grokRep.Windows[0].Pace != PaceAtLimit || grokRep.Windows[1].Pace != PaceUnder {
		t.Fatalf("grok report = %+v", grokRep)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(m.program("grok")), "grok.runs")); err == nil {
		t.Fatal("grok binary was spawned during AccountUsage")
	}

	// Verify Cursor AccountUsage, AccountPlan, and AccountQuotaReport.
	if gotPlan := m.AccountPlan(ctx, tenant, "cursor", "ppf_cur", true); gotPlan != "cursor-pro" {
		t.Fatalf("cursor plan = %q, want cursor-pro", gotPlan)
	}
	curUsage := m.AccountUsage(ctx, tenant, "cursor", "ppf_cur", true)
	if len(curUsage) != 2 || curUsage[0].Utilization != 50 || curUsage[1].Utilization != 82 {
		t.Fatalf("cursor AccountUsage = %+v", curUsage)
	}
	curRep := m.AccountQuotaReport(ctx, tenant, "cursor", "ppf_cur", true)
	if curRep.Status != QuotaStatusReported || curRep.Windows[0].Pace != PaceOnTrack || curRep.Windows[1].Pace != PaceAhead {
		t.Fatalf("cursor report = %+v", curRep)
	}
}

func TestParseQuotaDocumentNormalizesFractionalUtilizationCapsDepthAndExposesPaceJSON(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	reset5h := now.Add(150 * time.Minute).Format(time.RFC3339) // 50% elapsed
	reset7d := now.Add(84 * time.Hour).Format(time.RFC3339)    // 50% elapsed

	doc := `{
		"plan": "gemini-pro",
		"five_hour": {"utilization": 0.7, "resets_at": "` + reset5h + `"},
		"seven_day": {"utilization": 1.0, "resets_at": "` + reset7d + `"},
		"limits": [{"window": "custom_pct", "label": "Custom", "utilization": 45}]
	}`
	tel, ok := ParseQuotaDocument([]byte(doc), now)
	if !ok || len(tel.Limits) != 3 {
		t.Fatalf("ParseQuotaDocument = %+v, ok=%v", tel, ok)
	}
	if tel.Limits[0].Percent != 70 || tel.Limits[0].Pace != PaceAhead || tel.Limits[0].ElapsedPercent != 50 {
		t.Fatalf("fractional 0.7 five_hour = %+v, want 70%% ahead_of_pace elapsed=50", tel.Limits[0])
	}
	if tel.Limits[1].Percent != 100 || tel.Limits[1].Pace != PaceAtLimit {
		t.Fatalf("fractional 1.0 seven_day = %+v, want 100%% at_limit", tel.Limits[1])
	}
	if tel.Limits[2].Percent != 45 {
		t.Fatalf("percentage 45 custom = %+v, want 45%%", tel.Limits[2])
	}

	raw, err := json.Marshal(tel.Limits[0])
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["pace"] != PaceAhead || payload["elapsed_percent"] != 50.0 {
		t.Fatalf("ProviderLimit JSON = %s, want pace=%q and elapsed_percent=50", raw, PaceAhead)
	}
	if _, hasWindow := payload["window"]; hasWindow {
		t.Fatalf("ProviderLimit JSON must not serialize internal window key: %s", raw)
	}

	// Deeply nested quota objects beyond maxQuotaDocumentDepth must be bounded safely.
	var deep strings.Builder
	for range 20 {
		deep.WriteString(`{"quota":`)
	}
	deep.WriteString(`{"plan":"too-deep","five_hour":{"percent":50}}`)
	for range 20 {
		deep.WriteString(`}`)
	}
	if deepTel, ok := ParseQuotaDocument([]byte(deep.String()), now); ok || deepTel.Plan != "" || len(deepTel.Limits) != 0 {
		t.Fatalf("deeply nested quota doc beyond max depth returned ok=%v tel=%+v, want ignored", ok, deepTel)
	}
}
