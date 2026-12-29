// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var copyDay = time.Date(2026, 1, 2, 23, 0, 0, 0, time.UTC)

func holdFolder(t *testing.T, dir string) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}

func wantFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("%s = %q, %v; want %q", path, got, err, want)
	}
}

// A file deleted since the backup comes back in restored-<day>/, and nothing the folder holds
// now changes.
func TestRestoreFolderCopyLeavesTheFolderAsItIs(t *testing.T) {
	c := seamCipher(t)
	dir := t.TempDir()
	seamWrite(t, filepath.Join(dir, "notes.txt"), "yesterday", 0o640)
	seamWrite(t, filepath.Join(dir, "sub", "deleted.txt"), "bring me back", 0o600)
	if err := os.Symlink("notes.txt", filepath.Join(dir, "latest")); err != nil {
		t.Fatal(err)
	}
	tree, work := packTestFolder(t, c, "docs", dir)
	seamWrite(t, filepath.Join(dir, "notes.txt"), "today", 0o640)
	if err := os.RemoveAll(filepath.Join(dir, "sub")); err != nil {
		t.Fatal(err)
	}

	folder := holdFolder(t, dir)
	dest, err := PlanFolderCopy(folder, "", "", copyDay)
	if err != nil || dest != "restored-20260102" {
		t.Fatalf("PlanFolderCopy = %q, %v", dest, err)
	}
	rep, err := RestoreFolderCopy(c, work, tree, folder, dest, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Dest != dest || rep.Files != 2 || rep.LinksLeftOut != 1 || len(rep.Links) != 1 || rep.Links[0] != (FolderCopyLink{Path: "latest", Target: "notes.txt"}) {
		t.Fatalf("report = %+v", rep)
	}
	wantFile(t, filepath.Join(dir, "notes.txt"), "today")
	wantFile(t, filepath.Join(dir, dest, "notes.txt"), "yesterday")
	wantFile(t, filepath.Join(dir, dest, "sub", "deleted.txt"), "bring me back")
	if _, err := os.Lstat(filepath.Join(dir, "sub")); !os.IsNotExist(err) {
		t.Fatalf("the copy wrote outside its subfolder: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, dest, "latest")); !os.IsNotExist(err) {
		t.Fatalf("the copy made a link: %v", err)
	}
	if info, err := os.Stat(filepath.Join(dir, dest, "notes.txt")); err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("mode = %v, %v; want 0640", info, err)
	}
	assertNoStagingLeftovers(t, dir)

	// The same day again takes the next name; the first copy stays.
	next, err := PlanFolderCopy(folder, "", "", copyDay)
	if err != nil || next != "restored-20260102-2" {
		t.Fatalf("second PlanFolderCopy = %q, %v", next, err)
	}
	if _, err := RestoreFolderCopy(c, work, tree, folder, dest, nil); !errors.Is(err, ErrFolderCopyExists) {
		t.Fatalf("a copy over an existing one: %v; want ErrFolderCopyExists", err)
	}
	wantFile(t, filepath.Join(dir, dest, "sub", "deleted.txt"), "bring me back")
	assertNoStagingLeftovers(t, dir)
}

func TestPlanFolderCopyRefusesWhatIsNotANewSubfolder(t *testing.T) {
	outside := t.TempDir()
	dir := t.TempDir()
	seamWrite(t, filepath.Join(dir, "taken", "x"), "x", 0o600)
	seamWrite(t, filepath.Join(dir, "file"), "x", 0o600)
	if err := os.Symlink(outside, filepath.Join(dir, "out")); err != nil {
		t.Fatal(err)
	}
	folder := holdFolder(t, dir)
	for _, to := range []string{".", "/", "/etc", "..", "../x", "a/../../x", `a\b`, "a\x00b", "a\nb", "out/x", "file/x"} {
		if dest, err := PlanFolderCopy(folder, "", to, copyDay); !errors.Is(err, ErrFolderCopyDestination) {
			t.Errorf("PlanFolderCopy(to %q) = %q, %v; want ErrFolderCopyDestination", to, dest, err)
		}
	}
	for _, to := range []string{"taken", "taken/", "file", "out"} {
		if dest, err := PlanFolderCopy(folder, "", to, copyDay); !errors.Is(err, ErrFolderCopyExists) {
			t.Errorf("PlanFolderCopy(to %q) = %q, %v; want ErrFolderCopyExists", to, dest, err)
		}
	}
	if dest, err := PlanFolderCopy(folder, "", "a/b", copyDay); err != nil || dest != "a/b" {
		t.Errorf("PlanFolderCopy(to a/b) = %q, %v", dest, err)
	}
	if dest, err := PlanFolderCopy(folder, "taken", "", copyDay); err != nil || dest != "taken/restored-20260102" {
		t.Errorf("PlanFolderCopy in taken = %q, %v", dest, err)
	}
}

func craftedFile(name, body string) (tar.Header, TreeFile) {
	sum := sha256.Sum256([]byte(body))
	return tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o4755, Size: int64(len(body))},
		TreeFile{Path: name, SizeBytes: int64(len(body)), SHA256: hex.EncodeToString(sum[:])}
}

// A hostile archive writes nothing outside the copy and leaves nothing behind.
func TestRestoreFolderCopyRefusesAHostileArchive(t *testing.T) {
	outside := t.TempDir()
	for name, write := range map[string]func(tw *tar.Writer) []TreeFile{
		"a path above the folder": func(tw *tar.Writer) []TreeFile {
			h, f := craftedFile("../escaped", "x")
			_ = tw.WriteHeader(&h)
			_, _ = tw.Write([]byte("x"))
			return []TreeFile{f}
		},
		"an absolute path": func(tw *tar.Writer) []TreeFile {
			h, f := craftedFile(filepath.Join(outside, "escaped"), "x")
			_ = tw.WriteHeader(&h)
			_, _ = tw.Write([]byte("x"))
			return []TreeFile{f}
		},
		"a file through a link": func(tw *tar.Writer) []TreeFile {
			_ = tw.WriteHeader(&tar.Header{Name: "door", Typeflag: tar.TypeSymlink, Linkname: outside})
			h, f := craftedFile("door/escaped", "x")
			_ = tw.WriteHeader(&h)
			_, _ = tw.Write([]byte("x"))
			return []TreeFile{f}
		},
		"a file the manifest does not list": func(tw *tar.Writer) []TreeFile {
			h, _ := craftedFile("stowaway", "x")
			_ = tw.WriteHeader(&h)
			_, _ = tw.Write([]byte("x"))
			return nil
		},
		"a file the tar lacks": func(*tar.Writer) []TreeFile {
			_, f := craftedFile("absent", "x")
			return []TreeFile{f}
		},
		"other bytes than the manifest's": func(tw *tar.Writer) []TreeFile {
			h, _ := craftedFile("a", "x")
			_, f := craftedFile("a", "y")
			_ = tw.WriteHeader(&h)
			_, _ = tw.Write([]byte("x"))
			return []TreeFile{f}
		},
		"a device": func(tw *tar.Writer) []TreeFile {
			_ = tw.WriteHeader(&tar.Header{Name: "dev", Typeflag: tar.TypeChar, Devmajor: 1, Devminor: 3})
			return nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := seamCipher(t)
			dir := t.TempDir()
			seamWrite(t, filepath.Join(dir, "live"), "live", 0o600)
			tree, work := sealCraftedTar(t, c, "docs", dir, write)
			if _, err := RestoreFolderCopy(c, work, tree, holdFolder(t, dir), "copy", nil); err == nil {
				t.Fatal("the archive was accepted")
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 1 || entries[0].Name() != "live" {
				t.Fatalf("the folder holds %v, %v; want live alone", entries, err)
			}
			if left, _ := os.ReadDir(outside); len(left) != 0 {
				t.Fatalf("written outside the folder: %v", left)
			}
		})
	}
}

func TestRestoreFolderCopyDropsSetuidAndWhatIsNotAdmitted(t *testing.T) {
	c := seamCipher(t)
	dir := t.TempDir()
	tree, work := sealCraftedTar(t, c, "docs", dir, func(tw *tar.Writer) []TreeFile {
		var files []TreeFile
		for _, name := range []string{"open/tool", "closed/secret"} {
			h, f := craftedFile(name, name)
			_ = tw.WriteHeader(&h)
			_, _ = tw.Write([]byte(name))
			files = append(files, f)
		}
		return files
	})
	rep, err := RestoreFolderCopy(c, work, tree, holdFolder(t, dir), "copy", func(name string) bool { return strings.HasPrefix(name, "open") })
	if err != nil || rep.Files != 1 || rep.EntriesLeftOut != 1 {
		t.Fatalf("report = %+v, %v", rep, err)
	}
	info, err := os.Stat(filepath.Join(dir, "copy", "open", "tool"))
	if err != nil || info.Mode() != 0o755 {
		t.Fatalf("mode = %v, %v; want 0755 with no setuid", info, err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "copy", "closed")); !os.IsNotExist(err) {
		t.Fatalf("an entry that was not admitted is in the copy: %v", err)
	}
}

// A folder the archive has no entry for, the copy itself included, is one the folder's people can
// open: it gets the folder's permission bits and, from a process that is root, its owner.
func TestRestoreFolderCopyMakesFoldersLikeTheFolder(t *testing.T) {
	c := seamCipher(t)
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	tree, work := sealCraftedTar(t, c, "docs", dir, func(tw *tar.Writer) []TreeFile {
		h, f := craftedFile("a/b/tool", "x")
		_ = tw.WriteHeader(&h)
		_, _ = tw.Write([]byte("x"))
		return []TreeFile{f}
	})
	prevRoot, prevFchown := treeRestoreAsRoot, treeFchown
	t.Cleanup(func() { treeRestoreAsRoot, treeFchown = prevRoot, prevFchown })
	treeRestoreAsRoot = func() bool { return true }
	var given []os.FileInfo
	treeFchown = func(f *os.File, uid, gid int) error {
		info, err := f.Stat()
		if err != nil {
			return err
		}
		given = append(given, info)
		if uid != os.Getuid() {
			t.Errorf("%s was given to %d, want the folder's owner", f.Name(), uid)
		}
		return nil
	}
	if _, err := RestoreFolderCopy(c, work, tree, holdFolder(t, dir), "x/y/copy", nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"x", "x/y", "x/y/copy/a", "x/y/copy/a/b"} {
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil || info.Mode().Perm() != 0o750 {
			t.Fatalf("%s = %v, %v; want the folder's mode 0750", name, info, err)
		}
		if _, _, unix := treeOwnerOf(info); unix && !slices.ContainsFunc(given, func(g os.FileInfo) bool { return os.SameFile(g, info) }) {
			t.Errorf("%s was not given to the folder's owner", name)
		}
	}
}

// A copy that fails takes the folders it made on the way to its destination with it, and no
// folder that was there.
func TestAFailedFolderCopyLeavesNoParentBehind(t *testing.T) {
	c := seamCipher(t)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "kept"), 0o755); err != nil {
		t.Fatal(err)
	}
	tree, work := sealCraftedTar(t, c, "docs", dir, func(*tar.Writer) []TreeFile {
		_, f := craftedFile("absent", "x")
		return []TreeFile{f}
	})
	if _, err := RestoreFolderCopy(c, work, tree, holdFolder(t, dir), "kept/x/y/copy", nil); err == nil {
		t.Fatal("an archive without a file its manifest lists was accepted")
	}
	entries, err := os.ReadDir(filepath.Join(dir, "kept"))
	if err != nil || len(entries) != 0 {
		t.Fatalf("kept holds %v, %v; want nothing", entries, err)
	}
}
