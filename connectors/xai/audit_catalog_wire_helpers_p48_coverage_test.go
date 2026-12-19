// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package xai

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/modelprovider"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestXAIHelpersTimeFloatUnavailableAndTeamFindingP48(t *testing.T) {
	if !parseTime("").IsZero() || !parseTime("not-a-time").IsZero() {
		t.Fatalf("parseTime(empty/invalid) should be zero")
	}
	wantT := time.Date(2026, 7, 4, 8, 30, 0, 0, time.UTC)
	if got := parseTime(" 2026-07-04T10:30:00+02:00 "); !got.Equal(wantT) || got.Location() != time.UTC {
		t.Fatalf("parseTime(offset) = %v, want %v UTC", got, wantT)
	}

	if got := parseFloat(" 12.5 "); got != 12.5 {
		t.Fatalf("parseFloat(12.5) = %v", got)
	}
	for _, bad := range []string{"", "-1.5", "NaN", "abc"} {
		if got := parseFloat(bad); got != 0 {
			t.Errorf("parseFloat(%q) = %v, want 0", bad, got)
		}
	}

	if got := firstNonEmpty("", "", "hit", "next"); got != "hit" {
		t.Fatalf("firstNonEmpty = %q, want hit", got)
	}
	if got := firstNonEmpty("", ""); got != "" {
		t.Fatalf("firstNonEmpty(all empty) = %q, want empty", got)
	}

	if isUnavailable(nil) || isUnavailable(errors.New("status 500")) {
		t.Fatalf("isUnavailable should be false for nil and 500")
	}
	if !isUnavailable(errors.New("GET /x: status 403")) || !isUnavailable(errors.New("GET /x: status 404")) {
		t.Fatalf("isUnavailable should be true for 403 and 404")
	}

	src := New()
	src.now = func() time.Time { return wantT }

	tf := src.teamUnresolvedFinding()
	if tf.Kind != "posture" || tf.Severity != model.SeverityMedium || tf.SubjectKind != subjectTeam || tf.SubjectRef != "xai" || !tf.OccurredAt.Equal(wantT) {
		t.Fatalf("teamUnresolvedFinding = %+v", tf)
	}

	cs := src.costSample("team-1", "INV-99", 4_250_000, wantT, model.ProvenanceBilled)
	if cs.ProviderRef != modelprovider.ProviderXAI || cs.WorkspaceRef != "team-1" || cs.SessionRef != "INV-99" || cs.CostMicroUSD != 4_250_000 || cs.Provenance != model.ProvenanceBilled || cs.CostType != costTypeXAI {
		t.Fatalf("costSample = %+v", cs)
	}
}

func TestXAIWireFlexBoolFlexIntAndAuditCursorP48(t *testing.T) {
	var fb flexBool
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{"true", true},
		{`"true"`, true},
		{"false", false},
		{`"false"`, false},
		{`"notabool"`, false},
	} {
		if err := fb.UnmarshalJSON([]byte(tc.raw)); err != nil || bool(fb) != tc.want {
			t.Errorf("flexBool(%s) = (%v, %v), want (%v, nil)", tc.raw, fb, err, tc.want)
		}
	}

	var fi flexInt
	for _, tc := range []struct {
		raw  string
		want int
	}{
		{"120", 120},
		{`"450"`, 450},
		{"null", 0},
		{`""`, 0},
		{`"oops"`, 0},
	} {
		if err := fi.UnmarshalJSON([]byte(tc.raw)); err != nil || int(fi) != tc.want {
			t.Errorf("flexInt(%s) = (%v, %v), want (%v, nil)", tc.raw, fi, err, tc.want)
		}
	}

	// nextCursor precedence: NextPageToken > PaginationToken > HasMore+Cursor > empty.
	if tok, mode := (auditEventsResponse{NextPageToken: "n1", PaginationToken: "p1", HasMore: true, Cursor: "c1"}).nextCursor(); tok != "n1" || mode != "live" {
		t.Fatalf("nextCursor(live) = (%q, %q)", tok, mode)
	}
	if tok, mode := (auditEventsResponse{PaginationToken: "p1", HasMore: true, Cursor: "c1"}).nextCursor(); tok != "p1" || mode != "pagination" {
		t.Fatalf("nextCursor(pagination) = (%q, %q)", tok, mode)
	}
	if tok, mode := (auditEventsResponse{HasMore: true, Cursor: "c1"}).nextCursor(); tok != "c1" || mode != "cursor" {
		t.Fatalf("nextCursor(cursor) = (%q, %q)", tok, mode)
	}
	if tok, mode := (auditEventsResponse{HasMore: false, Cursor: "c1"}).nextCursor(); tok != "" || mode != "" {
		t.Fatalf("nextCursor(done) = (%q, %q)", tok, mode)
	}

	ev := auditEvent{
		User:  auditUser{UserID: "u1", Email: "u@example.com", GivenName: "Ada"},
		Actor: auditUser{ID: "a1", Name: "Bot"},
	}
	parts := ev.detailParts("ev_1", "2026-07-04T00:00:00Z", "key rotated")
	joined := strings.Join(parts, "|")
	if !strings.Contains(joined, "user.id=u1") || !strings.Contains(joined, "actor.id=a1") || !strings.Contains(joined, "key rotated") {
		t.Fatalf("detailParts = %q", joined)
	}

	src := New()
	fixed := time.Date(2026, 7, 4, 12, 0, 0, 0, time.UTC)
	src.now = func() time.Time { return fixed }
	af := src.auditUnavailableFinding("team-9")
	if af.Kind != "posture" || af.Severity != model.SeverityMedium || af.SubjectKind != subjectAuditEvent || af.SubjectRef != "xai" || !af.OccurredAt.Equal(fixed) {
		t.Fatalf("auditUnavailableFinding = %+v", af)
	}
}

func TestXAICatalogCapHelpersP48(t *testing.T) {
	origLen := len(chatCaps)
	got := withCaps(modelprovider.CapVision)
	if len(got) != origLen+1 || len(chatCaps) != origLen {
		t.Fatalf("withCaps = %v (chatCaps len %d)", got, len(chatCaps))
	}

	if !hasPrefix("grok-4.20-0309", "grok-4.20") || !hasPrefix("grok", "grok") || !hasPrefix("grok", "") {
		t.Fatalf("hasPrefix positive cases failed")
	}
	if hasPrefix("grok", "grok-4") || hasPrefix("abc", "xyz") {
		t.Fatalf("hasPrefix negative cases failed")
	}

	merged := mergeCaps(
		[]modelprovider.Capability{modelprovider.CapStreaming, modelprovider.CapToolUse},
		[]modelprovider.Capability{modelprovider.CapToolUse, modelprovider.CapVision, modelprovider.CapStreaming},
	)
	if len(merged) != 3 || merged[0] != modelprovider.CapStreaming || merged[1] != modelprovider.CapToolUse || merged[2] != modelprovider.CapVision {
		t.Fatalf("mergeCaps = %v", merged)
	}
}
