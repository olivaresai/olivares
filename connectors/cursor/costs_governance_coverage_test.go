// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cursor

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/redact"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestCentsToMicroUSDCoverage(t *testing.T) {
	tests := []struct {
		name  string
		cents float64
		want  int64
	}{
		{"zero", 0, 0},
		{"negative", -5.25, 0},
		{"nan", math.NaN(), 0},
		{"one_cent", 1.0, 10_000},
		{"fractional_round_down", 20.18232, 201_823},
		{"fractional_round_up", 0.00016, 2},
		{"hundred_cents", 100.5, 1_005_000},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := centsToMicroUSD(tc.cents); got != tc.want {
				t.Errorf("centsToMicroUSD(%v) = %d, want %d", tc.cents, got, tc.want)
			}
		})
	}
}

func TestMillisTimeAndHelpersCoverage(t *testing.T) {
	t.Run("millisTime", func(t *testing.T) {
		tests := []struct {
			name     string
			in       string
			wantZero bool
			wantUnix int64
		}{
			{"empty", "", true, 0},
			{"whitespace", "   ", true, 0},
			{"invalid", "not-a-number", true, 0},
			{"zero", "0", true, 0},
			{"negative", "-1000", true, 0},
			{"valid", "1717200000000", false, 1717200000},
			{"trimmed_valid", "  1717200000500 ", false, 1717200000},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				got := millisTime(tc.in)
				if tc.wantZero {
					if !got.IsZero() {
						t.Errorf("millisTime(%q) = %v, want zero", tc.in, got)
					}
					return
				}
				if got.IsZero() || got.Unix() != tc.wantUnix || got.Location() != time.UTC {
					t.Errorf("millisTime(%q) = %v, want unix %d UTC", tc.in, got, tc.wantUnix)
				}
			})
		}
	})

	t.Run("firstNonEmpty", func(t *testing.T) {
		tests := []struct {
			vals []string
			want string
		}{
			{nil, ""},
			{[]string{"", ""}, ""},
			{[]string{"", "second", "third"}, "second"},
			{[]string{"first", "second"}, "first"},
		}
		for _, tc := range tests {
			if got := firstNonEmpty(tc.vals...); got != tc.want {
				t.Errorf("firstNonEmpty(%v) = %q, want %q", tc.vals, got, tc.want)
			}
		}
	})

	t.Run("lowered_and_millisString", func(t *testing.T) {
		if got := lowered("  Alice@Example.COM "); got != "alice@example.com" {
			t.Errorf("lowered = %q, want alice@example.com", got)
		}
		if got := millisString(1717200000000); got != "1717200000000" {
			t.Errorf("millisString = %q", got)
		}
	})

	t.Run("isUnavailable", func(t *testing.T) {
		tests := []struct {
			name string
			err  error
			want bool
		}{
			{"nil", nil, false},
			{"403", errors.New("cursor: GET /teams/members: status 403: forbidden"), true},
			{"404", errors.New("cursor: POST /teams/spend: status 404: not found"), true},
			{"500", errors.New("cursor: GET /teams/members: status 500: error"), false},
			{"transport", errors.New("dial tcp: connection refused"), false},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				if got := isUnavailable(tc.err); got != tc.want {
					t.Errorf("isUnavailable(%v) = %v, want %v", tc.err, got, tc.want)
				}
			})
		}
	})
}

func TestActorRefCoverage(t *testing.T) {
	byEmail := map[string]memberEntry{
		"alice@example.com": {ID: "usr_alice", Email: "alice@example.com"},
		"noid@example.com":  {ID: "", Email: "noid@example.com"},
	}

	tests := []struct {
		name           string
		attributeEmail bool
		event          usageEvent
		want           string
	}{
		{
			name:  "service_account_preferred",
			event: usageEvent{ServiceAccountID: "sa_1", UserEmail: "alice@example.com"},
			want:  "svc:sa_1",
		},
		{
			name:  "empty_email_and_sa",
			event: usageEvent{},
			want:  "",
		},
		{
			name:           "attribute_email_opt_in",
			attributeEmail: true,
			event:          usageEvent{UserEmail: "alice@example.com"},
			want:           "alice@example.com",
		},
		{
			name:  "mapped_member_case_insensitive",
			event: usageEvent{UserEmail: "  ALICE@Example.com "},
			want:  "usr_alice",
		},
		{
			name:  "member_with_empty_id_falls_back_to_hash",
			event: usageEvent{UserEmail: "noid@example.com"},
			want:  "u:" + redact.Hash("noid@example.com"),
		},
		{
			name:  "unmapped_email_hashed",
			event: usageEvent{UserEmail: "ghost@example.com"},
			want:  "u:" + redact.Hash("ghost@example.com"),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := New()
			s.attributeEmail = tc.attributeEmail
			if got := s.actorRef(tc.event, byEmail); got != tc.want {
				t.Errorf("actorRef = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBudgetFindingCoverage(t *testing.T) {
	fixed := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return fixed }

	ptr := func(v float64) *float64 { return &v }

	tests := []struct {
		name     string
		entry    spendEntry
		wantOK   bool
		wantSev  model.Severity
		wantRef  string
		wantWord string
	}{
		{
			name:   "nil_limit",
			entry:  spendEntry{UserID: "u1", OverallSpendCents: 99999},
			wantOK: false,
		},
		{
			name:   "zero_limit",
			entry:  spendEntry{UserID: "u1", OverallSpendCents: 100, MonthlyLimitDollars: ptr(0)},
			wantOK: false,
		},
		{
			name:   "negative_limit",
			entry:  spendEntry{UserID: "u1", OverallSpendCents: 100, MonthlyLimitDollars: ptr(-10)},
			wantOK: false,
		},
		{
			name:   "below_warn_threshold",
			entry:  spendEntry{UserID: "u1", OverallSpendCents: 7900, MonthlyLimitDollars: ptr(100)},
			wantOK: false,
		},
		{
			name:     "at_warn_threshold",
			entry:    spendEntry{UserID: "u1", Email: "u1@example.com", OverallSpendCents: 8000, MonthlyLimitDollars: ptr(100)},
			wantOK:   true,
			wantSev:  model.SeverityMedium,
			wantRef:  "u1",
			wantWord: "approaching",
		},
		{
			name:     "over_limit_without_userid_uses_email_hash",
			entry:    spendEntry{Email: "u2@example.com", OverallSpendCents: 12500, MonthlyLimitDollars: ptr(100)},
			wantOK:   true,
			wantSev:  model.SeverityHigh,
			wantRef:  redact.Hash("u2@example.com"),
			wantWord: "over",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f, ok := s.budgetFinding(tc.entry)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if f.Severity != tc.wantSev {
				t.Errorf("Severity = %q, want %q", f.Severity, tc.wantSev)
			}
			if f.SubjectRef != tc.wantRef {
				t.Errorf("SubjectRef = %q, want %q", f.SubjectRef, tc.wantRef)
			}
			if !strings.Contains(f.Title, tc.wantWord) {
				t.Errorf("Title = %q, want substring %q", f.Title, tc.wantWord)
			}
			if !f.OccurredAt.Equal(fixed) {
				t.Errorf("OccurredAt = %v, want %v", f.OccurredAt, fixed)
			}
		})
	}
}

func TestAuditAndMemberFindingCoverage(t *testing.T) {
	fixed := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return fixed }

	t.Run("auditFinding", func(t *testing.T) {
		tests := []struct {
			name      string
			event     auditEvent
			wantTitle string
			wantAt    time.Time
		}{
			{
				name: "valid_timestamp_and_type",
				event: auditEvent{
					EventID:   "evt_1",
					Timestamp: "1717200000000",
					EventType: "member.invited",
					UserEmail: "admin@example.com",
					IPAddress: "198.51.100.1",
					EventData: json.RawMessage(`{"role":"member"}`),
				},
				wantTitle: "Cursor audit: member.invited",
				wantAt:    time.UnixMilli(1717200000000).UTC(),
			},
			{
				name: "missing_timestamp_and_type_fallback",
				event: auditEvent{
					EventID:   "evt_2",
					Timestamp: "bad",
				},
				wantTitle: "Cursor audit: event",
				wantAt:    fixed,
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				f := s.auditFinding(tc.event)
				if f.Title != tc.wantTitle {
					t.Errorf("Title = %q, want %q", f.Title, tc.wantTitle)
				}
				if !f.OccurredAt.Equal(tc.wantAt) {
					t.Errorf("OccurredAt = %v, want %v", f.OccurredAt, tc.wantAt)
				}
				if f.SubjectRef != tc.event.EventID || f.Kind != findingKindActivity {
					t.Errorf("unexpected finding metadata: %+v", f)
				}
			})
		}
	})

	t.Run("memberFinding", func(t *testing.T) {
		tests := []struct {
			name      string
			member    memberEntry
			wantRef   string
			wantTitle string
		}{
			{
				name:      "active_with_role",
				member:    memberEntry{ID: "m1", Email: "a@example.com", Role: "admin"},
				wantRef:   "m1",
				wantTitle: "Cursor team member (admin, active)",
			},
			{
				name:      "removed_without_id_or_role",
				member:    memberEntry{Email: "b@example.com", IsRemoved: true},
				wantRef:   redact.Hash("b@example.com"),
				wantTitle: "Cursor team member (member, removed)",
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				f := s.memberFinding(tc.member)
				if f.SubjectRef != tc.wantRef {
					t.Errorf("SubjectRef = %q, want %q", f.SubjectRef, tc.wantRef)
				}
				if f.Title != tc.wantTitle {
					t.Errorf("Title = %q, want %q", f.Title, tc.wantTitle)
				}
			})
		}
	})
}

func TestDescriptorOpenCloseAndAuditWindowCoverage(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name || d.Type != sdk.TypeSource || len(d.ConfigFields) == 0 {
		t.Fatalf("unexpected Descriptor: %+v", d)
	}

	fixed := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return fixed }

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"base_url":  "https://cursor.internal///",
		"lookback":  "12h",
		"page_size": "0",  // non-positive ignored; keeps default
		"max_pages": "-3", // non-positive ignored; keeps default
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.baseURL != "https://cursor.internal" {
		t.Errorf("baseURL = %q, want https://cursor.internal", s.baseURL)
	}
	if s.pageSize != defaultPageSize || s.maxPages != defaultMaxPages {
		t.Errorf("pageSize/maxPages = %d/%d, want %d/%d", s.pageSize, s.maxPages, defaultPageSize, defaultMaxPages)
	}
	q := url.Values{}
	s.auditWindow(q)
	if q.Get("startTime") != millisString(fixed.Add(-12*time.Hour).UnixMilli()) {
		t.Errorf("startTime = %q", q.Get("startTime"))
	}
	if q.Get("endTime") != millisString(fixed.UnixMilli()) {
		t.Errorf("endTime = %q", q.Get("endTime"))
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close: %v", err)
	}
}

type funcDoer func(req *http.Request) (*http.Response, error)

func (f funcDoer) Do(req *http.Request) (*http.Response, error) { return f(req) }

func TestClientDoErrorsAndNilOutCoverage(t *testing.T) {
	t.Run("nil_out_discards_body", func(t *testing.T) {
		var gotQuery string
		c := newClient("https://api.example/", "secret-key", funcDoer(func(req *http.Request) (*http.Response, error) {
			gotQuery = req.URL.RawQuery
			return resp(200, `{"ok":true}`), nil
		}))
		q := url.Values{"page": {"2"}}
		if err := c.getJSON(context.Background(), "/teams/members", q, nil); err != nil {
			t.Fatalf("getJSON: %v", err)
		}
		if gotQuery != "page=2" {
			t.Errorf("query = %q, want page=2", gotQuery)
		}
	})

	t.Run("invalid_json_decode_error", func(t *testing.T) {
		c := newClient("https://api.example", "k", funcDoer(func(*http.Request) (*http.Response, error) {
			return resp(200, `{broken`), nil
		}))
		var out membersResponse
		if err := c.getJSON(context.Background(), "/teams/members", nil, &out); err == nil || !strings.Contains(err.Error(), "decode") {
			t.Fatalf("expected decode error, got %v", err)
		}
	})

	t.Run("transport_error", func(t *testing.T) {
		c := newClient("https://api.example", "k", funcDoer(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("network down")
		}))
		var out spendResponse
		if err := c.postJSON(context.Background(), spendPath, spendRequest{Page: 1}, &out); err == nil || !strings.Contains(err.Error(), "network down") {
			t.Fatalf("expected transport error, got %v", err)
		}
	})

	t.Run("spend_and_audit_404_degrade", func(t *testing.T) {
		s := New()
		s.doer = funcDoer(func(*http.Request) (*http.Response, error) {
			return resp(404, `{"error":"not found"}`), nil
		})
		s.now = func() time.Time { return time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC) }
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"api_key": "k", "members": "false", "usage": "false", "spend": "true", "audit": "true",
		}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		sink := &captureSink{}
		if err := s.Gather(context.Background(), sink); err != nil {
			t.Fatalf("Gather: %v", err)
		}
		fs := sink.findings()
		if len(fs) != 2 {
			t.Fatalf("got %d findings, want 2 unavailable posture findings", len(fs))
		}
	})
}
