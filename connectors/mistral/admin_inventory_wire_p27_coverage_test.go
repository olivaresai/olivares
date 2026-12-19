// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mistral

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p27MistralSink struct {
	obs []model.Observation
}

func (s *p27MistralSink) Emit(_ context.Context, o model.Observation) error {
	s.obs = append(s.obs, o)
	return nil
}

func TestWireFlexUnmarshaling_P27Coverage(t *testing.T) {
	// adminAuditLogsResponse: direct array, {data:...}, {items:...}, {audit_logs:...}.
	for _, tc := range []struct {
		name string
		raw  string
		want int
	}{
		{"array", `[{"log_id":101,"event_type":"key.created","actor_metadata":{"role":"admin"}}]`, 1},
		{"data", `{"data":[{"id":"a1","type":"user.invited"}]}`, 1},
		{"items", `{"items":[{"log_id":"l2","event_type":"ws.updated"}]}`, 1},
		{"audit_logs", `{"audit_logs":[{"id":3,"type":"role.changed"}]}`, 1},
	} {
		var r adminAuditLogsResponse
		if err := json.Unmarshal([]byte(tc.raw), &r); err != nil {
			t.Fatalf("adminAuditLogsResponse(%s): %v", tc.name, err)
		}
		if len(r.Data) != tc.want {
			t.Fatalf("adminAuditLogsResponse(%s) len=%d, want %d", tc.name, len(r.Data), tc.want)
		}
		if r.Data[0].id() == "" || r.Data[0].eventType() == "" {
			t.Fatalf("adminAuditLogsResponse(%s) empty id/eventType: %+v", tc.name, r.Data[0])
		}
	}

	// adminWorkspacesResponse: direct array, {data:...}, {items:...}.
	for _, raw := range []string{
		`[{"uuid":"u-1","name":"default","spend_limit":{"amount":250,"currency":"EUR"}}]`,
		`{"data":[{"id":"w-1","name":"ws1","spend_limit":100.5}]}`,
		`{"items":[{"name":"ws-name-only","spend_limit":{"value":"42.5","currency":"USD"}}]}`,
	} {
		var r adminWorkspacesResponse
		if err := json.Unmarshal([]byte(raw), &r); err != nil || len(r.Data) != 1 || r.Data[0].ref() == "" {
			t.Fatalf("adminWorkspacesResponse(%s) = %+v, %v", raw, r, err)
		}
	}

	// flexJSONText: null, string, object, number.
	var fNull, fStr, fObj flexJSONText
	_ = json.Unmarshal([]byte(`null`), &fNull)
	_ = json.Unmarshal([]byte(`"hello"`), &fStr)
	_ = json.Unmarshal([]byte(`{"k": 1}`), &fObj)
	if fNull.String() != "" || fStr.String() != "hello" || fObj.String() != `{"k":1}` {
		t.Fatalf("flexJSONText = %q %q %q", fNull, fStr, fObj)
	}

	// flexSpendLimit: null, number, string, object with limit/spend_limit, invalid.
	var lNull, lNum, lStr, lObj, lBad flexSpendLimit
	_ = json.Unmarshal([]byte(`null`), &lNull)
	_ = json.Unmarshal([]byte(`500`), &lNum)
	_ = json.Unmarshal([]byte(`"125.75"`), &lStr)
	_ = json.Unmarshal([]byte(`{"limit":"88.25","currency":"USD"}`), &lObj)
	_ = json.Unmarshal([]byte(`true`), &lBad)
	if lNull.Present || !lNum.Present || lNum.Amount != 500 || !lStr.Present || lStr.Amount != 125.75 || !lObj.Present || lObj.Amount != 88.25 || lObj.Currency != "USD" || lBad.Present {
		t.Fatalf("flexSpendLimit = %+v %+v %+v %+v %+v", lNull, lNum, lStr, lObj, lBad)
	}
}

func TestAdminGatherSurfacesAndDegrade_P27Coverage(t *testing.T) {
	now := time.Date(2026, 7, 15, 10, 0, 0, 0, time.UTC)

	// Happy path across all admin surfaces.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case adminAuditLogsPath:
			_, _ = w.Write([]byte(`{"data":[{"log_id":10,"event_type":"key.created","actor_type":"user","created_at":"2026-07-15T09:00:00Z"},{"log_id":""}]}`))
		case adminUsagePath:
			_, _ = w.Write([]byte(`{"data":[{"model":"mistral-large-latest","input_tokens":1000,"output_tokens":200,"amount":1.25,"currency":"USD"},{"model":"mistral-small-latest","input_tokens":500,"output_tokens":100,"amount":0.10},{"model":""}]}`))
		case adminUsersPath:
			_, _ = w.Write([]byte(`{"data":[{"id":"u1","email":"a@example.com","role":"admin"},{"id":"u2","email":"b@example.com","role":""}]}`))
		case adminWorkspacesPath:
			_, _ = w.Write([]byte(`{"data":[{"id":"w1","name":"prod","spend_limit":{"amount":500,"currency":"USD"}}]}`))
		case adminAPIKeysPath:
			_, _ = w.Write([]byte(`{"data":[{"id":"k1","name":"svc-key","work` + `space_id":"w1"}]}`))
		case adminSpendLimitPath:
			_, _ = w.Write([]byte(`{"spend_limit":1000,"currency":"USD"}`))
		case adminRateLimitPath:
			_, _ = w.Write([]byte(`{"requests_per_minute":600,"tokens_per_minute":2000000}`))
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer srv.Close()

	s := New()
	s.now = func() time.Time { return now }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"admin_api_key":  "adm-secret",
		"admin_base_url": srv.URL,
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	var sink p27MistralSink
	ctx := context.Background()
	if err := s.gatherAuditLogs(ctx, &sink); err != nil {
		t.Fatalf("gatherAuditLogs: %v", err)
	}
	if err := s.gatherAdminUsage(ctx, &sink); err != nil {
		t.Fatalf("gatherAdminUsage: %v", err)
	}
	if err := s.gatherAdminInventory(ctx, &sink); err != nil {
		t.Fatalf("gatherAdminInventory: %v", err)
	}
	if err := s.gatherSpendPosture(ctx, &sink); err != nil {
		t.Fatalf("gatherSpendPosture: %v", err)
	}

	var billed, estimated, findings int
	for _, o := range sink.obs {
		switch v := o.(type) {
		case model.CostSample:
			if v.Provenance == model.ProvenanceBilled {
				billed++
			} else {
				estimated++
			}
		case model.FindingReport:
			findings++
		}
	}
	if billed != 1 || estimated != 1 || findings != 7 {
		t.Fatalf("got billed=%d estimated=%d findings=%d, want 1, 1, 7", billed, estimated, findings)
	}
	if len(s.adminWorkspaceEntries) != 1 || len(s.adminKeyEntries) != 1 {
		t.Fatalf("cached admin inventory: ws=%d keys=%d", len(s.adminWorkspaceEntries), len(s.adminKeyEntries))
	}

	// spendLimitFinding not-configured branch.
	notCfg := s.spendLimitFinding("spend_limit", "Mistral spend limit", flexSpendLimit{}, "USD", "org")
	if !strings.Contains(notCfg.Title, "not configured") {
		t.Fatalf("spendLimitFinding(not configured) = %q", notCfg.Title)
	}

	// Degrade honestly on 403/404 across all admin surfaces.
	srv403 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	defer srv403.Close()

	sDegrade := New()
	sDegrade.now = func() time.Time { return now }
	if err := sDegrade.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"admin_api_key":  "adm-secret",
		"admin_base_url": srv403.URL,
	}}); err != nil {
		t.Fatalf("Open(403): %v", err)
	}
	var degSink p27MistralSink
	if err := sDegrade.gatherAuditLogs(ctx, &degSink); err != nil {
		t.Fatalf("gatherAuditLogs(403): %v", err)
	}
	if err := sDegrade.gatherAdminUsage(ctx, &degSink); err != nil {
		t.Fatalf("gatherAdminUsage(403): %v", err)
	}
	if err := sDegrade.gatherAdminInventory(ctx, &degSink); err != nil {
		t.Fatalf("gatherAdminInventory(403): %v", err)
	}
	if err := sDegrade.gatherSpendPosture(ctx, &degSink); err != nil {
		t.Fatalf("gatherSpendPosture(403): %v", err)
	}
	if len(degSink.obs) != 7 {
		t.Fatalf("expected 7 unavailable posture findings on 403, got %d", len(degSink.obs))
	}
}

func TestOptInInventoryPaginationAndRotation_P27Coverage(t *testing.T) {
	now := time.Date(2026, 7, 15, 10, 0, 0, 0, time.UTC)
	var wsPages, keyPages atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case defaultWorkspacesPath:
			if wsPages.Add(1) == 1 {
				_ = json.NewEncoder(w).Encode(workspacesResponse{
					Data:    []workspaceEntry{{ID: "ws-1", Name: "alpha", CreatedAt: "2026-01-01T00:00:00Z"}},
					HasMore: true,
					LastID:  "ws-1",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(workspacesResponse{
				Data: []workspaceEntry{{ID: "ws-2", Name: "beta"}},
			})
		case defaultKeysPath:
			if keyPages.Add(1) == 1 {
				_ = json.NewEncoder(w).Encode(apiKeysResponse{
					Data: []apiKeyEntry{
						{ID: "k-old", Name: "old-key", CreatedAt: "2025-01-01T00:00:00Z"},
						{ID: "k-fresh", Name: "fresh-key", CreatedAt: "2026-07-01T00:00:00Z"},
					},
					HasMore: true,
					LastID:  "k-fresh",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(apiKeysResponse{
				Data: []apiKeyEntry{
					{ID: "k-future", Name: "future-key", CreatedAt: "2027-01-01T00:00:00Z"},
					{ID: "k-nodate", Name: "nodate-key"},
				},
			})
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer srv.Close()

	s := New()
	s.now = func() time.Time { return now }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"api_key":          "inf-secret",
		"base_url":         srv.URL,
		"manage_inventory": "true",
		"key_max_age":      "720h",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	// coverageCaveat
	cov := s.coverageCaveat()
	if cov.SubjectKind != subjectCoverage || cov.Severity != model.SeverityInfo {
		t.Fatalf("coverageCaveat = %+v", cov)
	}

	var sink p27MistralSink
	if err := s.gatherInventoryPosture(context.Background(), &sink); err != nil {
		t.Fatalf("gatherInventoryPosture: %v", err)
	}
	// Expect 2 workspace inventory findings + 1 over-age key governance finding.
	if len(sink.obs) != 3 {
		t.Fatalf("got %d findings, want 3", len(sink.obs))
	}
	if wsPages.Load() != 2 || keyPages.Load() != 2 {
		t.Fatalf("pages ws=%d keys=%d, want 2 and 2", wsPages.Load(), keyPages.Load())
	}

	// 404 degrade on opt-in inventory.
	srv404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer srv404.Close()
	s404 := New()
	s404.now = func() time.Time { return now }
	if err := s404.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"api_key":          "inf-secret",
		"base_url":         srv404.URL,
		"manage_inventory": "true",
	}}); err != nil {
		t.Fatalf("Open(404): %v", err)
	}
	var sink404 p27MistralSink
	if err := s404.gatherInventoryPosture(context.Background(), &sink404); err != nil {
		t.Fatalf("gatherInventoryPosture(404): %v", err)
	}
	if len(sink404.obs) != 1 {
		t.Fatalf("expected 1 unavailable finding on 404, got %d", len(sink404.obs))
	}
}
