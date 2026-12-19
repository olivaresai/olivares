// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package license

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"testing"
	"time"
)

func TestIssuancePhaseKnownAndProvisionalP27(t *testing.T) {
	cases := []struct {
		phase       IssuancePhase
		known       bool
		provisional bool
	}{
		{PhaseRefundWindow, true, true},
		{PhasePromotionHold, true, true},
		{PhaseTerm, true, false},
		{PhaseRenewalGrace, true, false},
		{IssuancePhase(""), false, false},
		{IssuancePhase("unknown_phase"), false, false},
	}
	for _, tc := range cases {
		if got := tc.phase.known(); got != tc.known {
			t.Errorf("IssuancePhase(%q).known() = %v, want %v", tc.phase, got, tc.known)
		}
		if got := tc.phase.provisional(); got != tc.provisional {
			t.Errorf("IssuancePhase(%q).provisional() = %v, want %v", tc.phase, got, tc.provisional)
		}
	}
}

func TestUTCTimeAndOptionalUTCP27(t *testing.T) {
	valid := "2026-08-01T12:34:56Z"
	got, err := utcTime("issued_at", &valid)
	if err != nil {
		t.Fatalf("utcTime valid failed: %v", err)
	}
	if !got.Equal(time.Date(2026, 8, 1, 12, 34, 56, 0, time.UTC)) {
		t.Fatalf("utcTime = %v, unexpected instant", got)
	}

	// Required field rejects nil and blank strings.
	if _, err := utcTime("issued_at", nil); err == nil {
		t.Errorf("utcTime(nil) expected error")
	}
	blank := "   "
	if _, err := utcTime("issued_at", &blank); err == nil {
		t.Errorf("utcTime(blank) expected error")
	}

	// Non-Z UTC offset (+00:00) and non-RFC3339 must be rejected.
	offset := "2026-08-01T12:34:56+00:00"
	if _, err := parseUTC("issued_at", offset); err == nil || !strings.Contains(err.Error(), "trailing Z") {
		t.Errorf("parseUTC(+00:00) = %v, want trailing Z error", err)
	}
	if _, err := parseUTC("issued_at", "not-a-timestamp"); err == nil {
		t.Errorf("parseUTC(invalid) expected error")
	}

	// optionalUTC accepts nil (zero time), rejects empty string, parses valid Z string.
	if z, err := optionalUTC("lease_until", nil); err != nil || !z.IsZero() {
		t.Fatalf("optionalUTC(nil) = (%v, %v), want zero, nil", z, err)
	}
	empty := ""
	if _, err := optionalUTC("lease_until", &empty); err == nil {
		t.Errorf("optionalUTC(empty) expected error")
	}
	if parsed, err := optionalUTC("lease_until", &valid); err != nil || parsed.IsZero() {
		t.Fatalf("optionalUTC(valid) = (%v, %v), want parsed time", parsed, err)
	}
}

func TestRejectDuplicateKeysInP27(t *testing.T) {
	// Valid JSON with repeated string values (not keys) and nested arrays/objects passes.
	okJSON := []byte(`{"issued_at":"2026-08-01T00:00:00Z","not_before":"2026-08-01T00:00:00Z","seq":1,"grants":[{"id":"g1","n":2},{"id":"g2","n":2}]}`)
	if err := rejectDuplicateKeys(okJSON); err != nil {
		t.Fatalf("rejectDuplicateKeys(valid) = %v, want nil", err)
	}

	badCases := []struct {
		name    string
		payload string
		wantSub string
	}{
		{"top-level dup", `{"a":1,"a":2}`, `names "a" twice`},
		{"nested dup", `{"outer":{"k":"v1","k":"v2"}}`, `names "k" twice`},
		{"array element dup", `{"grants":[{"id":"1","id":"2"}]}`, `names "id" twice`},
		{"float number", `{"seq":1.5}`, `non-canonical number`},
		{"exponent number", `{"seq":1e2}`, `non-canonical number`},
		{"malformed json", `{"seq":@}`, `not valid JSON`},
	}
	for _, tc := range badCases {
		err := rejectDuplicateKeysIn([]byte(tc.payload), "test doc")
		if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
			t.Errorf("%s: err = %v, want substring %q", tc.name, err, tc.wantSub)
		}
	}
}

func TestDecodePublicAndPrivateKeyP27(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	gotPub, err := DecodePublicKey("  " + EncodeKey(pub) + "\n")
	if err != nil || !bytes.Equal(gotPub, pub) {
		t.Fatalf("DecodePublicKey round-trip failed: err=%v", err)
	}
	gotPriv, err := DecodePrivateKey("\t" + EncodeKey(priv) + " ")
	if err != nil || !bytes.Equal(gotPriv, priv) {
		t.Fatalf("DecodePrivateKey round-trip failed: err=%v", err)
	}

	if _, err := DecodePublicKey("not-base64!!!"); err == nil {
		t.Errorf("DecodePublicKey(bad base64) expected error")
	}
	if _, err := DecodePublicKey(EncodeKey([]byte{1, 2, 3})); err == nil {
		t.Errorf("DecodePublicKey(short) expected error")
	}
	if _, err := DecodePrivateKey("not-base64!!!"); err == nil {
		t.Errorf("DecodePrivateKey(bad base64) expected error")
	}
	if _, err := DecodePrivateKey(EncodeKey(pub)); err == nil {
		t.Errorf("DecodePrivateKey(wrong length) expected error")
	}
}

func TestFromWireP27(t *testing.T) {
	issued := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	expires := time.Date(2027, 7, 1, 10, 0, 0, 0, time.UTC)
	grace := expires.Add(72 * time.Hour)
	orig := Claims{
		Licensee:    "Acme Corp",
		Plan:        "commercial",
		SupportTier: "business",
		HolderID:    "h-42",
		Serial:      "SER-001",
		Profile:     "online",
		Features:    []string{"audit", "notify"},
		MaxTenants:  10,
		IssuedAt:    issued,
		ExpiresAt:   expires,
		GraceUntil:  grace,
	}

	w := toWire(orig)
	got, err := fromWire(w)
	if err != nil {
		t.Fatalf("fromWire valid failed: %v", err)
	}
	if got.Licensee != orig.Licensee || got.Serial != orig.Serial || !got.IssuedAt.Equal(issued) || !got.ExpiresAt.Equal(expires) || !got.GraceUntil.Equal(grace) {
		t.Fatalf("fromWire round-trip mismatch: %+v", got)
	}

	badWires := []wire{
		{IssuedAt: "bad-time"},
		{IssuedAt: "2026-07-01T10:00:00Z", ExpiresAt: "bad-time"},
		{IssuedAt: "2026-07-01T10:00:00Z", GraceUntil: "bad-time"},
	}
	for i, bw := range badWires {
		if _, err := fromWire(bw); err == nil {
			t.Errorf("fromWire bad case %d expected error", i)
		}
	}
}
