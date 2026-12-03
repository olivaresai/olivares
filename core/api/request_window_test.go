// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"testing"
	"time"
)

// TestRequestWindowFigures: requests per minute is the average of the last five
// complete minutes; availability is the share of the last 24 hours' requests
// answered without a server error; both say how much of the window this process has
// measured, and minutes older than a day leave it.
func TestRequestWindowFigures(t *testing.T) {
	var w requestWindow
	t0 := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	for i := 0; i < 10; i++ {
		w.add(t0, i == 0) // one server error in the first minute
	}
	for m := 1; m <= 4; m++ {
		for i := 0; i < 6; i++ {
			w.add(t0.Add(time.Duration(m)*time.Minute), false)
		}
	}
	now := t0.Add(5*time.Minute + 30*time.Second)
	for i := 0; i < 3; i++ {
		w.add(now, false)
	}

	f := w.figures(now)
	if f.RequestsPerMinute != 34.0/5 {
		t.Fatalf("requests per minute = %v, want 34/5 (the five complete minutes)", f.RequestsPerMinute)
	}
	if f.Availability == nil || *f.Availability != 36.0/37 {
		t.Fatalf("availability = %v, want 36/37", f.Availability)
	}
	if f.WindowMinutes != 6 {
		t.Fatalf("window = %d minutes, want 6 measured so far", f.WindowMinutes)
	}

	later := now.Add(25 * time.Hour)
	f = w.figures(later)
	if f.Availability != nil || f.RequestsPerMinute != 0 || f.WindowMinutes != 1440 {
		t.Fatalf("a day later = %+v, want no availability, 0 per minute, the full 1440-minute window", f)
	}
}
