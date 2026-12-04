// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnterpriseImportsAreDeclarations(t *testing.T) {
	for _, tc := range []struct {
		name, source      string
		imported, invalid bool
	}{
		{"direct", "package p\nimport \"" + enterpriseModule + "/activation\"", true, false},
		{"alias", "package p\nimport other \"" + enterpriseModule + "/activation\"", true, false},
		{"blank", "package p\nimport _ \"" + enterpriseModule + "/activation\"", true, false},
		{"dot", "package p\nimport . \"" + enterpriseModule + "/activation\"", true, false},
		{"raw", "package p\nimport `" + enterpriseModule + "`", true, false},
		{"strings and comments", "package p\n// import \"" + enterpriseModule + "\"\nvar fixture = `import \"" + enterpriseModule + "/activation\"`", false, false},
		{"different module", "package p\nimport \"" + enterpriseModule + "-other/pkg\"", false, false},
		{"malformed import", "package p\nimport (", false, true},
		{"malformed body", "package p\nfunc broken( {", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "source.go")
			if err := os.WriteFile(path, []byte(tc.source), 0600); err != nil {
				t.Fatal(err)
			}
			found, err := importsEnterprise(path)
			if (err != nil) != tc.invalid || found != tc.imported {
				t.Fatalf("imported=%t error=%v; want imported=%t invalid=%t", found, err, tc.imported, tc.invalid)
			}
		})
	}
}

func TestImportScanDoesNotExcludeTestFilesOrIgnoreErrors(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fixture_test.go")
	if err := os.WriteFile(path, []byte("package p\nimport _ \""+enterpriseModule+"/activation\""), 0600); err != nil {
		t.Fatal(err)
	}
	found, err := scanImports(dir)
	if err != nil || len(found) != 1 || found[0] != path {
		t.Fatalf("scan=%v err=%v", found, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bad.go"), []byte("package"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := scanImports(dir); err == nil {
		t.Fatal("malformed source was ignored")
	}
	if _, err := scanImports(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("missing tree appeared clean")
	}
}

func TestImportScanSkipsCheckoutMetadataAndInstalledPackages(t *testing.T) {
	dir := t.TempDir()
	for _, skipped := range []string{".git", "node_modules", filepath.Join("web", "node_modules")} {
		path := filepath.Join(dir, skipped, "dep.go")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("package p\nimport _ \""+enterpriseModule+"\""), 0600); err != nil {
			t.Fatal(err)
		}
	}
	source := filepath.Join(dir, "web", "tool.go")
	if err := os.WriteFile(source, []byte("package p\nimport _ \""+enterpriseModule+"/activation\""), 0600); err != nil {
		t.Fatal(err)
	}
	found, err := scanImports(dir)
	if err != nil || len(found) != 1 || found[0] != source {
		t.Fatalf("scan=%v err=%v; want only %s", found, err, source)
	}
}
