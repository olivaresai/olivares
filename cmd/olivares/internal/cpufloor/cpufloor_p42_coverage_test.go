// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package cpufloor

import (
	"runtime"
	"slices"
	"strings"
	"testing"
)

func p42FullV2Features() Features {
	return Features{
		SSE3:   true,
		SSSE3:  true,
		SSE41:  true,
		SSE42:  true,
		POPCNT: true,
		CX16:   true,
	}
}

func TestMissingSingleFeatureIsolationP42(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Features)
		want   string
	}{
		{"missing SSE3", func(f *Features) { f.SSE3 = false }, "SSE3"},
		{"missing SSSE3", func(f *Features) { f.SSSE3 = false }, "SSSE3"},
		{"missing SSE4.1", func(f *Features) { f.SSE41 = false }, "SSE4.1"},
		{"missing SSE4.2", func(f *Features) { f.SSE42 = false }, "SSE4.2"},
		{"missing POPCNT", func(f *Features) { f.POPCNT = false }, "POPCNT"},
		{"missing CMPXCHG16B", func(f *Features) { f.CX16 = false }, "CMPXCHG16B"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := p42FullV2Features()
			tc.mutate(&f)
			got, err := Missing("x86-64-v2", "amd64", f)
			if err != nil {
				t.Fatalf("Missing returned unexpected error: %v", err)
			}
			want := []string{tc.want}
			if !slices.Equal(got, want) {
				t.Fatalf("Missing = %v, want %v", got, want)
			}
		})
	}
}

func TestMissingCanonicalOrderP42(t *testing.T) {
	cases := []struct {
		name string
		f    Features
		want []string
	}{
		{
			name: "alternating features missing",
			f:    Features{SSE3: false, SSSE3: true, SSE41: false, SSE42: true, POPCNT: false, CX16: true},
			want: []string{"SSE3", "SSE4.1", "POPCNT"},
		},
		{
			name: "only first and last missing",
			f:    Features{SSE3: false, SSSE3: true, SSE41: true, SSE42: true, POPCNT: true, CX16: false},
			want: []string{"SSE3", "CMPXCHG16B"},
		},
		{
			name: "only middle two missing",
			f:    Features{SSE3: true, SSSE3: true, SSE41: false, SSE42: false, POPCNT: true, CX16: true},
			want: []string{"SSE4.1", "SSE4.2"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Missing("x86-64-v2", "amd64", tc.f)
			if err != nil {
				t.Fatalf("Missing error: %v", err)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("Missing = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestMissingNonAMD64ArchitecturesP42(t *testing.T) {
	arches := []string{"arm64", "386", "riscv64", "ppc64le", "s390x", ""}
	for _, arch := range arches {
		t.Run("arch_"+arch, func(t *testing.T) {
			got, err := Missing("x86-64-v2", arch, Features{})
			if err != nil {
				t.Fatalf("Missing on %q returned error: %v", arch, err)
			}
			if got != nil {
				t.Fatalf("Missing on %q = %v, want nil", arch, got)
			}
		})
	}
}

func TestMissingUnknownLevelsRejectedP42(t *testing.T) {
	badLevels := []string{"", "x86-64", "x86-64-v1", "x86-64-v3", "x86-64-v4", "X86-64-V2", "x86-64-v2 "}
	for _, level := range badLevels {
		for _, arch := range []string{"amd64", "arm64"} {
			got, err := Missing(level, arch, p42FullV2Features())
			if err == nil {
				t.Fatalf("Missing(%q, %q) succeeded, want error", level, arch)
			}
			if got != nil {
				t.Fatalf("Missing(%q, %q) returned non-nil slice %v on error", level, arch, got)
			}
			if !strings.Contains(err.Error(), "unknown CPU level") {
				t.Fatalf("Missing(%q, %q) error = %q, want unknown CPU level", level, arch, err.Error())
			}
		}
	}
}

func TestCheckAndThisConsistencyP42(t *testing.T) {
	want, wantErr := Missing("x86-64-v2", runtime.GOARCH, This())
	got, gotErr := Check("x86-64-v2")
	if wantErr != nil || gotErr != nil {
		t.Fatalf("unexpected error: Check=%v Missing=%v", gotErr, wantErr)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Check(\"x86-64-v2\") = %v, want %v", got, want)
	}
	if _, err := Check("unknown-level"); err == nil {
		t.Fatal("Check(\"unknown-level\") returned nil error, want error")
	}
}
