// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package azureaisearch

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

func TestAzureAISearchDescriptorAndHelpersCoverage(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name || d.Type != sdk.TypeContentSource {
		t.Errorf("Descriptor = %q / %q", d.Name, d.Type)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	idTests := []struct {
		name string
		raw  map[string]any
		want string
	}{
		{name: "id field", raw: map[string]any{"id": "  d1  ", "@search.key": "k1"}, want: "d1"},
		{name: "search key fallback", raw: map[string]any{"id": "  ", "@search.key": "k2"}, want: "k2"},
		{name: "first string fallback", raw: map[string]any{"num": 42, "other": "fallback-id"}, want: "fallback-id"},
		{name: "no string values", raw: map[string]any{"num": 42, "blank": "   "}, want: ""},
	}
	for _, tc := range idTests {
		t.Run("extractDocID/"+tc.name, func(t *testing.T) {
			if got := extractDocID(tc.raw); got != tc.want {
				t.Errorf("extractDocID = %q, want %q", got, tc.want)
			}
		})
	}

	if got := stringField(map[string]any{"a": "val"}, ""); got != "" {
		t.Errorf("stringField empty key = %q, want empty", got)
	}
	if got := stringField(map[string]any{"a": 123}, "a"); got != "" {
		t.Errorf("stringField non-string = %q, want empty", got)
	}
	if got := stringField(map[string]any{}, "missing"); got != "" {
		t.Errorf("stringField missing = %q, want empty", got)
	}

	aclTests := []struct {
		name  string
		raw   map[string]any
		field string
		want  string
	}{
		{name: "empty field", raw: map[string]any{"sec": "a,b"}, field: "", want: ""},
		{name: "missing key", raw: map[string]any{}, field: "sec", want: contentsource.NoReader},
		{name: "string array skips blanks and non-strings", raw: map[string]any{"sec": []any{" g1 ", "", 99, "g2"}}, field: "sec", want: "principal:g1,principal:g2"},
		{name: "comma string", raw: map[string]any{"sec": " u1 , , u2 "}, field: "sec", want: "principal:u1,principal:u2"},
		{name: "unsupported type", raw: map[string]any{"sec": 123}, field: "sec", want: contentsource.NoReader},
	}
	for _, tc := range aclTests {
		t.Run("extractACL/"+tc.name, func(t *testing.T) {
			if got := strings.Join(extractACL(tc.raw, tc.field), ","); got != tc.want {
				t.Errorf("extractACL = %q, want %q", got, tc.want)
			}
		})
	}

	wantTime := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	if got := parseTime("  2026-07-01T12:00:00+02:00 "); !got.Equal(wantTime) || got.Location() != time.UTC {
		t.Errorf("parseTime offset = %v, want %v UTC", got, wantTime)
	}
	if !parseTime("bad").IsZero() {
		t.Error("parseTime should return zero on invalid input")
	}

	if _, ok := mapDocument(map[string]any{"num": 1}, "content", "title", "", "", "idx"); ok {
		t.Error("mapDocument should return ok=false when no docID exists")
	}
}

func TestAzureAISearchLiveClientDefaultsAndSelectFieldsCoverage(t *testing.T) {
	lc, err := newLiveClient(sdk.Config{Settings: map[string]string{
		"endpoint":   "https://search.example.com/",
		"index_name": "docs",
	}})
	if err != nil {
		t.Fatalf("newLiveClient: %v", err)
	}
	if lc.endpoint != "https://search.example.com" || lc.authScheme != "api_key" || lc.contentField != "content" || lc.titleField != "title" {
		t.Errorf("unexpected defaults: %+v", lc)
	}
	if got := lc.selectFields(); got != "id,title,content" {
		t.Errorf("selectFields (minimal) = %q, want id,title,content", got)
	}
	lc.timestampField = "updatedAt"
	lc.securityField = "acl"
	if got := lc.selectFields(); got != "id,title,content,updatedAt,acl" {
		t.Errorf("selectFields (full) = %q, want id,title,content,updatedAt,acl", got)
	}

	// Empty apiKey sets no auth header in either scheme.
	req, _ := http.NewRequest(http.MethodGet, "https://search.example.com", nil)
	lc.setAuth(req)
	if req.Header.Get("api-key") != "" || req.Header.Get("Authorization") != "" {
		t.Errorf("empty apiKey should not set auth headers: %v", req.Header)
	}
	lc.authScheme = "managed_identity"
	lc.setAuth(req)
	if req.Header.Get("Authorization") != "" {
		t.Errorf("empty managed_identity token should not set Authorization: %v", req.Header)
	}
}

func TestAzureAISearchContextAndExportErrorsCoverage(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.List(canceled, ""); err == nil {
		t.Error("List should fail on canceled context")
	}
	if _, err := s.Fetch(canceled, "doc-1"); err == nil {
		t.Error("Fetch should fail on canceled context")
	}

	dir := t.TempDir()
	valid := filepath.Join(dir, "search.json")
	if err := os.WriteFile(valid, []byte(`{"value":[{"num":1},{"id":"d1","title":"Keep","content":"Body"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s2 := New()
	if err := s2.Open(context.Background(), sdk.Config{Settings: map[string]string{"export_path": valid}}); err != nil {
		t.Fatalf("Open valid: %v", err)
	}
	refs, _, err := s2.List(context.Background(), "")
	if err != nil || len(refs) != 1 || refs[0].DocID != "d1" {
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

func TestAzureAISearchLiveErrorBranchesCoverage(t *testing.T) {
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
			call:    func(s *Source) error { _, err := s.DeltaList(context.Background(), ""); return err },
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
			call:    func(s *Source) error { _, err := s.Fetch(context.Background(), "d1"); return err },
			wantErr: "fetch returned HTTP 404",
		},
		{
			name: "fetch bad JSON",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{bad`))
			},
			call:    func(s *Source) error { _, err := s.Fetch(context.Background(), "d1"); return err },
			wantErr: "parse fetch",
		},
		{
			name: "acl HTTP 403",
			handler: func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "forbidden", http.StatusForbidden)
			},
			call:    func(s *Source) error { _, err := s.FetchACL(context.Background(), "d1"); return err },
			wantErr: "acl returned HTTP 403",
		},
		{
			name: "acl bad JSON",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{bad`))
			},
			call:    func(s *Source) error { _, err := s.FetchACL(context.Background(), "d1"); return err },
			wantErr: "parse acl",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, cleanup := openLiveSource(t, tc.handler, "security_filter")
			defer cleanup()
			err := tc.call(s)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}
