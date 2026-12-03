// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// TestLastActivityNeverGoesBackwards is the MANDATORY witness for K2 decision 2.
//
// A frame's stamp is taken ON RECEIPT (`runtime_bridge.go:33`), not when it is written. As soon as
// an effect is DEFERRED —which is what option 4 does during the reservation window— another write
// fits between those two instants: the reservation transition sets a newer stamp
// (`runtime.go:719`, `:960`) and the deferred flush would overwrite it with the old one.
//
// ⇒ `last_activity_at` GOES BACKWARDS and the run looks IDLE too early. An inactivity sweep that
// reads that row can kill a session that is alive.
//
// ⛔ THIS DEFECT WAS FOUND BY A CROSS-CHECK AGAINST THE DESIGN NOTE, BEFORE THE CODE EXISTED —
// and that is why the decision was made before writing it instead of being discovered afterwards.
func TestLastActivityNeverGoesBackwards(t *testing.T) {
	t.Parallel()

	newer := model.NewTimestamp(time.Date(2026, 8, 25, 12, 0, 30, 0, time.UTC)).String()
	older := model.NewTimestamp(time.Date(2026, 8, 25, 12, 0, 10, 0, time.UTC)).String()

	for _, row := range []struct {
		name        string
		inRow       string
		flushWrites string
		want        string
	}{
		{"the flush brings an OLD stamp -> the row keeps the newer one",
			newer, older, newer},
		{"the flush brings a NEWER one -> it advances, which is normal",
			older, newer, newer},
		{"equal -> stays the same",
			newer, newer, newer},
		{"the row had no stamp -> whatever the flush writes is accepted",
			"", older, older},
	} {
		t.Run(row.name, func(t *testing.T) {
			rec := model.Record{}
			if row.inRow != "" {
				rec[colLastActivityAt] = row.inRow
			}
			before := rec.String(colLastActivityAt)
			rec[colLastActivityAt] = row.flushWrites // what fn(rec) does
			conservaElSelloMasNuevo(rec, before)
			if got := rec.String(colLastActivityAt); got != row.want {
				t.Fatalf("last_activity_at = %q, want %q.\n"+
					"  A stamp that GOES BACKWARDS makes the run look idle too early, "+
					"and an inactivity sweep can kill a live session.", got, row.want)
			}
		})
	}
}

// TestTheMonotonicStampDoesNotGuessWhenItCannotCompare — the control for the THIRD answer.
//
// If a stamp is unreadable, `max` cannot decide. The right answer is NOT to invent an order: it
// is to leave what the caller wrote, which is the previous behavior. A `max` that guesses between
// two incomparable stamps would be worse than not having one.
func TestTheMonotonicStampDoesNotGuessWhenItCannotCompare(t *testing.T) {
	t.Parallel()
	rec := model.Record{colLastActivityAt: "this-is-not-a-stamp"}
	before := rec.String(colLastActivityAt)
	newer := model.NewTimestamp(time.Date(2026, 8, 25, 12, 0, 0, 0, time.UTC)).String()
	rec[colLastActivityAt] = newer
	conservaElSelloMasNuevo(rec, before)
	if got := rec.String(colLastActivityAt); got != newer {
		t.Fatalf("with an unreadable stamp it returned %q: what cannot be read cannot be "+
			"ordered, so what the caller wrote is left in place instead of inventing an order", got)
	}
}
