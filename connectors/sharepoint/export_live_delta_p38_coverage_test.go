// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package sharepoint

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/sdk"
)

func TestSharePointExportModeAndLifecycleP38(t *testing.T) {
	s := New()
	if s.Kind() != contentsource.ClassDocument {
		t.Fatalf("Kind = %q, want %q", s.Kind(), contentsource.ClassDocument)
	}
	if d := s.Descriptor(); d.Name != Name || d.Type != sdk.TypeContentSource || d.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected descriptor: %+v", d)
	}

	// Empty export_path succeeds with empty store.
	if err := s.Open(context.Background(), sdk.Config{}); err != nil {
		t.Fatalf("Open empty: %v", err)
	}
	refs, next, err := s.List(context.Background(), "")
	if err != nil || len(refs) != 0 || next != "" {
		t.Fatalf("List empty = (%d, %q, %v)", len(refs), next, err)
	}

	// Non-live mode rejects DeltaList and FetchACL.
	if _, err := s.DeltaList(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "requires live mode") {
		t.Errorf("DeltaList in export mode err = %v", err)
	}
	if _, err := s.FetchACL(context.Background(), "doc-1"); err == nil || !strings.Contains(err.Error(), "requires live mode") {
		t.Errorf("FetchACL in export mode err = %v", err)
	}

	// Export file with valid item + empty-ID item skipped + siteGroup & group ACLs + sensitivity label.
	dir := t.TempDir()
	expPath := filepath.Join(dir, "export.json")
	payload := `{
		"value": [
			{"id": "   ", "name": "Skipped"},
			{
				"id": "sp-100",
				"name": "Architecture.md",
				"parentReference": {"siteId": "site-eng", "path": "/drives/d1/root:/Docs"},
				"lastModifiedDateTime": "2026-07-10T11:22:33Z",
				"content": "Design notes",
				"sensitivityLabel": {"displayName": " Internal "},
				"permissions": [
					{"grantedToV2": {"siteGroup": {"displayName": "Owners"}, "group": {"displayName": "Engineering"}}}
				]
			}
		]
	}`
	if err := os.WriteFile(expPath, []byte(payload), 0o600); err != nil {
		t.Fatalf("write export: %v", err)
	}

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"export_path":    expPath,
		"credential_ref": "azure-keyvault:sharepoint#secret",
	}}); err != nil {
		t.Fatalf("Open export: %v", err)
	}
	doc, err := s.Fetch(context.Background(), "sp-100")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if doc.Classification != "internal" || len(doc.ExternalLabels) != 1 || doc.ExternalLabels[0] != "purview:internal" {
		t.Errorf("classification/labels = (%q, %v)", doc.Classification, doc.ExternalLabels)
	}
	if doc.Attributes["path"] != "/drives/d1/root:/Docs" {
		t.Errorf("path attribute = %q", doc.Attributes["path"])
	}

	// Canceled context honored by List and Fetch.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := s.List(ctx, ""); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled List err = %v", err)
	}
	if _, err := s.Fetch(ctx, "sp-100"); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled Fetch err = %v", err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close: %v", err)
	}
}

func TestSharePointLiveModeDeltaListFetchAndACLP38(t *testing.T) {
	// Missing site_id in live mode fails.
	missingSite := New()
	if err := missingSite.Open(context.Background(), sdk.Config{Settings: map[string]string{"mode": "live"}}); err == nil || !strings.Contains(err.Error(), "site_id is required") {
		t.Fatalf("expected site_id required error, got %v", err)
	}

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-graph-token" {
			t.Errorf("Authorization = %q, want Bearer test-graph-token", r.Header.Get("Authorization"))
		}
		switch {
		case strings.Contains(r.URL.Path, "/expired-delta"):
			w.WriteHeader(http.StatusGone)
		case strings.Contains(r.URL.Path, "/error-delta"):
			w.WriteHeader(http.StatusInternalServerError)
		case strings.HasSuffix(r.URL.Path, "/drive/root/delta"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"@odata.nextLink":  srv.URL + "/next-page",
				"@odata.deltaLink": srv.URL + "/delta-resume",
				"value": []map[string]any{
					{"id": "", "name": "ignored"},
					{"id": "doc-content", "name": "Notes.txt", "lastModifiedDateTime": "2026-07-01T10:00:00Z"},
					{"id": "doc-acl", "name": "Secret.docx", "sensitivityLabel": map[string]string{"displayName": "Confidential"}},
					{"id": "doc-del", "name": "Old.txt", "deleted": map[string]string{"state": "deleted"}},
				},
			})
		case r.URL.Path == "/drives/drv-9/items/doc-content/content":
			w.Header().Set("Content-Type", "text/markdown")
			w.Header().Set("Content-Disposition", `attachment; filename="Notes.md"`)
			_, _ = w.Write([]byte("# Hello SharePoint"))
		case r.URL.Path == "/drives/drv-9/items/doc-nocontenttype/content":
			// Deliberately omit Content-Type by clearing it after WriteHeader?
			// Standard net/http sniffs unless empty header slice is set.
			w.Header()["Content-Type"] = nil
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("raw"))
		case r.URL.Path == "/drives/drv-9/items/doc-acl":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":               "doc-acl",
				"sensitivityLabel": map[string]string{"displayName": "Restricted"},
				"permissions": []map[string]any{
					{"grantedToV2": map[string]any{"siteGroup": map[string]string{"displayName": "Members"}}},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode":           "live",
		"site_id":        "site-42",
		"drive_id":       "drv-9",
		"graph_base":     srv.URL,
		"credential_ref": "test-" + "graph-token",
	}}); err != nil {
		t.Fatalf("Open live: %v", err)
	}

	// DeltaList classifies content, ACL, and deleted changes and returns tokens.
	page, err := s.DeltaList(context.Background(), "")
	if err != nil {
		t.Fatalf("DeltaList: %v", err)
	}
	if page.Expired || page.NextToken != srv.URL+"/next-page" || page.ResumeToken != srv.URL+"/delta-resume" {
		t.Fatalf("unexpected delta page tokens: %+v", page)
	}
	if len(page.Changes) != 3 {
		t.Fatalf("changes = %d, want 3", len(page.Changes))
	}
	if page.Changes[0].ChangeKind != contentsource.ChangeContent || page.Changes[1].ChangeKind != contentsource.ChangeACL || page.Changes[2].ChangeKind != contentsource.ChangeDeleted {
		t.Errorf("change kinds = %v, %v, %v", page.Changes[0].ChangeKind, page.Changes[1].ChangeKind, page.Changes[2].ChangeKind)
	}

	// DeltaList 410 Gone sets Expired=true.
	expiredPage, err := s.DeltaList(context.Background(), srv.URL+"/expired-delta")
	if err != nil || !expiredPage.Expired {
		t.Fatalf("expected Expired=true on 410, got (%+v, %v)", expiredPage, err)
	}
	// DeltaList 500 returns error.
	if _, err := s.DeltaList(context.Background(), srv.URL+"/error-delta"); err == nil {
		t.Error("expected error on HTTP 500 delta")
	}

	// List in live mode filters out deleted items and returns NextLink.
	refs, nextCursor, err := s.List(context.Background(), "")
	if err != nil {
		t.Fatalf("List live: %v", err)
	}
	if len(refs) != 2 || nextCursor != srv.URL+"/next-page" {
		t.Fatalf("List live = (%d refs, %q), want (2, next-page)", len(refs), nextCursor)
	}

	// Fetch in live mode uses drives/{driveID} path and parses Content-Disposition filename.
	doc, err := s.Fetch(context.Background(), "doc-content")
	if err != nil {
		t.Fatalf("Fetch live: %v", err)
	}
	if doc.Title != "Notes.md" || doc.ContentType != "text/markdown" || doc.Body != "# Hello SharePoint" || doc.SpaceRef != "site:site-42" {
		t.Errorf("unexpected fetched doc: %+v", doc)
	}

	// Fetch without Content-Type falls back to application/octet-stream.
	rawDoc, err := s.Fetch(context.Background(), "doc-nocontenttype")
	if err != nil {
		t.Fatalf("Fetch raw: %v", err)
	}
	if rawDoc.ContentType != "application/octet-stream" {
		t.Errorf("ContentType = %q, want application/octet-stream", rawDoc.ContentType)
	}

	// FetchACL parses permissions and sensitivity label.
	aclRes, err := s.FetchACL(context.Background(), "doc-acl")
	if err != nil {
		t.Fatalf("FetchACL: %v", err)
	}
	if aclRes.Classification != "restricted" || len(aclRes.ExternalLabels) != 1 || aclRes.ExternalLabels[0] != "purview:restricted" {
		t.Errorf("unexpected ACLResult: %+v", aclRes)
	}
	if len(aclRes.ACL) != 1 || aclRes.ACL[0] != "group:Members" {
		t.Errorf("ACL = %v, want [group:Members]", aclRes.ACL)
	}
}

func TestSharePointHelpersP38(t *testing.T) {
	if got := contentDispositionTitle(""); got != "" {
		t.Errorf("empty header = %q", got)
	}
	if got := contentDispositionTitle("not a valid;;;header="); got != "" {
		t.Errorf("invalid header = %q", got)
	}
	if got := contentDispositionTitle(`attachment; filename="Report 2026.pdf"`); got != "Report 2026.pdf" {
		t.Errorf("filename = %q, want Report 2026.pdf", got)
	}
	if !parseTime("not-a-timestamp").IsZero() {
		t.Error("expected zero time on invalid timestamp")
	}
}
