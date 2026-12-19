// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package compliance

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

func TestHelpers_EqHashItoaAndDecodeStrings(t *testing.T) {
	t.Parallel()

	f := eq("status", "active")
	if f.Column != "status" || f.Op != model.OpEq || f.Value != "active" {
		t.Fatalf("eq() = %+v, want Column=status Op=OpEq Value=active", f)
	}

	h1 := hashHex("subject-a")
	h2 := hashHex("subject-a")
	h3 := hashHex("subject-b")
	if len(h1) != 64 || h1 != h2 || h1 == h3 {
		t.Fatalf("hashHex invariant failed: h1=%q h2=%q h3=%q", h1, h2, h3)
	}

	if got := itoa(0); got != "0" {
		t.Errorf("itoa(0) = %q, want %q", got, "0")
	}
	if got := itoa(-42); got != "-42" {
		t.Errorf("itoa(-42) = %q, want %q", got, "-42")
	}
	if got := itoa(9876543210); got != "9876543210" {
		t.Errorf("itoa(9876543210) = %q, want %q", got, "9876543210")
	}

	if got := decodeStrings(""); got != nil {
		t.Errorf("decodeStrings(\"\") = %v, want nil", got)
	}
	if got := decodeStrings("   \t\n "); got != nil {
		t.Errorf("decodeStrings(whitespace) = %v, want nil", got)
	}
	if got := decodeStrings("{not-a-slice}"); got != nil {
		t.Errorf("decodeStrings(invalid) = %v, want nil", got)
	}
	want := []string{"alpha", "beta"}
	if got := decodeStrings(`["alpha","beta"]`); !slices.Equal(got, want) {
		t.Errorf("decodeStrings(valid) = %v, want %v", got, want)
	}
}

func TestDataClassRegistry_ConsistentWithDataClassByID(t *testing.T) {
	t.Parallel()

	if len(DataClassRegistry) == 0 {
		t.Fatal("DataClassRegistry is empty")
	}
	if len(DataClassByID) != len(DataClassRegistry) {
		t.Fatalf("len(DataClassByID) = %d, want %d", len(DataClassByID), len(DataClassRegistry))
	}
	for _, dc := range DataClassRegistry {
		if dc.ID == "" {
			t.Fatal("DataClassRegistry contains an entry with empty ID")
		}
		indexed, ok := DataClassByID[dc.ID]
		if !ok {
			t.Errorf("DataClassByID missing %q", dc.ID)
			continue
		}
		if indexed.ID != dc.ID || indexed.Purgeable != dc.Purgeable || indexed.AgeColumn != dc.AgeColumn {
			t.Errorf("DataClassByID[%q] mismatch: got %+v, want %+v", dc.ID, indexed, dc)
		}
		if dc.Purgeable && dc.AgeColumn == "" {
			t.Errorf("purgeable data class %q has empty AgeColumn", dc.ID)
		}
	}
}

func TestHoldCoversAndHoldRefOf(t *testing.T) {
	t.Parallel()

	tenantHold := model.Record{
		model.ColID:    "lh-1",
		ColLHMatterRef: "MATTER-1",
		ColLHScopeKind: HoldScopeTenant,
	}
	if !holdCovers(tenantHold, HoldSubject{}) {
		t.Error("tenant hold must cover empty HoldSubject")
	}
	if !holdCovers(tenantHold, HoldSubject{Kind: SubjectKindUser, Ref: "u-1", DataClass: ClassAgentMemory}) {
		t.Error("tenant hold must cover any HoldSubject")
	}
	ref := holdRefOf(tenantHold)
	if ref.ID != "lh-1" || ref.MatterRef != "MATTER-1" || ref.ScopeKind != HoldScopeTenant {
		t.Errorf("holdRefOf = %+v, want ID=lh-1 MatterRef=MATTER-1 ScopeKind=tenant", ref)
	}

	classHold := model.Record{
		ColLHScopeKind: HoldScopeClass,
		ColDataClass:   ClassAgentMemory,
	}
	if !holdCovers(classHold, HoldSubject{DataClass: ClassAgentMemory}) {
		t.Error("class hold must match its own data class")
	}
	if holdCovers(classHold, HoldSubject{DataClass: ClassVoiceSession}) {
		t.Error("class hold must not match a different data class")
	}
	if holdCovers(classHold, HoldSubject{}) {
		t.Error("class hold must not match empty data class")
	}

	subjectHold := model.Record{
		ColLHScopeKind: HoldScopeSubject,
		ColSubjectKind: SubjectKindUser,
		ColSubjectRef:  "user-42",
	}
	if !holdCovers(subjectHold, HoldSubject{Kind: SubjectKindUser, Ref: "user-42"}) {
		t.Error("subject hold must match exact (kind, ref)")
	}
	if holdCovers(subjectHold, HoldSubject{Kind: SubjectKindUser, Ref: "user-99"}) {
		t.Error("subject hold must not match different ref")
	}
	if holdCovers(subjectHold, HoldSubject{Kind: SubjectKindAgent, Ref: "user-42"}) {
		t.Error("subject hold must not match different kind")
	}
	if holdCovers(subjectHold, HoldSubject{Ref: "user-42"}) {
		t.Error("subject hold must not match empty kind")
	}

	unknownHold := model.Record{ColLHScopeKind: "unknown"}
	if holdCovers(unknownHold, HoldSubject{Kind: SubjectKindUser, Ref: "user-42", DataClass: ClassAgentMemory}) {
		t.Error("unknown scope kind must never match")
	}
}

func TestSubjectKey_IdentifiersPayloadTokensAndPlanDigest(t *testing.T) {
	t.Parallel()

	dek := bytes.Repeat([]byte{0x42}, 32)
	key := SubjectKey{
		ID:      model.ID("skey-1"),
		Kind:    SubjectKindUser,
		Ref:     "  alice@example.com ",
		Aliases: []string{"alice@example.com", "", "   ", "u-alice", "u-alice"},
		dek:     dek,
	}

	wantIDs := []string{"alice@example.com", "u-alice"}
	if got := key.Identifiers(); !slices.Equal(got, wantIDs) {
		t.Fatalf("Identifiers() = %v, want %v", got, wantIDs)
	}

	tenantA := model.TenantID("tenant-a")
	tenantB := model.TenantID("tenant-b")

	sealed, err := sealSubjectPayload(tenantA, key)
	if err != nil {
		t.Fatalf("sealSubjectPayload: %v", err)
	}
	opened, err := openSubjectPayload(tenantA, key, sealed)
	if err != nil {
		t.Fatalf("openSubjectPayload: %v", err)
	}
	if opened.Ref != key.Ref || !slices.Equal(opened.Aliases, key.Aliases) {
		t.Errorf("opened payload = %+v, want ref=%q aliases=%v", opened, key.Ref, key.Aliases)
	}
	if _, err := openSubjectPayload(tenantB, key, sealed); err == nil {
		t.Error("openSubjectPayload with wrong tenant must fail authentication")
	}
	if _, err := openSubjectPayload(tenantA, key, "!!!not-base64!!!"); err == nil {
		t.Error("openSubjectPayload with invalid base64 must fail")
	}
	if _, err := openSubjectPayload(tenantA, key, "AAAA"); err == nil {
		t.Error("openSubjectPayload with short ciphertext must fail")
	}

	badKey := SubjectKey{ID: model.ID("skey-bad"), dek: []byte("short")}
	if _, err := sealSubjectPayload(tenantA, badKey); err == nil {
		t.Error("sealSubjectPayload with malformed DEK must fail")
	}
	if _, err := SealSubjectToken(tenantA, badKey, "alice@example.com"); err == nil {
		t.Error("SealSubjectToken with malformed DEK must fail")
	}

	tok1, err := SealSubjectToken(tenantA, key, "alice@example.com")
	if err != nil {
		t.Fatalf("SealSubjectToken(1): %v", err)
	}
	tok2, err := SealSubjectToken(tenantA, key, "alice@example.com")
	if err != nil {
		t.Fatalf("SealSubjectToken(2): %v", err)
	}
	if !strings.HasPrefix(tok1, PIITokenPrefix) {
		t.Errorf("token %q missing prefix %q", tok1, PIITokenPrefix)
	}
	if tok1 == tok2 {
		t.Error("two sealed tokens for the same plaintext must use fresh nonces")
	}

	keyID, body, err := parseTokenKeyID(tok1)
	if err != nil {
		t.Fatalf("parseTokenKeyID: %v", err)
	}
	if keyID != key.ID || body == "" {
		t.Errorf("parseTokenKeyID = (%q, %q), want (%q, non-empty)", keyID, body, key.ID)
	}
	for _, malformed := range []string{"", "plain-text", PIITokenPrefix, PIITokenPrefix + "onlykey", PIITokenPrefix + ":body", PIITokenPrefix + "k:"} {
		if _, _, err := parseTokenKeyID(malformed); err == nil {
			t.Errorf("parseTokenKeyID(%q) succeeded, want error", malformed)
		}
	}

	d1 := SubjectPlanDigest(key)
	d2 := SubjectPlanDigest(key)
	if len(d1) != 64 || d1 != d2 {
		t.Errorf("SubjectPlanDigest must be deterministic 64-hex SHA-256 HMAC: %q vs %q", d1, d2)
	}
	otherDEKKey := key
	otherDEKKey.dek = bytes.Repeat([]byte{0x99}, 32)
	if d3 := SubjectPlanDigest(otherDEKKey); d3 == d1 {
		t.Error("SubjectPlanDigest must differ under a different DEK")
	}
}
