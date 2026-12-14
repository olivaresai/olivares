// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package release

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Release versions from 1.0.0 onward are bare MAJOR.MINOR.PATCH (MAJOR 1..24, no
// leading zeroes); historical 0.x releases remain valid as bare 0.MINOR (0.1..0.10).
// Retired 26+ CalVer tags, prefixes and suffixes are not release identities.
// Unstamped builds remain unknown on the upgrade path: callers must establish
// IsUnstamped before ordering or evaluating a minimum version.

// Version is a parsed semantic version. Zero value is the lowest possible version.
type Version struct {
	Major, Minor, Patch int
	// Pre is the dot-separated prerelease identifier set ("rc.1" -> ["rc","1"]);
	// empty means a normal (higher-precedence) release.
	Pre []string
	// Raw is the original string, preserved for display/audit.
	Raw string
}

// IsUnstamped reports whether s names a build that carries NO version stamp ("" or
// "dev"). Such a build is UNKNOWN, not "very old": it has no position in the release
// ordering, so anti-rollback and min_version cannot be evaluated against it and must
// refuse rather than compare. This is the single predicate the upgrade path
// shares between its two ways of not knowing — an unstamped build asked about
// itself, and a target binary whose exec-probe could not run — so both reach the
// same refusal instead of two guards that could drift apart.
func IsUnstamped(s string) bool {
	t := strings.TrimPrefix(strings.TrimSpace(s), "v")
	return t == "" || t == "dev"
}

// ParseVersion parses a semantic version. "dev" (or empty) is the zero Version —
// which is a PARSE result, not an ordering claim: see IsUnstamped and the header.
func ParseVersion(s string) (Version, error) {
	if IsUnstamped(s) {
		return Version{Raw: s}, nil
	}
	parts := strings.Split(s, ".")
	if len(parts) != 2 && len(parts) != 3 {
		return Version{}, fmt.Errorf("release: version %q must be MAJOR.MINOR.PATCH", s)
	}
	nums := [3]int{}
	for i, part := range parts {
		if part == "" || (len(part) > 1 && part[0] == '0') ||
			strings.IndexFunc(part, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
			return Version{}, fmt.Errorf("release: version %q has an invalid numeric component %q", s, part)
		}
		n, err := strconv.Atoi(part)
		if err != nil {
			return Version{}, fmt.Errorf("release: version %q: %w", s, err)
		}
		nums[i] = n
	}
	if len(parts) == 2 {
		if nums[0] != 0 {
			return Version{}, fmt.Errorf("release: version %q must be MAJOR.MINOR.PATCH", s)
		}
		return Version{Major: 0, Minor: nums[1], Raw: s}, nil
	}
	if nums[0] < 1 || nums[0] > 24 {
		return Version{}, fmt.Errorf("release: version %q must be MAJOR.MINOR.PATCH", s)
	}
	return Version{Major: nums[0], Minor: nums[1], Patch: nums[2], Raw: s}, nil
}

// ParseBuildVersion parses the version an engine build is stamped with: a release
// (ParseVersion), a release candidate of one (MAJOR.MINOR.PATCH-rc.N with N from 1 and no
// leading zero), or a nightly prerelease (MAJOR.MINOR.PATCH-nightly.YYYYMMDD.N).
// Prereleases order below their release and above every earlier release; what is published
// on stable/security/lts channels stays ParseVersion's bare MAJOR.MINOR.PATCH.
func ParseBuildVersion(s string) (Version, error) {
	if strings.Contains(s, "-nightly.") {
		return ParseNightlyVersion(s)
	}
	core, rc, candidate := strings.Cut(s, "-rc.")
	if !candidate {
		return ParseVersion(s)
	}
	var v Version
	if core == "1.0" {
		// Pre-SemVer 1.0-rc.N lab/rehearsal candidates order as 1.0.0-rc.N (< 1.0.0-rc.4 < 1.0.0).
		v = Version{Major: 1, Minor: 0, Patch: 0}
	} else {
		var err error
		v, err = ParseVersion(core)
		if err != nil || IsUnstamped(core) || v.Major < 1 {
			return Version{}, fmt.Errorf("release: build version %q is not a release candidate of a MAJOR.MINOR.PATCH release", s)
		}
	}
	if rc == "" || len(rc) > 9 || rc[0] == '0' || strings.IndexFunc(rc, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return Version{}, fmt.Errorf("release: build version %q: the candidate number must be 1 or more, without a leading zero", s)
	}
	v.Pre, v.Raw = []string{"rc", rc}, s
	return v, nil
}

// ParseNightlyVersion parses a public nightly prerelease version:
// MAJOR.MINOR.PATCH-nightly.YYYYMMDD.N where MAJOR.MINOR.PATCH is a 1.0.0+ release core,
// YYYYMMDD is a valid UTC calendar date, and N is a positive integer starting at 1 with no
// leading zero. It orders below MAJOR.MINOR.PATCH and above every earlier patch or nightly.
func ParseNightlyVersion(s string) (Version, error) {
	core, tail, ok := strings.Cut(s, "-nightly.")
	if !ok {
		return Version{}, fmt.Errorf("release: nightly version %q must be MAJOR.MINOR.PATCH-nightly.YYYYMMDD.N", s)
	}
	v, err := ParseVersion(core)
	if err != nil || IsUnstamped(core) || v.Major < 1 {
		return Version{}, fmt.Errorf("release: nightly version %q must start with MAJOR.MINOR.PATCH (1.0.0+)", s)
	}
	date, seq, ok := strings.Cut(tail, ".")
	if !ok || len(date) != 8 || strings.IndexFunc(date, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return Version{}, fmt.Errorf("release: nightly version %q has an invalid YYYYMMDD date %q", s, date)
	}
	parsedDate, err := time.Parse("20060102", date)
	if err != nil || parsedDate.Format("20060102") != date {
		return Version{}, fmt.Errorf("release: nightly version %q has an invalid calendar date %q", s, date)
	}
	if seq == "" || len(seq) > 9 || seq[0] == '0' || strings.IndexFunc(seq, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return Version{}, fmt.Errorf("release: nightly version %q: sequence number must be 1 or more, without a leading zero", s)
	}
	v.Pre, v.Raw = []string{"nightly", date, seq}, s
	return v, nil
}

// ParseChannelVersion parses a non-unstamped version allowed on the named channel.
// Stable, security, and lts channels accept only bare MAJOR.MINOR.PATCH (or historical 0.x);
// nightly additionally accepts MAJOR.MINOR.PATCH-nightly.YYYYMMDD.N prereleases.
func ParseChannelVersion(channel, s string) (Version, error) {
	if !ValidChannel(channel) {
		return Version{}, fmt.Errorf("release: channel %q is not one of %s", channel, strings.Join(Channels, "|"))
	}
	if IsUnstamped(s) {
		return Version{}, fmt.Errorf("release: version %q is unstamped", s)
	}
	if channel == ChannelNightly && strings.Contains(s, "-nightly.") {
		return ParseNightlyVersion(s)
	}
	return ParseVersion(s)
}

// IsSnapshot reports whether s is the stamp of a snapshot build, MAJOR.MINOR.PATCH-SNAPSHOT-<commit>
// (the snapshot version template of .goreleaser.yaml and the snapshot packagers), with <commit>
// a commit id of 7 to 40 lowercase hexadecimal digits. A snapshot names one build, not a place in
// the release order: ParseBuildVersion refuses it, and the only build it equals is itself.
func IsSnapshot(s string) bool {
	core, commit, ok := strings.Cut(s, "-SNAPSHOT-")
	if !ok || IsUnstamped(core) || len(commit) < 7 || len(commit) > 40 ||
		strings.IndexFunc(commit, func(r rune) bool { return (r < '0' || r > '9') && (r < 'a' || r > 'f') }) >= 0 {
		return false
	}
	v, err := ParseVersion(core)
	return err == nil && v.Major >= 1
}

// Compare returns -1 if a<b, 0 if equal (in precedence), +1 if a>b. It follows
// SemVer precedence: numeric core first, then a version WITH a prerelease is LOWER
// than the same core without one; prerelease identifiers compare field-by-field
// (numeric fields numerically, alphanumeric lexically; numeric < alphanumeric;
// a shorter prerelease prefix is lower when all preceding fields are equal).
func Compare(a, b Version) int {
	if c := cmpInt(a.Major, b.Major); c != 0 {
		return c
	}
	if c := cmpInt(a.Minor, b.Minor); c != 0 {
		return c
	}
	if c := cmpInt(a.Patch, b.Patch); c != 0 {
		return c
	}
	// Equal core: no-prerelease outranks any prerelease.
	if len(a.Pre) == 0 && len(b.Pre) == 0 {
		return 0
	}
	if len(a.Pre) == 0 {
		return 1
	}
	if len(b.Pre) == 0 {
		return -1
	}
	for i := 0; i < len(a.Pre) && i < len(b.Pre); i++ {
		if c := cmpPreField(a.Pre[i], b.Pre[i]); c != 0 {
			return c
		}
	}
	return cmpInt(len(a.Pre), len(b.Pre)) // the longer set is higher when a prefix
}

// Newer reports whether target has strictly higher precedence than current.
//
// It answers only the PRECEDENCE question and knows nothing about stamping: called with
// the zero Version an unstamped build parses to, it will happily report that every real
// release is newer. That is the reading which, applied to the min-version gate, inverted
// its meaning. On the upgrade path, establish IsUnstamped first; this is the
// comparison you may run once you know you have two positions to compare.
func (current Version) Newer(target Version) bool { return Compare(target, current) > 0 }

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

// cmpPreField compares one prerelease identifier: both-numeric compare numerically,
// numeric is lower than alphanumeric, otherwise ASCII lexical.
func cmpPreField(a, b string) int {
	an, aErr := strconv.Atoi(a)
	bn, bErr := strconv.Atoi(b)
	switch {
	case aErr == nil && bErr == nil:
		return cmpInt(an, bn)
	case aErr == nil: // a numeric, b not -> a lower
		return -1
	case bErr == nil: // b numeric, a not -> a higher
		return 1
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}
