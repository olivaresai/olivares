// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

// However an answer begins, it carries the engine's headers, those of the app that the
// preview passes on, and the preview's isolation, which nobody set on the engine's writer here.
func TestPreviewWriterSettlesTheHeadersWhenTheAnswerBegins(t *testing.T) {
	for _, tc := range []struct {
		name   string
		begin  func(http.ResponseWriter)
		status int
	}{
		{"a status", func(w http.ResponseWriter) { w.WriteHeader(http.StatusTeapot) }, http.StatusTeapot},
		{"an upgrade's status", func(w http.ResponseWriter) { w.WriteHeader(http.StatusSwitchingProtocols) }, http.StatusSwitchingProtocols},
		{"a body", func(w http.ResponseWriter) { _, _ = io.WriteString(w, "body") }, http.StatusOK},
		{"a flush", func(w http.ResponseWriter) { _ = http.NewResponseController(w).Flush() }, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			rec.Header().Set("X-Request-ID", "r1")
			rec.Header().Set("Vary", "Origin")
			rec.Header().Set("X-Frame-Options", "DENY")
			w := &previewWriter{engine: rec, app: http.Header{}}
			// As httputil.ReverseProxy relays an informational response.
			actOnTheOrigin(w.Header())
			w.WriteHeader(http.StatusEarlyHints)
			clear(w.Header())

			actOnTheOrigin(w.Header())
			w.Header().Set("Content-Type", "text/css")
			w.Header().Set("Vary", "Accept")
			tc.begin(w)
			want := http.Header{
				"Content-Security-Policy": {previewCSP},
				"Content-Type":            {"text/css"},
				"Vary":                    {"Origin", "Accept"},
				"X-Content-Type-Options":  {"nosniff"},
				"X-Request-Id":            {"r1"},
			}
			if res := rec.Result(); res.StatusCode != tc.status || !reflect.DeepEqual(res.Header, want) {
				t.Fatalf("answer = %d %v, want %d %v", res.StatusCode, res.Header, tc.status, want)
			}
			// Settled once: a stream that writes for hours adds nothing to the engine's headers.
			if _, _ = io.WriteString(w, "more"); !reflect.DeepEqual(rec.Header(), want) {
				t.Fatalf("a later write changed the engine's headers to %v, want %v", rec.Header(), want)
			}
		})
	}
}

// http.ResponseController looks for what a writer lacks on the one its Unwrap returns: with
// one here, a flush or an upgrade could begin an answer past the preview's writer.
func TestPreviewWriterDoesNotUnwrap(t *testing.T) {
	if _, ok := any(&previewWriter{}).(interface{ Unwrap() http.ResponseWriter }); ok {
		t.Fatal("previewWriter gives away the engine's writer")
	}
}
