// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dialect

import (
	"strings"
	"testing"
)

func TestDRRestoreControlContractVersionsP13(t *testing.T) {
	t.Parallel()

	for _, major := range []int{15, 16, 17, 18} {
		t.Run("supported_pg", func(t *testing.T) {
			c, err := DRRestoreControlContract(major)
			if err != nil {
				t.Fatalf("DRRestoreControlContract(%d) unexpected error: %v", major, err)
			}
			if c.Major != major {
				t.Fatalf("Major = %d, want %d", c.Major, major)
			}
			if len(c.Columns) != 12 {
				t.Fatalf("len(Columns) = %d, want 12", len(c.Columns))
			}
			if len(c.Checks) != 13 {
				t.Fatalf("len(Checks) = %d, want 13", len(c.Checks))
			}
			for _, sqlText := range []string{
				c.RelationSQL, c.ColumnSQL, c.ConstraintSQL,
				c.IndexSQL, c.DependencySQL, c.SubordinateSQL,
			} {
				if strings.TrimSpace(sqlText) == "" {
					t.Fatalf("major %d produced empty catalog SQL", major)
				}
			}
			if major >= 17 {
				if !strings.Contains(c.ColumnSQL, "a.attstattarget IS NULL") {
					t.Fatalf("major %d ColumnSQL should check attstattarget IS NULL", major)
				}
			} else {
				if !strings.Contains(c.ColumnSQL, "a.attstattarget=-1") {
					t.Fatalf("major %d ColumnSQL should check attstattarget=-1", major)
				}
			}
			hasPG18Flags := strings.Contains(c.ConstraintSQL, "con.conenforced AND NOT con.conperiod")
			if (major == 18) != hasPG18Flags {
				t.Fatalf("major %d ConstraintSQL PG18 flags = %v, want %v", major, hasPG18Flags, major == 18)
			}

			ddl := c.DDL()
			if !strings.HasPrefix(ddl, "CREATE TABLE "+EngineSchema+"."+DRRestoreControlTable+" (") {
				t.Fatalf("unexpected DDL prefix: %s", ddl)
			}
			if !strings.Contains(ddl, "CONSTRAINT "+DRRestoreControlTable+"_pkey PRIMARY KEY (control_key)") {
				t.Fatalf("DDL missing primary key constraint")
			}
			upperDDL := strings.ToUpper(ddl)
			for _, forbidden := range []string{"SERIAL", "IDENTITY", "SEQUENCE"} {
				if strings.Contains(upperDDL, forbidden) {
					t.Fatalf("DDL must not contain %s", forbidden)
				}
			}
		})
	}

	for _, bad := range []int{-1, 0, 13, 14, 19, 99} {
		if _, err := DRRestoreControlContract(bad); err == nil {
			t.Fatalf("DRRestoreControlContract(%d) = nil error, want unsupported major error", bad)
		}
	}

	if got := PostgresDRRestoreControlDDL(); !strings.Contains(got, DRRestoreControlTable) {
		t.Fatalf("PostgresDRRestoreControlDDL() missing table name %q", DRRestoreControlTable)
	}
}

func TestDRCoordinationObjectsAndColumnsP13(t *testing.T) {
	t.Parallel()

	objs := DRCoordinationObjects()
	// 1 TABLE + 1 TABLE DATA + 1 pkey + 13 CHECK constraints = 16 objects.
	if len(objs) != 16 {
		t.Fatalf("len(DRCoordinationObjects()) = %d, want 16", len(objs))
	}
	if got := objs[0].String(); got != "TABLE "+EngineSchema+"."+DRRestoreControlTable {
		t.Fatalf("objs[0].String() = %q", got)
	}
	if got := objs[1].String(); got != "TABLE DATA "+EngineSchema+"."+DRRestoreControlTable {
		t.Fatalf("objs[1].String() = %q", got)
	}
	wantPKey := "CONSTRAINT " + EngineSchema + "." + DRRestoreControlTable + " " + DRRestoreControlTable + "_pkey"
	if got := objs[2].String(); got != wantPKey {
		t.Fatalf("objs[2].String() = %q, want %q", got, wantPKey)
	}

	cols := DRRestoreControlColumns()
	if len(cols) != 12 {
		t.Fatalf("len(DRRestoreControlColumns()) = %d, want 12", len(cols))
	}
	for i, col := range cols {
		if col.Position != i+1 {
			t.Fatalf("col %q position = %d, want %d", col.Name, col.Position, i+1)
		}
	}
	if cols[0].Name != "control_key" || !cols[0].NotNull {
		t.Fatalf("unexpected first column: %+v", cols[0])
	}
	if cols[9].Name != "keyset_sha256" || cols[9].NotNull {
		t.Fatalf("keyset_sha256 should be nullable: %+v", cols[9])
	}
	if cols[10].Name != "report_sha256" || cols[10].NotNull {
		t.Fatalf("report_sha256 should be nullable: %+v", cols[10])
	}
}

func TestPostgresDRRestoreControlACLStmtsP13(t *testing.T) {
	t.Parallel()

	if stmts := PostgresDRRestoreControlACLStmts(""); stmts != nil {
		t.Fatalf("empty role should return nil, got %d stmts", len(stmts))
	}
	if stmts := PostgresDRRestoreControlACLStmts("   \t\n "); stmts != nil {
		t.Fatalf("whitespace role should return nil, got %d stmts", len(stmts))
	}

	stmts := PostgresDRRestoreControlACLStmts("olivares_custom_app")
	if len(stmts) != 2 {
		t.Fatalf("len(stmts) = %d, want 2", len(stmts))
	}
	if !strings.HasPrefix(stmts[0], "DO $") {
		t.Fatalf("first ACL stmt should be dollar-quoted DO block: %s", stmts[0])
	}
	if !strings.Contains(stmts[0], "GRANT SELECT ON "+EngineSchema+"."+DRRestoreControlTable) {
		t.Fatalf("first ACL stmt missing GRANT SELECT: %s", stmts[0])
	}
	if strings.Contains(stmts[0], "TO PUBLIC") {
		t.Fatalf("ACL stmt must never grant to PUBLIC")
	}
	if !strings.Contains(stmts[0], "olivares_custom_app") {
		t.Fatalf("first ACL stmt missing target role")
	}
}

func TestLoginCapabilityControlStmtsP13(t *testing.T) {
	t.Parallel()

	body := LoginCapabilityPostgresTableBody()
	for _, want := range []string{
		"capability_key pg_catalog.text",
		"login_capability_observation_pkey",
		LoginCapabilityKey,
		"observation_count OPERATOR(pg_catalog.>) 0",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("LoginCapabilityPostgresTableBody missing %q", want)
		}
	}

	pg := postgresDialect{appRole: DefaultAppRole}
	pgStmts := pg.LoginCapabilityControlStmts()
	if len(pgStmts) != 2 {
		t.Fatalf("postgres LoginCapabilityControlStmts len = %d, want 2", len(pgStmts))
	}
	if !strings.Contains(pgStmts[0], "CREATE TABLE "+EngineSchema+"."+LoginCapabilityObservationTable) {
		t.Fatalf("unexpected postgres create stmt: %s", pgStmts[0])
	}
	if !strings.Contains(pgStmts[1], "REVOKE ALL PRIVILEGES ON TABLE "+EngineSchema+"."+LoginCapabilityObservationTable+" FROM PUBLIC") {
		t.Fatalf("unexpected postgres revoke stmt: %s", pgStmts[1])
	}

	sq := sqliteDialect{}
	sqStmts := sq.LoginCapabilityControlStmts()
	if len(sqStmts) != 1 {
		t.Fatalf("sqlite LoginCapabilityControlStmts len = %d, want 1", len(sqStmts))
	}
	if !strings.Contains(sqStmts[0], "CREATE TABLE "+LoginCapabilityObservationTable) {
		t.Fatalf("unexpected sqlite create stmt: %s", sqStmts[0])
	}
	if !strings.Contains(sqStmts[0], "typeof(observation_count) = 'integer'") {
		t.Fatalf("sqlite login capability table missing integer typeof check")
	}
}

func TestDirectoryWriterControlStmtsP13(t *testing.T) {
	t.Parallel()

	pg := postgresDialect{appRole: "custom_writer_role"}
	pgStmts := pg.DirectoryWriterControlStmts()
	if len(pgStmts) != 3 {
		t.Fatalf("postgres DirectoryWriterControlStmts len = %d, want 3", len(pgStmts))
	}
	if !strings.Contains(pgStmts[0], "CREATE TABLE "+EngineSchema+"."+DirectoryWriterControlTable) {
		t.Fatalf("unexpected postgres create stmt: %s", pgStmts[0])
	}
	if !strings.Contains(pgStmts[1], "VALUES ('"+DirectoryWriterControlKey+"', 'staged', 1)") {
		t.Fatalf("unexpected postgres seed stmt: %s", pgStmts[1])
	}
	if !strings.HasPrefix(pgStmts[2], "DO $") || !strings.Contains(pgStmts[2], "custom_writer_role") {
		t.Fatalf("unexpected postgres ACL DO block: %s", pgStmts[2])
	}

	sq := sqliteDialect{}
	sqStmts := sq.DirectoryWriterControlStmts()
	if len(sqStmts) != 3 {
		t.Fatalf("sqlite DirectoryWriterControlStmts len = %d, want 3", len(sqStmts))
	}
	if !strings.Contains(sqStmts[0], "CREATE TABLE "+DirectoryWriterControlTable) {
		t.Fatalf("unexpected sqlite control stmt: %s", sqStmts[0])
	}
	if !strings.Contains(sqStmts[1], "INSERT INTO main."+DirectoryWriterControlTable) {
		t.Fatalf("unexpected sqlite insert stmt: %s", sqStmts[1])
	}
	if !strings.Contains(sqStmts[2], "CREATE TABLE "+DirectoryWriterMarkerTable) {
		t.Fatalf("unexpected sqlite marker stmt: %s", sqStmts[2])
	}
}
