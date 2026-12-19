// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/olivaresai/olivares/core/api/ratelimit/pgstore"
	"github.com/olivaresai/olivares/core/store"
)

func TestBuildRegistrarSucceedsP45(t *testing.T) {
	t.Parallel()

	register, err := buildRegistrar()
	if err != nil {
		t.Fatalf("buildRegistrar() error = %v", err)
	}
	if register == nil {
		t.Fatal("buildRegistrar() returned nil function")
	}
}

func TestCollectForSQLiteAndPostgresPlansP45(t *testing.T) {
	t.Parallel()

	register, err := buildRegistrar()
	if err != nil {
		t.Fatalf("buildRegistrar() error = %v", err)
	}

	nsSQLite, sqlitePlans, err := collectFor(store.EngineSQLite, register)
	if err != nil {
		t.Fatalf("collectFor(SQLite) error = %v", err)
	}
	if len(nsSQLite) == 0 {
		t.Error("collectFor(SQLite) returned empty MigNamespaces")
	}
	if len(sqlitePlans.Core) == 0 {
		t.Error("collectFor(SQLite) returned empty Core plan")
	}
	if len(sqlitePlans.Modules) == 0 {
		t.Error("collectFor(SQLite) returned empty Modules plan")
	}

	nsPG, pgPlans, err := collectFor(store.EnginePostgres, register)
	if err != nil {
		t.Fatalf("collectFor(Postgres) error = %v", err)
	}
	if len(nsPG) == 0 {
		t.Error("collectFor(Postgres) returned empty MigNamespaces")
	}
	if len(pgPlans.Core) == 0 {
		t.Error("collectFor(Postgres) returned empty Core plan")
	}

	// Postgres module plans must include all pgstore rendered migration keys.
	for k, want := range pgstore.RenderedMigrationPlan() {
		got, ok := pgPlans.Modules[k]
		if !ok {
			t.Errorf("collectFor(Postgres) missing pgstore key %q", k)
			continue
		}
		if got != want {
			t.Errorf("collectFor(Postgres) key %q = %q, want %q", k, got, want)
		}
	}
}

func TestCollectForDeterministicFingerprintsP45(t *testing.T) {
	t.Parallel()

	register, err := buildRegistrar()
	if err != nil {
		t.Fatalf("buildRegistrar() error = %v", err)
	}

	ns1, p1, err := collectFor(store.EngineSQLite, register)
	if err != nil {
		t.Fatalf("first collectFor(SQLite) error = %v", err)
	}
	ns2, p2, err := collectFor(store.EngineSQLite, register)
	if err != nil {
		t.Fatalf("second collectFor(SQLite) error = %v", err)
	}

	if !reflect.DeepEqual(ns1, ns2) {
		t.Fatalf("MigNamespaces not deterministic: %v != %v", ns1, ns2)
	}
	if !reflect.DeepEqual(p1, p2) {
		t.Fatal("enginePlans not deterministic across repeated collectFor calls")
	}
}

func TestWriteJSONCreatesNestedFileWithTrailingNewlineP45(t *testing.T) {
	t.Parallel()

	target := filepath.Join(t.TempDir(), "nested", "dir", "plan.json")
	in := enginePlans{
		Core:    map[string]string{"001_init": "abc123"},
		Modules: map[string]string{"catalog": "def456"},
	}

	if err := writeJSON(target, in); err != nil {
		t.Fatalf("writeJSON() error = %v", err)
	}

	raw, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if len(raw) == 0 || raw[len(raw)-1] != '\n' {
		t.Fatalf("written JSON must end with newline, got %q", string(raw))
	}

	var out enginePlans
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("json.Unmarshal() error = %v", err)
	}
	if !reflect.DeepEqual(out, in) {
		t.Fatalf("round-trip mismatch: got %+v, want %+v", out, in)
	}
}

func TestWriteJSONErrorPathsP45(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	// Unmarshalable value (channel) must return a marshal error.
	if err := writeJSON(filepath.Join(dir, "bad.json"), make(chan int)); err == nil {
		t.Error("writeJSON(chan) = nil, want marshal error")
	}

	// Parent path that is an existing regular file must fail MkdirAll.
	blocker := filepath.Join(dir, "file-not-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile(blocker) error = %v", err)
	}
	if err := writeJSON(filepath.Join(blocker, "child.json"), map[string]string{"a": "b"}); err == nil {
		t.Error("writeJSON under regular-file parent = nil, want error")
	}
}
