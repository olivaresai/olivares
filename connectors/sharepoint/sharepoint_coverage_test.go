// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package sharepoint

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/sdk"
)

func TestSharePointDescriptorKindCloseCoverage(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name {
		t.Fatalf("Descriptor().Name = %q, want %q", desc.Name, Name)
	}
	if desc.Type != sdk.TypeContentSource {
		t.Errorf("Descriptor().Type = %q, want %q", desc.Type, sdk.TypeContentSource)
	}
	if desc.APIVersion != sdk.APIVersion {
		t.Errorf("Descriptor().APIVersion = %q, want %q", desc.APIVersion, sdk.APIVersion)
	}
	if len(desc.Surfaces) != 1 || desc.Surfaces[0] != "knowledge.document" {
		t.Errorf("Descriptor().Surfaces = %v, want [knowledge.document]", desc.Surfaces)
	}
	if len(desc.ConfigFields) != 5 {
		t.Errorf("Descriptor().ConfigFields len = %d, want 5", len(desc.ConfigFields))
	}
	if got := s.Kind(); got != contentsource.ClassDocument {
		t.Errorf("Kind() = %q, want %q", got, contentsource.ClassDocument)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close() = %v, want nil", err)
	}
}

func TestSharePointOpenExportEdgeCasesCoverage(t *testing.T) {
	t.Run("empty export_path yields empty store", func(t *testing.T) {
		s := New()
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
			t.Fatalf("Open() = %v, want nil", err)
		}
		refs, cursor, err := s.List(context.Background(), "")
		if err != nil {
			t.Fatalf("List() = %v", err)
		}
		if len(refs) != 0 || cursor != "" {
			t.Errorf("List() = (%v, %q), want empty", refs, cursor)
		}
	})

	t.Run("missing export_path returns error", func(t *testing.T) {
		s := New()
		err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"export_path": filepath.Join(t.TempDir(), "does-not-exist.json"),
		}})
		if err == nil {
			t.Fatal("expected error for missing export_path, got nil")
		}
	})

	t.Run("invalid JSON file returns error", func(t *testing.T) {
		dir := t.TempDir()
		bad := filepath.Join(dir, "bad.json")
		if err := os.WriteFile(bad, []byte("{not-json"), 0o600); err != nil {
			t.Fatal(err)
		}
		s := New()
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"export_path": bad,
		}}); err == nil {
			t.Fatal("expected JSON parse error, got nil")
		}
	})

	t.Run("directory of json files skips blank IDs", func(t *testing.T) {
		dir := t.TempDir()
		fileA := filepath.Join(dir, "a.json")
		fileB := filepath.Join(dir, "b.json")
		ignored := filepath.Join(dir, "notes.txt")

		payloadA := `{"value":[
			{"id":"","name":"SkipMe.docx","content":"ignored"},
			{"id":"   ","name":"Whitespace.docx","content":"ignored"},
			{"id":"doc-1","name":"Guide.docx","parentReference":{"siteId":"site-eng","path":"/drives/d1/root:/Docs"},"lastModifiedDateTime":"2026-07-01T09:30:00Z","content":"hello eng"}
		]}`
		payloadB := `{"value":[
			{"id":"doc-2","name":"Runbook.md","parentReference":{"siteId":"site-ops","path":"/drives/d2/root:/Ops"},"lastModifiedDateTime":"2026-07-02T12:00:00+02:00","content":"hello ops"}
		]}`

		if err := os.WriteFile(fileA, []byte(payloadA), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fileB, []byte(payloadB), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(ignored, []byte("not json"), 0o600); err != nil {
			t.Fatal(err)
		}

		s := New()
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"export_path":    dir,
			"credential_ref": "azure-keyvault:sharepoint#secret",
		}}); err != nil {
			t.Fatalf("Open() = %v", err)
		}
		refs, _, err := s.List(context.Background(), "")
		if err != nil {
			t.Fatalf("List() = %v", err)
		}
		if len(refs) != 2 {
			t.Fatalf("List() len = %d, want 2 (refs=%+v)", len(refs), refs)
		}
		doc, err := s.Fetch(context.Background(), "doc-2")
		if err != nil {
			t.Fatalf("Fetch(doc-2) = %v", err)
		}
		wantMod := time.Date(2026, 7, 2, 10, 0, 0, 0, time.UTC)
		if !doc.ModifiedAt.Equal(wantMod) || doc.ModifiedAt.Location() != time.UTC {
			t.Errorf("ModifiedAt = %v, want %v UTC", doc.ModifiedAt, wantMod)
		}
		if doc.Attributes["path"] != "/drives/d2/root:/Ops" {
			t.Errorf("Attributes[path] = %q", doc.Attributes["path"])
		}
	})
}

func TestSharePointListAndFetchCanceledContextCoverage(t *testing.T) {
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, _, err := s.List(ctx, ""); err == nil || !strings.Contains(err.Error(), "canceled") {
		t.Errorf("List(canceled) = %v, want context canceled error", err)
	}
	if _, err := s.Fetch(ctx, "doc-1"); err == nil || !strings.Contains(err.Error(), "canceled") {
		t.Errorf("Fetch(canceled) = %v, want context canceled error", err)
	}
}

func TestSharePointToDocumentAndParseTimeCoverage(t *testing.T) {
	t.Run("toDocument with both permission types and trimmed sensitivity label", func(t *testing.T) {
		var item driveItem
		item.ID = "id-42"
		item.Name = "Architecture.docx"
		item.ParentReference.SiteID = "site-arch"
		item.ParentReference.Path = "/drives/d1/root:/Specs"
		item.LastModifiedDateTime = "2026-08-15T14:00:00Z"
		item.Content = "body text"
		item.SensitivityLabel.DisplayName = "  Highly Confidential  "

		var p1, p2 graphPermission
		p1.GrantedToV2.SiteGroup.DisplayName = "Site Owners"
		p2.GrantedToV2.Group.DisplayName = "Platform Team"
		item.Permissions = []graphPermission{p1, p2}

		doc := toDocument(item)
		if doc.Source != contentsource.SourceSharePoint {
			t.Errorf("Source = %q, want %q", doc.Source, contentsource.SourceSharePoint)
		}
		if doc.ContentType != "text/plain" {
			t.Errorf("ContentType = %q, want text/plain", doc.ContentType)
		}
		if doc.Classification != "highly confidential" {
			t.Errorf("Classification = %q, want %q", doc.Classification, "highly confidential")
		}
		wantLabels := []string{"purview:highly confidential"}
		if !reflect.DeepEqual(doc.ExternalLabels, wantLabels) {
			t.Errorf("ExternalLabels = %v, want %v", doc.ExternalLabels, wantLabels)
		}
		if doc.SpaceRef != "site:site-arch" {
			t.Errorf("SpaceRef = %q, want site:site-arch", doc.SpaceRef)
		}
		if len(doc.ACL) != 2 {
			t.Errorf("ACL = %v, want 2 entries", doc.ACL)
		}
	})

	t.Run("toDocument without sensitivity label leaves ExternalLabels empty", func(t *testing.T) {
		item := driveItem{ID: "id-plain", Name: "Plain.txt", Content: "plain"}
		doc := toDocument(item)
		if doc.Classification != "" || len(doc.ExternalLabels) != 0 {
			t.Errorf("expected empty classification/labels, got %q / %v", doc.Classification, doc.ExternalLabels)
		}
		if !doc.ModifiedAt.IsZero() {
			t.Errorf("expected zero ModifiedAt, got %v", doc.ModifiedAt)
		}
	})

	t.Run("parseTime table", func(t *testing.T) {
		cases := []struct {
			in       string
			wantZero bool
			wantUTC  time.Time
		}{
			{"2026-06-03T10:23:45Z", false, time.Date(2026, 6, 3, 10, 23, 45, 0, time.UTC)},
			{"  2026-06-03T12:23:45+02:00  ", false, time.Date(2026, 6, 3, 10, 23, 45, 0, time.UTC)},
			{"", true, time.Time{}},
			{"not-a-timestamp", true, time.Time{}},
		}
		for _, tc := range cases {
			got := parseTime(tc.in)
			if tc.wantZero {
				if !got.IsZero() {
					t.Errorf("parseTime(%q) = %v, want zero", tc.in, got)
				}
				continue
			}
			if !got.Equal(tc.wantUTC) || got.Location() != time.UTC {
				t.Errorf("parseTime(%q) = %v, want %v UTC", tc.in, got, tc.wantUTC)
			}
		}
	})
}
