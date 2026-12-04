// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// A sealed tree's files are bound read-only one by one and its directories are not: what Landlock
// ABI 3 adds. Every regular file beneath it, inside a mount in it too, cannot be written or
// truncated, while a new name can still be made in its directories: there it is Landlock that
// refuses, with EACCES, as it does on every ABI (OpenCode writes HOME/.opencode/.gitignore at start,
// goes on when Landlock refuses it, and exits on EROFS, as it did on Debian 12). A link is not
// followed. A tree with more files than ReadOnlyFilesLimit is bound whole. Each case runs in a user
// and mount namespace of its own.
func TestASealedTreesFilesAreBoundReadOnlyAndItsDirectoriesAreNot(t *testing.T) {
	RequireConfined(t, MountsUnavailable())
	for _, mode := range []string{"files", "over-limit"} {
		t.Run(mode, func(t *testing.T) {
			root, outside := t.TempDir(), t.TempDir()
			cmd := exec.Command(os.Args[0], "-test.run=^TestTreeFilesBindChild$", "-test.v", "-test.count=1")
			cmd.Env = append(os.Environ(), "OLV_TREE_CASE="+mode, "OLV_TREE_ROOT="+root, "OLV_TREE_OUTSIDE="+outside)
			enterMountNamespace(cmd)
			out, err := cmd.CombinedOutput()
			if err != nil || !strings.Contains(string(out), "--- PASS: TestTreeFilesBindChild") {
				t.Fatalf("%s: %v\n%s", mode, err, out)
			}
		})
	}
}

// TestTreeFilesBindChild is one case of the test above, in the child's own namespaces.
func TestTreeFilesBindChild(t *testing.T) {
	mode := os.Getenv("OLV_TREE_CASE")
	if mode == "" {
		return
	}
	root, outside := os.Getenv("OLV_TREE_ROOT"), os.Getenv("OLV_TREE_OUTSIDE")
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		t.Fatal(err)
	}
	inner := filepath.Join(root, "agents", "inner")
	if err := os.MkdirAll(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mount("tmpfs", inner, "tmpfs", 0, "size=1m,mode=0755"); err != nil {
		t.Fatalf("mount a tmpfs inside the tree: %v", err)
	}
	files := map[string]string{
		filepath.Join(root, "SKILL.md"):            "skill",
		filepath.Join(root, "agents", "review.md"): "agent",
		filepath.Join(inner, "nested.md"):          "nested",
		filepath.Join(outside, "target"):           "target",
	}
	for path, text := range files {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(outside, "target"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if mode == "over-limit" {
		many := filepath.Join(root, "many")
		if err := os.Mkdir(many, 0o755); err != nil {
			t.Fatal(err)
		}
		for i := 0; i <= ReadOnlyFilesLimit; i++ {
			if err := os.WriteFile(filepath.Join(many, strconv.Itoa(i)), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := bindTreeFiles(root); err != nil {
		t.Fatalf("bind the tree's files: %v", err)
	}
	if !SealedKept(root) {
		t.Fatal("the tree's files are bound and it does not read as kept")
	}
	for path, want := range files {
		if path == filepath.Join(outside, "target") {
			continue
		}
		if _, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0); !errors.Is(err, unix.EROFS) {
			t.Fatalf("truncating %s: %v, want EROFS", path, err)
		}
		if err := unix.Truncate(path, 0); !errors.Is(err, unix.EROFS) {
			t.Fatalf("truncate(2) of %s: %v, want EROFS", path, err)
		}
		if raw, _ := os.ReadFile(path); string(raw) != want {
			t.Fatalf("%s was changed", path)
		}
	}
	made := filepath.Join(root, ".gitignore")
	err := os.WriteFile(made, []byte("*\n"), 0o644)
	switch mode {
	case "files":
		if err != nil {
			t.Fatalf("a new name in the tree: %v; only Landlock may refuse it, never the bind (EROFS)", err)
		}
		if f, err := os.OpenFile(filepath.Join(outside, "target"), os.O_WRONLY, 0); err != nil {
			t.Fatalf("the link's target outside the tree was bound: %v", err)
		} else {
			_ = f.Close()
		}
	case "over-limit":
		if !errors.Is(err, unix.EROFS) || !ReadOnlyMounted(root) {
			t.Fatalf("a tree over the limit is not bound whole: %v", err)
		}
	}
}
