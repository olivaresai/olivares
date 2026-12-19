// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gdrive

import (
	"context"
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

func TestGDriveHelpersAndMappingP35(t *testing.T) {
	t.Run("principalRef preserves opaque ID and hashes fallback email without PII", func(t *testing.T) {
		if got := principalRef("perm-123", "alice@example.com"); got != "perm-123" {
			t.Fatalf("principalRef with id = %q, want perm-123", got)
		}
		h1 := principalRef("  ", " Alice@Example.COM ")
		h2 := principalRef("", "alice@example.com")
		if h1 != h2 || !strings.HasPrefix(h1, "h:") || len(h1) != 18 || strings.Contains(h1, "alice") {
			t.Fatalf("unexpected hashed principalRef: h1=%q h2=%q", h1, h2)
		}
	})

	t.Run("contentTypeFor", func(t *testing.T) {
		cases := []struct {
			mime string
			want string
		}{
			{"application/vnd.google-apps.document", "text/plain"},
			{"application/vnd.google-apps.spreadsheet", "text/csv"},
			{"text/html", "text/html"},
			{"text/markdown", "text/markdown"},
			{"application/pdf", "text/plain"},
		}
		for _, tc := range cases {
			if got := contentTypeFor(tc.mime); got != tc.want {
				t.Errorf("contentTypeFor(%q) = %q, want %q", tc.mime, got, tc.want)
			}
		}
	})

	t.Run("parseTime and toDocument", func(t *testing.T) {
		if !parseTime("bad").IsZero() {
			t.Fatal("expected zero time for invalid input")
		}
		ts := parseTime("2026-06-01T09:30:00Z")
		if ts.IsZero() || ts.Location() != time.UTC {
			t.Fatalf("unexpected parsed time: %v", ts)
		}

		doc := toDocument(driveFile{
			ID:              "file-1",
			Name:            "Q2 Sheet",
			MimeType:        "application/vnd.google-apps.spreadsheet",
			ModifiedTime:    "2026-06-01T09:30:00Z",
			Parents:         []string{"fld-9"},
			ExportedContent: "a,b\n1,2",
			Permissions: []drivePermission{
				{ID: "u1", Type: "USER"},
				{ID: "", Type: "group", EmailAddress: "eng@example.com"},
				{Type: "domain", Domain: "example.com"},
				{Type: "domain", Domain: ""},
				{Type: "anyone"},
			},
			AppProperties: map[string]string{
				"sensitivity":       "confidential",
				"sensitivity_label": "Restricted",
			},
		})
		if doc.ContentType != "text/csv" || doc.SpaceRef != "folder:fld-9" || doc.Classification != "confidential" {
			t.Fatalf("unexpected doc fields: %+v", doc)
		}
		if len(doc.ExternalLabels) != 1 || doc.ExternalLabels[0] != "gdrive:restricted" {
			t.Fatalf("unexpected ExternalLabels: %v", doc.ExternalLabels)
		}
		if len(doc.ACL) != 4 {
			t.Fatalf("expected 4 ACL entries (blank domain omitted), got %v", doc.ACL)
		}
		for _, entry := range doc.ACL {
			if strings.Contains(entry, "eng@example.com") {
				t.Fatalf("PII email leaked into ACL: %v", doc.ACL)
			}
		}
	})
}

func TestGDriveExportModeAndContextP35(t *testing.T) {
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

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
		t.Fatalf("Open offline: %v", err)
	}
	if _, err := s.DeltaList(context.Background(), ""); err == nil {
		t.Fatal("expected DeltaList error outside live mode")
	}
	if _, err := s.FetchACL(context.Background(), "f1"); err == nil {
		t.Fatal("expected FetchACL error outside live mode")
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := s.List(canceled, ""); err == nil {
		t.Fatal("expected canceled List error")
	}
	if _, err := s.Fetch(canceled, "f1"); err == nil {
		t.Fatal("expected canceled Fetch error")
	}

	expFile := filepath.Join(t.TempDir(), "drive.json")
	if err := os.WriteFile(expFile, []byte(`{"files":[{"id":"","name":"skip"},{"id":"f-1","name":"Spec","mimeType":"text/markdown","exportedContent":"# Hi"}]}`), 0o600); err != nil {
		t.Fatalf("write export: %v", err)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"export_path": expFile}}); err != nil {
		t.Fatalf("Open export: %v", err)
	}
	refs, _, err := s.List(context.Background(), "")
	if err != nil || len(refs) != 1 || refs[0].DocID != "f-1" {
		t.Fatalf("unexpected export refs: %v err=%v", refs, err)
	}
}

func TestGDriveLiveClientHTTPPathsP35(t *testing.T) {
	t.Run("DeltaList, listLive, fetchLive, and FetchACL", func(t *testing.T) {
		var sawDriveQuery bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer tok-gd-p35" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			switch {
			case r.URL.Path == "/changes/startPageToken":
				_, _ = w.Write([]byte(`{"startPageToken":"tok-10"}`))
			case r.URL.Path == "/changes" && r.URL.Query().Get("pageToken") == "expired":
				w.WriteHeader(http.StatusGone)
			case r.URL.Path == "/changes":
				_, _ = w.Write([]byte(`{
					"nextPageToken":"tok-11",
					"newStartPageToken":"tok-12",
					"changes":[
						{"fileId":""},
						{"fileId":"del-1","removed":true},
						{"fileId":"doc-1","file":{"id":"doc-1","name":"Plan","mimeType":"application/vnd.google-apps.document","modifiedTime":"2026-06-01T00:00:00Z"}},
						{"fileId":"meta-only"}
					]
				}`))
			case r.URL.Path == "/files":
				if r.URL.Query().Get("driveId") == "drv-7" && r.URL.Query().Get("corpora") == "drive" && r.URL.Query().Get("pageToken") == "cur-1" {
					sawDriveQuery = true
				}
				_, _ = w.Write([]byte(`{"nextPageToken":"cur-2","files":[{"id":""},{"id":"f-1","name":"Notes","mimeType":"text/markdown","modifiedTime":"2026-06-01T00:00:00Z"}]}`))
			case r.URL.Path == "/files/gdoc-1/export":
				_, _ = w.Write([]byte("exported doc text"))
			case r.URL.Path == "/files/gdoc-1" && r.URL.Query().Get("fields") != "":
				_, _ = w.Write([]byte(`{"id":"gdoc-1","name":"Workspace Doc","mimeType":"application/vnd.google-apps.document","modifiedTime":"2026-06-01T00:00:00Z","parents":["parent-1"]}`))
			case r.URL.Path == "/files/bin-1" && r.URL.Query().Get("alt") == "media":
				w.Header().Set("Content-Type", "")
				_, _ = w.Write([]byte("rawbytes"))
			case r.URL.Path == "/files/bin-1" && strings.Contains(r.URL.Query().Get("fields"), "permissions"):
				_, _ = w.Write([]byte(`{
					"permissions":[
						{"id":"p1","type":"user"},
						{"type":"group","emailAddress":"sec@example.com"},
						{"type":"domain","domain":"example.com"},
						{"type":"anyone"}
					],
					"labels":[{"id":"lbl-1"},{"id":""}]
				}`))
			case r.URL.Path == "/files/bin-1":
				_, _ = w.Write([]byte(`{"id":"bin-1","name":"Blob","mimeType":"application/octet-stream"}`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		s := New()
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"mode":           "live",
			"api_base":       srv.URL,
			"drive_id":       "drv-7",
			"credential_ref": "tok-gd-p35",
		}}); err != nil {
			t.Fatalf("Open live: %v", err)
		}

		// DeltaList with empty token fetches startPageToken first.
		page, err := s.DeltaList(context.Background(), "")
		if err != nil {
			t.Fatalf("DeltaList: %v", err)
		}
		if page.NextToken != "tok-11" || page.ResumeToken != "tok-12" || len(page.Changes) != 3 {
			t.Fatalf("unexpected DeltaPage: %+v", page)
		}
		if page.Changes[0].ChangeKind != contentsource.ChangeDeleted || page.Changes[1].ChangeKind != contentsource.ChangeContent || page.Changes[2].DocRef.DocID != "meta-only" {
			t.Fatalf("unexpected delta entries: %+v", page.Changes)
		}

		// HTTP 410 Gone yields Expired=true.
		expPage, err := s.DeltaList(context.Background(), "expired")
		if err != nil || !expPage.Expired {
			t.Fatalf("expected Expired=true on 410, got %+v err=%v", expPage, err)
		}

		// List with shared drive + cursor.
		refs, next, err := s.List(context.Background(), "cur-1")
		if err != nil || !sawDriveQuery || next != "cur-2" || len(refs) != 1 || refs[0].ContentType != "text/markdown" {
			t.Fatalf("List live mismatch: refs=%v next=%q sawDrive=%v err=%v", refs, next, sawDriveQuery, err)
		}

		// Fetch Google Docs native file uses /export.
		gdoc, err := s.Fetch(context.Background(), "gdoc-1")
		if err != nil || gdoc.Body != "exported doc text" || gdoc.ContentType != "text/plain" || gdoc.SpaceRef != "folder:parent-1" {
			t.Fatalf("Fetch gdoc mismatch: %+v err=%v", gdoc, err)
		}

		// Fetch non-Google binary file uses ?alt=media.
		bdoc, err := s.Fetch(context.Background(), "bin-1")
		if err != nil || bdoc.Body != "rawbytes" {
			t.Fatalf("Fetch bin mismatch: %+v err=%v", bdoc, err)
		}

		// FetchACL maps permissions and labels.
		acl, err := s.FetchACL(context.Background(), "bin-1")
		if err != nil || len(acl.ACL) != 4 || len(acl.ExternalLabels) != 1 || acl.ExternalLabels[0] != "gdrive:lbl-1" {
			t.Fatalf("FetchACL mismatch: %+v err=%v", acl, err)
		}
	})

	t.Run("HTTP error and malformed JSON branches", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "badjson") {
				_, _ = w.Write([]byte(`{invalid`))
				return
			}
			http.Error(w, "upstream failure", http.StatusBadGateway)
		}))
		defer srv.Close()

		s := New()
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"mode":     "live",
			"api_base": srv.URL,
		}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		if _, err := s.DeltaList(context.Background(), ""); err == nil {
			t.Fatal("expected startPageToken HTTP error")
		}
		if _, err := s.DeltaList(context.Background(), "tok-1"); err == nil {
			t.Fatal("expected changes HTTP error")
		}
		if _, _, err := s.List(context.Background(), ""); err == nil {
			t.Fatal("expected list HTTP error")
		}
		if _, err := s.Fetch(context.Background(), "badjson"); err == nil {
			t.Fatal("expected metadata JSON parse error")
		}
		if _, err := s.FetchACL(context.Background(), "badjson"); err == nil {
			t.Fatal("expected ACL JSON parse error")
		}
		if _, err := s.FetchACL(context.Background(), "err502"); err == nil {
			t.Fatal("expected ACL HTTP 502 error")
		}
	})
}
