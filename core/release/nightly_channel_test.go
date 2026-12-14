// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package release

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestValidChannelAcceptsNightlyAndRejectsUnknown(t *testing.T) {
	for _, valid := range []string{ChannelNightly, ChannelStable, ChannelSecurity, ChannelLTS} {
		if !ValidChannel(valid) {
			t.Errorf("ValidChannel(%q) = false, want true", valid)
		}
	}
	for _, invalid := range []string{
		"",
		" ",
		"canary",
		"beta",
		"edge",
		"alpha",
		"NIGHTLY",
		"nightly ",
		" nightly",
		"nightly/1",
		"../nightly",
		"stable-nightly",
	} {
		if ValidChannel(invalid) {
			t.Errorf("ValidChannel(%q) = true, want false", invalid)
		}
	}
}

func TestParseNightlyVersionAndOrdering(t *testing.T) {
	order := []string{
		"1.0.0",
		"1.0.1-nightly.20261206.1",
		"1.0.1-nightly.20261207.1",
		"1.0.1-nightly.20261207.2",
		"1.0.1-nightly.20261207.10",
		"1.0.1-nightly.20261208.1",
		"1.0.1",
		"1.0.2-nightly.20261209.1",
		"1.0.2",
	}
	vs := make([]Version, len(order))
	for i, s := range order {
		v, err := ParseBuildVersion(s)
		if err != nil {
			t.Fatalf("ParseBuildVersion(%q): %v", s, err)
		}
		if strings.Contains(s, "-nightly.") {
			nv, nerr := ParseNightlyVersion(s)
			if nerr != nil {
				t.Fatalf("ParseNightlyVersion(%q): %v", s, nerr)
			}
			if Compare(v, nv) != 0 || nv.Raw != s {
				t.Fatalf("ParseNightlyVersion(%q) mismatch: got %+v vs %+v", s, nv, v)
			}
			// Bare release grammar must continue to reject nightly prereleases.
			if _, perr := ParseVersion(s); perr == nil {
				t.Errorf("ParseVersion(%q) accepted a nightly prerelease", s)
			}
		}
		vs[i] = v
	}
	for i := range vs {
		for j := range vs {
			if got, want := Compare(vs[i], vs[j]), cmpInt(i, j); got != want {
				t.Errorf("Compare(%q, %q) = %d, want %d", order[i], order[j], got, want)
			}
		}
	}

	invalid := []string{
		"",
		"dev",
		"1.0.1",
		"v1.0.1-nightly.20261207.1",
		"0.10-nightly.20261207.1",
		"0.10.0-nightly.20261207.1",
		"1.0-nightly.20261207.1",
		"1.0.1-nightly.20261207.0",
		"1.0.1-nightly.20261207.01",
		"1.0.1-nightly.20261207.",
		"1.0.1-nightly.20261207",
		"1.0.1-nightly.2026120.1",
		"1.0.1-nightly.20261301.1",
		"1.0.1-nightly.20260230.1",
		"1.0.1-nightly.20261207.1.2",
		"1.0.1-nightly.20261207.x",
		"1.0.1-nightly.20261207.1234567890",
		"1.0.1-NIGHTLY.20261207.1",
		"26.10.1-nightly.20261207.1",
		"1.0.1-nightly.20261207.1 ",
	}
	for _, s := range invalid {
		if v, err := ParseNightlyVersion(s); err == nil {
			t.Errorf("ParseNightlyVersion(%q) = %+v, want error", s, v)
		}
	}
}

func TestNightlyManifestValidationAndStableIsolation(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	nightly := goodManifest()
	nightly.Channel = ChannelNightly
	nightly.Version = "1.0.1-nightly.20261207.2"
	nightly.MinVersion = "1.0.0"
	nightly.Security = false
	nightly.Advisories = nil
	nightly.Artifacts = []Artifact{
		{OS: "linux", Arch: "amd64", Filename: "olivares_1.0.1-nightly.20261207.2_linux_amd64.tar.gz", SHA256: strings.Repeat("a", 64), Size: 1000},
	}

	mb, sig := signManifestBytes(t, nightly, priv)
	verified, err := VerifyManifest(mb, sig, pub)
	if err != nil {
		t.Fatalf("VerifyManifest(nightly): %v", err)
	}
	if verified.Channel != ChannelNightly || verified.Version != "1.0.1-nightly.20261207.2" {
		t.Fatalf("verified nightly manifest = %+v", verified)
	}

	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	plan, err := verified.PlanUpgrade("1.0.0", "linux", "amd64", "node-1", now)
	if err != nil {
		t.Fatalf("PlanUpgrade(1.0.0 -> nightly): %v", err)
	}
	if !plan.CurrentKnown || plan.Direction != 1 || plan.IsRollback() || plan.MinTooOld || !plan.HasArtifact {
		t.Fatalf("unexpected upgrade plan from 1.0.0: %+v", plan)
	}

	plan2, err := verified.PlanUpgrade("1.0.1-nightly.20261207.1", "linux", "amd64", "node-1", now)
	if err != nil {
		t.Fatalf("PlanUpgrade(nightly.1 -> nightly.2): %v", err)
	}
	if plan2.Direction != 1 {
		t.Fatalf("nightly.1 -> nightly.2 Direction = %d, want +1", plan2.Direction)
	}

	rollbackPlan, err := verified.PlanUpgrade("1.0.1-nightly.20261207.3", "linux", "amd64", "node-1", now)
	if err != nil {
		t.Fatalf("PlanUpgrade(nightly.3 -> nightly.2): %v", err)
	}
	if !rollbackPlan.IsRollback() {
		t.Fatalf("nightly.3 -> nightly.2 must be flagged as rollback: %+v", rollbackPlan)
	}

	// Stable, security, and lts manifests must strictly reject nightly prerelease versions.
	for _, ch := range []string{ChannelStable, ChannelSecurity, ChannelLTS} {
		bad := nightly
		bad.Channel = ch
		b, err := json.Marshal(bad)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ParseManifest(b); err == nil {
			t.Errorf("ParseManifest accepted nightly version on channel %q", ch)
		}
	}
}

func TestNightlyChannelURLAndDefaultRemainsStable(t *testing.T) {
	// Empty channel always resolves to stable, never nightly.
	def, err := ResolveChannel("https://github.com/olivaresai/olivares", "")
	if err != nil {
		t.Fatalf("ResolveChannel default: %v", err)
	}
	if def.Channel() != ChannelStable {
		t.Fatalf("default channel = %q, want %q", def.Channel(), ChannelStable)
	}
	if !strings.HasSuffix(def.ManifestURL(), "/stable-manifest.json") {
		t.Fatalf("default ManifestURL = %q, must target stable-manifest.json", def.ManifestURL())
	}
	if _, err := def.ArtifactURL("1.0.1-nightly.20261207.1", "olivares_1.0.1-nightly.20261207.1_linux_amd64.tar.gz"); err == nil {
		t.Fatal("stable channel layout must refuse a nightly prerelease version")
	}

	// Explicit nightly channel resolves to the rolling `nightly` prerelease feed tag
	// (/releases/download/nightly/nightly-manifest.json) and pins downloads to v<version>.
	nl, err := ResolveChannel("https://github.com/olivaresai/olivares", ChannelNightly)
	if err != nil {
		t.Fatalf("ResolveChannel nightly: %v", err)
	}
	if nl.Channel() != ChannelNightly {
		t.Fatalf("nightly Channel() = %q, want %q", nl.Channel(), ChannelNightly)
	}
	wantManifest := "https://github.com/olivaresai/olivares/releases/download/nightly/nightly-manifest.json"
	if got := nl.ManifestURL(); got != wantManifest {
		t.Fatalf("nightly ManifestURL = %q, want %q", got, wantManifest)
	}
	if got := nl.SignatureURL(); got != wantManifest+".sig" {
		t.Fatalf("nightly SignatureURL = %q, want %q", got, wantManifest+".sig")
	}
	if !strings.Contains(nl.Describe(), "rolling release nightly") {
		t.Fatalf("nightly Describe() = %q, want rolling release nightly", nl.Describe())
	}
	artURL, err := nl.ArtifactURL("1.0.1-nightly.20261207.1", "olivares_1.0.1-nightly.20261207.1_linux_amd64.tar.gz")
	if err != nil {
		t.Fatalf("nightly ArtifactURL: %v", err)
	}
	want := "https://github.com/olivaresai/olivares/releases/download/v1.0.1-nightly.20261207.1/olivares_1.0.1-nightly.20261207.1_linux_amd64.tar.gz"
	if artURL != want {
		t.Fatalf("nightly ArtifactURL = %q, want %q", artURL, want)
	}

	// Explicit pinned nightly release tag addresses that exact tag for both manifest and artifact.
	pinned, err := ResolveChannel("https://github.com/olivaresai/olivares/releases/tag/v1.0.1-nightly.20261207.1", ChannelNightly)
	if err != nil {
		t.Fatalf("ResolveChannel pinned nightly: %v", err)
	}
	wantPinnedManifest := "https://github.com/olivaresai/olivares/releases/download/v1.0.1-nightly.20261207.1/nightly-manifest.json"
	if got := pinned.ManifestURL(); got != wantPinnedManifest {
		t.Fatalf("pinned nightly ManifestURL = %q, want %q", got, wantPinnedManifest)
	}

	// Non-GitHub mirror using explicit /releases/latest/download also routes nightly to /releases/download/nightly/.
	relMirror, err := ResolveChannel("https://mirror.example.test/olivares/releases/latest/download", ChannelNightly)
	if err != nil {
		t.Fatalf("ResolveChannel release mirror nightly: %v", err)
	}
	if got := relMirror.ManifestURL(); got != "https://mirror.example.test/olivares/releases/download/nightly/nightly-manifest.json" {
		t.Fatalf("release mirror nightly ManifestURL = %q", got)
	}

	// TagForVersion centralizes the v-prefix for nightly vs bare version for stable.
	if got, err := TagForVersion("1.0.1-nightly.20261207.1"); err != nil || got != "v1.0.1-nightly.20261207.1" {
		t.Fatalf("TagForVersion(nightly) = %q, %v", got, err)
	}
	if got, err := TagForVersion("1.0.1"); err != nil || got != "1.0.1" {
		t.Fatalf("TagForVersion(stable) = %q, %v", got, err)
	}

	// Static mirror layout also routes nightly cleanly under /nightly/.
	mirror, err := ResolveChannel("https://updates.example.test/olivares", ChannelNightly)
	if err != nil {
		t.Fatalf("ResolveChannel mirror nightly: %v", err)
	}
	if got := mirror.ManifestURL(); got != "https://updates.example.test/olivares/nightly/manifest.json" {
		t.Fatalf("mirror nightly ManifestURL = %q", got)
	}
	mirrorArt, err := mirror.ArtifactURL("1.0.1-nightly.20261207.1", "olivares_1.0.1-nightly.20261207.1_linux_amd64.tar.gz")
	if err != nil {
		t.Fatalf("mirror nightly ArtifactURL: %v", err)
	}
	if mirrorArt != "https://updates.example.test/olivares/nightly/olivares_1.0.1-nightly.20261207.1_linux_amd64.tar.gz" {
		t.Fatalf("mirror nightly ArtifactURL = %q", mirrorArt)
	}
}

func TestNightlyKeyDomainSeparation(t *testing.T) {
	stablePub, stablePriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("stable keygen: %v", err)
	}
	nightlyPub, nightlyPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("nightly keygen: %v", err)
	}

	setEmbedded := func(stableVal, nightlyVal string) {
		pStable, pNightly := &artifactVerifyKeyB64, &nightlyVerifyKeyB64
		*pStable = stableVal
		*pNightly = nightlyVal
	}
	savedStable, savedNightly := string(artifactVerifyKeyB64), string(nightlyVerifyKeyB64)
	t.Cleanup(func() {
		setEmbedded(savedStable, savedNightly)
	})

	stableEncoded := base64.StdEncoding.EncodeToString(stablePub)
	nightlyEncoded := base64.StdEncoding.EncodeToString(nightlyPub)
	setEmbedded(stableEncoded, nightlyEncoded)

	if !NightlyKeyConfigured() || NightlyKeyOrigin() != "nightly" || NightlyKeyFingerprint() != Fingerprint(nightlyPub) {
		t.Fatalf("nightly key state unexpected: configured=%v origin=%q fp=%q",
			NightlyKeyConfigured(), NightlyKeyOrigin(), NightlyKeyFingerprint())
	}

	// Stable, security, lts (and default "") MUST strictly resolve to EmbeddedKey(), never nightly.
	for _, ch := range []string{"", ChannelStable, ChannelSecurity, ChannelLTS} {
		got := EmbeddedKeyForChannel(ch)
		if !got.Equal(stablePub) {
			t.Fatalf("EmbeddedKeyForChannel(%q) did not return stable key", ch)
		}
		m := goodManifest()
		if ch != "" {
			m.Channel = ch
		}
		if m.Channel == ChannelSecurity {
			m.Security = true
			m.Advisories = []string{"CVE-2026-0001"}
		}
		// A signature minted with the nightly private key MUST NEVER be accepted on stable/security/lts.
		mb, nightlySig := signManifestBytes(t, m, nightlyPriv)
		if _, err := VerifyManifest(mb, nightlySig, got); !errors.Is(err, ErrBadSignature) {
			t.Fatalf("channel %q accepted or misclassified nightly-signed manifest: err=%v, want ErrBadSignature", ch, err)
		}
		// A signature minted with the stable private key verifies normally.
		mb, stableSig := signManifestBytes(t, m, stablePriv)
		if _, err := VerifyManifest(mb, stableSig, got); err != nil {
			t.Fatalf("channel %q rejected stable-signed manifest: %v", ch, err)
		}
	}

	// ChannelNightly MUST strictly resolve to EmbeddedNightlyKey(), rejecting stable-signed manifests.
	nk := EmbeddedKeyForChannel(ChannelNightly)
	if !nk.Equal(nightlyPub) {
		t.Fatalf("EmbeddedKeyForChannel(nightly) did not return nightly key")
	}
	nm := goodManifest()
	nm.Channel = ChannelNightly
	nm.Version = "1.0.1-nightly.20261207.1"
	nm.Security = false
	nm.Advisories = nil
	nm.Artifacts = []Artifact{
		{OS: "linux", Arch: "amd64", Filename: "olivares_1.0.1-nightly.20261207.1_linux_amd64.tar.gz", SHA256: strings.Repeat("a", 64), Size: 1000},
	}
	nmb, nsig := signManifestBytes(t, nm, nightlyPriv)
	if _, err := VerifyManifest(nmb, nsig, nk); err != nil {
		t.Fatalf("nightly channel rejected nightly-signed manifest: %v", err)
	}
	nmb, ssig := signManifestBytes(t, nm, stablePriv)
	if _, err := VerifyManifest(nmb, ssig, nk); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("nightly channel accepted stable-signed manifest: err=%v, want ErrBadSignature", err)
	}

	// Unknown channel fails closed.
	if EmbeddedKeyForChannel("canary") != nil {
		t.Fatal("EmbeddedKeyForChannel(canary) must return nil")
	}

	// Absent nightly key fails closed with ErrNoKey.
	setEmbedded(stableEncoded, "")
	if EmbeddedNightlyKey() != nil || NightlyKeyOrigin() != "none" {
		t.Fatalf("absent nightly key must fail closed: key=%v origin=%q", EmbeddedNightlyKey(), NightlyKeyOrigin())
	}
	if _, err := VerifyManifest(nmb, nsig, EmbeddedKeyForChannel(ChannelNightly)); !errors.Is(err, ErrNoKey) {
		t.Fatalf("missing nightly key err=%v, want ErrNoKey", err)
	}

	// Colliding nightly and stable keys fail closed on nightly (defense-in-depth domain separation).
	setEmbedded(stableEncoded, stableEncoded)
	if EmbeddedNightlyKey() != nil || NightlyKeyOrigin() != "misconfigured" {
		t.Fatalf("colliding nightly key must fail closed: key=%v origin=%q", EmbeddedNightlyKey(), NightlyKeyOrigin())
	}
}
