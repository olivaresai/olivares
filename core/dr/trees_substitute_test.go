// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A tree whose source says what to carry in a file's place (TreeSource.Substitute) packs the
// copy the source made, under the file's own name, leaves out a file the source omits, and
// packs every other file as it is. The tree's files are only read: each is byte-identical
// after the backup. The bundle restores the copy where the file was, and nothing for the
// omitted one; the copy the source made is gone once it is packed.
func TestPackTreeCarriesTheSubstituteAndNeverWritesTheTree(t *testing.T) {
	home := t.TempDir()
	files := map[string]string{
		"live.jsonl":      `{"output":"the value as the tool printed it"}` + "\n",
		"store.db":        "the live database, as the tool writes it",
		"store.db-wal":    "the database's log, which the copy already holds",
		"other/keep.json": `{"kept":"as it is"}`,
	}
	for name, body := range files {
		path := filepath.Join(home, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	scratch := t.TempDir()
	copies := map[string]string{
		"live.jsonl": `{"output":"*******************************"}` + "\n",
		"store.db":   "the database's masked copy",
	}
	var made []string
	var asked []string
	src := TreeSource{Kind: TreeKindData, Name: "profile-homes", Path: home,
		Substitute: func(path string, _ *os.Root, _ string, held *os.File, dir string) (TreeSubstitute, error) {
			rel, err := filepath.Rel(home, path)
			if err != nil {
				return TreeSubstitute{}, err
			}
			rel = filepath.ToSlash(rel)
			asked = append(asked, rel)
			// The source reads the file through the handle the walk holds.
			read, err := io.ReadAll(io.NewSectionReader(held, 0, 1<<20))
			if err != nil || string(read) != files[rel] {
				t.Errorf("the source could not read %s through its handle (%v)", rel, err)
			}
			if rel == "store.db-wal" {
				return TreeSubstitute{Omit: true}, nil
			}
			body, ok := copies[rel]
			if !ok {
				return TreeSubstitute{}, nil
			}
			f, err := os.CreateTemp(dir, "copy-*")
			if err != nil {
				return TreeSubstitute{}, err
			}
			_, werr := f.WriteString(body)
			if err := f.Close(); err != nil || werr != nil {
				return TreeSubstitute{}, err
			}
			made = append(made, f.Name())
			return TreeSubstitute{File: f.Name()}, nil
		}}

	c, err := NewRawKeyCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	packed, err := PackTree(c, src, scratch)
	if err != nil {
		t.Fatalf("pack: %v", err)
	}
	defer packed.Remove()
	if len(asked) != len(files) {
		t.Fatalf("the source was asked about %v, want every regular file of the tree", asked)
	}
	for name, body := range files {
		got, err := os.ReadFile(filepath.Join(home, filepath.FromSlash(name)))
		if err != nil || string(got) != body {
			t.Fatalf("the backup changed the tree's file %s (%v)", name, err)
		}
	}
	for _, copy := range made {
		if _, err := os.Stat(copy); !os.IsNotExist(err) {
			t.Fatalf("the copy %s is still in scratch after it was packed (%v)", copy, err)
		}
	}
	listed := map[string]TreeFile{}
	for _, f := range packed.Tree.Files {
		listed[f.Path] = f
	}
	if _, ok := listed["store.db-wal"]; ok {
		t.Fatal("the manifest lists the file the source omitted")
	}
	if f, ok := listed["live.jsonl"]; !ok || f.SizeBytes != int64(len(copies["live.jsonl"])) {
		t.Fatalf("the manifest lists live.jsonl as %+v, want the copy's size", f)
	}

	// The bundle restores what the source gave.
	work := t.TempDir()
	member := filepath.Join(work, filepath.FromSlash(packed.Tree.Member))
	if err := os.MkdirAll(filepath.Dir(member), 0o700); err != nil {
		t.Fatal(err)
	}
	sealed, err := os.ReadFile(packed.sealed)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(member, sealed, 0o600); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "restored")
	if _, err := RestoreTrees(c, work, []TreeTarget{{Tree: packed.Tree, Dest: dest}}); err != nil {
		t.Fatalf("restore: %v", err)
	}
	want := map[string]string{
		"live.jsonl":      copies["live.jsonl"],
		"store.db":        copies["store.db"],
		"other/keep.json": files["other/keep.json"],
	}
	for name, body := range want {
		got, err := os.ReadFile(filepath.Join(dest, filepath.FromSlash(name)))
		if err != nil || !bytes.Equal(got, []byte(body)) {
			t.Fatalf("restored %s = %q (%v), want %q", name, got, err, body)
		}
	}
	if _, err := os.Stat(filepath.Join(dest, "store.db-wal")); !os.IsNotExist(err) {
		t.Fatalf("the restore wrote the omitted file (%v)", err)
	}
	if strings.Contains(string(sealed), "the value as the tool printed it") {
		t.Fatal("the sealed tree holds the file's own bytes in the clear")
	}
}

// A file the tree's source leaves out with a reason is named among what the bundle does not
// include, by its path and that reason; one left out without a reason (a database's log its
// copy already holds) is not. The source opens nothing by path: the walk hands it its own
// handle on the file's folder.
func TestCollectTreesNamesAFileItsSourceLeftOutWithAReason(t *testing.T) {
	home := t.TempDir()
	for name, body := range map[string]string{"store.db": "unproven", "store.db-wal": "log", "keep.json": "{}"} {
		if err := os.WriteFile(filepath.Join(home, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	src := TreeSource{Kind: TreeKindData, Name: "profile-homes", Path: home,
		Substitute: func(path string, dir *os.Root, base string, _ *os.File, _ string) (TreeSubstitute, error) {
			if info, err := dir.Lstat(base); err != nil || !info.Mode().IsRegular() {
				t.Errorf("the walk's handle on the folder does not hold %s (%v)", base, err)
			}
			switch base {
			case "store.db":
				return TreeSubstitute{Omit: true, Reason: "its mask could not be proven"}, nil
			case "store.db-wal":
				return TreeSubstitute{Omit: true}, nil
			}
			return TreeSubstitute{}, nil
		}}
	c, err := NewRawKeyCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	packed, left, err := CollectTrees(c, []TreeSource{src}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range packed {
		defer p.Remove()
	}
	if len(left) != 1 || left[0].Path != filepath.Join(home, "store.db") || left[0].Reason != "its mask could not be proven" || left[0].Name != "profile-homes" {
		t.Fatalf("not included = %+v, want store.db with its reason, and nothing for the log", left)
	}
}
