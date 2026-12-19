// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package scaffold_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/sdk/scaffold"
)

func TestScaffoldTemplatesDefensiveCopyCoverage(t *testing.T) {
	want := []string{
		scaffold.TemplateContentSource,
		scaffold.TemplateAccessEdgeSource,
		scaffold.TemplateOutputSink,
		scaffold.TemplateAgentSurface,
		scaffold.TemplateModelProvider,
	}
	got := scaffold.Templates()
	if !slices.Equal(got, want) {
		t.Fatalf("Templates() = %v, want %v", got, want)
	}
	got[0] = "mutated"
	if again := scaffold.Templates(); !slices.Equal(again, want) {
		t.Errorf("Templates() did not return a defensive copy: got %v, want %v", again, want)
	}
}

func TestScaffoldGenerateValidationErrorsTableCoverage(t *testing.T) {
	validBase := func(dir string) scaffold.Options {
		return scaffold.Options{
			Dir:    dir,
			Name:   "acme.widget-audit",
			Module: "github.com/acme/olivares-connector-widget-audit",
			Kind:   scaffold.KindSource,
		}
	}

	fakeSDKWithoutPlugin := t.TempDir()
	if err := os.WriteFile(filepath.Join(fakeSDKWithoutPlugin, "go.mod"), []byte("module github.com/olivaresai/olivares/sdk\n"), 0o644); err != nil {
		t.Fatalf("write fake sdk go.mod: %v", err)
	}

	wrongModuleDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(wrongModuleDir, "go.mod"), []byte("module github.com/example/other\n"), 0o644); err != nil {
		t.Fatalf("write wrong go.mod: %v", err)
	}

	nonEmptyDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(nonEmptyDir, "existing.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatalf("write existing file: %v", err)
	}

	fileAsDir := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(fileAsDir, []byte("file"), 0o644); err != nil {
		t.Fatalf("write fileAsDir: %v", err)
	}

	cases := []struct {
		name    string
		mutate  func(*scaffold.Options)
		wantSub string
	}{
		{"empty dir", func(o *scaffold.Options) { o.Dir = "   " }, "Dir is required"},
		{"single part name", func(o *scaffold.Options) { o.Name = "acme" }, "Name"},
		{"three part name", func(o *scaffold.Options) { o.Name = "a.b.c" }, "Name"},
		{"uppercase name", func(o *scaffold.Options) { o.Name = "Acme.widget" }, "Name"},
		{"leading hyphen vendor", func(o *scaffold.Options) { o.Name = "-acme.widget" }, "Name"},
		{"trailing hyphen connector", func(o *scaffold.Options) { o.Name = "acme.widget-" }, "Name"},
		{"digit-leading package", func(o *scaffold.Options) { o.Name = "acme.1widget" }, "Go package name"},
		{"keyword package func", func(o *scaffold.Options) { o.Name = "acme.func" }, "Go keyword"},
		{"keyword package type", func(o *scaffold.Options) { o.Name = "acme.type" }, "Go keyword"},
		{"forbidden package main", func(o *scaffold.Options) { o.Name = "acme.main" }, "cannot be named"},
		{"forbidden package plugin", func(o *scaffold.Options) { o.Name = "acme.plugin" }, "collides with"},
		{"empty module", func(o *scaffold.Options) { o.Module = "" }, "Module is required"},
		{"whitespace module", func(o *scaffold.Options) { o.Module = "github.com/acme/bad mod" }, "must not contain whitespace"},
		{"invalid kind", func(o *scaffold.Options) { o.Kind = "module" }, "Kind"},
		{"invalid template", func(o *scaffold.Options) { o.Template = "unknown-preset"; o.Kind = "" }, "Template"},
		{"kind conflicts with template", func(o *scaffold.Options) {
			o.Template = scaffold.TemplateOutputSink
			o.Kind = scaffold.KindSource
		}, "conflicts with Template"},
		{"sdk path with whitespace", func(o *scaffold.Options) { o.SDKPath = "/tmp/has space/sdk" }, "SDKPath"},
		{"sdk path wrong module", func(o *scaffold.Options) { o.SDKPath = wrongModuleDir }, "is not the SDK module"},
		{"sdk path missing plugin submodule", func(o *scaffold.Options) {
			o.SDKPath = fakeSDKWithoutPlugin
			o.WithPlugin = true
		}, "plugin submodule"},
		{"non-empty target dir", func(o *scaffold.Options) { o.Dir = nonEmptyDir }, "not empty"},
		{"target dir is regular file", func(o *scaffold.Options) { o.Dir = fileAsDir }, "unusable"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := validBase(filepath.Join(t.TempDir(), "out"))
			tc.mutate(&opts)
			err := scaffold.Generate(opts)
			if err == nil {
				t.Fatalf("Generate() = nil error, want error containing %q", tc.wantSub)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Errorf("error = %q, want substring %q", err.Error(), tc.wantSub)
			}
		})
	}
}

func TestScaffoldGenerateArchetypeMatrixCoverage(t *testing.T) {
	cases := []struct {
		name       string
		kind       string
		template   string
		withPlugin bool
	}{
		{"legacy source no plugin", scaffold.KindSource, "", false},
		{"legacy output no plugin", scaffold.KindOutput, "", false},
		{"content-source with plugin", "", scaffold.TemplateContentSource, true},
		{"access-edge-source with plugin", "", scaffold.TemplateAccessEdgeSource, true},
		{"output-sink with plugin", "", scaffold.TemplateOutputSink, true},
		{"agent-surface no plugin", "", scaffold.TemplateAgentSurface, false},
		{"model-provider with plugin", "", scaffold.TemplateModelProvider, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			outDir := filepath.Join(t.TempDir(), "repo")
			opts := scaffold.Options{
				Dir:        outDir,
				Name:       "acme.widget-audit",
				Module:     "github.com/acme/olivares-connector-widget-audit",
				Kind:       tc.kind,
				Template:   tc.template,
				WithPlugin: tc.withPlugin,
			}
			if err := scaffold.Generate(opts); err != nil {
				t.Fatalf("Generate() unexpected error: %v", err)
			}

			expectedFiles := []string{
				"go.mod",
				"widgetaudit.go",
				"widgetaudit_test.go",
				"README.md",
				filepath.Join("scripts", "check-boundary.sh"),
				".gitignore",
			}
			if tc.withPlugin {
				expectedFiles = append(expectedFiles, filepath.Join("cmd", "acme-widget-audit", "main.go"))
			}

			for _, rel := range expectedFiles {
				info, err := os.Stat(filepath.Join(outDir, rel))
				if err != nil {
					t.Errorf("expected generated file %s missing: %v", rel, err)
					continue
				}
				if info.Size() == 0 {
					t.Errorf("generated file %s is empty", rel)
				}
			}

			scriptInfo, err := os.Stat(filepath.Join(outDir, "scripts", "check-boundary.sh"))
			if err != nil {
				t.Fatalf("stat check-boundary.sh: %v", err)
			}
			if scriptInfo.Mode().Perm()&0o111 == 0 {
				t.Errorf("check-boundary.sh mode = %o, want executable", scriptInfo.Mode().Perm())
			}

			mainPath := filepath.Join(outDir, "cmd", "acme-widget-audit", "main.go")
			_, mainErr := os.Stat(mainPath)
			if !tc.withPlugin && !os.IsNotExist(mainErr) {
				t.Errorf("WithPlugin=false unexpectedly created %s", mainPath)
			}

			goMod, err := os.ReadFile(filepath.Join(outDir, "go.mod"))
			if err != nil {
				t.Fatalf("read go.mod: %v", err)
			}
			if !strings.Contains(string(goMod), "module "+opts.Module) {
				t.Errorf("go.mod missing module directive %q", opts.Module)
			}
			hasPluginReq := strings.Contains(string(goMod), "github.com/olivaresai/olivares/sdk/plugin")
			if hasPluginReq != tc.withPlugin {
				t.Errorf("go.mod has sdk/plugin require = %v, want %v", hasPluginReq, tc.withPlugin)
			}

			src, err := os.ReadFile(filepath.Join(outDir, "widgetaudit.go"))
			if err != nil {
				t.Fatalf("read widgetaudit.go: %v", err)
			}
			if !strings.Contains(string(src), "package widgetaudit") {
				t.Errorf("widgetaudit.go missing package declaration")
			}
			if !strings.Contains(string(src), opts.Name) {
				t.Errorf("widgetaudit.go missing connector descriptor name %q", opts.Name)
			}
		})
	}
}
