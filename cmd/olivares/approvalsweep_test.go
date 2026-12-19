// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"testing"
	"time"
)

func TestApprovalSweepIntervalEnv(t *testing.T) {
	log := discardLog()
	cases := []struct {
		raw  string
		want time.Duration
		ok   bool
	}{
		{"", defaultApprovalSweepInterval, true},
		{"45s", 45 * time.Second, true},
		{" 2m ", 2 * time.Minute, true},
		{"0", 0, false},
		{"0s", 0, false},
		{"garbage", defaultApprovalSweepInterval, true},
		{"-5s", defaultApprovalSweepInterval, true},
	}
	for _, c := range cases {
		got, ok := approvalSweepInterval(c.raw, log)
		if ok != c.ok || (ok && got != c.want) {
			t.Fatalf("approvalSweepInterval(%q) = (%v, %v), want (%v, %v)", c.raw, got, ok, c.want, c.ok)
		}
	}
}
