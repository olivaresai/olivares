// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mistral

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestMistralTimeUnavailableAndAdminBaseHelpersP48(t *testing.T) {
	if !unixTime(0).IsZero() {
		t.Fatalf("unixTime(0) should be zero")
	}
	wantUnix := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	if got := unixTime(wantUnix.Unix()); !got.Equal(wantUnix) || got.Location() != time.UTC {
		t.Fatalf("unixTime(%d) = %v, want %v UTC", wantUnix.Unix(), got, wantUnix)
	}

	if !parseTime("").IsZero() {
		t.Fatalf("parseTime(empty) should be zero")
	}
	if !parseTime("not-a-date").IsZero() {
		t.Fatalf("parseTime(invalid) should be zero")
	}
	if got := parseTime(" 2026-07-01T02:00:00+02:00 "); !got.Equal(wantUnix) || got.Location() != time.UTC {
		t.Fatalf("parseTime(offset) = %v, want %v UTC", got, wantUnix)
	}

	if isUnavailable(nil) {
		t.Fatalf("isUnavailable(nil) = true, want false")
	}
	if !isUnavailable(errors.New("GET /x: status 403")) {
		t.Fatalf("isUnavailable(403) = false, want true")
	}
	if !isUnavailable(errors.New("GET /x: status 404")) {
		t.Fatalf("isUnavailable(404) = false, want true")
	}
	if isUnavailable(errors.New("GET /x: status 500")) {
		t.Fatalf("isUnavailable(500) = true, want false")
	}

	baseCases := []struct {
		in   string
		want string
	}{
		{in: "https://console.mistral.ai/api/admin/", want: "https://console.mistral.ai"},
		{in: "https://console.mistral.ai/api/admin", want: "https://console.mistral.ai"},
		{in: "  https://api.mistral.ai/// ", want: "https://api.mistral.ai"},
		{in: "", want: ""},
	}
	for _, tc := range baseCases {
		if got := normalizeAdminBaseURL(tc.in); got != tc.want {
			t.Errorf("normalizeAdminBaseURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	origLen := len(chatCaps)
	gotCaps := withCaps(modelprovider.CapVision, modelprovider.CapExtendedThinking)
	if len(gotCaps) != origLen+2 {
		t.Fatalf("withCaps len = %d, want %d", len(gotCaps), origLen+2)
	}
	if len(chatCaps) != origLen {
		t.Fatalf("withCaps mutated chatCaps")
	}
}

func TestMistralWireUnmarshalJSONVariantsP48(t *testing.T) {
	// adminAuditLogsResponse: direct array, data, items, audit_logs, invalid.
	var auditResp adminAuditLogsResponse
	if err := json.Unmarshal([]byte(`[{"log_id":101,"event_type":"key.created"}]`), &auditResp); err != nil {
		t.Fatalf("audit direct array: %v", err)
	}
	if len(auditResp.Data) != 1 || auditResp.Data[0].LogID.String() != "101" {
		t.Fatalf("audit direct array got %+v", auditResp.Data)
	}
	if err := json.Unmarshal([]byte(`{"items":[{"id":"evt_2","type":"user.added"}]}`), &auditResp); err != nil {
		t.Fatalf("audit items: %v", err)
	}
	if len(auditResp.Data) != 1 || auditResp.Data[0].ID.String() != "evt_2" {
		t.Fatalf("audit items got %+v", auditResp.Data)
	}
	if err := json.Unmarshal([]byte(`{"audit_logs":[{"id":"evt_3","type":"ws.updated"}]}`), &auditResp); err != nil {
		t.Fatalf("audit audit_logs: %v", err)
	}
	if len(auditResp.Data) != 1 || auditResp.Data[0].ID.String() != "evt_3" {
		t.Fatalf("audit audit_logs got %+v", auditResp.Data)
	}
	if err := json.Unmarshal([]byte(`{invalid`), &auditResp); err == nil {
		t.Fatalf("audit invalid json expected error")
	}

	// adminWorkspacesResponse: direct array, data, items, invalid.
	var wsResp adminWorkspacesResponse
	if err := json.Unmarshal([]byte(`[{"id":"ws_1","name":"Primary"}]`), &wsResp); err != nil {
		t.Fatalf("ws direct array: %v", err)
	}
	if len(wsResp.Data) != 1 || wsResp.Data[0].ID != "ws_1" {
		t.Fatalf("ws direct array got %+v", wsResp.Data)
	}
	if err := json.Unmarshal([]byte(`{"items":[{"uuid":"uuid_2","name":"Secondary"}]}`), &wsResp); err != nil {
		t.Fatalf("ws items: %v", err)
	}
	if len(wsResp.Data) != 1 || wsResp.Data[0].UUID != "uuid_2" {
		t.Fatalf("ws items got %+v", wsResp.Data)
	}
	if err := json.Unmarshal([]byte(`{invalid`), &wsResp); err == nil {
		t.Fatalf("ws invalid json expected error")
	}

	// flexJSONText: null, string, object compacted, number.
	var ft flexJSONText
	if err := ft.UnmarshalJSON([]byte("null")); err != nil || ft != "" {
		t.Fatalf("flexJSONText(null) = (%q, %v)", ft, err)
	}
	if err := ft.UnmarshalJSON([]byte(`"plain"`)); err != nil || ft != "plain" {
		t.Fatalf("flexJSONText(string) = (%q, %v)", ft, err)
	}
	if err := ft.UnmarshalJSON([]byte(`{ "k" : 1 }`)); err != nil || ft != `{"k":1}` {
		t.Fatalf("flexJSONText(object) = (%q, %v)", ft, err)
	}

	// flexSpendLimit + parseFlexAmount: null, number, string, object variants, bad JSON.
	var fl flexSpendLimit
	if err := fl.UnmarshalJSON([]byte("null")); err != nil || fl.Present {
		t.Fatalf("flexSpendLimit(null) = (%+v, %v)", fl, err)
	}
	if err := fl.UnmarshalJSON([]byte("250.5")); err != nil || !fl.Present || fl.Amount != 250.5 {
		t.Fatalf("flexSpendLimit(number) = (%+v, %v)", fl, err)
	}
	if err := fl.UnmarshalJSON([]byte(`"99.25"`)); err != nil || !fl.Present || fl.Amount != 99.25 {
		t.Fatalf("flexSpendLimit(string) = (%+v, %v)", fl, err)
	}
	if err := fl.UnmarshalJSON([]byte(`{"limit":"500","currency":"EUR"}`)); err != nil || !fl.Present || fl.Amount != 500 || fl.Currency != "EUR" {
		t.Fatalf("flexSpendLimit(object) = (%+v, %v)", fl, err)
	}
	if err := fl.UnmarshalJSON([]byte(`"not-a-number"`)); err != nil || fl.Present {
		t.Fatalf("flexSpendLimit(non-numeric string) = (%+v, %v)", fl, err)
	}
	if f, ok := parseFlexAmount([]byte("true")); ok || f != 0 {
		t.Fatalf("parseFlexAmount(bool) = (%v, %v), want (0, false)", f, ok)
	}
}

func TestMistralFindingsHelpersP48(t *testing.T) {
	fixed := time.Date(2026, 7, 2, 15, 0, 0, 0, time.UTC)
	src := New()
	src.now = func() time.Time { return fixed }

	adminF := src.adminUnavailableFinding("audit logs", adminAuditLogsPath)
	if adminF.Kind != "posture" || adminF.Severity != model.SeverityMedium || adminF.SubjectKind != subjectAdminCoverage || adminF.SubjectRef != "audit logs" {
		t.Fatalf("adminUnavailableFinding = %+v", adminF)
	}
	if !strings.Contains(adminF.Title, "audit logs") || !adminF.OccurredAt.Equal(fixed) {
		t.Fatalf("adminUnavailableFinding title/time = %q / %v", adminF.Title, adminF.OccurredAt)
	}

	invF := src.inventoryUnavailableFinding("workspace inventory", defaultWorkspacesPath)
	if invF.Kind != "posture" || invF.Severity != model.SeverityMedium || invF.SubjectKind != subjectInventory || invF.SubjectRef != "workspace inventory" {
		t.Fatalf("inventoryUnavailableFinding = %+v", invF)
	}

	wsWithTime := src.workspaceFinding(workspaceEntry{ID: "ws_9", Name: "Ops", CreatedAt: "2026-06-01T12:00:00Z"})
	if wsWithTime.Kind != "inventory" || wsWithTime.SubjectKind != subjectWorkspace || wsWithTime.SubjectRef != "ws_9" {
		t.Fatalf("workspaceFinding(with time) = %+v", wsWithTime)
	}
	if !wsWithTime.OccurredAt.Equal(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("workspaceFinding OccurredAt = %v", wsWithTime.OccurredAt)
	}

	wsFallback := src.workspaceFinding(workspaceEntry{Name: "FallbackWS", CreatedAt: "bad"})
	if wsFallback.SubjectRef != "FallbackWS" || !wsFallback.OccurredAt.Equal(fixed) {
		t.Fatalf("workspaceFinding(fallback) = %+v", wsFallback)
	}
}
