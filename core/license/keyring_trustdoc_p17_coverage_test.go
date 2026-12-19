// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package license

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func p17LicenseKey(seed byte) ed25519.PublicKey {
	raw := make([]byte, ed25519.SeedSize)
	for i := range raw {
		raw[i] = seed + byte(i)
	}
	priv := ed25519.NewKeyFromSeed(raw)
	return priv.Public().(ed25519.PublicKey)
}

func TestParseKeyStateP17(t *testing.T) {
	t.Parallel()

	cases := []struct {
		input   string
		want    KeyState
		wantErr bool
	}{
		{input: "current", want: KeyStateCurrent},
		{input: "verify_only", want: KeyStateVerifyOnly},
		{input: "revoked", want: KeyStateRevoked},
		{input: " current ", wantErr: true},
		{input: "CURRENT", wantErr: true},
		{input: "expired", wantErr: true},
		{input: "", wantErr: true},
	}

	for _, tc := range cases {
		t.Run("state_"+tc.input, func(t *testing.T) {
			t.Parallel()
			got, err := ParseKeyState(tc.input)
			if tc.wantErr {
				if !errors.Is(err, ErrKeyringInvalid) {
					t.Fatalf("ParseKeyState(%q) err = %v, want ErrKeyringInvalid", tc.input, err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("ParseKeyState(%q) = (%q, %v), want (%q, nil)", tc.input, got, err, tc.want)
			}
		})
	}
}

func TestKeyIDAndTrustDocumentKeyKIDP17(t *testing.T) {
	t.Parallel()

	pub := p17LicenseKey(0x10)
	kid, err := KeyID(pub)
	if err != nil {
		t.Fatalf("KeyID() error = %v", err)
	}
	if !strings.HasPrefix(kid, "sha256:") || len(kid) != len("sha256:")+64 {
		t.Fatalf("KeyID() = %q, want sha256:<64 hex>", kid)
	}
	if got := (TrustDocumentKey{PublicKey: pub}).KID(); got != kid {
		t.Fatalf("TrustDocumentKey.KID() = %q, want %q", got, kid)
	}

	if _, err := KeyID(ed25519.PublicKey{1, 2, 3}); !errors.Is(err, ErrKeyringInvalid) {
		t.Fatalf("KeyID(short) err = %v, want ErrKeyringInvalid", err)
	}
	if got := (TrustDocumentKey{PublicKey: ed25519.PublicKey{1, 2}}).KID(); got != "" {
		t.Fatalf("malformed TrustDocumentKey.KID() = %q, want empty", got)
	}
}

func TestTrustDocumentEncodeDecodeRoundTripP17(t *testing.T) {
	t.Parallel()

	curPub := p17LicenseKey(0x21)
	retPub := p17LicenseKey(0x22)
	revPub := p17LicenseKey(0x23)
	retiredAt := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	verifyUntil := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)

	doc := TrustDocument{
		MinKeyEpoch: 2,
		Keys: []TrustDocumentKey{
			{PublicKey: curPub, State: KeyStateCurrent, Epoch: 2},
			{PublicKey: retPub, State: KeyStateVerifyOnly, Epoch: 1, RetiredAt: retiredAt, VerifyUntil: verifyUntil},
			{PublicKey: revPub, State: KeyStateRevoked, Epoch: 1},
		},
	}

	encoded, err := EncodeTrustDocument(doc)
	if err != nil {
		t.Fatalf("EncodeTrustDocument() error = %v", err)
	}
	if !bytes.HasSuffix(encoded, []byte("\n")) {
		t.Fatal("EncodeTrustDocument() output must end with newline")
	}

	decoded, err := DecodeTrustDocument(encoded)
	if err != nil {
		t.Fatalf("DecodeTrustDocument() error = %v", err)
	}
	if decoded.MinKeyEpoch != 2 || len(decoded.Keys) != 3 {
		t.Fatalf("decoded = %+v", decoded)
	}
	if !decoded.Keys[0].PublicKey.Equal(curPub) || decoded.Keys[0].State != KeyStateCurrent {
		t.Fatalf("key 0 mismatch: %+v", decoded.Keys[0])
	}
	if !decoded.Keys[1].RetiredAt.Equal(retiredAt) || !decoded.Keys[1].VerifyUntil.Equal(verifyUntil) {
		t.Fatalf("key 1 timestamps mismatch: %+v", decoded.Keys[1])
	}
	if decoded.Keys[2].State != KeyStateRevoked {
		t.Fatalf("key 2 state = %q, want revoked", decoded.Keys[2].State)
	}
}

func TestDecodeTrustDocumentErrorsP17(t *testing.T) {
	t.Parallel()

	pub := p17LicenseKey(0x31)
	b64Pub := base64.StdEncoding.EncodeToString(pub)
	kid, _ := KeyID(pub)

	cases := []struct {
		name    string
		raw     []byte
		wantSub string
	}{
		{
			name:    "exceeds size limit",
			raw:     bytes.Repeat([]byte(" "), MaxTrustDocumentBytes+1),
			wantSub: "exceeds",
		},
		{
			name:    "duplicate json key",
			raw:     []byte(`{"schema":"olivares.license.trust.v1","schema":"olivares.license.trust.v1","keys":[]}`),
			wantSub: `names "schema" twice`,
		},
		{
			name:    "unknown field",
			raw:     []byte(`{"schema":"olivares.license.trust.v1","keys":[],"extra":true}`),
			wantSub: "does not decode",
		},
		{
			name:    "trailing json document",
			raw:     []byte(`{"schema":"olivares.license.trust.v1","keys":[]}{}`),
			wantSub: "trailing data",
		},
		{
			name:    "wrong schema",
			raw:     []byte(`{"schema":"olivares.license.trust.v2","keys":[]}`),
			wantSub: "is not",
		},
		{
			name:    "missing keys list",
			raw:     []byte(`{"schema":"olivares.license.trust.v1"}`),
			wantSub: "no keys list",
		},
		{
			name:    "bad base64 public_key",
			raw:     []byte(`{"schema":"olivares.license.trust.v1","keys":[{"kid":"` + kid + `","public_key":"%%%","state":"current"}]}`),
			wantSub: "not a base64 Ed25519 public key",
		},
		{
			name:    "mismatched kid",
			raw:     []byte(`{"schema":"olivares.license.trust.v1","keys":[{"kid":"sha256:` + strings.Repeat("0", 64) + `","public_key":"` + b64Pub + `","state":"current"}]}`),
			wantSub: "not the key id derived",
		},
		{
			name:    "non-utc retired_at",
			raw:     []byte(`{"schema":"olivares.license.trust.v1","keys":[{"kid":"` + kid + `","public_key":"` + b64Pub + `","state":"verify_only","retired_at":"2026-05-01T00:00:00+02:00"}]}`),
			wantSub: "retired_at",
		},
		{
			name:    "duplicate key entries",
			raw:     []byte(`{"schema":"olivares.license.trust.v1","keys":[{"kid":"` + kid + `","public_key":"` + b64Pub + `","state":"current"},{"kid":"` + kid + `","public_key":"` + b64Pub + `","state":"revoked"}]}`),
			wantSub: "appears twice",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := DecodeTrustDocument(tc.raw)
			if !errors.Is(err, ErrKeyringInvalid) {
				t.Fatalf("DecodeTrustDocument() err = %v, want ErrKeyringInvalid", err)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("DecodeTrustDocument() err = %q, want substring %q", err.Error(), tc.wantSub)
			}
		})
	}
}

func TestTrustDocumentApplyMergesBaseP17(t *testing.T) {
	t.Parallel()

	baseKeep := p17LicenseKey(0x41)
	baseOverride := p17LicenseKey(0x42)
	addedPub := p17LicenseKey(0x43)

	base := []TrustedKey{
		{PublicKey: baseKeep, State: KeyStateCurrent, Epoch: 1, Source: "embedded"},
		{PublicKey: baseOverride, State: KeyStateCurrent, Epoch: 1, Source: "embedded"},
	}
	doc := TrustDocument{
		MinKeyEpoch: 1,
		Keys: []TrustDocumentKey{
			{PublicKey: baseOverride, State: KeyStateRevoked, Epoch: 1},
			{PublicKey: addedPub, State: KeyStateCurrent, Epoch: 2},
		},
	}

	kr, err := doc.Apply(base)
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if len(kr.keys) != 3 {
		t.Fatalf("len(kr.keys) = %d, want 3", len(kr.keys))
	}

	byKID := make(map[string]TrustedKey, len(kr.keys))
	for _, k := range kr.keys {
		byKID[k.KID()] = k
	}
	keepID, _ := KeyID(baseKeep)
	overrideID, _ := KeyID(baseOverride)
	addedID, _ := KeyID(addedPub)

	if byKID[keepID].Source != "embedded" || byKID[keepID].State != KeyStateCurrent {
		t.Fatalf("kept base key = %+v", byKID[keepID])
	}
	if byKID[overrideID].Source != "data-dir" || byKID[overrideID].State != KeyStateRevoked {
		t.Fatalf("overridden base key = %+v", byKID[overrideID])
	}
	if byKID[addedID].Source != "data-dir" || byKID[addedID].Epoch != 2 {
		t.Fatalf("added key = %+v", byKID[addedID])
	}

	// Malformed base key fails closed.
	if _, err := doc.Apply([]TrustedKey{{PublicKey: ed25519.PublicKey{1}, State: KeyStateCurrent}}); !errors.Is(err, ErrKeyringInvalid) {
		t.Fatalf("Apply(bad base) err = %v, want ErrKeyringInvalid", err)
	}
}

func TestRenewalWarningAndRenewedByNoteP17(t *testing.T) {
	t.Parallel()

	warningCases := []struct {
		name   string
		state  string
		left   time.Duration
		reason string
		want   string
	}{
		{
			name:  "failing rounds up to singular 1 hour",
			state: RenewalFailing,
			left:  15 * time.Minute,
			want:  "license renewal failed: 1 hour left; connect this server to renew",
		},
		{
			name:  "failing rounds up to plural hours",
			state: RenewalFailing,
			left:  2*time.Hour + time.Second,
			want:  "license renewal failed: 3 hours left; connect this server to renew",
		},
		{
			name:   "refused with binding_denied and remaining time",
			state:  RenewalRefused,
			left:   4 * time.Hour,
			reason: "binding_denied",
			want:   "license renewal refused by the license service: this server is no longer the one this license is activated on; 4 hours left",
		},
		{
			name:   "refused with authority_denied and zero time",
			state:  RenewalRefused,
			left:   0,
			reason: "authority_denied",
			want:   "license renewal refused by the license service: the license no longer covers this server",
		},
		{
			name:   "refused with operation_conflict",
			state:  RenewalRefused,
			left:   0,
			reason: "operation_conflict",
			want:   "license renewal refused by the license service: another server holds the lease of this license",
		},
		{
			name:   "refused with proof_invalid",
			state:  RenewalRefused,
			left:   0,
			reason: "proof_invalid",
			want:   "license renewal refused by the license service: the license service did not accept this server's proof of identity",
		},
		{
			name:   "refused with unknown reason code omits detail",
			state:  RenewalRefused,
			left:   0,
			reason: "custom_unknown",
			want:   "license renewal refused by the license service",
		},
		{
			name:  "not_renewed returns NotRenewedSentence",
			state: RenewalNotRenewed,
			left:  0,
			want:  NotRenewedSentence,
		},
		{
			name:  "unknown state returns empty",
			state: "active",
			left:  time.Hour,
			want:  "",
		},
	}

	for _, tc := range warningCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := RenewalWarning(tc.state, tc.left, tc.reason); got != tc.want {
				t.Fatalf("RenewalWarning(%q, %v, %q) = %q, want %q", tc.state, tc.left, tc.reason, got, tc.want)
			}
		})
	}

	end := time.Date(2027, 1, 15, 10, 30, 0, 0, time.FixedZone("UTC+2", 2*3600))
	if got := RenewedByNote(RenewedByService, end); !strings.Contains(got, "renews this license itself") {
		t.Fatalf("RenewedByNote(service) = %q", got)
	}
	if got := RenewedByNote(RenewedByFile, end); !strings.Contains(got, "2027-01-15T08:30:00Z") {
		t.Fatalf("RenewedByNote(file) = %q, want UTC RFC3339", got)
	}
	if got := RenewedByNote("other", end); got != "" {
		t.Fatalf("RenewedByNote(other) = %q, want empty", got)
	}
}

func TestAddonRequiredErrorAndRefusalP17(t *testing.T) {
	t.Parallel()

	errBoth := AddonRequired("compliance-packs", "compliance.depth.export")
	var are *AddonRequiredError
	if !errors.As(errBoth, &are) {
		t.Fatal("expected *AddonRequiredError")
	}
	if are.RequiredEdition() != EditionBusiness {
		t.Fatalf("default RequiredEdition() = %q, want %q", are.RequiredEdition(), EditionBusiness)
	}
	if are.ClientMessage() != are.Error() || !strings.Contains(are.Error(), `"compliance.depth.export" requires the "compliance-packs" add-on`) {
		t.Fatalf("unexpected Error()/ClientMessage(): %q", are.Error())
	}

	errEnt := AddonRequiredIn(EditionEnterprise, "audit-pack", "")
	if !errors.As(errEnt, &are) || are.RequiredEdition() != EditionEnterprise {
		t.Fatalf("explicit RequiredEdition() = %q, want %q", are.RequiredEdition(), EditionEnterprise)
	}
	if !strings.Contains(are.Error(), `requires the "audit-pack" add-on`) {
		t.Fatalf("addon-only Error() = %q", are.Error())
	}

	emptyErr := &AddonRequiredError{}
	if emptyErr.Error() != ErrAddonRequiresLicense.Error() {
		t.Fatalf("empty Error() = %q, want %q", emptyErr.Error(), ErrAddonRequiresLicense.Error())
	}

	addon, op, ok := AddonRefusal(fmt.Errorf("wrapped: %w", errBoth))
	if !ok || addon != "compliance-packs" || op != "compliance.depth.export" {
		t.Fatalf("AddonRefusal(wrapped) = (%q, %q, %v)", addon, op, ok)
	}
	addon, op, ok = AddonRefusal(ErrAddonRequiresLicense)
	if !ok || addon != "" || op != "" {
		t.Fatalf("AddonRefusal(sentinel) = (%q, %q, %v)", addon, op, ok)
	}
	if _, _, ok := AddonRefusal(errors.New("unrelated")); ok {
		t.Fatal("AddonRefusal(unrelated) = true, want false")
	}
	if _, _, ok := AddonRefusal(nil); ok {
		t.Fatal("AddonRefusal(nil) = true, want false")
	}
}
