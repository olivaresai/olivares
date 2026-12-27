// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package notion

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
	"github.com/olivaresai/olivares/connectors/internal/content"
	"github.com/olivaresai/olivares/sdk"
)

func TestSourceMetadataAndExportEdgeCasesP37(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeContentSource || len(desc.ConfigFields) < 4 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	if s.Kind() != contentsource.ClassDocument {
		t.Fatalf("Kind() = %v, want ClassDocument", s.Kind())
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close() = %v", err)
	}

	// Empty export_path succeeds with empty doc store.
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
	if _, err := s.Fetch(cctx, "p1"); err == nil {
		t.Fatal("Fetch(canceled) = nil, want error")
	}

	// Export mode with malformed JSON and blank page ID skipping + user/group permissions.
	dir := t.TempDir()
	goodFile := filepath.Join(dir, "pages.json")
	payload := `{
		"pages": [
			{"id": "   "},
			{
				"id": "pg-user",
				"properties": {"title": {"title": [{"plain_text": "Runbook"}]}},
				"parent": {"type": "workspace"},
				"last_edited_time": "2026-05-01T10:00:00Z",
				"classification": " confidential ",
				"permissions": [
					{"type": "GROUP", "group_name": "ops"},
					{"type": "user", "user_id": "u-42"},
					{"type": "unknown", "user_id": "ignored"}
				],
				"blocks": [
					{"type": "paragraph", "text": "  "},
					{"type": "paragraph", "text": "Step 1"}
				]
			}
		]
	}`
	if err := os.WriteFile(goodFile, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"export_path": goodFile}}); err != nil {
		t.Fatalf("Open export: %v", err)
	}
	doc, err := s.Fetch(context.Background(), "pg-user")
	if err != nil {
		t.Fatalf("Fetch pg-user: %v", err)
	}
	if doc.Classification != "confidential" || doc.SpaceRef != "" || doc.Body != "Step 1" {
		t.Fatalf("unexpected doc: %+v", doc)
	}
	if doc.Attributes["parent_type"] != "workspace" {
		t.Fatalf("Attributes = %+v", doc.Attributes)
	}
	if !strings.Contains(strings.Join(doc.ACL, ","), "group:ops") || !strings.Contains(strings.Join(doc.ACL, ","), "user:u-42") {
		t.Fatalf("ACL = %v", doc.ACL)
	}

	// Non-live mode rejects live-only methods.
	if _, err := s.DeltaList(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "live mode") {
		t.Fatalf("DeltaList in export mode = %v", err)
	}
	if _, err := s.FetchACL(context.Background(), "pg-user"); err == nil || !strings.Contains(err.Error(), "live mode") {
		t.Fatalf("FetchACL in export mode = %v", err)
	}
	if _, _, err := s.listLive(context.Background(), ""); err == nil {
		t.Fatal("listLive with nil liveClient = nil, want error")
	}
	if _, err := s.fetchLive(context.Background(), "pg-user"); err == nil {
		t.Fatal("fetchLive with nil liveClient = nil, want error")
	}

	// Invalid JSON export file returns error.
	badFile := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badFile, []byte(`{not-json`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"export_path": badFile}}); err == nil {
		t.Fatal("Open bad JSON = nil, want error")
	}
}

func TestHelpersBlockPlainTextAndAppendP37(t *testing.T) {
	rt := []notionRichText{{PlainText: "hello "}, {PlainText: "world"}}
	tb := notionTextBlock{RichText: rt}

	cases := []struct {
		name  string
		block notionAPIBlock
		want  string
	}{
		{"paragraph", notionAPIBlock{Type: "paragraph", Paragraph: tb}, "hello world"},
		{"heading_1", notionAPIBlock{Type: "heading_1", Heading1: tb}, "hello world"},
		{"heading_2", notionAPIBlock{Type: "heading_2", Heading2: tb}, "hello world"},
		{"heading_3", notionAPIBlock{Type: "heading_3", Heading3: tb}, "hello world"},
		{"bulleted_list_item", notionAPIBlock{Type: "bulleted_list_item", BulletedListItem: tb}, "hello world"},
		{"numbered_list_item", notionAPIBlock{Type: "numbered_list_item", NumberedListItem: tb}, "hello world"},
		{"quote", notionAPIBlock{Type: "quote", Quote: tb}, "hello world"},
		{"code", notionAPIBlock{Type: "code", Code: tb}, "hello world"},
		{"to_do", notionAPIBlock{Type: "to_do", ToDo: tb}, "hello world"},
		{"toggle", notionAPIBlock{Type: "toggle", Toggle: tb}, "hello world"},
		{"callout", notionAPIBlock{Type: "callout", Callout: tb}, "hello world"},
		{"unsupported", notionAPIBlock{Type: "image"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := blockPlainText(tc.block); got != tc.want {
				t.Errorf("blockPlainText(%s) = %q, want %q", tc.name, got, tc.want)
			}
		})
	}

	// appendBlockText respects MaxBodyBytes boundary.
	var sb strings.Builder
	sb.WriteString(strings.Repeat("a", content.MaxBodyBytes-2))
	appendBlockText(&sb, "xyz")
	if sb.Len() > content.MaxBodyBytes {
		t.Fatalf("appendBlockText exceeded MaxBodyBytes: %d > %d", sb.Len(), content.MaxBodyBytes)
	}
	prevLen := sb.Len()
	appendBlockText(&sb, "more")
	if sb.Len() != prevLen {
		t.Fatalf("appendBlockText wrote past MaxBodyBytes: %d != %d", sb.Len(), prevLen)
	}

	// parseTime valid and invalid.
	if !parseTime("not-a-time").IsZero() {
		t.Fatal("parseTime(invalid) should be zero")
	}
	if got := parseTime("2026-06-01T12:00:00+02:00"); got.Location() != time.UTC || got.Hour() != 10 {
		t.Fatalf("parseTime(offset) = %v, want 10:00 UTC", got)
	}

	// notionPageTitle empty.
	if got := notionPageTitle(notionSearchPage{}); got != "" {
		t.Fatalf("notionPageTitle(empty) = %q", got)
	}
}

func TestLiveListFetchDeltaAndACLP37(t *testing.T) {
	var listCursorSeen string
	var gotVersion, gotAuth string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotVersion = r.Header.Get("Notion-Version")
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/search":
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			if c, ok := req["start_cursor"].(string); ok {
				listCursorSeen = c
				if c == "cur-2" {
					_, _ = io.WriteString(w, `{"results": [], "has_more": false, "next_cursor": null}`)
					return
				}
			}
			_, _ = io.WriteString(w, `{
				"results": [
					{"object":"page","id":"  ","last_edited_time":"2026-06-01T00:00:00Z"},
					{"object":"page","id":"p-old","last_edited_time":"2026-05-01T00:00:00Z","properties":{"title":{"title":[{"plain_text":"Old"}]}}},
					{"object":"page","id":"p-new","last_edited_time":"2026-06-02T15:30:00Z","properties":{"title":{"title":[{"plain_text":"New"}]}}}
				],
				"has_more": true,
				"next_cursor": " cur-2 "
			}`)
		case "/blocks/p-new/children":
			if r.URL.Query().Get("start_cursor") == "" {
				_, _ = io.WriteString(w, `{
					"results": [
						{"type":"heading_1","heading_1":{"rich_text":[{"plain_text":"Title"}]}},
						{"type":"divider"}
					],
					"has_more": true,
					"next_cursor": "blk-2"
				}`)
				return
			}
			_, _ = io.WriteString(w, `{
				"results": [
					{"type":"quote","quote":{"rich_text":[{"plain_text":"Quoted text"}]}}
				],
				"has_more": false
			}`)
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer srv.Close()

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode":           "live",
		"base_url":       srv.URL + "/",
		"credential_ref": "tok-live-p37",
	}}); err != nil {
		t.Fatalf("Open live: %v", err)
	}

	// List with cursor.
	refs, next, err := s.List(context.Background(), "cur-1")
	if err != nil {
		t.Fatalf("List live: %v", err)
	}
	if len(refs) != 2 || next != "cur-2" || listCursorSeen != "cur-1" {
		t.Fatalf("List live = (%+v, %q), cursorSeen=%q", refs, next, listCursorSeen)
	}
	if gotVersion != notionAPIVersion || gotAuth != "Bearer tok-live-p37" {
		t.Fatalf("headers: version=%q auth=%q", gotVersion, gotAuth)
	}

	// DeltaList with valid sinceToken filters out p-old.
	delta, err := s.DeltaList(context.Background(), "2026-06-01T00:00:00Z")
	if err != nil {
		t.Fatalf("DeltaList: %v", err)
	}
	if len(delta.Changes) != 1 || delta.Changes[0].DocRef.DocID != "p-new" || delta.ResumeToken != "2026-06-02T15:30:00Z" {
		t.Fatalf("DeltaList = %+v", delta)
	}

	// DeltaList with invalid sinceToken falls back to returning all pages.
	deltaAll, err := s.DeltaList(context.Background(), "not-a-timestamp")
	if err != nil || len(deltaAll.Changes) != 2 {
		t.Fatalf("DeltaList(bad token) = (%+v, %v)", deltaAll, err)
	}

	// Fetch across two block pages.
	doc, err := s.Fetch(context.Background(), "p-new")
	if err != nil {
		t.Fatalf("Fetch live: %v", err)
	}
	if doc.Body != "Title\nQuoted text" || doc.ContentType != "text/plain" {
		t.Fatalf("Fetch live doc = %+v", doc)
	}

	// FetchACL in live mode and with canceled context.
	acl, err := s.FetchACL(context.Background(), "p-new")
	if err != nil || len(acl.ACL) != 1 || acl.ACL[0] != "workspace:shared" {
		t.Fatalf("FetchACL = (%+v, %v)", acl, err)
	}
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.FetchACL(cctx, "p-new"); err == nil {
		t.Fatal("FetchACL(canceled) = nil, want error")
	}

	// HTTP error and invalid JSON handling.
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer errSrv.Close()
	sErr := New()
	_ = sErr.Open(context.Background(), sdk.Config{Settings: map[string]string{"mode": "live", "base_url": errSrv.URL}})
	if _, _, err := sErr.List(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Fatalf("List 502 = %v", err)
	}
	if _, err := sErr.DeltaList(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Fatalf("DeltaList 502 = %v", err)
	}
	if _, err := sErr.Fetch(context.Background(), "p1"); err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Fatalf("Fetch 502 = %v", err)
	}
}
