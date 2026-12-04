// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package model

import "time"

// RefusalTally is how many refusals one enforcement point made on one UTC day for one
// organization (or for calls that named none): the count
// the security posture reads for a point that keeps no ledger record per refusal (the
// inference proxy, the A2A gate). One row per point, day and organization, incremented in
// place.
type RefusalTally struct {
	BaseFields
	// Point is the enforcement point's id (inference_proxy, a2a_gate).
	Point string
	// Day is the UTC day of the refusals, as RefusalDay writes it.
	Day string
	// Organization is the organization the refused calls named; zero for the refusals of
	// calls that named none (no valid credential). An organization's administrator reads
	// only that organization's tallies; the ones without an organization are the
	// deployment administrator's.
	Organization TenantID
	// Refusals is how many refusals the point made that day: at least one.
	Refusals int64
}

// RefusalDay is the UTC day of t as a tally names it (2006-01-02).
func RefusalDay(t time.Time) string { return t.UTC().Format(time.DateOnly) }
