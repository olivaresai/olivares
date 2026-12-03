// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// The engine packs and restores a backup's accounts tree, which holds the persons'
// homes, in a child process of its own SELinux domain. The child seals into a file its
// parent made in the scratch directory (PackTreeTo) and restores from the sealed member its
// parent opened (RestoreTreeFrom), with the KEK its parent exported (ExportKEK, ImportKEK);
// the parent takes the sealed file with NewPackedTree. CollectTreesWith and RestoreTreesWith
// let the caller pack and restore a tree that way.

func seamCipher(t *testing.T) *KeyCipher {
	t.Helper()
	c, err := NewRawKeyCipher(bytes.Repeat([]byte{7}, kekLen))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func seamWrite(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

// packAsChild seals src the way the engine's child does: into a file made in scratch for
// it, which the caller then takes with NewPackedTree.
func packAsChild(t *testing.T, c *KeyCipher, src TreeSource, scratch string) (*PackedTree, error) {
	t.Helper()
	f, err := os.CreateTemp(scratch, "tree-*.sealed")
	if err != nil {
		return nil, err
	}
	kek, params := c.ExportKEK()
	child, err := ImportKEK(kek, params)
	clear(kek)
	if err != nil {
		return nil, err
	}
	tree, left, err := PackTreeTo(child, src, f, scratch)
	child.Wipe()
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return nil, err
	}
	return NewPackedTree(c, tree, f.Name(), scratch, left)
}

func TestCollectTreesWithPacksEachSourceThroughThePacker(t *testing.T) {
	c := seamCipher(t)
	data := t.TempDir()
	seamWrite(t, filepath.Join(data, "accounts", ".persons", "t1", "p1", "home", "notes.txt"), "a person's own notes\n", 0o600)
	seamWrite(t, filepath.Join(data, "accounts", "claude-team", ".claude.json"), "{}\n", 0o600)
	seamWrite(t, filepath.Join(data, "tools", "claude", "bin", "claude"), "#!/bin/sh\n", 0o755)
	sources := []TreeSource{
		{Kind: TreeKindData, Name: "accounts", Path: filepath.Join(data, "accounts")},
		{Kind: TreeKindData, Name: "tools", Path: filepath.Join(data, "tools")},
		// A data subtree the host does not have is skipped before the packer is asked.
		{Kind: TreeKindData, Name: "skills", Path: filepath.Join(data, "skills")},
	}
	scratch := t.TempDir()
	var asked []string
	packed, left, err := CollectTreesWith(c, sources, scratch, func(c *KeyCipher, src TreeSource, scratch string) (*PackedTree, error) {
		asked = append(asked, src.Name)
		if src.Name == "accounts" {
			return packAsChild(t, c, src, scratch)
		}
		return PackTree(c, src, scratch)
	})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	defer func() {
		for _, p := range packed {
			p.Remove()
		}
	}()
	if !reflect.DeepEqual(asked, []string{"accounts", "tools"}) || len(packed) != 2 || len(left) != 0 {
		t.Fatalf("asked %v, packed %d, left %v", asked, len(packed), left)
	}
	accounts := packed[0]
	if accounts.Tree.ID != "data-accounts" || len(accounts.Tree.Files) != 2 {
		t.Fatalf("the accounts tree = %+v", accounts.Tree)
	}

	// The tree the child sealed restores, through a restorer of the caller's, as the one
	// sealed in process does.
	work := t.TempDir()
	for _, p := range packed {
		in, err := os.ReadFile(p.sealed)
		if err != nil {
			t.Fatal(err)
		}
		seamWrite(t, filepath.Join(work, filepath.FromSlash(p.Tree.Member)), string(in), 0o600)
	}
	dest := t.TempDir()
	targets := []TreeTarget{
		{Tree: packed[0].Tree, Dest: filepath.Join(dest, "accounts")},
		{Tree: packed[1].Tree, Dest: filepath.Join(dest, "tools")},
	}
	var restored []string
	rep, err := RestoreTreesWith(c, work, targets, func(c *KeyCipher, work string, tg TreeTarget) (TreeRestoreReport, error) {
		restored = append(restored, tg.Tree.Name)
		if tg.Tree.Name != "accounts" {
			return RestoreTree(c, work, tg)
		}
		in, err := OpenTreeMember(work, tg.Tree)
		if err != nil {
			return TreeRestoreReport{}, err
		}
		defer func() { _ = in.Close() }()
		kek, params := c.ExportKEK()
		child, err := ImportKEK(kek, params)
		clear(kek)
		if err != nil {
			return TreeRestoreReport{}, err
		}
		defer child.Wipe()
		return RestoreTreeFrom(child, in, tg)
	})
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if !reflect.DeepEqual(restored, []string{"accounts", "tools"}) || rep.Files != 3 {
		t.Fatalf("restored %v, report %+v", restored, rep)
	}
	got, err := os.ReadFile(filepath.Join(dest, "accounts", ".persons", "t1", "p1", "home", "notes.txt"))
	if err != nil || string(got) != "a person's own notes\n" {
		t.Fatalf("the person's file came back as %q, %v", got, err)
	}
	if info, err := os.Stat(filepath.Join(dest, "tools", "claude", "bin", "claude")); err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("the tool came back as %v, %v", info, err)
	}
}

// A packer the caller supplies that fails aborts the backup and removes what was packed.
func TestCollectTreesWithRemovesWhatWasPackedWhenThePackerFails(t *testing.T) {
	c := seamCipher(t)
	data := t.TempDir()
	seamWrite(t, filepath.Join(data, "tools", "a"), "a", 0o600)
	seamWrite(t, filepath.Join(data, "accounts", "b"), "b", 0o600)
	scratch := t.TempDir()
	refused := errors.New("the child could not read the tree")
	_, _, err := CollectTreesWith(c, []TreeSource{
		{Kind: TreeKindData, Name: "tools", Path: filepath.Join(data, "tools")},
		{Kind: TreeKindData, Name: "accounts", Path: filepath.Join(data, "accounts")},
	}, scratch, func(c *KeyCipher, src TreeSource, scratch string) (*PackedTree, error) {
		if src.Name == "accounts" {
			return nil, refused
		}
		return PackTree(c, src, scratch)
	})
	if !errors.Is(err, refused) {
		t.Fatalf("collect = %v, want the packer's error", err)
	}
	if entries, _ := os.ReadDir(scratch); len(entries) != 0 {
		t.Fatalf("the scratch directory still holds %v", entries)
	}
}

func TestNewPackedTreeTakesOnlyATreeSealedUnderTheKEKInTheScratchDirectory(t *testing.T) {
	c := seamCipher(t)
	data := t.TempDir()
	seamWrite(t, filepath.Join(data, "accounts", "a.txt"), "a", 0o600)
	src := TreeSource{Kind: TreeKindData, Name: "accounts", Path: filepath.Join(data, "accounts")}
	scratch := t.TempDir()
	seal := func(dir string) (Tree, string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		f, err := os.CreateTemp(dir, "tree-*.sealed")
		if err != nil {
			t.Fatal(err)
		}
		tree, _, err := PackTreeTo(c, src, f, "")
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			t.Fatal(err)
		}
		return tree, f.Name()
	}

	tree, sealed := seal(scratch)
	p, err := NewPackedTree(c, tree, sealed, scratch, nil)
	if err != nil {
		t.Fatalf("a tree sealed in the scratch directory: %v", err)
	}
	p.Remove()
	if _, err := os.Stat(sealed); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Remove left the sealed file: %v", err)
	}

	tree, sealed = seal(scratch)
	other, err := NewRawKeyCipher(bytes.Repeat([]byte{8}, kekLen))
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(scratch, "tree-link.sealed")
	if err := os.Symlink(sealed, link); err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(scratch, "tree-plain.sealed")
	seamWrite(t, plain, "a tree in the clear", 0o600)
	elsewhereTree, elsewhere := seal(t.TempDir())
	belowTree, below := seal(filepath.Join(scratch, "below"))
	altered := tree
	altered.SHA256 = sha256hex([]byte("another tree"))
	shorter := tree
	shorter.SizeBytes--
	renamed := tree
	renamed.ID = "data-other"
	for _, c2 := range []struct {
		name   string
		cipher *KeyCipher
		tree   Tree
		path   string
	}{
		{"outside the scratch directory", c, elsewhereTree, elsewhere},
		{"below the scratch directory", c, belowTree, below},
		{"a relative path out of it", c, tree, filepath.Join(scratch, "..", filepath.Base(scratch), "..", filepath.Base(elsewhere))},
		{"a link to the sealed file", c, tree, link},
		{"a file in the clear", c, tree, plain},
		{"another KEK", other, tree, sealed},
		{"a digest it does not have", c, altered, sealed},
		{"a size it does not have", c, shorter, sealed},
		{"a tree whose shape is refused", c, renamed, sealed},
		{"no KEK", nil, tree, sealed},
	} {
		if p, err := NewPackedTree(c2.cipher, c2.tree, c2.path, scratch, nil); err == nil {
			p.Remove()
			t.Errorf("%s: taken", c2.name)
		}
	}
	// A refusal removes nothing: the caller owns the file it made.
	if _, err := os.Stat(sealed); err != nil {
		t.Fatalf("a refused tree's file was removed: %v", err)
	}
}

func TestExportedKEKSealsWhatTheCipherOpensAndIsTheCallersToWipe(t *testing.T) {
	c, err := NewPassphraseCipher([]byte("a backup passphrase"))
	if err != nil {
		t.Fatal(err)
	}
	kek, params := c.ExportKEK()
	if params != c.Params() || len(kek) != kekLen {
		t.Fatalf("exported %d bytes and %+v, want %d and %+v", len(kek), params, kekLen, c.Params())
	}
	child, err := ImportKEK(kek, params)
	if err != nil {
		t.Fatal(err)
	}
	// The export is a copy: wiping it, as the caller must, changes neither cipher.
	clear(kek)
	sealed, err := child.Seal([]byte("a sealed key"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := c.Open(sealed); err != nil || string(got) != "a sealed key" {
		t.Fatalf("the cipher opens the child's seal as %q, %v", got, err)
	}
	if child.Params() != params {
		t.Fatalf("the child's parameters = %+v, want %+v", child.Params(), params)
	}
	child.Wipe()
	if _, err := child.Seal([]byte("after")); err == nil {
		t.Fatal("a wiped cipher still seals")
	}
	if _, err := c.Seal([]byte("the parent's")); err != nil {
		t.Fatalf("wiping the child's cipher broke the parent's: %v", err)
	}
	for _, bad := range []struct {
		name string
		kek  []byte
		p    KDFParams
	}{
		{"a short key", make([]byte, kekLen-1), params},
		{"another AEAD", make([]byte, kekLen), KDFParams{KDF: kdfRaw, AEAD: "chacha20-poly1305"}},
		{"an unknown KDF", make([]byte, kekLen), KDFParams{KDF: "scrypt", AEAD: aeadAESGCM}},
	} {
		if _, err := ImportKEK(bad.kek, bad.p); err == nil {
			t.Errorf("%s: imported", bad.name)
		}
	}
}

// A source's Substitute and the values it masks are no part of the source a child is handed as
// JSON. Packing into a caller's file (the engine's child) applies a Substitute only with a
// scratch folder for its copies, refuses one without, and refuses values to mask with nothing
// to mask them: never a tree sealed without its mask. What the Substitute left out comes back.
func TestPackTreeToAppliesASubstituteOnlyWithAScratch(t *testing.T) {
	c := seamCipher(t)
	src := TreeSource{Kind: TreeKindData, Name: "accounts", Path: t.TempDir()}
	seamWrite(t, filepath.Join(src.Path, "tool", "settings.json"), "a stored value", 0o600)
	asked := false
	src.Substitute = func(string, *os.Root, string, *os.File, string) (TreeSubstitute, error) {
		asked = true
		return TreeSubstitute{Omit: true, Reason: "a file the mask cannot prove"}, nil
	}
	src.MaskValues = [][]byte{[]byte("a stored value")}
	b, err := json.Marshal(src)
	if err != nil {
		t.Fatalf("the source a child is handed does not encode: %v", err)
	}
	var fields map[string]any
	if err := json.Unmarshal(b, &fields); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields["path"]; len(fields) != 3 || !ok || fields["kind"] != TreeKindData || fields["name"] != "accounts" {
		t.Errorf("the source a child is handed is %s, want only its kind, name and path", b)
	}
	var out bytes.Buffer
	if _, _, err := PackTreeTo(c, src, &out, ""); err == nil {
		t.Fatal("PackTreeTo sealed a tree whose substitute has no scratch folder")
	}
	if asked || out.Len() != 0 {
		t.Errorf("PackTreeTo read the tree before refusing (substitute asked %v, %d bytes sealed)", asked, out.Len())
	}
	unmasked := src
	unmasked.Substitute = nil
	if _, _, err := PackTreeTo(c, unmasked, &out, t.TempDir()); err == nil || out.Len() != 0 {
		t.Fatal("PackTreeTo sealed a tree with values to mask and nothing to mask them")
	}
	if _, err := PackTree(c, unmasked, t.TempDir()); err == nil {
		t.Fatal("PackTree sealed a tree with values to mask and nothing to mask them")
	}
	_, left, err := PackTreeTo(c, src, &out, t.TempDir())
	if err != nil || !asked {
		t.Fatalf("PackTreeTo with a scratch folder: %v (substitute asked %v)", err, asked)
	}
	if len(left) != 1 || left[0].Reason != "a file the mask cannot prove" || filepath.Base(left[0].Path) != "settings.json" {
		t.Fatalf("what the substitute left out: %+v", left)
	}
}

// The values a tree is masked of live only while the backup packs: CollectTreesWith wipes them
// once every tree is packed, a tree the host does not have included.
func TestCollectTreesWithWipesTheValuesToMask(t *testing.T) {
	c := seamCipher(t)
	value, gone := []byte("a stored value"), []byte("another stored value")
	present := TreeSource{Kind: TreeKindData, Name: "accounts", Path: t.TempDir(), MaskValues: [][]byte{value}}
	absent := TreeSource{Kind: TreeKindData, Name: "tools", Path: filepath.Join(t.TempDir(), "none"), MaskValues: [][]byte{gone}}
	pack := func(c *KeyCipher, src TreeSource, scratch string) (*PackedTree, error) {
		src.MaskValues = nil // a packer hands them to the process that packs the tree
		return PackTree(c, src, scratch)
	}
	packed, _, err := CollectTreesWith(c, []TreeSource{present, absent}, t.TempDir(), pack)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range packed {
		p.Remove()
	}
	if !bytes.Equal(value, make([]byte, len(value))) || !bytes.Equal(gone, make([]byte, len(gone))) {
		t.Fatal("the values to mask outlive the backup's packing")
	}
}

// What a child names as left out is a file of the tree it packed, with a reason: anything else
// refuses the sealed tree.
func TestNewPackedTreeTakesOnlyFilesOfTheTreeAsLeftOut(t *testing.T) {
	c := seamCipher(t)
	scratch := t.TempDir()
	src := TreeSource{Kind: TreeKindData, Name: "accounts", Path: t.TempDir()}
	seamWrite(t, filepath.Join(src.Path, "tool", "store.db"), "a store", 0o600)
	f, err := os.CreateTemp(scratch, "tree-*.sealed")
	if err != nil {
		t.Fatal(err)
	}
	tree, _, err := PackTreeTo(c, src, f, "")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		t.Fatal(err)
	}
	inside := NotIncluded{Kind: TreeKindData, Name: "accounts", Path: filepath.Join(src.Path, "tool", "store.db"), Reason: "could not be settled"}
	for _, bad := range []NotIncluded{
		{Kind: TreeKindData, Name: "accounts", Path: "/etc/shadow", Reason: "outside"},
		{Kind: TreeKindData, Name: "accounts", Path: filepath.Join(src.Path, "..", "other"), Reason: "above"},
		{Kind: TreeKindData, Name: "tools", Path: inside.Path, Reason: "another tree"},
		{Kind: TreeKindData, Name: "accounts", Path: inside.Path},
	} {
		if p, err := NewPackedTree(c, tree, f.Name(), scratch, []NotIncluded{bad}); err == nil {
			p.Remove()
			t.Errorf("taken with %+v left out", bad)
		}
	}
	p, err := NewPackedTree(c, tree, f.Name(), scratch, []NotIncluded{inside})
	if err != nil {
		t.Fatalf("a file of the tree left out with a reason: %v", err)
	}
	defer p.Remove()
	if len(p.left) != 1 || p.left[0] != inside {
		t.Fatalf("the packed tree keeps %+v as left out", p.left)
	}
}
