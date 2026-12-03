// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk"
)

// ⛔⛔ THESE CELLS COME FROM A MEASUREMENT, NOT A SUSPICION.
//
// When extracting this core from `codexhookpep.go` I ran its battery —22 cases, all green before and
// after— and then checked whether THAT battery really guarded what was extracted. **Three of four
// mutations survived**: confusing `CallID` with `Discriminator`, dropping the length prefix
// from the hash and letting an empty verdict not fall to deny. Only the fourth was caught
// (removing the ROLE from the operation key).
//
// A green run of 22 cases that does not cover three of the four properties you just moved is
// exactly a probe that answers the same for any input. These cells close the
// gap, and now protect BOTH engines instead of neither.

var testProfile = hookGovernanceProfile{
	Provider:        "test",
	Surface:         "test-pep",
	Capability:      "test.tool.use",
	ActionRoot:      "test.hook",
	OperationDomain: "olivares.test.operation.v1",
	EffectDomain:    "olivares.test.effect.v1",
	DecisionDomain:  "olivares.test.decision.v1",
}

// The length prefix is what keeps ("ab","c") and ("a","bc") from giving the same digest. Without
// it, two DIFFERENT facts collapse into one key and the record loses one without saying so.
func TestEngineHashDoesNotCollideWhenMovingABoundary(t *testing.T) {
	t.Parallel()

	if engineHash("ab", "c") == engineHash("a", "bc") {
		t.Fatal("two different inputs give the same hash: the length prefix is missing")
	}
	if first, second := engineHash("ab", "c"), engineHash("ab", "c"); first != second {
		t.Fatal("the hash is not stable")
	}
	// And an empty string is not the absence of the field.
	if engineHash("") == engineHash() {
		t.Fatal("an empty field cannot be worth the same as a field that is not there")
	}
}

// ⛔ `CallID` and `Discriminator` are NOT the same value, and this is the cell that pins it.
//
// The discriminator carries the fallback to the payload digest and goes ONLY in the operation key; the
// call id goes raw and ONLY in the request hash. Confusing them changes the digests of all
// lifecycle events —the ones that carry no call id— while still being valid hashes,
// which is the class of change that no shape test detects and that breaks backward
// rebind detection.
func TestCallIDAndDiscriminatorAreNotConfused(t *testing.T) {
	t.Parallel()

	tenant := model.TenantID("t-1")
	actor := actorRef{name: "a", kind: "system"}

	// A lifecycle event: with no call id, the discriminator falls back to the payload digest.
	lifecycle := engineFact{
		Event: "session_start", ExternalSessionID: "s-1",
		Discriminator: "payload-digest", CallID: "",
		PayloadDigest: "payload-digest", Verdict: "allow",
	}
	// The SAME fact if someone confused the two fields.
	confused := lifecycle
	confused.CallID = lifecycle.Discriminator

	a := engineEvidenceBinding(testProfile, tenant, lifecycle, actor, "decision")
	b := engineEvidenceBinding(testProfile, tenant, confused, actor, "decision")

	if a.OperationID != b.OperationID {
		t.Fatal("the call id must NOT enter the operation key")
	}
	if a.EffectDigest == b.EffectDigest {
		t.Fatal("the call id DOES describe the request: confusing it with the discriminator " +
			"leaves the digest equal and the change goes unnoticed")
	}
}

// The ROLE says what an entry IS —the decision, or its compensation— and has to keep the
// keys apart. Otherwise the compensation collides with the decision it compensates.
func TestRoleSeparatesDecisionFromCompensation(t *testing.T) {
	t.Parallel()

	f := engineFact{Event: "pre_tool_use", ExternalSessionID: "s-1", Discriminator: "d", Verdict: "deny"}
	dec := engineEvidenceBinding(testProfile, model.TenantID("t-1"), f, actorRef{}, "decision")
	comp := engineEvidenceBinding(testProfile, model.TenantID("t-1"), f, actorRef{}, "compensating-downgrade")
	if dec.OperationID == comp.OperationID {
		t.Fatal("the compensation collides with the decision it compensates")
	}
}

// Two engines cannot write the same action or the same key: if they did, their
// decisions would be indistinguishable in the record.
func TestTwoEnginesDoNotCollide(t *testing.T) {
	t.Parallel()

	f := engineFact{Event: "pre_tool_use", ExternalSessionID: "same-id", Discriminator: "d", Verdict: "deny"}

	// ⛔ ONLY THE PROVIDER CHANGES, and that is the point. The first version of this cell varied
	//    the provider AND the hash domain at once, so the assertion held because of the
	//    domain and the provider was not load-bearing: removing it from the alias survived the test. It is
	//    the OR trap whose two branches a fixture always satisfies through the same one.
	providerOnly := testProfile
	providerOnly.Provider = "other"
	a := engineEvidenceBinding(testProfile, model.TenantID("t-1"), f, actorRef{}, "decision")
	b := engineEvidenceBinding(providerOnly, model.TenantID("t-1"), f, actorRef{}, "decision")
	if a.OperationID == b.OperationID {
		t.Fatal("the SAME external id under two providers gave the same operation: the alias does not " +
			"carry the engine, and a redelivery from one engine would collide with the other's")
	}

	// And the second defense, measured separately: the hash domain also separates.
	domainOnly := testProfile
	domainOnly.OperationDomain = "olivares.other.operation.v1"
	c := engineEvidenceBinding(domainOnly, model.TenantID("t-1"), f, actorRef{}, "decision")
	if a.OperationID == c.OperationID {
		t.Fatal("the hash domain does not separate: the second defense does not exist")
	}

	// And the record's action, which is what an auditor reads.
	rootOnly := testProfile
	rootOnly.ActionRoot = "other.hook"
	if engineLedgerAction(testProfile, "deny", "deny") == engineLedgerAction(rootOnly, "deny", "deny") {
		t.Fatal("two engines write the same action in the record")
	}
}

// ⛔ An EMPTY verdict is recorded as DENY. Not knowing what was decided cannot be written
// as a permit: it would be the only way for a read failure to end up looking like an
// authorization.
func TestEmptyVerdictIsRecordedAsDeny(t *testing.T) {
	t.Parallel()

	if got := engineLedgerAction(testProfile, "", "deny"); got != "test.hook.deny" {
		t.Fatalf("an empty verdict has to be recorded as deny, got %q", got)
	}
	// Positive control: a present verdict is NOT replaced.
	if got := engineLedgerAction(testProfile, "allow", "deny"); got != "test.hook.allow" {
		t.Fatalf("a present verdict wins, got %q", got)
	}
}

// A store error we do not recognize is NOT «no fault»: it is classified as a
// write fault, so that the receipt rejects instead of assuming the record is fine.
func TestUnknownStoreErrorIsNotAbsenceOfFault(t *testing.T) {
	t.Parallel()

	cases := map[error]sdk.EvidenceFault{
		nil:                                     sdk.EvidenceFaultNone,
		store.ErrAuditSpoolFull:                 sdk.EvidenceFaultSpoolFull,
		store.ErrNotLeader:                      sdk.EvidenceFaultLedgerUnavailable,
		errors.New("something nobody has seen"): sdk.EvidenceFaultWriteError,
	}
	for err, want := range cases {
		if got := engineClassifyStoreFault(err); got != want {
			t.Fatalf("%v → %q, want %q", err, got, want)
		}
	}
}
