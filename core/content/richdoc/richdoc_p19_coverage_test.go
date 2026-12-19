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

type p19ZipEntry struct {
	name string
	body string
}

func p19BuildZip(t *testing.T, entries []p19ZipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		w, err := zw.Create(e.name)
		if err != nil {
			t.Fatalf("zip create %q: %v", e.name, err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatalf("zip write %q: %v", e.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func TestDefaultLimitsP19(t *testing.T) {
	t.Parallel()
	lim := DefaultLimits()
	if lim.MaxInputBytes <= 0 || lim.MaxParts <= 0 || lim.MaxPartBytes <= 0 ||
		lim.MaxTotalDecompressed <= 0 || lim.MaxOutputBytes <= 0 || lim.MaxDepth <= 0 {
		t.Fatalf("DefaultLimits contains non-positive field: %+v", lim)
	}
}

func TestExtractOOXMLFamiliesP19(t *testing.T) {
	t.Parallel()

	t.Run("DOCX extracts paragraphs and runs", func(t *testing.T) {
		t.Parallel()
		raw := p19BuildZip(t, []p19ZipEntry{
			{partContentTypes, `<Types/>`},
			{partWordDocument, `<w:document><w:body><w:p><w:r><w:t>Hello </w:t></w:r><w:r><w:t>World</w:t></w:r></w:p><w:p><w:r><w:t>Second</w:t></w:r></w:p></w:body></w:document>`},
		})
		res, err := ExtractOOXML(raw, DefaultLimits())
		if err != nil {
			t.Fatalf("ExtractOOXML DOCX: %v", err)
		}
		if res.Subtype != SubtypeDOCX {
			t.Fatalf("Subtype = %q, want %q", res.Subtype, SubtypeDOCX)
		}
		if res.Text != "Hello World\nSecond" {
			t.Fatalf("Text = %q, want %q", res.Text, "Hello World\nSecond")
		}
	})

	t.Run("PPTX sorts slides numerically and deduplicates first-wins", func(t *testing.T) {
		t.Parallel()
		raw := p19BuildZip(t, []p19ZipEntry{
			{partContentTypes, `<Types/>`},
			{partPPTPresent, `<p:presentation/>`},
			{"ppt/slides/slide10.xml", `<p:sld><a:p><a:t>Ten</a:t></a:p></p:sld>`},
			{"ppt/slides/slide2.xml", `<p:sld><a:p><a:t>Two-First</a:t></a:p></p:sld>`},
			{"ppt/slides/slide2.xml", `<p:sld><a:p><a:t>Two-Dup</a:t></a:p></p:sld>`},
			{"ppt/slides/slide1.xml", `<p:sld><a:p><a:t>One</a:t></a:p></p:sld>`},
			{"ppt/slides/slide3.xml", `<p:sld><a:p></a:p></p:sld>`},
			{"ppt/slides/_rels/slide1.xml.rels", `<Relationships/>`},
		})
		res, err := ExtractOOXML(raw, DefaultLimits())
		if err != nil {
			t.Fatalf("ExtractOOXML PPTX: %v", err)
		}
		if res.Subtype != SubtypePPTX {
			t.Fatalf("Subtype = %q, want %q", res.Subtype, SubtypePPTX)
		}
		if res.Text != "One\nTwo-First\nTen" {
			t.Fatalf("Text = %q, want %q", res.Text, "One\nTwo-First\nTen")
		}
	})

	t.Run("XLSX extracts shared strings and handles absent table", func(t *testing.T) {
		t.Parallel()
		raw := p19BuildZip(t, []p19ZipEntry{
			{partContentTypes, `<Types/>`},
			{partXLWorkbook, `<workbook/>`},
			{partXLSharedStr, `<sst><si><t>Alpha</t></si><si><t>Beta</t></si></sst>`},
		})
		res, err := ExtractOOXML(raw, DefaultLimits())
		if err != nil {
			t.Fatalf("ExtractOOXML XLSX: %v", err)
		}
		if res.Subtype != SubtypeXLSX || res.Text != "Alpha\nBeta" {
			t.Fatalf("got (%q, %q), want (%q, %q)", res.Subtype, res.Text, SubtypeXLSX, "Alpha\nBeta")
		}

		noStrings := p19BuildZip(t, []p19ZipEntry{
			{partContentTypes, `<Types/>`},
			{partXLWorkbook, `<workbook/>`},
		})
		emptyRes, err := ExtractOOXML(noStrings, DefaultLimits())
		if err != nil {
			t.Fatalf("ExtractOOXML XLSX without sharedStrings: %v", err)
		}
		if emptyRes.Subtype != SubtypeXLSX || emptyRes.Text != "" {
			t.Fatalf("got (%q, %q), want empty XLSX result", emptyRes.Subtype, emptyRes.Text)
		}
	})
}

func TestExtractOOXMLErrorSentinelsP19(t *testing.T) {
	t.Parallel()

	validDocx := p19BuildZip(t, []p19ZipEntry{
		{partContentTypes, `<Types/>`},
		{partWordDocument, `<w:document><w:p><w:t>` + strings.Repeat("a", 200) + `</w:t></w:p></w:document>`},
	})
	deepXML := strings.Repeat("<a>", 12) + "<t>deep</t>" + strings.Repeat("</a>", 12)
	deepDocx := p19BuildZip(t, []p19ZipEntry{
		{partContentTypes, `<Types/>`},
		{partWordDocument, deepXML},
	})
	entityDocx := p19BuildZip(t, []p19ZipEntry{
		{partContentTypes, `<Types/>`},
		{partWordDocument, `<w:document><w:t>&custom;</w:t></w:document>`},
	})
	noContentTypes := p19BuildZip(t, []p19ZipEntry{
		{partWordDocument, `<w:document><w:t>hi</w:t></w:document>`},
	})
	unknownPrimary := p19BuildZip(t, []p19ZipEntry{
		{partContentTypes, `<Types/>`},
		{"other/file.xml", `<root/>`},
	})

	cases := []struct {
		name string
		raw  []byte
		lim  Limits
		want error
	}{
		{
			name: "exceeds MaxInputBytes",
			raw:  validDocx,
			lim:  Limits{MaxInputBytes: 10, MaxParts: 10, MaxPartBytes: 1024, MaxTotalDecompressed: 1024, MaxOutputBytes: 1024, MaxDepth: 100},
			want: ErrTooLarge,
		},
		{
			name: "not a zip archive",
			raw:  []byte("not a zip"),
			lim:  DefaultLimits(),
			want: ErrMalformed,
		},
		{
			name: "exceeds MaxParts",
			raw:  validDocx,
			lim:  Limits{MaxInputBytes: 1 << 20, MaxParts: 1, MaxPartBytes: 1024, MaxTotalDecompressed: 1024, MaxOutputBytes: 1024, MaxDepth: 100},
			want: ErrMalformed,
		},
		{
			name: "missing content types",
			raw:  noContentTypes,
			lim:  DefaultLimits(),
			want: ErrNotOOXML,
		},
		{
			name: "no recognized primary part",
			raw:  unknownPrimary,
			lim:  DefaultLimits(),
			want: ErrNotOOXML,
		},
		{
			name: "part exceeds MaxPartBytes",
			raw:  validDocx,
			lim:  Limits{MaxInputBytes: 1 << 20, MaxParts: 10, MaxPartBytes: 32, MaxTotalDecompressed: 1024, MaxOutputBytes: 1024, MaxDepth: 100},
			want: ErrTooLarge,
		},
		{
			name: "total exceeds MaxTotalDecompressed",
			raw:  validDocx,
			lim:  Limits{MaxInputBytes: 1 << 20, MaxParts: 10, MaxPartBytes: 1024, MaxTotalDecompressed: 32, MaxOutputBytes: 1024, MaxDepth: 100},
			want: ErrTooLarge,
		},
		{
			name: "exceeds MaxDepth",
			raw:  deepDocx,
			lim:  Limits{MaxInputBytes: 1 << 20, MaxParts: 10, MaxPartBytes: 4096, MaxTotalDecompressed: 4096, MaxOutputBytes: 4096, MaxDepth: 5},
			want: ErrMalformed,
		},
		{
			name: "unknown XML entity refused",
			raw:  entityDocx,
			lim:  DefaultLimits(),
			want: ErrMalformed,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := ExtractOOXML(tc.raw, tc.lim)
			if !errors.Is(err, tc.want) {
				t.Fatalf("ExtractOOXML err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestExtractOOXMLOutputCapAndDuplicatePrimaryP19(t *testing.T) {
	t.Parallel()

	lim := DefaultLimits()
	lim.MaxOutputBytes = 5

	raw := p19BuildZip(t, []p19ZipEntry{
		{partContentTypes, `<Types/>`},
		{partWordDocument, `<w:document><w:p><w:t>FIRSTBODY</w:t></w:p></w:document>`},
		{partWordDocument, `<w:document><w:p><w:t>SECONDBODY</w:t></w:p></w:document>`},
	})
	res, err := ExtractOOXML(raw, lim)
	if err != nil {
		t.Fatalf("ExtractOOXML: %v", err)
	}
	if res.Text != "FIRST" {
		t.Fatalf("Text = %q, want %q", res.Text, "FIRST")
	}

	pptx := p19BuildZip(t, []p19ZipEntry{
		{partContentTypes, `<Types/>`},
		{partPPTPresent, `<p:presentation/>`},
		{"ppt/slides/slide1.xml", `<p:sld><a:p><a:t>12345</a:t></a:p></p:sld>`},
		{"ppt/slides/slide2.xml", `<p:sld><a:p><a:t>67890</a:t></a:p></p:sld>`},
	})
	resPPTX, err := ExtractOOXML(pptx, lim)
	if err != nil {
		t.Fatalf("ExtractOOXML PPTX cap: %v", err)
	}
	if resPPTX.Text != "12345" {
		t.Fatalf("PPTX Text = %q, want %q", resPPTX.Text, "12345")
	}
}

func TestInternalHelpersP19(t *testing.T) {
	t.Parallel()

	slideCases := []struct {
		name string
		want bool
	}{
		{"ppt/slides/slide1.xml", true},
		{"ppt/slides/slide42.xml", true},
		{"ppt/slides/slide.xml", false},
		{"ppt/slides/slide1a.xml", false},
		{"ppt/slides/_rels/slide1.xml.rels", false},
		{"ppt/slideLayouts/slideLayout1.xml", false},
	}
	for _, tc := range slideCases {
		if got := isSlidePart(tc.name); got != tc.want {
			t.Errorf("isSlidePart(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}

	if got := slideNum("ppt/slides/slide12.xml"); got != 12 {
		t.Fatalf("slideNum(12) = %d, want 12", got)
	}
	if got := slideNum("ppt/slides/slideNaN.xml"); got != 1<<30 {
		t.Fatalf("slideNum(NaN) = %d, want %d", got, 1<<30)
	}

	budget := int64(1024)
	if _, err := readPart(nil, DefaultLimits(), &budget); !errors.Is(err, ErrNotOOXML) {
		t.Fatalf("readPart(nil) err = %v, want ErrNotOOXML", err)
	}
}
