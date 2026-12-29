// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package azureaisearch

import (
	"context"
	"encoding/json"
	"errors"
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
	if desc.Name != Name || desc.Type != sdk.TypeContentSource || len(desc.ConfigFields) < 9 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	if s.Kind() != contentsource.ClassDocument {
		t.Fatalf("Kind() = %v, want ClassDocument", s.Kind())
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Empty export_path succeeds with empty store.
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
		t.Fatalf("Open empty: %v", err)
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
	if _, err := s.Fetch(cctx, "d1"); err == nil {
		t.Fatal("Fetch(canceled) = nil, want error")
	}

	// Export file with custom fields, comma-separated ACL, array ACL, @search.key and @search.score.
	dir := t.TempDir()
	expFile := filepath.Join(dir, "docs.json")
	payload := `{
		"value": [
			{"num_only": 123},
			{
				"@search.key": "doc-key-1",
				"@search.score": 4.25,
				"headline": "Policy Guide",
				"body_text": "Details here",
				"acl_groups": "eng, sec , ",
				"updated_at": "2026-06-01T14:00:00Z"
			},
			{
				"id": "doc-arr-2",
				"headline": "Architecture",
				"body_text": "Overview",
				"acl_groups": ["team-a", "", 99, "team-b"]
			}
		]
	}`
	if err := os.WriteFile(expFile, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"export_path":     expFile,
		"index_name":      "kb-main",
		"title_field":     "headline",
		"content_field":   "body_text",
		"security_field":  "acl_groups",
		"timestamp_field": "updated_at",
	}}); err != nil {
		t.Fatalf("Open export: %v", err)
	}

	d1, err := s.Fetch(context.Background(), "doc-key-1")
	if err != nil {
		t.Fatalf("Fetch doc-key-1: %v", err)
	}
	if d1.SpaceRef != "index:kb-main" || d1.Attributes["search_score"] != "4.25" || d1.Title != "Policy Guide" {
		t.Fatalf("unexpected d1: %+v", d1)
	}
	if got := strings.Join(d1.ACL, ","); !strings.Contains(got, "principal:eng") || !strings.Contains(got, "principal:sec") {
		t.Fatalf("d1 ACL = %v", d1.ACL)
	}

	d2, err := s.Fetch(context.Background(), "doc-arr-2")
	if err != nil {
		t.Fatalf("Fetch doc-arr-2: %v", err)
	}
	if got := strings.Join(d2.ACL, ","); !strings.Contains(got, "principal:team-a") || !strings.Contains(got, "principal:team-b") {
		t.Fatalf("d2 ACL = %v", d2.ACL)
	}

	// Non-live mode rejects live-only methods.
	if _, err := s.DeltaList(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "live mode") {
		t.Fatalf("DeltaList export mode = %v", err)
	}
	if _, err := s.FetchACL(context.Background(), "doc-key-1"); err == nil || !strings.Contains(err.Error(), "live mode") {
		t.Fatalf("FetchACL export mode = %v", err)
	}
	if _, _, err := s.listLive(context.Background(), ""); err == nil {
		t.Fatal("listLive with nil liveClient = nil, want error")
	}
	if _, err := s.fetchLive(context.Background(), "doc-key-1"); err == nil {
		t.Fatal("fetchLive with nil liveClient = nil, want error")
	}
}

func TestHelpersAndLiveConfigValidationP37(t *testing.T) {
	if _, err := newLiveClient(sdk.Config{Settings: map[string]string{"index_name": "idx"}}); err == nil || !strings.Contains(err.Error(), "endpoint") {
		t.Fatalf("missing endpoint = %v", err)
	}
	if _, err := newLiveClient(sdk.Config{Settings: map[string]string{"endpoint": "https://s.search.windows.net"}}); err == nil || !strings.Contains(err.Error(), "index_name") {
		t.Fatalf("missing index_name = %v", err)
	}

	lc, err := newLiveClient(sdk.Config{Settings: map[string]string{
		"endpoint":        "https://s.search.windows.net/",
		"index_name":      "kb",
		"timestamp_field": "modified",
		"security_field":  "groups",
	}})
	if err != nil {
		t.Fatalf("newLiveClient: %v", err)
	}
	if got := lc.selectFields(); got != "id,title,content,modified,groups" {
		t.Errorf("selectFields() = %q", got)
	}

	// extractDocID fallback to first string field and empty map.
	if got := extractDocID(map[string]any{"only": "fallback-id"}); got != "fallback-id" {
		t.Errorf("extractDocID(fallback) = %q", got)
	}
	if got := extractDocID(map[string]any{"n": 42}); got != "" {
		t.Errorf("extractDocID(no strings) = %q", got)
	}

	// stringField edge cases.
	if got := stringField(map[string]any{"k": "v"}, ""); got != "" {
		t.Errorf("stringField(empty key) = %q", got)
	}
	if got := stringField(map[string]any{"k": 123}, "k"); got != "" {
		t.Errorf("stringField(non-string) = %q", got)
	}

	// extractACL edge cases.
	if got := extractACL(map[string]any{"g": "a"}, ""); got != nil {
		t.Errorf("extractACL(empty field) = %v", got)
	}
	if got := extractACL(map[string]any{"g": 42}, "g"); len(got) != 1 || got[0] != contentsource.NoReader {
		t.Errorf("extractACL(unsupported type) = %v, want [%s]", got, contentsource.NoReader)
	}

	// parseTime valid and invalid.
	if !parseTime("bad").IsZero() {
		t.Error("parseTime(bad) should be zero")
	}
	if got := parseTime("2026-06-01T12:00:00-03:00"); got.Location() != time.UTC || got.Hour() != 15 {
		t.Errorf("parseTime(offset) = %v", got)
	}
}

func TestLiveListFetchDeltaAndACLP37(t *testing.T) {
	var gotAuthHeader, gotAPIKeyHeader string
	var lastFilter string
	var nextLink string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuthHeader = r.Header.Get("Authorization")
		gotAPIKeyHeader = r.Header.Get("api-key")
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/docs/search"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if f, ok := body["filter"].(string); ok {
				lastFilter = f
			}
			_, _ = io.WriteString(w, `{
				"value": [
					{"num": 1},
					{"id": "doc-1", "title": "First", "modified_at": "2026-06-03T10:00:00Z"},
					{"id": "doc-2", "title": "Second", "modified_at": "2026-06-04T12:00:00Z"}
				]
			}`)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/docs"):
			_, _ = io.WriteString(w, `{
				"value": [
					{"id": "doc-1", "title": "First", "modified_at": "2026-06-03T10:00:00Z"}
				],
				"@odata.nextLink": "`+nextLink+`"
			}`)
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/docs/doc-1"):
			if r.URL.Query().Get("$select") == "sec_groups" {
				_, _ = io.WriteString(w, `{"sec_groups":["grp-a","grp-b"]}`)
				return
			}
			_, _ = io.WriteString(w, `{"id":"doc-1","title":"First","content":"Body","sec_groups":["grp-a"],"modified_at":"2026-06-03T10:00:00Z"}`)
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer srv.Close()
	nextLink = srv.URL + "/page2"

	// Managed identity auth scheme.
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode":            "live",
		"endpoint":        srv.URL,
		"index_name":      "kb-live",
		"auth_scheme":     "managed_identity",
		"credential_ref":  "mi-token-p37",
		"security_field":  "sec_groups",
		"timestamp_field": "modified_at",
	}}); err != nil {
		t.Fatalf("Open live: %v", err)
	}

	// DeltaList with sinceToken builds OData filter and sets ResumeToken.
	delta, err := s.DeltaList(context.Background(), "2026-06-01T00:00:00Z")
	if err != nil {
		t.Fatalf("DeltaList: %v", err)
	}
	if len(delta.Changes) != 2 || delta.ResumeToken != "2026-06-04T12:00:00Z" || lastFilter != "modified_at gt 2026-06-01T00:00:00Z" {
		t.Fatalf("DeltaList = %+v, filter=%q", delta, lastFilter)
	}
	if gotAuthHeader != "Bearer mi-token-p37" || gotAPIKeyHeader != "" {
		t.Fatalf("headers: auth=%q apiKey=%q", gotAuthHeader, gotAPIKeyHeader)
	}

	// List live returns docs and nextLink.
	refs, next, err := s.List(context.Background(), "")
	if err != nil || len(refs) != 1 || next != nextLink {
		t.Fatalf("List live = (%+v, %q, %v)", refs, next, err)
	}

	// Fetch live returns document with ACL.
	doc, err := s.Fetch(context.Background(), "doc-1")
	if err != nil || doc.Title != "First" || strings.Join(doc.ACL, ",") != "principal:grp-a" {
		t.Fatalf("Fetch live = (%+v, %v)", doc, err)
	}

	// FetchACL returns principals.
	acl, err := s.FetchACL(context.Background(), "doc-1")
	if err != nil || !strings.Contains(strings.Join(acl.ACL, ","), "principal:grp-b") {
		t.Fatalf("FetchACL = (%+v, %v)", acl, err)
	}

	// FetchACL with empty security_field returns empty ACLResult without HTTP call.
	sNoSec := New()
	_ = sNoSec.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode":           "live",
		"endpoint":       srv.URL,
		"index_name":     "kb-live",
		"auth_scheme":    "api_key",
		"credential_ref": "az-key-p37",
	}})
	emptyACL, err := sNoSec.FetchACL(context.Background(), "doc-1")
	if err != nil || len(emptyACL.ACL) != 0 {
		t.Fatalf("FetchACL(no security_field) = (%+v, %v)", emptyACL, err)
	}

	// api_key auth scheme sends api-key header.
	if _, _, err := sNoSec.List(context.Background(), ""); err != nil {
		t.Fatalf("List api_key: %v", err)
	}
	if gotAPIKeyHeader != "az-key-p37" {
		t.Fatalf("api-key header = %q, want az-key-p37", gotAPIKeyHeader)
	}

	// Non-200 HTTP error handling.
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer errSrv.Close()
	s.live.endpoint = errSrv.URL
	if _, err := s.DeltaList(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "HTTP 403") {
		t.Fatalf("DeltaList 403 = %v", err)
	}
	if _, _, err := s.List(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "HTTP 403") {
		t.Fatalf("List 403 = %v", err)
	}
	if _, err := s.Fetch(context.Background(), "doc-1"); err == nil || !strings.Contains(err.Error(), "HTTP 403") {
		t.Fatalf("Fetch 403 = %v", err)
	}
	if _, err := s.FetchACL(context.Background(), "doc-1"); !errors.As(err, new(contentsource.ReadersUnknown)) || !strings.Contains(err.Error(), "HTTP 403") || !contentsource.Refused(err) {
		t.Fatalf("FetchACL 403 = %v", err)
	}
}
