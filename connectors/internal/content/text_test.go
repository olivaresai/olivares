// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package content

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/connectors/contentsource"
)

type upperExtractor struct{ err error }

func (e upperExtractor) Extract(_ context.Context, _ contentsource.RichDocKind, raw []byte) (string, string, error) {
	return strings.ToUpper(string(raw[4:])), "docx", e.err
}

func TestReadText(t *testing.T) {
	const zip, pdf = "PK\x03\x04", "%PDF-1.7 "
	for name, tc := range map[string]struct {
		in   string
		ext  contentsource.RichDocExtractor
		want Text
		skip bool
	}{
		"text":                      {in: "plain words", want: Text{Body: "plain words"}},
		"nothing":                   {in: "", want: Text{}},
		"long text":                 {in: strings.Repeat("a", MaxBodyBytes+1), want: Text{Body: strings.Repeat("a", MaxBodyBytes), Truncated: true}},
		"cut inside a character":    {in: strings.Repeat("a", MaxBodyBytes-1) + "\u00e9", want: Text{Body: strings.Repeat("a", MaxBodyBytes-1), Truncated: true}},
		"not UTF-8":                 {in: "caf\xe9s", want: Text{Body: "caf\uFFFDs"}},
		"an image":                  {in: "\x89PNG\r\n\x1a\n\x00\x00\x00", skip: true},
		"a PDF":                     {in: pdf + "words", ext: upperExtractor{}, skip: true},
		"Office without a reader":   {in: zip + "words", skip: true},
		"Office":                    {in: zip + "words", ext: upperExtractor{}, want: Text{Body: "WORDS", Extracted: "docx"}},
		"a zip that is not Office":  {in: zip + "words", ext: upperExtractor{contentsource.ErrNotExtractable}, skip: true},
		"Office larger than a read": {in: zip + strings.Repeat("a", maxRichBytes), ext: upperExtractor{}, skip: true},
	} {
		t.Run(name, func(t *testing.T) {
			var s Store
			s.UseExtractor(tc.ext)
			got, err := s.ReadText(context.Background(), strings.NewReader(tc.in))
			if errors.Is(err, contentsource.ErrSkipDocument) != tc.skip || err != nil && !tc.skip {
				t.Fatalf("err = %v, want a skip: %v", err, tc.skip)
			}
			if got != tc.want {
				t.Fatalf("got %d bytes, extracted %q, truncated %v", len(got.Body), got.Extracted, got.Truncated)
			}
		})
	}
}

func TestReadTextLeavesTheRestOfAnImage(t *testing.T) {
	var s Store
	image := strings.NewReader("\xff\xd8\xff\xe0\x00\x10JFIF\x00" + strings.Repeat("a", MaxBodyBytes))
	if _, err := s.ReadText(context.Background(), image); !errors.Is(err, contentsource.ErrSkipDocument) || image.Len() < MaxBodyBytes-sniffBytes {
		t.Fatalf("err = %v, with %d bytes not read", err, image.Len())
	}
}

func TestDescribeSaysWhereTheTextCameFrom(t *testing.T) {
	doc := contentsource.Document{Attributes: map[string]string{"mime_type": "x"}}
	Text{Body: "words", Extracted: "docx", Truncated: true}.Describe(&doc, "application/zip")
	if doc.Body != "words" || doc.ContentType != "text/plain" || doc.Attributes["mime_type"] != "x" ||
		doc.Attributes["extracted"] != "true" || doc.Attributes["source_content_type"] != "docx" || doc.Attributes["truncated"] != "true" {
		t.Fatalf("doc = %+v", doc)
	}
	doc = contentsource.Document{}
	Text{Body: "words"}.Describe(&doc, "text/csv")
	if doc.ContentType != "text/csv" || len(doc.Attributes) != 0 {
		t.Fatalf("doc = %+v", doc)
	}
}
