// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package bench

import (
	"testing"

	"github.com/olivaresai/olivares/core/api/ratelimit"
)

func TestItoaFormattingP54(t *testing.T) {
	cases := []struct {
		in   int
		want string
	}{
		{0, "0"},
		{1, "1"},
		{9, "9"},
		{10, "10"},
		{42, "42"},
		{999, "999"},
		{1000, "1000"},
		{123456789, "123456789"},
	}
	for _, tc := range cases {
		if got := itoa(tc.in); got != tc.want {
			t.Errorf("itoa(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestItoaKFormattingP54(t *testing.T) {
	cases := []struct {
		in   int
		want string
	}{
		{1_000, "1k"},
		{10_000, "10k"},
		{50_000, "50k"},
		{250_000, "250k"},
		{999_000, "999k"},
	}
	for _, tc := range cases {
		if got := itoaK(tc.in); got != tc.want {
			t.Errorf("itoaK(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestScaleNameBoundariesP54(t *testing.T) {
	cases := []struct {
		events int
		want   string
	}{
		{0, "0"},
		{500, "500"},
		{999, "999"},
		{1_000, "1k"},
		{10_000, "10k"},
		{50_000, "50k"},
		{999_999, "999k"},
		{1_000_000, "1M"},
		{2_500_000, "1M"},
	}
	for _, tc := range cases {
		if got := scaleName(tc.events); got != tc.want {
			t.Errorf("scaleName(%d) = %q, want %q", tc.events, got, tc.want)
		}
	}
}

func TestExportScalesMonotonicP54(t *testing.T) {
	if len(exportScales) == 0 {
		t.Fatal("exportScales must not be empty")
	}
	seen := make(map[string]bool, len(exportScales))
	prev := 0
	for _, n := range exportScales {
		if n <= prev {
			t.Fatalf("exportScales is not strictly increasing: %v", exportScales)
		}
		prev = n
		label := scaleName(n)
		if label == "" {
			t.Fatalf("scaleName(%d) returned empty label", n)
		}
		if seen[label] {
			t.Fatalf("duplicate scaleName %q across exportScales %v", label, exportScales)
		}
		seen[label] = true
	}
}

func TestBenchTiersConfigurationP54(t *testing.T) {
	tiers := benchTiers()
	tier, ok := tiers["bench"]
	if !ok {
		t.Fatal("benchTiers() missing \"bench\" tier")
	}
	for _, class := range []ratelimit.EndpointClass{ratelimit.ClassRead, ratelimit.ClassWrite} {
		lim, exists := tier.PerClass[class]
		if !exists {
			t.Fatalf("bench tier missing class %q", class)
		}
		if lim.Rate <= 0 || lim.Burst <= 0 {
			t.Errorf("class %q has non-positive limit: %+v", class, lim)
		}
	}
	if tier.Total.Rate <= 0 || tier.Total.Burst <= 0 {
		t.Errorf("bench tier Total has non-positive limit: %+v", tier.Total)
	}
}
