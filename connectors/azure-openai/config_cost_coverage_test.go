// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package azureopenai

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/redact"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestLoadConfigDefaultsAndClampingCoverage(t *testing.T) {
	tests := []struct {
		name              string
		settings          map[string]string
		wantTokensNil     bool
		wantUsageLookback time.Duration
		wantCostLookback  time.Duration
		wantFinalLag      time.Duration
		wantMaxPages      int
		wantTimeout       time.Duration
		wantAccountKinds  []string
		wantSubscriptions []string
		wantEnableUsage   bool
		wantEnableCost    bool
	}{
		{
			name:              "empty defaults offline",
			settings:          map[string]string{},
			wantTokensNil:     true,
			wantUsageLookback: defaultUsageLookback,
			wantCostLookback:  defaultCostLookback,
			wantFinalLag:      defaultCostFinalizationLag,
			wantMaxPages:      defaultMaxPages,
			wantTimeout:       defaultTimeout,
			wantAccountKinds:  []string{"openai", "aiservices"},
			wantSubscriptions: nil,
			wantEnableUsage:   true,
			wantEnableCost:    false,
		},
		{
			name: "non-positive bounds clamp to defaults",
			settings: map[string]string{
				cfgUsageLookback:       "-5m",
				cfgCostLookback:        "0s",
				cfgCostFinalizationLag: "-1h",
				cfgMaxPages:            "0",
				cfgTimeout:             "-2s",
			},
			wantTokensNil:     true,
			wantUsageLookback: defaultUsageLookback,
			wantCostLookback:  defaultCostLookback,
			wantFinalLag:      defaultCostFinalizationLag,
			wantMaxPages:      defaultMaxPages,
			wantTimeout:       defaultTimeout,
			wantAccountKinds:  []string{"openai", "aiservices"},
			wantSubscriptions: nil,
			wantEnableUsage:   true,
			wantEnableCost:    false,
		},
		{
			name: "zero finalization lag allowed and static token enabled",
			settings: map[string]string{
				cfgAccessToken:         "tok-example",
				cfgSubscriptions:       " sub-1 , , sub-2 ",
				cfgAccountKinds:        "OpenAI, CognitiveServices",
				cfgEnableUsage:         "false",
				cfgEnableCost:          "true",
				cfgUsageLookback:       "2h",
				cfgCostLookback:        "48h",
				cfgCostFinalizationLag: "0s",
				cfgMaxPages:            "12",
				cfgTimeout:             "15s",
			},
			wantTokensNil:     false,
			wantUsageLookback: 2 * time.Hour,
			wantCostLookback:  48 * time.Hour,
			wantFinalLag:      0,
			wantMaxPages:      12,
			wantTimeout:       15 * time.Second,
			wantAccountKinds:  []string{"openai", "cognitiveservices"},
			wantSubscriptions: []string{"sub-1", "sub-2"},
			wantEnableUsage:   false,
			wantEnableCost:    true,
		},
		{
			name: "client credentials with custom oauth token url",
			settings: map[string]string{
				cfgClientID:      "cid-1",
				cfgClientSecret:  "csec-1",
				cfgOAuthTokenURL: "https://auth.example.test/token",
			},
			wantTokensNil:     false,
			wantUsageLookback: defaultUsageLookback,
			wantCostLookback:  defaultCostLookback,
			wantFinalLag:      defaultCostFinalizationLag,
			wantMaxPages:      defaultMaxPages,
			wantTimeout:       defaultTimeout,
			wantAccountKinds:  []string{"openai", "aiservices"},
			wantSubscriptions: nil,
			wantEnableUsage:   true,
			wantEnableCost:    false,
		},
		{
			name: "partial client credentials stay offline",
			settings: map[string]string{
				cfgTenantID: "tenant-1",
				cfgClientID: "cid-1",
			},
			wantTokensNil:     true,
			wantUsageLookback: defaultUsageLookback,
			wantCostLookback:  defaultCostLookback,
			wantFinalLag:      defaultCostFinalizationLag,
			wantMaxPages:      defaultMaxPages,
			wantTimeout:       defaultTimeout,
			wantAccountKinds:  []string{"openai", "aiservices"},
			wantSubscriptions: nil,
			wantEnableUsage:   true,
			wantEnableCost:    false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := loadConfig(sdk.Config{Settings: tc.settings}, &http.Client{})
			if err != nil {
				t.Fatalf("loadConfig() unexpected error: %v", err)
			}
			if (got.tokens == nil) != tc.wantTokensNil {
				t.Errorf("tokens nil = %v, want %v", got.tokens == nil, tc.wantTokensNil)
			}
			if got.usageLookback != tc.wantUsageLookback {
				t.Errorf("usageLookback = %v, want %v", got.usageLookback, tc.wantUsageLookback)
			}
			if got.costLookback != tc.wantCostLookback {
				t.Errorf("costLookback = %v, want %v", got.costLookback, tc.wantCostLookback)
			}
			if got.costFinalizationLag != tc.wantFinalLag {
				t.Errorf("costFinalizationLag = %v, want %v", got.costFinalizationLag, tc.wantFinalLag)
			}
			if got.maxPages != tc.wantMaxPages {
				t.Errorf("maxPages = %d, want %d", got.maxPages, tc.wantMaxPages)
			}
			if got.timeout != tc.wantTimeout {
				t.Errorf("timeout = %v, want %v", got.timeout, tc.wantTimeout)
			}
			if !reflect.DeepEqual(got.accountKinds, tc.wantAccountKinds) {
				t.Errorf("accountKinds = %v, want %v", got.accountKinds, tc.wantAccountKinds)
			}
			if !reflect.DeepEqual(got.subscriptions, tc.wantSubscriptions) {
				t.Errorf("subscriptions = %v, want %v", got.subscriptions, tc.wantSubscriptions)
			}
			if got.enableUsage != tc.wantEnableUsage {
				t.Errorf("enableUsage = %v, want %v", got.enableUsage, tc.wantEnableUsage)
			}
			if got.enableCost != tc.wantEnableCost {
				t.Errorf("enableCost = %v, want %v", got.enableCost, tc.wantEnableCost)
			}
		})
	}
}

func TestConfigStringHelpersCoverage(t *testing.T) {
	t.Run("firstNonEmpty", func(t *testing.T) {
		tests := []struct {
			vals []string
			want string
		}{
			{vals: nil, want: ""},
			{vals: []string{"", ""}, want: ""},
			{vals: []string{"", "second", "third"}, want: "second"},
			{vals: []string{"first", "second"}, want: "first"},
		}
		for _, tc := range tests {
			if got := firstNonEmpty(tc.vals...); got != tc.want {
				t.Errorf("firstNonEmpty(%v) = %q, want %q", tc.vals, got, tc.want)
			}
		}
	})

	t.Run("splitCSV and splitCSVLower", func(t *testing.T) {
		if got := splitCSV(" , , "); len(got) != 0 {
			t.Errorf("splitCSV blanks = %v, want empty", got)
		}
		got := splitCSV(" Alpha , Beta , ,Gamma ")
		want := []string{"Alpha", "Beta", "Gamma"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("splitCSV = %v, want %v", got, want)
		}
		gotLower := splitCSVLower(" OpenAI , AIServices ")
		wantLower := []string{"openai", "aiservices"}
		if !reflect.DeepEqual(gotLower, wantLower) {
			t.Errorf("splitCSVLower = %v, want %v", gotLower, wantLower)
		}
	})
}

func TestIndexColumnsCoverage(t *testing.T) {
	tests := []struct {
		name string
		cols []costColumn
		want columnIndex
	}{
		{
			name: "standard pretaxcost order",
			cols: []costColumn{
				{Name: "PreTaxCost", Type: "Number"},
				{Name: "UsageDate", Type: "Number"},
				{Name: "ResourceId", Type: "String"},
				{Name: "Meter", Type: "String"},
			},
			want: columnIndex{cost: 0, date: 1, resource: 2, meter: 3},
		},
		{
			name: "ignores non-number cost column and picks costusd",
			cols: []costColumn{
				{Name: "Cost", Type: "String"},
				{Name: "Meter", Type: "String"},
				{Name: "CostUSD", Type: "number"},
			},
			want: columnIndex{cost: 2, date: -1, resource: -1, meter: 1},
		},
		{
			name: "no matching columns",
			cols: []costColumn{{Name: "Currency", Type: "String"}},
			want: columnIndex{cost: -1, date: -1, resource: -1, meter: -1},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := indexColumns(tc.cols); got != tc.want {
				t.Errorf("indexColumns() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestRawCellExtractorsCoverage(t *testing.T) {
	row := []json.RawMessage{
		json.RawMessage(` 12.50 `),
		json.RawMessage(`"gpt-4o-tokens"`),
		json.RawMessage(`20260601`),
	}
	if got := rawNumber(row, 0); got != "12.50" {
		t.Errorf("rawNumber(0) = %q, want 12.50", got)
	}
	if got := rawNumber(row, -1); got != "" {
		t.Errorf("rawNumber(-1) = %q, want empty", got)
	}
	if got := rawNumber(row, 9); got != "" {
		t.Errorf("rawNumber(9) = %q, want empty", got)
	}
	if got := rawString(row, 1); got != "gpt-4o-tokens" {
		t.Errorf("rawString(1) = %q, want gpt-4o-tokens", got)
	}
	if got := rawString(row, 2); got != "20260601" {
		t.Errorf("rawString(2) = %q, want 20260601", got)
	}
	if got := rawString(row, -1); got != "" {
		t.Errorf("rawString(-1) = %q, want empty", got)
	}
	if got := rawString(row, 5); got != "" {
		t.Errorf("rawString(5) = %q, want empty", got)
	}
}

func TestCostDayAndDecimalParsingCoverage(t *testing.T) {
	fallback := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	dayTests := []struct {
		name string
		raw  string
		want time.Time
	}{
		{name: "valid yyyymmdd", raw: "20260601", want: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)},
		{name: "empty uses fallback", raw: "", want: fallback},
		{name: "pre-1970 uses fallback", raw: "19691231", want: fallback},
		{name: "bad month uses fallback", raw: "20261301", want: fallback},
		{name: "bad day uses fallback", raw: "20260632", want: fallback},
		{name: "non-numeric uses fallback", raw: "notadate", want: fallback},
	}
	for _, tc := range dayTests {
		t.Run(tc.name, func(t *testing.T) {
			if got := costDay(tc.raw, fallback); !got.Equal(tc.want) {
				t.Errorf("costDay(%q) = %v, want %v", tc.raw, got, tc.want)
			}
		})
	}

	decimalTests := []struct {
		name    string
		raw     string
		want    int64
		wantErr bool
	}{
		{name: "whole dollars", raw: "42", want: 42_000_000},
		{name: "leading dot", raw: ".5", want: 500_000},
		{name: "negative credit", raw: "-3.25", want: -3_250_000},
		{name: "half-up rounds up", raw: "1.0000015", want: 1_000_002},
		{name: "below half truncates", raw: "1.0000014", want: 1_000_001},
		{name: "empty errors", raw: " ", wantErr: true},
		{name: "non-digit fraction errors", raw: "1.23e4", wantErr: true},
		{name: "overflow errors", raw: "999999999999999", wantErr: true},
	}
	for _, tc := range decimalTests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseDecimalUSDToMicros(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parseDecimalUSDToMicros(%q) expected error, got %d", tc.raw, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseDecimalUSDToMicros(%q) unexpected error: %v", tc.raw, err)
			}
			if got != tc.want {
				t.Errorf("parseDecimalUSDToMicros(%q) = %d, want %d", tc.raw, got, tc.want)
			}
		})
	}
}

func TestHealthFindingRedactsErrorCoverage(t *testing.T) {
	at := time.Date(2026, 6, 15, 8, 30, 0, 0, time.UTC)
	rawErr := errors.New("upstream 401 with bearer secret-token-value")
	got := healthFinding(subjectCost, "sub-123", "cost query failed", rawErr, at)

	if got.Kind != "health" {
		t.Errorf("Kind = %q, want health", got.Kind)
	}
	if got.Severity != model.SeverityMedium {
		t.Errorf("Severity = %q, want %q", got.Severity, model.SeverityMedium)
	}
	if got.SubjectKind != subjectCost || got.SubjectRef != "sub-123" {
		t.Errorf("Subject = (%q, %q), want (%q, sub-123)", got.SubjectKind, got.SubjectRef, subjectCost)
	}
	if got.DetailHash != redact.Hash(rawErr.Error()) {
		t.Errorf("DetailHash = %q, want %q", got.DetailHash, redact.Hash(rawErr.Error()))
	}
	if strings.Contains(got.DetailHash, "secret-token-value") {
		t.Errorf("DetailHash leaked raw error text")
	}
	if !got.OccurredAt.Equal(at) {
		t.Errorf("OccurredAt = %v, want %v", got.OccurredAt, at)
	}
}
