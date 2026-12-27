// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package content

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/olivaresai/olivares/connectors/contentsource"
)

// maxRichBytes bounds an Office document: it is read whole or not at all.
const maxRichBytes = 25 << 20

// sniffBytes is how much of a document is looked at to tell what it is.
const sniffBytes = 512

var errNotText = fmt.Errorf("content: the document is not text: %w", contentsource.ErrSkipDocument)

// Text is the text of a document's bytes.
type Text struct {
	Body string
	// Extracted is the format the text was taken out of ("docx", "pptx", "xlsx"), or empty
	// when the bytes were text themselves.
	Extracted string
	Truncated bool
}

// UseExtractor gives the source the engine's reader of Office documents. Without one they
// are skipped.
func (s *Store) UseExtractor(ext contentsource.RichDocExtractor) { s.extractor = ext }

// ReadText reads the bytes of a live document. What holds no text, a PDF, and an Office
// document that cannot be read wrap contentsource.ErrSkipDocument: the sync counts them and
// goes on.
func (s *Store) ReadText(ctx context.Context, r io.Reader) (Text, error) {
	br := bufio.NewReaderSize(r, sniffBytes)
	head, err := br.Peek(sniffBytes)
	if err != nil && !errors.Is(err, io.EOF) {
		return Text{}, err
	}
	kind := contentsource.SniffRichDoc(head)
	switch {
	case kind == contentsource.RichDocNone && bytes.IndexByte(head, 0) >= 0:
		return Text{}, errNotText // told from its first bytes: the rest of an image is not asked for
	case kind == contentsource.RichDocNone:
		return readPlain(br)
	case kind != contentsource.RichDocOOXML || s.extractor == nil:
		return Text{}, fmt.Errorf("content: %s documents are not read here: %w", kind, contentsource.ErrSkipDocument)
	}
	raw, err := io.ReadAll(io.LimitReader(br, maxRichBytes+1))
	if err != nil {
		return Text{}, err
	}
	if len(raw) > maxRichBytes {
		return Text{}, fmt.Errorf("content: the document is larger than %d MiB: %w", maxRichBytes>>20, contentsource.ErrSkipDocument)
	}
	text, format, err := s.extractor.Extract(ctx, kind, raw)
	if err != nil {
		return Text{}, err
	}
	if format == "" {
		format = string(kind)
	}
	t := newText([]byte(text))
	t.Extracted = format
	return t, nil
}

func readPlain(r io.Reader) (Text, error) {
	raw, err := io.ReadAll(io.LimitReader(r, MaxBodyBytes+1))
	if err != nil {
		return Text{}, err
	}
	if bytes.IndexByte(raw, 0) >= 0 {
		return Text{}, errNotText
	}
	return newText(raw), nil
}

// newText cuts raw at MaxBodyBytes, between two characters, and marks the bytes that are
// not UTF-8.
func newText(raw []byte) Text {
	truncated := len(raw) > MaxBodyBytes
	if truncated {
		end := MaxBodyBytes
		for end > MaxBodyBytes-utf8.UTFMax && !utf8.RuneStart(raw[end]) {
			end--
		}
		raw = raw[:end]
	}
	return Text{Body: strings.ToValidUTF8(string(raw), "\uFFFD"), Truncated: truncated}
}

// Describe sets what doc says about its text: the type of the body, and the format it was
// taken out of. contentType is the one the source gives.
func (t Text) Describe(doc *contentsource.Document, contentType string) {
	doc.Body, doc.ContentType = t.Body, contentType
	if doc.Attributes == nil {
		doc.Attributes = map[string]string{}
	}
	if t.Extracted != "" {
		doc.ContentType = "text/plain"
		doc.Attributes["extracted"] = "true"
		doc.Attributes["source_content_type"] = t.Extracted
	}
	if t.Truncated {
		doc.Attributes["truncated"] = "true"
	}
}
