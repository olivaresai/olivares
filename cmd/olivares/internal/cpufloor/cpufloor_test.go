// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package cpufloor

import (
	"slices"
	"testing"
)

func TestMissing(t *testing.T) {
	v2 := Features{SSE3: true, SSSE3: true, SSE41: true, SSE42: true, POPCNT: true, CX16: true}
	// qemu's qemu64 model: SSE3 and CMPXCHG16B, nothing of SSSE3 and after.
	qemu64 := Features{SSE3: true, CX16: true}
	for _, c := range []struct {
		name string
		arch string
		f    Features
		want []string
	}{
		{"an x86-64-v2 processor", "amd64", v2, nil},
		{"qemu64", "amd64", qemu64, []string{"SSSE3", "SSE4.1", "SSE4.2", "POPCNT"}},
		{"the x86-64 baseline", "amd64", Features{}, []string{"SSE3", "SSSE3", "SSE4.1", "SSE4.2", "POPCNT", "CMPXCHG16B"}},
		{"arm64 is not held to an x86-64 level", "arm64", Features{}, nil},
	} {
		got, err := Missing("x86-64-v2", c.arch, c.f)
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: Missing = %v, %v; want %v", c.name, got, err, c.want)
		}
	}
	if _, err := Missing("x86-64-v3", "amd64", v2); err == nil {
		t.Error("an unknown level is accepted")
	}
}
