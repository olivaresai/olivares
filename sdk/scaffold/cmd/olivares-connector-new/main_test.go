// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func localSDKDir(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	// sdk/scaffold/cmd/olivares-connector-new/main_test.go -> sdk/
	dir := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(thisFile))))
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
		t.Fatalf("expected sdk go.mod in %q: %v", dir, err)
	}
	return dir
}

func TestRunFlagValidationAndErrors(t *testing.T) {
	cases := []struct {
		name       string
		args       func(dir string) []string
		wantCode   int
		wantStderr string
	}{
		{
			name:       "help flag",
			args:       func(string) []string { return []string{"-h"} },
			wantCode:   0,
			wantStderr: "Usage: olivares-connector-new",
		},
		{
			name:       "unknown flag",
			args:       func(string) []string { return []string{"-does-not-exist"} },
			wantCode:   2,
			wantStderr: "flag provided but not defined",
		},
		{
			name:       "missing required dir",
			args:       func(string) []string { return []string{"-name", "acme.widget", "-module", "example.com/acme/widget"} },
			wantCode:   1,
			wantStderr: "Dir is required",
		},
		{
			name:       "missing required name",
			args:       func(dir string) []string { return []string{"-dir", dir, "-module", "example.com/acme/widget"} },
			wantCode:   1,
			wantStderr: "Name \"\" is invalid",
		},
		{
			name:       "missing required module",
			args:       func(dir string) []string { return []string{"-dir", dir, "-name", "acme.widget"} },
			wantCode:   1,
			wantStderr: "Module is required",
		},
		{
			name: "invalid connector name",
			args: func(dir string) []string {
				return []string{"-dir", dir, "-name", "Acme.Widget", "-module", "example.com/acme/widget"}
			},
			wantCode:   1,
			wantStderr: "lowercase",
		},
		{
			name: "invalid kind",
			args: func(dir string) []string {
				return []string{"-dir", dir, "-name", "acme.widget", "-module", "example.com/acme/widget", "-kind", "module"}
			},
			wantCode:   1,
			wantStderr: "Kind \"module\" is invalid",
		},
		{
			name: "invalid sdk-path",
			args: func(dir string) []string {
				return []string{"-dir", dir, "-name", "acme.widget", "-module", "example.com/acme/widget", "-sdk-path", filepath.Join(dir, "missing-sdk")}
			},
			wantCode:   1,
			wantStderr: "not a checkout",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			targetDir := filepath.Join(t.TempDir(), "out")
			var stdout, stderr bytes.Buffer
			code := run(tc.args(targetDir), &stdout, &stderr)
			if code != tc.wantCode {
				t.Fatalf("run() exit code = %d, want %d (stdout=%q stderr=%q)", code, tc.wantCode, stdout.String(), stderr.String())
			}
			if !strings.Contains(stderr.String(), tc.wantStderr) {
				t.Fatalf("stderr = %q, want substring %q", stderr.String(), tc.wantStderr)
			}
			if stdout.Len() != 0 {
				t.Fatalf("expected empty stdout on error/help, got %q", stdout.String())
			}
			if entries, err := os.ReadDir(targetDir); err == nil && len(entries) > 0 {
				t.Fatalf("expected nothing written to %s, found %d entries", targetDir, len(entries))
			}
		})
	}
}

func TestRunGeneratesExpectedFiles(t *testing.T) {
	sdk := localSDKDir(t)

	cases := []struct {
		name           string
		args           func(dir string) []string
		wantFiles      []string
		wantAbsent     []string
		wantStdoutSubs []string
		wantGoModSub   string
	}{
		{
			name: "default source connector without sdk-path",
			args: func(dir string) []string {
				return []string{
					"-dir", dir,
					"-name", "acme.widget-audit",
					"-module", "example.com/acme/widget-audit",
				}
			},
			wantFiles: []string{
				"go.mod",
				"widgetaudit.go",
				"widgetaudit_test.go",
				"README.md",
				"scripts/check-boundary.sh",
				".gitignore",
			},
			wantAbsent: []string{"cmd"},
			wantStdoutSubs: []string{
				"Generated source connector acme.widget-audit in ",
				"add the replace directive(s) for the SDK to go.mod",
			},
			wantGoModSub: "github.com/olivaresai/olivares/sdk v0.0.0",
		},
		{
			name: "output connector with plugin and sdk-path",
			args: func(dir string) []string {
				return []string{
					"-dir", dir,
					"-name", "acme.pager-bridge",
					"-module", "example.com/acme/pager-bridge",
					"-kind", "output",
					"-plugin",
					"-sdk-path", sdk,
				}
			},
			wantFiles: []string{
				"go.mod",
				"pagerbridge.go",
				"pagerbridge_test.go",
				"cmd/acme-pager-bridge/main.go",
				"README.md",
				"scripts/check-boundary.sh",
				".gitignore",
			},
			wantStdoutSubs: []string{
				"Generated output connector acme.pager-bridge in ",
				"Next: go test ./...  &&  ./scripts/check-boundary.sh  — then read README.md.",
			},
			wantGoModSub: "replace github.com/olivaresai/olivares/sdk => ",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			targetDir := filepath.Join(t.TempDir(), "repo")
			var stdout, stderr bytes.Buffer
			code := run(tc.args(targetDir), &stdout, &stderr)
			if code != 0 {
				t.Fatalf("run() exit code = %d, want 0 (stderr=%q)", code, stderr.String())
			}
			if stderr.Len() != 0 {
				t.Fatalf("expected empty stderr on success, got %q", stderr.String())
			}
			for _, sub := range tc.wantStdoutSubs {
				if !strings.Contains(stdout.String(), sub) {
					t.Errorf("stdout = %q, want substring %q", stdout.String(), sub)
				}
			}
			for _, rel := range tc.wantFiles {
				if _, err := os.Stat(filepath.Join(targetDir, rel)); err != nil {
					t.Errorf("expected generated file %s: %v", rel, err)
				}
			}
			for _, rel := range tc.wantAbsent {
				if _, err := os.Stat(filepath.Join(targetDir, rel)); !os.IsNotExist(err) {
					t.Errorf("expected %s to be absent, stat err=%v", rel, err)
				}
			}
			gomod, err := os.ReadFile(filepath.Join(targetDir, "go.mod"))
			if err != nil {
				t.Fatalf("reading generated go.mod: %v", err)
			}
			if !strings.Contains(string(gomod), tc.wantGoModSub) {
				t.Errorf("go.mod does not contain %q:\n%s", tc.wantGoModSub, gomod)
			}
		})
	}
}

func TestRunRefusesOverwriteNonEmptyDir(t *testing.T) {
	targetDir := t.TempDir()
	existing := filepath.Join(targetDir, "keep.txt")
	if err := os.WriteFile(existing, []byte("precious"), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{
		"-dir", targetDir,
		"-name", "acme.widget-audit",
		"-module", "example.com/acme/widget-audit",
	}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("run() exit code = %d, want 1 (stdout=%q stderr=%q)", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "not empty") {
		t.Fatalf("stderr = %q, want substring %q", stderr.String(), "not empty")
	}
	got, err := os.ReadFile(existing)
	if err != nil || string(got) != "precious" {
		t.Fatalf("existing file damaged after refusal: err=%v content=%q", err, got)
	}
}
