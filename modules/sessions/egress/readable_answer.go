// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
)

// The proxy reads some answers before the session gets them: for the key or the secret it wrote in
// the request, and for an inspector of answers. What it cannot read it cannot vouch for, so it asks
// for the whole answer, packed in gzip at most (askReadable), and opens that one layer itself
// (openAnswer). Go's transport would open it too, but it looks at the first Content-Encoding line
// only and drops every one of them: a body packed twice would pass for text. What is still packed,
// and a range of bytes nobody asked for, the writers refuse (keyAnswerWriter, secretAnswerWriter).

// readableAnswerKey marks, in a request's context, that the proxy reads its answer.
type readableAnswerKey struct{}

// askReadable prepares a request whose answer the proxy reads. The session's own Accept-Encoding
// goes: the answer to a client that asks for compression by default would arrive in an encoding
// the proxy does not open. So does a range of bytes, which could cut what the proxy looks for in
// two; Request-Range is an old name of Range, which Apache httpd reads up to 2.4.62. A range in
// another unit, a page of rows, cuts nothing and stays.
func askReadable(r *http.Request) *http.Request {
	if slices.ContainsFunc(slices.Concat(headerLines(r.Header, "Range"), headerLines(r.Header, "Request-Range"), headerLines(r.Header, "Range-Unit")), inBytes) {
		for key := range r.Header {
			if isHeader(key, "Range") || isHeader(key, "Request-Range") || isHeader(key, "If-Range") || isHeader(key, "Range-Unit") {
				delete(r.Header, key)
			}
		}
	}
	r.Header.Del("Accept-Encoding")
	if r.Method != http.MethodHead { // whose answer describes the plain body
		// Asked for here and not left to the transport, which then hands the answer on as it came.
		r.Header.Set("Accept-Encoding", "gzip")
	}
	return r.WithContext(context.WithValue(r.Context(), readableAnswerKey{}, true))
}

// openAnswer opens the gzip askReadable asked for. An answer packed in anything else, or more than
// once, stays as it came, under one Content-Encoding line that names all of it.
func openAnswer(resp *http.Response) {
	packed := encodings(resp.Header)
	for name := range resp.Header {
		if isHeader(name, "Content-Encoding") {
			delete(resp.Header, name)
		}
	}
	if len(packed) == 0 || resp.ContentLength == 0 || resp.StatusCode == http.StatusNoContent ||
		resp.StatusCode == http.StatusNotModified || resp.Request != nil && resp.Request.Method == http.MethodHead {
		return // no body, so nothing is packed
	}
	if len(packed) > 1 || packed[0] != "gzip" && packed[0] != "x-gzip" {
		resp.Header.Set("Content-Encoding", strings.Join(packed, ", "))
		return
	}
	resp.Header.Del("Content-Length")
	resp.ContentLength, resp.Uncompressed = -1, true
	resp.Body = &gunzip{ReadCloser: resp.Body}
}

// isHeader reports whether a line called key is the header name. A server may write a space before
// the colon: Go keeps such a line under the name as it came, where Header.Values does not look.
func isHeader(key, name string) bool { return strings.EqualFold(strings.TrimSpace(key), name) }

// headerLines are the lines of h called name (isHeader).
func headerLines(h http.Header, name string) []string {
	var lines []string
	for key, values := range h {
		if isHeader(key, name) {
			lines = append(lines, values...)
		}
	}
	return lines
}

// encodings lists what a body is packed in, from every value of every Content-Encoding line.
func encodings(h http.Header) []string {
	var packed []string
	for _, line := range headerLines(h, "Content-Encoding") {
		for encoding := range strings.SplitSeq(strings.ToLower(line), ",") {
			if encoding = strings.TrimSpace(encoding); encoding != "" && encoding != "identity" {
				packed = append(packed, encoding)
			}
		}
	}
	return packed
}

// byteRange reports whether an answer is a range of bytes, or several. A page of rows is a 206 too,
// and is not one: it names its row range in Content-Range without Range-Unit: bytes.
func byteRange(status int, h http.Header) bool {
	if status == http.StatusPartialContent {
		cr := headerLines(h, "Content-Range")
		if len(cr) == 0 || slices.ContainsFunc(cr, inBytes) || slices.ContainsFunc(headerLines(h, "Range-Unit"), inBytes) {
			return true
		}
	}
	return slices.ContainsFunc(headerLines(h, "Content-Type"), func(mediaType string) bool {
		mediaType = strings.ToLower(strings.TrimSpace(mediaType))
		return strings.HasPrefix(mediaType, "multipart/byteranges") || strings.HasPrefix(mediaType, "multipart/x-byteranges")
	})
}

// inBytes reports whether a header about ranges is about bytes: the unit comes first, in any case.
func inBytes(value string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(value)), "bytes")
}

// gunzip opens a gzip body on its first read, not before: a stream's headers must not wait for its
// first bytes.
type gunzip struct {
	io.ReadCloser
	plain *gzip.Reader
	err   error // why it did not open
}

func (g *gunzip) Read(p []byte) (int, error) {
	if g.plain == nil && g.err == nil {
		g.plain, g.err = gzip.NewReader(g.ReadCloser)
	}
	if g.err != nil {
		return 0, g.err
	}
	return g.plain.Read(p)
}
