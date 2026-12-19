// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package pgcontent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStringifyValueRowAndHasAnyKeyP26(t *testing.T) {
	if got := stringifyValue(nil); got != "" {
		t.Fatalf("stringifyValue(nil) = %q, want empty", got)
	}
	if got := stringifyValue("hello"); got != "hello" {
		t.Fatalf("stringifyValue(string) = %q", got)
	}
	if got := stringifyValue(true); got != "true" {
		t.Fatalf("stringifyValue(bool) = %q", got)
	}
	if got := stringifyValue(float64(42)); got != "42" {
		t.Fatalf("stringifyValue(int float64) = %q, want 42", got)
	}
	if got := stringifyValue(float64(3.25)); got != "3.25" {
		t.Fatalf("stringifyValue(frac float64) = %q, want 3.25", got)
	}
	if got := stringifyValue([]int{1, 2}); got != "[1 2]" {
		t.Fatalf("stringifyValue(default) = %q", got)
	}

	r := stringifyRow(map[string]any{"id": float64(7), "title": "Doc", "empty": nil})
	if r["id"] != "7" || r["title"] != "Doc" || r["empty"] != "" {
		t.Fatalf("unexpected stringifyRow result: %+v", r)
	}

	sc := &sourceConfig{keyColumns: []string{"id", "tenant_id"}}
	if !hasAnyKey(sc, r) {
		t.Fatal("expected hasAnyKey=true when id is non-empty")
	}
	if hasAnyKey(sc, row{"id": "", "title": "no key"}) {
		t.Fatal("expected hasAnyKey=false when all key columns are empty")
	}
}

func TestParseExportP26(t *testing.T) {
	dir := t.TempDir()
	validFile := filepath.Join(dir, "docs.json")
	payload := `{
		"schema": "public",
		"table": "articles",
		"rows": [
			{"id": 101, "title": "First", "body": "Alpha content"},
			{"title": "Keyless row", "body": "Skipped because id is missing"}
		]
	}`
	if err := os.WriteFile(validFile, []byte(payload), 0o600); err != nil {
		t.Fatalf("write export json: %v", err)
	}

	sc := &sourceConfig{
		mode:        "export",
		exportPath:  validFile,
		schema:      "public",
		table:       "articles",
		keyColumns:  []string{"id"},
		bodyColumns: []string{"body"},
		titleColumn: "title",
		contentType: "text/plain",
	}
	docs, err := sc.parseExport()
	if err != nil {
		t.Fatalf("parseExport: %v", err)
	}
	if len(docs) != 1 || docs[0].Title != "First" {
		t.Fatalf("expected 1 document with title First, got %+v", docs)
	}

	badFile := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badFile, []byte(`{not-json`), 0o600); err != nil {
		t.Fatalf("write bad json: %v", err)
	}
	badSC := *sc
	badSC.exportPath = badFile
	if _, err := badSC.parseExport(); err == nil {
		t.Fatal("expected error for malformed export JSON")
	}

	missingSC := *sc
	missingSC.exportPath = filepath.Join(dir, "does-not-exist.json")
	if _, err := missingSC.parseExport(); err == nil {
		t.Fatal("expected error for missing export path")
	}
}

func TestLiveConnStringEscapeAndDBValueP26(t *testing.T) {
	if got := escapeKV(""); got != "''" {
		t.Fatalf("escapeKV(empty) = %q, want ''", got)
	}
	if got := escapeKV("plain"); got != "plain" {
		t.Fatalf("escapeKV(plain) = %q", got)
	}
	if got := escapeKV(`p'a\s s`); got != `'p\'a\\s s'` {
		t.Fatalf("escapeKV(special) = %q", got)
	}

	dsnSC := &sourceConfig{dsn: "postgres://u:p@db.internal:5432/app", host: "ignored"}
	if got := dsnSC.connString(); got != "postgres://u:p@db.internal:5432/app" {
		t.Fatalf("connString(dsn) = %q", got)
	}
	if !dsnSC.hasConnection() {
		t.Fatal("expected hasConnection=true when dsn is set")
	}

	fieldsSC := &sourceConfig{
		host:     "pg.internal",
		port:     "5432",
		dbname:   "kb",
		user:     "reader",
		password: "two words",
		sslmode:  "require",
	}
	want := "host=pg.internal port=5432 dbname=kb user=reader password='two words' sslmode=require"
	if got := fieldsSC.connString(); got != want {
		t.Fatalf("connString(fields) = %q, want %q", got, want)
	}
	if !fieldsSC.hasConnection() {
		t.Fatal("expected hasConnection=true when host is set")
	}
	if (&sourceConfig{}).hasConnection() {
		t.Fatal("expected hasConnection=false when neither dsn nor host is set")
	}

	loc := time.FixedZone("UTC+2", 2*3600)
	ts := time.Date(2026, 7, 1, 14, 0, 0, 500, loc)
	if got := stringifyDBValue(nil); got != "" {
		t.Fatalf("stringifyDBValue(nil) = %q", got)
	}
	if got := stringifyDBValue("abc"); got != "abc" {
		t.Fatalf("stringifyDBValue(string) = %q", got)
	}
	if got := stringifyDBValue([]byte("raw")); got != "raw" {
		t.Fatalf("stringifyDBValue([]byte) = %q", got)
	}
	if got := stringifyDBValue(ts); got != "2026-07-01T12:00:00.0000005Z" {
		t.Fatalf("stringifyDBValue(time) = %q", got)
	}
	if got := stringifyDBValue(false); got != "false" {
		t.Fatalf("stringifyDBValue(bool) = %q", got)
	}
	if got := stringifyDBValue(99); got != "99" {
		t.Fatalf("stringifyDBValue(int) = %q", got)
	}
}

func TestLiveClientCursorAndCloseGuardsP26(t *testing.T) {
	lc := &liveClient{sc: &sourceConfig{maxRows: 50}}
	lc.close() // nil pool must not panic

	if _, _, err := lc.list(context.Background(), "not-an-int"); err == nil {
		t.Fatal("expected error for non-integer cursor")
	}
	if _, _, err := lc.list(context.Background(), "-5"); err == nil {
		t.Fatal("expected error for negative cursor")
	}
	refs, next, err := lc.list(context.Background(), "50")
	if err != nil || refs != nil || next != "" {
		t.Fatalf("expected empty result when offset >= maxRows, got refs=%v next=%q err=%v", refs, next, err)
	}
}
