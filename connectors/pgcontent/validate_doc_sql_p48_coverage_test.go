// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package pgcontent

import (
	"strings"
	"testing"
	"time"
)

func TestSourceConfigValidateP48(t *testing.T) {
	base := func() sourceConfig {
		return sourceConfig{
			mode:        modeLive,
			schema:      "public",
			table:       "articles",
			keyColumns:  []string{"id"},
			bodyColumns: []string{"body"},
		}
	}

	if err := func() error { sc := base(); return sc.validate() }(); err != nil {
		t.Fatalf("valid base config failed: %v", err)
	}

	cases := []struct {
		name    string
		mutate  func(*sourceConfig)
		wantErr string
	}{
		{
			name:    "both table and query",
			mutate:  func(sc *sourceConfig) { sc.query = "SELECT id, body FROM articles" },
			wantErr: "either table or query",
		},
		{
			name:    "live missing table and query",
			mutate:  func(sc *sourceConfig) { sc.table = ""; sc.query = "" },
			wantErr: "live mode requires a table or a query",
		},
		{
			name:    "invalid table ident",
			mutate:  func(sc *sourceConfig) { sc.table = "bad-table" },
			wantErr: "invalid table identifier",
		},
		{
			name:    "invalid schema ident",
			mutate:  func(sc *sourceConfig) { sc.schema = "1bad" },
			wantErr: "invalid schema identifier",
		},
		{
			name:    "unsafe query",
			mutate:  func(sc *sourceConfig) { sc.table = ""; sc.query = "DELETE FROM articles" },
			wantErr: "not a single read-only SELECT",
		},
		{
			name:    "missing key_columns",
			mutate:  func(sc *sourceConfig) { sc.keyColumns = nil },
			wantErr: "key_columns is required",
		},
		{
			name:    "missing body_columns",
			mutate:  func(sc *sourceConfig) { sc.bodyColumns = nil },
			wantErr: "body_columns is required",
		},
		{
			name:    "invalid title column",
			mutate:  func(sc *sourceConfig) { sc.titleColumn = "bad;col" },
			wantErr: "invalid column identifier",
		},
		{
			name:    "invalid updated_at column",
			mutate:  func(sc *sourceConfig) { sc.updatedAtCol = "bad col" },
			wantErr: "invalid column identifier",
		},
		{
			name:    "invalid classification column",
			mutate:  func(sc *sourceConfig) { sc.classColumn = "bad-class" },
			wantErr: "invalid column identifier",
		},
		{
			name:    "invalid metadata column",
			mutate:  func(sc *sourceConfig) { sc.metadataCol = []string{"ok_col", "bad.col"} },
			wantErr: "invalid column identifier",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sc := base()
			tc.mutate(&sc)
			err := sc.validate()
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("validate() err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}

	exportCfg := sourceConfig{
		mode:        modeExport,
		schema:      "public",
		keyColumns:  []string{"id"},
		bodyColumns: []string{"body"},
	}
	if err := exportCfg.validate(); err != nil {
		t.Fatalf("export mode without table/query failed: %v", err)
	}
}

func TestDocumentModifiedAtAndToDocumentP48(t *testing.T) {
	sc := &sourceConfig{
		schema:       "kb",
		table:        "docs",
		keyColumns:   []string{"tenant", "doc_id"},
		bodyColumns:  []string{"summary", "content"},
		titleColumn:  "title",
		contentType:  "text/markdown",
		updatedAtCol: "updated_at",
		aclColumns:   []string{"team", "backup_team"},
		aclPrefix:    "group:",
		classColumn:  "classification",
		sensitiveCol: []string{"ssn", "notes"},
		sensitiveLbl: "pii",
		metadataCol:  []string{"region"},
	}

	r := row{
		"tenant":         "acme",
		"doc_id":         "42",
		"title":          "  Runbook  ",
		"summary":        "Short summary",
		"content":        "Full body",
		"updated_at":     "2026-07-01 10:15:30",
		"team":           "eng",
		"backup_team":    "ops",
		"classification": "  confidential  ",
		"ssn":            "present",
		"notes":          "   ",
		"region":         "eu-west",
	}

	mod := sc.modifiedAt(r)
	wantMod := time.Date(2026, 7, 1, 10, 15, 30, 0, time.UTC)
	if !mod.Equal(wantMod) {
		t.Fatalf("modifiedAt = %v, want %v", mod, wantMod)
	}

	noCol := &sourceConfig{}
	if !noCol.modifiedAt(r).IsZero() {
		t.Fatalf("modifiedAt with empty updatedAtCol should be zero")
	}
	if !sc.modifiedAt(row{"updated_at": "not-a-timestamp"}).IsZero() {
		t.Fatalf("modifiedAt with invalid timestamp should be zero")
	}

	doc := sc.toDocument(r)
	if doc.Source != SourcePostgres {
		t.Fatalf("doc.Source = %q, want %q", doc.Source, SourcePostgres)
	}
	if doc.DocID != "postgres:kb.docs#acme/42" {
		t.Fatalf("doc.DocID = %q", doc.DocID)
	}
	if doc.Title != "Runbook" {
		t.Fatalf("doc.Title = %q, want Runbook", doc.Title)
	}
	if doc.Body != "summary: Short summary\n\ncontent: Full body" {
		t.Fatalf("doc.Body = %q", doc.Body)
	}
	if doc.ContentType != "text/markdown" || doc.Classification != "confidential" || doc.SpaceRef != "postgres:kb.docs" {
		t.Fatalf("doc fields mismatch: %+v", doc)
	}
	if !doc.ModifiedAt.Equal(wantMod) {
		t.Fatalf("doc.ModifiedAt = %v, want %v", doc.ModifiedAt, wantMod)
	}
	if len(doc.ACL) != 2 || doc.ACL[0] != "group:eng" || doc.ACL[1] != "group:ops" {
		t.Fatalf("doc.ACL = %v, want [group:eng group:ops]", doc.ACL)
	}
	if len(doc.ExternalLabels) != 1 || doc.ExternalLabels[0] != "pii:ssn" {
		t.Fatalf("doc.ExternalLabels = %v, want [pii:ssn]", doc.ExternalLabels)
	}
	if doc.Attributes["schema"] != "kb" || doc.Attributes["table"] != "docs" || doc.Attributes["region"] != "eu-west" {
		t.Fatalf("doc.Attributes = %v", doc.Attributes)
	}
}

func TestReadOnlySQLBuildersHelpersP48(t *testing.T) {
	tableCfg := &sourceConfig{
		schema:       "app_data",
		table:        "entries",
		keyColumns:   []string{"org_id", "id"},
		bodyColumns:  []string{"body", "id"},
		titleColumn:  "title",
		updatedAtCol: "updated_at",
	}

	if got := tableCfg.qualified(); got != `"app_data"."entries"` {
		t.Fatalf("qualified() = %q", got)
	}
	if got := tableCfg.rowSource(); got != `"app_data"."entries"` {
		t.Fatalf("rowSource(table) = %q", got)
	}
	if got := tableCfg.projection(); got != `"org_id", "id", "body", "title", "updated_at"` {
		t.Fatalf("projection() = %q", got)
	}
	if got := tableCfg.orderBy(); got != `"org_id", "id"` {
		t.Fatalf("orderBy() = %q", got)
	}
	if got := quoteList([]string{"a", "b_2"}); got != `"a", "b_2"` {
		t.Fatalf("quoteList() = %q", got)
	}

	queryCfg := &sourceConfig{
		schema:      "public",
		query:       "SELECT id, body FROM raw_docs",
		keyColumns:  []string{"id"},
		bodyColumns: []string{"body"},
	}
	if got := queryCfg.rowSource(); got != "(SELECT id, body FROM raw_docs) AS pgc_src" {
		t.Fatalf("rowSource(query) = %q", got)
	}
}
