// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package snowflake

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/sdk"
)

// openLiveSource starts an httptest.Server serving handler, opens a Source in
// live mode pointed at the test server, and returns the source + a cleanup func.
func openLiveSource(t *testing.T, handler http.Handler) (*Source, func()) {
	t.Helper()
	srv := httptest.NewServer(handler)
	s := New()
	cfg := sdk.Config{Settings: map[string]string{
		"mode":             "live",
		"account":          "xy12345.us-east-1",
		"user":             "TEST_USER",
		"warehouse":        "COMPUTE_WH",
		"database":         "ANALYTICS",
		"schema_name":      "PUBLIC",
		"tables":           "PRODUCTS",
		"timestamp_column": "LAST_MODIFIED",
		"credential_ref":   "test-jwt-token",
	}}
	if err := s.Open(context.Background(), cfg); err != nil {
		srv.Close()
		t.Fatalf("Open: %v", err)
	}
	// Override baseURL to point at the test server.
	s.live.baseURL = srv.URL
	return s, srv.Close
}

func TestSnowflakeDeltaListIncremental(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "expected POST", http.StatusMethodNotAllowed)
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/api/v2/statements") {
			http.Error(w, "wrong path", http.StatusNotFound)
			return
		}
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			http.Error(w, "missing auth", http.StatusUnauthorized)
			return
		}
		resp := sfAPIResponse{
			ResultSetMetaData: sfResultSetMetaData{
				NumRows: 2,
				RowType: []sfRowType{
					{Name: "ID"},
					{Name: "TITLE"},
					{Name: "CONTENT"},
					{Name: "LAST_MODIFIED"},
				},
			},
			Data: [][]string{
				{"ROW_1", "Product Alpha", "Alpha description", "2026-06-15T10:00:00Z"},
				{"ROW_2", "Product Beta", "Beta description", "2026-06-20T14:30:00Z"},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	})

	s, cleanup := openLiveSource(t, handler)
	defer cleanup()

	page, err := s.DeltaList(context.Background(), "2026-06-10T00:00:00Z")
	if err != nil {
		t.Fatalf("DeltaList: %v", err)
	}

	if page.Expired {
		t.Error("expected Expired=false")
	}
	if len(page.Changes) != 2 {
		t.Fatalf("expected 2 changes, got %d", len(page.Changes))
	}

	c0 := page.Changes[0]
	if c0.DocRef.DocID != "ROW_1" {
		t.Errorf("Changes[0].DocID = %q, want ROW_1", c0.DocRef.DocID)
	}
	if c0.DocRef.Title != "Product Alpha" {
		t.Errorf("Changes[0].Title = %q, want Product Alpha", c0.DocRef.Title)
	}
	if c0.ChangeKind != contentsource.ChangeContent {
		t.Errorf("Changes[0].ChangeKind = %q, want ChangeContent", c0.ChangeKind)
	}

	c1 := page.Changes[1]
	if c1.DocRef.DocID != "ROW_2" {
		t.Errorf("Changes[1].DocID = %q, want ROW_2", c1.DocRef.DocID)
	}

	if page.NextToken != "" {
		t.Errorf("NextToken = %q, want empty", page.NextToken)
	}
	if !strings.Contains(page.ResumeToken, "2026-06-20") {
		t.Errorf("ResumeToken = %q, want date containing 2026-06-20", page.ResumeToken)
	}
}

func TestSnowflakeDeltaListEmpty(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := sfAPIResponse{
			ResultSetMetaData: sfResultSetMetaData{
				NumRows: 0,
				RowType: []sfRowType{
					{Name: "ID"},
					{Name: "TITLE"},
					{Name: "CONTENT"},
					{Name: "LAST_MODIFIED"},
				},
			},
			Data: [][]string{},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	})

	s, cleanup := openLiveSource(t, handler)
	defer cleanup()

	page, err := s.DeltaList(context.Background(), "")
	if err != nil {
		t.Fatalf("DeltaList: %v", err)
	}
	if len(page.Changes) != 0 {
		t.Errorf("expected 0 changes, got %d", len(page.Changes))
	}
	if page.NextToken != "" {
		t.Errorf("NextToken = %q, want empty", page.NextToken)
	}
	if page.ResumeToken != "" {
		t.Errorf("ResumeToken = %q, want empty", page.ResumeToken)
	}
	if page.Expired {
		t.Error("expected Expired=false")
	}
}

func TestSnowflakeLiveListAndFetch(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req sfStatementRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		resp := sfAPIResponse{
			ResultSetMetaData: sfResultSetMetaData{
				NumRows: 1,
				RowType: []sfRowType{
					{Name: "ID"},
					{Name: "TITLE"},
					{Name: "CONTENT"},
					{Name: "LAST_MODIFIED"},
				},
			},
			Data: [][]string{{"ROW_1", "Product Alpha", "Alpha description", "2026-06-15T10:00:00Z"}},
		}
		if strings.Contains(req.Statement, `WHERE "ID" = ?`) && req.Bindings["1"].Value == "ROW_1" {
			resp.Data = [][]string{{"ROW_1", "Product Alpha", "Alpha JSON", "2026-06-15T10:00:00Z"}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	})
	s, cleanup := openLiveSource(t, handler)
	defer cleanup()

	refs, next, err := s.List(context.Background(), "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(refs) != 1 || refs[0].DocID != "ROW_1" || refs[0].Title != "Product Alpha" || next != "" {
		t.Fatalf("List refs/next = %+v/%q", refs, next)
	}
	doc, err := s.Fetch(context.Background(), "ROW_1")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if doc.Title != "Product Alpha" || doc.ContentType != "application/json" || !strings.Contains(doc.Body, `"CONTENT":"Alpha JSON"`) {
		t.Fatalf("doc = %+v", doc)
	}
}

func TestSnowflakeFetchACL(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := sfAPIResponse{
			ResultSetMetaData: sfResultSetMetaData{
				NumRows: 3,
				RowType: []sfRowType{
					{Name: "created_on"},
					{Name: "privilege"},
					{Name: "granted_on"},
					{Name: "name"},
					{Name: "granted_to"},
					{Name: "grantee_name"},
					{Name: "grant_option"},
					{Name: "granted_by"},
				},
			},
			Data: [][]string{
				{"2026-01-01", "SELECT", "TABLE", "PRODUCTS", "ROLE", "ANALYST_ROLE", "false", "SYSADMIN"},
				{"2026-01-01", "INSERT", "TABLE", "PRODUCTS", "ROLE", "ETL_ROLE", "false", "SYSADMIN"},
				{"2026-01-01", "OWNERSHIP", "TABLE", "PRODUCTS", "ROLE", "DATA_OWNER", "true", "SYSADMIN"},
				{"2026-01-01", "SELECT", "TABLE", "PRODUCTS", "ROLE", "DATA_ENGINEER", "false", "SYSADMIN"},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	})

	s, cleanup := openLiveSource(t, handler)
	defer cleanup()

	result, err := s.FetchACL(context.Background(), "PRODUCTS_ROW_42")
	if err != nil {
		t.Fatalf("FetchACL: %v", err)
	}

	// Expected: ANALYST_ROLE (SELECT), DATA_OWNER (OWNERSHIP), DATA_ENGINEER (SELECT).
	// ETL_ROLE has INSERT only, so excluded.
	got := strings.Join(result.ACL, ",")
	if !strings.Contains(got, "role:ANALYST_ROLE") {
		t.Errorf("ACL missing role:ANALYST_ROLE, got %q", got)
	}
	if !strings.Contains(got, "role:DATA_OWNER") {
		t.Errorf("ACL missing role:DATA_OWNER, got %q", got)
	}
	if !strings.Contains(got, "role:DATA_ENGINEER") {
		t.Errorf("ACL missing role:DATA_ENGINEER, got %q", got)
	}
	if strings.Contains(got, "role:ETL_ROLE") {
		t.Errorf("ACL should not contain role:ETL_ROLE (INSERT only), got %q", got)
	}

	// Snowflake has no native sensitivity labels.
	if len(result.ExternalLabels) != 0 {
		t.Errorf("ExternalLabels = %v, want empty", result.ExternalLabels)
	}
	if result.Classification != "" {
		t.Errorf("Classification = %q, want empty", result.Classification)
	}
}

func TestSnowflakeLiveRequiresAccountAndUser(t *testing.T) {
	s := New()
	err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode": "live",
		"user": "TEST_USER",
	}})
	if err == nil || !strings.Contains(err.Error(), "account is required") {
		t.Fatalf("expected account required error, got %v", err)
	}

	s2 := New()
	err = s2.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode":    "live",
		"account": "xy12345",
	}})
	if err == nil || !strings.Contains(err.Error(), "user is required") {
		t.Fatalf("expected user required error, got %v", err)
	}
}

func TestSnowflakeExportModeRejectsLiveMethods(t *testing.T) {
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"export_path": "testdata/snowflake.json",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	doc, err := s.Fetch(context.Background(), "PRODUCTS_ROW_42")
	if err != nil {
		t.Fatalf("Fetch export: %v", err)
	}
	if doc.Source != contentsource.SourceSnowflake {
		t.Errorf("Source = %q, want snowflake", doc.Source)
	}
	refs, next, err := s.List(context.Background(), "")
	if err != nil {
		t.Fatalf("List export: %v", err)
	}
	if len(refs) != 1 || refs[0].DocID != "PRODUCTS_ROW_42" || next != "" {
		t.Fatalf("List refs/next = %+v/%q, want PRODUCTS_ROW_42/empty", refs, next)
	}
	if _, err := s.DeltaList(context.Background(), ""); err == nil {
		t.Error("expected DeltaList to return error in export mode")
	}
	if _, err := s.FetchACL(context.Background(), "PRODUCTS_ROW_42"); err == nil {
		t.Error("expected FetchACL to return error in export mode")
	}
}

func TestSnowflakeRejectsSQLInjectionAndInvalidIdentifiers(t *testing.T) {
	// Invalid identifiers must be rejected at Open time.
	badConfigs := []struct {
		name string
		key  string
		val  string
	}{
		{"table_sqli", "tables", "PRODUCTS; DROP TABLE USERS--"},
		{"timestamp_col_sqli", "timestamp_column", "LAST_MODIFIED OR 1=1"},
		{"database_sqli", "database", `ANALYTICS"; DROP DATABASE PROD--`},
		{"schema_sqli", "schema_name", "PUBLIC; --"},
		{"account_host_injection", "account", "evil.com/path#"},
	}
	for _, tc := range badConfigs {
		t.Run(tc.name, func(t *testing.T) {
			cfg := map[string]string{
				"mode":             "live",
				"account":          "xy12345.us-east-1",
				"user":             "TEST_USER",
				"database":         "ANALYTICS",
				"schema_name":      "PUBLIC",
				"tables":           "PRODUCTS",
				"timestamp_column": "LAST_MODIFIED",
			}
			cfg[tc.key] = tc.val
			s := New()
			if err := s.Open(context.Background(), sdk.Config{Settings: cfg}); err == nil {
				t.Fatalf("expected Open to reject %s=%q", tc.key, tc.val)
			}
		})
	}

	// SQL injection in sinceToken must be rejected before issuing any HTTP call.
	called := false
	s, cleanup := openLiveSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))
	defer cleanup()

	if _, err := s.DeltaList(context.Background(), "2026-01-01T00:00:00Z' OR '1'='1"); err == nil {
		t.Fatal("expected DeltaList to reject SQLi sinceToken")
	}
	if called {
		t.Fatal("HTTP request was sent despite invalid sinceToken")
	}

	// Valid sinceToken must use parameterized binding rather than string interpolation.
	var captured sfStatementRequest
	s2, cleanup2 := openLiveSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&captured)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(sfAPIResponse{})
	}))
	defer cleanup2()

	if _, err := s2.DeltaList(context.Background(), "2026-06-10T00:00:00Z"); err != nil {
		t.Fatalf("DeltaList valid token: %v", err)
	}
	if !strings.Contains(captured.Statement, `WHERE "LAST_MODIFIED" > ?`) {
		t.Fatalf("Statement = %q, want parameterized WHERE clause", captured.Statement)
	}
	if captured.Bindings["1"].Value != "2026-06-10T00:00:00+00:00" {
		t.Fatalf("Bindings[1] = %+v, want 2026-06-10T00:00:00+00:00", captured.Bindings["1"])
	}
}

func TestSnowflakeFetchACLScopedToOriginatingTable(t *testing.T) {
	var grantTables []string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req sfStatementRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")

		switch {
		case strings.HasPrefix(req.Statement, `SELECT 1 FROM "ANALYTICS"."PUBLIC"."PUBLIC_DOCS"`):
			// SECRET_ROW is NOT in PUBLIC_DOCS.
			_ = json.NewEncoder(w).Encode(sfAPIResponse{})
		case strings.HasPrefix(req.Statement, `SELECT 1 FROM "ANALYTICS"."PUBLIC"."RESTRICTED_HR"`):
			if req.Bindings["1"].Value == "SECRET_ROW" {
				_ = json.NewEncoder(w).Encode(sfAPIResponse{Data: [][]string{{"1"}}})
				return
			}
			_ = json.NewEncoder(w).Encode(sfAPIResponse{})
		case strings.HasPrefix(req.Statement, `SHOW GRANTS ON TABLE "ANALYTICS"."PUBLIC"."RESTRICTED_HR"`):
			grantTables = append(grantTables, "RESTRICTED_HR")
			_ = json.NewEncoder(w).Encode(sfAPIResponse{
				ResultSetMetaData: sfResultSetMetaData{
					RowType: []sfRowType{{Name: "privilege"}, {Name: "grantee_name"}},
				},
				Data: [][]string{{"SELECT", "HR_ONLY_ROLE"}},
			})
		case strings.HasPrefix(req.Statement, `SHOW GRANTS ON TABLE "ANALYTICS"."PUBLIC"."PUBLIC_DOCS"`):
			grantTables = append(grantTables, "PUBLIC_DOCS")
			_ = json.NewEncoder(w).Encode(sfAPIResponse{
				ResultSetMetaData: sfResultSetMetaData{
					RowType: []sfRowType{{Name: "privilege"}, {Name: "grantee_name"}},
				},
				Data: [][]string{{"SELECT", "EVERYONE_ROLE"}},
			})
		default:
			http.Error(w, "unexpected sql: "+req.Statement, http.StatusBadRequest)
		}
	})

	srv := httptest.NewServer(handler)
	defer srv.Close()
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode":             "live",
		"account":          "xy12345.us-east-1",
		"user":             "TEST_USER",
		"database":         "ANALYTICS",
		"schema_name":      "PUBLIC",
		"tables":           "PUBLIC_DOCS,RESTRICTED_HR",
		"timestamp_column": "LAST_MODIFIED",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	s.live.baseURL = srv.URL

	res, err := s.FetchACL(context.Background(), "SECRET_ROW")
	if err != nil {
		t.Fatalf("FetchACL: %v", err)
	}
	if got := strings.Join(res.ACL, ","); got != "role:HR_ONLY_ROLE" {
		t.Fatalf("ACL = %q, want strictly role:HR_ONLY_ROLE (must not union PUBLIC_DOCS)", got)
	}
	if len(grantTables) != 1 || grantTables[0] != "RESTRICTED_HR" {
		t.Fatalf("SHOW GRANTS queried tables %v, want [RESTRICTED_HR]", grantTables)
	}

	// Unknown row must fail closed rather than unioning tables.
	if _, err := s.FetchACL(context.Background(), "MISSING_ROW"); !contentsource.Refused(err) {
		t.Fatal("expected FetchACL to fail closed for unknown docID")
	}
}

func TestSnowflakeLiveListAndDeltaPaginateBeyondSinglePage(t *testing.T) {
	allRows := map[string][][]string{
		"T1": {
			{"R1", "Title 1", "Body 1", "2026-06-01T00:00:00Z"},
			{"R2", "Title 2", "Body 2", "2026-06-02T00:00:00Z"},
			{"R3", "Title 3", "Body 3", "2026-06-03T00:00:00Z"},
		},
		"T2": {
			{"R4", "Title 4", "Body 4", "2026-06-04T00:00:00Z"},
		},
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req sfStatementRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		table := "T1"
		if strings.Contains(req.Statement, `"T2"`) {
			table = "T2"
		}
		offset := 0
		if strings.Contains(req.Statement, "OFFSET 2") {
			offset = 2
		}
		rows := allRows[table]
		if offset > len(rows) {
			offset = len(rows)
		}
		slice := rows[offset:]
		if len(slice) > 3 { // limit+1 = 3 for pageSize=2
			slice = slice[:3]
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(sfAPIResponse{
			ResultSetMetaData: sfResultSetMetaData{
				NumRows: len(slice),
				RowType: []sfRowType{
					{Name: "ID"},
					{Name: "TITLE"},
					{Name: "CONTENT"},
					{Name: "LAST_MODIFIED"},
				},
			},
			Data: slice,
		})
	})

	srv := httptest.NewServer(handler)
	defer srv.Close()
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode":             "live",
		"account":          "xy12345.us-east-1",
		"user":             "TEST_USER",
		"database":         "ANALYTICS",
		"schema_name":      "PUBLIC",
		"tables":           "T1,T2",
		"timestamp_column": "LAST_MODIFIED",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	s.live.baseURL = srv.URL
	s.live.pageSize = 2

	// Drain List across all pages and tables.
	var listIDs []string
	cursor := ""
	for {
		refs, next, err := s.List(context.Background(), cursor)
		if err != nil {
			t.Fatalf("List(cursor=%q): %v", cursor, err)
		}
		for _, ref := range refs {
			listIDs = append(listIDs, ref.DocID)
		}
		if next == "" {
			break
		}
		cursor = next
	}
	if got := strings.Join(listIDs, ","); got != "T1:R1,T1:R2,T1:R3,T2:R4" {
		t.Fatalf("List IDs = %q, want each row with its table", got)
	}

	// Drain DeltaList across all pages and tables; ResumeToken must be empty until final page.
	var deltaIDs []string
	token := ""
	var finalResume string
	pages := 0
	for {
		page, err := s.DeltaList(context.Background(), token)
		if err != nil {
			t.Fatalf("DeltaList(token=%q): %v", token, err)
		}
		pages++
		for _, c := range page.Changes {
			deltaIDs = append(deltaIDs, c.DocRef.DocID)
		}
		if page.NextToken != "" {
			if page.ResumeToken != "" {
				t.Fatalf("page %d set ResumeToken %q prematurely while NextToken=%q", pages, page.ResumeToken, page.NextToken)
			}
			token = page.NextToken
			continue
		}
		finalResume = page.ResumeToken
		break
	}
	if got := strings.Join(deltaIDs, ","); got != "T1:R1,T1:R2,T1:R3,T2:R4" {
		t.Fatalf("DeltaList IDs = %q, want each row with its table", got)
	}
	if finalResume != "2026-06-04T00:00:00Z" {
		t.Fatalf("final ResumeToken = %q, want 2026-06-04T00:00:00Z", finalResume)
	}
}
