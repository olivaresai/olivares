// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api/ratelimit/pgstore"
	"github.com/olivaresai/olivares/core/store"
)

func TestWriteJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "dir", "plan.json")
	in := map[string]string{"a": "1", "b": "2"}
	if err := writeJSON(path, in); err != nil {
		t.Fatalf("writeJSON failed: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read written file: %v", err)
	}
	if len(raw) == 0 || raw[len(raw)-1] != '\n' {
		t.Fatalf("expected trailing newline, got %q", string(raw))
	}
	var got map[string]string
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal written JSON: %v", err)
	}
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("round-trip mismatch: got %v, want %v", got, in)
	}
}

func TestWriteJSONErrors(t *testing.T) {
	dir := t.TempDir()
	if err := writeJSON(filepath.Join(dir, "bad.json"), make(chan int)); err == nil {
		t.Fatal("expected marshal error for channel value, got nil")
	}

	blocker := filepath.Join(dir, "file-not-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatalf("write blocker: %v", err)
	}
	if err := writeJSON(filepath.Join(blocker, "child.json"), map[string]string{}); err == nil {
		t.Fatal("expected mkdir error when parent is a file, got nil")
	}
}

func TestCollectForErrorPaths(t *testing.T) {
	sentinel := errors.New("register failed")
	failingReg := func(store.ExtensionRegistry) error { return sentinel }
	if _, _, err := collectFor(store.EngineSQLite, failingReg); !errors.Is(err, sentinel) {
		t.Fatalf("expected sentinel error from register, got %v", err)
	}

	noopReg := func(store.ExtensionRegistry) error { return nil }
	if _, _, err := collectFor(store.Engine("unsupported"), noopReg); err == nil {
		t.Fatal("expected error for unsupported engine, got nil")
	}
}

func TestCollectForDeterminismAndPgStore(t *testing.T) {
	reg, err := buildRegistrar()
	if err != nil {
		t.Fatalf("buildRegistrar failed: %v", err)
	}

	ns1, sq1, err := collectFor(store.EngineSQLite, reg)
	if err != nil {
		t.Fatalf("collectFor(sqlite) #1 failed: %v", err)
	}
	ns2, sq2, err := collectFor(store.EngineSQLite, reg)
	if err != nil {
		t.Fatalf("collectFor(sqlite) #2 failed: %v", err)
	}
	if len(sq1.Core) == 0 || len(sq1.Modules) == 0 || len(ns1) == 0 {
		t.Fatalf("expected non-empty sqlite plans and namespaces; core=%d modules=%d ns=%d", len(sq1.Core), len(sq1.Modules), len(ns1))
	}
	if !reflect.DeepEqual(ns1, ns2) || !reflect.DeepEqual(sq1, sq2) {
		t.Fatal("collectFor(sqlite) is not deterministic across calls")
	}

	_, pg, err := collectFor(store.EnginePostgres, reg)
	if err != nil {
		t.Fatalf("collectFor(postgres) failed: %v", err)
	}
	if len(pg.Core) == 0 || len(pg.Modules) == 0 {
		t.Fatalf("expected non-empty postgres plans; core=%d modules=%d", len(pg.Core), len(pg.Modules))
	}
	for k, wantVal := range pgstore.RenderedMigrationPlan() {
		if gotVal, ok := pg.Modules[k]; !ok || gotVal != wantVal {
			t.Fatalf("postgres module plan missing or mismatched pgstore entry %q: got (%q, %v), want %q", k, gotVal, ok, wantVal)
		}
	}
}

func TestRunStdoutAndWriteBaselines(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run("", &stdout, &stderr); code != 0 {
		t.Fatalf("run(\"\") = %d, want 0 (stderr=%s)", code, stderr.String())
	}
	var out output
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("run(\"\") emitted invalid JSON: %v", err)
	}
	if len(out.SQLite.Core) == 0 || len(out.Postgres.Core) == 0 || len(out.MigNamespaces) == 0 {
		t.Fatalf("unexpected empty output sections: sqlite=%d postgres=%d ns=%d",
			len(out.SQLite.Core), len(out.Postgres.Core), len(out.MigNamespaces))
	}

	root := t.TempDir()
	stdout.Reset()
	stderr.Reset()
	if code := run(root, &stdout, &stderr); code != 0 {
		t.Fatalf("run(root) = %d, want 0 (stderr=%s)", code, stderr.String())
	}
	for _, rel := range []string{
		"core/internal/store/sqlstore/testdata/migration-statements.sqlite.json",
		"core/internal/store/sqlstore/testdata/migration-statements.postgres.json",
		"cmd/olivares/testdata/module-migration-plans.sqlite.json",
		"cmd/olivares/testdata/module-migration-plans.postgres.json",
	} {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("expected baseline %s to be written: %v", rel, err)
		}
		var m map[string]string
		if err := json.Unmarshal(raw, &m); err != nil || len(m) == 0 {
			t.Fatalf("baseline %s invalid or empty: err=%v len=%d", rel, err, len(m))
		}
	}

	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatalf("write blocker: %v", err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := run(blocker, &stdout, &stderr); code != 1 {
		t.Fatalf("run(blocker) = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "write ") {
		t.Fatalf("expected write error on stderr, got %q", stderr.String())
	}
}
