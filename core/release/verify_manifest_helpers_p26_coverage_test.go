// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package release

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func TestDecodeSignatureP26(t *testing.T) {
	raw := bytes.Repeat([]byte{0xAB}, ed25519.SignatureSize)

	gotRaw, err := decodeSignature(raw)
	if err != nil || !bytes.Equal(gotRaw, raw) {
		t.Fatalf("decodeSignature(raw) = (%d bytes, %v), want exact 64 bytes", len(gotRaw), err)
	}

	stdB64 := []byte("  " + base64.StdEncoding.EncodeToString(raw) + "\n")
	gotStd, err := decodeSignature(stdB64)
	if err != nil || !bytes.Equal(gotStd, raw) {
		t.Fatalf("decodeSignature(stdB64) = (%d bytes, %v), want exact 64 bytes", len(gotStd), err)
	}

	urlB64 := []byte(base64.RawURLEncoding.EncodeToString(raw))
	gotURL, err := decodeSignature(urlB64)
	if err != nil || !bytes.Equal(gotURL, raw) {
		t.Fatalf("decodeSignature(urlB64) = (%d bytes, %v), want exact 64 bytes", len(gotURL), err)
	}

	if _, err := decodeSignature([]byte("not-base64!!!")); err == nil {
		t.Error("decodeSignature(invalid) = nil, want error")
	}
	shortB64 := []byte(base64.StdEncoding.EncodeToString([]byte("too-short")))
	if _, err := decodeSignature(shortB64); err == nil {
		t.Error("decodeSignature(short decoded) = nil, want error")
	}
}

func TestVerifySignatureP26(t *testing.T) {
	seed := bytes.Repeat([]byte{0x42}, ed25519.SeedSize)
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)
	msg := []byte("release-payload-p26")
	sig := ed25519.Sign(priv, msg)

	if err := VerifySignature(msg, sig, pub); err != nil {
		t.Fatalf("VerifySignature(valid raw) = %v, want nil", err)
	}
	if err := VerifySignature(msg, []byte(base64.StdEncoding.EncodeToString(sig)), pub); err != nil {
		t.Fatalf("VerifySignature(valid b64) = %v, want nil", err)
	}
	if err := VerifySignature(msg, sig, nil); !errors.Is(err, ErrNoKey) {
		t.Errorf("VerifySignature(nil key) = %v, want ErrNoKey", err)
	}
	if err := VerifySignature(msg, sig, ed25519.PublicKey("short")); !errors.Is(err, ErrNoKey) {
		t.Errorf("VerifySignature(short key) = %v, want ErrNoKey", err)
	}
	if err := VerifySignature([]byte("tampered"), sig, pub); !errors.Is(err, ErrBadSignature) {
		t.Errorf("VerifySignature(tampered) = %v, want ErrBadSignature", err)
	}
	if err := VerifySignature(msg, []byte("not-valid-sig"), pub); err == nil || errors.Is(err, ErrBadSignature) {
		t.Errorf("VerifySignature(malformed sig) = %v, want decode error", err)
	}
}

func TestVerifySHA256HexP26(t *testing.T) {
	digest := strings.Repeat("a1", 32)
	if err := VerifySHA256Hex(digest, "  "+strings.ToUpper(digest)+"\n"); err != nil {
		t.Errorf("VerifySHA256Hex(matching uppercase+spaces) = %v, want nil", err)
	}
	other := strings.Repeat("b2", 32)
	if err := VerifySHA256Hex(digest, other); !errors.Is(err, ErrChecksumMismatch) {
		t.Errorf("VerifySHA256Hex(mismatch) = %v, want ErrChecksumMismatch", err)
	}
}

func TestValidEditionAndManifestErrP26(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"community", true},
		{"business", true},
		{"a", true},
		{"ent+fips-2", true},
		{strings.Repeat("a", 32), true},
		{"", false},
		{strings.Repeat("a", 33), false},
		{"1edition", false},
		{"Community", false},
		{"ent_pro", false},
		{"-dash", false},
	}
	for _, tc := range cases {
		if got := validEdition(tc.in); got != tc.want {
			t.Errorf("validEdition(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}

	err := manifestErr("bad field %s (%d)", "edition", 42)
	var me *ManifestError
	if !errors.As(err, &me) {
		t.Fatalf("manifestErr did not return *ManifestError: %T", err)
	}
	if me.Error() != "bad field edition (42)" {
		t.Errorf("ManifestError.Error() = %q, want %q", me.Error(), "bad field edition (42)")
	}
}

func TestRevokedSetValidateP26(t *testing.T) {
	var nilSet *RevokedSet
	if err := nilSet.validate(); err != nil {
		t.Errorf("nil RevokedSet.validate() = %v, want nil", err)
	}

	valid := &RevokedSet{
		Serials:         []string{"ser-1", "ser-2"},
		HolderIDs:       []string{"holder-1"},
		LicenseKeyEpoch: 1700000000,
	}
	if err := valid.validate(); err != nil {
		t.Errorf("valid RevokedSet.validate() = %v, want nil", err)
	}

	badCases := []struct {
		name string
		set  *RevokedSet
	}{
		{"empty serial", &RevokedSet{Serials: []string{"   "}}},
		{"padded serial", &RevokedSet{Serials: []string{" ser-1"}}},
		{"control char serial", &RevokedSet{Serials: []string{"ser\x001"}}},
		{"duplicate serial", &RevokedSet{Serials: []string{"ser-1", "ser-1"}}},
		{"duplicate holder", &RevokedSet{HolderIDs: []string{"h1", "h1"}}},
		{"negative epoch", &RevokedSet{LicenseKeyEpoch: -1}},
		{"too many serials", &RevokedSet{Serials: make([]string, maxRevokedEntries+1)}},
	}
	for _, tc := range badCases {
		if err := tc.set.validate(); err == nil {
			t.Errorf("%s: validate() = nil, want error", tc.name)
		}
	}
}
