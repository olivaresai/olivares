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
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// A read-only bind keeps what is mounted inside the bound path and makes it read-only too: a
// bind of the top mount alone would hide that content, and a recursive bind made read-only at
// its top only would leave it writable. Without mount_setattr, a path with a mount inside it is
// refused, and one without is still made read-only. Each case runs in a user and mount namespace
// of its own, where the test mounts a tmpfs inside the path, as a person's folder may hold one.
func TestAReadOnlyBindKeepsAndSealsWhatIsMountedInsideIt(t *testing.T) {
	RequireConfined(t, MountsUnavailable())
	for _, mode := range []string{"setattr", "no-setattr", "top-only"} {
		t.Run(mode, func(t *testing.T) {
			dir, plain := t.TempDir(), t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "inner"), 0o755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestNestedReadOnlyBindChild$", "-test.v", "-test.count=1")
			cmd.Env = append(os.Environ(), "OLV_NESTED_CASE="+mode, "OLV_NESTED_DIR="+dir, "OLV_NESTED_PLAIN="+plain)
			enterMountNamespace(cmd)
			out, err := cmd.CombinedOutput()
			if err != nil || !strings.Contains(string(out), "--- PASS: TestNestedReadOnlyBindChild") {
				t.Fatalf("%s: %v\n%s", mode, err, out)
			}
		})
	}
}

// TestNestedReadOnlyBindChild is one case of the test above, in the child's own namespaces.
func TestNestedReadOnlyBindChild(t *testing.T) {
	mode := os.Getenv("OLV_NESTED_CASE")
	if mode == "" {
		return
	}
	dir, plain := os.Getenv("OLV_NESTED_DIR"), os.Getenv("OLV_NESTED_PLAIN")
	inner := filepath.Join(dir, "inner")
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mount("tmpfs", inner, "tmpfs", 0, "size=1m,mode=0755"); err != nil {
		t.Fatalf("mount a tmpfs inside the path: %v", err)
	}
	nestedFile, topFile := filepath.Join(inner, "file"), filepath.Join(dir, "top")
	for path, text := range map[string]string{nestedFile: "nested", topFile: "top", filepath.Join(plain, "file"): "plain"} {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	readOnly := func(path, want string) {
		t.Helper()
		if raw, err := os.ReadFile(path); err != nil || string(raw) != want {
			t.Fatalf("%s reads %q (%v), want %q: hidden or changed", path, raw, err, want)
		}
		if _, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0); !errors.Is(err, unix.EROFS) {
			t.Fatalf("truncating %s: %v, want EROFS", path, err)
		}
		if raw, _ := os.ReadFile(path); string(raw) != want {
			t.Fatalf("%s was truncated", path)
		}
	}
	switch mode {
	case "setattr":
		if err := bindOnto(dir, true); err != nil {
			t.Fatalf("a read-only bind of a path with a mount inside it: %v", err)
		}
		if !ReadOnlyMounted(dir) {
			t.Fatal("the bound path or the mount inside it reads as writable")
		}
		readOnly(topFile, "top")
		readOnly(nestedFile, "nested")
	case "no-setattr":
		mountSetattr = func(int, string, uint, *unix.MountAttr) error { return unix.ENOSYS }
		err := bindOnto(dir, true)
		if err == nil || !strings.Contains(err.Error(), "mount_setattr") || !strings.Contains(err.Error(), inner) {
			t.Fatalf("without mount_setattr a path with a mount inside it was bound: %v", err)
		}
		if err := bindOnto(plain, true); err != nil {
			t.Fatalf("without mount_setattr a path with no mount inside it was refused: %v", err)
		}
		readOnly(filepath.Join(plain, "file"), "plain")
	case "top-only":
		// The tree carried along but only its top made read-only: the check must see the mount
		// inside it as writable.
		if err := unix.Mount(dir, dir, "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
			t.Fatal(err)
		}
		var fs unix.Statfs_t
		if err := unix.Statfs(dir, &fs); err != nil {
			t.Fatal(err)
		}
		if err := unix.Mount("", dir, "", unix.MS_BIND|unix.MS_REMOUNT|unix.MS_RDONLY|lockedFlags(uint64(fs.Flags)), ""); err != nil {
			t.Fatal(err)
		}
		if !readOnlyMount(dir) || ReadOnlyMounted(dir) {
			t.Fatalf("top read-only %v, whole tree read-only %v: want true, false", readOnlyMount(dir), ReadOnlyMounted(dir))
		}
	}
}

// A mount point the kernel lists with an escaped space or backslash is matched by its real path.
func TestAMountPathIsReadWithTheKernelsEscapesUndone(t *testing.T) {
	for in, want := range map[string]string{`/srv/a\040b`: "/srv/a b", `/srv/c\134d`: `/srv/c\d`, "/srv/plain": "/srv/plain", `/srv/end\04`: `/srv/end\04`} {
		if got := unescapeMountPath(in); got != want {
			t.Errorf("unescapeMountPath(%q) = %q, want %q", in, got, want)
		}
	}
}
