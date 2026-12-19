// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package richdoc

import (
	"errors"
	"strings"
	"testing"
)

func TestIsSlidePartAndSlideNumCoverage(t *testing.T) {
	slideCases := []struct {
		name string
		path string
		want bool
	}{
		{"slide 1", "ppt/slides/slide1.xml", true},
		{"slide 0", "ppt/slides/slide0.xml", true},
		{"slide 123", "ppt/slides/slide123.xml", true},
		{"cleaned dot prefix", "./ppt/slides/slide2.xml", true},
		{"missing number", "ppt/slides/slide.xml", false},
		{"non-digit suffix", "ppt/slides/slide1a.xml", false},
		{"rels sibling", "ppt/slides/_rels/slide1.xml.rels", false},
		{"layout part", "ppt/slideLayouts/slideLayout1.xml", false},
		{"wrong extension", "ppt/slides/slide1.txt", false},
		{"word part", "word/document.xml", false},
		{"empty", "", false},
	}
	for _, tc := range slideCases {
		t.Run("isSlidePart/"+tc.name, func(t *testing.T) {
			if got := isSlidePart(tc.path); got != tc.want {
				t.Errorf("isSlidePart(%q) = %t, want %t", tc.path, got, tc.want)
			}
		})
	}

	numCases := []struct {
		name string
		path string
		want int
	}{
		{"valid slide 7", "ppt/slides/slide7.xml", 7},
		{"valid slide 42", "./ppt/slides/slide42.xml", 42},
		{"unparseable sorts last", "ppt/slides/slidebad.xml", 1 << 30},
	}
	for _, tc := range numCases {
		t.Run("slideNum/"+tc.name, func(t *testing.T) {
			if got := slideNum(tc.path); got != tc.want {
				t.Errorf("slideNum(%q) = %d, want %d", tc.path, got, tc.want)
			}
		})
	}
}

func TestReadPartNilFileCoverage(t *testing.T) {
	budget := int64(1024)
	if _, err := readPart(nil, DefaultLimits(), &budget); !errors.Is(err, ErrNotOOXML) {
		t.Fatalf("readPart(nil) err = %v, want ErrNotOOXML", err)
	}
}

func TestExtractOOXML_XLSXEdgeCasesCoverage(t *testing.T) {
	t.Run("workbook without sharedStrings returns empty text", func(t *testing.T) {
		raw := makeZip(t, []part{
			{"[Content_Types].xml", ctypes},
			{"xl/workbook.xml", `<workbook/>`},
		})
		res, err := ExtractOOXML(raw, DefaultLimits())
		if err != nil {
			t.Fatalf("ExtractOOXML: %v", err)
		}
		if res.Subtype != SubtypeXLSX {
			t.Errorf("Subtype = %q, want %q", res.Subtype, SubtypeXLSX)
		}
		if res.Text != "" {
			t.Errorf("Text = %q, want empty", res.Text)
		}
	})

	t.Run("malformed sharedStrings XML rejected", func(t *testing.T) {
		raw := makeZip(t, []part{
			{"[Content_Types].xml", ctypes},
			{"xl/workbook.xml", `<workbook/>`},
			{"xl/sharedStrings.xml", `<sst><si><t>unclosed`},
		})
		if _, err := ExtractOOXML(raw, DefaultLimits()); !errors.Is(err, ErrMalformed) {
			t.Fatalf("err = %v, want ErrMalformed", err)
		}
	})

	t.Run("sharedStrings exceeding MaxPartBytes rejected", func(t *testing.T) {
		lim := DefaultLimits()
		lim.MaxPartBytes = 64
		raw := makeZip(t, []part{
			{"[Content_Types].xml", ctypes},
			{"xl/workbook.xml", `<workbook/>`},
			{"xl/sharedStrings.xml", `<sst><si><t>` + strings.Repeat("X", 200) + `</t></si></sst>`},
		})
		if _, err := ExtractOOXML(raw, lim); !errors.Is(err, ErrTooLarge) {
			t.Fatalf("err = %v, want ErrTooLarge", err)
		}
	})
}

func TestExtractOOXML_PPTXEdgeCasesCoverage(t *testing.T) {
	slide := func(body string) string {
		return `<?xml version="1.0"?><p:sld xmlns:p="ppt" xmlns:a="a">` + body + `</p:sld>`
	}

	t.Run("presentation with zero slides returns empty text", func(t *testing.T) {
		raw := makeZip(t, []part{
			{"[Content_Types].xml", ctypes},
			{"ppt/presentation.xml", `<p:presentation/>`},
		})
		res, err := ExtractOOXML(raw, DefaultLimits())
		if err != nil {
			t.Fatalf("ExtractOOXML: %v", err)
		}
		if res.Subtype != SubtypePPTX || res.Text != "" {
			t.Fatalf("got (%q, %q), want (%q, empty)", res.Subtype, res.Text, SubtypePPTX)
		}
	})

	t.Run("empty slide skipped without extra blank line", func(t *testing.T) {
		raw := makeZip(t, []part{
			{"[Content_Types].xml", ctypes},
			{"ppt/presentation.xml", `<p:presentation/>`},
			{"ppt/slides/slide1.xml", slide(`<a:p><a:t>Alpha</a:t></a:p>`)},
			{"ppt/slides/slide2.xml", slide(`<a:p/>`)},
			{"ppt/slides/slide3.xml", slide(`<a:p><a:t>Beta</a:t></a:p>`)},
		})
		res, err := ExtractOOXML(raw, DefaultLimits())
		if err != nil {
			t.Fatalf("ExtractOOXML: %v", err)
		}
		if res.Text != "Alpha\nBeta" {
			t.Errorf("Text = %q, want %q", res.Text, "Alpha\nBeta")
		}
	})

	t.Run("output cap stops across multiple slides", func(t *testing.T) {
		lim := DefaultLimits()
		lim.MaxOutputBytes = 6
		raw := makeZip(t, []part{
			{"[Content_Types].xml", ctypes},
			{"ppt/presentation.xml", `<p:presentation/>`},
			{"ppt/slides/slide1.xml", slide(`<a:p><a:t>123456</a:t></a:p>`)},
			{"ppt/slides/slide2.xml", slide(`<a:p><a:t>789012</a:t></a:p>`)},
		})
		res, err := ExtractOOXML(raw, lim)
		if err != nil {
			t.Fatalf("ExtractOOXML: %v", err)
		}
		if res.Text != "123456" {
			t.Errorf("Text = %q, want %q", res.Text, "123456")
		}
	})

	t.Run("total decompression budget exceeded across slides", func(t *testing.T) {
		lim := DefaultLimits()
		lim.MaxPartBytes = 4096
		lim.MaxTotalDecompressed = 500
		payload := slide(`<a:p><a:t>` + strings.Repeat("A", 300) + `</a:t></a:p>`)
		raw := makeZip(t, []part{
			{"[Content_Types].xml", ctypes},
			{"ppt/presentation.xml", `<p:presentation/>`},
			{"ppt/slides/slide1.xml", payload},
			{"ppt/slides/slide2.xml", payload},
		})
		if _, err := ExtractOOXML(raw, lim); !errors.Is(err, ErrTooLarge) {
			t.Fatalf("err = %v, want ErrTooLarge", err)
		}
	})

	t.Run("malformed XML on later slide rejected", func(t *testing.T) {
		raw := makeZip(t, []part{
			{"[Content_Types].xml", ctypes},
			{"ppt/presentation.xml", `<p:presentation/>`},
			{"ppt/slides/slide1.xml", slide(`<a:p><a:t>Good</a:t></a:p>`)},
			{"ppt/slides/slide2.xml", `<p:sld><a:p><a:t>Broken`},
		})
		if _, err := ExtractOOXML(raw, DefaultLimits()); !errors.Is(err, ErrMalformed) {
			t.Fatalf("err = %v, want ErrMalformed", err)
		}
	})
}

func TestExtractOOXML_DOCXEdgeCasesCoverage(t *testing.T) {
	t.Run("duplicate document part keeps first wins", func(t *testing.T) {
		raw := makeZip(t, []part{
			{"[Content_Types].xml", ctypes},
			{"word/document.xml", docXML(`<w:p><w:t>Primary</w:t></w:p>`)},
			{"word/document.xml", docXML(`<w:p><w:t>Spoofed</w:t></w:p>`)},
		})
		res, err := ExtractOOXML(raw, DefaultLimits())
		if err != nil {
			t.Fatalf("ExtractOOXML: %v", err)
		}
		if res.Text != "Primary" {
			t.Errorf("Text = %q, want %q", res.Text, "Primary")
		}
	})

	t.Run("multiple runs in one paragraph and empty surrounding paragraphs", func(t *testing.T) {
		raw := makeZip(t, []part{
			{"[Content_Types].xml", ctypes},
			{"word/document.xml", docXML(`<w:p/><w:p><w:r><w:t>Foo</w:t></w:r><w:r><w:t>Bar</w:t></w:r></w:p><w:p/>`)},
		})
		res, err := ExtractOOXML(raw, DefaultLimits())
		if err != nil {
			t.Fatalf("ExtractOOXML: %v", err)
		}
		if res.Text != "FooBar" {
			t.Errorf("Text = %q, want %q", res.Text, "FooBar")
		}
	})

	t.Run("malformed XML rejected", func(t *testing.T) {
		raw := makeZip(t, []part{
			{"[Content_Types].xml", ctypes},
			{"word/document.xml", `<w:document><w:body><w:p><w:t>unclosed`},
		})
		if _, err := ExtractOOXML(raw, DefaultLimits()); !errors.Is(err, ErrMalformed) {
			t.Fatalf("err = %v, want ErrMalformed", err)
		}
	})
}
