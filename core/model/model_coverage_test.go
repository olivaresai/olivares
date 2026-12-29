// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package model_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

func TestParseIDAndTenantID(t *testing.T) {
	id := model.NewID()
	parsed, err := model.ParseID(strings.ToUpper(id.String()))
	if err != nil {
		t.Fatalf("ParseID(valid): %v", err)
	}
	if parsed != id {
		t.Fatalf("ParseID normalized = %q, want %q", parsed, id)
	}
	if _, err := model.ParseID("not-a-uuid"); err == nil {
		t.Fatal("ParseID(invalid) succeeded; want error")
	}

	tid := model.NewTenantID()
	if tid.IsZero() || tid.IsSystem() {
		t.Fatalf("NewTenantID() = %q should be non-zero and non-system", tid)
	}
	parsedTID, err := model.ParseTenantID(strings.ToUpper(tid.String()))
	if err != nil || parsedTID != tid {
		t.Fatalf("ParseTenantID(valid) = (%q, %v), want (%q, nil)", parsedTID, err, tid)
	}
	sysTID, err := model.ParseTenantID(model.SystemTenantID.String())
	if err != nil || !sysTID.IsSystem() {
		t.Fatalf("ParseTenantID(SystemTenantID) = (%q, %v)", sysTID, err)
	}
	if !model.TenantID("").IsZero() || !model.TenantID("00000000-0000-0000-0000-000000000000").IsZero() {
		t.Fatal("empty and nil UUID TenantID must report IsZero")
	}
	if _, err := model.ParseTenantID("bad-tenant"); err == nil {
		t.Fatal("ParseTenantID(invalid) succeeded; want error")
	}
}

func TestJSONArrayMarshalJSON(t *testing.T) {
	type wrapper struct {
		Items model.JSONArray[string] `json:"items"`
	}

	cases := []struct {
		name string
		in   model.JSONArray[string]
		want string
	}{
		{name: "nil slice renders empty array", in: nil, want: `{"items":[]}`},
		{name: "empty slice renders empty array", in: model.JSONArray[string]{}, want: `{"items":[]}`},
		{name: "populated slice renders elements", in: model.JSONArray[string]{"a", "b"}, want: `{"items":["a","b"]}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := json.Marshal(wrapper{Items: tc.in})
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			if string(b) != tc.want {
				t.Fatalf("Marshal = %s, want %s", string(b), tc.want)
			}
		})
	}
}

func TestTimestampAndRefusalDay(t *testing.T) {
	var zero model.Timestamp
	if !zero.IsZero() {
		t.Fatal("zero Timestamp must report IsZero")
	}
	if zero.String() == "" {
		t.Fatal("zero Timestamp.String() must not be empty")
	}

	// Non-UTC input normalizes to UTC.
	cet := time.FixedZone("CET", 3600)
	t1 := model.NewTimestamp(time.Date(2026, 6, 15, 0, 30, 0, 0, cet))
	t2 := model.NewTimestamp(time.Date(2026, 6, 14, 23, 30, 1, 0, time.UTC))
	if t1.String() != "2026-06-14T23:30:00.000000000Z" {
		t.Fatalf("t1.String() = %q, want UTC canonical", t1.String())
	}
	if !t1.Before(t2) || t2.Before(t1) {
		t.Fatalf("Before broken: t1=%v t2=%v", t1, t2)
	}
	if _, err := model.ParseTimestamp("not-a-timestamp"); err == nil {
		t.Fatal("ParseTimestamp(invalid) succeeded; want error")
	}

	now := (model.SystemClock{}).Now()
	if now.IsZero() {
		t.Fatal("SystemClock.Now() returned zero timestamp")
	}

	// RefusalDay converts to UTC before formatting YYYY-MM-DD.
	if got := model.RefusalDay(time.Date(2026, 6, 15, 0, 30, 0, 0, cet)); got != "2026-06-14" {
		t.Fatalf("RefusalDay = %q, want 2026-06-14", got)
	}
}

func TestOpAndSQLKindValidation(t *testing.T) {
	validOps := []model.Op{
		model.OpEq, model.OpNe, model.OpLt, model.OpLte, model.OpGt, model.OpGte,
		model.OpLike, model.OpLikeFold, model.OpIn, model.OpEqOrUnset, model.OpUnsetOrGt,
		model.OpIsNull, model.OpNotNull,
	}
	for _, op := range validOps {
		if !op.Valid() {
			t.Errorf("Op(%q).Valid() = false, want true", op)
		}
	}
	for _, bad := range []model.Op{"", "==", "OR 1=1", "contains"} {
		if bad.Valid() {
			t.Errorf("Op(%q).Valid() = true, want false", bad)
		}
	}

	kindNames := map[model.SQLKind]string{
		model.KindText:      "text",
		model.KindInt:       "int",
		model.KindFloat:     "float",
		model.KindBool:      "bool",
		model.KindJSON:      "json",
		model.KindTimestamp: "timestamp",
		model.KindUUID:      "uuid",
		model.KindBytes:     "bytes",
	}
	for k, want := range kindNames {
		if !k.Valid() {
			t.Errorf("SQLKind(%d).Valid() = false, want true", k)
		}
		if got := k.String(); got != want {
			t.Errorf("SQLKind(%d).String() = %q, want %q", k, got, want)
		}
	}
	if model.SQLKind(-1).Valid() || model.SQLKind(99).Valid() {
		t.Fatal("out-of-range SQLKind reported Valid=true")
	}
	if got := model.SQLKind(99).String(); got != "invalid" {
		t.Fatalf("SQLKind(99).String() = %q, want invalid", got)
	}
}

func TestRecordAccessors(t *testing.T) {
	r := model.Record{}
	r.Set("s", "hello")
	r.Set("i", int64(42))
	r.Set("f", 3.5)
	r.Set("b", true)
	r.Set("raw", []byte("abc"))
	r.Set("nilcol", nil)

	if !r.IsNull("missing") || !r.IsNull("nilcol") || r.IsNull("s") {
		t.Fatal("Record.IsNull returned unexpected result")
	}
	if r.String("s") != "hello" || r.String("i") != "" || r.String("missing") != "" {
		t.Fatal("Record.String returned unexpected result")
	}
	if r.Int("i") != 42 || r.Int("s") != 0 {
		t.Fatal("Record.Int returned unexpected result")
	}
	if r.Float("f") != 3.5 || r.Float("s") != 0 {
		t.Fatal("Record.Float returned unexpected result")
	}
	if !r.Bool("b") || r.Bool("s") {
		t.Fatal("Record.Bool returned unexpected result")
	}
	if string(r.Bytes("raw")) != "abc" || r.Bytes("s") != nil {
		t.Fatal("Record.Bytes returned unexpected result")
	}
}

func TestDescriptorAndLineageSpecs(t *testing.T) {
	for _, col := range []string{model.ColID, model.ColTenantID, model.ColCreatedAt, model.ColUpdatedAt, model.ColVersion, model.ColDeletedAt} {
		if !model.IsReservedColumn(col) {
			t.Errorf("IsReservedColumn(%q) = false, want true", col)
		}
	}
	if model.IsReservedColumn("label") {
		t.Error("IsReservedColumn(\"label\") = true, want false")
	}

	d := model.EntityDescriptor{
		Kind:       "demo.item",
		Table:      "demo_item",
		SoftDelete: false,
		Fields: []model.FieldSpec{
			{Name: "title", Kind: model.KindText, Nullable: false},
			{Name: "note", Kind: model.KindText, Nullable: true},
		},
	}
	wantBase := []string{"id", "tenant_id", "created_at", "updated_at", "version"}
	if got := d.BaseColumns(); !reflect.DeepEqual(got, wantBase) {
		t.Fatalf("BaseColumns = %v, want %v", got, wantBase)
	}
	if got := d.EntityColumns(); !reflect.DeepEqual(got, []string{"title", "note"}) {
		t.Fatalf("EntityColumns = %v, want [title note]", got)
	}
	if k, ok := d.KindOfColumn("id"); !ok || k != model.KindUUID {
		t.Fatalf("KindOfColumn(id) = (%v, %v)", k, ok)
	}
	if k, ok := d.KindOfColumn("created_at"); !ok || k != model.KindTimestamp {
		t.Fatalf("KindOfColumn(created_at) = (%v, %v)", k, ok)
	}
	if k, ok := d.KindOfColumn("note"); !ok || k != model.KindText {
		t.Fatalf("KindOfColumn(note) = (%v, %v)", k, ok)
	}
	if _, ok := d.KindOfColumn("unknown"); ok {
		t.Fatal("KindOfColumn(unknown) returned ok=true")
	}
	if !d.NullableColumn("note") || d.NullableColumn("title") || d.NullableColumn("unknown") {
		t.Fatal("NullableColumn returned unexpected result")
	}

	// Lineage & lease-fence spec predicates.
	if (model.OwnerLineageSpec{}).Declared() || !(model.OwnerLineageSpec{Column: "owner_id"}).Declared() {
		t.Fatal("OwnerLineageSpec.Declared() unexpected")
	}
	if !model.OwnerLineageUserID.ValidEncoding() || !model.OwnerLineageUserActor.ValidEncoding() || model.OwnerLineageEncoding("other").ValidEncoding() {
		t.Fatal("OwnerLineageEncoding.ValidEncoding() unexpected")
	}
	if (model.WorkspaceLineageSpec{}).Declared() || !(model.WorkspaceLineageSpec{Column: "workspace_id"}).Declared() {
		t.Fatal("WorkspaceLineageSpec.Declared() unexpected")
	}
	if !model.WorkspaceLineageID.ValidEncoding() || !model.WorkspaceLineageSlug.ValidEncoding() || model.WorkspaceLineageEncoding("bad").ValidEncoding() {
		t.Fatal("WorkspaceLineageEncoding.ValidEncoding() unexpected")
	}
	if !model.WorkspaceUnsetMeansDefault.ValidUnset() || !model.WorkspaceUnsetHidden.ValidUnset() || model.WorkspaceUnsetSemantics("bad").ValidUnset() {
		t.Fatal("WorkspaceUnsetSemantics.ValidUnset() unexpected")
	}
	if (model.AuthorizationLeaseFenceSpec{}).Declared() || !(model.AuthorizationLeaseFenceSpec{SubjectColumn: "sub"}).Declared() {
		t.Fatal("AuthorizationLeaseFenceSpec.Declared() unexpected")
	}
}
