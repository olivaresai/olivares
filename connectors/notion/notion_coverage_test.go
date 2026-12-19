// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package notion

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/connectors/internal/content"
	"github.com/olivaresai/olivares/sdk"
)

func TestNotionDescriptorAndLifecycleCoverage(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name {
		t.Errorf("Name = %q, want %q", d.Name, Name)
	}
	if d.Type != sdk.TypeContentSource {
		t.Errorf("Type = %q, want %q", d.Type, sdk.TypeContentSource)
	}
	if s.Kind() != contentsource.ClassDocument {
		t.Errorf("Kind = %q, want %q", s.Kind(), contentsource.ClassDocument)
	}
	if len(d.ConfigFields) < 4 {
		t.Errorf("ConfigFields len = %d, want >= 4", len(d.ConfigFields))
	}

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
		t.Fatalf("Open empty: %v", err)
	}
	refs, next, err := s.List(context.Background(), "")
	if err != nil || len(refs) != 0 || next != "" {
		t.Fatalf("empty List = %v, %q, %v", refs, next, err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestNotionBlockPlainTextCoverage(t *testing.T) {
	rt := func(parts ...string) notionTextBlock {
		out := notionTextBlock{RichText: make([]notionRichText, 0, len(parts))}
		for _, p := range parts {
			out.RichText = append(out.RichText, notionRichText{PlainText: p})
		}
		return out
	}
	tests := []struct {
		name  string
		block notionAPIBlock
		want  string
	}{
		{name: "paragraph", block: notionAPIBlock{Type: "paragraph", Paragraph: rt("a", "b")}, want: "ab"},
		{name: "heading_1", block: notionAPIBlock{Type: "heading_1", Heading1: rt("h1")}, want: "h1"},
		{name: "heading_2", block: notionAPIBlock{Type: "heading_2", Heading2: rt("h2")}, want: "h2"},
		{name: "heading_3", block: notionAPIBlock{Type: "heading_3", Heading3: rt("h3")}, want: "h3"},
		{name: "bulleted_list_item", block: notionAPIBlock{Type: "bulleted_list_item", BulletedListItem: rt("item")}, want: "item"},
		{name: "numbered_list_item", block: notionAPIBlock{Type: "numbered_list_item", NumberedListItem: rt("1")}, want: "1"},
		{name: "quote", block: notionAPIBlock{Type: "quote", Quote: rt("q")}, want: "q"},
		{name: "code", block: notionAPIBlock{Type: "code", Code: rt("x := 1")}, want: "x := 1"},
		{name: "to_do", block: notionAPIBlock{Type: "to_do", ToDo: rt("check")}, want: "check"},
		{name: "toggle", block: notionAPIBlock{Type: "toggle", Toggle: rt("more")}, want: "more"},
		{name: "callout", block: notionAPIBlock{Type: "callout", Callout: rt("note")}, want: "note"},
		{name: "unsupported", block: notionAPIBlock{Type: "divider"}, want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := blockPlainText(tc.block); got != tc.want {
				t.Errorf("blockPlainText(%s) = %q, want %q", tc.block.Type, got, tc.want)
			}
		})
	}
}

func TestNotionAppendBlockTextAndPageTitleCoverage(t *testing.T) {
	var sb strings.Builder
	appendBlockText(&sb, "first")
	appendBlockText(&sb, "second")
	if sb.String() != "first\nsecond" {
		t.Errorf("joined = %q, want %q", sb.String(), "first\nsecond")
	}

	var capped strings.Builder
	capped.WriteString(strings.Repeat("a", content.MaxBodyBytes-2))
	appendBlockText(&capped, "xyz")
	if capped.Len() != content.MaxBodyBytes {
		t.Errorf("capped len = %d, want %d", capped.Len(), content.MaxBodyBytes)
	}
	// Further appends past cap must be no-ops.
	appendBlockText(&capped, "ignored")
	if capped.Len() != content.MaxBodyBytes {
		t.Errorf("post-cap len = %d, want %d", capped.Len(), content.MaxBodyBytes)
	}

	var emptyPage notionSearchPage
	if got := notionPageTitle(emptyPage); got != "" {
		t.Errorf("empty page title = %q, want empty", got)
	}
}

func TestNotionToDocumentAndParseTimeCoverage(t *testing.T) {
	page := notionPage{
		ID:             "p-42",
		LastEditedTime: "2026-07-02T14:00:00+02:00",
		Classification: "  internal  ",
		Permissions: []notionPermission{
			{Type: "GROUP", GroupName: "eng"},
			{Type: "group", GroupName: ""},
			{Type: "user", UserID: "u-9"},
			{Type: "user", UserID: ""},
			{Type: "other"},
		},
		Blocks: []notionBlock{
			{Type: "paragraph", Text: "   "},
			{Type: "paragraph", Text: "Line one"},
			{Type: "paragraph", Text: "Line two"},
		},
	}
	page.Parent.Type = "workspace"
	doc := toDocument(page)
	if doc.Title != "" {
		t.Errorf("Title = %q, want empty", doc.Title)
	}
	if doc.SpaceRef != "" {
		t.Errorf("SpaceRef = %q, want empty without database_id", doc.SpaceRef)
	}
	if doc.Classification != "internal" {
		t.Errorf("Classification = %q, want internal", doc.Classification)
	}
	if doc.Body != "Line one\n\nLine two" {
		t.Errorf("Body = %q", doc.Body)
	}
	if got := strings.Join(doc.ACL, ","); got != "group:eng,user:u-9" {
		t.Errorf("ACL = %q, want group:eng,user:u-9", got)
	}
	wantTime := time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC)
	if !doc.ModifiedAt.Equal(wantTime) {
		t.Errorf("ModifiedAt = %v, want %v", doc.ModifiedAt, wantTime)
	}
	if !parseTime("bad-time").IsZero() {
		t.Error("parseTime should return zero on invalid input")
	}
}

func TestNotionContextCancellationAndExportErrorsCoverage(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.List(canceled, ""); err == nil {
		t.Error("List should fail on canceled context")
	}
	if _, err := s.Fetch(canceled, "p-1"); err == nil {
		t.Error("Fetch should fail on canceled context")
	}

	dir := t.TempDir()
	valid := filepath.Join(dir, "pages.json")
	if err := os.WriteFile(valid, []byte(`{"pages":[{"id":"  "},{"id":"p-ok"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s2 := New()
	if err := s2.Open(context.Background(), sdk.Config{Settings: map[string]string{"export_path": valid}}); err != nil {
		t.Fatalf("Open valid: %v", err)
	}
	refs, _, err := s2.List(context.Background(), "")
	if err != nil || len(refs) != 1 || refs[0].DocID != "p-ok" {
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

func TestNotionLiveClientDefaultsAndErrorBranchesCoverage(t *testing.T) {
	lc, err := newLiveClient(sdk.Config{Settings: map[string]string{}})
	if err != nil {
		t.Fatalf("newLiveClient default: %v", err)
	}
	if lc.baseURL != "https://api.notion.com/v1" {
		t.Errorf("default baseURL = %q", lc.baseURL)
	}
	lc2, err := newLiveClient(sdk.Config{Settings: map[string]string{"base_url": "https://example.com/v1/"}})
	if err != nil {
		t.Fatalf("newLiveClient custom: %v", err)
	}
	if lc2.baseURL != "https://example.com/v1" {
		t.Errorf("trimmed baseURL = %q", lc2.baseURL)
	}

	tests := []struct {
		name    string
		handler http.HandlerFunc
		call    func(*Source) error
		wantErr string
	}{
		{
			name: "delta HTTP 500",
			handler: func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "err", http.StatusInternalServerError)
			},
			call:    func(s *Source) error { _, err := s.DeltaList(context.Background(), "not-a-time"); return err },
			wantErr: "delta returned HTTP 500",
		},
		{
			name: "delta bad JSON",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{bad`))
			},
			call:    func(s *Source) error { _, err := s.DeltaList(context.Background(), ""); return err },
			wantErr: "parse delta",
		},
		{
			name: "list HTTP 503",
			handler: func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
			},
			call:    func(s *Source) error { _, _, err := s.List(context.Background(), ""); return err },
			wantErr: "list returned HTTP 503",
		},
		{
			name: "list bad JSON",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{bad`))
			},
			call:    func(s *Source) error { _, _, err := s.List(context.Background(), ""); return err },
			wantErr: "parse list",
		},
		{
			name: "fetch HTTP 404",
			handler: func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "missing", http.StatusNotFound)
			},
			call:    func(s *Source) error { _, err := s.Fetch(context.Background(), "p-1"); return err },
			wantErr: "fetch returned HTTP 404",
		},
		{
			name: "fetch bad JSON",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{bad`))
			},
			call:    func(s *Source) error { _, err := s.Fetch(context.Background(), "p-1"); return err },
			wantErr: "parse fetch",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, cleanup := openLiveSource(t, tc.handler)
			defer cleanup()
			err := tc.call(s)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}

	// FetchACL in live mode honors canceled context.
	s, cleanup := openLiveSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer cleanup()
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.FetchACL(canceled, "p-1"); err == nil {
		t.Error("FetchACL should fail on canceled context")
	}
}
