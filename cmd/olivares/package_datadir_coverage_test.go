// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

func TestStripExportPrefixCoverage(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "plain assignment", in: "OLIVARES_DATA_DIR=/var/lib/olivares", want: "OLIVARES_DATA_DIR=/var/lib/olivares"},
		{name: "export with space", in: "export OLIVARES_DATA_DIR=/srv/data", want: "OLIVARES_DATA_DIR=/srv/data"},
		{name: "export with tabs", in: "export\t\tOLIVARES_DATA_DIR=/srv/data", want: "OLIVARES_DATA_DIR=/srv/data"},
		{name: "word starting with export", in: "exportFOO=1", want: "exportFOO=1"},
		{name: "bare export", in: "export", want: "export"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := stripExportPrefix(tc.in); got != tc.want {
				t.Fatalf("stripExportPrefix(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestExtractDataDirFromExtraArgsCoverage(t *testing.T) {
	cases := []struct {
		name  string
		extra string
		want  string
	}{
		{name: "empty", extra: "", want: ""},
		{name: "equals form", extra: "--listen :8080 --data-dir=/var/lib/custom", want: "/var/lib/custom"},
		{name: "separate arg form", extra: "--data-dir /srv/olivares --debug", want: "/srv/olivares"},
		{name: "double quoted value", extra: `--data-dir="/srv/quoted"`, want: "/srv/quoted"},
		{name: "single quoted value", extra: `--data-dir '/srv/single'`, want: "/srv/single"},
		{name: "relative path ignored", extra: "--data-dir ./relative", want: ""},
		{name: "last absolute wins", extra: "--data-dir /first --data-dir=/second --data-dir relative", want: "/second"},
		{name: "dangling flag at end", extra: "--data-dir", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := extractDataDirFromExtraArgs(tc.extra); got != tc.want {
				t.Fatalf("extractDataDirFromExtraArgs(%q) = %q, want %q", tc.extra, got, tc.want)
			}
		})
	}
}

func TestReadTrustedPackageEnvFileCoverage(t *testing.T) {
	dir := t.TempDir()

	if vals, ok := readTrustedPackageEnvFile(""); ok || vals != nil {
		t.Fatalf("empty path = (%v, %v), want (nil, false)", vals, ok)
	}
	if vals, ok := readTrustedPackageEnvFile(filepath.Join(dir, "missing.env")); ok || vals != nil {
		t.Fatalf("missing file = (%v, %v), want (nil, false)", vals, ok)
	}
	if vals, ok := readTrustedPackageEnvFile(dir); ok || vals != nil {
		t.Fatalf("directory path = (%v, %v), want (nil, false)", vals, ok)
	}

	validPath := filepath.Join(dir, "olivares.env")
	content := strings.Join([]string{
		"# comment line",
		"; semicolon comment",
		"",
		"OTHER_VAR=ignored",
		"export OLIVARES_DATA_DIR = \"/srv/olivares-data\"",
		"OLIVARES_EXTRA_ARGS='--data-dir /srv/extra'",
		"OLIVARES_PLAIN=value123",
		"NO_EQUALS_LINE",
	}, "\n") + "\n"
	if err := os.WriteFile(validPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	vals, ok := readTrustedPackageEnvFile(validPath)
	if !ok {
		t.Fatal("valid 0600 env file rejected")
	}
	if vals["OLIVARES_DATA_DIR"] != "/srv/olivares-data" ||
		vals["OLIVARES_EXTRA_ARGS"] != "--data-dir /srv/extra" ||
		vals["OLIVARES_PLAIN"] != "value123" {
		t.Fatalf("parsed values = %#v", vals)
	}
	if _, exists := vals["OTHER_VAR"]; exists {
		t.Fatalf("non-OLIVARES_ key should be ignored: %#v", vals)
	}

	// Symlink must be rejected.
	linkPath := filepath.Join(dir, "link.env")
	if err := os.Symlink(validPath, linkPath); err != nil {
		t.Fatal(err)
	}
	if _, ok := readTrustedPackageEnvFile(linkPath); ok {
		t.Fatal("symlink env file must be rejected")
	}

	// Group-writable or world-writable file must be rejected.
	for _, mode := range []os.FileMode{0o620, 0o602, 0o664} {
		unsafePath := filepath.Join(dir, "unsafe.env")
		if err := os.WriteFile(unsafePath, []byte("OLIVARES_DATA_DIR=/srv/x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(unsafePath, mode); err != nil {
			t.Fatal(err)
		}
		if _, ok := readTrustedPackageEnvFile(unsafePath); ok {
			t.Fatalf("mode %04o env file must be rejected", mode)
		}
		_ = os.Remove(unsafePath)
	}
}

func TestPackageInstallDetectionAndHintsCoverage(t *testing.T) {
	origEnv := packageEnvFilePath
	origData := packageDataDirPath
	origUnits := packageServiceUnitPaths
	t.Cleanup(func() {
		packageEnvFilePath = origEnv
		packageDataDirPath = origData
		packageServiceUnitPaths = origUnits
	})

	dir := t.TempDir()
	packageEnvFilePath = filepath.Join(dir, "missing.env")
	packageDataDirPath = filepath.Join(dir, "missing-data")
	packageServiceUnitPaths = []string{"", filepath.Join(dir, "missing.service")}

	if packageEnvFileExists() {
		t.Fatal("packageEnvFileExists() = true for missing file")
	}
	if hostHasPackageInstall() {
		t.Fatal("hostHasPackageInstall() = true when nothing exists")
	}
	if got := packagedDataDirHint(); got != packageDataDirPath {
		t.Fatalf("packagedDataDirHint() = %q, want %q", got, packageDataDirPath)
	}

	// Service unit presence triggers hostHasPackageInstall.
	unitFile := filepath.Join(dir, "olivares.service")
	if err := os.WriteFile(unitFile, []byte("[Unit]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	packageServiceUnitPaths = []string{unitFile}
	if !hostHasPackageInstall() {
		t.Fatal("hostHasPackageInstall() = false when service unit exists")
	}

	// Configured OLIVARES_EXTRA_ARGS data dir is returned by packageConfiguredDataDir and packagedDataDirHint.
	envFile := filepath.Join(dir, "olivares.env")
	if err := os.WriteFile(envFile, []byte("OLIVARES_EXTRA_ARGS=--data-dir /srv/from-extra\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	packageEnvFilePath = envFile
	if got, ok := packageConfiguredDataDir(); !ok || got != "/srv/from-extra" {
		t.Fatalf("packageConfiguredDataDir() = (%q, %v), want (/srv/from-extra, true)", got, ok)
	}
	if got := packagedDataDirHint(); got != "/srv/from-extra" {
		t.Fatalf("packagedDataDirHint() = %q, want /srv/from-extra", got)
	}

	// OLIVARES_DATA_DIR takes precedence over OLIVARES_EXTRA_ARGS.
	if err := os.WriteFile(envFile, []byte("OLIVARES_DATA_DIR=/srv/direct\nOLIVARES_EXTRA_ARGS=--data-dir /srv/from-extra\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, ok := packageConfiguredDataDir(); !ok || got != "/srv/direct" {
		t.Fatalf("packageConfiguredDataDir() = (%q, %v), want (/srv/direct, true)", got, ok)
	}
}

func TestCanonicalAndReadableDataDirCoverage(t *testing.T) {
	base := t.TempDir()
	realDir := filepath.Join(base, "real")
	if err := os.Mkdir(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(base, "link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}

	wantCanonical, err := filepath.EvalSymlinks(realDir)
	if err != nil {
		t.Fatal(err)
	}
	if got := canonicalDataDir(linkDir); got != filepath.Clean(wantCanonical) {
		t.Fatalf("canonicalDataDir(link) = %q, want %q", got, wantCanonical)
	}

	if dirPermissionDenied(realDir) {
		t.Fatal("readable dir reported permission denied")
	}
	got, err := readableDataDir(realDir)
	if err != nil || got != realDir {
		t.Fatalf("readableDataDir = (%q, %v), want (%q, nil)", got, err, realDir)
	}

	regularFile := filepath.Join(base, "file.txt")
	if err := os.WriteFile(regularFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if dirPermissionDenied(regularFile) {
		t.Fatal("regular file should not report dirPermissionDenied")
	}

	permErr := errDataDirPermission(realDir)
	if exitcode.From(permErr) != exitcode.Auth || !strings.Contains(permErr.Error(), "permission denied") {
		t.Fatalf("errDataDirPermission = %v (code %d), want Auth permission denied", permErr, exitcode.From(permErr))
	}
}
