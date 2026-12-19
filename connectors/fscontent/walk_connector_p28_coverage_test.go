// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package fscontent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/connectors/contentsource"
	"github.com/olivaresai/olivares/sdk"
)

func p28WriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestWalkFiltersAndBudgetsP28(t *testing.T) {
	dir := t.TempDir()
	p28WriteFile(t, filepath.Join(dir, "readme.md"), "# Hello\n")
	p28WriteFile(t, filepath.Join(dir, "docs", "guide.txt"), "guide text")
	p28WriteFile(t, filepath.Join(dir, "docs", "photo.png"), "\x89PNG\r\n\x1a\n")
	p28WriteFile(t, filepath.Join(dir, "ignored", "secret.txt"), "skip me")
	p28WriteFile(t, filepath.Join(dir, "report.docx"), "zip-placeholder")
	if err := os.Symlink(filepath.Join(dir, "readme.md"), filepath.Join(dir, "link.md")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatalf("OpenRoot: %v", err)
	}
	defer func() { _ = root.Close() }()

	t.Run("text_only filters binaries, excludes dirs, skips symlinks", func(t *testing.T) {
		sc := &sourceConfig{
			exclude:         []string{"ignored"},
			maxFileBytes:    defaultMaxFileBytes,
			maxFiles:        100,
			maxTotalBytes:   1 << 20,
			textOnly:        true,
			extractRichDocs: false,
		}
		entries, stats, err := walk(root, sc)
		if err != nil {
			t.Fatalf("walk: %v", err)
		}
		if !stats.complete() {
			t.Fatalf("expected complete walk, got %+v", stats)
		}
		if stats.symlinks != 1 || stats.excluded != 1 || stats.binaries != 2 || len(entries) != 2 {
			t.Fatalf("unexpected walk stats=%+v entries=%d", stats, len(entries))
		}
	})

	t.Run("extractRichDocs indexes ooxml files", func(t *testing.T) {
		sc := &sourceConfig{
			include:         []string{"*.docx"},
			maxFileBytes:    defaultMaxFileBytes,
			maxFiles:        100,
			maxTotalBytes:   1 << 20,
			textOnly:        true,
			extractRichDocs: true,
		}
		entries, stats, err := walk(root, sc)
		if err != nil {
			t.Fatalf("walk: %v", err)
		}
		if stats.richDocs != 1 || len(entries) != 1 || entries[0].rel != "report.docx" {
			t.Fatalf("expected 1 rich doc, got stats=%+v entries=%+v", stats, entries)
		}
	})

	t.Run("maxFiles budget stops walk and marks incomplete", func(t *testing.T) {
		sc := &sourceConfig{
			maxFileBytes:  defaultMaxFileBytes,
			maxFiles:      1,
			maxTotalBytes: 1 << 20,
			textOnly:      true,
		}
		entries, stats, err := walk(root, sc)
		if err != nil {
			t.Fatalf("walk: %v", err)
		}
		if !stats.budgetHit || stats.complete() || len(entries) != 1 {
			t.Fatalf("expected budgetHit incomplete walk, got stats=%+v len=%d", stats, len(entries))
		}
	})

	t.Run("maxTotalBytes budget stops walk and marks incomplete", func(t *testing.T) {
		sc := &sourceConfig{
			maxFileBytes:  defaultMaxFileBytes,
			maxFiles:      100,
			maxTotalBytes: 5,
			textOnly:      true,
		}
		_, stats, err := walk(root, sc)
		if err != nil {
			t.Fatalf("walk: %v", err)
		}
		if !stats.budgetHit || stats.complete() {
			t.Fatalf("expected byte budgetHit, got stats=%+v", stats)
		}
	})
}

func TestSourceLifecyclePaginationAndFetchP28(t *testing.T) {
	s := New(WithExtractor(nil))
	if d := s.Descriptor(); d.Name != Name || d.Type != sdk.TypeContentSource {
		t.Fatalf("unexpected descriptor: %+v", d)
	}
	if s.Kind() != contentsource.ClassDocument {
		t.Fatalf("Kind = %q, want %q", s.Kind(), contentsource.ClassDocument)
	}

	// Empty root opens offline and complete.
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
		t.Fatalf("Open empty: %v", err)
	}
	if !s.ListingComplete() {
		t.Fatalf("expected empty source to be ListingComplete")
	}
	if refs, next, err := s.List(context.Background(), ""); err != nil || len(refs) != 0 || next != "" {
		t.Fatalf("List empty = (%v, %q, %v)", refs, next, err)
	}
	if _, err := s.Fetch(context.Background(), "missing.txt"); !errors.Is(err, ErrDocumentNotFound) {
		t.Fatalf("Fetch empty = %v, want ErrDocumentNotFound", err)
	}

	// Error cases on Open.
	if err := New().Open(context.Background(), sdk.Config{Settings: map[string]string{fRoot: filepath.Join(t.TempDir(), "does-not-exist")}}); err == nil {
		t.Fatalf("expected error for missing root")
	}
	fileNotDir := filepath.Join(t.TempDir(), "file.txt")
	p28WriteFile(t, fileNotDir, "hi")
	if err := New().Open(context.Background(), sdk.Config{Settings: map[string]string{fRoot: fileNotDir}}); err == nil {
		t.Fatalf("expected error for file-not-dir root")
	}
	if err := New().Open(context.Background(), sdk.Config{Settings: map[string]string{fInclude: "["}}); err == nil {
		t.Fatalf("expected error for invalid glob")
	}

	// Pagination across > listPageSize files.
	dir := t.TempDir()
	totalFiles := listPageSize + 5
	for i := 0; i < totalFiles; i++ {
		p28WriteFile(t, filepath.Join(dir, fmt.Sprintf("doc-%03d.txt", i)), fmt.Sprintf("body %d", i))
	}
	paged := New()
	if err := paged.Open(context.Background(), sdk.Config{Settings: map[string]string{fRoot: dir}}); err != nil {
		t.Fatalf("Open paged: %v", err)
	}
	defer func() {
		if err := paged.Close(context.Background()); err != nil {
			t.Errorf("Close: %v", err)
		}
		if err := paged.Close(context.Background()); err != nil {
			t.Errorf("second Close: %v", err)
		}
	}()

	page1, next1, err := paged.List(context.Background(), "")
	if err != nil || len(page1) != listPageSize || next1 != "100" {
		t.Fatalf("page1 = (len=%d, next=%q, err=%v)", len(page1), next1, err)
	}
	page2, next2, err := paged.List(context.Background(), next1)
	if err != nil || len(page2) != 5 || next2 != "" {
		t.Fatalf("page2 = (len=%d, next=%q, err=%v)", len(page2), next2, err)
	}
	if _, _, err := paged.List(context.Background(), "not-a-number"); err == nil {
		t.Fatalf("expected error for invalid cursor")
	}
	if _, _, err := paged.List(context.Background(), "-1"); err == nil {
		t.Fatalf("expected error for negative cursor")
	}
	if refs, next, err := paged.List(context.Background(), "9999"); err != nil || len(refs) != 0 || next != "" {
		t.Fatalf("out-of-range cursor = (%v, %q, %v)", refs, next, err)
	}

	doc, err := paged.Fetch(context.Background(), "doc-000.txt")
	if err != nil || doc.Body != "body 0" {
		t.Fatalf("Fetch doc-000.txt = (%+v, %v)", doc, err)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := paged.List(canceled, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("List canceled = %v", err)
	}
	if _, err := paged.Fetch(canceled, "doc-000.txt"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Fetch canceled = %v", err)
	}
}

func TestWalkHelperFunctionsP28(t *testing.T) {
	if (walkStats{readErrors: 1}).complete() || (walkStats{budgetHit: true}).complete() || !(walkStats{}).complete() {
		t.Fatalf("unexpected walkStats.complete results")
	}
	if err := validateGlob("*.md"); err != nil {
		t.Errorf("validateGlob valid: %v", err)
	}
	if err := validateGlob("["); err == nil {
		t.Errorf("validateGlob invalid: expected error")
	}
	if !matchAny([]string{"*.md"}, "docs/readme.md") || !matchAny([]string{"docs/*"}, "docs/readme.md") || matchAny([]string{"*.go"}, "docs/readme.md") {
		t.Errorf("unexpected matchAny results")
	}
	if joinRel(".", "a.txt") != "a.txt" || joinRel("", "a.txt") != "a.txt" || joinRel("dir", "a.txt") != "dir/a.txt" {
		t.Errorf("unexpected joinRel results")
	}
	if !isTextPath("NOTE.MD") || isTextPath("image.png") || isTextPath("doc.rtf") {
		t.Errorf("unexpected isTextPath results")
	}
	if !isRichDocPath("a.DOCX") || !isRichDocPath("b.pptx") || !isRichDocPath("c.xlsx") || isRichDocPath("d.pdf") {
		t.Errorf("unexpected isRichDocPath results")
	}

	ctCases := map[string]string{
		"a.md":   "text/markdown",
		"a.html": "text/html",
		"a.json": "application/json",
		"a.csv":  "text/csv",
		"a.xml":  "text/xml",
		"a.yaml": "application/yaml",
		"a.docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		"a.pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
		"a.xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		"a.txt":  "text/plain",
	}
	for name, want := range ctCases {
		if got := contentTypeFor(name); got != want {
			t.Errorf("contentTypeFor(%q) = %q, want %q", name, got, want)
		}
	}
}
