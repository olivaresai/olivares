// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package fscontent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/connectors/internal/content"
	"github.com/olivaresai/olivares/sdk"
)

func TestParseConfigCoverage(t *testing.T) {
	cases := []struct {
		name     string
		settings map[string]string
		wantErr  string
		check    func(t *testing.T, sc sourceConfig)
	}{
		{
			name:     "defaults",
			settings: map[string]string{fRoot: "/data/docs"},
			check: func(t *testing.T, sc sourceConfig) {
				if sc.mode != modeLive {
					t.Fatalf("mode = %q, want %q", sc.mode, modeLive)
				}
				if sc.maxFileBytes != defaultMaxFileBytes {
					t.Fatalf("maxFileBytes = %d, want %d", sc.maxFileBytes, defaultMaxFileBytes)
				}
				if sc.maxFiles != defaultMaxFiles {
					t.Fatalf("maxFiles = %d, want %d", sc.maxFiles, defaultMaxFiles)
				}
				if sc.maxTotalBytes != defaultMaxTotalBytes {
					t.Fatalf("maxTotalBytes = %d, want %d", sc.maxTotalBytes, defaultMaxTotalBytes)
				}
				if !sc.textOnly || !sc.mapPOSIXACL {
					t.Fatalf("expected textOnly and mapPOSIXACL true by default")
				}
				if sc.container() != "file:/data/docs" {
					t.Fatalf("container() = %q", sc.container())
				}
			},
		},
		{
			name: "export mode, ceilings clamped, explicit spaceRef",
			settings: map[string]string{
				fMode:          "EXPORT",
				fRoot:          "/mnt/export",
				fSpaceRef:      "share:corp-docs",
				fMaxFileBytes:  "999999999",
				fMaxFiles:      "99999999",
				fMaxTotalBytes: "4096",
				fTextOnly:      "false",
				fMapPOSIXACL:   "invalid-bool-falls-back",
				fInclude:       "*.md, docs/*",
				fExclude:       "*.tmp",
			},
			check: func(t *testing.T, sc sourceConfig) {
				if sc.mode != modeExport {
					t.Fatalf("mode = %q, want %q", sc.mode, modeExport)
				}
				if sc.maxFileBytes != content.MaxBodyBytes {
					t.Fatalf("maxFileBytes = %d, want clamped %d", sc.maxFileBytes, content.MaxBodyBytes)
				}
				if sc.maxFiles != maxFilesCeiling {
					t.Fatalf("maxFiles = %d, want clamped %d", sc.maxFiles, maxFilesCeiling)
				}
				if sc.maxTotalBytes != 4096 {
					t.Fatalf("maxTotalBytes = %d, want 4096", sc.maxTotalBytes)
				}
				if sc.textOnly {
					t.Fatal("expected textOnly = false")
				}
				if !sc.mapPOSIXACL {
					t.Fatal("invalid bool should fall back to default true")
				}
				if sc.container() != "share:corp-docs" {
					t.Fatalf("container() = %q, want share:corp-docs", sc.container())
				}
			},
		},
		{
			name:     "invalid max_file_bytes",
			settings: map[string]string{fMaxFileBytes: "abc"},
			wantErr:  "invalid integer",
		},
		{
			name:     "non-positive max_file_bytes",
			settings: map[string]string{fMaxFileBytes: "0"},
			wantErr:  "must be positive",
		},
		{
			name:     "non-positive max_files",
			settings: map[string]string{fMaxFiles: "-1"},
			wantErr:  "must be positive",
		},
		{
			name:     "invalid max_total_bytes",
			settings: map[string]string{fMaxTotalBytes: "not-int"},
			wantErr:  "invalid integer",
		},
		{
			name:     "non-positive max_total_bytes",
			settings: map[string]string{fMaxTotalBytes: "0"},
			wantErr:  "must be positive",
		},
		{
			name:     "malformed include glob",
			settings: map[string]string{fInclude: "["},
			wantErr:  "invalid glob",
		},
		{
			name:     "malformed exclude glob",
			settings: map[string]string{fExclude: "["},
			wantErr:  "invalid glob",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sc, err := parseConfig(sdk.Config{Settings: tc.settings})
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("parseConfig() err = %v, want substring %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseConfig() unexpected error: %v", err)
			}
			if tc.check != nil {
				tc.check(t, sc)
			}
		})
	}
}

func TestWalkHelpersAndContentTypesCoverage(t *testing.T) {
	t.Run("walkStats.complete", func(t *testing.T) {
		cases := []struct {
			name string
			s    walkStats
			want bool
		}{
			{"clean", walkStats{}, true},
			{"budget hit", walkStats{budgetHit: true}, false},
			{"read errors", walkStats{readErrors: 1}, false},
		}
		for _, tc := range cases {
			if got := tc.s.complete(); got != tc.want {
				t.Fatalf("%s: complete() = %v, want %v", tc.name, got, tc.want)
			}
		}
	})

	t.Run("joinRel", func(t *testing.T) {
		cases := []struct {
			dir, name, want string
		}{
			{".", "a.md", "a.md"},
			{"", "a.md", "a.md"},
			{"docs", "a.md", "docs/a.md"},
			{"a/b", "c.txt", "a/b/c.txt"},
		}
		for _, tc := range cases {
			if got := joinRel(tc.dir, tc.name); got != tc.want {
				t.Fatalf("joinRel(%q, %q) = %q, want %q", tc.dir, tc.name, got, tc.want)
			}
		}
	})

	t.Run("included", func(t *testing.T) {
		sc := sourceConfig{
			include: []string{"*.md", "notes/*"},
			exclude: []string{"secret.md"},
		}
		cases := []struct {
			rel  string
			want bool
		}{
			{"README.md", true},
			{"notes/todo.txt", true},
			{"secret.md", false},
			{"docs/secret.md", false},
			{"image.png", false},
		}
		for _, tc := range cases {
			if got := sc.included(tc.rel); got != tc.want {
				t.Fatalf("included(%q) = %v, want %v", tc.rel, got, tc.want)
			}
		}
	})

	t.Run("isTextPath and isRichDocPath", func(t *testing.T) {
		if !isTextPath("README.MD") || !isTextPath("data.jsonl") || isTextPath("photo.png") || isTextPath("legacy.rtf") {
			t.Fatal("isTextPath classification mismatch")
		}
		if !isRichDocPath("report.DOCX") || !isRichDocPath("deck.pptx") || !isRichDocPath("sheet.xlsx") || isRichDocPath("doc.pdf") {
			t.Fatal("isRichDocPath classification mismatch")
		}
	})

	t.Run("contentTypeFor", func(t *testing.T) {
		cases := []struct {
			name string
			want string
		}{
			{"a.md", "text/markdown"},
			{"a.html", "text/html"},
			{"a.json", "application/json"},
			{"a.csv", "text/csv"},
			{"a.xml", "text/xml"},
			{"a.yaml", "application/yaml"},
			{"a.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
			{"a.pptx", "application/vnd.openxmlformats-officedocument.presentationml.presentation"},
			{"a.xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"},
			{"a.txt", "text/plain"},
		}
		for _, tc := range cases {
			if got := contentTypeFor(tc.name); got != tc.want {
				t.Fatalf("contentTypeFor(%q) = %q, want %q", tc.name, got, tc.want)
			}
		}
	})
}

func TestReadBodyAndSmallHelpersCoverage(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "body.txt")
	if err := os.WriteFile(p, []byte("abcdef"), 0o644); err != nil {
		t.Fatal(err)
	}

	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	raw, trunc, err := readBody(f, 6)
	_ = f.Close()
	if err != nil || trunc || string(raw) != "abcdef" {
		t.Fatalf("readBody(6) = (%q, %v, %v)", raw, trunc, err)
	}

	f2, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	raw2, trunc2, err := readBody(f2, 4)
	_ = f2.Close()
	if err != nil || !trunc2 || string(raw2) != "abcd" {
		t.Fatalf("readBody(4) = (%q, %v, %v)", raw2, trunc2, err)
	}

	if got := splitList(" a , , b "); len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("splitList() = %v", got)
	}
	if got := splitList(""); got != nil {
		t.Fatalf("splitList(empty) = %v, want nil", got)
	}
	if orDefault("", "def") != "def" || orDefault("val", "def") != "val" {
		t.Fatal("orDefault mismatch")
	}
	if normalizeMode("live") != modeLive || normalizeMode(" export ") != modeExport {
		t.Fatal("normalizeMode mismatch")
	}
}
