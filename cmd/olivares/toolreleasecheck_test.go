// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"testing"
	"time"
)

// releaseRefresher records whether boot started the background release check.
type releaseRefresher struct{ started []time.Duration }

func (r *releaseRefresher) StartNewestReleaseRefresh(every time.Duration) {
	r.started = append(r.started, every)
}

// The check of each installed tool's newest release reaches the vendors' release
// channels, so it is an opt-in: unset, false or unparsable, nothing starts and no
// release channel is asked; on, it starts once on a served, writable engine only.
func TestToolReleaseCheckIsOptIn(t *testing.T) {
	for _, tc := range []struct {
		name     string
		value    string
		serve    bool
		readOnly bool
		want     bool
	}{
		{"unset", "", true, false, false},
		{"off", "false", true, false, false},
		{"unparsable", "yes please", true, false, false},
		{"on", "true", true, false, true},
		{"on as 1", "1", true, false, true},
		{"on, not serving", "true", false, false, false},
		{"on, read-only", "true", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &releaseRefresher{}
			getenv := func(key string) string {
				if key == envToolReleaseCheck {
					return tc.value
				}
				return ""
			}
			got := startToolReleaseCheck(r, getenv, tc.serve, tc.readOnly)
			if got != tc.want || (len(r.started) == 1) != tc.want {
				t.Fatalf("started=%v (calls %v), want %v", got, r.started, tc.want)
			}
		})
	}
}
