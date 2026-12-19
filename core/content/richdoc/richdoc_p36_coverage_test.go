// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package richdoc

import (
	"archive/zip"
	"bytes"
	"errors"
	"strings"
	"testing"
)

type p36ZipPart struct {
	name    string
	content string
}

const p36ContentTypes = `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>`

func p36MakeZip(t *testing.T, parts []p36ZipPart) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, p := range parts {
		w, err := zw.Create(p.name)
		if err != nil {
			t.Fatalf("zip create %q: %v", p.name, err)
		}
		if _, err := w.Write([]byte(p.content)); err != nil {
			t.Fatalf("zip write %q: %v", p.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func p36DocXML(body string) string {
	return `<?xml version="1.0"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body + `</w:body></w:document>`
}

func p36SlideXML(text string) string {
	return `<?xml version="1.0"?><p:sld xmlns:p="ppt" xmlns:a="a"><a:p><a:r><a:t>` + text + `</a:t></a:r></a:p></p:sld>`
}

func TestExtractOOXMLTotalDecompressedBudgetAcrossSlidesP36(t *testing.T) {
	// Each slide fits under MaxPartBytes, but their combined decompressed bytes
	// exceed MaxTotalDecompressed.
	s1 := p36SlideXML(strings.Repeat("A", 300))
	s2 := p36SlideXML(strings.Repeat("B", 300))
	raw := p36MakeZip(t, []p36ZipPart{
		{partContentTypes, p36ContentTypes},
		{partPPTPresent, `<p:presentation/>`},
		{"ppt/slides/slide1.xml", s1},
		{"ppt/slides/slide2.xml", s2},
	})
	lim := DefaultLimits()
	lim.MaxPartBytes = 600
	lim.MaxTotalDecompressed = 500
	if _, err := ExtractOOXML(raw, lim); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("ExtractOOXML err = %v, want ErrTooLarge", err)
	}
}

func TestExtractOOXMLOutputCapTruncationDOCXAndPPTXP36(t *testing.T) {
	// DOCX truncation stops cleanly at MaxOutputBytes without returning an error.
	rawDoc := p36MakeZip(t, []p36ZipPart{
		{partContentTypes, p36ContentTypes},
		{partWordDocument, p36DocXML(`<w:p><w:t>abcdefghij</w:t></w:p><w:p><w:t>klmnop</w:t></w:p>`)},
	})
	lim := DefaultLimits()
	lim.MaxOutputBytes = 6
	res, err := ExtractOOXML(rawDoc, lim)
	if err != nil {
		t.Fatalf("ExtractOOXML(DOCX) err = %v", err)
	}
	if res.Subtype != SubtypeDOCX {
		t.Fatalf("subtype = %q, want %q", res.Subtype, SubtypeDOCX)
	}
	if res.Text != "abcdef" {
		t.Fatalf("text = %q, want %q", res.Text, "abcdef")
	}

	// PPTX stops before opening slide 2 once MaxOutputBytes is already full.
	rawDeck := p36MakeZip(t, []p36ZipPart{
		{partContentTypes, p36ContentTypes},
		{partPPTPresent, `<p:presentation/>`},
		{"ppt/slides/slide1.xml", p36SlideXML("123456")},
		{"ppt/slides/slide2.xml", "<broken-xml"},
	})
	resDeck, err := ExtractOOXML(rawDeck, lim)
	if err != nil {
		t.Fatalf("ExtractOOXML(PPTX) err = %v", err)
	}
	if resDeck.Subtype != SubtypePPTX || resDeck.Text != "123456" {
		t.Fatalf("PPTX res = %+v, want subtype=pptx text=123456", resDeck)
	}
}

func TestExtractOOXMLXLSXNoSharedStringsAndMultipleRunsP36(t *testing.T) {
	// Workbook without xl/sharedStrings.xml yields empty text and nil error.
	emptyWB := p36MakeZip(t, []p36ZipPart{
		{partContentTypes, p36ContentTypes},
		{partXLWorkbook, `<workbook/>`},
	})
	res, err := ExtractOOXML(emptyWB, DefaultLimits())
	if err != nil {
		t.Fatalf("ExtractOOXML(empty XLSX) err = %v", err)
	}
	if res.Subtype != SubtypeXLSX || res.Text != "" {
		t.Fatalf("empty XLSX res = %+v, want subtype=xlsx text=\"\"", res)
	}

	// Rich-text shared string with multiple <r><t> runs inside a single <si>.
	multiRunWB := p36MakeZip(t, []p36ZipPart{
		{partContentTypes, p36ContentTypes},
		{partXLWorkbook, `<workbook/>`},
		{partXLSharedStr, `<sst><si><r><t>Part1</t></r><r><t>Part2</t></r></si><si><t>Row2</t></si></sst>`},
	})
	res2, err := ExtractOOXML(multiRunWB, DefaultLimits())
	if err != nil {
		t.Fatalf("ExtractOOXML(multi-run XLSX) err = %v", err)
	}
	if res2.Text != "Part1Part2\nRow2" {
		t.Fatalf("multi-run XLSX text = %q, want %q", res2.Text, "Part1Part2\nRow2")
	}
}

func TestIsSlidePartAndSlideNumEdgeCasesP36(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"ppt/slides/slide1.xml", true},
		{"ppt/slides/slide42.xml", true},
		{"ppt/slides/./slide3.xml", true},
		{"ppt/slides/slide.xml", false},
		{"ppt/slides/slide1a.xml", false},
		{"ppt/slides/_rels/slide1.xml.rels", false},
		{"ppt/slideLayouts/slideLayout1.xml", false},
		{"ppt/slides/slide1.txt", false},
		{"word/document.xml", false},
	}
	for _, tc := range cases {
		if got := isSlidePart(tc.name); got != tc.want {
			t.Errorf("isSlidePart(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}

	if got := slideNum("ppt/slides/slide1.xml"); got != 1 {
		t.Errorf("slideNum(slide1) = %d, want 1", got)
	}
	if got := slideNum("ppt/slides/slide42.xml"); got != 42 {
		t.Errorf("slideNum(slide42) = %d, want 42", got)
	}
	if got := slideNum("ppt/slides/slideX.xml"); got != 1<<30 {
		t.Errorf("slideNum(slideX) = %d, want %d", got, 1<<30)
	}
}

func TestExtractOOXMLPrecedenceAndDuplicatePrimaryPartP36(t *testing.T) {
	// Duplicate word/document.xml entries keep the first entry only.
	dupDoc := p36MakeZip(t, []p36ZipPart{
		{partContentTypes, p36ContentTypes},
		{partWordDocument, p36DocXML(`<w:p><w:t>FirstDoc</w:t></w:p>`)},
		{partWordDocument, p36DocXML(`<w:p><w:t>SecondDoc</w:t></w:p>`)},
	})
	res, err := ExtractOOXML(dupDoc, DefaultLimits())
	if err != nil {
		t.Fatalf("ExtractOOXML(dupDoc) err = %v", err)
	}
	if res.Text != "FirstDoc" {
		t.Fatalf("dupDoc text = %q, want %q", res.Text, "FirstDoc")
	}

	// When both word/document.xml and ppt/presentation.xml exist, DOCX takes precedence.
	mixed := p36MakeZip(t, []p36ZipPart{
		{partContentTypes, p36ContentTypes},
		{partWordDocument, p36DocXML(`<w:p><w:t>WordWins</w:t></w:p>`)},
		{partPPTPresent, `<p:presentation/>`},
		{"ppt/slides/slide1.xml", p36SlideXML("SlideText")},
	})
	resMixed, err := ExtractOOXML(mixed, DefaultLimits())
	if err != nil {
		t.Fatalf("ExtractOOXML(mixed) err = %v", err)
	}
	if resMixed.Subtype != SubtypeDOCX || resMixed.Text != "WordWins" {
		t.Fatalf("mixed res = %+v, want docx/WordWins", resMixed)
	}

	// readPart with nil *zip.File returns ErrNotOOXML.
	budget := int64(1024)
	if _, err := readPart(nil, DefaultLimits(), &budget); !errors.Is(err, ErrNotOOXML) {
		t.Fatalf("readPart(nil) err = %v, want ErrNotOOXML", err)
	}
}
