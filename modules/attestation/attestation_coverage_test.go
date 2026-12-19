// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package attestation

import (
	"testing"
	"time"
)

func TestWithOptionsAndDefaults(t *testing.T) {
	fixed := time.Date(2026, 5, 10, 14, 30, 0, 0, time.UTC)

	cases := []struct {
		name        string
		opts        []Option
		wantVersion string
		wantCommit  string
		wantDate    string
		wantFixed   bool
	}{
		{
			name:        "unstamped defaults",
			wantVersion: "dev",
			wantCommit:  "none",
			wantDate:    "unknown",
		},
		{
			name:        "nil clock keeps default clock",
			opts:        []Option{WithClock(nil)},
			wantVersion: "dev",
			wantCommit:  "none",
			wantDate:    "unknown",
		},
		{
			name:        "partial build info keeps unset defaults",
			opts:        []Option{WithBuildInfo(BuildInfo{Version: "1.2.3"}), WithClock(func() time.Time { return fixed })},
			wantVersion: "1.2.3",
			wantCommit:  "none",
			wantDate:    "unknown",
			wantFixed:   true,
		},
		{
			name:        "full build info overrides all fields",
			opts:        []Option{WithBuildInfo(BuildInfo{Version: "1.2.3", Commit: "abc1234", Date: "2026-05-10T14:30:00Z"})},
			wantVersion: "1.2.3",
			wantCommit:  "abc1234",
			wantDate:    "2026-05-10T14:30:00Z",
		},
		{
			name:        "empty build info preserves earlier values",
			opts:        []Option{WithBuildInfo(BuildInfo{Version: "2.0.0", Commit: "def5678", Date: "2026-06-01"}), WithBuildInfo(BuildInfo{})},
			wantVersion: "2.0.0",
			wantCommit:  "def5678",
			wantDate:    "2026-06-01",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := New(tc.opts...)
			if m.build.Version != tc.wantVersion || m.build.Commit != tc.wantCommit || m.build.Date != tc.wantDate {
				t.Fatalf("build = %+v, want {%q %q %q}", m.build, tc.wantVersion, tc.wantCommit, tc.wantDate)
			}
			if m.now == nil {
				t.Fatal("m.now is nil")
			}
			if tc.wantFixed && !m.now().Equal(fixed) {
				t.Fatalf("m.now() = %v, want %v", m.now(), fixed)
			}
		})
	}
}

func TestRFC3339(t *testing.T) {
	plusTwo := time.FixedZone("UTC+2", 2*3600)
	cases := []struct {
		name string
		in   time.Time
		want string
	}{
		{name: "zero time returns empty", in: time.Time{}, want: ""},
		{name: "whole second UTC", in: time.Date(2026, 3, 15, 12, 0, 5, 0, time.UTC), want: "2026-03-15T12:00:05Z"},
		{name: "non-UTC converted to UTC with nanos", in: time.Date(2026, 3, 15, 14, 0, 5, 123000000, plusTwo), want: "2026-03-15T12:00:05.123Z"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := rfc3339(tc.in); got != tc.want {
				t.Fatalf("rfc3339(%v) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestIsLowerHexLoose(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{in: "", want: false},
		{in: "0123456789abcdef", want: true},
		{in: "a", want: true},
		{in: "ABCDEF", want: false},
		{in: "123g", want: false},
		{in: "dead-beef", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			if got := isLowerHexLoose(tc.in); got != tc.want {
				t.Fatalf("isLowerHexLoose(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestClampStr(t *testing.T) {
	cases := []struct {
		name string
		s    string
		n    int
		want string
	}{
		{name: "shorter than limit", s: "abc", n: 5, want: "abc"},
		{name: "exact limit", s: "abcde", n: 5, want: "abcde"},
		{name: "truncates ascii with ellipsis", s: "abcdef", n: 5, want: "abcd…"},
		{name: "truncates multibyte runes safely", s: "αβγδεζ", n: 4, want: "αβγ…"},
		{name: "limit one yields ellipsis", s: "hello", n: 1, want: "…"},
		{name: "zero limit yields empty", s: "hello", n: 0, want: ""},
		{name: "negative limit yields empty", s: "hello", n: -3, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := clampStr(tc.s, tc.n); got != tc.want {
				t.Fatalf("clampStr(%q, %d) = %q, want %q", tc.s, tc.n, got, tc.want)
			}
		})
	}
}

func TestCommitDistanceAndAbbrevObject(t *testing.T) {
	distCases := []struct {
		in   string
		want bool
	}{
		{in: "", want: false},
		{in: "0", want: true},
		{in: "1", want: true},
		{in: "42", want: true},
		{in: "07", want: false},
		{in: "00", want: false},
		{in: "-1", want: false},
		{in: "1a", want: false},
	}
	for _, tc := range distCases {
		t.Run("dist_"+tc.in, func(t *testing.T) {
			if got := isCommitDistance(tc.in); got != tc.want {
				t.Fatalf("isCommitDistance(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}

	objCases := []struct {
		in   string
		want bool
	}{
		{in: "", want: false},
		{in: "g123", want: false},
		{in: "g1234", want: true},
		{in: "gabcdef0123", want: true},
		{in: "12345", want: false},
		{in: "gABCD", want: false},
		{in: "g123z", want: false},
	}
	for _, tc := range objCases {
		t.Run("obj_"+tc.in, func(t *testing.T) {
			if got := isAbbrevObject(tc.in); got != tc.want {
				t.Fatalf("isAbbrevObject(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestCandidateHelpersAndDeclaredPipeline(t *testing.T) {
	cases := []struct {
		in            string
		wantCandidate bool
		wantOf        string
	}{
		{in: "1.0.0-rc.2", wantCandidate: true, wantOf: "1.0.0"},
		{in: "1.0-rc.1", wantCandidate: true, wantOf: "1.0.0"},
		{in: "2.3.4-rc.5", wantCandidate: true, wantOf: "2.3.4"},
		{in: "1.0.0", wantCandidate: false},
		{in: "dev", wantCandidate: false},
		{in: "0.10.0-rc.1", wantCandidate: false},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			if got := isCandidate(tc.in); got != tc.wantCandidate {
				t.Fatalf("isCandidate(%q) = %v, want %v", tc.in, got, tc.wantCandidate)
			}
			if tc.wantCandidate {
				if got := candidateOf(tc.in); got != tc.wantOf {
					t.Fatalf("candidateOf(%q) = %q, want %q", tc.in, got, tc.wantOf)
				}
			}
		})
	}

	p := declaredPipeline()
	if p.Status != "declared" || p.Note != pipelineNote {
		t.Fatalf("declaredPipeline() = %+v", p)
	}
	if len(p.Workflows) != len(releasePipelineWorkflows) {
		t.Fatalf("Workflows = %v, want %v", p.Workflows, releasePipelineWorkflows)
	}
	// Mutating the returned slice must not mutate the package-level slice.
	p.Workflows[0] = "mutated.yml"
	if releasePipelineWorkflows[0] == "mutated.yml" {
		t.Fatal("declaredPipeline() aliased package-level releasePipelineWorkflows slice")
	}
}
