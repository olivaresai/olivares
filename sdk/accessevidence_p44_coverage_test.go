// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package sdk

import (
	"strings"
	"testing"
	"time"
)

type p44DynamicCapability struct {
	enabled bool
}

func (c p44DynamicCapability) CapabilityEnabled() bool {
	return c.enabled
}

func TestEvidenceTimeFormatParseRoundTripP44(t *testing.T) {
	loc := time.FixedZone("UTC+2", 2*3600)
	local := time.Date(2026, 7, 4, 15, 30, 45, 123456789, loc)

	formatted := FormatEvidenceTime(local)
	want := "2026-07-04T13:30:45.123456789Z"
	if formatted != want {
		t.Fatalf("FormatEvidenceTime() = %q, want %q", formatted, want)
	}

	parsed, err := ParseEvidenceTime(formatted)
	if err != nil {
		t.Fatalf("ParseEvidenceTime(%q) error = %v", formatted, err)
	}
	if !parsed.Equal(local.UTC()) || parsed.Location() != time.UTC {
		t.Fatalf("ParseEvidenceTime() = %v (%v), want %v (UTC)", parsed, parsed.Location(), local.UTC())
	}

	for _, bad := range []string{"", "2026-07-04", "2026-07-04T13:30:45Z", "not-a-time"} {
		if _, err := ParseEvidenceTime(bad); err == nil {
			t.Fatalf("ParseEvidenceTime(%q) expected error, got nil", bad)
		}
	}
}

func TestClosedVocabulariesValidationP44(t *testing.T) {
	for _, o := range []ArtifactOrigin{
		OriginLocalAuthoritative,
		OriginRemoteAuthenticatedSnapshot,
		OriginOperatorDeclaration,
		OriginUnverified,
	} {
		if !o.Valid() {
			t.Fatalf("ArtifactOrigin(%q).Valid() = false, want true", o)
		}
	}
	if ArtifactOrigin("unknown").Valid() || ArtifactOrigin("").Valid() {
		t.Fatal("invalid ArtifactOrigin reported valid")
	}

	for _, a := range []ArtifactAvailability{
		AvailabilityRetained,
		AvailabilityExternalRetained,
		AvailabilityExternalRestricted,
		AvailabilityAbsent,
	} {
		if !a.Valid() {
			t.Fatalf("ArtifactAvailability(%q).Valid() = false, want true", a)
		}
		if a.LocallyReconstructible() != (a == AvailabilityRetained) {
			t.Fatalf("LocallyReconstructible(%q) = %v, want %v", a, a.LocallyReconstructible(), a == AvailabilityRetained)
		}
	}
	if ArtifactAvailability("missing").Valid() {
		t.Fatal("invalid ArtifactAvailability reported valid")
	}

	for _, k := range []AuthoritySubjectKind{SubjectPolicyArtifact, SubjectGrant, SubjectBinding} {
		if !k.Valid() {
			t.Fatalf("AuthoritySubjectKind(%q).Valid() = false, want true", k)
		}
	}
	if AuthoritySubjectKind("role").Valid() {
		t.Fatal("invalid AuthoritySubjectKind reported valid")
	}

	for _, r := range []ReplayCompleteness{ReplayComplete, ReplayIncomplete, ReplayUnknown} {
		if !r.Valid() {
			t.Fatalf("ReplayCompleteness(%q).Valid() = false, want true", r)
		}
	}
	if ReplayCompleteness("partial").Valid() {
		t.Fatal("invalid ReplayCompleteness reported valid")
	}

	if !(AccessDependency{Kind: DependencyPolicyArtifact, Ref: "art-1"}).Valid() {
		t.Fatal("valid AccessDependency reported invalid")
	}
	if (AccessDependency{Kind: " ", Ref: "art-1"}).Valid() || (AccessDependency{Kind: DependencyFact, Ref: ""}).Valid() {
		t.Fatal("incomplete AccessDependency reported valid")
	}

	if CapabilityEnabled(nil) {
		t.Fatal("CapabilityEnabled(nil) = true, want false")
	}
	if !CapabilityEnabled(struct{}{}) {
		t.Fatal("CapabilityEnabled(static) = false, want true")
	}
	if !CapabilityEnabled(p44DynamicCapability{enabled: true}) {
		t.Fatal("CapabilityEnabled(dynamic true) = false, want true")
	}
	if CapabilityEnabled(p44DynamicCapability{enabled: false}) {
		t.Fatal("CapabilityEnabled(dynamic false) = true, want false")
	}
}

func TestAccessQuestionValidationEffectiveSubjectAndDigestP44(t *testing.T) {
	q := AccessQuestion{
		SchemaVersion: AccessEvidenceSchemaVersion,
		ActorRef:      "user:alice",
		Action:        "mcp.tools/call",
		ResourceRef:   "repo<prod>&branch",
		Context:       map[string]string{"env": "prod", "tier": "1"},
	}
	if !q.Valid() {
		t.Fatal("valid AccessQuestion reported invalid")
	}
	if got := q.EffectiveSubject(); got != "user:alice" {
		t.Fatalf("EffectiveSubject() without SubjectRef = %q, want %q", got, "user:alice")
	}

	qDelegated := q
	qDelegated.SubjectRef = "user:bob"
	if got := qDelegated.EffectiveSubject(); got != "user:bob" {
		t.Fatalf("EffectiveSubject() with SubjectRef = %q, want %q", got, "user:bob")
	}

	for _, invalid := range []AccessQuestion{
		{SchemaVersion: 0, ActorRef: "user:alice", Action: "read"},
		{SchemaVersion: 1, ActorRef: "   ", Action: "read"},
		{SchemaVersion: 1, ActorRef: "user:alice", Action: ""},
	} {
		if invalid.Valid() {
			t.Fatalf("invalid AccessQuestion reported valid: %+v", invalid)
		}
	}

	d1, err := q.Digest()
	if err != nil {
		t.Fatalf("Digest() error = %v", err)
	}
	d2, err := q.Digest()
	if err != nil {
		t.Fatalf("second Digest() error = %v", err)
	}
	if d1 != d2 || len(d1) != 64 {
		t.Fatalf("Digest() not deterministic 64-hex: %q vs %q", d1, d2)
	}

	dDelegated, err := qDelegated.Digest()
	if err != nil {
		t.Fatalf("delegated Digest() error = %v", err)
	}
	if dDelegated == d1 {
		t.Fatal("Digest() did not change when SubjectRef changed")
	}

	// Verify canonicalJSON does not HTML-escape <, >, &.
	raw, err := canonicalJSON(q)
	if err != nil {
		t.Fatalf("canonicalJSON() error = %v", err)
	}
	if !strings.Contains(string(raw), "repo<prod>&branch") {
		t.Fatalf("canonicalJSON unexpectedly escaped HTML characters: %s", string(raw))
	}
}

func TestStampDecisionReconstructionFieldsP44(t *testing.T) {
	nilDigest, err := AccessInputsDigest(nil)
	if err != nil {
		t.Fatalf("AccessInputsDigest(nil) error = %v", err)
	}
	emptyDigest, err := AccessInputsDigest([]AccessDependency{})
	if err != nil {
		t.Fatalf("AccessInputsDigest(empty) error = %v", err)
	}
	if nilDigest != emptyDigest || nilDigest == "" {
		t.Fatalf("nil vs empty inputs digest mismatch: %q vs %q", nilDigest, emptyDigest)
	}

	inputs := []AccessDependency{
		{Kind: DependencyFact, Ref: "fact-1", Required: true},
		{Kind: DependencyPolicyArtifact, Ref: "art-opt", Required: false},
		{Kind: DependencyPolicyArtifact, Ref: "  art-req-1  ", Required: true},
		{Kind: DependencyPolicyArtifact, Ref: "art-req-2", Required: true},
	}

	dec := AuthorizationDecisionContent{
		SchemaVersion: AccessEvidenceSchemaVersion,
		Inputs:        inputs,
	}
	if dec.PolicyVersionKnown() || dec.InputsDigestKnown() {
		t.Fatal("fresh decision should have unknown PolicyVersion and InputsDigest")
	}

	stamped, err := StampDecisionReconstructionFields(dec)
	if err != nil {
		t.Fatalf("StampDecisionReconstructionFields() error = %v", err)
	}
	if stamped.PolicyVersionID != "art-req-1" {
		t.Fatalf("stamped.PolicyVersionID = %q, want %q", stamped.PolicyVersionID, "art-req-1")
	}
	if !stamped.PolicyVersionKnown() || !stamped.InputsDigestKnown() {
		t.Fatal("stamped decision should report both PolicyVersionKnown and InputsDigestKnown")
	}

	// Re-stamping an already matching decision must succeed and preserve explicit PolicyVersionID.
	stamped.PolicyVersionID = "surface:rev-9"
	reStamped, err := StampDecisionReconstructionFields(stamped)
	if err != nil {
		t.Fatalf("re-stamp error = %v", err)
	}
	if reStamped.PolicyVersionID != "surface:rev-9" || reStamped.InputsDigest != stamped.InputsDigest {
		t.Fatalf("re-stamp altered explicit values: %+v", reStamped)
	}

	// Mismatched InputsDigest must be rejected as an overclaim.
	bad := stamped
	bad.InputsDigest = "deadbeef"
	if _, err := StampDecisionReconstructionFields(bad); err == nil {
		t.Fatal("expected error for mismatched InputsDigest")
	}
}

func TestRecordDigestAndArtifactContentDigestP44(t *testing.T) {
	env := AccessEvidenceEnvelope{
		SchemaVersion:    AccessEvidenceSchemaVersion,
		ProducerInstance: "prod-1",
		SourceEventID:    "evt-100",
		EventType:        EventTypeAuthorizationDecision,
		AdapterVersion:   "1.0.0",
		OccurredAt:       "2026-07-04T13:30:45.000000000Z",
	}
	content := AuthorizationDecisionContent{
		SchemaVersion: AccessEvidenceSchemaVersion,
		Question: AccessQuestion{
			SchemaVersion: AccessEvidenceSchemaVersion,
			ActorRef:      "user:alice",
			Action:        "read",
		},
		Evaluator:        "policy-engine",
		EvaluatorVersion: "v1",
	}

	if _, err := RecordDigest(env, nil); err == nil {
		t.Fatal("expected error for nil content")
	}

	incompleteEnv := env
	incompleteEnv.SourceEventID = "   "
	if incompleteEnv.Valid() {
		t.Fatal("envelope with blank SourceEventID reported valid")
	}
	if _, err := RecordDigest(incompleteEnv, content); err == nil {
		t.Fatal("expected error for incomplete envelope")
	}

	wrongTypeEnv := env
	wrongTypeEnv.EventType = EventTypeActionObservation
	if _, err := RecordDigest(wrongTypeEnv, content); err == nil {
		t.Fatal("expected error for mismatched envelope EventType")
	}

	d1, err := RecordDigest(env, content)
	if err != nil {
		t.Fatalf("RecordDigest() error = %v", err)
	}
	d2, err := RecordDigest(env, content)
	if err != nil {
		t.Fatalf("second RecordDigest() error = %v", err)
	}
	if d1 != d2 || len(d1) != 64 {
		t.Fatalf("RecordDigest() not deterministic 64-hex: %q vs %q", d1, d2)
	}

	artA := ArtifactContentDigest([]byte("permit(principal, action, resource);"))
	artB := ArtifactContentDigest([]byte("forbid(principal, action, resource);"))
	if len(artA) != 64 || artA == artB {
		t.Fatalf("ArtifactContentDigest() unexpected: %q vs %q", artA, artB)
	}
}
