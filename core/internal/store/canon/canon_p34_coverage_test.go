// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package canon

import (
	"bytes"
	"errors"
	"testing"
)

func TestCanonicalMetaDeterminismAndErrorsP34(t *testing.T) {
	if got, err := CanonicalMeta(nil); err != nil || got != "{}" {
		t.Fatalf("CanonicalMeta(nil) = (%q, %v), want ({}, nil)", got, err)
	}
	if got, err := CanonicalMeta(map[string]any{}); err != nil || got != "{}" {
		t.Fatalf("CanonicalMeta(empty) = (%q, %v), want ({}, nil)", got, err)
	}

	a, err := CanonicalMeta(map[string]any{"z": 1, "a": "ok", "nested": map[string]any{"b": true, "a": 2}})
	if err != nil {
		t.Fatalf("CanonicalMeta(a) error: %v", err)
	}
	b, err := CanonicalMeta(map[string]any{"nested": map[string]any{"a": 2, "b": true}, "a": "ok", "z": 1})
	if err != nil {
		t.Fatalf("CanonicalMeta(b) error: %v", err)
	}
	if a != b {
		t.Fatalf("CanonicalMeta not deterministic: %q != %q", a, b)
	}

	if _, err := CanonicalMeta(map[string]any{"bad": func() {}}); err == nil {
		t.Fatal("expected error for unmarshalable metadata value, got nil")
	}
}

func TestValidateBlindAndMetaCommitmentForP34(t *testing.T) {
	if err := ValidateBlind(nil); err != nil {
		t.Fatalf("ValidateBlind(nil) unexpected error: %v", err)
	}
	validBlind := bytes.Repeat([]byte{0x42}, BlindLen)
	if err := ValidateBlind(validBlind); err != nil {
		t.Fatalf("ValidateBlind(32 bytes) unexpected error: %v", err)
	}

	malformed := [][]byte{
		{},
		make([]byte, 1),
		make([]byte, BlindLen-1),
		make([]byte, BlindLen+1),
	}
	for _, b := range malformed {
		err := ValidateBlind(b)
		if !errors.Is(err, ErrMalformedBlind) {
			t.Errorf("ValidateBlind(len=%d) = %v, want ErrMalformedBlind", len(b), err)
		}
		if _, err := MetaCommitmentFor(b, `{"k":"v"}`); !errors.Is(err, ErrMalformedBlind) {
			t.Errorf("MetaCommitmentFor(len=%d) = %v, want ErrMalformedBlind", len(b), err)
		}
	}

	meta := `{"action":"login"}`
	legacy, err := MetaCommitmentFor(nil, meta)
	if err != nil {
		t.Fatalf("MetaCommitmentFor(nil) error: %v", err)
	}
	if !bytes.Equal(legacy, MetaDigest(meta)) {
		t.Fatal("MetaCommitmentFor(nil) did not match MetaDigest")
	}

	blindA := bytes.Repeat([]byte{0x11}, BlindLen)
	blindB := bytes.Repeat([]byte{0x22}, BlindLen)
	commA, err := MetaCommitmentFor(blindA, meta)
	if err != nil {
		t.Fatalf("MetaCommitmentFor(blindA) error: %v", err)
	}
	commB, err := MetaCommitmentFor(blindB, meta)
	if err != nil {
		t.Fatalf("MetaCommitmentFor(blindB) error: %v", err)
	}
	if !bytes.Equal(commA, MetaCommitment(blindA, meta)) {
		t.Fatal("MetaCommitmentFor(blindA) did not match MetaCommitment")
	}
	if bytes.Equal(commA, commB) {
		t.Fatal("distinct blinds produced identical metadata commitments")
	}
	if bytes.Equal(commA, legacy) {
		t.Fatal("blinded commitment matched unblinded legacy digest")
	}
}

func TestEventValidateBoundariesP34(t *testing.T) {
	base := Event{
		MetaCommitment: bytes.Repeat([]byte{0x01}, hashLen),
		PrevHash:       ZeroHash(),
		PayloadHash:    nil,
	}
	if err := base.Validate(); err != nil {
		t.Fatalf("valid Event with nil PayloadHash failed: %v", err)
	}

	withEmptyPayload := base
	withEmptyPayload.PayloadHash = []byte{}
	if err := withEmptyPayload.Validate(); err != nil {
		t.Fatalf("valid Event with empty PayloadHash failed: %v", err)
	}

	withFullPayload := base
	withFullPayload.PayloadHash = bytes.Repeat([]byte{0x02}, hashLen)
	if err := withFullPayload.Validate(); err != nil {
		t.Fatalf("valid Event with 32-byte PayloadHash failed: %v", err)
	}

	badMeta := base
	badMeta.MetaCommitment = make([]byte, 16)
	if err := badMeta.Validate(); err == nil {
		t.Error("expected error for 16-byte MetaCommitment")
	}

	badPrev := base
	badPrev.PrevHash = make([]byte, 33)
	if err := badPrev.Validate(); err == nil {
		t.Error("expected error for 33-byte PrevHash")
	}

	badPayload := base
	badPayload.PayloadHash = make([]byte, 31)
	if err := badPayload.Validate(); err == nil {
		t.Error("expected error for 31-byte PayloadHash")
	}
}

func TestEventHashDeterminismAndDomainSeparationP34(t *testing.T) {
	ev := Event{
		TenantID:       "tenant-1",
		Seq:            7,
		OccurredAt:     "2026-07-15T12:00:00Z",
		Actor:          "user:alice",
		ActorKind:      "user",
		Action:         "session.create",
		TargetKind:     "session",
		TargetID:       "sess-1",
		MetaCommitment: MetaDigest(`{"ok":true}`),
		PayloadHash:    nil,
		PrevHash:       ZeroHash(),
	}

	h1, err := EventHash(ev)
	if err != nil {
		t.Fatalf("EventHash(ev) error: %v", err)
	}
	if len(h1) != hashLen {
		t.Fatalf("EventHash length = %d, want %d", len(h1), hashLen)
	}

	// nil PayloadHash and ZeroHash PayloadHash encode identically.
	evZeroPayload := ev
	evZeroPayload.PayloadHash = ZeroHash()
	hZero, err := EventHash(evZeroPayload)
	if err != nil {
		t.Fatalf("EventHash(zero payload) error: %v", err)
	}
	if !bytes.Equal(h1, hZero) {
		t.Fatal("nil PayloadHash and ZeroHash PayloadHash produced different hashes")
	}

	// Adjacent string boundary shift must change the hash (length-prefix property).
	shiftA := ev
	shiftA.Actor = "ab"
	shiftA.ActorKind = "c"
	shiftB := ev
	shiftB.Actor = "a"
	shiftB.ActorKind = "bc"
	ha, err := EventHash(shiftA)
	if err != nil {
		t.Fatalf("EventHash(shiftA) error: %v", err)
	}
	hb, err := EventHash(shiftB)
	if err != nil {
		t.Fatalf("EventHash(shiftB) error: %v", err)
	}
	if bytes.Equal(ha, hb) {
		t.Fatal("length-prefix collision between adjacent fields")
	}

	// Mutating Seq changes hash.
	evSeq := ev
	evSeq.Seq++
	hSeq, err := EventHash(evSeq)
	if err != nil {
		t.Fatalf("EventHash(evSeq) error: %v", err)
	}
	if bytes.Equal(h1, hSeq) {
		t.Fatal("mutating Seq did not change EventHash")
	}

	// Invalid event is refused by EventHash.
	evBad := ev
	evBad.PrevHash = nil
	if _, err := EventHash(evBad); err == nil {
		t.Fatal("EventHash accepted event with nil PrevHash")
	}
}

func TestFixedAndZeroHashP34(t *testing.T) {
	z1 := ZeroHash()
	if len(z1) != hashLen {
		t.Fatalf("ZeroHash len = %d, want %d", len(z1), hashLen)
	}
	z1[0] = 0xff
	z2 := ZeroHash()
	if z2[0] != 0 {
		t.Fatal("ZeroHash returned shared backing array")
	}

	short := fixed([]byte{0xaa, 0xbb})
	if len(short) != hashLen || short[0] != 0xaa || short[1] != 0xbb || short[2] != 0 {
		t.Fatalf("fixed(short) = %x, unexpected padding", short)
	}

	longIn := bytes.Repeat([]byte{0x55}, hashLen+5)
	longIn[hashLen] = 0x99
	longOut := fixed(longIn)
	if len(longOut) != hashLen || !bytes.Equal(longOut, longIn[:hashLen]) {
		t.Fatalf("fixed(long) did not truncate to %d bytes", hashLen)
	}
}
