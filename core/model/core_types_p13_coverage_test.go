// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package model

import (
	"encoding/json"
	"testing"
	"time"
)

func TestEvidenceOperationStateValidAndTerminalP13(t *testing.T) {
	t.Parallel()

	cases := []struct {
		state    EvidenceOperationState
		valid    bool
		terminal bool
	}{
		{EvidenceOpClaimed, true, false},
		{EvidenceOpCompleted, true, true},
		{EvidenceOpNotSent, true, true},
		{EvidenceOpUnknown, true, true},
		{EvidenceOpBlocked, true, true},
		{EvidenceOpWithheld, true, true},
		{EvidenceOpRefused, true, false},
		{"", false, false},
		{"CLAIMED", false, false},
		{"pending", false, false},
	}

	for _, tc := range cases {
		if got := tc.state.Valid(); got != tc.valid {
			t.Errorf("EvidenceOperationState(%q).Valid() = %v, want %v", tc.state, got, tc.valid)
		}
		if got := tc.state.Terminal(); got != tc.terminal {
			t.Errorf("EvidenceOperationState(%q).Terminal() = %v, want %v", tc.state, got, tc.terminal)
		}
	}
}

func TestIDAndTenantIDHelpersP13(t *testing.T) {
	t.Parallel()

	id := NewID()
	if id.IsZero() {
		t.Fatalf("NewID() returned zero ID")
	}
	parsedID, err := ParseID(id.String())
	if err != nil || parsedID != id {
		t.Fatalf("ParseID(%q) = (%q, %v), want (%q, nil)", id, parsedID, err, id)
	}
	if _, err := ParseID("not-a-uuid"); err == nil {
		t.Fatalf("ParseID(invalid) succeeded, want error")
	}
	if !ID("").IsZero() || !ID(nilUUID).IsZero() {
		t.Fatalf("empty and nilUUID IDs must report IsZero() == true")
	}

	tid := NewTenantID()
	if tid.IsZero() || tid.IsSystem() {
		t.Fatalf("NewTenantID() = %q: IsZero=%v, IsSystem=%v", tid, tid.IsZero(), tid.IsSystem())
	}
	parsedTID, err := ParseTenantID(tid.String())
	if err != nil || parsedTID != tid {
		t.Fatalf("ParseTenantID(%q) = (%q, %v), want (%q, nil)", tid, parsedTID, err, tid)
	}
	sysTID, err := ParseTenantID(string(SystemTenantID))
	if err != nil || sysTID != SystemTenantID || !sysTID.IsSystem() || sysTID.IsZero() {
		t.Fatalf("ParseTenantID(SystemTenantID) = (%q, %v)", sysTID, err)
	}
	if _, err := ParseTenantID("bad-tenant"); err == nil {
		t.Fatalf("ParseTenantID(invalid) succeeded, want error")
	}
	if !TenantID("").IsZero() || !TenantID(nilUUID).IsZero() {
		t.Fatalf("empty and nilUUID TenantIDs must report IsZero() == true")
	}
}

func TestTimestampRoundTripAndOrderingP13(t *testing.T) {
	t.Parallel()

	loc := time.FixedZone("UTC+2", 2*3600)
	t1 := time.Date(2026, 6, 15, 14, 30, 45, 123456789, loc)
	ts1 := NewTimestamp(t1)
	if ts1.IsZero() {
		t.Fatalf("NewTimestamp(non-zero).IsZero() = true")
	}
	if got := ts1.String(); got != "2026-06-15T12:30:45.123456789Z" {
		t.Fatalf("ts1.String() = %q, want UTC canonical text", got)
	}
	if ts1.Time().Location() != time.UTC {
		t.Fatalf("ts1.Time() should be UTC, got %v", ts1.Time().Location())
	}

	parsed, err := ParseTimestamp(ts1.String())
	if err != nil {
		t.Fatalf("ParseTimestamp(%q) unexpected error: %v", ts1.String(), err)
	}
	if !parsed.Time().Equal(ts1.Time()) {
		t.Fatalf("parsed time %v != original %v", parsed.Time(), ts1.Time())
	}

	if _, err := ParseTimestamp("not-a-timestamp"); err == nil {
		t.Fatalf("ParseTimestamp(invalid) succeeded, want error")
	}

	ts2 := NewTimestamp(t1.Add(time.Nanosecond))
	if !ts1.Before(ts2) || ts2.Before(ts1) || ts1.Before(ts1) {
		t.Fatalf("Before ordering mismatch: ts1=%s ts2=%s", ts1, ts2)
	}

	var zero Timestamp
	if !zero.IsZero() {
		t.Fatalf("zero Timestamp must report IsZero() == true")
	}
	if zero.String() == "" {
		t.Fatalf("zero Timestamp.String() must not be empty")
	}

	now := (SystemClock{}).Now()
	if now.IsZero() || now.Time().Location() != time.UTC {
		t.Fatalf("SystemClock.Now() returned invalid timestamp: %v", now)
	}
}

func TestFilterOpValidAndRefusalDayP13(t *testing.T) {
	t.Parallel()

	validOps := []Op{
		OpEq, OpNe, OpLt, OpLte, OpGt, OpGte,
		OpLike, OpIn, OpEqOrUnset, OpUnsetOrGt, OpIsNull, OpNotNull,
	}
	for _, op := range validOps {
		if !op.Valid() {
			t.Errorf("Op(%q).Valid() = false, want true", op)
		}
	}
	for _, bad := range []Op{"", "EQ", "ilike", "contains", "between"} {
		if bad.Valid() {
			t.Errorf("Op(%q).Valid() = true, want false", bad)
		}
	}

	// 2026-06-16 01:00 UTC+3 is still 2026-06-15 in UTC.
	loc := time.FixedZone("UTC+3", 3*3600)
	local := time.Date(2026, 6, 16, 1, 0, 0, 0, loc)
	if got := RefusalDay(local); got != "2026-06-15" {
		t.Fatalf("RefusalDay() = %q, want 2026-06-15", got)
	}
}

func TestJSONArrayMarshalP13(t *testing.T) {
	t.Parallel()

	var nilArr JSONArray[string]
	b, err := json.Marshal(nilArr)
	if err != nil {
		t.Fatalf("marshal nil JSONArray: %v", err)
	}
	if string(b) != "[]" {
		t.Fatalf("marshal nil JSONArray = %q, want []", string(b))
	}

	emptyArr := JSONArray[int]{}
	b, err = json.Marshal(emptyArr)
	if err != nil {
		t.Fatalf("marshal empty JSONArray: %v", err)
	}
	if string(b) != "[]" {
		t.Fatalf("marshal empty JSONArray = %q, want []", string(b))
	}

	popArr := JSONArray[string]{"a", "b"}
	b, err = json.Marshal(popArr)
	if err != nil {
		t.Fatalf("marshal populated JSONArray: %v", err)
	}
	if string(b) != `["a","b"]` {
		t.Fatalf("marshal populated JSONArray = %q, want [\"a\",\"b\"]", string(b))
	}
}
