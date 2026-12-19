// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestAssetEncodingTable(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		header     string
		wantCoding string
		wantOK     bool
	}{
		{name: "empty header defaults to identity", header: "", wantCoding: "", wantOK: true},
		{name: "gzip accepted", header: "gzip", wantCoding: "gzip", wantOK: true},
		{name: "gzip with deflate and br", header: "deflate, br, gzip", wantCoding: "gzip", wantOK: true},
		{name: "uppercase gzip accepted", header: "GZIP", wantCoding: "gzip", wantOK: true},
		{name: "identity only", header: "identity", wantCoding: "", wantOK: true},
		{name: "unknown coding falls back to identity", header: "br, zstd", wantCoding: "", wantOK: true},
		{name: "wildcard accepts gzip", header: "*", wantCoding: "gzip", wantOK: true},
		{name: "wildcard rejected rejects all", header: "*;q=0", wantCoding: "", wantOK: false},
		{name: "gzip zero leaves identity", header: "gzip;q=0", wantCoding: "", wantOK: true},
		{name: "identity zero with gzip allowed picks gzip", header: "gzip, identity;q=0", wantCoding: "gzip", wantOK: true},
		{name: "both gzip and identity zero returns unacceptable", header: "gzip;q=0, identity;q=0", wantCoding: "", wantOK: false},
		{name: "higher identity q prefers identity", header: "gzip;q=0.5, identity;q=0.8", wantCoding: "", wantOK: true},
		{name: "equal q prefers gzip", header: "gzip;q=0.7, identity;q=0.7", wantCoding: "gzip", wantOK: true},
		{name: "higher gzip q prefers gzip", header: "gzip;q=0.9, identity;q=0.4", wantCoding: "gzip", wantOK: true},
		{name: "wildcard zero with explicit gzip allows gzip", header: "gzip;q=0.5, *;q=0", wantCoding: "gzip", wantOK: true},
		{name: "wildcard zero with explicit identity allows identity", header: "identity;q=0.5, *;q=0", wantCoding: "", wantOK: true},
		{name: "invalid quality parameter treated as zero", header: "gzip;q=1.5, identity;q=bad", wantCoding: "", wantOK: false},
		{name: "extra semicolon parameter treated as zero", header: "gzip;q=1;foo=bar, identity;q=0", wantCoding: "", wantOK: false},
		{name: "conflicting duplicate gzip keeps stricter q", header: "gzip;q=1, gzip;q=0", wantCoding: "", wantOK: true},
		{name: "conflicting duplicate identity keeps stricter q", header: "identity;q=1, identity;q=0, gzip;q=0", wantCoding: "", wantOK: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotCoding, gotOK := assetEncoding(tc.header)
			if gotCoding != tc.wantCoding || gotOK != tc.wantOK {
				t.Fatalf("assetEncoding(%q) = (%q, %v), want (%q, %v)", tc.header, gotCoding, gotOK, tc.wantCoding, tc.wantOK)
			}
		})
	}
}

func TestNewSPAAssetAndETag(t *testing.T) {
	t.Parallel()

	jsBody := []byte("console.log('olivares');")
	jsAsset := newSPAAsset("assets/app.js", jsBody)
	wantETag := fmt.Sprintf(`"%x"`, sha256.Sum256(jsBody))
	if jsAsset.etag != wantETag {
		t.Fatalf("etag = %q, want %q", jsAsset.etag, wantETag)
	}
	if !strings.Contains(jsAsset.contentType, "javascript") {
		t.Fatalf("contentType = %q, want javascript media type", jsAsset.contentType)
	}

	unknownBody := []byte("plain fallback content")
	unknownAsset := newSPAAsset("assets/blob.unknownext", unknownBody)
	if !strings.HasPrefix(unknownAsset.contentType, "text/plain") {
		t.Fatalf("fallback contentType = %q, want text/plain prefix", unknownAsset.contentType)
	}
}

func TestSPAAssetServeVariants(t *testing.T) {
	t.Parallel()

	payload := []byte(strings.Repeat("export const v = 42;\n", 32))
	asset := newSPAAsset("assets/bundle.js", payload)

	t.Run("identity GET sets immutable cache and security headers", func(t *testing.T) {
		t.Parallel()
		req := httptest.NewRequest(http.MethodGet, "/assets/bundle.js", nil)
		rec := httptest.NewRecorder()
		asset.serve(rec, req, "assets/bundle.js")

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if rec.Header().Get("Content-Encoding") != "" {
			t.Fatalf("Content-Encoding = %q, want empty", rec.Header().Get("Content-Encoding"))
		}
		if rec.Header().Get("Content-Security-Policy") != assetCSP {
			t.Fatalf("CSP = %q, want %q", rec.Header().Get("Content-Security-Policy"), assetCSP)
		}
		if rec.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
			t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
		}
		if rec.Header().Get("ETag") != asset.etag {
			t.Fatalf("ETag = %q, want %q", rec.Header().Get("ETag"), asset.etag)
		}
		if !bytes.Equal(rec.Body.Bytes(), payload) {
			t.Fatalf("body mismatch: got %d bytes, want %d", rec.Body.Len(), len(payload))
		}
	})

	t.Run("gzip GET compresses and round-trips", func(t *testing.T) {
		t.Parallel()
		req := httptest.NewRequest(http.MethodGet, "/assets/bundle.js", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		asset.serve(rec, req, "assets/bundle.js")

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if rec.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("Content-Encoding = %q, want gzip", rec.Header().Get("Content-Encoding"))
		}
		zr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
		if err != nil {
			t.Fatalf("gzip.NewReader: %v", err)
		}
		defer zr.Close()
		plain, err := io.ReadAll(zr)
		if err != nil {
			t.Fatalf("ReadAll: %v", err)
		}
		if !bytes.Equal(plain, payload) {
			t.Fatalf("gunzipped payload mismatch")
		}
	})

	t.Run("unacceptable encoding returns 406 with no-store", func(t *testing.T) {
		t.Parallel()
		req := httptest.NewRequest(http.MethodGet, "/assets/bundle.js", nil)
		req.Header.Set("Accept-Encoding", "gzip;q=0, identity;q=0")
		rec := httptest.NewRecorder()
		asset.serve(rec, req, "assets/bundle.js")

		if rec.Code != http.StatusNotAcceptable {
			t.Fatalf("status = %d, want 406", rec.Code)
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
		}
	})

	t.Run("HEAD strips Range header and returns 200 with Content-Length", func(t *testing.T) {
		t.Parallel()
		req := httptest.NewRequest(http.MethodHead, "/assets/bundle.js", nil)
		req.Header.Set("Range", "bytes=0-10")
		rec := httptest.NewRecorder()
		asset.serve(rec, req, "assets/bundle.js")

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if rec.Header().Get("Content-Length") == "" {
			t.Fatalf("expected Content-Length on HEAD response")
		}
		if rec.Body.Len() != 0 {
			t.Fatalf("HEAD body len = %d, want 0", rec.Body.Len())
		}
	})

	t.Run("gzip multipart Range falls back to full 200 response", func(t *testing.T) {
		t.Parallel()
		req := httptest.NewRequest(http.MethodGet, "/assets/bundle.js", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		req.Header.Set("Range", "bytes=0-5, 10-15")
		rec := httptest.NewRecorder()
		asset.serve(rec, req, "assets/bundle.js")

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		if rec.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("Content-Encoding = %q, want gzip", rec.Header().Get("Content-Encoding"))
		}
	})

	t.Run("matching If-None-Match returns 304 Not Modified", func(t *testing.T) {
		t.Parallel()
		req := httptest.NewRequest(http.MethodGet, "/assets/bundle.js", nil)
		req.Header.Set("If-None-Match", asset.etag)
		rec := httptest.NewRecorder()
		asset.serve(rec, req, "assets/bundle.js")

		if rec.Code != http.StatusNotModified {
			t.Fatalf("status = %d, want 304", rec.Code)
		}
		if rec.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
			t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
		}
	})
}

func TestSPAAssetResponseWriterWriteHeader(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name          string
		status        int
		wantCacheCtrl string
		wantLengthSet bool
		wantStripped  bool
	}{
		{name: "200 OK", status: http.StatusOK, wantCacheCtrl: "public, max-age=31536000, immutable", wantLengthSet: true},
		{name: "206 Partial Content", status: http.StatusPartialContent, wantCacheCtrl: "public, max-age=31536000, immutable"},
		{name: "304 Not Modified", status: http.StatusNotModified, wantCacheCtrl: "public, max-age=31536000, immutable"},
		{name: "416 Range Not Satisfiable", status: http.StatusRequestedRangeNotSatisfiable, wantCacheCtrl: "no-store", wantStripped: true},
		{name: "500 Internal Server Error", status: http.StatusInternalServerError, wantCacheCtrl: "no-store", wantStripped: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			rec.Header().Set("Content-Encoding", "gzip")
			rec.Header().Set("ETag", `"abc"`)
			rec.Header().Set("Content-Length", "999")

			w := spaAssetResponseWriter{ResponseWriter: rec, length: 123}
			w.WriteHeader(tc.status)

			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d", rec.Code, tc.status)
			}
			if got := rec.Header().Get("Cache-Control"); got != tc.wantCacheCtrl {
				t.Fatalf("Cache-Control = %q, want %q", got, tc.wantCacheCtrl)
			}
			if tc.wantLengthSet && rec.Header().Get("Content-Length") != "123" {
				t.Fatalf("Content-Length = %q, want 123", rec.Header().Get("Content-Length"))
			}
			if tc.wantStripped {
				for _, hdr := range []string{"Content-Length", "Content-Encoding", "ETag"} {
					if v := rec.Header().Get(hdr); v != "" {
						t.Fatalf("expected %s to be stripped, got %q", hdr, v)
					}
				}
			}
		})
	}
}

func TestSPAServerServeLargeAssetSkipsMissingAndSmall(t *testing.T) {
	t.Parallel()

	srv := &spaServer{
		fsys: fstest.MapFS{
			"assets/small.bin": &fstest.MapFile{Data: []byte("tiny")},
		},
	}

	cases := []struct {
		name  string
		asset string
	}{
		{name: "missing asset", asset: "assets/missing.bin"},
		{name: "small asset below threshold", asset: "assets/small.bin"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(http.MethodGet, "/"+tc.asset, nil)
			rec := httptest.NewRecorder()
			if srv.serveLargeAsset(rec, req, tc.asset) {
				t.Fatalf("serveLargeAsset(%q) = true, want false", tc.asset)
			}
		})
	}
}
