// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gitlayout

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLayoutLinkedCoverage(t *testing.T) {
	cases := []struct {
		name   string
		layout Layout
		want   bool
	}{
		{
			name:   "standalone_repo",
			layout: Layout{GitDir: "/repo/.git", CommonDir: "/repo/.git"},
			want:   false,
		},
		{
			name:   "linked_worktree",
			layout: Layout{GitDir: "/repo/.git/worktrees/wt1", CommonDir: "/repo/.git"},
			want:   true,
		},
		{
			name:   "zero_value",
			layout: Layout{},
			want:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.layout.Linked(); got != tc.want {
				t.Errorf("Layout(%+v).Linked() = %v, want %v", tc.layout, got, tc.want)
			}
		})
	}
}

func TestWithinPathContainmentCoverage(t *testing.T) {
	cases := []struct {
		name string
		path string
		dir  string
		want bool
	}{
		{name: "same_directory", path: "/a/b", dir: "/a/b", want: true},
		{name: "direct_child", path: "/a/b/c", dir: "/a/b", want: true},
		{name: "nested_descendant", path: "/a/b/c/d/e", dir: "/a/b", want: true},
		{name: "parent_directory", path: "/a", dir: "/a/b", want: false},
		{name: "sibling_directory", path: "/a/other", dir: "/a/b", want: false},
		{name: "prefix_trick_sibling", path: "/a/b-extra", dir: "/a/b", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := within(tc.path, tc.dir); got != tc.want {
				t.Errorf("within(%q, %q) = %v, want %v", tc.path, tc.dir, got, tc.want)
			}
		})
	}
}

func TestNamesItselfCoverage(t *testing.T) {
	cases := []struct {
		name    string
		content string
		create  bool
		want    bool
	}{
		{name: "missing_file", create: false, want: false},
		{name: "dot_only", create: true, content: ".", want: true},
		{name: "dot_lf", create: true, content: ".\n", want: true},
		{name: "dot_crlf", create: true, content: ".\r\n", want: true},
		{name: "dot_double_lf_within_limit", create: true, content: ".\n\n", want: true},
		{name: "dot_trailing_space", create: true, content: ". ", want: false},
		{name: "parent_dir", create: true, content: "..\n", want: false},
		{name: "oversized_content", create: true, content: ".\n\n\n\n", want: false},
		{name: "empty_file", create: true, content: "", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.create {
				if err := os.WriteFile(filepath.Join(dir, "commondir"), []byte(tc.content), 0o600); err != nil {
					t.Fatalf("write commondir: %v", err)
				}
			}
			if got := NamesItself(dir); got != tc.want {
				t.Errorf("NamesItself() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestReadPointerCoverage(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	targetDir := filepath.Join(base, "target")
	if err := os.Mkdir(targetDir, 0o700); err != nil {
		t.Fatalf("mkdir target: %v", err)
	}

	cases := []struct {
		name    string
		content string
		prefix  string
		want    string
	}{
		{
			name:    "absolute_with_prefix_and_lf",
			content: "gitdir: " + targetDir + "\n",
			prefix:  "gitdir: ",
			want:    targetDir,
		},
		{
			name:    "relative_without_prefix_crlf",
			content: "target\r\n",
			prefix:  "",
			want:    targetDir,
		},
		{
			name:    "missing_required_prefix",
			content: targetDir + "\n",
			prefix:  "gitdir: ",
			want:    "",
		},
		{
			name:    "empty_path_after_prefix",
			content: "gitdir: \n",
			prefix:  "gitdir: ",
			want:    "",
		},
		{
			name:    "embedded_newline_rejected",
			content: "gitdir: " + targetDir + "\nextra",
			prefix:  "gitdir: ",
			want:    "",
		},
		{
			name:    "embedded_null_rejected",
			content: "gitdir: " + targetDir + "\x00",
			prefix:  "gitdir: ",
			want:    "",
		},
		{
			name:    "nonexistent_target_rejected",
			content: "gitdir: " + filepath.Join(base, "does-not-exist") + "\n",
			prefix:  "gitdir: ",
			want:    "",
		},
		{
			name:    "oversized_pointer_rejected",
			content: "gitdir: " + strings.Repeat("a", 9000),
			prefix:  "gitdir: ",
			want:    "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ptrFile := filepath.Join(base, tc.name+".ptr")
			if err := os.WriteFile(ptrFile, []byte(tc.content), 0o600); err != nil {
				t.Fatalf("write pointer: %v", err)
			}
			if got := readPointer(ptrFile, tc.prefix); got != tc.want {
				t.Errorf("readPointer() = %q, want %q", got, tc.want)
			}
		})
	}

	if got := readPointer(filepath.Join(base, "missing.ptr"), "gitdir: "); got != "" {
		t.Errorf("readPointer(missing) = %q, want empty", got)
	}
}

func TestReadAndReadRealEdgeCases(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}

	t.Run("nonexistent_folder_returns_false", func(t *testing.T) {
		if _, ok := Read(filepath.Join(base, "absent")); ok {
			t.Error("Read(absent) = true, want false")
		}
	})

	t.Run("folder_without_dotgit_returns_false", func(t *testing.T) {
		empty := filepath.Join(base, "empty")
		if err := os.Mkdir(empty, 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if _, ok := ReadReal(empty); ok {
			t.Error("ReadReal(without .git) = true, want false")
		}
	})

	t.Run("standalone_repo_with_self_commondir", func(t *testing.T) {
		repo := filepath.Join(base, "self-common")
		dotgit := filepath.Join(repo, ".git")
		if err := os.MkdirAll(dotgit, 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dotgit, "commondir"), []byte(".\n"), 0o600); err != nil {
			t.Fatalf("write commondir: %v", err)
		}
		got, ok := Read(repo)
		if !ok || got.GitDir != dotgit || got.CommonDir != dotgit || got.Linked() {
			t.Errorf("Read(self-common) = (%+v, %v), want standalone layout", got, ok)
		}
	})

	t.Run("standalone_repo_with_redirected_commondir_rejected", func(t *testing.T) {
		repo := filepath.Join(base, "redirect-common")
		dotgit := filepath.Join(repo, ".git")
		if err := os.MkdirAll(dotgit, 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dotgit, "commondir"), []byte("../other\n"), 0o600); err != nil {
			t.Fatalf("write commondir: %v", err)
		}
		if _, ok := Read(repo); ok {
			t.Error("Read(redirected commondir) = true, want false")
		}
	})
}
