// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// A row from before the quarantine had a column of its own says why in the reason of its block.
func TestQuarantineOfReadsRowsFromBeforeItsColumn(t *testing.T) {
	const byRule = "guardian rule 'contain' quarantine (data_exfil_attempt)"
	for _, tc := range []struct {
		name string
		row  model.Record
		want string
	}{
		{"its column", model.Record{colNHIQuarantine: byRule, colNHIEnforce: enforceMonitor}, byRule},
		{"a rule, before the column", model.Record{colNHIEnforce: enforceBlocked, colNHIEnforceWhy: byRule}, byRule},
		{"an outside revocation, before the column", model.Record{colNHIEnforce: enforceBlocked, colNHIEnforceWhy: quarantineRevokedOutside}, quarantineRevokedOutside},
		{"a stale credential", model.Record{colNHIEnforce: enforceBlocked, colNHIEnforceWhy: "stale credential (critical — immediate block)"}, ""},
		{"an offboarding", model.Record{colNHIEnforce: enforceBlocked, colNHIEnforceWhy: "offboarded (soft-delete)", colNHIOffboard: offboardSoft}, ""},
		{"not blocked", model.Record{colNHIEnforce: enforceMonitor, colNHIEnforceWhy: byRule}, ""},
	} {
		if got := quarantineOf(tc.row); got != tc.want {
			t.Errorf("%s: quarantined for %q, want %q", tc.name, got, tc.want)
		}
	}
}

// A quarantine gathers its reasons, so that the person who lifts it sees each one, and has a bound.
func TestAQuarantineGathersItsReasons(t *testing.T) {
	const byRule = "guardian rule 'contain' quarantine (data_exfil_attempt)"
	rec := newLifecycleRecord("nhi:a", "vault", "")
	if !quarantine(rec, byRule) || quarantine(rec, byRule) {
		t.Fatal("the first reason must change the row, and the same reason again must not")
	}
	if !quarantine(rec, quarantineRevokedOutside) {
		t.Fatal("a second reason must change the row")
	}
	want := byRule + "; " + quarantineRevokedOutside
	if got := quarantineOf(rec); got != want || rec.String(colNHIEnforce) != enforceBlocked || rec.String(colNHIEnforceWhy) != want {
		t.Fatalf("quarantined for %q, enforcement %q for %q; want %q in both", got, rec.String(colNHIEnforce), rec.String(colNHIEnforceWhy), want)
	}
	if quarantine(rec, strings.Repeat("x", maxQuarantineLen)) || quarantineOf(rec) != want {
		t.Fatalf("a reason past the bound changed the row: %q", quarantineOf(rec))
	}
}
