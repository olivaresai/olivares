// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package clauderoutines

import (
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
)

func TestFirstNonEmptyAndLoadConfigBoundariesP42(t *testing.T) {
	t.Parallel()

	if got := firstNonEmpty(); got != "" {
		t.Errorf("firstNonEmpty() = %q, want empty", got)
	}
	if got := firstNonEmpty("", "", "third", "fourth"); got != "third" {
		t.Errorf("firstNonEmpty = %q, want third", got)
	}

	// Whitespace-only api_key is rejected.
	if _, err := loadConfig(sdk.Config{Settings: map[string]string{cfgAPIKey: "   \t  "}}); err == nil {
		t.Error("whitespace-only api_key must be rejected")
	}

	// Zero values for max_pages and max_cadence_seconds fall back to defaults, and strings are trimmed.
	c, err := loadConfig(sdk.Config{Settings: map[string]string{
		cfgAPIKey:            "  sk-" + "ant-p42  ",
		cfgBaseURL:           "  https://routines.example  ",
		cfgOrganizationID:    "  org-p42  ",
		cfgMaxCadenceSeconds: "0",
		cfgMaxPages:          "0",
	}})
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if c.apiKey != "sk-"+"ant-p42" || c.baseURL != "https://routines.example" || c.organizationID != "org-p42" {
		t.Errorf("trimmed strings = (%q, %q, %q)", c.apiKey, c.baseURL, c.organizationID)
	}
	if c.maxCadenceSeconds != defaultMaxCadenceSeconds {
		t.Errorf("maxCadenceSeconds = %d, want default %d", c.maxCadenceSeconds, defaultMaxCadenceSeconds)
	}
	if c.maxPages != defaultMaxPages {
		t.Errorf("maxPages = %d, want default %d", c.maxPages, defaultMaxPages)
	}
}

func TestParseTimeAndRoutineLabelEdgeCasesP42(t *testing.T) {
	t.Parallel()

	if !parseTime("").IsZero() {
		t.Error("empty string should return zero time")
	}
	if !parseTime("   ").IsZero() {
		t.Error("whitespace string should return zero time")
	}
	if !parseTime("2026-99-99").IsZero() {
		t.Error("invalid timestamp should return zero time")
	}

	got := parseTime("  2026-07-01T14:30:00.123456+02:00  ")
	want := time.Date(2026, 7, 1, 12, 30, 0, 123456000, time.UTC)
	if !got.Equal(want) || got.Location() != time.UTC {
		t.Errorf("parseTime RFC3339Nano = %v, want %v UTC", got, want)
	}

	if lbl := routineLabel(trigger{ID: "trig_1", Name: "   "}); lbl != "trig_1" {
		t.Errorf("whitespace-only name label = %q, want trig_1", lbl)
	}
	if lbl := routineLabel(trigger{ID: "trig_2", Name: "  nightly sync  "}); lbl != "nightly sync" {
		t.Errorf("trimmed name label = %q, want nightly sync", lbl)
	}
}

func TestAtoiAndCronIntervalBoundariesP42(t *testing.T) {
	t.Parallel()

	atoiCases := []struct {
		in   string
		want int
	}{
		{"0", 0},
		{"42", 42},
		{"", 0},
		{"-5", 0},
		{"12a", 0},
	}
	for _, tc := range atoiCases {
		if got := atoi(tc.in); got != tc.want {
			t.Errorf("atoi(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}

	cronCases := []struct {
		expr string
		want int
	}{
		{"*/0 * * * *", 0},
		{"*/abc * * * *", 0},
		{"*/5 2 * * *", 0},
		{"0 */0 * * *", 0},
		{"15,45 * * * *", 0},
		{"* * * * *", 0},
		{"0-30 * * * *", 3600},
	}
	for _, tc := range cronCases {
		if got := estimateCronInterval(tc.expr); got != tc.want {
			t.Errorf("estimateCronInterval(%q) = %d, want %d", tc.expr, got, tc.want)
		}
	}
}

func TestFindingsExactThresholdsAndEdgePathsP42(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)

	// Cadence equal to floor does NOT trigger (strictly below floor).
	if _, ok := cadenceFinding(trigger{ID: "t1", Enabled: true, CronExpression: "0 */1 * * *"}, 3600, now); ok {
		t.Error("interval == floor should not raise cadence finding")
	}

	// Review finding with empty or invalid CreatedAt does not trigger.
	if _, ok := reviewFinding(trigger{ID: "t2", Enabled: true, CreatedAt: ""}, 30, now); ok {
		t.Error("empty CreatedAt should not raise review finding")
	}
	if _, ok := reviewFinding(trigger{ID: "t3", Enabled: true, CreatedAt: "bad-date"}, 30, now); ok {
		t.Error("invalid CreatedAt should not raise review finding")
	}

	// Review finding at exact threshold (age == maxDays*24h) triggers.
	exact := now.Add(-30 * 24 * time.Hour).Format(time.RFC3339)
	if _, ok := reviewFinding(trigger{ID: "t4", Enabled: true, CreatedAt: exact}, 30, now); !ok {
		t.Error("exact threshold age == 30d should raise review finding")
	}

	// Name finding triggers on whitespace-only Name.
	if _, ok := nameFinding(trigger{ID: "t5", Name: "   \t\n  "}, now); !ok {
		t.Error("whitespace-only Name should raise name finding")
	}
}
