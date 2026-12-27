// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package salesforce

import (
	"context"
	"maps"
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

func TestSalesforceHelpersAndValidationP35(t *testing.T) {
	t.Run("validSalesforceID", func(t *testing.T) {
		cases := []struct {
			id   string
			want bool
		}{
			{"0015g00000ABCde", true},
			{"0015g00000ABCdeFGH", true},
			{"", false},
			{"0015g00000ABCd", false},
			{"0015g00000ABCdeF", false},
			{"0015g00000ABCdeFGHI", false},
			{"0015g00000ABCd'", false},
			{"0015g00000ABCd/", false},
			{"0015g00000ABCd-", false},
		}
		for _, tc := range cases {
			if got := validSalesforceID(tc.id); got != tc.want {
				t.Errorf("validSalesforceID(%q) = %v, want %v", tc.id, got, tc.want)
			}
		}
	})

	t.Run("buildSOQL", func(t *testing.T) {
		full, err := buildSOQL("Case", "")
		if err != nil || strings.Contains(full, "WHERE") || !strings.Contains(full, "FROM Case ORDER BY") {
			t.Fatalf("unexpected full SOQL: %q err=%v", full, err)
		}
		inc, err := buildSOQL("Account", "2026-05-01T00:00:00Z")
		if err != nil || !strings.Contains(inc, "WHERE SystemModstamp > 2026-05-01T00:00:00Z") {
			t.Fatalf("unexpected incremental SOQL: %q err=%v", inc, err)
		}
	})

	t.Run("parseTime", func(t *testing.T) {
		if !parseTime("not-a-timestamp").IsZero() {
			t.Fatal("expected zero time for invalid timestamp")
		}
		got := parseTime(" 2026-05-15T14:22:00.000Z ")
		if got.IsZero() || got.Location() != time.UTC || got.Year() != 2026 {
			t.Fatalf("unexpected parsed time: %v", got)
		}
	})

	t.Run("toDocument", func(t *testing.T) {
		var r sfRecord
		r.Attributes.Type = "Case"
		r.ID = "5005g00000ABCde"
		r.Name = "Outage"
		r.Description = "Details"
		r.OwnerID = "0055g00000XYZ12"
		r.SharingModel = "Private"
		r.SystemModstamp = "2026-05-15T14:22:00.000Z"

		doc := toDocument(r)
		if doc.Source != contentsource.SourceSalesforce || doc.SpaceRef != "sobject:Case" || doc.Attributes["sobject_type"] != "Case" {
			t.Fatalf("unexpected document metadata: %+v", doc)
		}
		if len(doc.ACL) != 2 {
			t.Fatalf("expected 2 ACL entries, got %v", doc.ACL)
		}
	})
}

func TestSalesforceOpenExportAndContextP35(t *testing.T) {
	s := New()
	if s.Kind() != contentsource.ClassDocument {
		t.Fatalf("Kind = %v, want ClassDocument", s.Kind())
	}
	if d := s.Descriptor(); d.Name != Name || len(d.ConfigFields) == 0 {
		t.Fatalf("unexpected descriptor: %+v", d)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Empty export_path succeeds with 0 docs.
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
		t.Fatalf("Open empty export: %v", err)
	}
	refs, _, err := s.List(context.Background(), "")
	if err != nil || len(refs) != 0 {
		t.Fatalf("expected empty list, got refs=%v err=%v", refs, err)
	}

	// Canceled context short-circuits List and Fetch.
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := s.List(canceled, ""); err == nil {
		t.Fatal("expected error on canceled List")
	}
	if _, err := s.Fetch(canceled, "0015g00000ABCde"); err == nil {
		t.Fatal("expected error on canceled Fetch")
	}

	// Non-live mode rejects DeltaList and FetchACL.
	if _, err := s.DeltaList(context.Background(), ""); err == nil {
		t.Fatal("expected DeltaList error outside live mode")
	}
	if _, err := s.FetchACL(context.Background(), "0015g00000ABCde"); err == nil {
		t.Fatal("expected FetchACL error outside live mode")
	}

	// Valid export skips blank record IDs.
	dir := t.TempDir()
	expFile := filepath.Join(dir, "export.json")
	if err := os.WriteFile(expFile, []byte(`{"records":[{"Id":"","Name":"Skip"},{"Id":"0015g00000ABCde","Name":"Acme","attributes":{"type":"Account"}}]}`), 0o600); err != nil {
		t.Fatalf("write export: %v", err)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"export_path": expFile}}); err != nil {
		t.Fatalf("Open export: %v", err)
	}
	refs, _, err = s.List(context.Background(), "")
	if err != nil || len(refs) != 1 || refs[0].DocID != "0015g00000ABCde" {
		t.Fatalf("unexpected export refs: %v err=%v", refs, err)
	}
}

func TestSalesforceLiveClientHTTPPathsP35(t *testing.T) {
	t.Run("newLiveClient requires base_url and sets defaults", func(t *testing.T) {
		if _, err := newLiveClient(sdk.Config{Settings: map[string]string{}}); err == nil {
			t.Fatal("expected error when base_url is missing")
		}
		lc, err := newLiveClient(sdk.Config{Settings: map[string]string{
			"base_url":      "https://org.example.com/",
			"sobject_types": "Account, , Case ",
		}})
		if err != nil {
			t.Fatalf("newLiveClient: %v", err)
		}
		if lc.baseURL != "https://org.example.com" || len(lc.sobjectTypes) != 2 {
			t.Fatalf("unexpected liveClient: %+v", lc)
		}
	})

	const recID = "0015g00000ABCde"

	t.Run("DeltaList, listLive, fetchLive, and FetchACL happy paths", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer tok-p35" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			switch {
			case strings.HasSuffix(r.URL.Path, "/query") && strings.Contains(r.URL.RawQuery, "Account"):
				_, _ = w.Write([]byte(`{"records":[{"Id":"","Name":"blank"},{"Id":"0015g00000ABCde","Name":"Acme","SystemModstamp":"2026-05-15T10:00:00.000Z"}],"nextRecordsUrl":"/services/data/v59.0/query/next-1"}`))
			case strings.HasSuffix(r.URL.Path, "/query/next-1"):
				_, _ = w.Write([]byte(`{"records":[{"Id":"0015g00000ABCdf","Name":"Beta","SystemModstamp":"2026-05-16T12:00:00.000Z"}],"done":true}`))
			case strings.HasSuffix(r.URL.Path, "/query") && strings.Contains(r.URL.RawQuery, "Case"):
				_, _ = w.Write([]byte(`{"records":[{"Id":"5005g00000CASE1","Name":"Case1","SystemModstamp":"2026-05-17T09:00:00.000Z"}]}`))
			case strings.Contains(r.URL.Path, "/sobjects/Account/"):
				http.NotFound(w, r)
			case strings.Contains(r.URL.Path, "/sobjects/Case/"):
				_, _ = w.Write([]byte(`{"Name":"Case Record","OwnerId":"0055g00000OWNER","SharingModel":"PublicRead"}`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		s := New()
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"mode":           "live",
			"base_url":       srv.URL,
			"credential_ref": "tok-p35",
			"sobject_types":  "Account,Case",
		}}); err != nil {
			t.Fatalf("Open live: %v", err)
		}

		var allChanges []contentsource.DeltaEntry
		var page contentsource.DeltaPage
		token := "2026-05-01T00:00:00Z"
		for {
			var err error
			page, err = s.DeltaList(context.Background(), token)
			if err != nil {
				t.Fatalf("DeltaList(%q): %v", token, err)
			}
			allChanges = append(allChanges, page.Changes...)
			if page.NextToken == "" {
				break
			}
			token = page.NextToken
		}
		if len(allChanges) != 3 || !maps.Equal(readUpTo(t, page.ResumeToken), map[string]string{"Account": "2026-05-16T12:00:00Z", "Case": "2026-05-17T09:00:00Z"}) {
			t.Fatalf("unexpected DeltaPage: changes=%d final=%+v", len(allChanges), page)
		}

		var allRefs []contentsource.DocRef
		cursor := ""
		for {
			refs, next, err := s.List(context.Background(), cursor)
			if err != nil {
				t.Fatalf("List(%q): %v", cursor, err)
			}
			allRefs = append(allRefs, refs...)
			if next == "" {
				break
			}
			cursor = next
		}
		if len(allRefs) != 3 {
			t.Fatalf("List drained %d refs, want 3: %+v", len(allRefs), allRefs)
		}

		doc, err := s.Fetch(context.Background(), recID)
		if err != nil {
			t.Fatalf("Fetch live: %v", err)
		}
		if doc.DocID != recID || doc.SpaceRef != "sobject:Case" || len(doc.ACL) != 2 {
			t.Fatalf("unexpected fetched doc: %+v", doc)
		}

		aclRes, err := s.FetchACL(context.Background(), recID)
		if err != nil || len(aclRes.ACL) != 1 || aclRes.ACL[0] != "owner:0055g00000OWNER" {
			t.Fatalf("unexpected FetchACL: %+v err=%v", aclRes, err)
		}
	})

	t.Run("error branches: invalid ID, HTTP errors, bad JSON, not found", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case strings.Contains(r.URL.RawQuery, "BadJSON"):
				_, _ = w.Write([]byte(`{broken`))
			case strings.Contains(r.URL.Path, "/sobjects/ServerErr/"):
				http.Error(w, "boom", http.StatusInternalServerError)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		s := New()
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"mode":          "live",
			"base_url":      srv.URL,
			"sobject_types": "BadJSON",
		}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		if _, err := s.DeltaList(context.Background(), ""); err == nil {
			t.Fatal("expected DeltaList JSON parse error")
		}
		if _, _, err := s.List(context.Background(), ""); err == nil {
			t.Fatal("expected List JSON parse error")
		}
		if _, err := s.Fetch(context.Background(), "bad-id!"); err == nil {
			t.Fatal("expected Fetch invalid ID error")
		}
		if _, err := s.FetchACL(context.Background(), "bad-id!"); err == nil {
			t.Fatal("expected FetchACL invalid ID error")
		}
		if _, err := s.Fetch(context.Background(), recID); err == nil {
			t.Fatal("expected Fetch not-found error")
		}
		if _, err := s.FetchACL(context.Background(), recID); err == nil {
			t.Fatal("expected FetchACL not-found error")
		}

		s.live.sobjectTypes = []string{"ServerErr"}
		if _, err := s.Fetch(context.Background(), recID); err == nil {
			t.Fatal("expected Fetch HTTP 500 error")
		}
	})
}
