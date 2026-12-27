// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gdrive

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/sdk"
)

type p68GDriveRoundTripper func(*http.Request) (*http.Response, error)

func (f p68GDriveRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func p68GDriveResp(status int, body, contentType string) *http.Response {
	h := make(http.Header)
	if contentType != "" {
		h.Set("Content-Type", contentType)
	}
	return &http.Response{
		StatusCode: status,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     h,
	}
}

func TestToDocumentPrincipalRefAndContentTypesP68(t *testing.T) {
	if got := principalRef("perm-123", "alice@example.com"); got != "perm-123" {
		t.Fatalf("principalRef with ID = %q, want perm-123", got)
	}
	h1 := principalRef("   ", " Alice@Example.com ")
	h2 := principalRef("", "alice@example.com")
	if h1 != h2 || !strings.HasPrefix(h1, "h:") || len(h1) != 18 || strings.Contains(h1, "alice") {
		t.Fatalf("principalRef hash unexpected: h1=%q h2=%q", h1, h2)
	}

	mimeCases := map[string]string{
		"application/vnd.google-apps.document":    "text/plain",
		"application/vnd.google-apps.spreadsheet": "text/csv",
		"text/html":                "text/html",
		"text/markdown":            "text/markdown",
		"application/octet-stream": "text/plain",
	}
	for mime, want := range mimeCases {
		if got := contentTypeFor(mime); got != want {
			t.Fatalf("contentTypeFor(%q) = %q, want %q", mime, got, want)
		}
	}

	doc := toDocument(driveFile{
		ID:              "file-1",
		Name:            "Roadmap",
		MimeType:        "application/vnd.google-apps.spreadsheet",
		ModifiedTime:    "2026-06-10T08:00:00Z",
		Parents:         []string{"folder-root", "folder-secondary"},
		ExportedContent: "col1,col2\n1,2",
		Permissions: []drivePermission{
			{ID: "u1", Type: "USER", EmailAddress: "u1@example.com"},
			{ID: "", Type: "group", EmailAddress: "eng@example.com"},
			{Type: "domain", Domain: "example.com"},
			{Type: "domain", Domain: ""},
			{Type: "anyone"},
		},
		AppProperties: map[string]string{
			"sensitivity":       "confidential",
			"sensitivity_label": "Restricted-P68",
		},
	})
	if doc.ContentType != "text/csv" || doc.SpaceRef != "folder:folder-root" || doc.Classification != "confidential" {
		t.Fatalf("doc fields unexpected: %+v", doc)
	}
	if len(doc.ExternalLabels) != 1 || doc.ExternalLabels[0] != "gdrive:restricted-p68" {
		t.Fatalf("ExternalLabels = %v, want [gdrive:restricted-p68]", doc.ExternalLabels)
	}
	for _, entry := range doc.ACL {
		if strings.Contains(entry, "@") {
			t.Fatalf("ACL leaked raw email: %q", entry)
		}
	}
}

func TestExportModeOpenAndContextCancelP68(t *testing.T) {
	s := New()
	if s.Kind() != contentsource.ClassDocument || s.Descriptor().Name != Name {
		t.Fatalf("Kind=%q Descriptor.Name=%q", s.Kind(), s.Descriptor().Name)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
		t.Fatalf("Open empty: %v", err)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "drive.json")
	payload := `{"files":[
		{"id":"  ","name":"Skip"},
		{"id":"doc-42","name":"Spec","mimeType":"text/markdown","modifiedTime":"invalid","exportedContent":"# Spec"}
	]}`
	if err := os.WriteFile(path, []byte(payload), 0o600); err != nil {
		t.Fatalf("write export: %v", err)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"export_path": path}}); err != nil {
		t.Fatalf("Open export: %v", err)
	}

	doc, err := s.Fetch(context.Background(), "doc-42")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if doc.ContentType != "text/markdown" || !doc.ModifiedAt.IsZero() {
		t.Fatalf("Fetch doc = %+v", doc)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := s.List(canceled, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("List canceled = %v", err)
	}
	if _, err := s.Fetch(canceled, "doc-42"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Fetch canceled = %v", err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestLiveListSharedDriveParamsAndErrorsP68(t *testing.T) {
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode":           "live",
		"drive_id":       "0ADriveShared123",
		"credential_ref": "gd-tok-p68",
		"api_base":       "https://drive.example.test/v3",
	}}); err != nil {
		t.Fatalf("Open live: %v", err)
	}

	var lastQuery string
	var lastAuth string
	s.live.http = &http.Client{Transport: p68GDriveRoundTripper(func(req *http.Request) (*http.Response, error) {
		lastQuery = req.URL.RawQuery
		lastAuth = req.Header.Get("Authorization")
		if req.URL.Query().Get("pageToken") == "err500" {
			return p68GDriveResp(500, "boom", "application/json"), nil
		}
		if req.URL.Query().Get("pageToken") == "badjson" {
			return p68GDriveResp(200, "{bad", "application/json"), nil
		}
		return p68GDriveResp(200, `{"nextPageToken":"tok-2","files":[{"id":"","name":"Skip"},{"id":"f-1","name":"Deck","mimeType":"text/html","modifiedTime":"2026-06-01T00:00:00Z"}]}`, "application/json"), nil
	})}

	refs, next, err := s.List(context.Background(), "tok-1")
	if err != nil {
		t.Fatalf("List live: %v", err)
	}
	if len(refs) != 1 || refs[0].DocID != "f-1" || refs[0].ContentType != "text/html" || next != "tok-2" {
		t.Fatalf("List live = (%+v, %q)", refs, next)
	}
	if lastAuth != "Bearer gd-tok-p68" || !strings.Contains(lastQuery, "corpora=drive") || !strings.Contains(lastQuery, "driveId=0ADriveShared123") || !strings.Contains(lastQuery, "pageToken=tok-1") {
		t.Fatalf("query=%q auth=%q", lastQuery, lastAuth)
	}

	if _, _, err := s.List(context.Background(), "err500"); err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Fatalf("err500 = %v", err)
	}
	if _, _, err := s.List(context.Background(), "badjson"); err == nil || !strings.Contains(err.Error(), "parse list response") {
		t.Fatalf("badjson = %v", err)
	}
}

func TestLiveFetchWorkspaceExportAndBinaryMediaP68(t *testing.T) {
	s := New()
	_ = s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode":     "live",
		"api_base": "https://drive.example.test/v3",
	}})

	s.live.http = &http.Client{Transport: p68GDriveRoundTripper(func(req *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(req.URL.Path, "/files/ws-doc/export"):
			return p68GDriveResp(200, "exported text body", "text/plain"), nil
		case strings.HasSuffix(req.URL.Path, "/files/ws-doc"):
			return p68GDriveResp(200, `{"id":"ws-doc","name":"Notes","mimeType":"application/vnd.google-apps.document","parents":["p-root"]}`, "application/json"), nil
		case strings.HasSuffix(req.URL.Path, "/files/bin-doc") && req.URL.Query().Get("alt") == "media":
			return p68GDriveResp(200, "raw-bytes", ""), nil
		case strings.HasSuffix(req.URL.Path, "/files/bin-doc"):
			return p68GDriveResp(200, `{"id":"bin-doc","name":"Archive","mimeType":"application/zip"}`, "application/json"), nil
		default:
			return p68GDriveResp(404, "missing", "application/json"), nil
		}
	})}

	wsDoc, err := s.Fetch(context.Background(), "ws-doc")
	if err != nil {
		t.Fatalf("Fetch workspace doc: %v", err)
	}
	if wsDoc.Body != "exported text body" || wsDoc.ContentType != "text/plain" || wsDoc.SpaceRef != "folder:p-root" {
		t.Fatalf("wsDoc unexpected: %+v", wsDoc)
	}

	binDoc, err := s.Fetch(context.Background(), "bin-doc")
	if err != nil {
		t.Fatalf("Fetch binary doc: %v", err)
	}
	if binDoc.Body != "raw-bytes" || binDoc.ContentType != "application/octet-stream" {
		t.Fatalf("binDoc unexpected: %+v", binDoc)
	}

	if _, err := s.Fetch(context.Background(), "missing-doc"); err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("missing doc err = %v", err)
	}
}

func TestDeltaListExpiredStartTokenAndFetchACLP68(t *testing.T) {
	exp := New()
	if _, err := exp.DeltaList(context.Background(), ""); err == nil {
		t.Fatal("DeltaList in export mode should fail")
	}
	if _, err := exp.FetchACL(context.Background(), "f1"); err == nil {
		t.Fatal("FetchACL in export mode should fail")
	}

	s := New()
	_ = s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode":     "live",
		"api_base": "https://drive.example.test/v3",
	}})
	s.live.http = &http.Client{Transport: p68GDriveRoundTripper(func(req *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(req.URL.Path, "/changes/startPageToken"):
			return p68GDriveResp(200, `{"startPageToken":"start-10"}`, "application/json"), nil
		case strings.HasSuffix(req.URL.Path, "/changes") && req.URL.Query().Get("pageToken") == "expired-tok":
			return p68GDriveResp(410, `gone`, "application/json"), nil
		case strings.HasSuffix(req.URL.Path, "/changes"):
			return p68GDriveResp(200, `{
				"nextPageToken":"next-11",
				"newStartPageToken":"resume-12",
				"changes":[
					{"fileId":""},
					{"fileId":"del-1","removed":true},
					{"fileId":"mod-1","file":{"id":"mod-1","name":"Doc","mimeType":"text/markdown","modifiedTime":"2026-06-01T00:00:00Z"}},
					{"fileId":"meta-1"}
				]
			}`, "application/json"), nil
		case strings.Contains(req.URL.Path, "/files/acl-doc/"):
			return p68GDriveResp(200, `{
				"permissions":[
					{"id":"p1","type":"user","emailAddress":"a@b.com"},
					{"id":"g1","type":"group"},
					{"type":"domain","domain":"acme.test"},
					{"type":"anyone"}
				],
				"labels":[{"id":""},{"id":"lbl-confidential"}]
			}`, "application/json"), nil
		default:
			return p68GDriveResp(404, "not found", "application/json"), nil
		}
	})}

	expired, err := s.DeltaList(context.Background(), "gdrive:expired-tok")
	if err != nil || !expired.Expired {
		t.Fatalf("410 Gone DeltaList = (%+v, %v), want Expired=true", expired, err)
	}

	page, err := s.DeltaList(context.Background(), "gdrive:start-10")
	if err != nil {
		t.Fatalf("DeltaList initial: %v", err)
	}
	if len(page.Changes) != 3 || page.NextToken != "gdrive:next-11" || page.ResumeToken != "" {
		t.Fatalf("DeltaList page = %+v", page)
	}
	if page.Changes[0].ChangeKind != contentsource.ChangeDeleted || page.Changes[1].ChangeKind != contentsource.ChangeContent || page.Changes[2].DocRef.DocID != "meta-1" {
		t.Fatalf("DeltaList changes unexpected: %+v", page.Changes)
	}

	aclRes, err := s.FetchACL(context.Background(), "acl-doc")
	if err != nil {
		t.Fatalf("FetchACL: %v", err)
	}
	if len(aclRes.ACL) != 4 || len(aclRes.ExternalLabels) != 1 || aclRes.ExternalLabels[0] != "gdrive:lbl-confidential" {
		t.Fatalf("FetchACL result = %+v", aclRes)
	}
}
