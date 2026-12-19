// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package model

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

type p21KindTable struct {
	variants map[string]*ColumnDecl
}

func (k p21KindTable) Kinds() []string {
	out := make([]string, 0, len(k.variants))
	for name := range k.variants {
		out = append(out, name)
	}
	return out
}

func (k p21KindTable) Variant(kind string) (*ColumnDecl, bool) {
	v, ok := k.variants[kind]
	return v, ok
}

type p21TypedActor struct {
	ActorID string `json:"actor_id"`
	Label   string `json:"label"`
}

type p21NestedDoc struct {
	OwnerID    string            `json:"owner_id"`
	RefKind    string            `json:"ref_kind"`
	RefID      string            `json:"ref_id"`
	Members    []string          `json:"members"`
	ByUser     map[string]string `json:"by_user"`
	Actor      p21TypedActor     `json:"actor"`
	Payload    json.RawMessage   `json:"payload"`
	Skipped    string            `json:"-"`
	unexported string            //nolint:unused // intentional unexported field for reflection test
}

func TestPrincipalClassAndEncodingP21(t *testing.T) {
	t.Parallel()

	classCases := []struct {
		class   PrincipalClass
		valid   bool
		counted bool
	}{
		{ClassAuthority, true, true},
		{ClassObligation, true, true},
		{ClassRestrict, true, false},
		{ClassEvidence, true, false},
		{ClassThirdPartyText, true, false},
		{"", false, false},
		{"unknown", false, false},
	}
	for _, tc := range classCases {
		if got := tc.class.Valid(); got != tc.valid {
			t.Errorf("PrincipalClass(%q).Valid() = %v, want %v", tc.class, got, tc.valid)
		}
		if got := tc.class.Counted(); got != tc.counted {
			t.Errorf("PrincipalClass(%q).Counted() = %v, want %v", tc.class, got, tc.counted)
		}
	}

	encCases := []struct {
		enc          RefEncoding
		valid        bool
		seamResolved bool
	}{
		{EncodeUserID, true, true},
		{EncodeCredentialID, true, false},
		{EncodeUserRef, true, true},
		{EncodeKindRef, true, true},
		{EncodeEmail, true, false},
		{EncodeExternalID, true, false},
		{EncodeIdentity, true, false},
		{"", false, false},
		{"bogus", false, false},
	}
	for _, tc := range encCases {
		if got := tc.enc.Valid(); got != tc.valid {
			t.Errorf("RefEncoding(%q).Valid() = %v, want %v", tc.enc, got, tc.valid)
		}
		if got := tc.enc.SeamResolved(); got != tc.seamResolved {
			t.Errorf("RefEncoding(%q).SeamResolved() = %v, want %v", tc.enc, got, tc.seamResolved)
		}
	}

	formCases := []struct {
		form DeclForm
		want string
	}{
		{FormUndeclared, "undeclared"},
		{FormRef, "Ref"},
		{FormNested, "Nested"},
		{FormUnion, "Union"},
		{FormScan, "Scan"},
		{FormNone, "None"},
		{DeclForm(99), "undeclared"},
	}
	for _, tc := range formCases {
		if got := tc.form.String(); got != tc.want {
			t.Errorf("DeclForm(%d).String() = %q, want %q", tc.form, got, tc.want)
		}
	}

	if !DeclaredSQLKind(KindText) || !DeclaredSQLKind(KindJSON) || !DeclaredSQLKind(KindBytes) || !DeclaredSQLKind(KindUUID) {
		t.Fatal("expected TEXT, JSON, BYTES, UUID to require principal declarations")
	}
	if DeclaredSQLKind(KindInt) || DeclaredSQLKind(KindBool) || DeclaredSQLKind(KindFloat) || DeclaredSQLKind(KindTimestamp) {
		t.Fatal("expected non-string/non-binary SQL kinds not to require principal declarations")
	}
}

func TestBoundToMembersAndContentErasureP21(t *testing.T) {
	t.Parallel()

	orig := Ref(EncodeUserID, ClassAuthority)
	bound := orig.BoundToMembers()
	if orig.MemberBound {
		t.Fatal("BoundToMembers must not mutate original declaration")
	}
	if !bound.MemberBound {
		t.Fatal("BoundToMembers must set MemberBound on copy")
	}

	ruleA := &ContentErasure{Rule: "erasure rule at reader.go:42", Reader: "mod.reader"}
	ruleB := &ContentErasure{Rule: "second rule at other.go:10", Reader: "mod.other"}
	decl := &ColumnDecl{
		Form:           FormNested,
		Type:           nil,
		Class:          ClassEvidence,
		ContentErasure: ruleA,
		Leaves: []LeafDecl{
			Leaf("a", Scan(ClassEvidence)),
			Leaf("b", &ColumnDecl{Form: FormScan, Class: ClassEvidence, ContentErasure: ruleB}),
			Leaf("c", Scan(ClassEvidence)), // duplicates ruleA
		},
	}
	if !decl.HasContentErasure() {
		t.Fatal("expected HasContentErasure to be true")
	}
	erasures := decl.ContentErasures()
	if len(erasures) != 2 {
		t.Fatalf("ContentErasures() = %v, want 2 distinct rules", erasures)
	}
	if decl.Counted() {
		t.Fatal("expected evidence-class Nested not to be Counted")
	}
}

func TestEntityDescriptorPrincipalDefectsAndViewsP21(t *testing.T) {
	t.Parallel()

	validUnion := Union("kind_col", p21KindTable{variants: map[string]*ColumnDecl{
		"direct": Ref(EncodeUserID, ClassAuthority),
		"note":   None("ignored at sample.go:12"),
	}})
	desc := EntityDescriptor{
		Kind: "test.sample",
		Fields: []FieldSpec{
			{Name: "kind_col", Kind: KindText, Principal: None("discriminator at sample.go:10")},
			{Name: "owner_id", Kind: KindUUID, Principal: Ref(EncodeUserID, ClassAuthority)},
			{Name: "prose", Kind: KindText, Principal: Scan(ClassThirdPartyText)},
			{Name: "body", Kind: KindText, Principal: &ColumnDecl{
				Form:           FormScan,
				Class:          ClassEvidence,
				ContentErasure: &ContentErasure{Rule: "erased at sample.go:25", Reader: "test.retire"},
			}},
			{Name: "payload", Kind: KindJSON, Principal: validUnion},
			{Name: "count", Kind: KindInt},
		},
	}
	if defects := desc.PrincipalDefects(); len(defects) != 0 {
		t.Fatalf("unexpected defects on valid descriptor: %v", defects)
	}
	if got := strings.Join(desc.CountedColumns(), ","); got != "owner_id,payload" {
		t.Errorf("CountedColumns() = %q, want %q", got, "owner_id,payload")
	}
	if got := strings.Join(desc.ContentColumns(), ","); got != "body" {
		t.Errorf("ContentColumns() = %q, want %q", got, "body")
	}
	if got := strings.Join(desc.ThirdPartyTextColumns(), ","); got != "prose" {
		t.Errorf("ThirdPartyTextColumns() = %q, want %q", got, "prose")
	}

	// Verify defects are reported for undeclared, missing citation, bad kind-ref, and bad third-party text.
	bad := EntityDescriptor{
		Kind: "test.bad",
		Fields: []FieldSpec{
			{Name: "undeclared_text", Kind: KindText},
			{Name: "bad_none", Kind: KindText, Principal: None("no line citation here")},
			{Name: "bad_kindref", Kind: KindText, Principal: KindRef("missing_sibling", ClassAuthority)},
			{Name: "bad_third_party", Kind: KindText, Principal: Ref(EncodeUserID, ClassThirdPartyText)},
			{Name: "bad_union", Kind: KindJSON, Principal: Union("missing_disc", nil)},
		},
	}
	defects := bad.PrincipalDefects()
	if len(defects) < 5 {
		t.Fatalf("expected at least 5 defects, got %d: %v", len(defects), defects)
	}
}

func TestColumnDeclUserIDsAndCredentialsP21(t *testing.T) {
	t.Parallel()

	u1 := NewID()
	u2 := NewID()
	u3 := NewID()
	u4 := NewID()
	cred1 := NewID()

	// Ref forms: EncodeUserID, EncodeUserRef, EncodeKindRef, EncodeCredentialID.
	if ids, err := Ref(EncodeUserID, ClassAuthority).UserIDs(Record{"u": u1.String()}, "u"); err != nil || len(ids) != 1 || ids[0] != u1 {
		t.Fatalf("EncodeUserID UserIDs = (%v, %v), want [%s]", ids, err, u1)
	}
	if ids, err := Ref(EncodeUserRef, ClassAuthority).UserIDs(Record{"u": "user:" + u2.String()}, "u"); err != nil || len(ids) != 1 || ids[0] != u2 {
		t.Fatalf("EncodeUserRef UserIDs = (%v, %v), want [%s]", ids, err, u2)
	}
	if ids, err := KindRef("k", ClassObligation).UserIDs(Record{"k": "user", "r": u3.String()}, "r"); err != nil || len(ids) != 1 || ids[0] != u3 {
		t.Fatalf("EncodeKindRef UserIDs = (%v, %v), want [%s]", ids, err, u3)
	}
	if ids, err := KindRef("k", ClassObligation).UserIDs(Record{"k": "agent", "r": u3.String()}, "r"); err != nil || len(ids) != 0 {
		t.Fatalf("EncodeKindRef non-user UserIDs = (%v, %v), want empty", ids, err)
	}

	// Credential ID ref validation and CountedCredentialIDs.
	credDecl := Ref(EncodeCredentialID, ClassAuthority)
	if ids, err := credDecl.UserIDs(Record{"c": cred1.String()}, "c"); err != nil || len(ids) != 0 {
		t.Fatalf("EncodeCredentialID valid UserIDs = (%v, %v), want empty nil err", ids, err)
	}
	if _, err := credDecl.CountedUserIDs(Record{"c": "not-a-uuid"}, "c"); err == nil {
		t.Fatal("expected error for malformed credential-id reference")
	}
	if _, err := credDecl.CountedUserIDs(Record{"c": strings.ToUpper(cred1.String())}, "c"); err == nil {
		t.Fatal("expected error for non-canonical uppercase credential-id reference")
	}
	if cids := credDecl.CountedCredentialIDs(Record{"c": cred1.String()}, "c"); len(cids) != 1 || cids[0] != cred1 {
		t.Fatalf("CountedCredentialIDs(EncodeCredentialID) = %v, want [%s]", cids, cred1)
	}
	if cids := Ref(EncodeUserRef, ClassAuthority).CountedCredentialIDs(Record{"c": "token:" + cred1.String()}, "c"); len(cids) != 1 || cids[0] != cred1 {
		t.Fatalf("CountedCredentialIDs(token:) = %v, want [%s]", cids, cred1)
	}
	if cids := Ref(EncodeCredentialID, ClassEvidence).CountedCredentialIDs(Record{"c": cred1.String()}, "c"); len(cids) != 0 {
		t.Fatalf("CountedCredentialIDs(evidence) = %v, want empty", cids)
	}

	// Nested + TypeLeaves + slice + map + KindRef extraction.
	nestedDecl := Nested(p21NestedDoc{}, ClassAuthority,
		Leaf("owner_id", Ref(EncodeUserID, ClassAuthority)),
		Leaf("ref_kind", None("kind at test.go:1")),
		Leaf("ref_id", KindRef("ref_kind", ClassAuthority)),
		Leaf("members[]", Ref(EncodeUserRef, ClassAuthority)),
		Leaf("by_user{key}", Ref(EncodeUserID, ClassAuthority)),
		Leaf("by_user{}", None("label at test.go:2")),
		TypeLeaves(p21TypedActor{},
			Leaf("actor_id", Ref(EncodeUserID, ClassAuthority)),
			Leaf("label", None("display at test.go:3")),
		),
		Leaf("payload", None("opaque at test.go:4")),
	)
	if errs := validateDecl("doc", nestedDecl, false, nil); len(errs) != 0 {
		t.Fatalf("validateDecl(nestedDecl) = %v, want none", errs)
	}
	docJSON, err := json.Marshal(p21NestedDoc{
		OwnerID: u1.String(),
		RefKind: "user",
		RefID:   u2.String(),
		Members: []string{"user:" + u3.String()},
		ByUser:  map[string]string{u4.String(): "ok"},
		Actor:   p21TypedActor{ActorID: u1.String(), Label: "bot"},
		Payload: json.RawMessage(`{"k":"v"}`),
	})
	if err != nil {
		t.Fatalf("marshal nested doc: %v", err)
	}
	gotIDs, err := nestedDecl.CountedUserIDs(Record{"doc": string(docJSON)}, "doc")
	if err != nil {
		t.Fatalf("nested CountedUserIDs error: %v", err)
	}
	if len(gotIDs) != 5 {
		t.Fatalf("nested CountedUserIDs len = %d (%v), want 5", len(gotIDs), gotIDs)
	}

	// Union unknown kind returns ErrUnknownKind.
	unionDecl := Union("k", p21KindTable{variants: map[string]*ColumnDecl{
		"known": Ref(EncodeUserID, ClassAuthority),
	}})
	if _, err := unionDecl.UserIDs(Record{"k": "mystery", "v": u1.String()}, "v"); !errors.Is(err, ErrUnknownKind) {
		t.Fatalf("union unknown kind err = %v, want ErrUnknownKind", err)
	}
	if ids, err := unionDecl.UserIDs(Record{"k": "mystery", "v": nil}, "v"); err != nil || len(ids) != 0 {
		t.Fatalf("union null column = (%v, %v), want empty nil err", ids, err)
	}
}

func TestPolicyKindRegistryP21(t *testing.T) {
	t.Parallel()

	var reg PolicyKindRegistry
	if err := reg.Register("", None("empty at reg.go:1")); err == nil {
		t.Fatal("expected error for empty kind name")
	}
	if err := reg.Register("policy.a", nil); err == nil {
		t.Fatal("expected error for nil variant")
	}
	v1 := None("spec at reg.go:2")
	v2 := None("other at reg.go:3")
	if err := reg.Register("policy.b", v1); err != nil {
		t.Fatalf("first Register failed: %v", err)
	}
	// Same pointer re-registration is idempotent.
	if err := reg.Register("policy.b", v1); err != nil {
		t.Fatalf("idempotent Register failed: %v", err)
	}
	// Conflicting declaration errors.
	if err := reg.Register("policy.b", v2); err == nil {
		t.Fatal("expected error for conflicting variant registration")
	}
	if err := reg.Register("policy.a", v2); err != nil {
		t.Fatalf("second Register failed: %v", err)
	}
	if got := strings.Join(reg.Kinds(), ","); got != "policy.a,policy.b" {
		t.Errorf("Kinds() = %q, want sorted %q", got, "policy.a,policy.b")
	}
	if got, ok := reg.Variant("policy.b"); !ok || got != v1 {
		t.Errorf("Variant(policy.b) = (%v, %v), want (%v, true)", got, ok, v1)
	}
	if _, ok := reg.Variant("policy.missing"); ok {
		t.Error("expected missing kind to return ok=false")
	}
}

func TestLineageJSONArrayRefusalFilterEvidenceOpP21(t *testing.T) {
	t.Parallel()

	// LineageEpochKind / IsLineageEpochKind.
	relations := []Kind{"core.session", "core.agent", "core.resource", "core.workspace", "core.agent_group", "core.agent_group_member"}
	for _, rel := range relations {
		epoch, ok := LineageEpochKind(rel)
		if !ok || epoch != rel+"_lineage_epoch" {
			t.Errorf("LineageEpochKind(%q) = (%q, %v), want (%q, true)", rel, epoch, ok, rel+"_lineage_epoch")
		}
		if !IsLineageEpochKind(epoch) {
			t.Errorf("IsLineageEpochKind(%q) = false, want true", epoch)
		}
	}
	if _, ok := LineageEpochKind("core.unknown"); ok {
		t.Error("expected unknown relation to return ok=false")
	}
	if IsLineageEpochKind("core.unknown_lineage_epoch") {
		t.Error("expected unknown epoch kind to return false")
	}

	// JSONArray.MarshalJSON.
	var nilArr JSONArray[string]
	b, err := json.Marshal(nilArr)
	if err != nil || string(b) != "[]" {
		t.Fatalf("Marshal(nil JSONArray) = (%q, %v), want []", string(b), err)
	}
	nonEmpty := JSONArray[int]{1, 2, 3}
	b, err = json.Marshal(nonEmpty)
	if err != nil || string(b) != "[1,2,3]" {
		t.Fatalf("Marshal(nonEmpty JSONArray) = (%q, %v), want [1,2,3]", string(b), err)
	}

	// RefusalDay converts non-UTC instants to UTC YYYY-MM-DD.
	loc := time.FixedZone("UTC-5", -5*3600)
	ts := time.Date(2026, 7, 15, 22, 30, 0, 0, loc) // 2026-07-16T03:30:00Z
	if got := RefusalDay(ts); got != "2026-07-16" {
		t.Errorf("RefusalDay = %q, want 2026-07-16", got)
	}

	// Op.Valid.
	validOps := []Op{OpEq, OpNe, OpLt, OpLte, OpGt, OpGte, OpLike, OpIn, OpEqOrUnset, OpUnsetOrGt, OpIsNull, OpNotNull}
	for _, op := range validOps {
		if !op.Valid() {
			t.Errorf("Op(%q).Valid() = false, want true", op)
		}
	}
	if Op("regex").Valid() || Op("").Valid() {
		t.Error("expected unsupported Op to be invalid")
	}

	// EvidenceOperationState Valid & Terminal.
	evCases := []struct {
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
		{"bogus", false, false},
	}
	for _, tc := range evCases {
		if got := tc.state.Valid(); got != tc.valid {
			t.Errorf("EvidenceOperationState(%q).Valid() = %v, want %v", tc.state, got, tc.valid)
		}
		if got := tc.state.Terminal(); got != tc.terminal {
			t.Errorf("EvidenceOperationState(%q).Terminal() = %v, want %v", tc.state, got, tc.terminal)
		}
	}
}
