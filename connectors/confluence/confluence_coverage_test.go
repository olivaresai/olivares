// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package confluence

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/sdk"
)

func TestConfluenceDescriptorCloseAndOpenValidation(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeContentSource || len(desc.ConfigFields) != 5 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	cases := []struct {
		name    string
		cfg     map[string]string
		wantErr string
	}{
		{
			name: "empty-export-mode-succeeds",
			cfg:  map[string]string{},
		},
		{
			name:    "missing-export-file-errors",
			cfg:     map[string]string{"export_path": filepath.Join(t.TempDir(), "nope.json")},
			wantErr: "no such file",
		},
		{
			name:    "live-missing-space-key",
			cfg:     map[string]string{"mode": "live", "base_url": "https://example.atlassian.net"},
			wantErr: "space_key is required",
		},
		{
			name:    "live-missing-base-url",
			cfg:     map[string]string{"mode": "live", "space_key": "ENG"},
			wantErr: "base_url is required",
		},
		{
			name: "live-trims-trailing-slash",
			cfg:  map[string]string{"mode": "live", "space_key": "ENG", "base_url": "https://example.atlassian.net///"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := New()
			err := src.Open(context.Background(), sdk.Config{Settings: tc.cfg})
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("Open err = %v, want substring %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Open unexpected error: %v", err)
			}
			if tc.cfg["mode"] == "live" && src.live.baseURL != "https://example.atlassian.net" {
				t.Errorf("baseURL = %q, want trimmed URL", src.live.baseURL)
			}
		})
	}
}

func TestConfluenceParseTimeAndAbsoluteURLTable(t *testing.T) {
	timeCases := []struct {
		name     string
		in       string
		wantZero bool
		wantHour int
	}{
		{"empty", "", true, 0},
		{"malformed", "not-a-timestamp", true, 0},
		{"rfc3339-offset-converted-to-utc", "2026-07-01T12:00:00+02:00", false, 10},
	}
	for _, tc := range timeCases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseTime(tc.in)
			if got.IsZero() != tc.wantZero {
				t.Fatalf("parseTime(%q).IsZero() = %v, want %v", tc.in, got.IsZero(), tc.wantZero)
			}
			if !tc.wantZero && (got.Location() != time.UTC || got.Hour() != tc.wantHour) {
				t.Errorf("parseTime(%q) = %v, want UTC hour %d", tc.in, got, tc.wantHour)
			}
		})
	}

	s := &Source{live: &liveClient{baseURL: "https://example.atlassian.net"}}
	urlCases := []struct {
		name    string
		next    string
		want    string
		wantErr bool
	}{
		{"empty", "   ", "", false},
		{"https-same-origin", "https://example.atlassian.net/wiki/next", "https://example.atlassian.net/wiki/next", false},
		{"https-cross-origin-rejected", "https://other.atlassian.net/next", "", true},
		{"http-cross-origin-rejected", "http://127.0.0.1/next", "", true},
		{"leading-slash", "/wiki/api/v2/spaces/ENG/pages?cursor=2", "https://example.atlassian.net/wiki/api/v2/spaces/ENG/pages?cursor=2", false},
		{"relative-no-slash", "wiki/api/v2/next", "", true},
	}
	for _, tc := range urlCases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.safeNextURL(tc.next)
			if (err != nil) != tc.wantErr {
				t.Fatalf("safeNextURL(%q) err = %v, wantErr %v", tc.next, err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("safeNextURL(%q) = %q, want %q", tc.next, got, tc.want)
			}
		})
	}
}

func TestConfluenceToDocumentAndExportSkipsBlankID(t *testing.T) {
	dir := t.TempDir()
	exportFile := filepath.Join(dir, "pages.json")
	payload := `{"results":[
		{"id":"  ","title":"Blank ID Skipped"},
		{"id":"p-1","type":"page","title":"No Labels","space":{"key":"OPS","name":"Operations"},
		 "body":{"storage":{"value":"<p>body</p>"}},
		 "restrictions":{"read":{"restrictions":{"group":{"results":[{"name":""},{"name":"ops-team"}]}}}}
		}
	]}`
	if err := os.WriteFile(exportFile, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"export_path": exportFile}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	refs, _, err := s.List(context.Background(), "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(refs) != 1 || refs[0].DocID != "p-1" {
		t.Fatalf("expected 1 ref (p-1), got %+v", refs)
	}
	doc, err := s.Fetch(context.Background(), "p-1")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if doc.Classification != "" || strings.Join(doc.ACL, ",") != "group:ops-team" || doc.Attributes["space_name"] != "Operations" {
		t.Errorf("unexpected doc: %+v", doc)
	}
}

func TestConfluenceCanceledContext(t *testing.T) {
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, _, err := s.List(ctx, ""); err != context.Canceled {
		t.Errorf("List canceled err = %v, want context.Canceled", err)
	}
	if _, err := s.Fetch(ctx, "1"); err != context.Canceled {
		t.Errorf("Fetch canceled err = %v, want context.Canceled", err)
	}
}

func TestConfluenceLiveErrorAndEdgePaths(t *testing.T) {
	t.Run("delta-invalid-token-falls-back-and-skips-blank-id", func(t *testing.T) {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[
				{"id":" ","title":"Skip"},
				{"id":"p-9","title":"Kept","version":{"createdAt":"2026-07-02T00:00:00Z"}}
			]}`))
		})
		s, cleanup := openLiveSource(t, handler)
		defer cleanup()

		page, err := s.DeltaList(context.Background(), "not-a-timestamp")
		if err != nil {
			t.Fatalf("DeltaList: %v", err)
		}
		if len(page.Changes) != 1 || page.Changes[0].DocRef.DocID != "p-9" || page.Changes[0].ChangeKind != contentsource.ChangeContent {
			t.Fatalf("unexpected delta page: %+v", page)
		}
	})

	t.Run("http-500-and-bad-json-errors", func(t *testing.T) {
		cases := []struct {
			name   string
			status int
			body   string
		}{
			{"http-500", http.StatusInternalServerError, "boom"},
			{"bad-json", http.StatusOK, "{invalid"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.body))
				})
				s, cleanup := openLiveSource(t, handler)
				defer cleanup()

				if _, err := s.DeltaList(context.Background(), ""); err == nil {
					t.Error("expected DeltaList error")
				}
				if _, _, err := s.List(context.Background(), ""); err == nil {
					t.Error("expected List error")
				}
				if _, err := s.Fetch(context.Background(), "p-1"); err == nil {
					t.Error("expected Fetch error")
				}
				if _, err := s.FetchACL(context.Background(), "p-1"); err == nil {
					t.Error("expected FetchACL error")
				}
			})
		}
	})

	t.Run("fetch-acl-missing-space-id-and-id-fallback", func(t *testing.T) {
		// Page with empty spaceId returns error.
		s1, cleanup1 := openLiveSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"id":"p-1","spaceId":""}`))
		}))
		defer cleanup1()
		if _, err := s1.FetchACL(context.Background(), "p-1"); err == nil || !strings.Contains(err.Error(), "no spaceId") {
			t.Fatalf("expected no spaceId error, got %v", err)
		}

		// Group permission with empty Name falls back to Principal.ID.
		s2, cleanup2 := openLiveSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "/permissions") {
				_, _ = w.Write([]byte(`{"results":[{"principal":{"type":"group","id":"grp-42","name":""},"operation":{"key":"read"}}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"id":"p-1","spaceId":"sp-1"}`))
		}))
		defer cleanup2()
		res, err := s2.FetchACL(context.Background(), "p-1")
		if err != nil {
			t.Fatalf("FetchACL: %v", err)
		}
		if strings.Join(res.ACL, ",") != "group:grp-42" {
			t.Errorf("ACL = %v, want [group:grp-42]", res.ACL)
		}
	})
}
