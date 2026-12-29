// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func makeTestTreeEntry(kind, name, path string) Tree {
	id := treeID(kind, name)
	return Tree{
		ID:     id,
		Kind:   kind,
		Name:   name,
		Path:   path,
		Member: treeMemberDir + id + treeMemberExt,
	}
}

func TestSelectFolderTreeByRefIDAndPath(t *testing.T) {
	docs := makeTestTreeEntry(TreeKindFolder, "docs", "/srv/docs")
	repo := makeTestTreeEntry(TreeKindFolder, "repo", "/srv/repo")
	m := &Manifest{
		Trees: []Tree{docs, repo},
		NotIncluded: []NotIncluded{
			{Kind: TreeKindFolder, Name: "scratch", Path: "/srv/scratch", Reason: "backup disabled"},
		},
	}

	for _, sel := range []string{"docs", "folder-docs", "/srv/docs", "/srv/docs/"} {
		got, err := SelectFolderTree(m, sel)
		if err != nil {
			t.Fatalf("SelectFolderTree(%q): %v", sel, err)
		}
		if got.ID != docs.ID {
			t.Fatalf("SelectFolderTree(%q) = %q, want %q", sel, got.ID, docs.ID)
		}
	}

	// Omitted folder cites recorded reason.
	_, err := SelectFolderTree(m, "scratch")
	if err == nil || !strings.Contains(err.Error(), "backup disabled") {
		t.Fatalf("expected not-included reason, got %v", err)
	}

	// Missing folder lists available folders.
	_, err = SelectFolderTree(m, "missing")
	if err == nil || !strings.Contains(err.Error(), "docs (/srv/docs)") || !strings.Contains(err.Error(), "repo (/srv/repo)") {
		t.Fatalf("expected available folders in error, got %v", err)
	}

	// Ambiguous manifest fails closed.
	ambig := &Manifest{Trees: []Tree{docs, docs}}
	if _, err := SelectFolderTree(ambig, "docs"); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("expected ambiguity refusal, got %v", err)
	}
}

func TestSelectFolderTreeRejectsDataTreesAndTraversal(t *testing.T) {
	m := &Manifest{
		Trees: []Tree{
			makeTestTreeEntry(TreeKindData, "accounts", "/var/lib/olivares/accounts"),
			makeTestTreeEntry(TreeKindData, "homes", "/var/lib/olivares/homes"),
			makeTestTreeEntry(TreeKindFolder, "docs", "/srv/docs"),
		},
	}

	for _, bad := range []string{
		"",
		"   ",
		"accounts",
		"data-accounts",
		"/var/lib/olivares/accounts",
		"homes",
		"../docs",
		"/srv/docs/../other",
		`..\docs`,
		"docs\x00",
	} {
		if _, err := SelectFolderTree(m, bad); err == nil {
			t.Fatalf("SelectFolderTree(%q) unexpectedly succeeded", bad)
		}
	}
}

func TestPlanSingleFolderRestoreRejectsNonEmptySymlinkAndUnwritable(t *testing.T) {
	base := t.TempDir()
	dest := filepath.Join(base, "docs")
	tree := makeTestTreeEntry(TreeKindFolder, "docs", dest)
	m := &Manifest{Trees: []Tree{tree}}

	// Symlink destination refused.
	target := filepath.Join(base, "real")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, dest); err != nil {
		t.Fatal(err)
	}
	if _, err := PlanSingleFolderRestore(m, "docs", "", true); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("expected symlink refusal, got %v", err)
	}
	if err := os.Remove(dest); err != nil {
		t.Fatal(err)
	}

	// Regular file destination refused.
	seamWrite(t, dest, "not a dir", 0o600)
	if _, err := PlanSingleFolderRestore(m, "docs", "", true); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("expected non-directory refusal, got %v", err)
	}
	if err := os.Remove(dest); err != nil {
		t.Fatal(err)
	}

	// Non-empty destination refused without force, accepted with force.
	seamWrite(t, filepath.Join(dest, "live.txt"), "keep me", 0o600)
	if _, err := PlanSingleFolderRestore(m, "docs", "", false); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("expected non-empty refusal without --force, got %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(dest, "live.txt")); string(got) != "keep me" {
		t.Fatalf("refused plan modified live file: %q", got)
	}
	tg, err := PlanSingleFolderRestore(m, "docs", "", true)
	if err != nil || tg.Dest != dest {
		t.Fatalf("PlanSingleFolderRestore with force: tg=%+v err=%v", tg, err)
	}

	// Unwritable parent returns *UnwritableFoldersError without mutating live data.
	if os.Geteuid() > 0 {
		roParent := filepath.Join(t.TempDir(), "ro")
		if err := os.Mkdir(roParent, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(roParent, 0o755) })
		roDest := filepath.Join(roParent, "docs")
		roManifest := &Manifest{Trees: []Tree{makeTestTreeEntry(TreeKindFolder, "docs", roDest)}}
		_, err := PlanSingleFolderRestore(roManifest, "docs", "", false)
		var unwritable *UnwritableFoldersError
		if !errors.As(err, &unwritable) || len(unwritable.Folders) != 1 || unwritable.Folders[0].At != roParent {
			t.Fatalf("expected UnwritableFoldersError at %s, got %v", roParent, err)
		}
		if _, statErr := os.Lstat(roDest); !os.IsNotExist(statErr) {
			t.Fatalf("refused plan created %s", roDest)
		}
	}
}

func TestPlanSingleFolderRestoreRelativeFilesRootResolvesAbsolute(t *testing.T) {
	base := t.TempDir()
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(base); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	// Use the resolved working directory so macOS/symlinked temp roots match filepath.Abs.
	resolvedBase, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	c := seamCipher(t)
	src := filepath.Join(base, "src-docs")
	seamWrite(t, filepath.Join(src, "readme.txt"), "relative files-root ok", 0o600)
	tree, work := packTestFolder(t, c, "docs", src)
	m := &Manifest{Trees: []Tree{tree}}

	tg, err := PlanSingleFolderRestore(m, "docs", "./restored", false)
	if err != nil {
		t.Fatalf("PlanSingleFolderRestore with relative filesRoot failed: %v", err)
	}
	wantDest := filepath.Join(resolvedBase, "restored", tree.ID)
	if !filepath.IsAbs(tg.Dest) || tg.Dest != wantDest {
		t.Fatalf("tg.Dest = %q, want absolute %q", tg.Dest, wantDest)
	}

	if _, err := RestoreSingleFolderAtomic(c, work, tg, "20261215-120000"); err != nil {
		t.Fatalf("RestoreSingleFolderAtomic with relative filesRoot failed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(wantDest, "readme.txt"))
	if err != nil || string(got) != "relative files-root ok" {
		t.Fatalf("restored content = %q err=%v", got, err)
	}
}

func packTestFolder(t *testing.T, c *KeyCipher, name, src string) (Tree, string) {
	t.Helper()
	packed, err := PackTree(c, TreeSource{Kind: TreeKindFolder, Name: name, Path: src}, t.TempDir())
	if err != nil {
		t.Fatalf("PackTree: %v", err)
	}
	work := t.TempDir()
	sealed, err := os.ReadFile(packed.sealed)
	if err != nil {
		t.Fatal(err)
	}
	seamWrite(t, filepath.Join(work, filepath.FromSlash(packed.Tree.Member)), string(sealed), 0o600)
	return packed.Tree, work
}

func assertNoStagingLeftovers(t *testing.T, parent string) {
	t.Helper()
	entries, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".olivares-restore-") {
			t.Fatalf("leftover staging entry in %s: %s", parent, e.Name())
		}
	}
}

func TestRestoreSingleFolderAtomicCleanAndSwapPreservesSiblings(t *testing.T) {
	c := seamCipher(t)
	src := t.TempDir()
	seamWrite(t, filepath.Join(src, "notes.txt"), "backup v1\n", 0o640)
	seamWrite(t, filepath.Join(src, "sub", "data.txt"), "nested v1\n", 0o600)
	if err := os.Symlink("notes.txt", filepath.Join(src, "latest")); err != nil {
		t.Fatal(err)
	}
	tree, work := packTestFolder(t, c, "docs", src)

	parent := t.TempDir()
	sibling := filepath.Join(parent, "other-workspace")
	seamWrite(t, filepath.Join(sibling, "untouched.txt"), "sibling data\n", 0o600)
	dest := filepath.Join(parent, "docs")

	// 1. Clean restore into non-existent destination.
	res, err := RestoreSingleFolderAtomic(c, work, TreeTarget{Tree: tree, Dest: dest}, "20261215-100000")
	if err != nil {
		t.Fatalf("clean RestoreSingleFolderAtomic: %v", err)
	}
	if res.BackupPath != "" {
		t.Fatalf("clean restore should not set BackupPath, got %q", res.BackupPath)
	}
	if got, _ := os.ReadFile(filepath.Join(dest, "notes.txt")); string(got) != "backup v1\n" {
		t.Fatalf("restored notes.txt = %q", got)
	}
	if got, _ := os.Readlink(filepath.Join(dest, "latest")); got != "notes.txt" {
		t.Fatalf("restored internal symlink = %q", got)
	}
	assertNoStagingLeftovers(t, parent)

	// 2. Atomic swap over modified live folder preserves previous copy and leaves sibling untouched.
	seamWrite(t, filepath.Join(dest, "notes.txt"), "corrupted live\n", 0o600)
	seamWrite(t, filepath.Join(dest, "stray.txt"), "should not survive swap\n", 0o600)

	res2, err := RestoreSingleFolderAtomic(c, work, TreeTarget{Tree: tree, Dest: dest}, "20261215-100500")
	if err != nil {
		t.Fatalf("swap RestoreSingleFolderAtomic: %v", err)
	}
	wantBackup := dest + ".pre-restore-20261215-100500"
	if res2.BackupPath != wantBackup {
		t.Fatalf("BackupPath = %q, want %q", res2.BackupPath, wantBackup)
	}
	if got, _ := os.ReadFile(filepath.Join(dest, "notes.txt")); string(got) != "backup v1\n" {
		t.Fatalf("swapped notes.txt = %q", got)
	}
	if _, err := os.Stat(filepath.Join(dest, "stray.txt")); !os.IsNotExist(err) {
		t.Fatalf("atomic swap left stray live file in %s", dest)
	}
	if got, _ := os.ReadFile(filepath.Join(wantBackup, "notes.txt")); string(got) != "corrupted live\n" {
		t.Fatalf("preserved backup notes.txt = %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(wantBackup, "stray.txt")); string(got) != "should not survive swap\n" {
		t.Fatalf("preserved backup stray.txt = %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(sibling, "untouched.txt")); string(got) != "sibling data\n" {
		t.Fatalf("sibling workspace was modified: %q", got)
	}
	assertNoStagingLeftovers(t, parent)
}

func TestRestoreSingleFolderAtomicTamperLeavesDestUntouched(t *testing.T) {
	c := seamCipher(t)
	src := t.TempDir()
	seamWrite(t, filepath.Join(src, "notes.txt"), "clean\n", 0o600)
	tree, work := packTestFolder(t, c, "docs", src)

	// Tamper with sealed payload bytes.
	memberPath := filepath.Join(work, filepath.FromSlash(tree.Member))
	raw, err := os.ReadFile(memberPath)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)-1] ^= 0xff
	if err := os.WriteFile(memberPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	parent := t.TempDir()
	dest := filepath.Join(parent, "docs")
	seamWrite(t, filepath.Join(dest, "live.txt"), "original live\n", 0o600)

	if _, err := RestoreSingleFolderAtomic(c, work, TreeTarget{Tree: tree, Dest: dest}, "20261215-101000"); err == nil {
		t.Fatal("tampered sealed member unexpectedly succeeded")
	}
	if got, _ := os.ReadFile(filepath.Join(dest, "live.txt")); string(got) != "original live\n" {
		t.Fatalf("failed restore modified live dest: %q", got)
	}
	assertNoStagingLeftovers(t, parent)
}

func sealCraftedTar(t *testing.T, c *KeyCipher, name, dest string, writeEntries func(tw *tar.Writer) []TreeFile) (Tree, string) {
	t.Helper()
	var tarBuf bytes.Buffer
	tw := tar.NewWriter(&tarBuf)
	if err := tw.WriteHeader(&tar.Header{Name: ".", Typeflag: tar.TypeDir, Mode: 0o755}); err != nil {
		t.Fatal(err)
	}
	files := writeEntries(tw)
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	plain := tarBuf.Bytes()
	sum := sha256.Sum256(plain)

	var sealed bytes.Buffer
	if err := c.sealStream(&sealed, bytes.NewReader(plain), snapshotChunkSize); err != nil {
		t.Fatal(err)
	}
	id := treeID(TreeKindFolder, name)
	tree := Tree{
		ID:        id,
		Kind:      TreeKindFolder,
		Name:      name,
		Path:      dest,
		Member:    treeMemberDir + id + treeMemberExt,
		SizeBytes: int64(len(plain)),
		SHA256:    hex.EncodeToString(sum[:]),
		Files:     files,
	}
	work := t.TempDir()
	seamWrite(t, filepath.Join(work, filepath.FromSlash(tree.Member)), sealed.String(), 0o600)
	return tree, work
}

func TestRestoreSingleFolderAtomicRejectsTraversalAndEscapingSymlinks(t *testing.T) {
	c := seamCipher(t)
	cases := []struct {
		label string
		write func(tw *tar.Writer) []TreeFile
	}{
		{
			label: "tar-path-traversal",
			write: func(tw *tar.Writer) []TreeFile {
				body := []byte("escape")
				sum := sha256.Sum256(body)
				_ = tw.WriteHeader(&tar.Header{Name: "../escape.txt", Typeflag: tar.TypeReg, Mode: 0o600, Size: int64(len(body))})
				_, _ = tw.Write(body)
				return []TreeFile{{Path: "../escape.txt", SizeBytes: int64(len(body)), SHA256: hex.EncodeToString(sum[:]), Mode: 0o600}}
			},
		},
		{
			label: "absolute-symlink",
			write: func(tw *tar.Writer) []TreeFile {
				_ = tw.WriteHeader(&tar.Header{Name: "abslink", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd", Mode: 0o777})
				return nil
			},
		},
		{
			label: "relative-escaping-symlink",
			write: func(tw *tar.Writer) []TreeFile {
				_ = tw.WriteHeader(&tar.Header{Name: "relescape", Typeflag: tar.TypeSymlink, Linkname: "../../outside", Mode: 0o777})
				return nil
			},
		},
		{
			label: "chained-relative-escaping-symlink",
			write: func(tw *tar.Writer) []TreeFile {
				_ = tw.WriteHeader(&tar.Header{Name: "sub", Typeflag: tar.TypeDir, Mode: 0o755})
				_ = tw.WriteHeader(&tar.Header{Name: "sub/nested", Typeflag: tar.TypeDir, Mode: 0o755})
				_ = tw.WriteHeader(&tar.Header{Name: "sub/nested/hop", Typeflag: tar.TypeSymlink, Linkname: "..", Mode: 0o777})
				_ = tw.WriteHeader(&tar.Header{Name: "sub/nested/escape", Typeflag: tar.TypeSymlink, Linkname: "hop/../../etc/passwd", Mode: 0o777})
				return nil
			},
		},
		{
			label: "symlink-cycle",
			write: func(tw *tar.Writer) []TreeFile {
				_ = tw.WriteHeader(&tar.Header{Name: "loop-a", Typeflag: tar.TypeSymlink, Linkname: "loop-b", Mode: 0o777})
				_ = tw.WriteHeader(&tar.Header{Name: "loop-b", Typeflag: tar.TypeSymlink, Linkname: "loop-a", Mode: 0o777})
				return nil
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			parent := t.TempDir()
			dest := filepath.Join(parent, "docs")
			seamWrite(t, filepath.Join(dest, "live.txt"), "safe live\n", 0o600)
			tree, work := sealCraftedTar(t, c, "docs", dest, tc.write)

			_, err := RestoreSingleFolderAtomic(c, work, TreeTarget{Tree: tree, Dest: dest}, "20261215-102000")
			if err == nil {
				t.Fatalf("%s: malicious archive unexpectedly succeeded", tc.label)
			}
			// A project with a Python virtual environment holds an absolute link: whoever is
			// refused its folder is told how to get the files.
			if strings.Contains(tc.label, "symlink") && !strings.Contains(err.Error(), "olivares dr restore-folder") {
				t.Fatalf("%s: the refusal names no way to the files: %v", tc.label, err)
			}
			if got, _ := os.ReadFile(filepath.Join(dest, "live.txt")); string(got) != "safe live\n" {
				t.Fatalf("%s: live dest altered: %q", tc.label, got)
			}
			assertNoStagingLeftovers(t, parent)
		})
	}
}

func TestRestoreSingleFolderAtomicRollbackOnSwapFailure(t *testing.T) {
	c := seamCipher(t)
	src := t.TempDir()
	seamWrite(t, filepath.Join(src, "notes.txt"), "backup content\n", 0o600)
	tree, work := packTestFolder(t, c, "docs", src)

	parent := t.TempDir()
	dest := filepath.Join(parent, "docs")
	seamWrite(t, filepath.Join(dest, "live.txt"), "must survive rollback\n", 0o600)

	prevRename := singleFolderRename
	t.Cleanup(func() { singleFolderRename = prevRename })
	calls := 0
	singleFolderRename = func(in heldDir, from, to string) error {
		calls++
		if calls == 2 {
			return errors.New("injected rename failure")
		}
		return in.rename(from, to)
	}

	_, err := RestoreSingleFolderAtomic(c, work, TreeTarget{Tree: tree, Dest: dest}, "20261215-103000")
	if err == nil || !strings.Contains(err.Error(), "rolled back") {
		t.Fatalf("expected rollback error, got %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(dest, "live.txt")); string(got) != "must survive rollback\n" {
		t.Fatalf("original live folder was not rolled back: %q", got)
	}
	if _, statErr := os.Stat(dest + ".pre-restore-20261215-103000"); !os.IsNotExist(statErr) {
		t.Fatalf("backup path should have been moved back to dest")
	}
	assertNoStagingLeftovers(t, parent)
}
