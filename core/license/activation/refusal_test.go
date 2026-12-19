// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package activation

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func credSHA256Hex(cred string) string {
	sum := sha256.Sum256([]byte(cred))
	return hex.EncodeToString(sum[:])
}

func signTestRefusal(t *testing.T, priv ed25519.PrivateKey, instID, reason, fp, cred string, now time.Time) string {
	t.Helper()
	return signTestRefusalClaims(t, priv, RefusalTokenClaims{
		Version:     2,
		Type:        RefusalTokenType,
		Subject:     instID,
		Reason:      reason,
		Fingerprint: fp,
		Credential:  credSHA256Hex(cred),
		IssuedAt:    now.Unix(),
		ExpiresAt:   now.Add(RefusalTokenTTL).Unix(),
	})
}

func signTestRefusalClaims(t *testing.T, priv ed25519.PrivateKey, claims RefusalTokenClaims) string {
	t.Helper()
	raw, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	sig := ed25519.Sign(priv, raw)
	return RefusalTokenPrefix + base64.RawURLEncoding.EncodeToString(raw) + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestVerifyRefusalTokenAndCrossLanguageVector(t *testing.T) {
	// Cross-language conformance vector produced by commercial/license-worker
	// signRefreshRefusal() with the golden keypair from core/license/testdata/wireformat_vectors.json.
	const (
		goldenPubB64 = "m/2DfcsWpFDzMIPTJIIKwMIe4tK27vmUZenaqBuERgc="
		goldenInstID = "inst_0123456789abcdef01234567"
		goldenProof  = "orf2.eyJ2IjoyLCJ0eXAiOiJyZWZyZXNoX3JlZnVzYWwiLCJzdWIiOiJpbnN0XzAxMjM0NTY3ODlhYmNkZWYwMTIzNDU2NyIsInJlYXNvbiI6ImxpY2Vuc2VfaW5hY3RpdmUiLCJmcCI6ImFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWEiLCJjcmVkIjoiOGIxOTRkZWEzYWY1YThkNTlkYTI0MmQxMWFjNWI1ZGE1NTc1MGZlNTliZGJkZjUyZWFiM2ZkNjQ2YTJjNjJjZiIsImlhdCI6MTc5NjY0NDgwMCwiZXhwIjoxNzk2NjQ1MTAwfQ.AyAIIPYDUX5-ZFbLzSGj4zxwVWvGA7fc4m7_EMoOAh7SQZrxBdd9TIyQbqI1W16Y4sEEhHcagPba_4zU5Np8DA"
	)
	goldenFP := strings.Repeat("a", 64)
	goldenCred := "ort_" + strings.Repeat("1", 64)
	goldenPubBytes, err := base64.StdEncoding.DecodeString(goldenPubB64)
	if err != nil {
		t.Fatal(err)
	}
	goldenPub := ed25519.PublicKey(goldenPubBytes)
	goldenNow := time.Unix(1796644800, 0).UTC()
	if err := VerifyRefusalToken(goldenProof, []ed25519.PublicKey{goldenPub}, goldenInstID, "license_inactive", goldenFP, goldenCred, goldenNow.Add(time.Minute)); err != nil {
		t.Fatalf("cross-language golden refusal proof failed verification: %v", err)
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	instID := "inst_0123456789abcdef01234567"
	otherInstID := "inst_fedcba9876543210fedcba98"
	fp := strings.Repeat("f", 64)
	otherFP := strings.Repeat("e", 64)
	cred := "ort_" + strings.Repeat("d", 64)
	wrongCred := "ort_" + strings.Repeat("9", 64)
	proof := signTestRefusal(t, priv, instID, "license_inactive", fp, cred, now)

	if err := VerifyRefusalToken(proof, []ed25519.PublicKey{pub}, instID, "license_inactive", fp, cred, now); err != nil {
		t.Fatalf("valid proof rejected: %v", err)
	}
	// Key rotation: accepted when matching key is in the slice.
	if err := VerifyRefusalToken(proof, []ed25519.PublicKey{otherPub, pub}, instID, "license_inactive", fp, cred, now); err != nil {
		t.Fatalf("rotated key proof rejected: %v", err)
	}
	// Clock skew tolerance: ±5m on both iat and exp.
	if err := VerifyRefusalToken(proof, []ed25519.PublicKey{pub}, instID, "license_inactive", fp, cred, now.Add(-4*time.Minute)); err != nil {
		t.Fatalf("proof within negative ClockSkew rejected: %v", err)
	}
	if err := VerifyRefusalToken(proof, []ed25519.PublicKey{pub}, instID, "license_inactive", fp, cred, now.Add(RefusalTokenTTL+4*time.Minute)); err != nil {
		t.Fatalf("proof within positive ClockSkew rejected: %v", err)
	}

	// Wrong key -> ErrRefusalTokenUntrusted.
	if err := VerifyRefusalToken(proof, []ed25519.PublicKey{otherPub}, instID, "license_inactive", fp, cred, now); !errors.Is(err, ErrRefusalTokenUntrusted) {
		t.Fatalf("wrong key = %v, want ErrRefusalTokenUntrusted", err)
	}
	// Empty keys -> ErrRefusalTokenUntrusted.
	if err := VerifyRefusalToken(proof, nil, instID, "license_inactive", fp, cred, now); !errors.Is(err, ErrRefusalTokenUntrusted) {
		t.Fatalf("empty keys = %v, want ErrRefusalTokenUntrusted", err)
	}
	// Cross-instance sub replay -> ErrRefusalTokenMismatch.
	if err := VerifyRefusalToken(proof, []ed25519.PublicKey{pub}, otherInstID, "license_inactive", fp, cred, now); !errors.Is(err, ErrRefusalTokenMismatch) {
		t.Fatalf("wrong sub = %v, want ErrRefusalTokenMismatch", err)
	}
	// Mismatched reason -> ErrRefusalTokenMismatch.
	if err := VerifyRefusalToken(proof, []ed25519.PublicKey{pub}, instID, "instance_deactivated", fp, cred, now); !errors.Is(err, ErrRefusalTokenMismatch) {
		t.Fatalf("wrong reason = %v, want ErrRefusalTokenMismatch", err)
	}
	// Signed refusal obtained with WRONG token fails verification for the real token -> ErrRefusalTokenMismatch.
	wrongTokenProof := signTestRefusal(t, priv, instID, "invalid_credential", fp, wrongCred, now)
	if err := VerifyRefusalToken(wrongTokenProof, []ed25519.PublicKey{pub}, instID, "invalid_credential", fp, cred, now); !errors.Is(err, ErrRefusalTokenMismatch) {
		t.Fatalf("wrong cred = %v, want ErrRefusalTokenMismatch", err)
	}
	// Signed refusal obtained with WRONG fingerprint fails verification for the real fingerprint -> ErrRefusalTokenMismatch.
	wrongFPProof := signTestRefusal(t, priv, instID, "fingerprint_mismatch", otherFP, cred, now)
	if err := VerifyRefusalToken(wrongFPProof, []ed25519.PublicKey{pub}, instID, "fingerprint_mismatch", fp, cred, now); !errors.Is(err, ErrRefusalTokenMismatch) {
		t.Fatalf("wrong fp = %v, want ErrRefusalTokenMismatch", err)
	}
	// Expired past exp + ClockSkew -> ErrRefusalTokenExpired.
	if err := VerifyRefusalToken(proof, []ed25519.PublicKey{pub}, instID, "license_inactive", fp, cred, now.Add(RefusalTokenTTL+ClockSkew)); !errors.Is(err, ErrRefusalTokenExpired) {
		t.Fatalf("expired proof = %v, want ErrRefusalTokenExpired", err)
	}
	// Before iat - ClockSkew -> ErrRefusalTokenExpired.
	if err := VerifyRefusalToken(proof, []ed25519.PublicKey{pub}, instID, "license_inactive", fp, cred, now.Add(-ClockSkew-time.Second)); !errors.Is(err, ErrRefusalTokenExpired) {
		t.Fatalf("not-yet-valid proof = %v, want ErrRefusalTokenExpired", err)
	}
	// Wrong typ -> ErrRefusalTokenMalformed (domain separation).
	badTyp := signTestRefusalClaims(t, priv, RefusalTokenClaims{
		Version:     2,
		Type:        "channel_token",
		Subject:     instID,
		Reason:      "license_inactive",
		Fingerprint: fp,
		Credential:  credSHA256Hex(cred),
		IssuedAt:    now.Unix(),
		ExpiresAt:   now.Add(RefusalTokenTTL).Unix(),
	})
	if err := VerifyRefusalToken(badTyp, []ed25519.PublicKey{pub}, instID, "license_inactive", fp, cred, now); !errors.Is(err, ErrRefusalTokenMalformed) {
		t.Fatalf("wrong typ = %v, want ErrRefusalTokenMalformed", err)
	}
	// Missing fp or cred claims -> ErrRefusalTokenMalformed.
	missingBinding := signTestRefusalClaims(t, priv, RefusalTokenClaims{
		Version:   2,
		Type:      RefusalTokenType,
		Subject:   instID,
		Reason:    "license_inactive",
		IssuedAt:  now.Unix(),
		ExpiresAt: now.Add(RefusalTokenTTL).Unix(),
	})
	if err := VerifyRefusalToken(missingBinding, []ed25519.PublicKey{pub}, instID, "license_inactive", fp, cred, now); !errors.Is(err, ErrRefusalTokenMalformed) {
		t.Fatalf("missing fp/cred = %v, want ErrRefusalTokenMalformed", err)
	}
	// Malformed prefix / empty / oversized.
	for _, bad := range []string{"", "och2.abc.def", "orf2.not-two-segments", "orf2." + strings.Repeat("a", 2100) + ".sig"} {
		if err := VerifyRefusalToken(bad, []ed25519.PublicKey{pub}, instID, "license_inactive", fp, cred, now); !errors.Is(err, ErrRefusalTokenMalformed) {
			t.Fatalf("VerifyRefusalToken(%q) = %v, want ErrRefusalTokenMalformed", bad, err)
		}
	}
}

func TestRefresherRejectsUnsignedAndTamperedRefusalProofs(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, otherPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	const (
		instID      = "inst_0123456789abcdef01234567"
		otherInstID = "inst_fedcba9876543210fedcba98"
	)
	fp := strings.Repeat("f", 64)
	otherFP := strings.Repeat("e", 64)
	realCred := "ort_" + strings.Repeat("d", 64)
	wrongCred := "ort_" + strings.Repeat("9", 64)

	validProof := signTestRefusal(t, priv, instID, "license_inactive", fp, realCred, now)
	parts := strings.SplitN(strings.TrimPrefix(validProof, RefusalTokenPrefix), ".", 2)
	tamperedProof := RefusalTokenPrefix + parts[0][:len(parts[0])-1] + "A." + parts[1]

	cases := []struct {
		name string
		body string
	}{
		{
			name: "missing refusal_proof (forged unsigned 403)",
			body: `{"error":"license_inactive","reason":"license_inactive","message":"forged"}`,
		},
		{
			name: "wrong signing key",
			body: `{"error":"license_inactive","reason":"license_inactive","message":"forged","refusal_proof":"` + signTestRefusal(t, otherPriv, instID, "license_inactive", fp, realCred, now) + `"}`,
		},
		{
			name: "tampered payload",
			body: `{"error":"license_inactive","reason":"license_inactive","message":"forged","refusal_proof":"` + tamperedProof + `"}`,
		},
		{
			name: "cross-instance sub replay",
			body: `{"error":"license_inactive","reason":"license_inactive","message":"replayed","refusal_proof":"` + signTestRefusal(t, priv, otherInstID, "license_inactive", fp, realCred, now) + `"}`,
		},
		{
			name: "mismatched reason",
			body: `{"error":"license_inactive","reason":"license_inactive","message":"mismatched","refusal_proof":"` + signTestRefusal(t, priv, instID, "instance_deactivated", fp, realCred, now) + `"}`,
		},
		{
			name: "wrong credential replay (bogus token refusal replayed against victim)",
			body: `{"error":"invalid_credential","reason":"invalid_credential","message":"replayed","refusal_proof":"` + signTestRefusal(t, priv, instID, "invalid_credential", fp, wrongCred, now) + `"}`,
		},
		{
			name: "wrong fingerprint replay (bogus fp refusal replayed against victim)",
			body: `{"error":"fingerprint_mismatch","reason":"fingerprint_mismatch","message":"replayed","refusal_proof":"` + signTestRefusal(t, priv, instID, "fingerprint_mismatch", otherFP, realCred, now) + `"}`,
		},
		{
			name: "expired proof",
			body: `{"error":"license_inactive","reason":"license_inactive","message":"expired","refusal_proof":"` + signTestRefusal(t, priv, instID, "license_inactive", fp, realCred, now.Add(-20*time.Minute)) + `"}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir, lic, tok := activatedServer(t, priv, now)
			client := serve(t, 403, "application/json", tc.body, nil)
			reloaded := false
			r := &Refresher{
				DataDir:     dir,
				Client:      func() (RefreshClient, error) { return client, nil },
				Fingerprint: func() (string, error) { return fp, nil },
				TrustedKeys: func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} },
				Now:         func() time.Time { return now },
				OnReload:    func(context.Context) { reloaded = true },
			}
			res, err := r.RefreshOnce(context.Background(), false, 1)
			if err == nil {
				t.Fatalf("expected error, got nil (res=%+v)", res)
			}
			if res.Outcome != RefreshOutcomeUnreachable || res.Reason != "refusal_signature_untrusted" || res.NextWait != BackoffSchedule[1] {
				t.Fatalf("res = %+v, want unreachable/refusal_signature_untrusted with backoff %v", res, BackoffSchedule[1])
			}
			if reloaded {
				t.Fatal("OnReload must not run when refusal proof fails verification")
			}
			gotLic, licErr := os.ReadFile(filepath.Join(dir, LicenseFile))
			gotTok, tokErr := os.ReadFile(filepath.Join(dir, ChannelCredentialFile))
			if licErr != nil || strings.TrimSpace(string(gotLic)) != lic {
				t.Fatalf("license.key was disturbed: err=%v", licErr)
			}
			if tokErr != nil || strings.TrimSpace(string(gotTok)) != tok {
				t.Fatalf("channel-credential.tok was disturbed: err=%v", tokErr)
			}
			st, ok, stErr := ReadRefreshState(dir)
			if stErr != nil || !ok || st.State != StateActive || st.LastError != "refusal_signature_untrusted" {
				t.Fatalf("state = %+v (ok=%v err=%v), want active with last_error=refusal_signature_untrusted", st, ok, stErr)
			}
		})
	}
}

func TestConfirmRequiresSignedProofForSupersededInvalidCredential(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	const instID = "inst_0123456789abcdef01234567"
	fp := strings.Repeat("f", 64)
	realCred := "ort_" + strings.Repeat("d", 64)

	t.Run("unsigned invalid_credential is rejected as untrusted", func(t *testing.T) {
		dir, _, _ := activatedServer(t, priv, now)
		r := &Refresher{
			DataDir: dir,
			Client: func() (RefreshClient, error) {
				return fakeRefreshClient{fn: func(context.Context, RefreshRequest) (Refreshed, error) {
					return Refreshed{}, &Refused{Reason: "invalid_credential", Message: "forged"}
				}}, nil
			},
			Fingerprint: func() (string, error) { return fp, nil },
			TrustedKeys: func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} },
			Now:         func() time.Time { return now },
		}
		res, err := r.Confirm(context.Background(), true)
		if err == nil || res.Outcome != RefreshOutcomeUnreachable || res.Reason != "refusal_signature_untrusted" {
			t.Fatalf("Confirm(unsigned) = %+v, %v; want unreachable/refusal_signature_untrusted", res, err)
		}
	})

	t.Run("signed invalid_credential returns RefreshOutcomeNotAccepted", func(t *testing.T) {
		dir, _, _ := activatedServer(t, priv, now)
		proof := signTestRefusal(t, priv, instID, "invalid_credential", fp, realCred, now)
		r := &Refresher{
			DataDir: dir,
			Client: func() (RefreshClient, error) {
				return fakeRefreshClient{fn: func(context.Context, RefreshRequest) (Refreshed, error) {
					return Refreshed{}, &Refused{Reason: "invalid_credential", Message: "retired", Proof: proof}
				}}, nil
			},
			Fingerprint: func() (string, error) { return fp, nil },
			TrustedKeys: func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} },
			Now:         func() time.Time { return now },
		}
		res, err := r.Confirm(context.Background(), true)
		if err == nil || res.Outcome != RefreshOutcomeNotAccepted || res.Reason != "invalid_credential" {
			t.Fatalf("Confirm(signed) = %+v, %v; want not_accepted/invalid_credential", res, err)
		}
	})
}
