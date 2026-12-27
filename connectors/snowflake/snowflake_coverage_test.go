// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package snowflake

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/sdk"
)

func TestSnowflakeDescriptorAndHelpersCoverage(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name || d.Type != sdk.TypeContentSource {
		t.Errorf("Descriptor = %q / %q", d.Name, d.Type)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	meta := sfResultSetMetaData{
		RowType: []sfRowType{{Name: "ID"}, {Name: "Title"}, {Name: "LAST_MODIFIED"}},
	}
	if got := columnIndex(meta, "title"); got != 1 {
		t.Errorf("columnIndex(title) = %d, want 1", got)
	}
	if got := columnIndex(meta, "MISSING"); got != -1 {
		t.Errorf("columnIndex(MISSING) = %d, want -1", got)
	}

	row := []string{"r1", "Alpha"}
	if got := cellValue(row, -1); got != "" {
		t.Errorf("cellValue(-1) = %q, want empty", got)
	}
	if got := cellValue(row, 5); got != "" {
		t.Errorf("cellValue(5) = %q, want empty", got)
	}
	if got := cellValue(row, 1); got != "Alpha" {
		t.Errorf("cellValue(1) = %q, want Alpha", got)
	}

	rm := rowMap(meta, row)
	if rm["ID"] != "r1" || rm["Title"] != "Alpha" || rm["LAST_MODIFIED"] != "" {
		t.Errorf("rowMap = %v", rm)
	}
	if got := stringMapValue(rm, "title"); got != "Alpha" {
		t.Errorf("stringMapValue(title) = %q, want Alpha", got)
	}
	if got := stringMapValue(rm, "absent"); got != "" {
		t.Errorf("stringMapValue(absent) = %q, want empty", got)
	}

	if got, err := quoteIdent("table", "ITEMS"); err != nil || got != `"ITEMS"` {
		t.Errorf("quoteIdent = (%q, %v), want \"ITEMS\"", got, err)
	}
	if _, err := quoteIdent("table", "bad'ident"); err == nil {
		t.Error("quoteIdent should reject invalid identifier")
	}

	lc := &liveClient{database: "DB", schemaName: "SCH"}
	if got, err := lc.quotedFQTable("ITEMS"); err != nil || got != `"DB"."SCH"."ITEMS"` {
		t.Errorf("quotedFQTable(ITEMS) = (%q, %v), want \"DB\".\"SCH\".\"ITEMS\"", got, err)
	}
	if got, err := lc.quotedFQTable("OTHER.PUB.ITEMS"); err != nil || got != `"OTHER"."PUB"."ITEMS"` {
		t.Errorf("quotedFQTable(qualified) = (%q, %v)", got, err)
	}
	lcNoDB := &liveClient{}
	if got, err := lcNoDB.quotedFQTable("ITEMS"); err != nil || got != `"ITEMS"` {
		t.Errorf("quotedFQTable(no db) = (%q, %v), want \"ITEMS\"", got, err)
	}
}

func TestSnowflakeToDocumentAndParseTimeCoverage(t *testing.T) {
	r := sfRow{
		ID:           "ROW_9",
		TableName:    "DOCS",
		Title:        "Spec",
		Content:      "Body text",
		ModifiedAt:   "2026-07-01T12:00:00+02:00",
		GrantedRoles: []string{"  ", "READER", "  ADMIN  "},
		ShareName:    "  ",
		Attributes:   map[string]string{"env": "prod"},
	}
	doc := toDocument(r)
	if got := strings.Join(doc.ACL, ","); got != "role:READER,role:ADMIN" {
		t.Errorf("ACL = %q, want role:READER,role:ADMIN", got)
	}
	if _, exists := doc.Attributes["share_name"]; exists {
		t.Errorf("blank share_name should not be added to Attributes: %v", doc.Attributes)
	}
	if doc.Attributes["env"] != "prod" {
		t.Errorf("Attributes[env] = %q", doc.Attributes["env"])
	}
	wantTime := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	if !doc.ModifiedAt.Equal(wantTime) {
		t.Errorf("ModifiedAt = %v, want %v", doc.ModifiedAt, wantTime)
	}
	if !parseTime("not-a-date").IsZero() {
		t.Error("parseTime should return zero on invalid timestamp")
	}
}

func TestSnowflakeExportErrorsAndContextCoverage(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.List(canceled, ""); err == nil {
		t.Error("List should fail on canceled context")
	}
	if _, err := s.Fetch(canceled, "id"); err == nil {
		t.Error("Fetch should fail on canceled context")
	}

	dir := t.TempDir()
	valid := filepath.Join(dir, "rows.json")
	if err := os.WriteFile(valid, []byte(`{"rows":[{"id":"  "},{"id":"r1","table_name":"T","title":"Keep"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s2 := New()
	if err := s2.Open(context.Background(), sdk.Config{Settings: map[string]string{"export_path": valid}}); err != nil {
		t.Fatalf("Open valid: %v", err)
	}
	refs, _, err := s2.List(context.Background(), "")
	if err != nil || len(refs) != 1 || refs[0].DocID != "r1" {
		t.Fatalf("refs = %+v, err = %v", refs, err)
	}

	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte(`{invalid`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := New().Open(context.Background(), sdk.Config{Settings: map[string]string{"export_path": bad}}); err == nil {
		t.Error("Open should fail on bad JSON")
	}
	if err := New().Open(context.Background(), sdk.Config{Settings: map[string]string{"export_path": filepath.Join(dir, "missing.json")}}); err == nil {
		t.Error("Open should fail on missing path")
	}
}

func TestSnowflakeLiveDefaultsFallbacksAndErrorsCoverage(t *testing.T) {
	lc, err := newLiveClient(sdk.Config{Settings: map[string]string{
		"account": "acct1",
		"user":    "u1",
		"tables":  " T1 , , T2 ",
	}})
	if err != nil {
		t.Fatalf("newLiveClient: %v", err)
	}
	if lc.timestampCol != defaultTimestampColumn {
		t.Errorf("timestampCol = %q, want %q", lc.timestampCol, defaultTimestampColumn)
	}
	if len(lc.tables) != 2 || lc.tables[0] != "T1" || lc.tables[1] != "T2" {
		t.Errorf("tables = %v, want [T1 T2]", lc.tables)
	}

	// Title fallback to CONTENT, blank ID skip, fetch not-found, and ALL PRIVILEGES grant.
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req sfStatementRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(req.Statement, "SHOW GRANTS"):
			_ = json.NewEncoder(w).Encode(sfAPIResponse{
				ResultSetMetaData: sfResultSetMetaData{
					RowType: []sfRowType{{Name: "privilege"}, {Name: "grantee_name"}},
				},
				Data: [][]string{
					{"ALL", "ROLE_ALL"},
					{"ALL PRIVILEGES", "ROLE_PRIV"},
					{"SELECT", "   "},
				},
			})
		case req.Bindings["1"].Value == "missing":
			_ = json.NewEncoder(w).Encode(sfAPIResponse{})
		case req.Bindings["1"].Value == "row-content-title":
			_ = json.NewEncoder(w).Encode(sfAPIResponse{
				ResultSetMetaData: sfResultSetMetaData{
					RowType: []sfRowType{{Name: "ID"}, {Name: "TITLE"}, {Name: "CONTENT"}, {Name: "LAST_MODIFIED"}},
				},
				Data: [][]string{{"row-content-title", "", "Fallback Title", "2026-07-01T00:00:00Z"}},
			})
		default:
			_ = json.NewEncoder(w).Encode(sfAPIResponse{
				ResultSetMetaData: sfResultSetMetaData{
					RowType: []sfRowType{{Name: "ID"}, {Name: "TITLE"}, {Name: "CONTENT"}, {Name: "LAST_MODIFIED"}},
				},
				Data: [][]string{
					{"  ", "Ignored", "Ignored", "2026-07-01T00:00:00Z"},
					{"row-content-title", "", "Fallback Title", "2026-07-01T00:00:00Z"},
				},
			})
		}
	})
	s, cleanup := openLiveSource(t, handler)
	defer cleanup()

	page, err := s.DeltaList(context.Background(), "")
	if err != nil || len(page.Changes) != 1 || page.Changes[0].DocRef.Title != "Fallback Title" {
		t.Fatalf("DeltaList = %+v, err = %v", page, err)
	}
	refs, _, err := s.List(context.Background(), "")
	if err != nil || len(refs) != 1 || refs[0].Title != "Fallback Title" {
		t.Fatalf("List = %+v, err = %v", refs, err)
	}
	doc, err := s.Fetch(context.Background(), "row-content-title")
	if err != nil || doc.Title != "Fallback Title" {
		t.Fatalf("Fetch = %+v, err = %v", doc, err)
	}
	if _, err := s.Fetch(context.Background(), "missing"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("Fetch missing err = %v, want not found", err)
	}
	acl, err := s.FetchACL(context.Background(), "row-content-title")
	if err != nil {
		t.Fatalf("FetchACL: %v", err)
	}
	if got := strings.Join(acl.ACL, ","); got != "role:ROLE_ALL,role:ROLE_PRIV" {
		t.Errorf("ACL = %q, want role:ROLE_ALL,role:ROLE_PRIV", got)
	}

	// HTTP error and invalid JSON error paths.
	errSrv, errCleanup := openLiveSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer errCleanup()
	if _, err := errSrv.DeltaList(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Errorf("DeltaList HTTP 500 err = %v", err)
	}
	if _, _, err := errSrv.List(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Errorf("List HTTP 500 err = %v", err)
	}
	if _, err := errSrv.Fetch(context.Background(), "id"); err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Errorf("Fetch HTTP 500 err = %v", err)
	}
	if _, err := errSrv.FetchACL(context.Background(), "id"); !errors.As(err, new(contentsource.ReadersUnknown)) || !strings.Contains(err.Error(), "HTTP 500") || contentsource.Refused(err) {
		t.Errorf("FetchACL HTTP 500 err = %v", err)
	}

	badJSONSrv, badJSONCleanup := openLiveSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{bad`))
	}))
	defer badJSONCleanup()
	if _, err := badJSONSrv.DeltaList(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "parse response") {
		t.Errorf("DeltaList bad JSON err = %v", err)
	}
}
