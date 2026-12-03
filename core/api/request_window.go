// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"sync"
	"time"
)

// requestWindowMinutes is the trailing window of the installation's availability.
const requestWindowMinutes = 24 * 60

// requestRateMinutes is how many complete minutes requests per minute averages.
const requestRateMinutes = 5

// requestWindow counts the requests this process answered, per minute, over the last
// day: how many, and how many with a server error (5xx). It is what the Status page's
// installation figures read; the Prometheus counters stay the record for scrapers.
type requestWindow struct {
	mu      sync.Mutex
	started int64 // the first minute counted (unix minutes); 0 before any request
	minutes [requestWindowMinutes]minuteCount
}

type minuteCount struct {
	minute        int64
	total, failed int64
}

// add counts one request answered at at; failed marks a server error.
func (w *requestWindow) add(at time.Time, failed bool) {
	m := at.Unix() / 60
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.started == 0 {
		w.started = m
	}
	b := &w.minutes[m%requestWindowMinutes]
	if b.minute != m {
		*b = minuteCount{minute: m}
	}
	b.total++
	if failed {
		b.failed++
	}
}

// installationFigures are the installation's own figures for the Status page.
type installationFigures struct {
	// RequestsPerMinute averages the last five complete minutes (fewer while the
	// process has not run that long).
	RequestsPerMinute float64 `json:"requests_per_minute"`
	// Availability is the share of the window's requests answered without a server
	// error; absent when the window holds none.
	Availability *float64 `json:"availability,omitempty"`
	// WindowMinutes is how much of the 24-hour window this process has measured.
	WindowMinutes int `json:"window_minutes"`
	// QueuedEvents is how many events wait for their handlers now; absent where the
	// engine has no bus to read.
	QueuedEvents *int `json:"queued_events,omitempty"`
}

// figures reads the window at now.
func (w *requestWindow) figures(now time.Time) installationFigures {
	cur := now.Unix() / 60
	w.mu.Lock()
	defer w.mu.Unlock()
	var out installationFigures
	if w.started == 0 {
		return out
	}
	count := func(m int64) minuteCount {
		if m < 0 {
			return minuteCount{}
		}
		if b := w.minutes[m%requestWindowMinutes]; b.minute == m {
			return b
		}
		return minuteCount{}
	}
	complete := min(cur-w.started, requestRateMinutes)
	if complete > 0 {
		var n int64
		for m := cur - complete; m < cur; m++ {
			n += count(m).total
		}
		out.RequestsPerMinute = float64(n) / float64(complete)
	}
	var total, failed int64
	for m := cur - requestWindowMinutes + 1; m <= cur; m++ {
		b := count(m)
		total += b.total
		failed += b.failed
	}
	if total > 0 {
		a := float64(total-failed) / float64(total)
		out.Availability = &a
	}
	out.WindowMinutes = int(min(cur-w.started+1, requestWindowMinutes))
	return out
}
