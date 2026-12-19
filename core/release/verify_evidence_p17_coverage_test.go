// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package release

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

func p17Keypair(seed byte) (ed25519.PublicKey, ed25519.PrivateKey) {
	raw := make([]byte, ed25519.SeedSize)
	for i := range raw {
		raw[i] = seed + byte(i)
	}
	priv := ed25519.NewKeyFromSeed(raw)
	return priv.Public().(ed25519.PublicKey), priv
}

func TestDecodePublicKeyAndFingerprintP17(t *testing.T) {
	t.Parallel()

	pub, _ := p17Keypair(0x11)
	stdB64 := base64.StdEncoding.EncodeToString(pub)
	urlB64 := base64.RawURLEncoding.EncodeToString(pub)

	if got := Fingerprint(nil); got != "" {
		t.Fatalf("Fingerprint(nil) = %q, want empty", got)
	}
	fp := Fingerprint(pub)
	if len(fp) != 8 || !isHex(fp) {
		t.Fatalf("Fingerprint(pub) = %q, want 8 lowercase hex chars", fp)
	}

	cases := []struct {
		name    string
		input   string
		wantErr string
	}{
		{name: "std base64", input: stdB64},
		{name: "raw url base64 with whitespace", input: "  " + urlB64 + "\n"},
		{name: "empty", input: "   ", wantErr: "empty public key"},
		{name: "invalid base64", input: "%%%not-base64%%%", wantErr: "not valid base64"},
		{name: "short decoded key", input: base64.StdEncoding.EncodeToString([]byte("short")), wantErr: "want 32"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := DecodePublicKey(tc.input)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if !got.Equal(pub) {
					t.Fatalf("decoded key mismatch")
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("DecodePublicKey(%q) err = %v, want substring %q", tc.input, err, tc.wantErr)
			}
		})
	}
}

func TestDecodeSignatureAndVerifySignatureP17(t *testing.T) {
	t.Parallel()

	pub, priv := p17Keypair(0x22)
	otherPub, _ := p17Keypair(0x33)
	msg := []byte("checksums payload")
	rawSig := ed25519.Sign(priv, msg)
	stdSig := []byte(base64.StdEncoding.EncodeToString(rawSig) + "\n")
	urlSig := []byte(base64.RawURLEncoding.EncodeToString(rawSig))

	cases := []struct {
		name    string
		msg     []byte
		sig     []byte
		pub     ed25519.PublicKey
		wantErr error
		wantSub string
	}{
		{name: "raw 64-byte signature", msg: msg, sig: rawSig, pub: pub},
		{name: "std base64 signature", msg: msg, sig: stdSig, pub: pub},
		{name: "raw url base64 signature", msg: msg, sig: urlSig, pub: pub},
		{name: "nil public key fails closed", msg: msg, sig: rawSig, pub: nil, wantErr: ErrNoKey},
		{name: "short public key fails closed", msg: msg, sig: rawSig, pub: ed25519.PublicKey{1, 2, 3}, wantErr: ErrNoKey},
		{name: "tampered message rejected", msg: []byte("tampered"), sig: rawSig, pub: pub, wantErr: ErrBadSignature},
		{name: "wrong public key rejected", msg: msg, sig: rawSig, pub: otherPub, wantErr: ErrBadSignature},
		{name: "non-base64 signature rejected", msg: msg, sig: []byte("!!!bad!!!"), pub: pub, wantSub: "neither 64 raw bytes nor base64"},
		{name: "wrong decoded length rejected", msg: msg, sig: []byte(base64.StdEncoding.EncodeToString([]byte("tiny"))), pub: pub, wantSub: "want 64"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := VerifyChecksumsSignature(tc.msg, tc.sig, tc.pub)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("VerifyChecksumsSignature() err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if tc.wantSub != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
					t.Fatalf("VerifyChecksumsSignature() err = %v, want substring %q", err, tc.wantSub)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestParseChecksumsP17(t *testing.T) {
	t.Parallel()

	sumA := strings.Repeat("a", 64)
	sumB := strings.Repeat("B", 64)

	t.Run("valid text and binary entries with comments and CRLF", func(t *testing.T) {
		t.Parallel()
		raw := []byte("# comment\r\n\r\n" + sumA + "  olivares_linux_amd64.tar.gz\r\n" + sumB + " *olivares_linux_arm64.tar.gz\n")
		got, err := ParseChecksums(raw)
		if err != nil {
			t.Fatalf("ParseChecksums() error = %v", err)
		}
		if got["olivares_linux_amd64.tar.gz"] != sumA {
			t.Fatalf("amd64 sum = %q, want %q", got["olivares_linux_amd64.tar.gz"], sumA)
		}
		if got["olivares_linux_arm64.tar.gz"] != strings.ToLower(sumB) {
			t.Fatalf("arm64 sum = %q, want lowercase %q", got["olivares_linux_arm64.tar.gz"], strings.ToLower(sumB))
		}
	})

	cases := []struct {
		name    string
		raw     string
		wantErr string
	}{
		{name: "empty file", raw: "", wantErr: "lists no artifacts"},
		{name: "comments only", raw: "# header\n   \n", wantErr: "lists no artifacts"},
		{name: "malformed single token", raw: sumA + "\n", wantErr: "is malformed"},
		{name: "non-sha256 digest length", raw: "abcd  file.tar.gz\n", wantErr: "non-SHA-256 digest"},
		{name: "non-hex digest", raw: strings.Repeat("g", 64) + "  file.tar.gz\n", wantErr: "non-SHA-256 digest"},
		{name: "missing filename after marker", raw: sumA + " *\n", wantErr: "names no file"},
		{name: "duplicate filename rejected", raw: sumA + "  dup.tar.gz\n" + strings.Repeat("c", 64) + "  dup.tar.gz\n", wantErr: "a second time"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := ParseChecksums([]byte(tc.raw)); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("ParseChecksums() err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestVerifyArtifactSHA256AndVerifyP17(t *testing.T) {
	t.Parallel()

	pub, priv := p17Keypair(0x44)
	artifact := []byte("release binary bytes")
	sum := sha256.Sum256(artifact)
	hexSum := hex.EncodeToString(sum[:])

	if err := VerifyArtifactSHA256(artifact, "  "+strings.ToUpper(hexSum)+"\n"); err != nil {
		t.Fatalf("VerifyArtifactSHA256() valid error = %v", err)
	}
	if err := VerifyArtifactSHA256(artifact, strings.Repeat("0", 64)); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("VerifyArtifactSHA256() mismatch err = %v, want ErrChecksumMismatch", err)
	}

	checksums := []byte(hexSum + "  olivares.tar.gz\n")
	sig := ed25519.Sign(priv, checksums)

	if err := Verify(artifact, checksums, sig, "olivares.tar.gz", pub); err != nil {
		t.Fatalf("Verify() valid error = %v", err)
	}
	if err := Verify(artifact, checksums, sig, "olivares.tar.gz", nil); !errors.Is(err, ErrNoKey) {
		t.Fatalf("Verify() nil key err = %v, want ErrNoKey", err)
	}
	if err := Verify(artifact, checksums, sig, "other.tar.gz", pub); !errors.Is(err, ErrNotInManifest) {
		t.Fatalf("Verify() missing file err = %v, want ErrNotInManifest", err)
	}
	if err := Verify([]byte("corrupted"), checksums, sig, "olivares.tar.gz", pub); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("Verify() corrupted artifact err = %v, want ErrChecksumMismatch", err)
	}
}

func TestEmbeddedKeyChannelDomainSeparationP17(t *testing.T) {
	origStable := artifactVerifyKeyB64
	origNightly := nightlyVerifyKeyB64
	t.Cleanup(func() {
		artifactVerifyKeyB64 = origStable
		nightlyVerifyKeyB64 = origNightly
	})

	stablePub, _ := p17Keypair(0x55)
	nightlyPub, _ := p17Keypair(0x66)
	stableB64 := base64.StdEncoding.EncodeToString(stablePub)
	nightlyB64 := base64.StdEncoding.EncodeToString(nightlyPub)

	// Empty keys.
	artifactVerifyKeyB64, nightlyVerifyKeyB64 = "", ""
	if KeyConfigured() || NightlyKeyConfigured() {
		t.Fatal("expected neither key configured when empty")
	}
	if KeyOrigin() != "none" || NightlyKeyOrigin() != "none" {
		t.Fatalf("origins = (%q, %q), want (none, none)", KeyOrigin(), NightlyKeyOrigin())
	}
	if KeyFingerprint() != "" || NightlyKeyFingerprint() != "" {
		t.Fatal("expected empty fingerprints when unconfigured")
	}

	// Malformed keys.
	artifactVerifyKeyB64, nightlyVerifyKeyB64 = "not-base64", "not-base64"
	if KeyOrigin() != "misconfigured" || NightlyKeyOrigin() != "misconfigured" {
		t.Fatalf("malformed origins = (%q, %q), want misconfigured", KeyOrigin(), NightlyKeyOrigin())
	}

	// Colliding nightly key equals stable key -> nightly fails closed as misconfigured.
	artifactVerifyKeyB64, nightlyVerifyKeyB64 = stableB64, stableB64
	if !KeyConfigured() || KeyOrigin() != "release" {
		t.Fatalf("stable key should be configured, origin=%q", KeyOrigin())
	}
	if NightlyKeyConfigured() || NightlyKeyOrigin() != "misconfigured" || EmbeddedKeyForChannel(ChannelNightly) != nil {
		t.Fatalf("colliding nightly key must fail closed, origin=%q", NightlyKeyOrigin())
	}

	// Distinct stable and nightly keys.
	nightlyVerifyKeyB64 = nightlyB64
	if !NightlyKeyConfigured() || NightlyKeyOrigin() != "nightly" {
		t.Fatalf("distinct nightly key origin = %q, want nightly", NightlyKeyOrigin())
	}
	if KeyFingerprint() != Fingerprint(stablePub) || NightlyKeyFingerprint() != Fingerprint(nightlyPub) {
		t.Fatal("fingerprints did not match embedded keys")
	}
	for _, ch := range []string{"", "  ", ChannelStable, ChannelSecurity, ChannelLTS} {
		if got := EmbeddedKeyForChannel(ch); !got.Equal(stablePub) {
			t.Fatalf("EmbeddedKeyForChannel(%q) did not return stable key", ch)
		}
	}
	if got := EmbeddedKeyForChannel(ChannelNightly); !got.Equal(nightlyPub) {
		t.Fatal("EmbeddedKeyForChannel(nightly) did not return nightly key")
	}
	if got := EmbeddedKeyForChannel("experimental"); got != nil {
		t.Fatalf("EmbeddedKeyForChannel(experimental) = %v, want nil", got)
	}
}

func TestTrustRefusalAndInstalledReleaseCompleteP17(t *testing.T) {
	t.Parallel()

	refusalCases := []struct {
		reason  string
		wantSub string
	}{
		{reason: ReasonSignatureMismatch, wantSub: "not signed by the OTA key"},
		{reason: ReasonIdentityMismatch, wantSub: "different releases or candidate manifests"},
		{reason: ReasonUnsupported, wantSub: "format this build does not read"},
		{reason: ReasonInvalidRecord, wantSub: "missing, malformed or repeats a key"},
	}

	for _, tc := range refusalCases {
		t.Run("refusal_"+tc.reason, func(t *testing.T) {
			t.Parallel()
			err := &TrustRefusal{Status: EvidenceMismatch, Reason: tc.reason}
			if !errors.Is(err, ErrTrustNotEstablished) {
				t.Fatalf("errors.Is(err, ErrTrustNotEstablished) = false")
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("Error() = %q, want substring %q", err.Error(), tc.wantSub)
			}
		})
	}

	commit := strings.Repeat("a", 40)
	relCases := []struct {
		name string
		rel  InstalledRelease
		want bool
	}{
		{
			name: "complete production",
			rel:  InstalledRelease{Edition: "business", Version: "1.0.3", SourceCommit: commit, CoreCommit: commit, Platform: "linux/amd64", Channel: "production"},
			want: true,
		},
		{
			name: "complete rehearsal",
			rel:  InstalledRelease{Edition: "community", Version: "1.0.3-rc1", SourceCommit: commit, CoreCommit: commit, Platform: "linux/arm64", Channel: "rehearsal"},
			want: true,
		},
		{
			name: "short commit rejected",
			rel:  InstalledRelease{Edition: "business", Version: "1.0.3", SourceCommit: "abc", CoreCommit: commit, Platform: "linux/amd64", Channel: "production"},
			want: false,
		},
		{
			name: "unknown channel rejected",
			rel:  InstalledRelease{Edition: "business", Version: "1.0.3", SourceCommit: commit, CoreCommit: commit, Platform: "linux/amd64", Channel: "nightly"},
			want: false,
		},
		{
			name: "missing platform rejected",
			rel:  InstalledRelease{Edition: "business", Version: "1.0.3", SourceCommit: commit, CoreCommit: commit, Platform: "", Channel: "production"},
			want: false,
		},
	}

	for _, tc := range relCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.rel.complete(); got != tc.want {
				t.Fatalf("complete() = %v, want %v", got, tc.want)
			}
		})
	}
}
