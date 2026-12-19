// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package activation

import (
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"testing"
	"time"
)

func TestRefreshIntervalJitterBounds(t *testing.T) {
	const base = 12 * time.Hour
	const lo = 10*time.Hour + 48*time.Minute
	const hi = 13*time.Hour + 12*time.Minute

	minSample := hi + time.Hour
	maxSample := time.Duration(0)
	for i := 0; i < 1000; i++ {
		got := defaultRefreshIntervalJitter(base)
		if got < lo || got > hi {
			t.Fatalf("sample %d: got %v, want in [%v, %v]", i, got, lo, hi)
		}
		if got < minSample {
			minSample = got
		}
		if got > maxSample {
			maxSample = got
		}
	}
	if minSample >= base || maxSample <= base {
		t.Fatalf("expected spread across %v, got min=%v max=%v", base, minSample, maxSample)
	}
}

func TestRefreshIntervalJitterEdgeDurations(t *testing.T) {
	for _, d := range []time.Duration{-time.Hour, -1, 0, 1, 4} {
		if got := defaultRefreshIntervalJitter(d); got != d {
			t.Fatalf("defaultRefreshIntervalJitter(%v) = %v, want %v", d, got, d)
		}
	}
	for _, d := range []time.Duration{time.Second, time.Minute} {
		span := d / 5
		lo, hi := d-span/2, d-span/2+span
		for i := 0; i < 50; i++ {
			got := defaultRefreshIntervalJitter(d)
			if got < lo || got > hi {
				t.Fatalf("defaultRefreshIntervalJitter(%v) = %v, want in [%v, %v]", d, got, lo, hi)
			}
		}
	}
}

func TestAccept_AppliesRefreshJitterWithinNoLaterThan(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keys := []ed25519.PublicKey{pub}
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	const instID = "inst_0123456789abcdef01234567"
	rt := "ort_" + strings.Repeat("a", 64)
	lic := signTestCred(t, priv, instID, now, 72*time.Hour)
	tok := signTestOch2(t, priv, instID, now)

	lo := now.Add(10*time.Hour + 48*time.Minute)
	hi := now.Add(13*time.Hour + 12*time.Minute)

	dir := t.TempDir()
	acc, err := Accept(dir, keys, Answer{
		InstanceID:        instID,
		RefreshToken:      rt,
		License:           lic,
		ChannelCredential: tok,
		RefreshAfter:      now.Add(12 * time.Hour),
		Edition:           "business",
	}, nil, "", now)
	if err != nil || acc.Outcome != AcceptInstalled {
		t.Fatalf("Accept failed: acc=%+v err=%v", acc, err)
	}
	st, ok, err := ReadRefreshState(dir)
	if err != nil || !ok {
		t.Fatalf("ReadRefreshState: ok=%v err=%v", ok, err)
	}
	if st.RefreshAfter.Before(lo) || st.RefreshAfter.After(hi) {
		t.Fatalf("RefreshAfter = %s, want in [%s, %s]", st.RefreshAfter, lo, hi)
	}

	// Confirm() path: NoLaterThan caps even a +10% jitter roll.
	origJitter := refreshIntervalJitter
	t.Cleanup(func() { refreshIntervalJitter = origJitter })
	refreshIntervalJitter = func(d time.Duration) time.Duration { return d + d/10 }

	noLater := now.Add(11 * time.Hour)
	acc2, err := Accept(dir, keys, Answer{
		InstanceID:        instID,
		License:           lic,
		ChannelCredential: tok,
		RefreshAfter:      now.Add(12 * time.Hour),
		NoLaterThan:       noLater,
	}, st, "", now)
	if err != nil || (acc2.Outcome != AcceptInstalled && acc2.Outcome != AcceptKept) {
		t.Fatalf("Accept(NoLaterThan) failed: acc=%+v err=%v", acc2, err)
	}
	st2, ok, err := ReadRefreshState(dir)
	if err != nil || !ok {
		t.Fatalf("ReadRefreshState: ok=%v err=%v", ok, err)
	}
	if st2.RefreshAfter.After(noLater) {
		t.Fatalf("RefreshAfter = %s exceeded NoLaterThan %s", st2.RefreshAfter, noLater)
	}
}
