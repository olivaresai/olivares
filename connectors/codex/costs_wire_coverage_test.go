// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package codex

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestDollarsToMicroUSD_Coverage(t *testing.T) {
	tests := []struct {
		name  string
		value float64
		want  int64
	}{
		{name: "zero", value: 0, want: 0},
		{name: "negative_clamped", value: -1.5, want: 0},
		{name: "nan_clamped", value: math.NaN(), want: 0},
		{name: "one_dollar", value: 1.0, want: 1_000_000},
		{name: "fractional_exact", value: 12.345678, want: 12_345_678},
		{name: "half_micro_rounds_up", value: 0.0000015, want: 2},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := dollarsToMicroUSD(tc.value); got != tc.want {
				t.Fatalf("dollarsToMicroUSD(%v) = %d, want %d", tc.value, got, tc.want)
			}
		})
	}
}

func TestUnixAndParseTime_Coverage(t *testing.T) {
	if got := unixTime(0); !got.IsZero() {
		t.Fatalf("unixTime(0) = %v, want zero time", got)
	}
	wantUnix := time.Date(2026, 7, 4, 12, 0, 0, 0, time.UTC)
	if got := unixTime(wantUnix.Unix()); !got.Equal(wantUnix) || got.Location() != time.UTC {
		t.Fatalf("unixTime(%d) = %v, want %v", wantUnix.Unix(), got, wantUnix)
	}

	tests := []struct {
		name     string
		in       string
		wantZero bool
		want     time.Time
	}{
		{name: "empty", in: "", wantZero: true},
		{name: "invalid", in: "not-a-timestamp", wantZero: true},
		{name: "utc_rfc3339", in: " 2026-07-04T12:00:00Z ", want: wantUnix},
		{name: "offset_converted_to_utc", in: "2026-07-04T14:00:00+02:00", want: wantUnix},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := parseTime(tc.in)
			if tc.wantZero {
				if !got.IsZero() {
					t.Fatalf("parseTime(%q) = %v, want zero", tc.in, got)
				}
				return
			}
			if !got.Equal(tc.want) || got.Location() != time.UTC {
				t.Fatalf("parseTime(%q) = %v, want %v UTC", tc.in, got, tc.want)
			}
		})
	}
}

func TestWorkspacePathAndHelpers_Coverage(t *testing.T) {
	if got := workspacePath(defaultAnalyticsPath, " ws/alpha "); got != "/v1/analytics/codex/workspaces/ws%2Falpha/usage" {
		t.Fatalf("workspacePath() = %q", got)
	}

	if !knownComplianceLogType("CODEX_LOG") || !knownComplianceLogType("CODEX_SECURITY_LOG") {
		t.Fatalf("expected known compliance log types to be accepted")
	}
	if knownComplianceLogType("UNKNOWN_LOG") || knownComplianceLogType("") {
		t.Fatalf("expected unknown compliance log types to be rejected")
	}

	gotCSV := splitCSV(" a, , b ,c ")
	if len(gotCSV) != 3 || gotCSV[0] != "a" || gotCSV[1] != "b" || gotCSV[2] != "c" {
		t.Fatalf("splitCSV() = %v", gotCSV)
	}
	if got := firstNonEmpty("", "", "third", "fourth"); got != "third" {
		t.Fatalf("firstNonEmpty() = %q, want third", got)
	}
	if got := firstNonEmpty("", ""); got != "" {
		t.Fatalf("firstNonEmpty() = %q, want empty", got)
	}

	unavailTests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "status_403", err: errors.New("GET /foo: status 403"), want: true},
		{name: "status_404", err: errors.New("GET /foo: status 404"), want: true},
		{name: "status_500", err: errors.New("GET /foo: status 500"), want: false},
	}
	for _, tc := range unavailTests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isUnavailable(tc.err); got != tc.want {
				t.Fatalf("isUnavailable(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestComplianceWireParsing_Coverage(t *testing.T) {
	t.Run("envelope_and_bare_array", func(t *testing.T) {
		var env complianceLogFilesResponse
		if err := json.Unmarshal([]byte(`{"data":[{"log_file_id":"lf_1","event_type":"CODEX_LOG"}]}`), &env); err != nil {
			t.Fatalf("unmarshal envelope: %v", err)
		}
		if len(env.Files) != 1 || env.Files[0].ID != "lf_1" {
			t.Fatalf("unexpected envelope files: %+v", env.Files)
		}

		var bare complianceLogFilesResponse
		if err := json.Unmarshal([]byte(`[{"id":"lf_2","log_file_id":"ignored"}]`), &bare); err != nil {
			t.Fatalf("unmarshal bare: %v", err)
		}
		if len(bare.Files) != 1 || bare.Files[0].ID != "lf_2" {
			t.Fatalf("unexpected bare files: %+v", bare.Files)
		}

		var bad complianceLogFilesResponse
		if err := json.Unmarshal([]byte(`{invalid`), &bad); err == nil {
			t.Fatalf("expected error on invalid json")
		}
	})

	t.Run("jsonl_lines", func(t *testing.T) {
		body := "\n  {\"id\":\"rec_1\",\"event_type\":\"codex.run\"}\nnot-json\n{\"id\":\"rec_2\",\"type\":\"codex.sec\"}\n  "
		lines := parseComplianceJSONLLines(body)
		if len(lines) != 2 {
			t.Fatalf("len(lines) = %d, want 2", len(lines))
		}
		if lines[0].Record.ID != "rec_1" || lines[1].Record.ID != "rec_2" {
			t.Fatalf("unexpected parsed records: %+v", lines)
		}
	})
}

func TestAuditFindingAndCostsSample_Coverage(t *testing.T) {
	fixedNow := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	src := &Source{now: func() time.Time { return fixedNow }}

	entry := auditLogEntry{
		ID:          "aud_1",
		Type:        "",
		EffectiveAt: 0,
		Actor: auditActor{
			Type: "session",
			Session: auditSession{
				IPAddress: "203.0.113.10",
				User:      auditUser{ID: "usr_1", Email: "alice@example.test"},
			},
		},
		Project: auditProject{ID: "proj_1", Name: "alpha"},
	}
	f := src.auditFinding(entry)
	if f.Kind != findingKindActivity || f.SubjectKind != subjectAudit || f.SubjectRef != "aud_1" {
		t.Fatalf("unexpected finding metadata: %+v", f)
	}
	if f.Title != "Codex audit: event" {
		t.Fatalf("Title = %q, want default event title", f.Title)
	}
	if !f.OccurredAt.Equal(fixedNow) {
		t.Fatalf("OccurredAt = %v, want %v", f.OccurredAt, fixedNow)
	}
	if f.DetailHash == "" || strings.Contains(f.Title, "alice@example.test") || strings.Contains(f.Title, "203.0.113.10") {
		t.Fatalf("finding must hash PII without surfacing it: %+v", f)
	}

	sample := costsSample(costsResult{
		Amount:    money{Value: 2.5, Currency: "USD"},
		LineItem:  "",
		ProjectID: "proj_1",
	}, fixedNow)
	if sample.ProviderRef != modelprovider.ProviderOpenAICodex {
		t.Errorf("ProviderRef = %q, want %q", sample.ProviderRef, modelprovider.ProviderOpenAICodex)
	}
	if sample.CostType != costTypeCodex {
		t.Errorf("CostType = %q, want %q", sample.CostType, costTypeCodex)
	}
	if sample.CostMicroUSD != 2_500_000 {
		t.Errorf("CostMicroUSD = %d, want 2500000", sample.CostMicroUSD)
	}
	if sample.Provenance != model.ProvenanceBilled || sample.Gateway != model.GatewayDirect {
		t.Errorf("unexpected provenance/gateway: %+v", sample)
	}
}
