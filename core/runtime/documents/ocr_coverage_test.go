// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package documents

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOCRConfigValidateCoverage(t *testing.T) {
	validModel := "Unlimited-OCR-2@sha256:" + strings.Repeat("0123456789abcdef", 4)

	cases := []struct {
		name     string
		cfg      OCRConfig
		wantErr  bool
		errMatch string
	}{
		{
			name:    "empty endpoint disables OCR cleanly",
			cfg:     OCRConfig{},
			wantErr: false,
		},
		{
			name:    "loopback ipv4 with valid digest model",
			cfg:     OCRConfig{Endpoint: "http://127.0.0.1:8080/v1", Model: validModel},
			wantErr: false,
		},
		{
			name:    "loopback secondary ipv4 address",
			cfg:     OCRConfig{Endpoint: "https://127.0.0.2:8443/v1", Model: validModel},
			wantErr: false,
		},
		{
			name:    "localhost endpoint with valid digest model",
			cfg:     OCRConfig{Endpoint: "http://localhost:8080", Model: validModel},
			wantErr: false,
		},
		{
			name:    "loopback ipv6 endpoint with valid digest model",
			cfg:     OCRConfig{Endpoint: "http://[::1]:8080/v1", Model: validModel},
			wantErr: false,
		},
		{
			name:     "non-http scheme refused",
			cfg:      OCRConfig{Endpoint: "ftp://127.0.0.1/v1", Model: validModel},
			wantErr:  true,
			errMatch: "HTTP(S) URL",
		},
		{
			name:     "file scheme refused",
			cfg:      OCRConfig{Endpoint: "file:///etc/passwd", Model: validModel},
			wantErr:  true,
			errMatch: "HTTP(S) URL",
		},
		{
			name:     "missing host refused",
			cfg:      OCRConfig{Endpoint: "http:///v1", Model: validModel},
			wantErr:  true,
			errMatch: "HTTP(S) URL",
		},
		{
			name:     "userinfo credentials in URL refused",
			cfg:      OCRConfig{Endpoint: "http://user:pass@127.0.0.1:8080/v1", Model: validModel},
			wantErr:  true,
			errMatch: "without credentials",
		},
		{
			name:     "query string refused",
			cfg:      OCRConfig{Endpoint: "http://127.0.0.1:8080/v1?key=val", Model: validModel},
			wantErr:  true,
			errMatch: "query or fragment",
		},
		{
			name:     "fragment refused",
			cfg:      OCRConfig{Endpoint: "http://127.0.0.1:8080/v1#section", Model: validModel},
			wantErr:  true,
			errMatch: "query or fragment",
		},
		{
			name:     "cloud metadata link-local IP refused",
			cfg:      OCRConfig{Endpoint: "http://169.254.169.254/latest", Model: validModel},
			wantErr:  true,
			errMatch: "loopback",
		},
		{
			name:     "public IP refused",
			cfg:      OCRConfig{Endpoint: "http://198.51.100.10/v1", Model: validModel},
			wantErr:  true,
			errMatch: "loopback",
		},
		{
			name:     "external hostname refused",
			cfg:      OCRConfig{Endpoint: "https://ocr.example.test/v1", Model: validModel},
			wantErr:  true,
			errMatch: "loopback",
		},
		{
			name:     "empty model refused when endpoint set",
			cfg:      OCRConfig{Endpoint: "http://127.0.0.1:8080/v1", Model: ""},
			wantErr:  true,
			errMatch: "Unlimited-OCR-2@sha256:",
		},
		{
			name:     "uppercase hex digest refused",
			cfg:      OCRConfig{Endpoint: "http://127.0.0.1:8080/v1", Model: "Unlimited-OCR-2@sha256:" + strings.Repeat("A", 64)},
			wantErr:  true,
			errMatch: "64 lowercase hex digits",
		},
		{
			name:     "short hex digest refused",
			cfg:      OCRConfig{Endpoint: "http://127.0.0.1:8080/v1", Model: "Unlimited-OCR-2@sha256:" + strings.Repeat("a", 63)},
			wantErr:  true,
			errMatch: "64 lowercase hex digits",
		},
		{
			name:     "overlong hex digest refused",
			cfg:      OCRConfig{Endpoint: "http://127.0.0.1:8080/v1", Model: "Unlimited-OCR-2@sha256:" + strings.Repeat("a", 65)},
			wantErr:  true,
			errMatch: "64 lowercase hex digits",
		},
		{
			name:     "wrong model prefix refused",
			cfg:      OCRConfig{Endpoint: "http://127.0.0.1:8080/v1", Model: "Other-OCR@sha256:" + strings.Repeat("a", 64)},
			wantErr:  true,
			errMatch: "Unlimited-OCR-2@sha256:",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.cfg.Validate()
			if tc.wantErr {
				if err == nil {
					t.Fatalf("Validate() = nil, want error matching %q", tc.errMatch)
				}
				if tc.errMatch != "" && !strings.Contains(err.Error(), tc.errMatch) {
					t.Errorf("Validate() error = %q, want substring %q", err.Error(), tc.errMatch)
				}
				return
			}
			if err != nil {
				t.Errorf("Validate() = %v, want nil", err)
			}
		})
	}
}

func TestOCRRecognizeResponsesCoverage(t *testing.T) {
	validModel := "Unlimited-OCR-2@sha256:" + strings.Repeat("b", 64)

	t.Run("invalid config fails before network call", func(t *testing.T) {
		cfg := OCRConfig{Endpoint: "http://198.51.100.1/v1", Model: validModel}
		if _, err := cfg.recognize(context.Background(), "data:image/jpeg;base64,eA=="); err == nil {
			t.Fatal("expected validation failure")
		}
	})

	cases := []struct {
		name        string
		endpointSfx string
		status      int
		redirectTo  string
		body        string
		wantText    string
		wantErr     string
	}{
		{
			name:        "valid completion trims trailing slash",
			endpointSfx: "/v1/",
			status:      http.StatusOK,
			body:        `{"choices":[{"finish_reason":"stop","message":{"content":"Invoice 1042"}}]}`,
			wantText:    "Invoice 1042",
		},
		{
			name:    "non-200 HTTP error",
			status:  http.StatusServiceUnavailable,
			body:    `{"error":"overloaded"}`,
			wantErr: "HTTP 503",
		},
		{
			name:       "redirect refused without following",
			status:     http.StatusFound,
			redirectTo: "http://198.51.100.99/hijack",
			wantErr:    "HTTP 302",
		},
		{
			name:    "malformed JSON body refused",
			status:  http.StatusOK,
			body:    `{not-json`,
			wantErr: "produced no text",
		},
		{
			name:    "zero choices refused",
			status:  http.StatusOK,
			body:    `{"choices":[]}`,
			wantErr: "produced no text",
		},
		{
			name:    "multiple choices refused",
			status:  http.StatusOK,
			body:    `{"choices":[{"message":{"content":"a"}},{"message":{"content":"b"}}]}`,
			wantErr: "produced no text",
		},
		{
			name:    "whitespace-only content refused",
			status:  http.StatusOK,
			body:    `{"choices":[{"finish_reason":"stop","message":{"content":"  \n\t  "}}]}`,
			wantErr: "produced no text",
		},
		{
			name:    "truncated finish_reason length refused",
			status:  http.StatusOK,
			body:    `{"choices":[{"finish_reason":"length","message":{"content":"partial text"}}]}`,
			wantErr: "did not complete the page",
		},
		{
			name:    "filtered finish_reason content_filter refused",
			status:  http.StatusOK,
			body:    `{"choices":[{"finish_reason":"content_filter","message":{"content":"filtered"}}]}`,
			wantErr: "did not complete the page",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotPath string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				if tc.redirectTo != "" {
					http.Redirect(w, r, tc.redirectTo, tc.status)
					return
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			cfg := OCRConfig{Endpoint: srv.URL + tc.endpointSfx, Model: validModel}
			got, err := cfg.recognize(context.Background(), "data:image/jpeg;base64,eA==")
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("recognize() = (%q, %v), want error containing %q", got, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("recognize() unexpected err: %v", err)
			}
			if got != tc.wantText {
				t.Errorf("recognize() = %q, want %q", got, tc.wantText)
			}
			wantPath := strings.TrimRight(tc.endpointSfx, "/") + "/chat/completions"
			if gotPath != wantPath {
				t.Errorf("request path = %q, want %q", gotPath, wantPath)
			}
		})
	}
}

func TestIsImageAndSupportsCoverage(t *testing.T) {
	imageCases := []struct {
		name string
		want bool
	}{
		{"scan.png", true},
		{"SCAN.PNG", true},
		{"photo.jpg", true},
		{"photo.JPEG", true},
		{"dir/sub/pic.webp", true},
		{"anim.gif", true},
		{"report.pdf", false},
		{"vector.svg", false},
		{"raw.bmp", false},
		{"README", false},
		{"", false},
	}
	for _, tc := range imageCases {
		if got := IsImage(tc.name); got != tc.want {
			t.Errorf("IsImage(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}

	supportCases := []struct {
		path string
		want bool
	}{
		{"doc.pdf", true},
		{"sheet.XLSX", true},
		{"deck.pptx", true},
		{"letter.docx", true},
		{"page.htm", true},
		{"page.HTML", true},
		{"data.csv", true},
		{"data.json", true},
		{"data.xml", true},
		{"book.epub", true},
		{"archive.zip", true},
		{"img.png", true},
		{"script.sh", false},
		{"binary.exe", false},
		{"notes.md", false},
		{"noext", false},
	}
	for _, tc := range supportCases {
		if got := Supports(tc.path); got != tc.want {
			t.Errorf("Supports(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}
