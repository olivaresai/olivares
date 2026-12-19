// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dialect

import (
	"math"
	"strings"
	"testing"
)

type p21ForeignDialect struct{ Dialect }

func TestRebinderAndPositionalRewriteP21(t *testing.T) {
	t.Parallel()

	// NewRebinder recognizes SQLite and Postgres (value and pointer) and rejects foreign dialects.
	if r, ok := NewRebinder(sqliteDialect{}); !ok || r.positional {
		t.Fatalf("NewRebinder(sqliteDialect) = (%+v, %v), want identity ok=true", r, ok)
	}
	if r, ok := NewRebinder(&sqliteDialect{}); !ok || r.positional {
		t.Fatalf("NewRebinder(&sqliteDialect) = (%+v, %v), want identity ok=true", r, ok)
	}
	if r, ok := NewRebinder(postgresDialect{}); !ok || !r.positional {
		t.Fatalf("NewRebinder(postgresDialect) = (%+v, %v), want positional ok=true", r, ok)
	}
	if r, ok := NewRebinder(&postgresDialect{}); !ok || !r.positional {
		t.Fatalf("NewRebinder(&postgresDialect) = (%+v, %v), want positional ok=true", r, ok)
	}
	if _, ok := NewRebinder(p21ForeignDialect{}); ok {
		t.Fatal("NewRebinder(foreign) = ok=true, want false")
	}

	// Single-fragment and multi-fragment quote-aware rebinding, including escaped quotes split across fragments.
	cases := []struct {
		name      string
		fragments []string
		wantPG    string
	}{
		{
			name:      "plain placeholders",
			fragments: []string{"SELECT * FROM t WHERE a = ? AND b = ?"},
			wantPG:    "SELECT * FROM t WHERE a = $1 AND b = $2",
		},
		{
			name:      "question mark inside literal untouched",
			fragments: []string{"SELECT '?' FROM t WHERE x = ? AND y = 'a''?b' AND z = ?"},
			wantPG:    "SELECT '?' FROM t WHERE x = $1 AND y = 'a''?b' AND z = $2",
		},
		{
			name:      "escaped quote split across fragments",
			fragments: []string{"SELECT 'it'", "'s ?' WHERE a = ?"},
			wantPG:    "SELECT 'it''s ?' WHERE a = $1",
		},
		{
			name:      "literal closed at fragment boundary before placeholder",
			fragments: []string{"WHERE s = 'abc'", " AND x = ?"},
			wantPG:    "WHERE s = 'abc' AND x = $1",
		},
		{
			name:      "double digit placeholders",
			fragments: []string{"VALUES (?,?,?,?,?,?,?,?,?,?,?)"},
			wantPG:    "VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			joined := strings.Join(tc.fragments, "")
			if got := rebindPositional(joined); got != tc.wantPG {
				t.Errorf("rebindPositional(%q) = %q, want %q", joined, got, tc.wantPG)
			}

			// Multi-fragment Len must equal the exact byte length written by Write.
			lenRebinder, _ := NewRebinder(postgresDialect{})
			writeRebinder, _ := NewRebinder(postgresDialect{})
			var totalLen uint64
			var b strings.Builder
			for _, frag := range tc.fragments {
				n, ok := lenRebinder.Len(frag)
				if !ok {
					t.Fatalf("Len(%q) overflowed unexpectedly", frag)
				}
				totalLen += n
				writeRebinder.Write(&b, frag)
			}
			if b.String() != tc.wantPG {
				t.Errorf("Write fragments = %q, want %q", b.String(), tc.wantPG)
			}
			if totalLen != uint64(len(tc.wantPG)) {
				t.Errorf("Len fragments total = %d, want %d", totalLen, len(tc.wantPG))
			}

			// Identity (SQLite) rebinder leaves fragments untouched.
			idLen, _ := NewRebinder(sqliteDialect{})
			idWrite, _ := NewRebinder(sqliteDialect{})
			var idTotal uint64
			var ib strings.Builder
			for _, frag := range tc.fragments {
				n, ok := idLen.Len(frag)
				if !ok {
					t.Fatalf("identity Len(%q) overflowed", frag)
				}
				idTotal += n
				idWrite.Write(&ib, frag)
			}
			if ib.String() != joined || idTotal != uint64(len(joined)) {
				t.Errorf("identity rebinder = (%q, %d), want (%q, %d)", ib.String(), idTotal, joined, len(joined))
			}
		})
	}

	// addLen overflow guard.
	if n, ok := addLen(math.MaxUint64-1, true, 5); ok || n != math.MaxUint64 {
		t.Errorf("addLen overflow = (%d, %v), want (MaxUint64, false)", n, ok)
	}
	if n, ok := addLen(10, false, 1); ok || n != math.MaxUint64 {
		t.Errorf("addLen propagated false = (%d, %v), want (MaxUint64, false)", n, ok)
	}
	if n, ok := addLen(10, true, 5); !ok || n != 15 {
		t.Errorf("addLen normal = (%d, %v), want (15, true)", n, ok)
	}
}

func TestRecordingFrameReleaseDDLP21(t *testing.T) {
	t.Parallel()

	reasons := RecordingFrameReleaseReasons()
	if len(reasons) != 2 || reasons[0] != "retention" || reasons[1] != "request" {
		t.Fatalf("RecordingFrameReleaseReasons() = %v, want [retention request]", reasons)
	}

	if got := AppendOnlyGuardFunction(RecordingFrameTable); got != RecordingFrameGuardFn {
		t.Errorf("AppendOnlyGuardFunction(%q) = %q, want %q", RecordingFrameTable, got, RecordingFrameGuardFn)
	}
	if got := AppendOnlyGuardFunction("audit_events"); got != blockMutationFn {
		t.Errorf("AppendOnlyGuardFunction(audit_events) = %q, want %q", got, blockMutationFn)
	}

	createDDL := RecordingFrameReleaseDDL(false)
	replaceDDL := RecordingFrameReleaseDDL(true)
	if !strings.HasPrefix(createDDL, "CREATE FUNCTION public."+RecordingFrameReleaseFn) {
		t.Errorf("RecordingFrameReleaseDDL(false) unexpected prefix: %s", createDDL[:80])
	}
	if !strings.HasPrefix(replaceDDL, "CREATE OR REPLACE FUNCTION public."+RecordingFrameReleaseFn) {
		t.Errorf("RecordingFrameReleaseDDL(true) unexpected prefix: %s", replaceDDL[:80])
	}
	if !strings.Contains(createDDL, "SECURITY DEFINER") || !strings.Contains(createDDL, "SET search_path = pg_catalog, pg_temp") {
		t.Error("RecordingFrameReleaseDDL missing SECURITY DEFINER or pinned search_path")
	}

	// quoteRoleIdent escaping and RecordingPurgeRoutineStmts.
	if got := quoteRoleIdent(`app"role`); got != `"app""role"` {
		t.Errorf("quoteRoleIdent = %q, want %q", got, `"app""role"`)
	}
	routineStmts := RecordingPurgeRoutineStmts("olivares_app")
	if len(routineStmts) != 4 {
		t.Fatalf("RecordingPurgeRoutineStmts len = %d, want 4", len(routineStmts))
	}
	if !strings.Contains(routineStmts[3], `TO "olivares_app"`) {
		t.Errorf("last routine stmt = %q, want quoted app role", routineStmts[3])
	}

	grants := RecordingPurgeTableGrants()
	if len(grants) != 4 {
		t.Fatalf("RecordingPurgeTableGrants len = %d, want 4", len(grants))
	}
	for _, g := range grants {
		if !strings.Contains(g, RecordingPurgeRole) {
			t.Errorf("grant %q missing purge role %q", g, RecordingPurgeRole)
		}
	}

	pgStmts := (postgresDialect{}).RecordingFrameReleaseStmts()
	if len(pgStmts) < 4 || !strings.Contains(pgStmts[0], "CREATE TABLE "+RecordingFrameReleaseTable) {
		t.Fatalf("postgres RecordingFrameReleaseStmts unexpected: len=%d", len(pgStmts))
	}
	if pgStmts[len(pgStmts)-1] != RecordingFrameGuardDDL {
		t.Error("postgres RecordingFrameReleaseStmts last statement must be RecordingFrameGuardDDL")
	}

	sqStmts := (sqliteDialect{}).RecordingFrameReleaseStmts()
	if len(sqStmts) < 4 || !strings.Contains(sqStmts[0], "CREATE TABLE "+RecordingFrameReleaseTable) {
		t.Fatalf("sqlite RecordingFrameReleaseStmts unexpected: len=%d", len(sqStmts))
	}

	legacy := SQLiteRecordingFrameNoDeleteLegacy()
	released := SQLiteRecordingFrameNoDelete()
	if !strings.Contains(legacy, RecordingFrameTable+"_no_delete") {
		t.Errorf("SQLiteRecordingFrameNoDeleteLegacy missing trigger name: %q", legacy)
	}
	if !strings.Contains(released, RecordingFrameReleaseTable) || !strings.Contains(released, "tenant scope violation") {
		t.Errorf("SQLiteRecordingFrameNoDelete missing release or tenant scope check: %q", released)
	}
}

func TestGuardShapeAndEventFenceP21(t *testing.T) {
	t.Parallel()

	shapes := GuardControlPlaneShapePostgres()
	if len(shapes) != 3 {
		t.Fatalf("GuardControlPlaneShapePostgres len = %d, want 3", len(shapes))
	}
	wantRelations := []string{GuardGateEventsTable, GuardInventoryEventsTable, GuardReceiptsTable}
	for i, s := range shapes {
		if s.Relation != wantRelations[i] {
			t.Errorf("shapes[%d].Relation = %q, want %q", i, s.Relation, wantRelations[i])
		}
		if s.PrimaryKey == "" || len(s.UniqueKeys) == 0 || len(s.Columns) == 0 || len(s.Checks) == 0 {
			t.Errorf("shapes[%d] (%s) has incomplete structural declaration", i, s.Relation)
		}
		if s.UniqueKeys[0] != s.PrimaryKey {
			t.Errorf("shapes[%d] (%s) first unique key %q != primary key %q", i, s.Relation, s.UniqueKeys[0], s.PrimaryKey)
		}
	}

	events := GuardEventFenceEvents()
	if len(events) != 2 || events[GuardEventFenceDropTrigger] != "sql_drop" || events[GuardEventFenceEndTrigger] != "ddl_command_end" {
		t.Fatalf("GuardEventFenceEvents() = %v, want sql_drop and ddl_command_end", events)
	}

	stmts := GuardEventFenceStmts()
	if len(stmts) != 6 {
		t.Fatalf("GuardEventFenceStmts len = %d, want 6", len(stmts))
	}
	if !strings.Contains(stmts[0], GuardEventFenceHandlerFn) {
		t.Errorf("stmts[0] missing handler function name: %s", stmts[0])
	}
	if !strings.Contains(stmts[2], "ENABLE ALWAYS") || !strings.Contains(stmts[4], "ENABLE ALWAYS") {
		t.Error("GuardEventFenceStmts must enable both event triggers ALWAYS")
	}
	if !strings.Contains(stmts[5], "OWNER TO CURRENT_USER") {
		t.Errorf("stmts[5] = %q, want OWNER TO CURRENT_USER convergence", stmts[5])
	}

	if !strings.Contains(GuardEventFenceHandlerBody, RecordingFrameGuardFn) {
		t.Error("current GuardEventFenceHandlerBody must watch RecordingFrameGuardFn")
	}
	if strings.Contains(GuardEventFencePreviousHandlerBody, RecordingFrameGuardFn) {
		t.Error("previous GuardEventFencePreviousHandlerBody must not contain RecordingFrameGuardFn")
	}
}
