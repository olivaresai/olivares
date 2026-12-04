// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package release

import "testing"

func TestParseVersion(t *testing.T) {
	cases := []struct {
		in                  string
		wantErr             bool
		maj, min, pat, nPre int
	}{
		{in: "0.9", maj: 0, min: 9},
		{in: "0.10", maj: 0, min: 10},
		{in: "1.0.0", maj: 1, min: 0, pat: 0},
		{in: "1.0.1", maj: 1, min: 0, pat: 1},
		{in: "1.10.0", maj: 1, min: 10, pat: 0},
		{in: "1.299.4", maj: 1, min: 299, pat: 4},
		{in: "2.0.0", maj: 2, min: 0, pat: 0},
		{in: "24.0.0", maj: 24, min: 0, pat: 0},
		{in: "dev"},
		{in: ""},
		{in: "0.0", maj: 0, min: 0},
		{in: "0.0.0", wantErr: true},
		{in: "0.9.1", wantErr: true},
		{in: "1.0", wantErr: true},
		{in: "26.10.2", wantErr: true},
		{in: "v1.0.0", wantErr: true},
		{in: "1.0.0-rc.1", wantErr: true},
		{in: "1.0.0+build.5", wantErr: true},
		{in: "1.-1.0", wantErr: true},
		{in: "1.x.0", wantErr: true},
	}
	for _, c := range cases {
		v, err := ParseVersion(c.in)
		if c.wantErr {
			if err == nil {
				t.Errorf("ParseVersion(%q): want error, got %+v", c.in, v)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseVersion(%q): unexpected error %v", c.in, err)
			continue
		}
		if v.Major != c.maj || v.Minor != c.min || v.Patch != c.pat || len(v.Pre) != c.nPre {
			t.Errorf("ParseVersion(%q) = %d.%d.%d pre=%v, want %d.%d.%d nPre=%d", c.in, v.Major, v.Minor, v.Patch, v.Pre, c.maj, c.min, c.pat, c.nPre)
		}
	}
}

func TestCompareOrder(t *testing.T) {
	// Strictly increasing precedence, incl. historical 0.x -> 1.0.0 SemVer rules and dev-lowest.
	order := []string{"dev", "0.9", "0.10", "1.0.0", "1.0.1", "1.1.0", "1.9.0", "1.10.0", "1.299.0", "2.0.0"}

	vs := make([]Version, len(order))
	for i, s := range order {
		v, err := ParseVersion(s)
		if err != nil {
			t.Fatalf("ParseVersion(%q): %v", s, err)
		}
		vs[i] = v
	}
	for i := 0; i < len(vs); i++ {
		for j := 0; j < len(vs); j++ {
			got := Compare(vs[i], vs[j])
			want := cmpInt(i, j)
			if got != want {
				t.Errorf("Compare(%q,%q) = %d, want %d", order[i], order[j], got, want)
			}
		}
	}
	// Newer is the anti-rollback predicate.
	a, _ := ParseVersion("1.0.0")
	b, _ := ParseVersion("1.0.1")
	if !a.Newer(b) {
		t.Error("1.0.0.Newer(1.0.1) must be true")
	}
	if b.Newer(a) {
		t.Error("1.0.1.Newer(1.0.0) must be false (that is a rollback)")
	}
	if a.Newer(a) {
		t.Error("equal versions are not newer")
	}
	dev, _ := ParseVersion("dev")
	if !dev.Newer(a) {
		t.Error("raw precedence: the zero Version is below every real release")
	}
	if !IsUnstamped("dev") {
		t.Error("...but \"dev\" is unstamped, so that precedence is not a position anyone may act on")
	}
}

func TestParseBuildVersionOrdersReleaseCandidates(t *testing.T) {
	order := []string{
		"0.9", "1.0-rc.1", "1.0-rc.3", "1.0.0-rc.4", "1.0.0-rc.10",
		"1.0.0", "1.0.1-rc.1", "1.0.1", "1.1.0-rc.1", "1.1.0", "1.10.0",
	}
	vs := make([]Version, len(order))
	for i, s := range order {
		v, err := ParseBuildVersion(s)
		if err != nil {
			t.Fatalf("ParseBuildVersion(%q): %v", s, err)
		}
		if v.Raw != s {
			t.Errorf("ParseBuildVersion(%q).Raw = %q", s, v.Raw)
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
	for _, s := range []string{"1.0.0-rc.0", "1.0.0-rc.01", "1.0.0-rc.", "1.0.0-rc.x", "1.0.0-rc.1-rc.2", "1.0.0-rc.1234567890",
		"1.0.0-beta.1", "1.0.0-RC.1", "dev-rc.1", "-rc.1", "1.1-rc.1", "26.10.0-rc.1", "v1.0.0-rc.1", "1.0.0-rc.1 ", "1.0.0+meta"} {
		if v, err := ParseBuildVersion(s); err == nil {
			t.Errorf("ParseBuildVersion(%q) = %+v, want an error", s, v)
		}
	}
	if _, err := ParseVersion("1.0.0-rc.4"); err == nil {
		t.Error("ParseVersion accepted a release candidate: what is published stays a bare MAJOR.MINOR.PATCH")
	}
}

func TestIsSnapshotNamesOneBuildWithoutOrderingIt(t *testing.T) {
	for _, s := range []string{"1.0.0-SNAPSHOT-65183c83", "1.0.0-SNAPSHOT-2a86e10", "1.10.0-SNAPSHOT-4b85d876e740afb5513971e6ae7f7b7daa9118a4"} {
		if !IsSnapshot(s) {
			t.Errorf("IsSnapshot(%q) = false, want true", s)
		}
		if v, err := ParseBuildVersion(s); err == nil {
			t.Errorf("ParseBuildVersion(%q) = %+v: a snapshot has no place in the release order", s, v)
		}
	}
	for _, s := range []string{"", "dev", "1.0.0", "1.0.0-rc.1", "1.0-SNAPSHOT-65183c83", "1.0.0-SNAPSHOT-none", "1.0.0-SNAPSHOT-", "1.0.0-SNAPSHOT-abc12",
		"1.0.0-SNAPSHOT-65183C83", "1.0.0-SNAPSHOT-65183c83-dirty", "26.10.0-SNAPSHOT-65183c83", "v1.0.0-SNAPSHOT-65183c83",
		"dev-SNAPSHOT-65183c83", "-SNAPSHOT-65183c83", "1.0.0-snapshot-65183c83", "1.0.0-SNAPSHOT-65183c83 ",
		"1.0.0-SNAPSHOT-4b85d876e740afb5513971e6ae7f7b7daa9118a4a"} {
		if IsSnapshot(s) {
			t.Errorf("IsSnapshot(%q) = true, want false", s)
		}
	}
}
