// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/runtime/documents"
)

func TestNewFilesCmdMetadataCoverage(t *testing.T) {
	root := newFilesCmd()
	if root.Use != "files" {
		t.Fatalf("Use = %q, want %q", root.Use, "files")
	}
	if root.Annotations["changes_data"] != "write" {
		t.Fatalf("changes_data = %q, want %q", root.Annotations["changes_data"], "write")
	}
	sub, _, err := root.Find([]string{"convert"})
	if err != nil || sub == nil || sub.Name() != "convert" {
		t.Fatalf("convert subcommand not found: sub=%v err=%v", sub, err)
	}
	for _, flag := range []string{"json", "ocr-endpoint", "ocr-model"} {
		if sub.Flags().Lookup(flag) == nil {
			t.Errorf("convert subcommand missing flag --%s", flag)
		}
	}
}

func TestNewFilesConvertCmdCoverage(t *testing.T) {
	cases := []struct {
		name     string
		fileName string
		content  string
		asJSON   bool
	}{
		{
			name:     "csv_plain_output",
			fileName: "report.csv",
			content:  "name,count\nalpha,1\nbeta,2\n",
			asJSON:   false,
		},
		{
			name:     "json_with_json_flag",
			fileName: "payload.json",
			content:  `{"status":"ok","items":[1,2]}`,
			asJSON:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			src := filepath.Join(dir, tc.fileName)
			if err := os.WriteFile(src, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}

			cmd := newFilesCmd()
			var stdout, stderr bytes.Buffer
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			args := []string{"convert", src}
			if tc.asJSON {
				args = append(args, "--json")
			}
			cmd.SetArgs(args)

			err := cmd.Execute()
			if _, statErr := os.Stat(documents.Python); statErr != nil {
				if err == nil || !strings.Contains(err.Error(), "MarkItDown is unavailable") {
					t.Fatalf("without MarkItDown, Execute() err = %v, want MarkItDown unavailable error", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Execute() failed: %v (stderr=%q)", err, stderr.String())
			}

			wantOutPath := src + ".md"
			if tc.asJSON {
				var got map[string]string
				if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
					t.Fatalf("invalid JSON output %q: %v", stdout.String(), err)
				}
				if got["path"] != wantOutPath {
					t.Fatalf("json path = %q, want %q", got["path"], wantOutPath)
				}
			} else {
				if got := strings.TrimSpace(stdout.String()); got != wantOutPath {
					t.Fatalf("stdout = %q, want %q", got, wantOutPath)
				}
			}

			if _, err := os.Stat(wantOutPath); err != nil {
				t.Fatalf("expected converted markdown at %q: %v", wantOutPath, err)
			}
			orig, err := os.ReadFile(src)
			if err != nil {
				t.Fatal(err)
			}
			if string(orig) != tc.content {
				t.Fatalf("original file modified: got %q, want %q", string(orig), tc.content)
			}
		})
	}
}

func TestNewFilesConvertCmdErrorsCoverage(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "already.csv")
	if err := os.WriteFile(existing, []byte("a,b\n1,2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(existing+".md", []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		args []string
	}{
		{name: "no_args", args: []string{"convert"}},
		{name: "too_many_args", args: []string{"convert", "a.csv", "b.csv"}},
		{name: "missing_file", args: []string{"convert", filepath.Join(dir, "missing.csv")}},
		{name: "refuses_overwrite_existing_md", args: []string{"convert", existing}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := newFilesCmd()
			cmd.SetOut(&bytes.Buffer{})
			cmd.SetErr(&bytes.Buffer{})
			cmd.SetArgs(tc.args)

			if err := cmd.Execute(); err == nil {
				t.Fatalf("expected error for args %v, got nil", tc.args)
			}
		})
	}
}
