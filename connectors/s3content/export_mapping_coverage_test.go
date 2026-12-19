// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package s3content

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/sdk"
)

func TestLastSegmentTable(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "nested object key", in: "docs/2026/report.pdf", want: "report.pdf"},
		{name: "single segment", in: "readme.md", want: "readme.md"},
		{name: "s3 group uri", in: "http://acs.amazonaws.com/groups/global/AllUsers", want: "AllUsers"},
		{name: "trailing slash returns input", in: "folder/", want: "folder/"},
		{name: "empty string", in: "", want: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := lastSegment(tc.in); got != tc.want {
				t.Fatalf("lastSegment(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestParseTimeTable(t *testing.T) {
	cases := []struct {
		name     string
		in       string
		wantZero bool
		wantHour int
	}{
		{name: "valid UTC RFC3339", in: "2026-07-10T08:15:00Z", wantHour: 8},
		{name: "offset converted to UTC", in: "  2026-07-10T10:15:00+02:00  ", wantHour: 8},
		{name: "invalid format returns zero", in: "not-a-timestamp", wantZero: true},
		{name: "empty returns zero", in: "", wantZero: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseTime(tc.in)
			if tc.wantZero {
				if !got.IsZero() {
					t.Fatalf("parseTime(%q) = %v, want zero", tc.in, got)
				}
				return
			}
			if got.IsZero() || got.Location() != time.UTC || got.Hour() != tc.wantHour {
				t.Fatalf("parseTime(%q) = %v, want UTC hour %d", tc.in, got, tc.wantHour)
			}
		})
	}
}

func TestToDocumentMappingTable(t *testing.T) {
	var obj s3Object
	obj.Key = "policies/sec-handbook.md"
	obj.LastModified = "2026-07-10T12:00:00Z"
	obj.Body = "handbook text"
	obj.Tagging = map[string]string{"classification": "  confidential  "}

	var groupGrant, userGrant, unknownGrant struct {
		Grantee struct {
			Type        string `json:"type"`
			URI         string `json:"uri"`
			ID          string `json:"id"`
			DisplayName string `json:"displayName"`
		} `json:"grantee"`
		Permission string `json:"permission"`
	}
	groupGrant.Grantee.Type = "Group"
	groupGrant.Grantee.URI = "http://acs.amazonaws.com/groups/global/AuthenticatedUsers"
	userGrant.Grantee.Type = "CanonicalUser"
	userGrant.Grantee.ID = "canon-id-123"
	userGrant.Grantee.DisplayName = "alice@example.com"
	unknownGrant.Grantee.Type = "AmazonCustomerByEmail"
	unknownGrant.Grantee.ID = "should-ignore"

	obj.ACL.Grants = append(obj.ACL.Grants, groupGrant, userGrant, unknownGrant)

	doc := toDocument("corp-kb", obj)
	if doc.Source != contentsource.SourceS3 {
		t.Errorf("Source = %q, want %q", doc.Source, contentsource.SourceS3)
	}
	if doc.DocID != "corp-kb/policies/sec-handbook.md" {
		t.Errorf("DocID = %q", doc.DocID)
	}
	if doc.Title != "sec-handbook.md" {
		t.Errorf("Title = %q, want sec-handbook.md", doc.Title)
	}
	if doc.ContentType != "text/plain" {
		t.Errorf("ContentType = %q, want text/plain default", doc.ContentType)
	}
	if doc.Classification != "confidential" {
		t.Errorf("Classification = %q, want confidential", doc.Classification)
	}
	if doc.SpaceRef != "s3:corp-kb" {
		t.Errorf("SpaceRef = %q, want s3:corp-kb", doc.SpaceRef)
	}
	if doc.Attributes["key"] != obj.Key {
		t.Errorf("Attributes[key] = %q, want %q", doc.Attributes["key"], obj.Key)
	}
	if len(doc.ACL) != 2 {
		t.Fatalf("ACL = %v, want 2 entries", doc.ACL)
	}
	for _, entry := range doc.ACL {
		if entry == "alice@example.com" {
			t.Fatalf("DisplayName PII leaked into ACL: %v", doc.ACL)
		}
	}
}

func TestParseExportSkipsBlankKeysAndMalformedErrors(t *testing.T) {
	dir := t.TempDir()
	validPath := filepath.Join(dir, "export.json")
	if err := os.WriteFile(validPath, []byte(`{
		"bucket": "kb",
		"objects": [
			{"key": "   ", "body": "skipped"},
			{"key": "notes/a.txt", "contentType": "text/markdown", "body": "hello"}
		]
	}`), 0o600); err != nil {
		t.Fatalf("write valid export: %v", err)
	}

	src := New()
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"export_path": validPath}}); err != nil {
		t.Fatalf("Open valid export: %v", err)
	}
	refs, next, err := src.List(context.Background(), "")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if next != "" || len(refs) != 1 || refs[0].DocID != "kb/notes/a.txt" {
		t.Fatalf("List = (%#v, %q), want 1 doc kb/notes/a.txt", refs, next)
	}

	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte(`{bad json`), 0o600); err != nil {
		t.Fatalf("write bad export: %v", err)
	}
	badSrc := New()
	if err := badSrc.Open(context.Background(), sdk.Config{Settings: map[string]string{"export_path": badPath}}); err == nil {
		t.Fatal("expected error for malformed export JSON")
	}
}

func TestSourceOpenEmptyCancelledContextAndDescriptor(t *testing.T) {
	src := New()
	desc := src.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeContentSource || len(desc.ConfigFields) == 0 {
		t.Fatalf("unexpected Descriptor: %#v", desc)
	}
	if src.Kind() != contentsource.ClassDocument {
		t.Fatalf("Kind() = %q, want %q", src.Kind(), contentsource.ClassDocument)
	}
	if err := src.Open(context.Background(), sdk.Config{}); err != nil {
		t.Fatalf("Open empty config: %v", err)
	}
	refs, _, err := src.List(context.Background(), "")
	if err != nil || len(refs) != 0 {
		t.Fatalf("List empty = (%v, %v), want 0 docs", refs, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := src.List(ctx, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("List(canceled) err = %v, want context.Canceled", err)
	}
	if _, err := src.Fetch(ctx, "kb/a"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Fetch(canceled) err = %v, want context.Canceled", err)
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
