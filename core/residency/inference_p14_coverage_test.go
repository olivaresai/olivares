// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package residency

import (
	"reflect"
	"testing"
)

func TestInferenceGeoCompatibleTableP14(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		pin  string
		geo  string
		want bool
	}{
		{name: "unpinned allows empty geo", pin: "", geo: "", want: true},
		{name: "unpinned whitespace allows global", pin: "   ", geo: "global", want: true},
		{name: "unpinned allows any region", pin: "", geo: "eu", want: true},
		{name: "exact match lowercase", pin: "eu", geo: "eu", want: true},
		{name: "case-insensitive and trimmed match", pin: "  EU  ", geo: " eu\t", want: true},
		{name: "hyphenated region match", pin: "us-west-2", geo: "US-WEST-2", want: true},
		{name: "cross-region denied", pin: "eu", geo: "us", want: false},
		{name: "global denied when pinned", pin: "eu", geo: "global", want: false},
		{name: "empty geo denied when pinned", pin: "us", geo: "", want: false},
		{name: "whitespace geo denied when pinned", pin: "us", geo: "   ", want: false},
		{name: "not_available geo denied when pinned", pin: "apac", geo: "not_available", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := InferenceGeoCompatible(tc.pin, tc.geo); got != tc.want {
				t.Fatalf("InferenceGeoCompatible(%q, %q) = %v, want %v", tc.pin, tc.geo, got, tc.want)
			}
		})
	}
}

func TestAllowedInferenceGeosTableP14(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		pin  Region
		want []Region
	}{
		{name: "empty pin returns nil", pin: "", want: nil},
		{name: "whitespace pin returns nil", pin: " \t\n ", want: nil},
		{name: "lowercase pin", pin: "eu", want: []Region{"eu"}},
		{name: "uppercase and padded pin normalized", pin: "  US-EAST  ", want: []Region{"us-east"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := AllowedInferenceGeos(tc.pin)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("AllowedInferenceGeos(%q) = %#v, want %#v", tc.pin, got, tc.want)
			}
		})
	}
}

func TestRegionCodeHelpersP14(t *testing.T) {
	t.Parallel()

	if got := Region("eu-central").String(); got != "eu-central" {
		t.Fatalf("Region.String() = %q, want %q", got, "eu-central")
	}
	if got := Normalize("  Ap-South-1 \n"); got != Region("ap-south-1") {
		t.Fatalf("Normalize() = %q, want %q", got, "ap-south-1")
	}

	hasCases := []struct {
		name string
		in   []string
		want bool
	}{
		{name: "nil slice", in: nil, want: false},
		{name: "empty slice", in: []string{}, want: false},
		{name: "all blank strings", in: []string{"", "  ", "\t\n"}, want: false},
		{name: "contains non-empty entry", in: []string{"", " eu ", ""}, want: true},
	}

	for _, tc := range hasCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := hasNonEmpty(tc.in); got != tc.want {
				t.Fatalf("hasNonEmpty(%#v) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}
