// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package release

import (
	"net/url"
	"strings"
	"testing"
)

func TestIsUnstampedCoverage(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		want bool
	}{
		{"", true},
		{"   ", true},
		{"v", true},
		{"dev", true},
		{"vdev", true},
		{"  vdev  ", true},
		{"1.0.0", false},
		{"0.10", false},
		{"1.0.0-rc.1", false},
		{"dev1", false},
	}
	for _, tc := range cases {
		if got := IsUnstamped(tc.in); got != tc.want {
			t.Errorf("IsUnstamped(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestParseVersionAndBuildVersionCoverage(t *testing.T) {
	t.Parallel()
	v, err := ParseVersion("dev")
	if err != nil || v.Major != 0 || v.Minor != 0 || v.Patch != 0 || v.Raw != "dev" {
		t.Fatalf("ParseVersion(dev) = (%+v, %v), want zero version", v, err)
	}
	v, err = ParseVersion("0.10")
	if err != nil || v.Major != 0 || v.Minor != 10 || v.Patch != 0 {
		t.Fatalf("ParseVersion(0.10) = (%+v, %v)", v, err)
	}
	v, err = ParseVersion("1.2.3")
	if err != nil || v.Major != 1 || v.Minor != 2 || v.Patch != 3 {
		t.Fatalf("ParseVersion(1.2.3) = (%+v, %v)", v, err)
	}

	invalidVersions := []string{
		"1",
		"1.2",
		"01.2.3",
		"1.02.3",
		"1.2.03",
		"0.1.2",
		"25.0.0",
		"26.1.0",
		"1.2.a",
		"1..2",
		"1.2.3.4",
		"v1.2.3",
	}
	for _, s := range invalidVersions {
		if _, err := ParseVersion(s); err == nil {
			t.Errorf("ParseVersion(%q) succeeded, want error", s)
		}
	}

	rcLegacy, err := ParseBuildVersion("1.0-rc.2")
	if err != nil || rcLegacy.Major != 1 || rcLegacy.Minor != 0 || rcLegacy.Patch != 0 || len(rcLegacy.Pre) != 2 || rcLegacy.Pre[0] != "rc" || rcLegacy.Pre[1] != "2" {
		t.Fatalf("ParseBuildVersion(1.0-rc.2) = (%+v, %v)", rcLegacy, err)
	}
	rcSemver, err := ParseBuildVersion("1.0.3-rc.4")
	if err != nil || rcSemver.Major != 1 || rcSemver.Minor != 0 || rcSemver.Patch != 3 || rcSemver.Pre[1] != "4" {
		t.Fatalf("ParseBuildVersion(1.0.3-rc.4) = (%+v, %v)", rcSemver, err)
	}
	nightly, err := ParseBuildVersion("1.0.3-nightly.20261214.1")
	if err != nil || nightly.Major != 1 || nightly.Minor != 0 || nightly.Patch != 3 || len(nightly.Pre) != 3 || nightly.Pre[0] != "nightly" {
		t.Fatalf("ParseBuildVersion(nightly) = (%+v, %v)", nightly, err)
	}

	invalidBuilds := []string{
		"1.0.0-rc.0",
		"1.0.0-rc.01",
		"1.0.0-rc.",
		"1.0.0-rc.abc",
		"1.0.0-rc.1234567890",
		"0.10-rc.1",
		"dev-rc.1",
		"1.0.0-SNAPSHOT-abcdef1",
	}
	for _, s := range invalidBuilds {
		if _, err := ParseBuildVersion(s); err == nil {
			t.Errorf("ParseBuildVersion(%q) succeeded, want error", s)
		}
	}
}

func TestParseNightlyChannelAndSnapshotCoverage(t *testing.T) {
	t.Parallel()
	if _, err := ParseNightlyVersion("1.0.0"); err == nil {
		t.Error("ParseNightlyVersion(1.0.0) succeeded, want error")
	}
	if _, err := ParseNightlyVersion("0.10-nightly.20261214.1"); err == nil {
		t.Error("ParseNightlyVersion(0.10-nightly...) succeeded, want error")
	}
	if _, err := ParseNightlyVersion("1.0.0-nightly.20260230.1"); err == nil {
		t.Error("ParseNightlyVersion invalid calendar date succeeded, want error")
	}
	if _, err := ParseNightlyVersion("1.0.0-nightly.2026121.1"); err == nil {
		t.Error("ParseNightlyVersion short date succeeded, want error")
	}
	if _, err := ParseNightlyVersion("1.0.0-nightly.20261214.0"); err == nil {
		t.Error("ParseNightlyVersion seq 0 succeeded, want error")
	}
	if _, err := ParseNightlyVersion("1.0.0-nightly.20261214.01"); err == nil {
		t.Error("ParseNightlyVersion leading zero seq succeeded, want error")
	}

	if _, err := ParseChannelVersion("bogus", "1.0.0"); err == nil {
		t.Error("ParseChannelVersion bogus channel succeeded, want error")
	}
	if _, err := ParseChannelVersion(ChannelStable, "dev"); err == nil {
		t.Error("ParseChannelVersion unstamped succeeded, want error")
	}
	if _, err := ParseChannelVersion(ChannelStable, "1.0.3-nightly.20261214.1"); err == nil {
		t.Error("ParseChannelVersion nightly on stable succeeded, want error")
	}
	if got, err := ParseChannelVersion(ChannelNightly, "1.0.3-nightly.20261214.2"); err != nil || got.Raw != "1.0.3-nightly.20261214.2" {
		t.Fatalf("ParseChannelVersion(nightly) = (%+v, %v)", got, err)
	}
	if got, err := ParseChannelVersion(ChannelLTS, "1.0.3"); err != nil || got.Patch != 3 {
		t.Fatalf("ParseChannelVersion(lts) = (%+v, %v)", got, err)
	}

	if !IsSnapshot("1.0.3-SNAPSHOT-abcdef0") {
		t.Error("IsSnapshot valid 7-hex returned false")
	}
	if !IsSnapshot("1.0.3-SNAPSHOT-0123456789abcdef0123456789abcdef01234567") {
		t.Error("IsSnapshot valid 40-hex returned false")
	}
	for _, bad := range []string{
		"1.0.3",
		"1.0.3-SNAPSHOT-abcde",
		"1.0.3-SNAPSHOT-ABCDEF0",
		"1.0.3-SNAPSHOT-abcdefg",
		"0.10-SNAPSHOT-abcdef0",
		"dev-SNAPSHOT-abcdef0",
	} {
		if IsSnapshot(bad) {
			t.Errorf("IsSnapshot(%q) = true, want false", bad)
		}
	}
}

func TestCompareNewerAndPreFieldCoverage(t *testing.T) {
	t.Parallel()
	ordered := []string{
		"0.9",
		"0.10",
		"1.0.0-nightly.20261213.1",
		"1.0.0-nightly.20261214.1",
		"1.0.0-nightly.20261214.2",
		"1.0.0-nightly.20261214.10",
		"1.0.0-rc.1",
		"1.0.0-rc.2",
		"1.0.0-rc.10",
		"1.0.0",
		"1.0.1",
		"1.1.0",
		"2.0.0",
	}
	parsed := make([]Version, len(ordered))
	for i, raw := range ordered {
		v, err := ParseBuildVersion(raw)
		if err != nil {
			t.Fatalf("ParseBuildVersion(%q): %v", raw, err)
		}
		parsed[i] = v
	}
	for i := 0; i < len(parsed); i++ {
		if Compare(parsed[i], parsed[i]) != 0 {
			t.Errorf("Compare(%q, self) != 0", ordered[i])
		}
		if parsed[i].Newer(parsed[i]) {
			t.Errorf("%q.Newer(self) = true, want false", ordered[i])
		}
		for j := i + 1; j < len(parsed); j++ {
			if Compare(parsed[i], parsed[j]) >= 0 {
				t.Errorf("Compare(%q, %q) >= 0, want < 0", ordered[i], ordered[j])
			}
			if Compare(parsed[j], parsed[i]) <= 0 {
				t.Errorf("Compare(%q, %q) <= 0, want > 0", ordered[j], ordered[i])
			}
			if !parsed[i].Newer(parsed[j]) {
				t.Errorf("%q.Newer(%q) = false, want true", ordered[i], ordered[j])
			}
			if parsed[j].Newer(parsed[i]) {
				t.Errorf("%q.Newer(%q) = true, want false", ordered[j], ordered[i])
			}
		}
	}

	// Direct prerelease prefix length and numeric-vs-alpha ordering.
	shortPre := Version{Major: 1, Pre: []string{"rc"}}
	longPre := Version{Major: 1, Pre: []string{"rc", "1"}}
	if Compare(shortPre, longPre) >= 0 {
		t.Errorf("shorter prerelease prefix should order lower")
	}
	if cmpPreField("2", "alpha") >= 0 {
		t.Error("numeric prerelease field should order below alphanumeric")
	}
	if cmpPreField("alpha", "2") <= 0 {
		t.Error("alphanumeric prerelease field should order above numeric")
	}
	if cmpPreField("alpha", "beta") >= 0 || cmpPreField("beta", "alpha") <= 0 || cmpPreField("alpha", "alpha") != 0 {
		t.Error("lexical prerelease field comparison mismatch")
	}
}

func TestTagForVersionAndChannelLayoutCoverage(t *testing.T) {
	t.Parallel()
	if tag, err := TagForVersion("1.0.3"); err != nil || tag != "1.0.3" {
		t.Fatalf("TagForVersion(1.0.3) = (%q, %v)", tag, err)
	}
	if tag, err := TagForVersion("1.0.3-nightly.20261214.1"); err != nil || tag != "v1.0.3-nightly.20261214.1" {
		t.Fatalf("TagForVersion(nightly) = (%q, %v)", tag, err)
	}
	for _, bad := range []string{"dev", "", "1.0.3-rc.1", "1.0.3-nightly.bad.1"} {
		if _, err := TagForVersion(bad); err == nil {
			t.Errorf("TagForVersion(%q) succeeded, want error", bad)
		}
	}

	// GitHub repository shorthand -> release assets layout.
	gh, err := ResolveChannel("https://github.com/acme/releases/", "")
	if err != nil {
		t.Fatalf("ResolveChannel github repo: %v", err)
	}
	if !gh.ReleaseAssets() || gh.Channel() != ChannelStable || gh.Tag() != "" {
		t.Fatalf("unexpected github layout: %+v", gh)
	}
	if want := "https://github.com/acme/releases/releases/latest/download/stable-manifest.json"; gh.ManifestURL() != want {
		t.Errorf("ManifestURL = %q, want %q", gh.ManifestURL(), want)
	}
	if want := gh.ManifestURL() + ".sig"; gh.SignatureURL() != want {
		t.Errorf("SignatureURL = %q, want %q", gh.SignatureURL(), want)
	}
	if got, err := gh.ArtifactURL("1.0.3", "olivares_1.0.3_linux_amd64.tar.gz"); err != nil || got != "https://github.com/acme/releases/releases/download/1.0.3/olivares_1.0.3_linux_amd64.tar.gz" {
		t.Errorf("ArtifactURL = (%q, %v)", got, err)
	}
	if !strings.Contains(gh.Describe(), "latest release") {
		t.Errorf("Describe = %q, want latest release", gh.Describe())
	}

	// GitHub nightly rolling feed tag.
	ghNightly, err := ResolveChannel("https://www.github.com./acme/app/releases", ChannelNightly)
	if err != nil {
		t.Fatalf("ResolveChannel github nightly: %v", err)
	}
	if want := "https://www.github.com./acme/app/releases/download/nightly/nightly-manifest.json"; ghNightly.ManifestURL() != want {
		t.Errorf("nightly ManifestURL = %q, want %q", ghNightly.ManifestURL(), want)
	}
	if got, err := ghNightly.ArtifactURL("1.0.3-nightly.20261214.1", "app.tar.gz"); err != nil || got != "https://www.github.com./acme/app/releases/download/v1.0.3-nightly.20261214.1/app.tar.gz" {
		t.Errorf("nightly ArtifactURL = (%q, %v)", got, err)
	}
	if !strings.Contains(ghNightly.Describe(), "rolling release nightly") {
		t.Errorf("nightly Describe = %q", ghNightly.Describe())
	}

	// Pinned release tag with percent-encoded slash on foreign mirror.
	pinned, err := ResolveChannel("https://mirror.example.com/pkg/releases/tag/a%2Fb", ChannelSecurity)
	if err != nil {
		t.Fatalf("ResolveChannel mirror pinned: %v", err)
	}
	if !pinned.ReleaseAssets() || pinned.Tag() != "a/b" {
		t.Fatalf("pinned layout = %+v", pinned)
	}
	if got, err := pinned.ArtifactURL("1.0.3", "bin.tar.gz"); err != nil || got != "https://mirror.example.com/pkg/releases/download/a%2Fb/bin.tar.gz" {
		t.Errorf("pinned ArtifactURL = (%q, %v)", got, err)
	}
	if !strings.Contains(pinned.Describe(), "release a/b") {
		t.Errorf("pinned Describe = %q", pinned.Describe())
	}

	// Directory layout on non-github host (including trailing /releases).
	dir, err := ResolveChannel("https://mirror.example.com/releases", ChannelLTS)
	if err != nil {
		t.Fatalf("ResolveChannel directory: %v", err)
	}
	if dir.ReleaseAssets() || dir.ManifestURL() != "https://mirror.example.com/releases/lts/manifest.json" {
		t.Fatalf("unexpected directory layout: %+v", dir)
	}
	if got, err := dir.ArtifactURL("1.0.3", "app.tar.gz"); err != nil || got != "https://mirror.example.com/releases/lts/app.tar.gz" {
		t.Errorf("directory ArtifactURL = (%q, %v)", got, err)
	}
	if !strings.Contains(dir.Describe(), "https://mirror.example.com/releases") {
		t.Errorf("directory Describe = %q", dir.Describe())
	}

	// ArtifactURL validation errors.
	for _, badName := range []string{"", ".", "..", "a/b", `a\b`} {
		if _, err := dir.ArtifactURL("1.0.3", badName); err == nil {
			t.Errorf("ArtifactURL(%q) succeeded, want error", badName)
		}
	}
	if _, err := dir.ArtifactURL("dev", "app.tar.gz"); err == nil {
		t.Error("ArtifactURL unstamped without pinned tag succeeded, want error")
	}

	// ResolveChannel refusal cases.
	for _, tc := range []struct {
		endpoint, ch string
	}{
		{"https://example.com", "invalid"},
		{"", ChannelStable},
		{"not-a-url", ChannelStable},
		{"https://example.com/base?x=1", ChannelStable},
		{"https://example.com/base#", ChannelStable},
		{"https://github.com/only-owner", ChannelStable},
		{"https://github.com/owner/repo/tree/main", ChannelStable},
	} {
		if _, err := ResolveChannel(tc.endpoint, tc.ch); err == nil {
			t.Errorf("ResolveChannel(%q, %q) succeeded, want error", tc.endpoint, tc.ch)
		}
	}

	// Low-level URL helpers.
	if !isGitHubHost("GITHUB.COM:443") || !isGitHubHost("www.github.com.") || isGitHubHost("example.com") || isGitHubHost("[::1]:443") {
		t.Error("isGitHubHost classification mismatch")
	}
	u, _ := url.Parse("https://example.com/a/b")
	if start, ok := endpointPathStart("https://example.com/a/b", u); !ok || start != len("https://example.com") {
		t.Errorf("endpointPathStart = (%d, %v)", start, ok)
	}
	if _, ok := endpointPathStart("no-scheme", u); ok {
		t.Error("endpointPathStart without scheme should fail")
	}
	if _, err := splitRawPath("/bad%ZZescape"); err == nil {
		t.Error("splitRawPath invalid escape succeeded, want error")
	}
}
