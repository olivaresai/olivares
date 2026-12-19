// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package contentsource_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/olivaresai/olivares/connectors/contentsource"
)

type p64StubExtractor struct {
	text    string
	subtype string
	err     error
}

func (e p64StubExtractor) Extract(_ context.Context, _ contentsource.RichDocKind, _ []byte) (string, string, error) {
	return e.text, e.subtype, e.err
}

func TestSniffRichDocMagicAndBoundariesP64(t *testing.T) {
	cases := []struct {
		name string
		raw  []byte
		want contentsource.RichDocKind
	}{
		{"nil", nil, contentsource.RichDocNone},
		{"empty", []byte{}, contentsource.RichDocNone},
		{"short-pdf", []byte("%PDF"), contentsource.RichDocNone},
		{"exact-pdf", []byte("%PDF-"), contentsource.RichDocPDF},
		{"pdf-header", []byte("%PDF-1.7\n%body"), contentsource.RichDocPDF},
		{"lowercase-pdf", []byte("%pdf-1.7"), contentsource.RichDocNone},
		{"short-zip", []byte{'P', 'K', 0x03}, contentsource.RichDocNone},
		{"exact-ooxml", []byte{'P', 'K', 0x03, 0x04}, contentsource.RichDocOOXML},
		{"ooxml-payload", []byte{'P', 'K', 0x03, 0x04, 0x14, 0x00}, contentsource.RichDocOOXML},
		{"empty-zip-marker", []byte{'P', 'K', 0x05, 0x06, 0x00, 0x00}, contentsource.RichDocNone},
		{"spanned-zip-marker", []byte{'P', 'K', 0x07, 0x08, 0x00, 0x00}, contentsource.RichDocNone},
		{"plain-text", []byte("# Markdown heading\n"), contentsource.RichDocNone},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := contentsource.SniffRichDoc(tc.raw); got != tc.want {
				t.Errorf("SniffRichDoc(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestErrNotExtractableWrapsErrSkipDocumentP64(t *testing.T) {
	if !errors.Is(contentsource.ErrNotExtractable, contentsource.ErrSkipDocument) {
		t.Fatal("ErrNotExtractable must wrap ErrSkipDocument")
	}
	if contentsource.ErrNotExtractable == contentsource.ErrSkipDocument {
		t.Fatal("ErrNotExtractable must be distinct from ErrSkipDocument")
	}
	wrapped := fmt.Errorf("fetch doc-1: %w", contentsource.ErrNotExtractable)
	if !errors.Is(wrapped, contentsource.ErrNotExtractable) {
		t.Fatal("wrapped error must match ErrNotExtractable")
	}
	if !errors.Is(wrapped, contentsource.ErrSkipDocument) {
		t.Fatal("wrapped error must match ErrSkipDocument")
	}
}

func TestSourceKindAndContentClassConstantsP64(t *testing.T) {
	kinds := []contentsource.SourceKind{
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
	seenKind := make(map[contentsource.SourceKind]bool, len(kinds))
	for _, k := range kinds {
		if k == "" {
			t.Fatal("SourceKind constant must not be empty")
		}
		if seenKind[k] {
			t.Fatalf("duplicate SourceKind constant: %q", k)
		}
		seenKind[k] = true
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
			t.Fatalf("duplicate ContentClass constant: %q", c)
		}
		seenClass[c] = true
	}
}

func TestInterfaceContractsAndRichDocKindsP64(t *testing.T) {
	var _ contentsource.Source = (contentsource.PagedSource)(nil)
	var _ = (contentsource.CompletenessReporter)(nil)
	var ext contentsource.RichDocExtractor = p64StubExtractor{err: contentsource.ErrNotExtractable}

	_, _, err := ext.Extract(context.Background(), contentsource.RichDocPDF, []byte("%PDF-1.7"))
	if !errors.Is(err, contentsource.ErrSkipDocument) {
		t.Fatalf("Extract error = %v, want ErrSkipDocument", err)
	}
	if contentsource.RichDocNone != "" {
		t.Fatalf("RichDocNone = %q, want empty string", contentsource.RichDocNone)
	}
	if contentsource.RichDocOOXML == contentsource.RichDocPDF || contentsource.RichDocOOXML == "" || contentsource.RichDocPDF == "" {
		t.Fatalf("invalid RichDocKind constants: ooxml=%q pdf=%q", contentsource.RichDocOOXML, contentsource.RichDocPDF)
	}
}
