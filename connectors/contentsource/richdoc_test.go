// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package contentsource_test

import (
	"errors"
	"testing"

	"github.com/olivaresai/olivares/connectors/contentsource"
)

func TestSniffRichDoc(t *testing.T) {
	cases := []struct {
		name string
		raw  []byte
		want contentsource.RichDocKind
	}{
		{name: "pdf_header_v17", raw: []byte("%PDF-1.7\n%binary"), want: contentsource.RichDocPDF},
		{name: "pdf_exact_5_bytes", raw: []byte("%PDF-"), want: contentsource.RichDocPDF},
		{name: "pdf_truncated_4_bytes", raw: []byte("%PDF"), want: contentsource.RichDocNone},
		{name: "ooxml_zip_local_header", raw: []byte{'P', 'K', 0x03, 0x04, 0x14, 0x00}, want: contentsource.RichDocOOXML},
		{name: "ooxml_exact_4_bytes", raw: []byte{'P', 'K', 0x03, 0x04}, want: contentsource.RichDocOOXML},
		{name: "empty_zip_marker_rejected", raw: []byte{'P', 'K', 0x05, 0x06, 0x00}, want: contentsource.RichDocNone},
		{name: "spanned_zip_marker_rejected", raw: []byte{'P', 'K', 0x07, 0x08, 0x00}, want: contentsource.RichDocNone},
		{name: "plain_text", raw: []byte("hello world"), want: contentsource.RichDocNone},
		{name: "leading_space_before_pdf", raw: []byte(" %PDF-1.4"), want: contentsource.RichDocNone},
		{name: "empty_slice", raw: []byte{}, want: contentsource.RichDocNone},
		{name: "nil_slice", raw: nil, want: contentsource.RichDocNone},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := contentsource.SniffRichDoc(tc.raw); got != tc.want {
				t.Fatalf("SniffRichDoc(%x) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestErrNotExtractableWrapsErrSkipDocument(t *testing.T) {
	if !errors.Is(contentsource.ErrNotExtractable, contentsource.ErrSkipDocument) {
		t.Fatal("ErrNotExtractable must wrap ErrSkipDocument")
	}
	if errors.Is(contentsource.ErrSkipDocument, contentsource.ErrNotExtractable) {
		t.Fatal("ErrSkipDocument must not match ErrNotExtractable")
	}
}

func TestSourceKindAndContentClassConstants(t *testing.T) {
	sources := []contentsource.SourceKind{
		contentsource.SourceGDrive,
		contentsource.SourceConfluence,
		contentsource.SourceNotion,
		contentsource.SourceSharePoint,
		contentsource.SourceS3,
		contentsource.SourceSAPOData,
		contentsource.SourceSalesforce,
		contentsource.SourceSnowflake,
		contentsource.SourceAzureAISearch,
	}
	seenSource := make(map[contentsource.SourceKind]bool, len(sources))
	for _, s := range sources {
		if s == "" {
			t.Fatal("SourceKind constant must not be empty")
		}
		if seenSource[s] {
			t.Fatalf("duplicate SourceKind constant %q", s)
		}
		seenSource[s] = true
	}

	classes := []contentsource.ContentClass{
		contentsource.ClassDocument,
		contentsource.ClassAuditLog,
		contentsource.ClassInventory,
	}
	seenClass := make(map[contentsource.ContentClass]bool, len(classes))
	for _, c := range classes {
		if c == "" {
			t.Fatal("ContentClass constant must not be empty")
		}
		if seenClass[c] {
			t.Fatalf("duplicate ContentClass constant %q", c)
		}
		seenClass[c] = true
	}
}

func TestInterfaceContracts(t *testing.T) {
	var _ contentsource.Source = (contentsource.PagedSource)(nil)
	var _ = (contentsource.CompletenessReporter)(nil)
	var _ = (contentsource.RichDocExtractor)(nil)
}
