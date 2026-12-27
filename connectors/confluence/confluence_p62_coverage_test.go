// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package confluence

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/sdk"
)

type p62ConfluenceRT func(*http.Request) (*http.Response, error)

func (f p62ConfluenceRT) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func p62JSONResp(status int, body string) *http.Response {
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	return &http.Response{
		StatusCode: status,
		Header:     h,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestExportModeAndDocumentMappingP62(t *testing.T) {
	s := New()
	if s.Kind() != contentsource.ClassDocument || s.Descriptor().Name != Name {
		t.Fatalf("unexpected Kind/Descriptor")
	}

	// Empty export_path opens with empty store; live-only methods return errors.
	if err := s.Open(context.Background(), sdk.Config{}); err != nil {
		t.Fatalf("Open empty: %v", err)
	}
	if _, err := s.DeltaList(context.Background(), ""); err == nil {
		t.Error("DeltaList in export mode must fail")
	}
	if _, err := s.FetchACL(context.Background(), "123"); err == nil {
		t.Error("FetchACL in export mode must fail")
	}

	dir := t.TempDir()
	expPath := filepath.Join(dir, "pages.json")
	payload := `{
		"results": [
			{"id": "  ", "title": "skip-empty"},
			{
				"id": "page-42",
				"type": "page",
				"title": "Runbook",
				"space": {"key": "ENG", "name": "Engineering"},
				"body": {"storage": {"value": "<p>Steps</p>"}},
				"version": {"when": "2026-06-10T14:00:00Z"},
				"restrictions": {"read": {"restrictions": {"group": {"results": [{"name": "eng-team"}, {"name": ""}]}}}},
				"metadata": {"labels": {"results": [{"name": " internal "}, {"name": "secondary"}]}}
			}
		]
	}`
	if err := os.WriteFile(expPath, []byte(payload), 0o600); err != nil {
		t.Fatalf("write export: %v", err)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"export_path": expPath}}); err != nil {
		t.Fatalf("Open export: %v", err)
	}
	refs, _, err := s.List(context.Background(), "")
	if err != nil || len(refs) != 1 || refs[0].DocID != "page-42" {
		t.Fatalf("List = (%+v, %v)", refs, err)
	}
	doc, err := s.Fetch(context.Background(), "page-42")
	if err != nil || doc.SpaceRef != "space:ENG" || doc.Classification != "internal" || doc.ContentType != "text/html" {
		t.Fatalf("Fetch = (%+v, %v)", doc, err)
	}
	if doc.Attributes["space_name"] != "Engineering" || doc.Attributes["type"] != "page" {
		t.Errorf("unexpected attributes: %+v", doc.Attributes)
	}

	// Canceled context fails List/Fetch.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := s.List(ctx, ""); err == nil {
		t.Error("List with canceled ctx must fail")
	}
	if _, err := s.Fetch(ctx, "page-42"); err == nil {
		t.Error("Fetch with canceled ctx must fail")
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close: %v", err)
	}
}

func TestLiveConfigAndAbsoluteURLP62(t *testing.T) {
	if _, err := newLiveClient(sdk.Config{}); err == nil {
		t.Error("newLiveClient without space_key must fail")
	}
	if _, err := newLiveClient(sdk.Config{Settings: map[string]string{"space_key": "ENG"}}); err == nil {
		t.Error("newLiveClient without base_url must fail")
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
		t.Errorf("baseURL = %q, want trimmed", lc.baseURL)
	}
	s := &Source{live: lc}
	if got, err := s.safeNextURL(""); err != nil || got != "" {
		t.Errorf("empty next = (%q, %v), want empty", got, err)
	}
	if _, err := s.safeNextURL("https://other.test/next"); err == nil {
		t.Error("cross-origin next must fail")
	}
	if got, err := s.safeNextURL("/wiki/api/v2/pages?cursor=abc"); err != nil || got != "https://example.atlassian.net/wiki/api/v2/pages?cursor=abc" {
		t.Errorf("leading-slash next = (%q, %v)", got, err)
	}
	if _, err := s.safeNextURL("wiki/api/v2/pages?cursor=def"); err == nil {
		t.Error("relative next without leading slash must fail")
	}
	if !parseTime("not-a-timestamp").IsZero() {
		t.Error("parseTime should return zero time on invalid input")
	}
}

func TestLiveListDeltaAndFetchP62(t *testing.T) {
	ctx := context.Background()
	s := New()
	if err := s.Open(ctx, sdk.Config{Settings: map[string]string{
		"mode":           "live",
		"space_key":      "ENG",
		"base_url":       "https://example.atlassian.net",
		"credential_ref": "bearer-tok",
	}}); err != nil {
		t.Fatalf("Open live: %v", err)
	}
	s.live.spaceID = "ENG"

	var authHeaders []string
	s.live.http = &http.Client{
		Transport: p62ConfluenceRT(func(req *http.Request) (*http.Response, error) {
			authHeaders = append(authHeaders, req.Header.Get("Authorization"))
			switch {
			case strings.Contains(req.URL.Path, "/wiki/api/v2/spaces/ENG/pages"):
				if req.URL.Query().Get("cursor") == "page2" {
					return p62JSONResp(http.StatusOK, `{"results":[]}`), nil
				}
				return p62JSONResp(http.StatusOK, `{
					"results": [
						{"id": "", "title": "blank"},
						{"id": "10", "title": "Old", "version": {"createdAt": "2026-06-01T00:00:00Z"}},
						{"id": "20", "title": "New", "version": {"createdAt": "2026-06-12T10:00:00Z"}}
					],
					"_links": {"next": "/wiki/api/v2/spaces/ENG/pages?cursor=page2"}
				}`), nil
			case strings.Contains(req.URL.Path, "/wiki/api/v2/pages/20"):
				return p62JSONResp(http.StatusOK, `{
					"id": "20",
					"title": "New",
					"spaceId": "98306",
					"body": {"storage": {"value": "<p>Body</p>"}},
					"version": {"createdAt": "2026-06-12T10:00:00Z"}
				}`), nil
			default:
				return p62JSONResp(http.StatusNotFound, `{}`), nil
			}
		}),
	}

	refs, next, err := s.List(ctx, "")
	if err != nil || len(refs) != 2 || next != "https://example.atlassian.net/wiki/api/v2/spaces/ENG/pages?cursor=page2" {
		t.Fatalf("List live = (%+v, %q, %v)", refs, next, err)
	}

	// DeltaList with valid sinceToken filters out older page and drains NextToken to ResumeToken.
	delta, err := s.DeltaList(ctx, "2026-06-05T00:00:00Z")
	if err != nil || len(delta.Changes) != 1 || delta.Changes[0].DocRef.DocID != "20" || !strings.HasPrefix(delta.NextToken, cfDeltaCursorPrefix) || delta.ResumeToken != "" || delta.Expired {
		t.Fatalf("DeltaList filtered page 1 = (%+v, %v)", delta, err)
	}
	delta2, err := s.DeltaList(ctx, delta.NextToken)
	if err != nil || delta2.NextToken != "" || delta2.ResumeToken != "2026-06-12T10:00:00Z" || delta2.Expired {
		t.Fatalf("DeltaList filtered page 2 = (%+v, %v)", delta2, err)
	}
	// DeltaList with unparseable token falls back to full sync (both pages).
	deltaAll, err := s.DeltaList(ctx, "bad-token")
	if err != nil || len(deltaAll.Changes) != 2 {
		t.Fatalf("DeltaList bad-token fallback = (%+v, %v)", deltaAll, err)
	}

	doc, err := s.Fetch(ctx, "20")
	if err != nil || doc.Body != "<p>Body</p>" || doc.SpaceRef != "space:ENG" || !doc.ModifiedAt.Equal(time.Date(2026, 6, 12, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("Fetch live = (%+v, %v)", doc, err)
	}
	for _, ah := range authHeaders {
		if ah != "Bearer bearer-tok" {
			t.Errorf("Authorization header = %q, want Bearer bearer-tok", ah)
		}
	}
}

func TestLiveFetchACLAndErrorPathsP62(t *testing.T) {
	ctx := context.Background()
	s := New()
	if err := s.Open(ctx, sdk.Config{Settings: map[string]string{
		"mode":      "live",
		"space_key": "ENG",
		"base_url":  "https://example.atlassian.net",
	}}); err != nil {
		t.Fatalf("Open live: %v", err)
	}
	s.live.spaceID = "ENG"

	s.live.http = &http.Client{
		Transport: p62ConfluenceRT(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Path {
			case "/wiki/api/v2/pages/p-ok":
				return p62JSONResp(http.StatusOK, `{"id":"p-ok","spaceId":"sp-1"}`), nil
			case "/wiki/api/v2/pages/p-ok/restriction-state":
				return p62JSONResp(http.StatusOK, `{"state":"OPEN"}`), nil
			case "/wiki/api/v2/spaces/sp-1/permissions":
				return p62JSONResp(http.StatusOK, `{"results":[
					{"principal":{"type":"group","name":"eng"},"operation":{"key":"read"}},
					{"principal":{"type":"group","id":"grp-id-2"},"operation":{"key":"READ"}},
					{"principal":{"type":"user","name":"alice"},"operation":{"key":"read"}},
					{"principal":{"type":"group","name":"admins"},"operation":{"key":"delete"}}
				]}`), nil
			case "/wiki/api/v2/spaces/sp-1/role-assignments":
				return p62JSONResp(http.StatusNotFound, `{}`), nil // a site without roles
			case "/wiki/api/v2/pages/p-nospace":
				return p62JSONResp(http.StatusOK, `{"id":"p-nospace","spaceId":""}`), nil
			default:
				return p62JSONResp(http.StatusInternalServerError, `error`), nil
			}
		}),
	}

	aclRes, err := s.FetchACL(ctx, "p-ok")
	if err != nil {
		t.Fatalf("FetchACL: %v", err)
	}
	if len(aclRes.ACL) != 2 || aclRes.ACL[0] != "group:eng" || aclRes.ACL[1] != "group:grp-id-2" {
		t.Errorf("FetchACL ACL = %v, want [group:eng group:grp-id-2]", aclRes.ACL)
	}

	if _, err := s.FetchACL(ctx, "p-nospace"); err == nil {
		t.Error("FetchACL with empty spaceId must fail")
	}
	if _, err := s.FetchACL(ctx, "p-500"); err == nil {
		t.Error("FetchACL with HTTP 500 must fail")
	}
}
