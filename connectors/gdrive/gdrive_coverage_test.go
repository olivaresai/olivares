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

func TestGDriveDescriptorCoverage(t *testing.T) {
	d := New().Descriptor()
	if d.Name != Name {
		t.Errorf("Name = %q, want %q", d.Name, Name)
	}
	if d.Type != sdk.TypeContentSource {
		t.Errorf("Type = %q, want %q", d.Type, sdk.TypeContentSource)
	}
	if len(d.Surfaces) != 1 || d.Surfaces[0] != "knowledge.document" {
		t.Errorf("Surfaces = %v, want [knowledge.document]", d.Surfaces)
	}
	fields := make(map[string]sdk.ConfigField, len(d.ConfigFields))
	for _, f := range d.ConfigFields {
		fields[f.Key] = f
	}
	for _, key := range []string{"export_path", "credential_ref", "mode", "drive_id", "api_base"} {
		if _, ok := fields[key]; !ok {
			t.Errorf("Descriptor missing ConfigField %q", key)
		}
	}
	if !fields["credential_ref"].Secret {
		t.Error("credential_ref ConfigField must have Secret=true")
	}
}

func TestGDriveContentTypeForCoverage(t *testing.T) {
	tests := []struct {
		name string
		mime string
		want string
	}{
		{name: "google document", mime: "application/vnd.google-apps.document", want: "text/plain"},
		{name: "google spreadsheet", mime: "application/vnd.google-apps.spreadsheet", want: "text/csv"},
		{name: "html", mime: "text/html", want: "text/html"},
		{name: "markdown", mime: "text/markdown", want: "text/markdown"},
		{name: "fallback pdf", mime: "application/pdf", want: "text/plain"},
		{name: "empty", mime: "", want: "text/plain"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := contentTypeFor(tc.mime); got != tc.want {
				t.Errorf("contentTypeFor(%q) = %q, want %q", tc.mime, got, tc.want)
			}
		})
	}
}

func TestGDriveParseTimeCoverage(t *testing.T) {
	tests := []struct {
		name     string
		in       string
		wantZero bool
		wantUTC  time.Time
	}{
		{
			name:    "rfc3339 utc",
			in:      "2026-07-01T10:15:00Z",
			wantUTC: time.Date(2026, 7, 1, 10, 15, 0, 0, time.UTC),
		},
		{
			name:    "rfc3339 with offset and whitespace",
			in:      "  2026-07-01T12:15:00+02:00  ",
			wantUTC: time.Date(2026, 7, 1, 10, 15, 0, 0, time.UTC),
		},
		{name: "invalid", in: "not-a-timestamp", wantZero: true},
		{name: "empty", in: "   ", wantZero: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := parseTime(tc.in)
			if tc.wantZero {
				if !got.IsZero() {
					t.Errorf("parseTime(%q) = %v, want zero", tc.in, got)
				}
				return
			}
			if !got.Equal(tc.wantUTC) || got.Location() != time.UTC {
				t.Errorf("parseTime(%q) = %v (%v), want %v UTC", tc.in, got, got.Location(), tc.wantUTC)
			}
		})
	}
}

func TestGDrivePrincipalRefCoverage(t *testing.T) {
	tests := []struct {
		name  string
		id    string
		email string
		want  string
		hash  bool
	}{
		{name: "opaque id preserved", id: "perm-123", email: "user@example.com", want: "perm-123"},
		{name: "blank id falls back to hash", id: "   ", email: "User@Example.com", hash: true},
		{name: "empty id falls back to hash", id: "", email: "user@example.com", hash: true},
	}
	var firstHash string
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := principalRef(tc.id, tc.email)
			if !tc.hash {
				if got != tc.want {
					t.Errorf("principalRef(%q, %q) = %q, want %q", tc.id, tc.email, got, tc.want)
				}
				return
			}
			if !strings.HasPrefix(got, "h:") || len(got) != 18 {
				t.Errorf("hashed principalRef = %q, want h:<16hex>", got)
			}
			if strings.Contains(got, "@") {
				t.Errorf("hashed principalRef leaked email: %q", got)
			}
			if firstHash == "" {
				firstHash = got
			} else if got != firstHash {
				t.Errorf("case-insensitive email hash mismatch: %q vs %q", got, firstHash)
			}
		})
	}
}

func TestGDriveToDocumentCoverage(t *testing.T) {
	df := driveFile{
		ID:              "doc-1",
		Name:            "Budget Sheet",
		MimeType:        "application/vnd.google-apps.spreadsheet",
		ModifiedTime:    "2026-07-02T08:00:00Z",
		Parents:         []string{"folder-a", "folder-b"},
		ExportedContent: "col1,col2\n1,2",
		Permissions: []drivePermission{
			{ID: "p-group", Type: "GROUP"},
			{ID: "", Type: "user", EmailAddress: "alice@example.com"},
			{Type: "domain", Domain: "example.com"},
			{Type: "domain", Domain: ""},
			{Type: "anyone"},
			{Type: "unknown"},
		},
		AppProperties: map[string]string{
			"sensitivity":       "  restricted  ",
			"sensitivity_label": "  TopSecret ",
		},
	}
	doc := toDocument(df)
	if doc.ContentType != "text/csv" {
		t.Errorf("ContentType = %q, want text/csv", doc.ContentType)
	}
	if doc.SpaceRef != "folder:folder-a" {
		t.Errorf("SpaceRef = %q, want folder:folder-a", doc.SpaceRef)
	}
	if doc.Classification != "restricted" {
		t.Errorf("Classification = %q, want restricted", doc.Classification)
	}
	if len(doc.ExternalLabels) != 1 || doc.ExternalLabels[0] != "gdrive:topsecret" {
		t.Errorf("ExternalLabels = %v, want [gdrive:topsecret]", doc.ExternalLabels)
	}
	if doc.Attributes["mime_type"] != df.MimeType {
		t.Errorf("Attributes[mime_type] = %q", doc.Attributes["mime_type"])
	}
	if len(doc.ACL) != 4 {
		t.Fatalf("ACL len = %d (%v), want 4", len(doc.ACL), doc.ACL)
	}
	for _, entry := range doc.ACL {
		if strings.Contains(entry, "@") {
			t.Errorf("ACL leaked email: %q", entry)
		}
	}
}

func TestGDriveContextCancellationAndExportErrorsCoverage(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	s := openWith(t, map[string]string{})
	if _, _, err := s.List(canceled, ""); err == nil {
		t.Error("List should fail on canceled context")
	}
	if _, err := s.Fetch(canceled, "doc-1"); err == nil {
		t.Error("Fetch should fail on canceled context")
	}

	dir := t.TempDir()
	validPath := filepath.Join(dir, "export.json")
	if err := os.WriteFile(validPath, []byte(`{"files":[{"id":"  ","name":"skip"},{"id":"d1","name":"Keep"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s2 := openWith(t, map[string]string{"export_path": validPath})
	refs, _, err := s2.List(context.Background(), "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(refs) != 1 || refs[0].DocID != "d1" {
		t.Errorf("refs = %+v, want single d1", refs)
	}

	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte(`{bad json`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := New().Open(context.Background(), sdk.Config{Settings: map[string]string{"export_path": badPath}}); err == nil {
		t.Error("Open should fail on malformed export JSON")
	}
	if err := New().Open(context.Background(), sdk.Config{Settings: map[string]string{"export_path": filepath.Join(dir, "missing.json")}}); err == nil {
		t.Error("Open should fail on missing export path")
	}
}

func TestGDriveLiveErrorBranchesCoverage(t *testing.T) {
	lc, err := newLiveClient(sdk.Config{Settings: map[string]string{}})
	if err != nil {
		t.Fatalf("newLiveClient default: %v", err)
	}
	if lc.apiBase != "https://www.googleapis.com/drive/v3" {
		t.Errorf("default apiBase = %q", lc.apiBase)
	}

	tests := []struct {
		name    string
		handler http.HandlerFunc
		call    func(*Source) error
		wantErr string
	}{
		{
			name: "startPageToken HTTP 500",
			handler: func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "err", http.StatusInternalServerError)
			},
			call:    func(s *Source) error { _, err := s.DeltaList(context.Background(), ""); return err },
			wantErr: "startPageToken returned HTTP 500",
		},
		{
			name: "startPageToken bad JSON",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{not-json`))
			},
			call:    func(s *Source) error { _, err := s.DeltaList(context.Background(), ""); return err },
			wantErr: "parse startPageToken",
		},
		{
			name: "changes HTTP 502",
			handler: func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "bad gw", http.StatusBadGateway)
			},
			call:    func(s *Source) error { _, err := s.DeltaList(context.Background(), "tok"); return err },
			wantErr: "changes returned HTTP 502",
		},
		{
			name: "changes bad JSON",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{bad`))
			},
			call:    func(s *Source) error { _, err := s.DeltaList(context.Background(), "tok"); return err },
			wantErr: "parse changes",
		},
		{
			name: "list HTTP 500",
			handler: func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "err", http.StatusInternalServerError)
			},
			call:    func(s *Source) error { _, _, err := s.List(context.Background(), ""); return err },
			wantErr: "list returned HTTP 500",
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
			name: "fetch metadata HTTP 404",
			handler: func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "not found", http.StatusNotFound)
			},
			call:    func(s *Source) error { _, err := s.Fetch(context.Background(), "doc-1"); return err },
			wantErr: "metadata returned HTTP 404",
		},
		{
			name: "fetch media HTTP 500",
			handler: func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("fields") != "" {
					_, _ = w.Write([]byte(`{"id":"doc-1","name":"File","mimeType":"application/pdf"}`))
					return
				}
				http.Error(w, "err", http.StatusInternalServerError)
			},
			call:    func(s *Source) error { _, err := s.Fetch(context.Background(), "doc-1"); return err },
			wantErr: "fetch returned HTTP 500",
		},
		{
			name: "acl HTTP 403",
			handler: func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "forbidden", http.StatusForbidden)
			},
			call:    func(s *Source) error { _, err := s.FetchACL(context.Background(), "doc-1"); return err },
			wantErr: "acl returned HTTP 403",
		},
		{
			name: "acl bad JSON",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{bad`))
			},
			call:    func(s *Source) error { _, err := s.FetchACL(context.Background(), "doc-1"); return err },
			wantErr: "parse acl",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, cleanup := openLiveGDriveSource(t, tc.handler)
			defer cleanup()
			err := tc.call(s)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestGDriveLiveMetadataOnlyChangeAndOctetFallbackCoverage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/changes"):
			_, _ = w.Write([]byte(`{"newStartPageToken":"tok-2","changes":[{"fileId":"  "},{"fileId":"meta-only"}]}`))
		case r.URL.Path == "/files/bin-1" && r.URL.Query().Get("fields") != "" && !strings.Contains(r.URL.Query().Get("fields"), "permissions"):
			_, _ = w.Write([]byte(`{"id":"bin-1","name":"raw.bin","mimeType":"application/octet-stream"}`))
		case r.URL.Path == "/files/bin-1" && r.URL.Query().Get("alt") == "media":
			w.Header()["Content-Type"] = nil
			_, _ = w.Write([]byte("bytes"))
		default:
			_, _ = w.Write([]byte(`{"permissions":[{"type":"domain","domain":"example.com"},{"type":"anyone"},{"type":"user","emailAddress":"a@example.com"}],"labels":[{"id":""},{"id":"lbl-1"}]}`))
		}
	}))
	defer srv.Close()

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"mode":     "live",
		"api_base": srv.URL,
	}}); err != nil {
		t.Fatal(err)
	}

	page, err := s.DeltaList(context.Background(), "tok-1")
	if err != nil {
		t.Fatalf("DeltaList: %v", err)
	}
	if len(page.Changes) != 1 || page.Changes[0].DocRef.DocID != "meta-only" || page.Changes[0].ChangeKind != contentsource.ChangeContent {
		t.Fatalf("unexpected changes: %+v", page.Changes)
	}

	doc, err := s.Fetch(context.Background(), "bin-1")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if doc.ContentType != "application/octet-stream" || doc.SpaceRef != "" {
		t.Errorf("ContentType=%q SpaceRef=%q", doc.ContentType, doc.SpaceRef)
	}

	aclRes, err := s.FetchACL(context.Background(), "bin-1")
	if err != nil {
		t.Fatalf("FetchACL: %v", err)
	}
	if len(aclRes.ACL) != 3 || len(aclRes.ExternalLabels) != 1 || aclRes.ExternalLabels[0] != "gdrive:lbl-1" {
		t.Errorf("unexpected ACLResult: %+v", aclRes)
	}
}
