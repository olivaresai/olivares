// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

func TestParseListAndFilteredListQuery_Coverage(t *testing.T) {
	wsConfined := model.NewID()
	wsOther := model.NewID()

	t.Run("parseListQuery defaults, valid limit/cursor, and ignores invalid limit", func(t *testing.T) {
		qDefault := parseListQuery(httptest.NewRequest(http.MethodGet, "/v1/agents", nil), stableListDefaultLimit)
		if qDefault.Limit != stableListDefaultLimit || qDefault.Cursor != "" {
			t.Fatalf("default query = %+v", qDefault)
		}

		qSet := parseListQuery(httptest.NewRequest(http.MethodGet, "/v1/agents?limit=25&cursor=abc", nil), stableListDefaultLimit)
		if qSet.Limit != 25 || qSet.Cursor != "abc" {
			t.Fatalf("set query = %+v", qSet)
		}

		qBadLimit := parseListQuery(httptest.NewRequest(http.MethodGet, "/v1/agents?limit=notanint", nil), stableListDefaultLimit)
		if qBadLimit.Limit != stableListDefaultLimit {
			t.Fatalf("bad limit query = %+v, want default %d", qBadLimit, stableListDefaultLimit)
		}
	})

	t.Run("parseFilteredListQuery forces confined workspace over caller parameter", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v1/agents?workspace_id="+wsOther.String(), nil)
		q := parseFilteredListQuery(req, wsConfined, 50)
		if len(q.Filters) != 1 || q.Filters[0].Column != "workspace_id" || q.Filters[0].Op != model.OpEq || q.Filters[0].Value != wsConfined.String() {
			t.Fatalf("confined filters = %+v, want forced %s", q.Filters, wsConfined)
		}
	})

	t.Run("parseFilteredListQuery keeps optional workspace_id for unconfined caller", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v1/agents?workspace_id="+wsOther.String(), nil)
		q := parseFilteredListQuery(req, "", 50)
		if len(q.Filters) != 1 || q.Filters[0].Value != wsOther.String() {
			t.Fatalf("unconfined filters = %+v, want %s", q.Filters, wsOther)
		}

		qNone := parseFilteredListQuery(httptest.NewRequest(http.MethodGet, "/v1/agents", nil), "", 50)
		if len(qNone.Filters) != 0 {
			t.Fatalf("expected no filters, got %+v", qNone.Filters)
		}
	})
}

func TestParseAuditFiltersAndMatches_Coverage(t *testing.T) {
	t.Run("empty and blank parameters report unfiltered", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v1/audit?actor=&action=%20&exclude_action=&exclude_internal=false", nil)
		f, filtered, err := parseAuditFilters(req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if filtered {
			t.Fatalf("expected unfiltered, got %+v", f)
		}
	})

	t.Run("validation errors", func(t *testing.T) {
		badURLs := []string{
			"/v1/audit?tool=a&tool=b",
			"/v1/audit?folder=a&folder=b",
			"/v1/audit?since=not-a-time",
			"/v1/audit?until=not-a-time",
			"/v1/audit?since=2026-05-02T00:00:00Z&until=2026-05-01T00:00:00Z",
			"/v1/audit?exclude_internal=maybe",
		}
		for _, u := range badURLs {
			if _, _, err := parseAuditFilters(httptest.NewRequest(http.MethodGet, u, nil)); err == nil {
				t.Errorf("parseAuditFilters(%q) expected error, got nil", u)
			}
		}
	})

	t.Run("matches and meta copy semantics", func(t *testing.T) {
		targetID := model.NewID()
		req := httptest.NewRequest(http.MethodGet,
			"/v1/audit?since=2026-05-01T00:00:00Z&until=2026-05-02T00:00:00Z&actor=user:alice&action=agent.&target_kind=core.agent&target_id="+targetID.String()+"&q=ALICE&exclude_action=agent.debug&exclude_internal=true", nil)
		f, filtered, err := parseAuditFilters(req)
		if err != nil || !filtered {
			t.Fatalf("parseAuditFilters() = (%+v, %v, %v)", f, filtered, err)
		}

		tsIn := model.NewTimestamp(time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC))
		tsBefore := model.NewTimestamp(time.Date(2026, 4, 30, 23, 0, 0, 0, time.UTC))
		tsAfter := model.NewTimestamp(time.Date(2026, 5, 2, 1, 0, 0, 0, time.UTC))

		baseEv := model.AuditEvent{
			OccurredAt: tsIn,
			Actor:      "user:alice",
			Action:     "agent.create",
			TargetKind: model.Kind("core.agent"),
			TargetID:   targetID,
		}
		if !f.matches(baseEv) {
			t.Fatal("expected base event to match")
		}

		// Out of window.
		evBefore := baseEv
		evBefore.OccurredAt = tsBefore
		if f.matches(evBefore) {
			t.Fatal("event before since should not match")
		}
		evAfter := baseEv
		evAfter.OccurredAt = tsAfter
		if f.matches(evAfter) {
			t.Fatal("event after until should not match")
		}

		// Excluded action prefix.
		evExcluded := baseEv
		evExcluded.Action = "agent.debug.trace"
		if f.matches(evExcluded) {
			t.Fatal("excluded action should not match")
		}

		// Internal action excluded.
		evInternal := baseEv
		evInternal.Action = "agent.read"
		if f.matches(evInternal) {
			t.Fatal("internal action should not match when exclude_internal=true")
		}

		// Meta copies exclude_action slice without aliasing.
		meta := f.meta()
		excluded, ok := meta["exclude_action"].([]string)
		if !ok || !slices.Equal(excluded, []string{"agent.debug"}) {
			t.Fatalf("meta exclude_action = %#v", meta["exclude_action"])
		}
		excluded[0] = "mutated"
		if f.excludeActions[0] != "agent.debug" {
			t.Fatal("mutating meta() aliased f.excludeActions")
		}
		if meta["exclude_internal"] != true {
			t.Fatalf("meta exclude_internal = %#v, want true", meta["exclude_internal"])
		}
	})

	t.Run("parseAuditFilterTime supports RFC3339 and RFC3339Nano", func(t *testing.T) {
		if _, err := parseAuditFilterTime("2026-05-01T12:00:00Z"); err != nil {
			t.Fatalf("RFC3339 failed: %v", err)
		}
		if _, err := parseAuditFilterTime("2026-05-01T12:00:00.123456789Z"); err != nil {
			t.Fatalf("RFC3339Nano failed: %v", err)
		}
		if _, err := parseAuditFilterTime("2026-05-01"); err == nil {
			t.Fatal("expected date-only string to fail")
		}
	})
}

func TestParseEffectiveRightsQuery_Coverage(t *testing.T) {
	subjID := model.NewID().String()
	nodeID := model.NewID().String()

	cases := []struct {
		name     string
		query    string
		wantType string
		wantKind string
		wantBad  string
	}{
		{
			name:     "valid user default subject_type",
			query:    "?subject_id=" + subjID + "&kind=agent&id=" + nodeID,
			wantType: "user",
			wantKind: "agent",
		},
		{
			name:     "valid token subject_type trimmed and lowercased",
			query:    "?subject_type=%20TOKEN%20&subject_id=" + subjID + "&kind=resource&id=" + nodeID,
			wantType: "token",
			wantKind: "resource",
		},
		{
			name:    "invalid subject_id",
			query:   "?subject_id=alice@example.com&kind=agent&id=" + nodeID,
			wantBad: "subject_id must be the id of the user or token",
		},
		{
			name:    "unsupported subject_type",
			query:   "?subject_type=group&subject_id=" + subjID + "&kind=agent&id=" + nodeID,
			wantBad: "unsupported subject_type (use user or token)",
		},
		{
			name:    "unsupported kind",
			query:   "?subject_id=" + subjID + "&kind=workspace&id=" + nodeID,
			wantBad: "kind must be agent, session or resource",
		},
		{
			name:    "invalid node id",
			query:   "?subject_id=" + subjID + "&kind=session&id=bad",
			wantBad: "id must be the id of the node",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q, bad := parseEffectiveRightsQuery(httptest.NewRequest(http.MethodGet, "/v1/auth/effective-rights"+tc.query, nil))
			if bad != tc.wantBad {
				t.Fatalf("bad = %q, want %q", bad, tc.wantBad)
			}
			if tc.wantBad == "" {
				if q.subjectType != tc.wantType || q.kind != tc.wantKind || q.nodeID.String() != nodeID {
					t.Fatalf("got %+v", q)
				}
			}
		})
	}
}

func TestParseLogFilterAndLevelParam_Coverage(t *testing.T) {
	t.Run("exact levels deduplicate and take precedence over legacy level", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v1/logs?module=api&levels=warn,,ERROR,warn&level=debug", nil)
		f, err := parseLogFilter(req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if f.Module != "api" || f.Min != nil || !slices.Equal(f.Levels, []slog.Level{slog.LevelWarn, slog.LevelError}) {
			t.Fatalf("filter = %+v", f)
		}
	})

	t.Run("unknown level in levels returns error", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v1/logs?levels=info,verbose", nil)
		if _, err := parseLogFilter(req); err == nil {
			t.Fatal("expected error for unknown level")
		}
	})

	t.Run("empty levels falls back to legacy level threshold", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v1/logs?levels=&level=warn", nil)
		f, err := parseLogFilter(req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if f.Min == nil || *f.Min != slog.LevelWarn {
			t.Fatalf("Min = %v, want WARN", f.Min)
		}
	})

	levelCases := []struct {
		in   string
		want slog.Level
	}{
		{"DEBUG", slog.LevelDebug},
		{"debug", slog.LevelDebug},
		{"WARN", slog.LevelWarn},
		{"warn", slog.LevelWarn},
		{"ERROR", slog.LevelError},
		{"error", slog.LevelError},
		{"INFO", slog.LevelInfo},
		{"anything", slog.LevelInfo},
	}
	for _, tc := range levelCases {
		if got := parseLevelParam(tc.in); got != tc.want {
			t.Errorf("parseLevelParam(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestAuthZenPaginationAndHelpers_Coverage(t *testing.T) {
	if got := authzenLimit(nil); got != authzenDefaultLimit {
		t.Fatalf("authzenLimit(nil) = %d, want %d", got, authzenDefaultLimit)
	}
	if got := authzenLimit(&azPageRequest{Limit: -5}); got != authzenDefaultLimit {
		t.Fatalf("authzenLimit(-5) = %d, want %d", got, authzenDefaultLimit)
	}
	if got := authzenLimit(&azPageRequest{Limit: 42}); got != 42 {
		t.Fatalf("authzenLimit(42) = %d, want 42", got)
	}
	if got := authzenLimit(&azPageRequest{Limit: authzenMaxLimit + 50}); got != authzenMaxLimit {
		t.Fatalf("authzenLimit(over max) = %d, want %d", got, authzenMaxLimit)
	}

	if got := authzenEncodeToken(""); got != "" {
		t.Fatalf("authzenEncodeToken(empty) = %q, want empty", got)
	}
	tok := authzenEncodeToken("25")
	if got := authzenDecodeToken(&azPageRequest{Token: tok}); got != "25" {
		t.Fatalf("authzenDecodeToken() = %q, want 25", got)
	}
	if got := authzenDecodeOffset(&azPageRequest{Token: tok}); got != 25 {
		t.Fatalf("authzenDecodeOffset(25) = %d, want 25", got)
	}
	if got := authzenDecodeOffset(&azPageRequest{Token: "!!!not-base64!!!"}); got != 0 {
		t.Fatalf("authzenDecodeOffset(bad) = %d, want 0", got)
	}
	if got := authzenDecodeOffset(&azPageRequest{Token: authzenEncodeToken("-3")}); got != 0 {
		t.Fatalf("authzenDecodeOffset(-3) = %d, want 0", got)
	}

	defSubj := &azSubject{Type: "user", ID: "def"}
	itemSubj := &azSubject{Type: "user", ID: "item"}
	if firstSubject(itemSubj, defSubj) != itemSubj || firstSubject(nil, defSubj) != defSubj {
		t.Fatal("firstSubject precedence mismatch")
	}
	defAct := &azAction{Name: "read"}
	itemAct := &azAction{Name: "write"}
	if firstAction(itemAct, defAct) != itemAct || firstAction(nil, defAct) != defAct {
		t.Fatal("firstAction precedence mismatch")
	}
	defRes := &azResource{Type: "agent", ID: "1"}
	itemRes := &azResource{Type: "agent", ID: "2"}
	if firstResource(itemRes, defRes) != itemRes || firstResource(nil, defRes) != defRes {
		t.Fatal("firstResource precedence mismatch")
	}

	props := map[string]any{"blank": "   ", "code": 404, "label": " ok "}
	if got := propString(props, "missing", "blank", "label"); got != "ok" {
		t.Fatalf("propString() = %q, want ok", got)
	}
	if got := propString(props, "code"); got != "404" {
		t.Fatalf("propString(code) = %q, want 404", got)
	}
	if got := propString(props, "missing"); got != "" {
		t.Fatalf("propString(missing) = %q, want empty", got)
	}
}

func TestListResponseMarshaling_Coverage(t *testing.T) {
	emptyBytes, err := json.Marshal(ListResponse[string]{})
	if err != nil {
		t.Fatalf("marshal empty ListResponse: %v", err)
	}
	if string(emptyBytes) != `{"items":[],"has_more":false}` {
		t.Fatalf("empty ListResponse = %s, want %s", emptyBytes, `{"items":[],"has_more":false}`)
	}

	populatedBytes, err := json.Marshal(ListResponse[string]{
		Items:   []string{"a", "b"},
		Cursor:  "next-1",
		HasMore: true,
	})
	if err != nil {
		t.Fatalf("marshal populated ListResponse: %v", err)
	}
	if string(populatedBytes) != `{"items":["a","b"],"cursor":"next-1","has_more":true}` {
		t.Fatalf("populated ListResponse = %s", populatedBytes)
	}
}
