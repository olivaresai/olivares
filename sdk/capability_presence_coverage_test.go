// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package sdk_test

import (
	"testing"

	"github.com/olivaresai/olivares/sdk"
)

type capCovDynamic struct {
	enabled bool
}

func (c *capCovDynamic) CapabilityEnabled() bool {
	return c.enabled
}

type capCovDynamicValue struct {
	enabled bool
}

func (c capCovDynamicValue) CapabilityEnabled() bool {
	return c.enabled
}

type capCovStatic struct {
	name string
}

func TestCapabilityEnabledMatrixCoverage(t *testing.T) {
	var typedNilStatic *capCovStatic

	cases := []struct {
		name       string
		capability any
		want       bool
	}{
		{
			name:       "untyped nil",
			capability: nil,
			want:       false,
		},
		{
			name:       "dynamic pointer enabled",
			capability: &capCovDynamic{enabled: true},
			want:       true,
		},
		{
			name:       "dynamic pointer disabled",
			capability: &capCovDynamic{enabled: false},
			want:       false,
		},
		{
			name:       "dynamic value enabled",
			capability: capCovDynamicValue{enabled: true},
			want:       true,
		},
		{
			name:       "dynamic value disabled",
			capability: capCovDynamicValue{enabled: false},
			want:       false,
		},
		{
			name:       "dynamic value via pointer enabled",
			capability: &capCovDynamicValue{enabled: true},
			want:       true,
		},
		{
			name:       "dynamic value via pointer disabled",
			capability: &capCovDynamicValue{enabled: false},
			want:       false,
		},
		{
			name:       "static struct value",
			capability: capCovStatic{name: "always-on"},
			want:       true,
		},
		{
			name:       "static struct pointer",
			capability: &capCovStatic{name: "always-on"},
			want:       true,
		},
		{
			name:       "typed nil static pointer is non-nil interface",
			capability: typedNilStatic,
			want:       true,
		},
		{
			name:       "static zero int",
			capability: 0,
			want:       true,
		},
		{
			name:       "static empty string",
			capability: "",
			want:       true,
		},
		{
			name:       "static bool false",
			capability: false,
			want:       true,
		},
		{
			name:       "static func",
			capability: func() {},
			want:       true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sdk.CapabilityEnabled(tc.capability); got != tc.want {
				t.Fatalf("CapabilityEnabled(%T) = %v, want %v", tc.capability, got, tc.want)
			}
		})
	}
}

func TestCapabilityEnabledLiveToggleCoverage(t *testing.T) {
	capObj := &capCovDynamic{enabled: false}
	steps := []bool{false, true, true, false, true}
	for i, want := range steps {
		capObj.enabled = want
		if got := sdk.CapabilityEnabled(capObj); got != want {
			t.Fatalf("step %d: CapabilityEnabled() = %v, want %v", i, got, want)
		}
	}
}
