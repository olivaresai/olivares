// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestImportsEnterpriseEmptyAndStdlibOnlyP56(t *testing.T) {
	dir := t.TempDir()
	src := "package clean\n\nimport (\n\t\"fmt\"\n\t\"strings\"\n)\n\nvar _ = fmt.Sprintf\nvar _ = strings.TrimSpace\n"
	path := filepath.Join(dir, "clean.go")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	found, err := importsEnterprise(path)
	if err != nil {
		t.Fatalf("importsEnterprise unexpected error: %v", err)
	}
	if found {
		t.Fatal("stdlib-only file reported as importing enterprise")
	}
}

func TestImportsEnterpriseBuildTaggedFileP56(t *testing.T) {
	dir := t.TempDir()
	src := "//go:build ignore\n\npackage tagged\n\nimport \"" + enterpriseModule + "/pkg/sub\"\n"
	path := filepath.Join(dir, "tagged.go")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	found, err := importsEnterprise(path)
	if err != nil {
		t.Fatalf("importsEnterprise build-tagged error: %v", err)
	}
	if !found {
		t.Fatal("build-tagged enterprise import was not detected")
	}
}

func TestImportsEnterpriseMissingFileErrorP56(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does_not_exist.go")
	found, err := importsEnterprise(missing)
	if err == nil {
		t.Fatal("expected error for missing file, got nil")
	}
	if found {
		t.Fatal("expected found=false for missing file")
	}
}

func TestScanImportsEmptyAndNonGoFilesP56(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"README.md": "import \"" + enterpriseModule + "\"\n",
		"notes.txt": enterpriseModule + "/activation\n",
		"main.py":   "import os\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	found, err := scanImports(dir)
	if err != nil {
		t.Fatalf("scanImports unexpected error: %v", err)
	}
	if len(found) != 0 {
		t.Fatalf("scanImports returned %v, want empty for non-Go files", found)
	}
}

func TestScanImportsDeterministicOrderAcrossSubdirsP56(t *testing.T) {
	dir := t.TempDir()
	files := []string{
		filepath.Join(dir, "a", "one.go"),
		filepath.Join(dir, "b", "nested", "two.go"),
	}
	for _, f := range files {
		if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
			t.Fatal(err)
		}
		src := "package sub\nimport _ \"" + enterpriseModule + "/license\"\n"
		if err := os.WriteFile(f, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Also write a clean Go file to verify it is not included.
	if err := os.WriteFile(filepath.Join(dir, "a", "clean.go"), []byte("package sub\nimport \"os\"\nvar _ = os.Args\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	first, err := scanImports(dir)
	if err != nil {
		t.Fatalf("first scanImports: %v", err)
	}
	second, err := scanImports(dir)
	if err != nil {
		t.Fatalf("second scanImports: %v", err)
	}
	if len(first) != 2 || first[0] != files[0] || first[1] != files[1] {
		t.Fatalf("first = %v, want %v", first, files)
	}
	if len(second) != len(first) || second[0] != first[0] || second[1] != first[1] {
		t.Fatalf("scanImports non-deterministic: %v vs %v", first, second)
	}
}
