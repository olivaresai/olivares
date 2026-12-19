// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dialect

import (
	"strings"
	"testing"
)

func TestDRCoordinationObjectsAndStringCoverage(t *testing.T) {
	objs := DRCoordinationObjects()
	if len(objs) < 4 {
		t.Fatalf("expected at least 4 coordination objects, got %d", len(objs))
	}
	if got := objs[0].String(); got != "TABLE "+EngineSchema+"."+DRRestoreControlTable {
		t.Fatalf("objs[0].String() = %q", got)
	}
	if got := objs[1].String(); got != "TABLE DATA "+EngineSchema+"."+DRRestoreControlTable {
		t.Fatalf("objs[1].String() = %q", got)
	}
	if got := objs[2].String(); got != "CONSTRAINT "+EngineSchema+"."+DRRestoreControlTable+" "+DRRestoreControlTable+"_pkey" {
		t.Fatalf("objs[2].String() = %q", got)
	}
	for i := 3; i < len(objs); i++ {
		if objs[i].Kind != DRCoordinationConstraint || objs[i].Parent != DRRestoreControlTable {
			t.Fatalf("unexpected check object at %d: %+v", i, objs[i])
		}
		if !strings.HasPrefix(objs[i].String(), "CONSTRAINT "+EngineSchema+"."+DRRestoreControlTable+" ") {
			t.Fatalf("unexpected constraint string: %q", objs[i].String())
		}
	}

	cols := DRRestoreControlColumns()
	if len(cols) != 12 {
		t.Fatalf("DRRestoreControlColumns() len = %d, want 12", len(cols))
	}
	for i, c := range cols {
		if c.Position != i+1 {
			t.Fatalf("col %q position = %d, want %d", c.Name, c.Position, i+1)
		}
		if c.Name == "" || c.Type == "" {
			t.Fatalf("col %d has empty name or type: %+v", i, c)
		}
	}
	if cols[0].Name != "control_key" || !cols[0].NotNull {
		t.Fatalf("unexpected first column: %+v", cols[0])
	}
	if cols[9].Name != "keyset_sha256" || cols[9].NotNull {
		t.Fatalf("expected nullable keyset_sha256, got %+v", cols[9])
	}
}

func TestPostgresDRRestoreControlDDLAndACLCoverage(t *testing.T) {
	ddl := PostgresDRRestoreControlDDL()
	if !strings.Contains(ddl, DRRestoreControlTable) {
		t.Fatalf("DDL missing table %q", DRRestoreControlTable)
	}
	if strings.Contains(strings.ToUpper(ddl), "SERIAL") || strings.Contains(strings.ToUpper(ddl), "SEQUENCE") {
		t.Fatalf("DR restore control DDL must not define sequences: %s", ddl)
	}

	if stmts := PostgresDRRestoreControlACLStmts("   "); stmts != nil {
		t.Fatalf("expected nil for blank role, got %v", stmts)
	}
	stmts := PostgresDRRestoreControlACLStmts("olivares_app")
	if len(stmts) != 2 {
		t.Fatalf("expected 2 ACL statements, got %d", len(stmts))
	}
	if !strings.Contains(stmts[0], "GRANT SELECT ON "+EngineSchema+"."+DRRestoreControlTable) {
		t.Fatalf("first ACL statement missing GRANT SELECT: %s", stmts[0])
	}
	if strings.Contains(stmts[0], "TO PUBLIC") {
		t.Fatalf("DR restore control must never grant to PUBLIC: %s", stmts[0])
	}
	if !strings.Contains(stmts[1], DRRestoreControlTable) {
		t.Fatalf("second ACL statement missing table name: %s", stmts[1])
	}
}

func TestGuardEventFenceEventsAndStmtsCoverage(t *testing.T) {
	events := GuardEventFenceEvents()
	if len(events) != 2 {
		t.Fatalf("GuardEventFenceEvents() len = %d, want 2", len(events))
	}
	if events[GuardEventFenceDropTrigger] != "sql_drop" {
		t.Fatalf("drop trigger event = %q, want sql_drop", events[GuardEventFenceDropTrigger])
	}
	if events[GuardEventFenceEndTrigger] != "ddl_command_end" {
		t.Fatalf("end trigger event = %q, want ddl_command_end", events[GuardEventFenceEndTrigger])
	}

	stmts := GuardEventFenceStmts()
	if len(stmts) != 6 {
		t.Fatalf("GuardEventFenceStmts() len = %d, want 6", len(stmts))
	}
	if !strings.Contains(stmts[0], "CREATE OR REPLACE FUNCTION "+EngineSchema+"."+GuardEventFenceHandlerFn) {
		t.Fatalf("stmt[0] unexpected: %s", stmts[0])
	}
	if !strings.Contains(stmts[1], "CREATE EVENT TRIGGER "+GuardEventFenceDropTrigger+" ON sql_drop") {
		t.Fatalf("stmt[1] unexpected: %s", stmts[1])
	}
	if stmts[2] != "ALTER EVENT TRIGGER "+GuardEventFenceDropTrigger+" ENABLE ALWAYS" {
		t.Fatalf("stmt[2] = %q", stmts[2])
	}
	if !strings.Contains(stmts[3], "CREATE EVENT TRIGGER "+GuardEventFenceEndTrigger+" ON ddl_command_end") {
		t.Fatalf("stmt[3] unexpected: %s", stmts[3])
	}
	if stmts[4] != "ALTER EVENT TRIGGER "+GuardEventFenceEndTrigger+" ENABLE ALWAYS" {
		t.Fatalf("stmt[4] = %q", stmts[4])
	}
	if stmts[5] != "ALTER FUNCTION "+EngineSchema+"."+GuardEventFenceHandlerFn+"() OWNER TO CURRENT_USER" {
		t.Fatalf("stmt[5] = %q", stmts[5])
	}
}

func TestRecordingFrameReleaseHelpersCoverage(t *testing.T) {
	reasons := RecordingFrameReleaseReasons()
	if len(reasons) != 2 || reasons[0] != "retention" || reasons[1] != "request" {
		t.Fatalf("RecordingFrameReleaseReasons() = %v", reasons)
	}

	if got := AppendOnlyGuardFunction(RecordingFrameTable); got != RecordingFrameGuardFn {
		t.Fatalf("AppendOnlyGuardFunction(frame) = %q, want %q", got, RecordingFrameGuardFn)
	}
	if got := AppendOnlyGuardFunction("audit_events"); got != blockMutationFn {
		t.Fatalf("AppendOnlyGuardFunction(other) = %q, want %q", got, blockMutationFn)
	}

	createDDL := RecordingFrameReleaseDDL(false)
	if !strings.HasPrefix(createDDL, "CREATE FUNCTION public."+RecordingFrameReleaseFn) {
		t.Fatalf("RecordingFrameReleaseDDL(false) unexpected prefix: %s", createDDL)
	}
	replaceDDL := RecordingFrameReleaseDDL(true)
	if !strings.HasPrefix(replaceDDL, "CREATE OR REPLACE FUNCTION public."+RecordingFrameReleaseFn) {
		t.Fatalf("RecordingFrameReleaseDDL(true) unexpected prefix: %s", replaceDDL)
	}

	if got := quoteRoleIdent(`app"role`); got != `"app""role"` {
		t.Fatalf("quoteRoleIdent = %q", got)
	}

	routineStmts := RecordingPurgeRoutineStmts("olivares_app")
	if len(routineStmts) != 4 {
		t.Fatalf("RecordingPurgeRoutineStmts len = %d, want 4", len(routineStmts))
	}
	if !strings.HasSuffix(routineStmts[3], `TO "olivares_app"`) {
		t.Fatalf("routineStmts[3] = %q", routineStmts[3])
	}

	grants := RecordingPurgeTableGrants()
	if len(grants) != 4 {
		t.Fatalf("RecordingPurgeTableGrants len = %d, want 4", len(grants))
	}
	for _, g := range grants {
		if !strings.Contains(g, "TO "+RecordingPurgeRole) {
			t.Fatalf("grant missing purge role: %q", g)
		}
	}
}

func TestRecordingFrameReleaseDialectStmtsCoverage(t *testing.T) {
	pgStmts := (postgresDialect{}).RecordingFrameReleaseStmts()
	if len(pgStmts) == 0 || !strings.Contains(pgStmts[0], "CREATE TABLE "+RecordingFrameReleaseTable) {
		t.Fatalf("postgres RecordingFrameReleaseStmts unexpected: %v", pgStmts)
	}
	if pgStmts[len(pgStmts)-1] != RecordingFrameGuardDDL {
		t.Fatalf("expected RecordingFrameGuardDDL last, got %q", pgStmts[len(pgStmts)-1])
	}

	sqStmts := (sqliteDialect{}).RecordingFrameReleaseStmts()
	if len(sqStmts) == 0 || !strings.Contains(sqStmts[0], "CREATE TABLE "+RecordingFrameReleaseTable) {
		t.Fatalf("sqlite RecordingFrameReleaseStmts unexpected: %v", sqStmts)
	}

	legacy := SQLiteRecordingFrameNoDeleteLegacy()
	if !strings.Contains(legacy, RecordingFrameTable+"_no_delete") {
		t.Fatalf("legacy trigger unexpected: %q", legacy)
	}
	released := SQLiteRecordingFrameNoDelete()
	if !strings.Contains(released, RecordingFrameReleaseTable) || !strings.Contains(released, "tenant scope violation") {
		t.Fatalf("released delete trigger unexpected: %q", released)
	}
}
