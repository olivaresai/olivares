// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package egress

import (
	"encoding/binary"
	"net/netip"
	"testing"

	"golang.org/x/sys/unix"
)

func TestRouteProhibitRulePrefAndHelpersCoverage(t *testing.T) {
	if rulePrefSingle >= rulePrefSession || rulePrefSession >= rulePrefNetwork || rulePrefNetwork >= rulePrefEverywhere {
		t.Fatalf("unexpected FIB rule priority order: single=%d session=%d network=%d everywhere=%d",
			rulePrefSingle, rulePrefSession, rulePrefNetwork, rulePrefEverywhere)
	}
	if sessionAllowance.port != 53 || sessionAllowance.prefix.Bits() != 32 {
		t.Fatalf("sessionAllowance = %+v, want /32 port 53", sessionAllowance)
	}

	prefCases := []struct {
		prefix string
		want   uint32
	}{
		{"169.254.169.254/32", rulePrefSingle},
		{"fd00:ec2::254/128", rulePrefSingle},
		{"169.254.0.0/16", rulePrefNetwork},
		{"fe80::/10", rulePrefNetwork},
		{"172.17.0.0/16", rulePrefNetwork},
		{"fd00::/8", rulePrefNetwork},
		{"0.0.0.0/0", rulePrefEverywhere},
		{"::/0", rulePrefEverywhere},
	}
	for _, tc := range prefCases {
		p := netip.MustParsePrefix(tc.prefix)
		if got := rulePref(p); got != tc.want {
			t.Errorf("rulePref(%s) = %d, want %d", tc.prefix, got, tc.want)
		}
	}

	alignCases := []struct {
		in   int
		want int
	}{
		{0, 0},
		{1, unix.RTA_ALIGNTO},
		{unix.RTA_ALIGNTO - 1, unix.RTA_ALIGNTO},
		{unix.RTA_ALIGNTO, unix.RTA_ALIGNTO},
		{unix.RTA_ALIGNTO + 1, 2 * unix.RTA_ALIGNTO},
	}
	for _, tc := range alignCases {
		if got := rtaAlign(tc.in); got != tc.want {
			t.Errorf("rtaAlign(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}

	for _, v := range []uint32{0, 1, 100, 400, 0xdeadbeef} {
		b := u32(v)
		if len(b) != 4 || binary.NativeEndian.Uint32(b) != v {
			t.Errorf("u32(%#x) round-trip failed: %x", v, b)
		}
	}
}
