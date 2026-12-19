// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dialect

import (
	"math"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestNewAndNewForAppRoleCoverage(t *testing.T) {
	cases := []struct {
		name     string
		engine   store.Engine
		appRole  string
		useRole  bool
		wantOK   bool
		wantName store.Engine
	}{
		{"New sqlite", store.EngineSQLite, "", false, true, store.EngineSQLite},
		{"New postgres", store.EnginePostgres, "", false, true, store.EnginePostgres},
		{"New unsupported", store.Engine("unknown"), "", false, false, ""},
		{"NewForAppRole sqlite ignores empty role", store.EngineSQLite, "", true, true, store.EngineSQLite},
		{"NewForAppRole postgres refuses empty role", store.EnginePostgres, "", true, false, ""},
		{"NewForAppRole postgres custom role", store.EnginePostgres, "custom_app", true, true, store.EnginePostgres},
		{"NewForAppRole unsupported", store.Engine("mysql"), "app", true, false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var (
				d  Dialect
				ok bool
			)
			if tc.useRole {
				d, ok = NewForAppRole(tc.engine, tc.appRole)
			} else {
				d, ok = New(tc.engine)
			}
			if ok != tc.wantOK {
				t.Fatalf("ok = %t, want %t", ok, tc.wantOK)
			}
			if !tc.wantOK {
				if d != nil {
					t.Fatalf("dialect = %v, want nil", d)
				}
				return
			}
			if d.Name() != tc.wantName {
				t.Errorf("Name() = %q, want %q", d.Name(), tc.wantName)
			}
		})
	}
}

func TestNewRebinderAndOverflowCoverage(t *testing.T) {
	t.Run("NewRebinder handles value and pointer dialects", func(t *testing.T) {
		sqlitePtr := &sqliteDialect{}
		pgPtr := &postgresDialect{appRole: DefaultAppRole}

		for name, d := range map[string]Dialect{
			"sqlite value": sqliteDialect{},
			"sqlite ptr":   sqlitePtr,
		} {
			r, ok := NewRebinder(d)
			if !ok {
				t.Fatalf("%s: NewRebinder returned false", name)
			}
			var b strings.Builder
			r.Write(&b, "SELECT ? FROM t WHERE x = ?")
			if b.String() != "SELECT ? FROM t WHERE x = ?" {
				t.Errorf("%s: got %q", name, b.String())
			}
		}

		for name, d := range map[string]Dialect{
			"postgres value": postgresDialect{appRole: DefaultAppRole},
			"postgres ptr":   pgPtr,
		} {
			r, ok := NewRebinder(d)
			if !ok {
				t.Fatalf("%s: NewRebinder returned false", name)
			}
			var b strings.Builder
			r.Write(&b, "SELECT ? FROM t WHERE x = ?")
			if b.String() != "SELECT $1 FROM t WHERE x = $2" {
				t.Errorf("%s: got %q", name, b.String())
			}
		}

		if _, ok := NewRebinder(nil); ok {
			t.Fatal("NewRebinder(nil) returned true, want false")
		}
	})

	t.Run("addLen detects uint64 overflow", func(t *testing.T) {
		if n, ok := addLen(10, true, 5); !ok || n != 15 {
			t.Errorf("addLen(10, true, 5) = (%d, %t), want (15, true)", n, ok)
		}
		if n, ok := addLen(math.MaxUint64-2, true, 5); ok || n != math.MaxUint64 {
			t.Errorf("addLen overflow = (%d, %t), want (MaxUint64, false)", n, ok)
		}
		if n, ok := addLen(10, false, 1); ok || n != math.MaxUint64 {
			t.Errorf("addLen already-failed = (%d, %t), want (MaxUint64, false)", n, ok)
		}
	})
}

func TestRolePostureWhyCoverage(t *testing.T) {
	cases := []struct {
		name    string
		posture RolePosture
		want    string
	}{
		{"superuser and bypassrls", RolePosture{Superuser: true, BypassRLS: true}, "a SUPERUSER with BYPASSRLS"},
		{"superuser only", RolePosture{Superuser: true}, "a SUPERUSER"},
		{"bypassrls only", RolePosture{BypassRLS: true}, "a BYPASSRLS role"},
		{"rls-safe", RolePosture{}, "RLS-safe"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.posture.Why(); got != tc.want {
				t.Errorf("Why() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCreateTableStmtsParityCoverage(t *testing.T) {
	mutableDesc := model.EntityDescriptor{
		Table:      "demo_items",
		SoftDelete: true,
		Fields: []model.FieldSpec{
			{Name: "title", Kind: model.KindText, Nullable: false, Indexed: true},
			{Name: "count", Kind: model.KindInt, Nullable: false},
			{Name: "ratio", Kind: model.KindFloat, Nullable: true},
			{Name: "active", Kind: model.KindBool, Nullable: false},
			{Name: "payload", Kind: model.KindJSON, Nullable: true},
			{Name: "seen_at", Kind: model.KindTimestamp, Nullable: true},
			{Name: "ref_id", Kind: model.KindUUID, Nullable: true},
			{Name: "digest", Kind: model.KindBytes, Nullable: true},
		},
		Indexes: []model.IndexSpec{
			{Name: "demo_items_uniq", Columns: []string{"tenant_id", "title"}, Unique: true},
			{Name: "demo_items_count", Columns: []string{"tenant_id", "count"}, Unique: false},
		},
		Checks: []string{"count >= 0"},
	}

	appendOnlyDesc := model.EntityDescriptor{
		Table:      "demo_events",
		AppendOnly: true,
		Fields: []model.FieldSpec{
			{Name: "summary", Kind: model.KindText, Nullable: false},
		},
	}

	for _, engine := range []store.Engine{store.EngineSQLite, store.EnginePostgres} {
		t.Run(string(engine), func(t *testing.T) {
			d, ok := New(engine)
			if !ok {
				t.Fatalf("New(%q) failed", engine)
			}

			mutStmts := d.CreateTableStmts(mutableDesc)
			joinedMut := strings.Join(mutStmts, "\n")
			for _, want := range []string{
				"CREATE TABLE demo_items",
				"deleted_at",
				"CHECK (count >= 0)",
				"CREATE UNIQUE INDEX demo_items_uniq ON demo_items(tenant_id, title)",
				"CREATE INDEX demo_items_count ON demo_items(tenant_id, count)",
				"CREATE INDEX demo_items_title_idx ON demo_items(tenant_id, title)",
			} {
				if !strings.Contains(joinedMut, want) {
					t.Errorf("%s mutable DDL missing %q", engine, want)
				}
			}

			aoStmts := d.CreateTableStmts(appendOnlyDesc)
			joinedAO := strings.Join(aoStmts, "\n")
			if !strings.Contains(joinedAO, "CREATE TABLE demo_events") {
				t.Errorf("%s append-only DDL missing CREATE TABLE", engine)
			}
			if !strings.Contains(joinedAO, "CREATE TRIGGER") {
				t.Errorf("%s append-only DDL missing immutability trigger", engine)
			}
		})
	}
}

func TestCoreDDLStatementsNonEmptyCoverage(t *testing.T) {
	for _, engine := range []store.Engine{store.EngineSQLite, store.EnginePostgres} {
		t.Run(string(engine), func(t *testing.T) {
			d, ok := New(engine)
			if !ok {
				t.Fatalf("New(%q) failed", engine)
			}
			groups := map[string][]string{
				"TenancyStmts":                d.TenancyStmts(),
				"AuditTableStmts":             d.AuditTableStmts(),
				"AuditTreeStmts":              d.AuditTreeStmts(),
				"AuditSpoolStmts":             d.AuditSpoolStmts(),
				"GuardControlPlaneStmts":      d.GuardControlPlaneStmts(),
				"FinOpsCustodyControlStmts":   d.FinOpsCustodyControlStmts(),
				"LoginCapabilityControlStmts": d.LoginCapabilityControlStmts(),
				"RecordingFrameReleaseStmts":  d.RecordingFrameReleaseStmts(),
				"DirectoryWriterControlStmts": d.DirectoryWriterControlStmts(),
				"AppendOnlyGuardStmts":        d.AppendOnlyGuardStmts("demo_log"),
			}
			for name, stmts := range groups {
				if len(stmts) == 0 {
					t.Errorf("%s.%s() returned empty slice", engine, name)
				}
				for i, s := range stmts {
					if strings.TrimSpace(s) == "" {
						t.Errorf("%s.%s()[%d] is blank", engine, name, i)
					}
				}
			}
		})
	}
}
