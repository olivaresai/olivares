// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package model

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"
)

func TestTimestampLifecycleAndOrderingP24(t *testing.T) {
	t.Parallel()

	loc := time.FixedZone("UTC+2", 2*3600)
	src := time.Date(2026, time.May, 10, 14, 30, 45, 123456789, loc)
	ts := NewTimestamp(src)

	if ts.IsZero() {
		t.Fatal("NewTimestamp(non-zero).IsZero() = true, want false")
	}
	wantStr := "2026-05-10T12:30:45.123456789Z"
	if got := ts.String(); got != wantStr {
		t.Fatalf("String() = %q, want %q", got, wantStr)
	}
	if !ts.Time().Equal(src.UTC()) || ts.Time().Location() != time.UTC {
		t.Fatalf("Time() = %v (%v), want UTC %v", ts.Time(), ts.Time().Location(), src.UTC())
	}

	parsed, err := ParseTimestamp(wantStr)
	if err != nil {
		t.Fatalf("ParseTimestamp(%q) unexpected error: %v", wantStr, err)
	}
	if parsed.String() != wantStr {
		t.Fatalf("parsed.String() = %q, want %q", parsed.String(), wantStr)
	}

	later := NewTimestamp(src.Add(time.Nanosecond))
	if !ts.Before(later) || later.Before(ts) || ts.Before(ts) {
		t.Fatalf("Before() ordering failed for %s vs %s", ts, later)
	}

	var zero Timestamp
	if !zero.IsZero() {
		t.Fatal("zero Timestamp.IsZero() = false, want true")
	}
	if zero.String() == "" {
		t.Fatal("zero Timestamp.String() = empty, want canonical zero timestamp")
	}

	if _, err := ParseTimestamp("not-a-timestamp"); err == nil {
		t.Fatal("ParseTimestamp(invalid) = nil error, want error")
	}
	if _, err := ParseTimestamp("2026-05-10T12:30:45Z"); err == nil {
		t.Fatal("ParseTimestamp(missing fractional digits) = nil error, want error")
	}
	if now := (SystemClock{}).Now(); now.IsZero() {
		t.Fatal("SystemClock.Now().IsZero() = true, want false")
	}
}

func TestIDAndTenantIDValidationP24(t *testing.T) {
	t.Parallel()

	id := NewID()
	if id.IsZero() || len(id.String()) != 36 {
		t.Fatalf("NewID() = %q, want non-zero 36-char UUID", id)
	}
	parsedID, err := ParseID(id.String())
	if err != nil || parsedID != id {
		t.Fatalf("ParseID(%q) = (%q, %v), want (%q, nil)", id, parsedID, err, id)
	}
	if _, err := ParseID("bad-uuid"); err == nil {
		t.Fatal("ParseID(bad-uuid) = nil error, want error")
	}
	if !ID("").IsZero() || !ID(nilUUID).IsZero() {
		t.Fatal("empty and nilUUID IDs must report IsZero() == true")
	}

	tid := NewTenantID()
	if tid.IsZero() || tid.IsSystem() {
		t.Fatalf("NewTenantID() = %q, want non-zero non-system tenant", tid)
	}
	parsedTID, err := ParseTenantID(tid.String())
	if err != nil || parsedTID != tid {
		t.Fatalf("ParseTenantID(%q) = (%q, %v), want (%q, nil)", tid, parsedTID, err, tid)
	}
	sysTID, err := ParseTenantID(string(SystemTenantID))
	if err != nil || !sysTID.IsSystem() || sysTID.IsZero() {
		t.Fatalf("ParseTenantID(SystemTenantID) = (%q, %v), want system non-zero", sysTID, err)
	}
	if _, err := ParseTenantID("not-a-uuid"); err == nil {
		t.Fatal("ParseTenantID(invalid) = nil error, want error")
	}
	if !TenantID("").IsZero() || !TenantID(nilUUID).IsZero() {
		t.Fatal("empty and nilUUID TenantIDs must report IsZero() == true")
	}
}

func TestJSONArrayMarshalAndRefusalDayP24(t *testing.T) {
	t.Parallel()

	var nilArr JSONArray[string]
	gotNil, err := json.Marshal(nilArr)
	if err != nil || string(gotNil) != "[]" {
		t.Fatalf("json.Marshal(nil JSONArray) = (%q, %v), want (\"[]\", nil)", gotNil, err)
	}

	emptyArr := JSONArray[int]{}
	gotEmpty, err := json.Marshal(emptyArr)
	if err != nil || string(gotEmpty) != "[]" {
		t.Fatalf("json.Marshal(empty JSONArray) = (%q, %v), want (\"[]\", nil)", gotEmpty, err)
	}

	filled := JSONArray[string]{"alpha", "beta"}
	gotFilled, err := json.Marshal(filled)
	if err != nil || string(gotFilled) != `["alpha","beta"]` {
		t.Fatalf("json.Marshal(filled JSONArray) = (%q, %v), want ([\"alpha\",\"beta\"], nil)", gotFilled, err)
	}

	// RefusalDay normalizes to UTC date boundary.
	lateLocal := time.Date(2026, time.July, 4, 23, 30, 0, 0, time.FixedZone("UTC-2", -2*3600))
	if got, want := RefusalDay(lateLocal), "2026-07-05"; got != want {
		t.Fatalf("RefusalDay(%v) = %q, want %q", lateLocal, got, want)
	}
}

func TestFilterOpAndSQLKindP24(t *testing.T) {
	t.Parallel()

	validOps := []Op{
		OpEq, OpNe, OpLt, OpLte, OpGt, OpGte, OpLike, OpIn,
		OpEqOrUnset, OpUnsetOrGt, OpIsNull, OpNotNull,
	}
	for _, op := range validOps {
		if !op.Valid() {
			t.Fatalf("Op(%q).Valid() = false, want true", op)
		}
	}
	for _, bad := range []Op{"", "EQ", "ilike", "not_in"} {
		if bad.Valid() {
			t.Fatalf("Op(%q).Valid() = true, want false", bad)
		}
	}

	kindTests := []struct {
		kind      SQLKind
		wantValid bool
		wantStr   string
	}{
		{KindText, true, "text"},
		{KindInt, true, "int"},
		{KindFloat, true, "float"},
		{KindBool, true, "bool"},
		{KindJSON, true, "json"},
		{KindTimestamp, true, "timestamp"},
		{KindUUID, true, "uuid"},
		{KindBytes, true, "bytes"},
		{SQLKind(-1), false, "invalid"},
		{SQLKind(99), false, "invalid"},
	}
	for _, tc := range kindTests {
		if got := tc.kind.Valid(); got != tc.wantValid {
			t.Fatalf("SQLKind(%d).Valid() = %v, want %v", tc.kind, got, tc.wantValid)
		}
		if got := tc.kind.String(); got != tc.wantStr {
			t.Fatalf("SQLKind(%d).String() = %q, want %q", tc.kind, got, tc.wantStr)
		}
	}
}

func TestRecordAccessorsP24(t *testing.T) {
	t.Parallel()

	rec := Record{}
	rec.Set("s", "hello")
	rec.Set("i", int64(42))
	rec.Set("f", 3.5)
	rec.Set("b", true)
	rec.Set("raw", []byte{0xde, 0xad})
	rec.Set("nilcol", nil)

	if !rec.IsNull("missing") || !rec.IsNull("nilcol") || rec.IsNull("s") {
		t.Fatal("IsNull() mismatch on missing/nil/populated columns")
	}
	if got := rec.String("s"); got != "hello" {
		t.Fatalf("String(s) = %q, want hello", got)
	}
	if got := rec.String("i"); got != "" {
		t.Fatalf("String(i) = %q, want empty on type mismatch", got)
	}
	if got := rec.Int("i"); got != 42 {
		t.Fatalf("Int(i) = %d, want 42", got)
	}
	if got := rec.Int("s"); got != 0 {
		t.Fatalf("Int(s) = %d, want 0 on type mismatch", got)
	}
	if got := rec.Float("f"); got != 3.5 {
		t.Fatalf("Float(f) = %v, want 3.5", got)
	}
	if got := rec.Float("i"); got != 0 {
		t.Fatalf("Float(i) = %v, want 0 on type mismatch", got)
	}
	if !rec.Bool("b") || rec.Bool("s") {
		t.Fatal("Bool() mismatch on valid/mismatched columns")
	}
	if !bytes.Equal(rec.Bytes("raw"), []byte{0xde, 0xad}) || rec.Bytes("s") != nil {
		t.Fatal("Bytes() mismatch on valid/mismatched columns")
	}
}

func TestLineageEpochKindVocabularyP24(t *testing.T) {
	t.Parallel()

	relations := []Kind{
		"core.session",
		"core.agent",
		"core.resource",
		"core.workspace",
		"core.agent_group",
		"core.agent_group_member",
	}
	for _, rel := range relations {
		epoch, ok := LineageEpochKind(rel)
		if !ok || epoch != rel+"_lineage_epoch" {
			t.Fatalf("LineageEpochKind(%q) = (%q, %v), want (%q, true)", rel, epoch, ok, rel+"_lineage_epoch")
		}
		if !IsLineageEpochKind(epoch) {
			t.Fatalf("IsLineageEpochKind(%q) = false, want true", epoch)
		}
		if IsLineageEpochKind(rel) {
			t.Fatalf("IsLineageEpochKind(%q) = true, want false for base relation", rel)
		}
	}

	if epoch, ok := LineageEpochKind("core.unknown"); ok || epoch != "" {
		t.Fatalf("LineageEpochKind(core.unknown) = (%q, %v), want (\"\", false)", epoch, ok)
	}
	if IsLineageEpochKind("core.unknown_lineage_epoch") {
		t.Fatal("IsLineageEpochKind(core.unknown_lineage_epoch) = true, want false")
	}
}
