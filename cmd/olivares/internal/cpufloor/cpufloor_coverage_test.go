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

func TestMissingSingleFeatureIsolation(t *testing.T) {
	cases := []struct {
		name string
		f    Features
		want []string
	}{
		{
			name: "missing only SSE3",
			f:    Features{SSSE3: true, SSE41: true, SSE42: true, POPCNT: true, CX16: true},
			want: []string{"SSE3"},
		},
		{
			name: "missing only SSSE3",
			f:    Features{SSE3: true, SSE41: true, SSE42: true, POPCNT: true, CX16: true},
			want: []string{"SSSE3"},
		},
		{
			name: "missing only SSE4.1",
			f:    Features{SSE3: true, SSSE3: true, SSE42: true, POPCNT: true, CX16: true},
			want: []string{"SSE4.1"},
		},
		{
			name: "missing only SSE4.2",
			f:    Features{SSE3: true, SSSE3: true, SSE41: true, POPCNT: true, CX16: true},
			want: []string{"SSE4.2"},
		},
		{
			name: "missing only POPCNT",
			f:    Features{SSE3: true, SSSE3: true, SSE41: true, SSE42: true, CX16: true},
			want: []string{"POPCNT"},
		},
		{
			name: "missing only CMPXCHG16B",
			f:    Features{SSE3: true, SSSE3: true, SSE41: true, SSE42: true, POPCNT: true},
			want: []string{"CMPXCHG16B"},
		},
		{
			name: "preserves level order when first and last missing",
			f:    Features{SSSE3: true, SSE41: true, SSE42: true, POPCNT: true},
			want: []string{"SSE3", "CMPXCHG16B"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Missing("x86-64-v2", "amd64", tc.f)
			if err != nil {
				t.Fatalf("Missing() unexpected error: %v", err)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("Missing() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestMissingArchitecturesAndUnknownLevels(t *testing.T) {
	for _, arch := range []string{"arm64", "386", "riscv64", "ppc64le", "s390x", ""} {
		t.Run("arch_"+arch, func(t *testing.T) {
			got, err := Missing("x86-64-v2", arch, Features{})
			if err != nil || got != nil {
				t.Errorf("Missing(x86-64-v2, %q, zero) = (%v, %v), want (nil, nil)", arch, got, err)
			}
		})
	}

	for _, level := range []string{"", "x86-64-v1", "x86-64-v3", "x86-64-v4", "X86-64-V2", "avx2"} {
		t.Run("unknown_level_"+level, func(t *testing.T) {
			got, err := Missing(level, "amd64", Features{})
			if err == nil {
				t.Fatalf("Missing(%q) = (%v, nil), want error", level, got)
			}
			if got != nil {
				t.Errorf("Missing(%q) returned non-nil slice %v alongside error", level, got)
			}
			if !strings.Contains(err.Error(), "x86-64-v2") {
				t.Errorf("error %q should mention known level x86-64-v2", err.Error())
			}
		})
	}
}

func TestThisAndCheckConsistency(t *testing.T) {
	got, err := Check("x86-64-v2")
	if err != nil {
		t.Fatalf("Check(x86-64-v2) unexpected error: %v", err)
	}
	want, err := Missing("x86-64-v2", runtime.GOARCH, This())
	if err != nil {
		t.Fatalf("Missing(x86-64-v2, %s, This()) unexpected error: %v", runtime.GOARCH, err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("Check(x86-64-v2) = %v, want %v", got, want)
	}
	if _, err := Check("x86-64-v99"); err == nil {
		t.Error("Check(x86-64-v99) = nil error, want error")
	}
}
