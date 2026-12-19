// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package contentsource_test

import (
	"errors"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/contentsource"
)

func TestSniffRichDocCoverage(t *testing.T) {
	tests := []struct {
		name string
		raw  []byte
		want contentsource.RichDocKind
	}{
		{
			name: "nil bytes",
			raw:  nil,
			want: contentsource.RichDocNone,
		},
		{
			name: "empty bytes",
			raw:  []byte{},
			want: contentsource.RichDocNone,
		},
		{
			name: "short bytes below magic length",
			raw:  []byte("%PD"),
			want: contentsource.RichDocNone,
		},
		{
			name: "exact PDF magic header",
			raw:  []byte("%PDF-"),
			want: contentsource.RichDocPDF,
		},
		{
			name: "PDF 1.7 document header",
			raw:  []byte("%PDF-1.7\n%binary"),
			want: contentsource.RichDocPDF,
		},
		{
			name: "lowercase pdf is not matched",
			raw:  []byte("%pdf-1.7"),
			want: contentsource.RichDocNone,
		},
		{
			name: "OOXML zip local file header exact",
			raw:  []byte{'P', 'K', 0x03, 0x04},
			want: contentsource.RichDocOOXML,
		},
		{
			name: "OOXML zip local file header with payload",
			raw:  []byte{'P', 'K', 0x03, 0x04, 0x14, 0x00, 0x06, 0x00},
			want: contentsource.RichDocOOXML,
		},
		{
			name: "empty zip archive marker is not OOXML",
			raw:  []byte{'P', 'K', 0x05, 0x06, 0x00, 0x00},
			want: contentsource.RichDocNone,
		},
		{
			name: "spanned zip marker is not OOXML",
			raw:  []byte{'P', 'K', 0x07, 0x08, 0x00, 0x00},
			want: contentsource.RichDocNone,
		},
		{
			name: "plain markdown text",
			raw:  []byte("# Heading\nSome body text\n"),
			want: contentsource.RichDocNone,
		},
		{
			name: "HTML document",
			raw:  []byte("<!DOCTYPE html><html><body>hi</body></html>"),
			want: contentsource.RichDocNone,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := contentsource.SniffRichDoc(tc.raw); got != tc.want {
				t.Errorf("SniffRichDoc(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestErrNotExtractableWrapsErrSkipDocumentCoverage(t *testing.T) {
	if !errors.Is(contentsource.ErrNotExtractable, contentsource.ErrSkipDocument) {
		t.Fatalf("ErrNotExtractable (%v) must wrap ErrSkipDocument (%v)",
			contentsource.ErrNotExtractable, contentsource.ErrSkipDocument)
	}
	if errors.Is(contentsource.ErrSkipDocument, contentsource.ErrNotExtractable) {
		t.Fatal("ErrSkipDocument must not match ErrNotExtractable")
	}
}

func TestSourceKindAndContentClassConstantsCoverage(t *testing.T) {
	sourceKinds := []struct {
		name string
		kind contentsource.SourceKind
		want string
	}{
		{"gdrive", contentsource.SourceGDrive, "gdrive"},
		{"confluence", contentsource.SourceConfluence, "confluence"},
		{"notion", contentsource.SourceNotion, "notion"},
		{"sharepoint", contentsource.SourceSharePoint, "sharepoint"},
		{"s3", contentsource.SourceS3, "s3"},
		{"sap_odata", contentsource.SourceSAPOData, "sap_odata"},
		{"salesforce", contentsource.SourceSalesforce, "salesforce"},
		{"snowflake", contentsource.SourceSnowflake, "snowflake"},
		{"azure_ai_search", contentsource.SourceAzureAISearch, "azure_ai_search"},
	}
	seen := make(map[contentsource.SourceKind]bool, len(sourceKinds))
	for _, tc := range sourceKinds {
		t.Run("source/"+tc.name, func(t *testing.T) {
			if string(tc.kind) != tc.want {
				t.Errorf("SourceKind = %q, want %q", tc.kind, tc.want)
			}
			if seen[tc.kind] {
				t.Errorf("duplicate SourceKind %q", tc.kind)
			}
			seen[tc.kind] = true
		})
	}

	classes := []struct {
		name  string
		class contentsource.ContentClass
		want  string
	}{
		{"document", contentsource.ClassDocument, "document"},
		{"audit_log", contentsource.ClassAuditLog, "audit_log"},
		{"inventory", contentsource.ClassInventory, "inventory"},
	}
	for _, tc := range classes {
		t.Run("class/"+tc.name, func(t *testing.T) {
			if string(tc.class) != tc.want {
				t.Errorf("ContentClass = %q, want %q", tc.class, tc.want)
			}
		})
	}
}

func TestInterfaceEmbeddingsAndValueTypesCoverage(t *testing.T) {
	var _ contentsource.Source = (contentsource.PagedSource)(nil)
	var _ = (contentsource.CompletenessReporter)(nil)
	var _ = (contentsource.RichDocExtractor)(nil)

	ts := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	doc := contentsource.Document{
		Source:         contentsource.SourceConfluence,
		DocID:          "page-42",
		Title:          "Runbook",
		Body:           "content",
		ContentType:    "text/markdown",
		ACL:            []string{"group:eng"},
		Classification: "internal",
		SpaceRef:       "space:ENG",
		ModifiedAt:     ts,
		Attributes:     map[string]string{"url_path": "/spaces/ENG/pages/42"},
		ExternalLabels: []string{"purview:internal"},
	}
	if doc.Source != contentsource.SourceConfluence || doc.DocID != "page-42" || !doc.ModifiedAt.Equal(ts) {
		t.Fatalf("unexpected Document fields: %+v", doc)
	}
	entry := contentsource.DeltaEntry{
		DocRef: contentsource.DocRef{
			DocID:       "page-42",
			Title:       "Runbook",
			ContentType: "text/markdown",
			ModifiedAt:  ts,
		},
		ChangeKind: contentsource.ChangeACL,
	}
	if entry.DocRef.DocID != "page-42" || entry.ChangeKind != contentsource.ChangeACL {
		t.Fatalf("unexpected DeltaEntry: %+v", entry)
	}
	acl := contentsource.ACLResult{
		ACL:            []string{"group:eng"},
		ExternalLabels: []string{"uc:pii"},
		Classification: "confidential",
	}
	if len(acl.ACL) != 1 || len(acl.ExternalLabels) != 1 || acl.Classification != "confidential" {
		t.Fatalf("unexpected ACLResult: %+v", acl)
	}
}
