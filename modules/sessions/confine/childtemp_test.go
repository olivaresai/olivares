// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The engine sweeps what a previous run left in the child temporary root (a child killed with the engine), and makes
// each child's directory private there.
func TestChildTempDirIsPrivateAndTheSweepEmptiesTheRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "tool-tmp")
	UseChildTempRoot(root)
	t.Cleanup(func() { UseChildTempRoot("") })
	left := filepath.Join(root, "s-1234")
	if err := os.MkdirAll(filepath.Join(left, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(left, "nested", "file"), []byte("leftover"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SweepChildTemp(); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatalf("after the sweep the root holds %v (%v)", entries, err)
	}
	dir, err := ChildTempDir()
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dir)
	if err != nil || filepath.Dir(dir) != root || info.Mode().Perm() != 0o700 {
		t.Fatalf("child dir %s (%v, %v), want a 0700 directory under %s", dir, info, err, root)
	}
}

// The root is the process's: an engine that ends puts back the root it replaced, so a child the process starts after it
// (another engine's, a probe's) never makes its directory in a data directory that may be going away, and a release
// after a later engine set its own root leaves that one in place.
func TestTheReleaseOfAChildTempRootPutsBackTheOneItReplaced(t *testing.T) {
	t.Cleanup(func() { UseChildTempRoot("") })
	first, second := filepath.Join(t.TempDir(), "tool-tmp"), filepath.Join(t.TempDir(), "tool-tmp")
	UseChildTempRoot("")
	releaseFirst := UseChildTempRoot(first)
	releaseSecond := UseChildTempRoot(second)
	releaseSecond()
	if got := childRoot(); got != first {
		t.Fatalf("after the second root's release the root is %q, want the first one back (%q)", got, first)
	}
	releaseFirst()
	if got := childRoot(); got != "" {
		t.Fatalf("after both releases the root is %q, want none", got)
	}
	releaseFirst = UseChildTempRoot(first)
	UseChildTempRoot(second)
	releaseFirst()
	releaseFirst()
	if got := childRoot(); got != second {
		t.Fatalf("a release after a later root was set changed the root to %q, want the later one (%q)", got, second)
	}
}

// On a fresh install the root does not exist yet: the sweep has nothing to do, and the first child's directory creates
// the root itself, private to the engine.
func TestChildTempDirCreatesAMissingRootPrivate(t *testing.T) {
	root := filepath.Join(t.TempDir(), "data", "tool-tmp")
	UseChildTempRoot(root)
	t.Cleanup(func() { UseChildTempRoot("") })
	if err := SweepChildTemp(); err != nil {
		t.Fatalf("sweep of a missing root = %v, want nil", err)
	}
	dir, err := ChildTempDir()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(dir) != root || !strings.HasPrefix(filepath.Base(dir), "s-") {
		t.Fatalf("child dir %s, want an s-* directory under %s", dir, root)
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("root %s (%v, %v), want a 0700 directory", root, info, err)
	}
}

// The sweep removes only what ChildTempDir makes there, direct s-<decimal> folders; anything else under the root (a
// folder someone put there, a link) is left in place.
func TestTheSweepRemovesOnlyTheChildTempDirsItMade(t *testing.T) {
	root := filepath.Join(t.TempDir(), "tool-tmp")
	UseChildTempRoot(root)
	t.Cleanup(func() { UseChildTempRoot("") })
	outside := t.TempDir()
	for _, d := range []string{"s-1234", "keep-me", "s-abc"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(root, "s-999")); err != nil {
		t.Fatal(err)
	}
	_ = SweepChildTemp()
	if _, err := os.Lstat(filepath.Join(root, "s-1234")); !os.IsNotExist(err) {
		t.Errorf("the child temporary directory s-1234 survives the sweep: %v", err)
	}
	for _, kept := range []string{"keep-me", "s-abc", "s-999"} {
		if _, err := os.Lstat(filepath.Join(root, kept)); err != nil {
			t.Errorf("the sweep removed %s, which ChildTempDir never makes: %v", kept, err)
		}
	}
}

// The sweep removes a person's temporary directory under either name it has had, p-<decimal> and an
// engine's of 2026-11-16, p-<32 hex digits>-<decimal>, and keeps every other p- folder.
func TestTheSweepRemovesThePersonTempDirsOfBothNames(t *testing.T) {
	root := filepath.Join(t.TempDir(), "tool-tmp")
	UseChildTempRoot(root)
	t.Cleanup(func() { UseChildTempRoot("") })
	legacy := "p-" + strings.Repeat("ab", 16) + "-77"
	for _, d := range []string{"p-1234", legacy, "p-x", "p-ABABABABABABABABABABABABABABABAB-1", "p-abab-1"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	_ = SweepChildTemp()
	for _, gone := range []string{"p-1234", legacy} {
		if _, err := os.Lstat(filepath.Join(root, gone)); !os.IsNotExist(err) {
			t.Errorf("the person temporary directory %s survives the sweep: %v", gone, err)
		}
	}
	for _, kept := range []string{"p-x", "p-ABABABABABABABABABABABABABABABAB-1", "p-abab-1"} {
		if _, err := os.Lstat(filepath.Join(root, kept)); err != nil {
			t.Errorf("the sweep removed %s, which PersonTempDir never makes: %v", kept, err)
		}
	}
}

// An engine resumes sessions while it starts, so its sweep removes what dead engines left and none of
// the folders its own children use.
func TestTheSweepLeavesTheFoldersThisEngineMade(t *testing.T) {
	root := filepath.Join(t.TempDir(), "tool-tmp")
	UseChildTempRoot(root)
	t.Cleanup(func() { UseChildTempRoot("") })
	mine, err := ChildTempDir()
	if err != nil {
		t.Fatal(err)
	}
	person, release, err := PersonTempDir("somebody")
	if err != nil {
		t.Fatal(err)
	}
	theirs := filepath.Join(root, "s-1234567")
	if err := os.Mkdir(theirs, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := SweepChildTemp(); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{mine, person} {
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("the sweep removed a folder of this engine: %v", err)
		}
	}
	if _, err := os.Stat(theirs); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the sweep left the dead engine's folder: %v", err)
	}

	RemoveChildTemp(mine)
	release()
	if err := os.Mkdir(mine, 0o700); err != nil { // the same name again, now a dead engine's
		t.Fatal(err)
	}
	if err := SweepChildTemp(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mine); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a folder this engine had removed was still taken for its own: %v", err)
	}
}

// What a person's package managers downloaded is there for the person's next session, after a restart
// of the engine too, and goes once nobody used it for personCacheKept, also what Go left read-only.
func TestAPersonsCacheDirOutlivesTheSweepUntilNobodyUsesIt(t *testing.T) {
	root := filepath.Join(t.TempDir(), "tool-tmp")
	UseChildTempRoot(root)
	t.Cleanup(func() { UseChildTempRoot("") })
	dir, err := PersonCacheDir("somebody")
	if err != nil {
		t.Fatal(err)
	}
	other, err := PersonCacheDir("somebody else")
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dir)
	if err != nil || filepath.Dir(dir) != root || dir == other || info.Mode().Perm() != 0o700 {
		t.Fatalf("cache directories %s and %s (%v, %v), want two 0700 directories under %s", dir, other, info, err, root)
	}
	module := filepath.Join(dir, "go", "pkg", "mod", "example.com")
	if err := os.MkdirAll(module, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(module, "go.mod"), nil, 0o400); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(module, 0o500); err != nil { // #nosec G302 -- the mode of a folder of Go's module cache
		t.Fatal(err)
	}
	long := time.Now().Add(-personCacheKept - time.Hour)
	age := func(dir string) {
		t.Helper()
		if err := os.Chtimes(dir, long, long); err != nil {
			t.Fatal(err)
		}
	}
	age(dir)
	age(other)
	if again, err := PersonCacheDir("somebody"); err != nil || again != dir {
		t.Fatalf("the person's cache directory the second time: %s (%v), want %s", again, err, dir)
	}
	if err := SweepChildTemp(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(module, "go.mod")); err != nil {
		t.Fatalf("the sweep removed a cache its person has just used: %v", err)
	}
	if _, err := os.Stat(other); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the sweep left a cache nobody used for %s: %v", personCacheKept, err)
	}
	age(dir)
	if err := SweepChildTemp(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the sweep left a cache with a read-only folder: %v", err)
	}
	if _, err := PersonCacheDir(""); err == nil {
		t.Fatal("a cache directory was made for nobody")
	}
}

// When no explicit child temporary root is configured (a test or bare library use),
// ChildTempDir and PersonTempDir create a dedicated 0700 subdirectory of os.TempDir()
// rather than placing s-*/p-* directly in os.TempDir(). That keeps privateTemp's tmpfs
// cover on filepath.Dir(TMPDIR) from hiding sibling fixtures in os.TempDir(), while still
// grouping all confined children's temp directories under one covered root and keeping
// HoldChildTemp returning ErrNoChildTempRoot.
func TestChildTempDirUsesDedicatedSubdirWhenRootUnset(t *testing.T) {
	UseChildTempRoot("")
	customBase := t.TempDir()
	t.Setenv("TMPDIR", customBase)

	dir1, err := ChildTempDir()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { RemoveChildTemp(dir1) })
	dir2, err := ChildTempDir()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { RemoveChildTemp(dir2) })

	parent1 := filepath.Dir(dir1)
	parent2 := filepath.Dir(dir2)
	if parent1 == customBase {
		t.Fatalf("ChildTempDir placed %s directly in os.TempDir() %s; want a dedicated subdirectory", dir1, customBase)
	}
	if filepath.Dir(parent1) != customBase {
		t.Fatalf("dedicated child temp parent %s is not directly under os.TempDir() %s", parent1, customBase)
	}
	if parent1 != parent2 {
		t.Fatalf("two ChildTempDir calls used different parents %s and %s; want one shared covered root", parent1, parent2)
	}
	info, err := os.Stat(parent1)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("dedicated parent %s (%v, %v), want 0700 directory", parent1, info, err)
	}

	pdir, release, err := PersonTempDir("person-unset-root-test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	if filepath.Dir(pdir) != parent1 {
		t.Fatalf("PersonTempDir parent = %s, want %s", filepath.Dir(pdir), parent1)
	}
	if err := HoldChildTemp(); err != ErrNoChildTempRoot {
		t.Fatalf("HoldChildTemp() with unset root = %v, want ErrNoChildTempRoot", err)
	}

	release()
	RemoveChildTemp(dir2)
	if _, err := os.Stat(parent1); err != nil {
		t.Fatalf("dedicated parent %s was removed while %s still lived in it: %v", parent1, dir1, err)
	}
	RemoveChildTemp(dir1)
	if entries, err := os.ReadDir(customBase); err != nil || len(entries) != 0 {
		t.Fatalf("after removing last child temp dir, %s holds %d entries (%v, err=%v); want 0", customBase, len(entries), entries, err)
	}
}
