// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package snowflake

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/sdk"
)

func TestSourceMetadataAndExportEdgeCasesP37(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeContentSource || len(desc.ConfigFields) < 8 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	if s.Kind() != contentsource.ClassDocument {
		t.Fatalf("Kind() = %v, want ClassDocument", s.Kind())
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close() = %v", err)
	}

	// Empty export_path succeeds with empty store.
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
		t.Fatalf("Open empty export_path: %v", err)
	}
	refs, next, err := s.List(context.Background(), "")
	if err != nil || len(refs) != 0 || next != "" {
		t.Fatalf("List empty = (%v, %q, %v)", refs, next, err)
	}

	// Canceled context on List and Fetch.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := s.List(cctx, ""); err == nil {
		t.Fatal("List(canceled) = nil, want error")
	}
	if _, err := s.Fetch(cctx, "r1"); err == nil {
		t.Fatal("Fetch(canceled) = nil, want error")
	}

	// Export file with blank row ID skipped, share_name and attributes preserved.
	dir := t.TempDir()
	expFile := filepath.Join(dir, "rows.json")
	payload := `{
		"rows": [
			{"id": "  "},
			{
				"id": "row-1",
				"table_name": "DOCS",
				"title": "Q4 Summary",
				"content": "Revenue grew",
				"modified_at": "2026-04-10T08:00:00Z",
				"granted_roles": [" ANALYST ", "", "FINANCE"],
				"share_name": " PARTNER_SHARE ",
				"attributes": {"region": "eu"}
			}
		]
	}`
	if err := os.WriteFile(expFile, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"export_path": expFile}}); err != nil {
		t.Fatalf("Open export: %v", err)
	}
	doc, err := s.Fetch(context.Background(), "row-1")
	if err != nil {
		t.Fatalf("Fetch row-1: %v", err)
	}
	if doc.SpaceRef != "table:DOCS" || doc.Attributes["share_name"] != "PARTNER_SHARE" || doc.Attributes["region"] != "eu" {
		t.Fatalf("unexpected doc: %+v", doc)
	}
	if got := strings.Join(doc.ACL, ","); !strings.Contains(got, "role:ANALYST") || !strings.Contains(got, "role:FINANCE") {
		t.Fatalf("ACL = %v", doc.ACL)
	}

	// Non-live mode rejects live-only methods.
	if _, err := s.DeltaList(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "live mode") {
		t.Fatalf("DeltaList in export mode = %v", err)
	}
	if _, err := s.FetchACL(context.Background(), "row-1"); err == nil || !strings.Contains(err.Error(), "live mode") {
		t.Fatalf("FetchACL in export mode = %v", err)
	}
	if _, _, err := s.listLive(context.Background(), ""); err == nil {
		t.Fatal("listLive with nil liveClient = nil, want error")
	}
	if _, err := s.fetchLive(context.Background(), "row-1"); err == nil {
		t.Fatal("fetchLive with nil liveClient = nil, want error")
	}
}

func TestLiveHelpersAndConfigValidationP37(t *testing.T) {
	// Missing account and missing user errors.
	if _, err := newLiveClient(sdk.Config{Settings: map[string]string{"user": "u"}}); err == nil || !strings.Contains(err.Error(), "account") {
		t.Fatalf("newLiveClient missing account = %v", err)
	}
	if _, err := newLiveClient(sdk.Config{Settings: map[string]string{"account": "acc"}}); err == nil || !strings.Contains(err.Error(), "user") {
		t.Fatalf("newLiveClient missing user = %v", err)
	}

	lc, err := newLiveClient(sdk.Config{Settings: map[string]string{
		"account":     "xy12345.us-east-1",
		"user":        "svc_user",
		"database":    "PROD_DB",
		"schema_name": "PUBLIC",
		"tables":      " T1 , , OTHER_DB.SCH.T2 ",
	}})
	if err != nil {
		t.Fatalf("newLiveClient: %v", err)
	}
	if lc.timestampCol != defaultTimestampColumn || len(lc.tables) != 2 {
		t.Fatalf("unexpected liveClient: %+v", lc)
	}
	if got, err := lc.quotedFQTable("T1"); err != nil || got != `"PROD_DB"."PUBLIC"."T1"` {
		t.Errorf("quotedFQTable(T1) = (%q, %v)", got, err)
	}
	if got, err := lc.quotedFQTable("OTHER_DB.SCH.T2"); err != nil || got != `"OTHER_DB"."SCH"."T2"` {
		t.Errorf("quotedFQTable(qualified) = (%q, %v)", got, err)
	}

	meta := sfResultSetMetaData{RowType: []sfRowType{{Name: "id"}, {Name: "TITLE"}}}
	if idx := columnIndex(meta, "ID"); idx != 0 {
		t.Errorf("columnIndex(ID) = %d, want 0", idx)
	}
	if idx := columnIndex(meta, "MISSING"); idx != -1 {
		t.Errorf("columnIndex(MISSING) = %d, want -1", idx)
	}
	if got := cellValue([]string{"a"}, -1); got != "" {
		t.Errorf("cellValue(-1) = %q", got)
	}
	if got := cellValue([]string{"a"}, 5); got != "" {
		t.Errorf("cellValue(5) = %q", got)
	}
	rm := rowMap(meta, []string{"42"})
	if rm["id"] != "42" || rm["TITLE"] != "" {
		t.Errorf("rowMap = %+v", rm)
	}
	if got := stringMapValue(rm, "ID"); got != "42" {
		t.Errorf("stringMapValue(ID) = %q", got)
	}
	if got := stringMapValue(rm, "NOPE"); got != "" {
		t.Errorf("stringMapValue(NOPE) = %q", got)
	}
	if got, err := quoteIdent("table", "ITEMS"); err != nil || got != `"ITEMS"` {
		t.Errorf("quoteIdent(ITEMS) = (%q, %v)", got, err)
	}
	if _, err := quoteIdent("table", "bad;ident"); err == nil {
		t.Error("quoteIdent should reject invalid identifier")
	}
	if !parseTime("bad").IsZero() {
		t.Error("parseTime(bad) should be zero")
	}
	if got := parseTime("2026-06-01T12:00:00-02:00"); got.Location() != time.UTC || got.Hour() != 14 {
		t.Errorf("parseTime(offset) = %v", got)
	}
}

func TestLiveListFetchDeltaAndACLP37(t *testing.T) {
	var statements []string
	var gotAuth, gotTokenType string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotTokenType = r.Header.Get("X-Snowflake-Authorization-Token-Type")
		var req sfStatementRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		statements = append(statements, req.Statement)
		w.Header().Set("Content-Type", "application/json")

		switch {
		case strings.HasPrefix(req.Statement, "SHOW GRANTS ON TABLE"):
			_, _ = io.WriteString(w, `{
				"resultSetMetaData": {"numRows": 4, "rowType": [{"name":"privilege"},{"name":"grantee_name"}]},
				"data": [
					["SELECT", "READER_ROLE"],
					["OWNERSHIP", "OWNER_ROLE"],
					["INSERT", "WRITER_ONLY"],
					["ALL PRIVILEGES", ""]
				]
			}`)
		case req.Bindings["1"].Value == "missing":
			_, _ = io.WriteString(w, `{"resultSetMetaData":{"numRows":0,"rowType":[{"name":"ID"}]},"data":[]}`)
		case req.Bindings["1"].Value == "o'hare":
			if strings.Contains(req.Statement, `"PROD"."PUB"."T1"`) {
				_, _ = io.WriteString(w, `{"resultSetMetaData":{"numRows":0,"rowType":[{"name":"ID"}]},"data":[]}`)
				return
			}
			_, _ = io.WriteString(w, `{
				"resultSetMetaData":{"numRows":1,"rowType":[{"name":"ID"},{"name":"CONTENT"},{"name":"UPDATED_AT"}]},
				"data":[["o'hare","Fallback title from content","2026-06-05T11:00:00Z"]]
			}`)
		default:
			_, _ = io.WriteString(w, `{
				"resultSetMetaData":{"numRows":2,"rowType":[{"name":"ID"},{"name":"TITLE"},{"name":"CONTENT"},{"name":"UPDATED_AT"}]},
				"data":[
					["  ", "Ignored", "ignored", "2026-06-01T00:00:00Z"],
					["r-1", "", "Body fallback", "2026-06-04T09:00:00Z"]
				]
			}`)
		}
	}))
	defer srv.Close()

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode":             "live",
		"account":          "acct1",
		"user":             "svc",
		"warehouse":        "WH1",
		"database":         "PROD",
		"schema_name":      "PUB",
		"tables":           "T1, T2",
		"timestamp_column": "UPDATED_AT",
		"credential_ref":   "jwt-token-p37",
	}}); err != nil {
		t.Fatalf("Open live: %v", err)
	}
	s.live.baseURL = srv.URL
	s.live.http = srv.Client()

	// List live across 2 tables; blank IDs skipped and empty title falls back to content.
	refs1, next, err := s.List(context.Background(), "")
	if err != nil {
		t.Fatalf("List live page 1: %v", err)
	}
	if len(refs1) != 1 || !strings.HasPrefix(next, sfListCursorPrefix) || refs1[0].Title != "Body fallback" {
		t.Fatalf("List live page 1 = (%+v, %q)", refs1, next)
	}
	refs2, next2, err := s.List(context.Background(), next)
	if err != nil {
		t.Fatalf("List live page 2: %v", err)
	}
	if len(refs2) != 1 || next2 != "" || refs2[0].Title != "Body fallback" {
		t.Fatalf("List live page 2 = (%+v, %q)", refs2, next2)
	}
	if gotAuth != "Bearer jwt-token-p37" || gotTokenType != "KEYPAIR_JWT" {
		t.Fatalf("headers: auth=%q type=%q", gotAuth, gotTokenType)
	}

	// DeltaList with sinceToken drains both tables and sets ResumeToken on final page.
	delta1, err := s.DeltaList(context.Background(), "2026-06-01T00:00:00Z")
	if err != nil {
		t.Fatalf("DeltaList page 1: %v", err)
	}
	if len(delta1.Changes) != 1 || !strings.HasPrefix(delta1.NextToken, sfDeltaCursorPrefix) || delta1.ResumeToken != "" {
		t.Fatalf("DeltaList page 1 = %+v", delta1)
	}
	delta2, err := s.DeltaList(context.Background(), delta1.NextToken)
	if err != nil {
		t.Fatalf("DeltaList page 2: %v", err)
	}
	if len(delta2.Changes) != 1 || delta2.NextToken != "" || delta2.ResumeToken != "2026-06-04T09:00:00Z" {
		t.Fatalf("DeltaList page 2 = %+v", delta2)
	}

	// Fetch live escapes single quotes and falls through from T1 to T2.
	doc, err := s.Fetch(context.Background(), "o'hare")
	if err != nil {
		t.Fatalf("Fetch live: %v", err)
	}
	if doc.SpaceRef != "table:T2" || doc.Title != "Fallback title from content" || doc.ContentType != "application/json" {
		t.Fatalf("Fetch live doc = %+v", doc)
	}

	// Fetch live not found across all tables.
	if _, err := s.Fetch(context.Background(), "missing"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("Fetch missing = %v", err)
	}

	// FetchACL filters privileges properly.
	acl, err := s.FetchACL(context.Background(), "r-1")
	if err != nil {
		t.Fatalf("FetchACL: %v", err)
	}
	joined := strings.Join(acl.ACL, ",")
	if !strings.Contains(joined, "role:READER_ROLE") || !strings.Contains(joined, "role:OWNER_ROLE") || strings.Contains(joined, "WRITER_ONLY") {
		t.Fatalf("FetchACL = %v", acl.ACL)
	}

	// Non-200 HTTP status and malformed JSON errors.
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer errSrv.Close()
	s.live.baseURL = errSrv.URL
	if _, err := s.DeltaList(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Fatalf("DeltaList 500 = %v", err)
	}
	if _, err := s.FetchACL(context.Background(), "r-1"); err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Fatalf("FetchACL 500 = %v", err)
	}

	badJSONSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{broken`)
	}))
	defer badJSONSrv.Close()
	s.live.baseURL = badJSONSrv.URL
	if _, _, err := s.List(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "parse response") {
		t.Fatalf("List bad JSON = %v", err)
	}
}
