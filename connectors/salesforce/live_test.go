// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package salesforce

import (
	"context"
	"maps"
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
		"mode":           "live",
		"base_url":       srv.URL,
		"credential_ref": "test-token",
		"client_id":      "test-client",
		"username":       "test@example.com",
		"sobject_types":  "Knowledge__kav",
	}}
	if err := s.Open(context.Background(), cfg); err != nil {
		srv.Close()
		t.Fatalf("Open: %v", err)
	}
	return s, srv.Close
}

func TestSalesforceDeltaListIncremental(t *testing.T) {
	// Two records: one older, one newer than the sinceToken.
	fixture := []byte(`{
		"records": [
			{
				"attributes": {"type": "Knowledge__kav"},
				"Id": "ka0Dn000000001",
				"Name": "Old Article",
				"Description": "Older content.",
				"SystemModstamp": "2026-05-10T08:00:00.000Z",
				"OwnerId": "005Dn000001AAA"
			},
			{
				"attributes": {"type": "Knowledge__kav"},
				"Id": "ka0Dn000000002",
				"Name": "New Article",
				"Description": "Newer content.",
				"SystemModstamp": "2026-05-20T12:00:00.000Z",
				"OwnerId": "005Dn000001BBB"
			}
		]
	}`)

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			http.Error(w, "missing auth", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(fixture)
	})

	s, cleanup := openLiveSource(t, handler)
	defer cleanup()

	// Full sync (no sinceToken) should return both records.
	page, err := s.DeltaList(context.Background(), "")
	if err != nil {
		t.Fatalf("DeltaList: %v", err)
	}
	if page.Expired {
		t.Error("expected Expired=false")
	}
	if len(page.Changes) != 2 {
		t.Fatalf("expected 2 changes, got %d", len(page.Changes))
	}
	for i, c := range page.Changes {
		if c.ChangeKind != contentsource.ChangeContent {
			t.Errorf("Changes[%d].ChangeKind = %q, want ChangeContent", i, c.ChangeKind)
		}
	}

	if page.NextToken != "" {
		t.Errorf("NextToken = %q, want empty", page.NextToken)
	}
	for sobjectType, date := range readUpTo(t, page.ResumeToken) {
		if date != "2026-05-20T12:00:00Z" {
			t.Errorf("%s was read up to %q, want 2026-05-20T12:00:00Z", sobjectType, date)
		}
	}

	// Verify first record fields.
	c0 := page.Changes[0]
	if c0.DocRef.DocID != "ka0Dn000000001" {
		t.Errorf("Changes[0].DocID = %q", c0.DocRef.DocID)
	}
	if c0.DocRef.Title != "Old Article" {
		t.Errorf("Changes[0].Title = %q", c0.DocRef.Title)
	}
}

func TestSalesforceLiveListPaginates(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			http.Error(w, "missing auth", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/query/01gNEXT") {
			_, _ = w.Write([]byte(`{"done":true,"records":[{"Id":"ka0Dn00000000Ac","Name":"Second","SystemModstamp":"2026-07-01T11:00:00.000Z"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"done":false,"nextRecordsUrl":"/services/data/v59.0/query/01gNEXT","records":[{"Id":"ka0Dn00000000Ab","Name":"First","SystemModstamp":"2026-07-01T10:00:00.000Z"}]}`))
	})
	s, cleanup := openLiveSource(t, handler)
	defer cleanup()

	refs, next, err := s.List(context.Background(), "")
	if err != nil {
		t.Fatalf("List page1: %v", err)
	}
	if len(refs) != 1 || refs[0].DocID != "ka0Dn00000000Ab" || refs[0].Title != "First" || next == "" {
		t.Fatalf("page1 refs/next = %+v/%q", refs, next)
	}
	refs, next, err = s.List(context.Background(), next)
	if err != nil {
		t.Fatalf("List page2: %v", err)
	}
	if len(refs) != 1 || refs[0].DocID != "ka0Dn00000000Ac" || refs[0].Title != "Second" || next != "" {
		t.Fatalf("page2 refs/next = %+v/%q", refs, next)
	}
}

func TestSalesforceLiveFetchSerializesRecordJSON(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/sobjects/Knowledge__kav/ka0Dn00000000Ab") {
			http.Error(w, "unexpected path "+r.URL.Path, http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"attributes":{"type":"Knowledge__kav"},"Id":"ka0Dn00000000Ab","Name":"Article","Description":"Body","SystemModstamp":"2026-07-01T10:00:00.000Z","OwnerId":"005OWNER"}`))
	})
	s, cleanup := openLiveSource(t, handler)
	defer cleanup()

	doc, err := s.Fetch(context.Background(), "ka0Dn00000000Ab")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if doc.Title != "Article" || doc.ContentType != "application/json" || !strings.Contains(doc.Body, `"OwnerId":"005OWNER"`) {
		t.Fatalf("doc = %+v", doc)
	}
}

func TestSalesforceFetchACL(t *testing.T) {
	// sObject REST endpoint returns a single record (not a query result).
	fixture := []byte(`{
		"attributes": {"type": "Knowledge__kav"},
		"Id": "ka0Dn00000000Ab",
		"OwnerId": "005Dn00000OWNER1"
	}`)

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			http.Error(w, "missing auth", http.StatusUnauthorized)
			return
		}
		// Verify the request uses the sObject endpoint, not SOQL.
		if !strings.Contains(r.URL.Path, "/sobjects/") {
			http.Error(w, "expected sObject endpoint", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(fixture)
	})

	s, cleanup := openLiveSource(t, handler)
	defer cleanup()

	result, err := s.FetchACL(context.Background(), "ka0Dn00000000Ab")
	if err != nil {
		t.Fatalf("FetchACL: %v", err)
	}

	if got := strings.Join(result.ACL, ","); got != "owner:005Dn00000OWNER1" {
		t.Errorf("ACL = %q, want owner:005Dn00000OWNER1", got)
	}

	if len(result.ExternalLabels) != 0 {
		t.Errorf("ExternalLabels = %v, want empty", result.ExternalLabels)
	}
	if result.Classification != "" {
		t.Errorf("Classification = %q, want empty", result.Classification)
	}
}

func TestSalesforceFetchACLRejectsInvalidID(t *testing.T) {
	s := New()
	cfg := sdk.Config{Settings: map[string]string{
		"mode":          "live",
		"base_url":      "https://example.salesforce.com",
		"sobject_types": "Account",
	}}
	if err := s.Open(context.Background(), cfg); err != nil {
		t.Fatalf("Open: %v", err)
	}
	// SOQL injection attempt
	_, err := s.FetchACL(context.Background(), "' OR '1'='1")
	if err == nil || !strings.Contains(err.Error(), "invalid record ID") {
		t.Fatalf("expected invalid ID rejection, got %v", err)
	}
}

func TestSalesforceExportModeRejectsLiveMethods(t *testing.T) {
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"export_path": "testdata/salesforce.json",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	doc, err := s.Fetch(context.Background(), "ka0Dn000000EXAMPLE")
	if err != nil {
		t.Fatalf("Fetch export: %v", err)
	}
	if doc.Source != contentsource.SourceSalesforce {
		t.Errorf("Source = %q, want salesforce", doc.Source)
	}
	refs, next, err := s.List(context.Background(), "")
	if err != nil {
		t.Fatalf("List export: %v", err)
	}
	if len(refs) != 1 || refs[0].DocID != "ka0Dn000000EXAMPLE" || next != "" {
		t.Fatalf("List refs/next = %+v/%q", refs, next)
	}
	if _, err := s.DeltaList(context.Background(), ""); err == nil {
		t.Error("expected DeltaList to return error in export mode")
	}
	if _, err := s.FetchACL(context.Background(), "ka0Dn000000EXAMPLE"); err == nil {
		t.Error("expected FetchACL to return error in export mode")
	}
}

func TestSalesforceRejectsSOQLInjectionAndSSRF(t *testing.T) {
	// Invalid sobject_type rejected at Open time.
	sBad := New()
	if err := sBad.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode":          "live",
		"base_url":      "https://example.salesforce.com",
		"sobject_types": "Account,Case WHERE Id != ''",
	}}); err == nil {
		t.Fatal("expected Open to reject invalid sobject_type")
	}

	// Crafted sinceToken and cross-origin cursor must be rejected before sending Bearer token.
	called := false
	s, cleanup := openLiveSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))
	defer cleanup()

	if _, err := s.DeltaList(context.Background(), "2026-01-01T00:00:00Z OR Id != ''"); err == nil {
		t.Fatal("expected DeltaList to reject SOQL injection sinceToken")
	}
	if _, _, err := s.List(context.Background(), "https://evil.example/steal-bearer"); err == nil {
		t.Fatal("expected List to reject cross-origin cursor")
	}
	if _, _, err := s.List(context.Background(), "//evil.example/steal-bearer"); err == nil {
		t.Fatal("expected List to reject protocol-relative cursor")
	}
	if called {
		t.Fatal("HTTP request was sent despite rejected sinceToken/cursor")
	}

	// Malicious cross-origin nextRecordsUrl from server must be rejected.
	sPoison, cleanupPoison := openLiveSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"done":false,"nextRecordsUrl":"https://evil.example/exfil","records":[]}`))
	}))
	defer cleanupPoison()

	if _, _, err := sPoison.List(context.Background(), ""); err == nil {
		t.Fatal("expected List to reject cross-origin nextRecordsUrl")
	}
	if _, err := sPoison.DeltaList(context.Background(), ""); err == nil {
		t.Fatal("expected DeltaList to reject cross-origin nextRecordsUrl")
	}

	// Cross-origin 3xx redirect must be refused without leaking Bearer token.
	evilReached := false
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		evilReached = true
		w.WriteHeader(http.StatusOK)
	}))
	defer evil.Close()

	sRedir, cleanupRedir := openLiveSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evil.URL+"/steal", http.StatusFound)
	}))
	defer cleanupRedir()

	if _, _, err := sRedir.List(context.Background(), ""); err == nil {
		t.Fatal("expected List to refuse cross-origin redirect")
	}
	if evilReached {
		t.Fatal("cross-origin redirect destination was reached")
	}
}

func TestSalesforceMultiObjectAndMultiPagePagination(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		q := r.URL.Query().Get("q")
		switch {
		case strings.Contains(r.URL.Path, "/query/acc-p2"):
			_, _ = w.Write([]byte(`{"done":true,"records":[{"Id":"001Dn0000000002","Name":"Account 2","SystemModstamp":"2026-06-02T00:00:00.000Z"}]}`))
		case strings.Contains(q, "FROM Account"):
			_, _ = w.Write([]byte(`{"done":false,"nextRecordsUrl":"/services/data/v59.0/query/acc-p2","records":[{"Id":"001Dn0000000001","Name":"Account 1","SystemModstamp":"2026-06-01T00:00:00.000Z"}]}`))
		case strings.Contains(q, "FROM Case"):
			_, _ = w.Write([]byte(`{"done":true,"records":[{"Id":"500Dn0000000001","Name":"Case 1","SystemModstamp":"2026-06-05T00:00:00.000Z"}]}`))
		case strings.Contains(q, "FROM Knowledge__kav"):
			_, _ = w.Write([]byte(`{"done":true,"records":[{"Id":"ka0Dn0000000001","Name":"Article 1","SystemModstamp":"2026-06-03T00:00:00.000Z"}]}`))
		default:
			http.Error(w, "unexpected query "+r.URL.String(), http.StatusBadRequest)
		}
	})

	srv := httptest.NewServer(handler)
	defer srv.Close()
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode":           "live",
		"base_url":       srv.URL,
		"credential_ref": "test-token",
		"sobject_types":  "Account,Case,Knowledge__kav",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	// List must walk all pages of Account, then Case, then Knowledge__kav.
	var listIDs []string
	cursor := ""
	for {
		refs, next, err := s.List(context.Background(), cursor)
		if err != nil {
			t.Fatalf("List(%q): %v", cursor, err)
		}
		for _, r := range refs {
			listIDs = append(listIDs, r.DocID)
		}
		if next == "" {
			break
		}
		cursor = next
	}
	wantIDs := "001Dn0000000001,001Dn0000000002,500Dn0000000001,ka0Dn0000000001"
	if got := strings.Join(listIDs, ","); got != wantIDs {
		t.Fatalf("List IDs = %q, want %q", got, wantIDs)
	}

	// DeltaList must drain nextRecordsUrl and all SObject types before setting ResumeToken.
	var deltaIDs []string
	token := ""
	var finalResume string
	for {
		page, err := s.DeltaList(context.Background(), token)
		if err != nil {
			t.Fatalf("DeltaList(%q): %v", token, err)
		}
		for _, c := range page.Changes {
			deltaIDs = append(deltaIDs, c.DocRef.DocID)
		}
		if page.NextToken != "" {
			if page.ResumeToken != "" {
				t.Fatalf("ResumeToken %q set prematurely while NextToken=%q", page.ResumeToken, page.NextToken)
			}
			token = page.NextToken
			continue
		}
		finalResume = page.ResumeToken
		break
	}
	if got := strings.Join(deltaIDs, ","); got != wantIDs {
		t.Fatalf("DeltaList IDs = %q, want %q", got, wantIDs)
	}
	if got := readUpTo(t, finalResume); !maps.Equal(got, map[string]string{
		"Account": "2026-06-02T00:00:00Z", "Case": "2026-06-05T00:00:00Z", "Knowledge__kav": "2026-06-03T00:00:00Z",
	}) {
		t.Fatalf("read up to %v, want each type's own newest date", got)
	}
}

// A type can have no OwnerId, and Salesforce refuses a request for it. The whole record then
// says that it has no owner, which leaves its readers to the knowledge base, or it is of another
// type, whose owner counts. An answer that says nothing about the record is an error.
func TestSalesforceRecordWithoutOwner(t *testing.T) {
	const price, account, gone = "01u000000000001", "001000000000001", "001000000000009"
	for name, c := range map[string]struct {
		id              string
		asked           int // the status of the request for the owner of a price book entry
		acl             string
		denied, refused bool
	}{
		"a type without an owner":      {price, 400, "", false, false},
		"a record of another type":     {account, 400, "owner:005000000000001", false, false},
		"a record that is gone":        {gone, 400, "", true, true},
		"the request is refused":       {price, 403, "", true, true},
		"the service fails":            {price, 500, "", true, false},
		"another type after a failure": {account, 500, "owner:005000000000001", false, false},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch asksOwner := r.URL.Query().Has("fields"); {
				case strings.Contains(r.URL.Path, "/PricebookEntry/") && asksOwner:
					http.Error(w, `[{"errorCode":"INVALID_FIELD","message":"No such column 'OwnerId'"}]`, c.asked)
				case strings.HasSuffix(r.URL.Path, "/PricebookEntry/"+price):
					_, _ = w.Write([]byte(`{"Id":"` + price + `","Name":"Bolt"}`))
				case strings.HasSuffix(r.URL.Path, "/Account/"+account):
					_, _ = w.Write([]byte(`{"Id":"` + account + `","Name":"ACME","OwnerId":"005000000000001"}`))
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			s := New()
			if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
				"mode": "live", "base_url": srv.URL, "credential_ref": "test-token", "sobject_types": "PricebookEntry,Account"}}); err != nil {
				t.Fatalf("Open: %v", err)
			}
			res, err := s.FetchACL(context.Background(), c.id)
			if got := strings.Join(res.ACL, ","); got != c.acl || (err != nil) != c.denied || contentsource.Refused(err) != c.refused {
				t.Errorf("FetchACL = %q, %v; want %q, an error: %v, about this record: %v", got, err, c.acl, c.denied, c.refused)
			}
			if c.id == gone {
				return
			}
			want := c.acl
			if c.denied {
				want = contentsource.NoReader
			}
			doc, denied, err := contentsource.FetchWithPermissions(context.Background(), s, c.id)
			if got := strings.Join(doc.ACL, ","); err != nil || got != want || (denied != nil) != c.denied {
				t.Errorf("the document has readers %q, denied %v, %v; want %q, denied: %v", got, denied, err, want, c.denied)
			}
		})
	}
}
