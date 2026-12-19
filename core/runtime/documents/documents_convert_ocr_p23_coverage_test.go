// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package documents

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const p23ValidOCRModel = "Unlimited-OCR-2@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestSupportsP23(t *testing.T) {
	t.Parallel()

	cases := []struct {
		path string
		want bool
	}{
		{"photo.png", true},
		{"PHOTO.JPG", true},
		{"scan.JpEg", true},
		{"dir/image.webp", true},
		{"anim.gif", true},
		{"report.pdf", true},
		{"memo.docx", true},
		{"deck.pptx", true},
		{"sheet.xlsx", true},
		{"page.html", true},
		{"page.htm", true},
		{"data.csv", true},
		{"payload.json", true},
		{"feed.xml", true},
		{"book.epub", true},
		{"archive.zip", true},
		{"notes.txt", false},
		{"readme.md", false},
		{"binary.exe", false},
		{"noext", false},
		{"", false},
	}

	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			t.Parallel()
			if got := Supports(tc.path); got != tc.want {
				t.Fatalf("Supports(%q) = %v, want %v", tc.path, got, tc.want)
			}
		})
	}
}

func TestIsImageP23(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		want bool
	}{
		{"a.png", true},
		{"A.PNG", true},
		{"b.jpg", true},
		{"c.jpeg", true},
		{"d.webp", true},
		{"e.gif", true},
		{"doc.pdf", false},
		{"sheet.xlsx", false},
		{"plain.txt", false},
		{"", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := IsImage(tc.name); got != tc.want {
				t.Fatalf("IsImage(%q) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

func TestOCRConfigValidateP23(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		cfg     OCRConfig
		wantErr string
	}{
		{
			name: "empty endpoint disables OCR",
			cfg:  OCRConfig{},
		},
		{
			name: "loopback IPv4 with valid digest alias",
			cfg:  OCRConfig{Endpoint: "http://127.0.0.1:8080/v1", Model: p23ValidOCRModel},
		},
		{
			name: "localhost HTTPS with valid digest alias",
			cfg:  OCRConfig{Endpoint: "https://localhost:8443/v1", Model: p23ValidOCRModel},
		},
		{
			name: "loopback IPv6 with valid digest alias",
			cfg:  OCRConfig{Endpoint: "http://[::1]:8080", Model: p23ValidOCRModel},
		},
		{
			name:    "non-http scheme rejected",
			cfg:     OCRConfig{Endpoint: "ftp://127.0.0.1/v1", Model: p23ValidOCRModel},
			wantErr: "HTTP(S) URL",
		},
		{
			name:    "credentials in URL rejected",
			cfg:     OCRConfig{Endpoint: "http://user:pass@127.0.0.1:8080", Model: p23ValidOCRModel},
			wantErr: "HTTP(S) URL",
		},
		{
			name:    "query string rejected",
			cfg:     OCRConfig{Endpoint: "http://127.0.0.1:8080/v1?x=1", Model: p23ValidOCRModel},
			wantErr: "HTTP(S) URL",
		},
		{
			name:    "fragment rejected",
			cfg:     OCRConfig{Endpoint: "http://127.0.0.1:8080/v1#frag", Model: p23ValidOCRModel},
			wantErr: "HTTP(S) URL",
		},
		{
			name:    "remote public IP rejected",
			cfg:     OCRConfig{Endpoint: "http://198.51.100.10:8080", Model: p23ValidOCRModel},
			wantErr: "loopback",
		},
		{
			name:    "remote hostname rejected",
			cfg:     OCRConfig{Endpoint: "https://ocr.example.invalid/v1", Model: p23ValidOCRModel},
			wantErr: "loopback",
		},
		{
			name:    "empty model rejected",
			cfg:     OCRConfig{Endpoint: "http://127.0.0.1:8080", Model: ""},
			wantErr: "declared served alias",
		},
		{
			name:    "uppercase hex digest rejected",
			cfg:     OCRConfig{Endpoint: "http://127.0.0.1:8080", Model: strings.ToUpper(p23ValidOCRModel)},
			wantErr: "declared served alias",
		},
		{
			name:    "short digest rejected",
			cfg:     OCRConfig{Endpoint: "http://127.0.0.1:8080", Model: "Unlimited-OCR-2@sha256:0123456789abcdef"},
			wantErr: "declared served alias",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.cfg.Validate()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate() unexpected error = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Validate() error = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func TestBoundedBufferWriteP23(t *testing.T) {
	t.Parallel()

	var b boundedBuffer
	b.limit = 8

	n, err := b.Write([]byte("abcd"))
	if err != nil || n != 4 {
		t.Fatalf("first Write() = (%d, %v), want (4, nil)", n, err)
	}
	n, err = b.Write([]byte("efgh"))
	if err != nil || n != 4 {
		t.Fatalf("second Write() = (%d, %v), want (4, nil)", n, err)
	}
	if n, err = b.Write(nil); err != nil || n != 0 {
		t.Fatalf("empty Write at limit = (%d, %v), want (0, nil)", n, err)
	}
	if n, err = b.Write([]byte("!")); err == nil || n != 0 {
		t.Fatalf("overflow Write() = (%d, %v), want (0, error)", n, err)
	}
	if string(b.data) != "abcdefgh" {
		t.Fatalf("buffer mutated on overflow: %q", b.data)
	}
}

func TestMarkdownWithOCRErrorGuardsP23(t *testing.T) {
	ctx := context.Background()

	t.Run("invalid OCR config fails immediately", func(t *testing.T) {
		_, err := MarkdownWithOCR(ctx, "doc.pdf", []byte("x"), OCRConfig{Endpoint: "http://198.51.100.5:8080", Model: p23ValidOCRModel})
		if err == nil || !strings.Contains(err.Error(), "loopback") {
			t.Fatalf("err = %v, want loopback validation error", err)
		}
	})

	t.Run("unsupported format rejected", func(t *testing.T) {
		_, err := Markdown(ctx, "notes.txt", []byte("hello"))
		if err == nil || !strings.Contains(err.Error(), "not supported") {
			t.Fatalf("err = %v, want not supported error", err)
		}
	})

	t.Run("empty payload rejected", func(t *testing.T) {
		_, err := Markdown(ctx, "doc.pdf", nil)
		if err == nil || !strings.Contains(err.Error(), "must contain between 1") {
			t.Fatalf("err = %v, want size error", err)
		}
	})

	t.Run("missing python binary fails cleanly", func(t *testing.T) {
		orig := converterPython
		converterPython = filepath.Join(t.TempDir(), "nonexistent-python3")
		defer func() { converterPython = orig }()

		_, err := Markdown(ctx, "doc.csv", []byte("a,b\n1,2\n"))
		if err == nil || !strings.Contains(err.Error(), "MarkItDown is unavailable") {
			t.Fatalf("err = %v, want unavailable error", err)
		}
	})

	t.Run("saturated slots return ErrBusy", func(t *testing.T) {
		for range cap(conversionSlots) {
			conversionSlots <- struct{}{}
		}
		defer func() {
			for range cap(conversionSlots) {
				<-conversionSlots
			}
		}()

		_, err := Markdown(ctx, "doc.csv", []byte("a,b\n1,2\n"))
		if !errors.Is(err, ErrBusy) {
			t.Fatalf("err = %v, want ErrBusy", err)
		}
	})
}

func TestConvertErrorGuardsP23(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "subdir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sample.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	ctx := context.Background()
	if _, err := Convert(ctx, root, "missing.pdf"); err == nil || !strings.Contains(err.Error(), "open document") {
		t.Fatalf("missing file err = %v, want open document error", err)
	}
	if _, err := Convert(ctx, root, "subdir"); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("directory err = %v, want regular file error", err)
	}
	if _, err := Convert(ctx, root, "sample.txt"); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("unsupported file err = %v, want not supported error", err)
	}
}
