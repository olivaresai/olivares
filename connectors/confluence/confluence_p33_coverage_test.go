// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package confluence

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/sdk"
)

func TestDescriptorOfflineContextAndExportErrorsP33(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name || d.Type != sdk.TypeContentSource || s.Kind() != contentsource.ClassDocument {
		t.Fatalf("unexpected descriptor/kind: %+v / %q", d, s.Kind())
	}

	// Empty export_path succeeds with empty store.
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
		t.Fatalf("Open empty: %v", err)
	}
	refs, next, err := s.List(context.Background(), "")
	if err != nil || len(refs) != 0 || next != "" {
		t.Fatalf("List empty = (%v, %q, %v)", refs, next, err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Canceled context short-circuits List and Fetch.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := s.List(cctx, ""); err == nil {
		t.Fatal("expected error on canceled List")
	}
	if _, err := s.Fetch(cctx, "1"); err == nil {
		t.Fatal("expected error on canceled Fetch")
	}

	// Non-live mode rejects live-only methods.
	if _, err := s.DeltaList(context.Background(), ""); err == nil {
		t.Fatal("DeltaList should fail when not in live mode")
	}
	if _, err := s.FetchACL(context.Background(), "1"); err == nil {
		t.Fatal("FetchACL should fail when not in live mode")
	}
	if _, _, err := s.listLive(context.Background(), ""); err == nil {
		t.Fatal("listLive should fail when not in live mode")
	}
	if _, err := s.fetchLive(context.Background(), "1"); err == nil {
		t.Fatal("fetchLive should fail when not in live mode")
	}

	// Malformed export JSON returns error; blank ID pages are skipped.
	dir := t.TempDir()
	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"export_path": badPath}}); err == nil {
		t.Fatal("expected error for malformed export JSON")
	}

	validPath := filepath.Join(dir, "valid.json")
	if err := os.WriteFile(validPath, []byte(`{"results":[{"id":"  ","title":"skip"},{"id":"p1","title":"Keep","version":{"when":"not-a-time"}}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"export_path": validPath}}); err != nil {
		t.Fatalf("Open valid: %v", err)
	}
	refs, _, err = s.List(context.Background(), "")
	if err != nil || len(refs) != 1 || refs[0].DocID != "p1" || !refs[0].ModifiedAt.IsZero() {
		t.Fatalf("List valid = %+v err=%v", refs, err)
	}
}

func TestNewLiveClientValidationAndAbsoluteURLP33(t *testing.T) {
	if _, err := newLiveClient(sdk.Config{Settings: map[string]string{"base_url": "https://x.example"}}); err == nil {
		t.Fatal("expected error for missing space_key")
	}
	if _, err := newLiveClient(sdk.Config{Settings: map[string]string{"space_key": "ENG"}}); err == nil {
		t.Fatal("expected error for missing base_url")
	}
	lc, err := newLiveClient(sdk.Config{Settings: map[string]string{
		"space_key":      "ENG",
		"base_url":       "https://example.atlassian.net///",
		"credential_ref": "tok-123",
	}})
	if err != nil {
		t.Fatalf("newLiveClient: %v", err)
	}
	if lc.baseURL != "https://example.atlassian.net" {
		t.Fatalf("unexpected liveClient: %+v", lc)
	}

	s := &Source{live: lc}
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", "", false},
		{"   ", "", false},
		{"https://example.atlassian.net/wiki/next", "https://example.atlassian.net/wiki/next", false},
		{"https://other.example/next", "", true},
		{"http://other.example/next", "", true},
		{"/wiki/api/v2/next", "https://example.atlassian.net/wiki/api/v2/next", false},
		{"wiki/api/v2/next", "", true},
	}
	for _, tc := range cases {
		got, err := s.safeNextURL(tc.in)
		if (err != nil) != tc.wantErr {
			t.Fatalf("safeNextURL(%q) err = %v, wantErr %v", tc.in, err, tc.wantErr)
		}
		if got != tc.want {
			t.Fatalf("safeNextURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestLiveListAndFetchSuccessAndErrorsP33(t *testing.T) {
	var mode string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer live-tok" {
			http.Error(w, "missing auth", http.StatusUnauthorized)
			return
		}
		switch mode {
		case "http500":
			w.WriteHeader(http.StatusInternalServerError)
		case "badjson":
			_, _ = w.Write([]byte("{invalid"))
		default:
			if strings.Contains(r.URL.Path, "/wiki/api/v2/spaces/ENG/pages") {
				_, _ = w.Write([]byte(`{"results":[{"id":"","title":"skip"},{"id":"p1","title":"Doc 1","version":{"createdAt":"2026-10-01T10:00:00Z"}}],"_links":{"next":"/wiki/api/v2/spaces/ENG/pages?cursor=abc"}}`))
				return
			}
			if strings.Contains(r.URL.Path, "/wiki/api/v2/pages/p1") {
				_, _ = w.Write([]byte(`{"id":"p1","title":"Doc 1","spaceId":"98306","body":{"storage":{"value":"<p>Hello</p>"}},"version":{"createdAt":"2026-10-01T10:00:00Z"}}`))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode":           "live",
		"space_key":      "ENG",
		"base_url":       srv.URL,
		"credential_ref": "live-tok",
	}}); err != nil {
		t.Fatalf("Open live: %v", err)
	}
	s.live.spaceID = "ENG"

	refs, next, err := s.List(context.Background(), "")
	if err != nil {
		t.Fatalf("List live: %v", err)
	}
	if len(refs) != 1 || refs[0].DocID != "p1" || !strings.HasPrefix(next, srv.URL+"/wiki/api/v2/spaces/ENG/pages?cursor=abc") {
		t.Fatalf("List live = (%+v, %q)", refs, next)
	}

	// Passing cursor URL directly uses cursor.
	refs2, _, err := s.List(context.Background(), next)
	if err != nil || len(refs2) != 1 {
		t.Fatalf("List with cursor = (%+v, %v)", refs2, err)
	}

	doc, err := s.Fetch(context.Background(), "p1")
	if err != nil {
		t.Fatalf("Fetch live: %v", err)
	}
	if doc.DocID != "p1" || doc.SpaceRef != "space:ENG" || doc.Body != "<p>Hello</p>" {
		t.Fatalf("Fetch live doc = %+v", doc)
	}

	mode = "http500"
	if _, _, err := s.List(context.Background(), ""); err == nil {
		t.Fatal("expected HTTP 500 error from List")
	}
	if _, err := s.Fetch(context.Background(), "p1"); err == nil {
		t.Fatal("expected HTTP 500 error from Fetch")
	}

	mode = "badjson"
	if _, _, err := s.List(context.Background(), ""); err == nil {
		t.Fatal("expected JSON error from List")
	}
	if _, err := s.Fetch(context.Background(), "p1"); err == nil {
		t.Fatal("expected JSON error from Fetch")
	}
}

func TestLiveDeltaListAndFetchACLEdgeCasesP33(t *testing.T) {
	var scenario string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/wiki/api/v2/spaces/ENG/pages"):
			switch scenario {
			case "delta_500":
				w.WriteHeader(http.StatusBadGateway)
			case "delta_badjson":
				_, _ = w.Write([]byte("{bad"))
			default:
				_, _ = w.Write([]byte(`{"results":[{"id":"","title":"blank"},{"id":"old","title":"Old","version":{"createdAt":"2026-01-01T00:00:00Z"}},{"id":"new","title":"New","version":{"createdAt":"2026-06-01T12:00:00Z"}}]}`))
			}
		case strings.HasSuffix(r.URL.Path, "/restriction-state"):
			_, _ = w.Write([]byte(`{"state":"EDIT_RESTRICTED"}`))
		case strings.Contains(r.URL.Path, "/wiki/api/v2/pages/"):
			switch scenario {
			case "acl_page_500":
				w.WriteHeader(http.StatusInternalServerError)
			case "acl_page_badjson":
				_, _ = w.Write([]byte("{bad"))
			case "acl_no_space":
				_, _ = w.Write([]byte(`{"id":"p1","spaceId":"   "}`))
			default:
				_, _ = w.Write([]byte(`{"id":"p1","spaceId":"sp-42"}`))
			}
		case strings.Contains(r.URL.Path, "/wiki/api/v2/spaces/sp-42/permissions"):
			switch scenario {
			case "acl_perms_500":
				w.WriteHeader(http.StatusForbidden)
			case "acl_perms_badjson":
				_, _ = w.Write([]byte("{bad"))
			default:
				_, _ = w.Write([]byte(`{"results":[
					{"principal":{"type":"user","id":"u1","name":"alice"},"operation":{"key":"read"}},
					{"principal":{"type":"group","id":"g1","name":"writers"},"operation":{"key":"write"}},
					{"principal":{"type":"group","id":"g2","name":"readers"},"operation":{"key":"read"}},
					{"principal":{"type":"GROUP","id":"g3-id","name":"  "},"operation":{"key":"READ"}}
				]}`))
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode":      "live",
		"space_key": "ENG",
		"base_url":  srv.URL,
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	s.live.spaceID = "ENG"

	// Bad sinceToken triggers full resync (returns both old and new).
	dp, err := s.DeltaList(context.Background(), "not-rfc3339")
	if err != nil {
		t.Fatalf("DeltaList bad token: %v", err)
	}
	if len(dp.Changes) != 2 || dp.ResumeToken != "2026-06-01T12:00:00Z" {
		t.Fatalf("DeltaList = %+v", dp)
	}

	// Valid sinceToken filters out old page.
	dpFiltered, err := s.DeltaList(context.Background(), "2026-03-01T00:00:00Z")
	if err != nil || len(dpFiltered.Changes) != 1 || dpFiltered.Changes[0].DocRef.DocID != "new" {
		t.Fatalf("DeltaList filtered = %+v err=%v", dpFiltered, err)
	}

	for _, sc := range []string{"delta_500", "delta_badjson"} {
		scenario = sc
		if _, err := s.DeltaList(context.Background(), ""); err == nil {
			t.Fatalf("expected DeltaList error for %s", sc)
		}
	}

	// FetchACL success: filters non-group and non-read, uses Name or fallback ID.
	scenario = ""
	aclRes, err := s.FetchACL(context.Background(), "p1")
	if err != nil {
		t.Fatalf("FetchACL: %v", err)
	}
	if got := strings.Join(aclRes.ACL, ","); got != "group:readers,group:g3-id" {
		t.Fatalf("FetchACL = %q, want group:readers,group:g3-id", got)
	}

	for _, sc := range []string{"acl_page_500", "acl_page_badjson", "acl_no_space", "acl_perms_500", "acl_perms_badjson"} {
		scenario, s.live.seen = sc, nil
		if _, err := s.FetchACL(context.Background(), "p1"); err == nil {
			t.Fatalf("expected FetchACL error for %s", sc)
		}
	}
}
