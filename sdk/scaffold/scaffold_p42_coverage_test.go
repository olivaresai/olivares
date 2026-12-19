// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package scaffold

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestTemplatesReturnsDefensiveCopyP42(t *testing.T) {
	first := Templates()
	want := []string{
		TemplateContentSource,
		TemplateAccessEdgeSource,
		TemplateOutputSink,
		TemplateAgentSurface,
		TemplateModelProvider,
	}
	if !slices.Equal(first, want) {
		t.Fatalf("Templates() = %v, want %v", first, want)
	}

	first[0] = "mutated-template"
	second := Templates()
	if !slices.Equal(second, want) {
		t.Fatalf("mutating returned slice affected Templates(): got %v, want %v", second, want)
	}
}

func TestResolveTemplateAndKindMatrixP42(t *testing.T) {
	okCases := []struct {
		name         string
		opts         Options
		wantTemplate string
		wantKind     string
	}{
		{
			name:         "legacy source kind",
			opts:         Options{Kind: KindSource},
			wantTemplate: TemplateAccessEdgeSource,
			wantKind:     KindSource,
		},
		{
			name:         "legacy output kind",
			opts:         Options{Kind: KindOutput},
			wantTemplate: TemplateOutputSink,
			wantKind:     KindOutput,
		},
		{
			name:         "content source template with empty kind",
			opts:         Options{Template: TemplateContentSource},
			wantTemplate: TemplateContentSource,
			wantKind:     "content-source",
		},
		{
			name:         "agent surface template with matching kind",
			opts:         Options{Template: " " + TemplateAgentSurface + " ", Kind: KindSource},
			wantTemplate: TemplateAgentSurface,
			wantKind:     KindSource,
		},
		{
			name:         "model provider template",
			opts:         Options{Template: TemplateModelProvider},
			wantTemplate: TemplateModelProvider,
			wantKind:     KindSource,
		},
	}

	for _, tc := range okCases {
		t.Run(tc.name, func(t *testing.T) {
			gotName, gotSpec, err := resolveTemplateAndKind(tc.opts)
			if err != nil {
				t.Fatalf("resolveTemplateAndKind error: %v", err)
			}
			if gotName != tc.wantTemplate || gotSpec.kind != tc.wantKind {
				t.Fatalf("got (%q, %q), want (%q, %q)", gotName, gotSpec.kind, tc.wantTemplate, tc.wantKind)
			}
		})
	}

	if _, _, err := resolveTemplateAndKind(Options{Template: TemplateOutputSink, Kind: KindSource}); err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Fatalf("expected conflict error, got %v", err)
	}
	if _, _, err := resolveTemplateAndKind(Options{Template: "unknown-preset"}); err == nil || !strings.Contains(err.Error(), "invalid") {
		t.Fatalf("expected invalid template error, got %v", err)
	}
	if _, _, err := resolveTemplateAndKind(Options{Kind: "unknown-kind"}); err == nil || !strings.Contains(err.Error(), "invalid") {
		t.Fatalf("expected invalid kind error, got %v", err)
	}
}

func TestRequireModuleDirExactMatchingP42(t *testing.T) {
	// Missing go.mod is refused.
	if err := requireModuleDir(t.TempDir(), sdkModulePath); err == nil {
		t.Fatal("expected error for missing go.mod")
	}

	// Sibling submodule prefix must not satisfy exact match.
	subDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(subDir, "go.mod"), []byte("module "+sdkModulePath+"/plugin\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := requireModuleDir(subDir, sdkModulePath); err == nil {
		t.Fatal("expected error when go.mod declares sibling submodule")
	}

	// Commented-out module directive must not satisfy exact match.
	commentDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(commentDir, "go.mod"), []byte("// module "+sdkModulePath+"\nmodule example.com/other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := requireModuleDir(commentDir, sdkModulePath); err == nil {
		t.Fatal("expected error when module path appears only in a comment")
	}

	// Exact match with surrounding whitespace succeeds.
	exactDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(exactDir, "go.mod"), []byte("\n  module "+sdkModulePath+"  \n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := requireModuleDir(exactDir, sdkModulePath); err != nil {
		t.Fatalf("expected exact module match to succeed, got %v", err)
	}
}

func TestPlanFileLayoutAndModesP42(t *testing.T) {
	baseData := data{
		Package:  "widgetaudit",
		BinName:  "acme-widget-audit",
		IsSource: true,
	}
	withoutPlugin := plan(baseData)
	if len(withoutPlugin) != 6 {
		t.Fatalf("plan without plugin = %d files, want 6", len(withoutPlugin))
	}
	if withoutPlugin[1].rel != "widgetaudit.go" || withoutPlugin[1].tmpl != "source.go.tmpl" {
		t.Fatalf("unexpected source file entry: %+v", withoutPlugin[1])
	}
	if withoutPlugin[4].rel != filepath.Join("scripts", "check-boundary.sh") || withoutPlugin[4].mode != 0o755 {
		t.Fatalf("unexpected boundary script entry: %+v", withoutPlugin[4])
	}

	contentData := data{
		Package:         "docbridge",
		BinName:         "acme-doc-bridge",
		IsContentSource: true,
		WithPlugin:      true,
	}
	withPlugin := plan(contentData)
	if len(withPlugin) != 7 {
		t.Fatalf("plan with plugin = %d files, want 7", len(withPlugin))
	}
	if withPlugin[1].tmpl != "content_source.go.tmpl" || withPlugin[2].tmpl != "content_source_test.go.tmpl" {
		t.Fatalf("unexpected content-source templates: %+v, %+v", withPlugin[1], withPlugin[2])
	}
	last := withPlugin[len(withPlugin)-1]
	wantMain := filepath.Join("cmd", "acme-doc-bridge", "main.go")
	if last.rel != wantMain || last.tmpl != "main.go.tmpl" || last.mode != 0o644 {
		t.Fatalf("unexpected plugin main entry: %+v", last)
	}
}

func TestGenerateAllTemplatesAndNonEmptyRefusalP42(t *testing.T) {
	for _, tmplName := range Templates() {
		t.Run("generate_"+tmplName, func(t *testing.T) {
			target := filepath.Join(t.TempDir(), "out")
			err := Generate(Options{
				Dir:      target,
				Name:     "acme.sample-conn",
				Module:   "example.com/acme/sample-conn",
				Template: tmplName,
			})
			if err != nil {
				t.Fatalf("Generate(%q) failed: %v", tmplName, err)
			}

			for _, rel := range []string{
				"go.mod",
				"sampleconn.go",
				"sampleconn_test.go",
				"README.md",
				".gitignore",
				filepath.Join("scripts", "check-boundary.sh"),
			} {
				st, statErr := os.Stat(filepath.Join(target, rel))
				if statErr != nil {
					t.Fatalf("expected generated file %s: %v", rel, statErr)
				}
				if st.Size() == 0 {
					t.Fatalf("generated file %s is empty", rel)
				}
			}
		})
	}

	// Refuses non-empty target directory without touching existing content.
	nonEmpty := t.TempDir()
	keepPath := filepath.Join(nonEmpty, "keep.txt")
	if err := os.WriteFile(keepPath, []byte("do-not-overwrite"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := Generate(Options{
		Dir:      nonEmpty,
		Name:     "acme.sample-conn",
		Module:   "example.com/acme/sample-conn",
		Template: TemplateOutputSink,
	})
	if err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Fatalf("Generate into non-empty dir = %v, want not-empty refusal", err)
	}
	got, readErr := os.ReadFile(keepPath)
	if readErr != nil || string(got) != "do-not-overwrite" {
		t.Fatalf("existing file altered: content=%q err=%v", string(got), readErr)
	}
}
