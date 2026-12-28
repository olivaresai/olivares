// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// asRecorded is tree as a restore reads it from the manifest.
func asRecorded(t *testing.T, tree Tree) (read Tree) {
	t.Helper()
	raw, err := json.Marshal(tree)
	if err == nil {
		err = json.Unmarshal(raw, &read)
	}
	if err != nil {
		t.Fatal(err)
	}
	return read
}

// A folder may hold names that are not UTF-8. The backup kept them and the manifest, which is JSON,
// recorded others, so the restore refused the whole bundle for a file «the manifest does not list».
// Names the manifest records as one are told apart by what the files hold. A backslash in a name, which is
// also the second byte of many Shift JIS characters, is no separator here.
func TestAFolderWithNamesThatAreNotUTF8IsRestored(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skipf("a filesystem of %s may take no name that is not UTF-8", runtime.GOOS)
	}
	const recorded = "caf\ufffd.txt"
	before := ""
	work, tree := packedStoreTree(t, func(dir string) {
		for name, body := range map[string]string{
			"plain.txt": "a plain name\n", "caf\xe9.txt": "one\n", "caf\xe8.txt": "two\n", recorded: "three, whose name is UTF-8\n",
			"same\xe9": "the same\n", "same\xe8": "the same\n", "sub\xff/plan\xfe.txt": "a folder too\n",
			"\x95\x5c.txt": "a Shift JIS name\n", `a\b.txt`: "a backslash of its own\n", `my\x2ddocs/a\b/c.txt`: "in folders\n",
		} {
			seamWrite(t, filepath.Join(dir, name), body, 0o600)
		}
		if err := os.Symlink("caf\xe9.txt", filepath.Join(dir, "latest\xe9")); err != nil {
			t.Fatal(err)
		}
		before = treeState(t, dir)
	})
	tree = asRecorded(t, tree)
	named := func(f TreeFile) bool { return f.Path == recorded }
	first := slices.IndexFunc(tree.Files, named)
	if first < 0 || !slices.ContainsFunc(tree.Files[first+1:], named) {
		t.Fatalf("the manifest records no two names as one: %+v", tree.Files)
	}
	for _, keep := range []string{"", ".pre-restore-test"} {
		dest := filepath.Join(t.TempDir(), "docs")
		rep, err := RestoreTree(seamCipher(t), work, TreeTarget{Tree: tree, Dest: dest, Keep: keep})
		if err != nil {
			t.Fatal(err)
		}
		if after := treeState(t, dest); after != before || rep.Files != 10 {
			t.Errorf("the restore of %d files gives\n%q\nwant\n%q", rep.Files, after, before)
		}
		slices.Reverse(tree.Files) // the second time, the manifest has them in another order than the tar
	}

	// What the manifest does not vouch for is still refused, under a name it records more than once.
	for name, change := range map[string]func(files []TreeFile) []TreeFile{
		"another digest": func(files []TreeFile) []TreeFile {
			files[first].SHA256 = strings.Repeat("0", 64)
			return files
		},
		"one fewer": func(files []TreeFile) []TreeFile { return slices.Delete(files, first, first+1) },
		"one more":  func(files []TreeFile) []TreeFile { return append(files, files[first]) },
	} {
		altered := tree
		altered.Files = change(slices.Clone(tree.Files))
		if _, err := RestoreTree(seamCipher(t), work, TreeTarget{Tree: altered, Dest: filepath.Join(t.TempDir(), "docs")}); err == nil {
			t.Errorf("%s: the restore took a file the manifest does not vouch for", name)
		}
	}
}

// An entry of a sealed tree has the name of a file, which may hold a backslash; a member of the bundle has
// not (TestSafeJoinP27). Neither leaves the folder it goes to.
func TestATreeEntryMayHoldABackslash(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{`a\b.txt`, "\x95\x5c.txt", `my\x2ddocs/a\b`, `..\up.txt`} {
		got, err := joinTreeEntry(root, name)
		if os.PathSeparator == '\\' {
			if err == nil {
				t.Errorf("%q names a folder here, and is taken for %q", name, got)
			}
		} else if err != nil || got != root+"/"+name {
			t.Errorf("%q is %q, %v", name, got, err)
		}
	}
	for _, name := range []string{"", ".", "..", "/etc/passwd", "../up.txt", `a\b/../../up.txt`, "a/./b", "a//b"} {
		if got, err := joinTreeEntry(root, name); err == nil {
			t.Errorf("%q is taken for %q", name, got)
		}
	}
}

func TestPathTextKeepsEveryByte(t *testing.T) {
	paths := []string{"", "/srv/docs/a.txt", "/srv/docs/caf\u00e9.txt", "/srv/docs/caf\ufffd.txt", "/srv/docs/caf\xe9.txt", "/srv/docs/caf\xe8.txt", "\xff"}
	texts := map[string]bool{}
	for _, p := range paths {
		raw, err := json.Marshal(PathText(p))
		if err != nil {
			t.Fatal(err)
		}
		var text string
		if err := json.Unmarshal(raw, &text); err != nil {
			t.Fatal(err)
		}
		if got, err := ParsePathText(text); err != nil || got != p {
			t.Errorf("%q comes back as %q, %v", p, got, err)
		}
		if utf8.ValidString(p) && text != p {
			t.Errorf("%q, which is UTF-8, is written as %q", p, text)
		}
		texts[text] = true
	}
	if len(texts) != len(paths) {
		t.Errorf("%d paths have %d texts", len(paths), len(texts))
	}
	if p, err := ParsePathText(pathBytes + "not base64"); err == nil {
		t.Errorf("a text that is no path is read as %q", p)
	}

	rep := TreeRestoreReport{RootOwned: slices.Clone(paths), Wrote: slices.Clone(paths), Kept: slices.Clone(paths), LinksLeft: slices.Clone(paths),
		OwnerTakenAt: slices.Clone(paths), OwnerMappedAt: "/srv/d\xe9",
		DirModes: []TreeDirMode{{Path: "/srv/d\xe9", Mode: 0o700}}, Dests: []TreeDest{{Dest: "/srv/d\xe9", Real: "/disk/d\xe9"}}}
	text, err := rep.MapPaths(func(p string) (string, error) { return PathText(p), nil })
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rep.Wrote, paths) || rep.DirModes[0].Path != "/srv/d\xe9" || rep.Dests[0].Real != "/disk/d\xe9" {
		t.Error("the report was changed in place")
	}
	raw, err := json.Marshal(text)
	if err != nil {
		t.Fatal(err)
	}
	var read TreeRestoreReport
	if err := json.Unmarshal(raw, &read); err != nil {
		t.Fatal(err)
	}
	if read, err = read.MapPaths(ParsePathText); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(read.RootOwned, paths) || !slices.Equal(read.Wrote, paths) || !slices.Equal(read.Kept, paths) || !slices.Equal(read.DirModes, rep.DirModes) ||
		!slices.Equal(read.LinksLeft, paths) || !slices.Equal(read.Dests, rep.Dests) ||
		!slices.Equal(read.OwnerTakenAt, paths) || read.OwnerMappedAt != rep.OwnerMappedAt {
		t.Errorf("the report comes back as %+v", read)
	}
	if _, err := (TreeRestoreReport{Kept: []string{pathBytes + "not base64"}}).MapPaths(ParsePathText); err == nil {
		t.Error("a report with a text that is no path was read")
	}
}

// withManifest is bundle with its manifest.json as change leaves it.
func withManifest(t *testing.T, bundle []byte, change func([]byte) []byte) []byte {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(bundle))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	tr, tw := tar.NewReader(gz), tar.NewWriter(zw)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if hdr.Name == bundleManifestName {
			body = change(body)
		}
		hdr.Size = int64(len(body))
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(tw.Close(), zw.Close()); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// A server built with Go 1.26 signed, and wrote, a byte that is not UTF-8 in its escaped form, and the
// character U+FFFD as it is. Both are that character once read, so the signature of its own bundle no
// longer matched, and verify and restore refused it as altered or under another key.
func TestAManifestSignedWithEscapedNamesIsAuthentic(t *testing.T) {
	c := testCipher(t, 1)
	const aByte = "@@A-BYTE@@"
	escape := func(b []byte) []byte { return bytes.ReplaceAll(b, []byte(aByte), escapedName) }
	m := &Manifest{Format: ManifestFormat, EngineKind: "postgres", TipMatch: TipAdvisory, Store: StoreSnapshot{Method: MethodPITR, File: "s3://archive/base"},
		NotIncluded: []NotIncluded{{Kind: TreeKindFolder, Name: "docs", Path: "/srv/caf" + aByte + ".txt"}, {Kind: TreeKindFolder, Name: "old", Path: "/srv/caf\ufffd.txt"}}}
	in := BundleInput{Manifest: m, KEK: c.Params(), SealedKeys: map[string][]byte{}}
	if err := AuthenticateBundle(in, c); err != nil {
		t.Fatal(err)
	}
	body, err := manifestBody(m)
	if err != nil {
		t.Fatal(err)
	}
	m.Authentication.Value = bodyMAC(escape(body), c.kek)
	var buf bytes.Buffer
	if err := WriteBundle(&buf, in); err != nil {
		t.Fatal(err)
	}
	verify := func(change func([]byte) []byte, then func(*Manifest)) error {
		work := t.TempDir()
		got, kek, err := ExtractBundle(bytes.NewReader(withManifest(t, buf.Bytes(), change)), work)
		if err != nil {
			t.Fatal(err)
		}
		then(got)
		return VerifyBundleIntegrity(work, got, kek, c, false)
	}
	none := func(*Manifest) {}
	if err := verify(escape, none); err != nil {
		t.Errorf("the bundle as Go 1.26 wrote it: %v", err)
	}
	for name, err := range map[string]error{
		"another name in the bundle": verify(func(b []byte) []byte { return bytes.Replace(escape(b), []byte("/srv/caf"), []byte("/srv/CAF"), 1) }, none),
		"another name once read":     verify(escape, func(m *Manifest) { m.NotIncluded[0].Path = "/srv/other" }),
		"another signature":          verify(escape, func(m *Manifest) { m.Authentication.Value = strings.Repeat("0", 64) }),
		"no signature":               verify(escape, func(m *Manifest) { m.Authentication.Value = "" }),
	} {
		if err == nil || !strings.Contains(err.Error(), "authentication mismatch") {
			t.Errorf("%s: %v, want an authentication mismatch", name, err)
		}
	}
}
