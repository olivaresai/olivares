// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package activation

// Reproducers from the review of the held renewal: a hold never writes back a rotated-away refresh
// token, and never installs a channel credential that has already ended.

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func reviewRefresher(t *testing.T, dir string, pub ed25519.PublicKey, priv ed25519.PrivateKey, now *time.Time, behind time.Duration, inst string) *Refresher {
	return &Refresher{
		DataDir: dir,
		Client: func() (RefreshClient, error) {
			return fakeRefreshClient{fn: func(context.Context, RefreshRequest) (Refreshed, error) {
				issued := now.Add(behind)
				return Refreshed{
					License:           signTestCred(t, priv, inst, issued, 72*time.Hour),
					RefreshAfter:      issued.Add(12 * time.Hour),
					PackageCredential: &PackageCredential{Username: "license", Password: signTestOch2(t, priv, inst, issued)},
				}, nil
			}}, nil
		},
		Fingerprint:  func() (string, error) { return strings.Repeat("f", 64), nil },
		TrustedKeys:  func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} },
		Now:          func() time.Time { return *now },
		OnTouchEvent: func(string) error { return nil },
	}
}

// A renewal held for its start, then `olivares activate` (same key, same fingerprint: the service
// keeps the instance and rotates the refresh token) writes the new token. The held renewal must not
// put the old, rotated-away token back.
func TestReviewHeldRenewalKeepsTheTokenAnActivationWrote(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	const inst = "inst_0123456789abcdef01234567"
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	dir, _, _ := activatedServer(t, priv, now.Add(-13*time.Hour))
	behind := 3 * time.Minute
	r := reviewRefresher(t, dir, pub, priv, &now, behind, inst)
	res, _ := r.RefreshOnce(context.Background(), false, 0)
	if res.Outcome != RefreshOutcomePending {
		t.Fatalf("want pending, got %+v", res)
	}
	// `olivares activate` during the hold: same instance, rotated token, LastRefresh now.
	st, _, _ := ReadRefreshState(dir)
	rotated := "ort_" + strings.Repeat("e", 64)
	st.RefreshToken = rotated
	st.LastRefresh = now
	st.RefreshAfter = now.Add(behind + 12*time.Hour)
	if err := WriteRefreshState(dir, st); err != nil {
		t.Fatal(err)
	}
	now = now.Add(res.NextWait)
	res, _ = r.RefreshOnce(context.Background(), false, 0)
	st, _, _ = ReadRefreshState(dir)
	t.Logf("second pass: %+v; stored refresh token suffix %q", res, st.RefreshToken[len(st.RefreshToken)-4:])
	if st.RefreshToken != rotated {
		t.Fatalf("the held renewal wrote back the rotated-away refresh token: the service will answer invalid_credential (final) at the next renewal")
	}
}

// A renewal held for its start whose install pass runs long after it (a suspended VM: the timer
// does not run during suspend, the wall clock does). The channel credential written must be valid
// at the moment it is written.
func TestReviewHeldRenewalNeverWritesAnExpiredChannelCredential(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	const inst = "inst_0123456789abcdef01234567"
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	dir, _, _ := activatedServer(t, priv, now.Add(-13*time.Hour))
	behind := 3 * time.Minute
	r := reviewRefresher(t, dir, pub, priv, &now, behind, inst)
	if res, _ := r.RefreshOnce(context.Background(), false, 0); res.Outcome != RefreshOutcomePending {
		t.Fatalf("want pending, got %+v", res)
	}
	now = now.Add(30 * time.Hour) // resumed after 30 h
	res, _ := r.RefreshOnce(context.Background(), false, 0)
	raw, _ := os.ReadFile(filepath.Join(dir, ChannelCredentialFile))
	_, err := VerifyChannelToken(strings.TrimSpace(string(raw)), []ed25519.PublicKey{pub}, now)
	t.Logf("pass after resume: %+v; channel credential on disk at now: %v", res, err)
	if err != nil {
		t.Fatalf("license installed with a channel credential that is not valid at this clock (%v): the switcher removes the channel", err)
	}
}
