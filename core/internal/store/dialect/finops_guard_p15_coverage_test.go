// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dialect

import (
	"slices"
	"strings"
	"testing"
)

func TestFinOpsCustodyControlTablesAndConstantsP15(t *testing.T) {
	t.Parallel()

	tables := FinOpsCustodyControlTables()
	want := []string{
		ControlCustodyEnrollmentTable,
		ControlCustodyProofTable,
		ControlCustodyTransitionTable,
	}
	if !slices.Equal(tables, want) {
		t.Fatalf("FinOpsCustodyControlTables() = %v, want %v", tables, want)
	}
	if !slices.IsSorted(tables) {
		t.Fatalf("FinOpsCustodyControlTables() must be sorted: %v", tables)
	}

	// Verify fresh slice returned on every call.
	tables[0] = "mutated"
	if FinOpsCustodyControlTables()[0] != ControlCustodyEnrollmentTable {
		t.Fatalf("FinOpsCustodyControlTables() returned aliased slice")
	}

	if FinOpsCustodyDomain != "finops.policy_recovery.v1" {
		t.Fatalf("FinOpsCustodyDomain = %q, want finops.policy_recovery.v1", FinOpsCustodyDomain)
	}
	if PostgresCustodyGuardFunction != postgresCustodyGuardFn || PostgresCustodyGuardFunction == "" {
		t.Fatalf("PostgresCustodyGuardFunction = %q, want %q", PostgresCustodyGuardFunction, postgresCustodyGuardFn)
	}
	if got := pgCustodyRel(ControlCustodyEnrollmentTable); got != EngineSchema+"."+ControlCustodyEnrollmentTable {
		t.Fatalf("pgCustodyRel = %q, want %q", got, EngineSchema+"."+ControlCustodyEnrollmentTable)
	}
	if got := sqliteCustodyRel(ControlCustodyEnrollmentTable); got != "main."+ControlCustodyEnrollmentTable {
		t.Fatalf("sqliteCustodyRel = %q, want main.%s", got, ControlCustodyEnrollmentTable)
	}

	guardTables := GuardControlPlaneTables()
	for _, ct := range want {
		if slices.Contains(guardTables, ct) {
			t.Fatalf("custody table %q must not overlap GuardControlPlaneTables()", ct)
		}
	}
}

func TestFinOpsCustodyPredicatesSQLiteAndPostgresP15(t *testing.T) {
	t.Parallel()

	pg := finOpsCustodyPredicates{sqlite: false}
	sq := finOpsCustodyPredicates{sqlite: true}

	tests := []struct {
		name string
		got  string
		want string
	}{
		{"pg reqInt", pg.reqInt("revision", 1, 128), "revision BETWEEN 1 AND 128"},
		{"sq reqInt", sq.reqInt("revision", 1, 128), "typeof(revision) = 'integer' AND revision BETWEEN 1 AND 128"},
		{"pg nullInt", pg.nullInt("from_highest", 1, 32), "from_highest IS NULL OR from_highest BETWEEN 1 AND 32"},
		{"sq nullInt", sq.nullInt("from_highest", 1, 32), "from_highest IS NULL OR (typeof(from_highest) = 'integer' AND from_highest BETWEEN 1 AND 32)"},
		{"pg reqText", pg.reqText("state", "state = 'active'"), "state = 'active'"},
		{"sq reqText", sq.reqText("state", "state = 'active'"), "typeof(state) = 'text' AND state = 'active'"},
		{"pg nullText", pg.nullText("from_state", "from_state = 'enrolling'"), "from_state IS NULL OR from_state = 'enrolling'"},
		{"sq nullText", sq.nullText("from_state", "from_state = 'enrolling'"), "from_state IS NULL OR (typeof(from_state) = 'text' AND from_state = 'enrolling')"},
		{"pg reqBlob", pg.reqBlob("proof_nonce", 12), "pg_catalog.octet_length(proof_nonce) = 12"},
		{"sq reqBlob", sq.reqBlob("proof_nonce", 12), "typeof(proof_nonce) = 'blob' AND length(proof_nonce) = 12"},
		{"pg reqBytes", pg.reqBytes("actor", 1, 256), "pg_catalog.octet_length(actor) BETWEEN 1 AND 256"},
		{"sq reqBytes", sq.reqBytes("actor", 1, 256), "typeof(actor) = 'text' AND length(CAST(actor AS BLOB)) BETWEEN 1 AND 256"},
		{"pg reqTimestamp", pg.reqTimestamp("created_at"), ""},
		{"sq reqTimestamp", sq.reqTimestamp("created_at"), "typeof(created_at) = 'text'"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.got != tc.want {
				t.Fatalf("got %q, want %q", tc.got, tc.want)
			}
		})
	}

	pgUUID := pg.instanceID("custody_instance_id")
	if !strings.Contains(pgUUID, "OPERATOR(pg_catalog.~)") || !strings.Contains(pgUUID, "[89ab]") {
		t.Fatalf("unexpected postgres instanceID predicate: %q", pgUUID)
	}
	sqUUID := sq.instanceID("custody_instance_id")
	for _, wantSub := range []string{"typeof(custody_instance_id) = 'text'", "length(custody_instance_id) = 36", "length(CAST(custody_instance_id AS BLOB)) = 36", "GLOB"} {
		if !strings.Contains(sqUUID, wantSub) {
			t.Fatalf("sqlite instanceID predicate missing %q: %q", wantSub, sqUUID)
		}
	}

	pgKey := pg.keyRef("custody_key_ref")
	if !strings.Contains(pgKey, "OPERATOR(pg_catalog.~)") || !strings.Contains(pgKey, "^kr1_[a-z2-7]{26}$") {
		t.Fatalf("unexpected postgres keyRef predicate: %q", pgKey)
	}
	sqKey := sq.keyRef("custody_key_ref")
	for _, wantSub := range []string{"typeof(custody_key_ref) = 'text'", "length(custody_key_ref) = 30", "length(CAST(custody_key_ref AS BLOB)) = 30", "substr(custody_key_ref, 1, 4) = 'kr1_'", "NOT GLOB '*[^a-z2-7]*'"} {
		if !strings.Contains(sqKey, wantSub) {
			t.Fatalf("sqlite keyRef predicate missing %q: %q", wantSub, sqKey)
		}
	}
}

func TestFinOpsCustodyTransitionAndCoherenceChecksP15(t *testing.T) {
	t.Parallel()

	rowCheck := finOpsCustodyTransitionRowCheck()
	transitions := []string{
		"begin_enrollment",
		"confirm_enrollment",
		"abandon",
		"activate",
		"add_generation",
		"confirm_generation",
		"select_generation",
	}
	for _, tr := range transitions {
		needle := "transition = '" + tr + "'"
		if !strings.Contains(rowCheck, needle) {
			t.Fatalf("finOpsCustodyTransitionRowCheck() missing transition %q", tr)
		}
	}

	for _, col := range []string{"from_state IS NULL", "from_highest IS NULL", "from_confirmed IS NULL", "from_active IS NULL", "to_revision = 1"} {
		if !strings.Contains(finOpsCustodyRevisionOneImageCheck, col) {
			t.Fatalf("finOpsCustodyRevisionOneImageCheck missing %q", col)
		}
	}

	for _, st := range []string{"enrolling", "enrolled", "active", "abandoned"} {
		if !strings.Contains(finOpsCustodyHeadCoherenceCheck, "state = '"+st+"'") {
			t.Fatalf("finOpsCustodyHeadCoherenceCheck missing state %q", st)
		}
	}
}

func TestFinOpsCustodyControlStmtsPostgresAndSQLiteP15(t *testing.T) {
	t.Parallel()

	pgStmts := (postgresDialect{}).FinOpsCustodyControlStmts()
	sqStmts := (sqliteDialect{}).FinOpsCustodyControlStmts()

	if len(pgStmts) == 0 || len(sqStmts) == 0 {
		t.Fatalf("expected non-empty custody statements: pg=%d sq=%d", len(pgStmts), len(sqStmts))
	}

	pgAll := strings.Join(pgStmts, "\n")
	sqAll := strings.Join(sqStmts, "\n")

	for _, tbl := range FinOpsCustodyControlTables() {
		if !strings.Contains(pgAll, "CREATE TABLE "+tbl) {
			t.Fatalf("postgres custody DDL missing CREATE TABLE %s", tbl)
		}
		if !strings.Contains(sqAll, "CREATE TABLE "+tbl) {
			t.Fatalf("sqlite custody DDL missing CREATE TABLE %s", tbl)
		}
	}

	if strings.Contains(pgAll, "CREATE OR REPLACE FUNCTION") {
		t.Fatalf("postgres custody DDL must use plain CREATE FUNCTION, not CREATE OR REPLACE FUNCTION")
	}
	for _, wantSub := range []string{
		ControlCustodyEnrollmentTable + "_one_live",
		PostgresCustodyGuardFunction,
		"ENABLE ALWAYS TRIGGER",
		"REVOKE ALL",
	} {
		if !strings.Contains(pgAll, wantSub) {
			t.Fatalf("postgres custody DDL missing %q", wantSub)
		}
	}

	for _, wantSub := range []string{
		ControlCustodyEnrollmentTable + "_one_live",
		"CREATE TRIGGER",
		"main." + ControlCustodyEnrollmentTable,
		"main." + ControlCustodyProofTable,
		"main." + ControlCustodyTransitionTable,
	} {
		if !strings.Contains(sqAll, wantSub) {
			t.Fatalf("sqlite custody DDL missing %q", wantSub)
		}
	}
}

func TestGuardControlPlaneStmtsAndShapePostgresP15(t *testing.T) {
	t.Parallel()

	tables := GuardControlPlaneTables()
	wantTables := []string{
		GuardGateEventsTable,
		GuardInventoryEventsTable,
		GuardReceiptsTable,
	}
	if !slices.Equal(tables, wantTables) {
		t.Fatalf("GuardControlPlaneTables() = %v, want %v", tables, wantTables)
	}
	if BlockMutationFn == "" || BlockMutationFn != blockMutationFn {
		t.Fatalf("BlockMutationFn = %q, want %q", BlockMutationFn, blockMutationFn)
	}

	shapes := GuardControlPlaneShapePostgres()
	if len(shapes) != len(wantTables) {
		t.Fatalf("GuardControlPlaneShapePostgres() len = %d, want %d", len(shapes), len(wantTables))
	}
	for i, s := range shapes {
		if s.Relation != wantTables[i] {
			t.Fatalf("shape[%d].Relation = %q, want %q", i, s.Relation, wantTables[i])
		}
		if s.PrimaryKey == "" {
			t.Fatalf("shape[%d] (%s) has empty PrimaryKey", i, s.Relation)
		}
		if !slices.Contains(s.UniqueKeys, s.PrimaryKey) {
			t.Fatalf("shape[%d] (%s) UniqueKeys %v does not include PrimaryKey %q", i, s.Relation, s.UniqueKeys, s.PrimaryKey)
		}
		if len(s.Columns) == 0 || len(s.Indexes) == 0 || len(s.Checks) == 0 {
			t.Fatalf("shape[%d] (%s) has empty Columns/Indexes/Checks: %d/%d/%d", i, s.Relation, len(s.Columns), len(s.Indexes), len(s.Checks))
		}
		colNames := make(map[string]bool, len(s.Columns))
		for _, c := range s.Columns {
			if c.Name == "" || c.Type == "" {
				t.Fatalf("shape[%d] (%s) has invalid column %+v", i, s.Relation, c)
			}
			if colNames[c.Name] {
				t.Fatalf("shape[%d] (%s) has duplicate column %q", i, s.Relation, c.Name)
			}
			colNames[c.Name] = true
		}
		if !colNames[s.PrimaryKey] {
			t.Fatalf("shape[%d] (%s) PrimaryKey %q not in Columns", i, s.Relation, s.PrimaryKey)
		}
	}

	pgStmts := (postgresDialect{}).GuardControlPlaneStmts()
	sqStmts := (sqliteDialect{}).GuardControlPlaneStmts()
	pgAll := strings.Join(pgStmts, "\n")
	sqAll := strings.Join(sqStmts, "\n")
	for _, tbl := range wantTables {
		if !strings.Contains(pgAll, "CREATE TABLE "+tbl) {
			t.Fatalf("postgres GuardControlPlaneStmts missing CREATE TABLE %s", tbl)
		}
		if !strings.Contains(sqAll, "CREATE TABLE "+tbl) {
			t.Fatalf("sqlite GuardControlPlaneStmts missing CREATE TABLE %s", tbl)
		}
	}
}
