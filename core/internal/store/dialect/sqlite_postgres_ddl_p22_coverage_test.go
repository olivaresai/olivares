// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dialect

import (
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestColumnTypeParitySQLiteAndPostgresP22(t *testing.T) {
	t.Parallel()

	sq := sqliteDialect{}
	pg := postgresDialect{appRole: DefaultAppRole}

	cases := []struct {
		kind     model.SQLKind
		nullable bool
		wantSQ   string
		wantPG   string
	}{
		{model.KindText, false, "TEXT NOT NULL", "TEXT NOT NULL"},
		{model.KindText, true, "TEXT", "TEXT"},
		{model.KindInt, false, "INTEGER NOT NULL", "BIGINT NOT NULL"},
		{model.KindInt, true, "INTEGER", "BIGINT"},
		{model.KindFloat, false, "REAL NOT NULL", "DOUBLE PRECISION NOT NULL"},
		{model.KindFloat, true, "REAL", "DOUBLE PRECISION"},
		{model.KindBool, false, "INTEGER NOT NULL", "BOOLEAN NOT NULL"},
		{model.KindBool, true, "INTEGER", "BOOLEAN"},
		{model.KindBytes, false, "BLOB NOT NULL", "BYTEA NOT NULL"},
		{model.KindBytes, true, "BLOB", "BYTEA"},
		{model.KindJSON, false, "TEXT NOT NULL", "TEXT NOT NULL"},
		{model.KindTimestamp, true, "TEXT", "TEXT"},
		{model.KindUUID, false, "TEXT NOT NULL", "TEXT NOT NULL"},
	}

	for _, tc := range cases {
		if got := sq.ColumnType(tc.kind, tc.nullable); got != tc.wantSQ {
			t.Errorf("sqlite ColumnType(%q, %v) = %q, want %q", tc.kind, tc.nullable, got, tc.wantSQ)
		}
		if got := pg.ColumnType(tc.kind, tc.nullable); got != tc.wantPG {
			t.Errorf("postgres ColumnType(%q, %v) = %q, want %q", tc.kind, tc.nullable, got, tc.wantPG)
		}
	}
}

func TestDialectTenancyAuditAndSpoolStmtsP22(t *testing.T) {
	t.Parallel()

	sq := sqliteDialect{}
	pg := postgresDialect{appRole: DefaultAppRole}

	sqTenancy := strings.Join(sq.TenancyStmts(), "\n")
	if !strings.Contains(sqTenancy, "CREATE TABLE "+ScopeTenantTable) {
		t.Errorf("sqlite TenancyStmts missing %s: %s", ScopeTenantTable, sqTenancy)
	}
	pgTenancy := strings.Join(pg.TenancyStmts(), "\n")
	if !strings.Contains(pgTenancy, blockMutationFn) || !strings.Contains(pgTenancy, "table is append-only") {
		t.Errorf("postgres TenancyStmts missing mutation blocker: %s", pgTenancy)
	}

	sqAudit := strings.Join(sq.AuditTableStmts(), "\n")
	if !strings.Contains(sqAudit, "length(meta_blind) = 32") || !strings.Contains(sqAudit, AuditHeadsTable) {
		t.Errorf("sqlite AuditTableStmts missing expected clauses")
	}
	pgAudit := strings.Join(pg.AuditTableStmts(), "\n")
	if !strings.Contains(pgAudit, "octet_length(meta_blind) = 32") || !strings.Contains(pgAudit, AuditHeadsTable) {
		t.Errorf("postgres AuditTableStmts missing expected clauses")
	}

	sqTree := strings.Join(sq.AuditTreeStmts(), "\n")
	if !strings.Contains(sqTree, "length(hash) = 32") || !strings.Contains(sqTree, AuditTreeTable+"_seq_idx") {
		t.Errorf("sqlite AuditTreeStmts missing expected clauses")
	}
	pgTree := strings.Join(pg.AuditTreeStmts(), "\n")
	if !strings.Contains(pgTree, "octet_length(hash) = 32") || !strings.Contains(pgTree, AuditTreeTable+"_seq_idx") {
		t.Errorf("postgres AuditTreeStmts missing expected clauses")
	}

	sqSpool := strings.Join(sq.AuditSpoolStmts(), "\n")
	pgSpool := strings.Join(pg.AuditSpoolStmts(), "\n")
	for _, want := range []string{AuditSpoolUsageTable, AuditSpoolGapsTable, "VALUES (1, 0)"} {
		if !strings.Contains(sqSpool, want) {
			t.Errorf("sqlite AuditSpoolStmts missing %q", want)
		}
		if !strings.Contains(pgSpool, want) {
			t.Errorf("postgres AuditSpoolStmts missing %q", want)
		}
	}

	if got := sq.AppendOnlyACLStmts([]string{AuditEventsTable}); got != nil {
		t.Errorf("sqlite AppendOnlyACLStmts = %v, want nil", got)
	}
}

func TestCreateTableStmtsWithSoftDeleteChecksAndIndexesP22(t *testing.T) {
	t.Parallel()

	desc := model.EntityDescriptor{
		Kind:       model.Kind("test.widget"),
		Table:      "test_widgets",
		SoftDelete: true,
		AppendOnly: true,
		Fields: []model.FieldSpec{
			{Name: "slug", Kind: model.KindText, Nullable: false, Indexed: true},
			{Name: "weight", Kind: model.KindInt, Nullable: true},
		},
		Indexes: []model.IndexSpec{
			{Name: "test_widgets_slug_uniq", Columns: []string{"tenant_id", "slug"}, Unique: true},
		},
		Checks: []string{"weight IS NULL OR weight >= 0"},
	}

	sqStmts := strings.Join(sqliteDialect{}.CreateTableStmts(desc), "\n")
	pgStmts := strings.Join(postgresDialect{appRole: "custom_role"}.CreateTableStmts(desc), "\n")

	for _, want := range []string{
		"CREATE TABLE test_widgets",
		"deleted_at TEXT",
		"CHECK (weight IS NULL OR weight >= 0)",
		"CREATE INDEX test_widgets_tenant_id_idx ON test_widgets(tenant_id, id)",
		"CREATE INDEX test_widgets_slug_idx ON test_widgets(tenant_id, slug)",
		"CREATE UNIQUE INDEX test_widgets_slug_uniq ON test_widgets(tenant_id, slug)",
	} {
		if !strings.Contains(sqStmts, want) {
			t.Errorf("sqlite CreateTableStmts missing %q", want)
		}
		if !strings.Contains(pgStmts, want) {
			t.Errorf("postgres CreateTableStmts missing %q", want)
		}
	}

	if !strings.Contains(sqStmts, "BEFORE UPDATE ON test_widgets") || !strings.Contains(sqStmts, "BEFORE DELETE ON test_widgets") {
		t.Errorf("sqlite append-only CreateTableStmts missing immutability triggers")
	}
	if !strings.Contains(pgStmts, "test_widgets_immutable") || !strings.Contains(pgStmts, "custom_role") {
		t.Errorf("postgres append-only CreateTableStmts missing immutability trigger or appRole revoke")
	}
}

func TestIndexStmtsHelperP22(t *testing.T) {
	t.Parallel()

	empty := indexStmts(model.EntityDescriptor{Table: "empty_tbl"})
	if len(empty) != 0 {
		t.Errorf("indexStmts(empty) = %v, want empty", empty)
	}

	got := indexStmts(model.EntityDescriptor{
		Table: "items",
		Fields: []model.FieldSpec{
			{Name: "a", Indexed: false},
			{Name: "b", Indexed: true},
		},
		Indexes: []model.IndexSpec{
			{Name: "items_plain", Columns: []string{"tenant_id", "a"}, Unique: false},
			{Name: "items_uniq", Columns: []string{"tenant_id", "b"}, Unique: true},
		},
	})
	want := []string{
		"CREATE INDEX items_b_idx ON items(tenant_id, b)",
		"CREATE INDEX items_plain ON items(tenant_id, a)",
		"CREATE UNIQUE INDEX items_uniq ON items(tenant_id, b)",
	}
	if len(got) != len(want) {
		t.Fatalf("len(indexStmts) = %d, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("indexStmts[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestDialectRebindAndNamesP22(t *testing.T) {
	t.Parallel()

	sq := sqliteDialect{}
	pg := postgresDialect{appRole: DefaultAppRole}

	if sq.Name() != store.EngineSQLite {
		t.Errorf("sqlite Name() = %q, want %q", sq.Name(), store.EngineSQLite)
	}
	if pg.Name() != store.EnginePostgres {
		t.Errorf("postgres Name() = %q, want %q", pg.Name(), store.EnginePostgres)
	}

	q := "SELECT * FROM t WHERE a = ? AND b = 'literal?' AND c = ?"
	if got := sq.Rebind(q); got != q {
		t.Errorf("sqlite Rebind() = %q, want identity", got)
	}
	wantPG := "SELECT * FROM t WHERE a = $1 AND b = 'literal?' AND c = $2"
	if got := pg.Rebind(q); got != wantPG {
		t.Errorf("postgres Rebind() = %q, want %q", got, wantPG)
	}
}
