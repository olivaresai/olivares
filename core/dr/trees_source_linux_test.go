// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package dr

import (
	"archive/tar"
	"encoding/binary"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// The numbers the Debian 13 packages gave the service account: 1.0.0 and 1.0.1, and 1.0.2 on.
var (
	oldServer = TreeAccount{UID: 999, GID: 989}
	newServer = TreeAccount{UID: 987, GID: 987}
)

// aclUser and aclGroup name an account or a group in a POSIX ACL with read and write.
func aclUser(id int) [3]uint32  { return [3]uint32{posixACLUser, 6, uint32(id)} }
func aclGroup(id int) [3]uint32 { return [3]uint32{posixACLGroup, 6, uint32(id)} }

// posixACL is the extended attribute of an ACL: the owner's, the group's, the mask's and the
// others' entries, and named between them, in the kernel's order.
func posixACL(named ...[3]uint32) []byte {
	const anyone = 0xffffffff
	entries := append([][3]uint32{{0x01, 6, anyone}}, named...)
	entries = append(entries, [3]uint32{0x04, 4, anyone}, [3]uint32{0x10, 6, anyone}, [3]uint32{0x20, 0, anyone})
	out := binary.LittleEndian.AppendUint32(nil, posixACLVersion)
	for _, e := range entries {
		out = binary.LittleEndian.AppendUint16(out, uint16(e[0]))
		out = binary.LittleEndian.AppendUint16(out, uint16(e[1]))
		out = binary.LittleEndian.AppendUint32(out, e[2])
	}
	return out
}

// sourceBundle packs sources as the server old took them: every entry is old's, but the paths in
// other. acls are the entries' access ACLs, and a folder's its default ACL. It returns the opened bundle and its manifest.
func sourceBundle(t *testing.T, c *KeyCipher, old TreeAccount, other map[string]TreeAccount, acls map[string][]byte, sources ...TreeSource) (string, *Manifest) {
	t.Helper()
	inode := func(path string) uint64 {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info.Sys().(*syscall.Stat_t).Ino
	}
	owners, records := map[uint64]TreeAccount{}, map[uint64][]byte{}
	for path, a := range other {
		owners[inode(path)] = a
	}
	for path, acl := range acls {
		records[inode(path)] = acl
	}
	prev := treeFileInfoHeader
	defer func() { treeFileInfoHeader = prev }()
	treeFileInfoHeader = func(info fs.FileInfo, link string) (*tar.Header, error) {
		hdr, err := prev(info, link)
		if err != nil {
			return nil, err
		}
		ino := info.Sys().(*syscall.Stat_t).Ino
		a, ok := owners[ino]
		if !ok {
			a = old
		}
		hdr.Uid, hdr.Gid = a.UID, a.GID
		if acl, ok := records[ino]; ok {
			attr := aclAttributes[0]
			if info.IsDir() {
				attr = aclAttributes[1]
			}
			hdr.PAXRecords = map[string]string{aclRecordPrefix + attr: string(acl)}
		}
		return hdr, nil
	}
	work := t.TempDir()
	if err := os.MkdirAll(filepath.Join(work, treeMemberDir), 0o700); err != nil {
		t.Fatal(err)
	}
	m := &Manifest{}
	for _, src := range sources {
		packed, err := PackTree(c, src, t.TempDir())
		if err != nil {
			t.Fatalf("pack %s: %v", src.Path, err)
		}
		if err := os.Rename(packed.sealed, filepath.Join(work, packed.Tree.Member)); err != nil {
			t.Fatal(err)
		}
		m.Trees = append(m.Trees, packed.Tree)
	}
	return work, m
}

// restoreByRoot makes the restores of t run as root's do, with no change of an owner or of an ACL.
func restoreByRoot(t *testing.T) {
	t.Helper()
	asRoot(t, func(string, *os.File, int, int) error { return nil })
	prevACL := treeWriteACL
	t.Cleanup(func() { treeWriteACL = prevACL })
	treeWriteACL = func(*os.File, string, []byte) error { return nil }
}

// A registered folder outside the data directory, restored on a server whose service account has
// other numbers: what the account owned where the backup was taken is the account's here, its ACL
// entries name it here, and everything another account or root owned keeps its number.
func TestARegisteredFolderGoesToTheServiceAccountOfAnotherServer(t *testing.T) {
	c := seamCipher(t)
	src := t.TempDir()
	data := filepath.Join(src, "var", "lib", "olivares")
	folder := filepath.Join(src, "srv", "platform-api")
	seamWrite(t, filepath.Join(data, "tools", "claude"), "#!/bin/sh\n", 0o755)
	for _, name := range []string{"shared.md", "person.md", "persons-in-group.md", "root.md", "acl.md", "acl-both.md", "taken.md"} {
		seamWrite(t, filepath.Join(folder, name), name, 0o640)
	}
	if err := os.Symlink("shared.md", filepath.Join(folder, "link")); err != nil {
		t.Fatal(err)
	}
	in := func(name string) string { return filepath.Join(folder, name) }
	work, m := sourceBundle(t, c, oldServer, map[string]TreeAccount{
		in("person.md"):           {UID: 1001, GID: 1001},
		in("persons-in-group.md"): {UID: 1001, GID: 989},
		in("root.md"):             {UID: 0, GID: 0},
		in("acl.md"):              {UID: 1001, GID: 1001},
		in("acl-both.md"):         {UID: 1001, GID: 1001},
		in("taken.md"):            {UID: 987, GID: 1001},
	}, map[string][]byte{
		in("acl.md"):      posixACL(aclUser(999), aclUser(1002), aclGroup(989), aclGroup(1002)),
		in("acl-both.md"): posixACL(aclUser(987), aclUser(999)),
	}, TreeSource{Kind: TreeKindData, Name: "tools", Path: filepath.Join(data, "tools")},
		TreeSource{Kind: TreeKindFolder, Name: "platform-api", Path: folder})

	from, err := SourceAccount(c, work, m, []string{"tools"})
	if err != nil || from != oldServer {
		t.Fatalf("the bundle's service account = %+v, %v, want %+v", from, err, oldServer)
	}

	restoreByRoot(t)
	restore := func(t *testing.T, to TreeAccount) (map[string]TreeAccount, map[string]string, TreeRestoreReport) {
		t.Helper()
		dest := filepath.Join(t.TempDir(), "platform-api")
		given, acls := map[string]TreeAccount{}, map[string]string{}
		name := func(path string) string {
			rel, err := filepath.Rel(dest, path)
			if err != nil {
				t.Fatal(err)
			}
			return rel
		}
		asRoot(t, func(path string, _ *os.File, uid, gid int) error {
			given[name(path)] = TreeAccount{UID: uid, GID: gid}
			return nil
		})
		treeWriteACL = func(f *os.File, _ string, value []byte) error {
			acls[name(f.Name())] = string(value)
			return nil
		}
		rep, err := RestoreTrees(c, work, []TreeTarget{{Tree: m.Trees[1], Dest: dest, Account: &to, Source: &from}})
		if err != nil {
			t.Fatal(err)
		}
		return given, acls, rep
	}
	taken := func(rep TreeRestoreReport) string { return strings.Join(rep.OwnerTakenAt, " ") }
	recorded := map[string]TreeAccount{
		".": oldServer, "shared.md": oldServer, "link": oldServer,
		"person.md": {UID: 1001, GID: 1001}, "persons-in-group.md": {UID: 1001, GID: 989}, "root.md": {},
		"acl.md": {UID: 1001, GID: 1001}, "acl-both.md": {UID: 1001, GID: 1001}, "taken.md": {UID: 987, GID: 1001},
	}

	t.Run("another number here", func(t *testing.T) {
		given, acls, rep := restore(t, newServer)
		want := maps.Clone(recorded)
		want["."], want["shared.md"], want["link"] = newServer, newServer, newServer
		want["persons-in-group.md"] = TreeAccount{UID: 1001, GID: 987}
		if !maps.Equal(given, want) {
			t.Errorf("owners given:\n %v\nwant:\n %v", given, want)
		}
		if acls["acl.md"] != string(posixACL(aclUser(987), aclUser(1002), aclGroup(987), aclGroup(1002))) {
			t.Errorf("acl.md: ACL %x: the entries of the service account must name 987, the others stay", acls["acl.md"])
		}
		if acls["acl-both.md"] != string(posixACL(aclUser(987))) {
			t.Errorf("acl-both.md: ACL %x, want one entry for 987", acls["acl-both.md"])
		}
		if rep.OwnerMapped != 4 || rep.OwnerKept != 6 || rep.OwnerTaken != 1 {
			t.Errorf("reported %d given, %d kept, %d with this account's number, want 4, 6, 1", rep.OwnerMapped, rep.OwnerKept, rep.OwnerTaken)
		}
		if !strings.HasSuffix(rep.OwnerMappedAt, "/link") || !strings.HasSuffix(taken(rep), "/taken.md") {
			t.Errorf("reported %q as an entry given and %q as one with this account's number", rep.OwnerMappedAt, taken(rep))
		}
	})
	t.Run("the same number here", func(t *testing.T) {
		given, acls, _ := restore(t, oldServer)
		if !maps.Equal(given, recorded) {
			t.Errorf("owners given:\n %v\nwant them as recorded:\n %v", given, recorded)
		}
		if acls["acl.md"] != string(posixACL(aclUser(999), aclUser(1002), aclGroup(989), aclGroup(1002))) {
			t.Errorf("acl.md: ACL %x changed", acls["acl.md"])
		}
	})
}

// Another account's number where the backup was taken can be the service account's here. The restore
// names every entry that number lets the account into, as its owner, its group or a name in its ACL,
// and again on every run, for as long as the entry is so.
func TestARestoreNamesWhatAnotherAccountsNumberGivesTheServiceAccount(t *testing.T) {
	c := seamCipher(t)
	src := t.TempDir()
	account := TreeAccount{UID: os.Geteuid(), GID: os.Getegid()}
	if account.UID == 0 {
		account = newServer
	}
	folder := filepath.Join(src, "srv", "team")
	names := []string{"group.csv", "own.csv", "owned.md", "payroll.csv", "nothing.csv", "shared.md"}
	for _, name := range names {
		seamWrite(t, filepath.Join(folder, name), name, 0o600)
	}
	if err := os.Mkdir(filepath.Join(folder, "drop"), 0o700); err != nil {
		t.Fatal(err)
	}
	in := func(name string) string { return filepath.Join(folder, name) }
	alice := TreeAccount{UID: 100001, GID: 100001}
	none := aclUser(account.UID)
	none[1] = 0
	work, m := sourceBundle(t, c, oldServer, map[string]TreeAccount{
		in("drop"): alice, in("group.csv"): alice, in("own.csv"): alice, in("payroll.csv"): alice, in("nothing.csv"): alice,
		in("owned.md"): account,
	}, map[string][]byte{
		in("drop"):        posixACL(aclUser(account.UID)),
		in("group.csv"):   posixACL(aclGroup(account.GID)),
		in("own.csv"):     posixACL(aclUser(account.UID), aclUser(oldServer.UID)),
		in("owned.md"):    posixACL(aclUser(account.UID)),
		in("payroll.csv"): posixACL(aclUser(account.UID)),
		in("nothing.csv"): posixACL(none),
	}, TreeSource{Kind: TreeKindFolder, Name: "team", Path: folder})

	restoreByRoot(t)
	dest := filepath.Join(t.TempDir(), "team")
	restore := func(from TreeAccount) TreeRestoreReport {
		t.Helper()
		rep, err := RestoreTrees(c, work, []TreeTarget{{Tree: m.Trees[0], Dest: dest, Account: &account, Source: &from}})
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(rep.OwnerTakenAt)
		return rep
	}
	want := []string{filepath.Join(dest, "drop"), filepath.Join(dest, "group.csv"), filepath.Join(dest, "owned.md"), filepath.Join(dest, "payroll.csv")}
	if rep := restore(oldServer); rep.OwnerTaken != 4 || !slices.Equal(rep.OwnerTakenAt, want) || rep.OwnerMapped != 2 {
		t.Errorf("reported %d, %q with the account's number and %d given to it, want 4, %q and 2", rep.OwnerTaken, rep.OwnerTakenAt, rep.OwnerMapped, want)
	}
	for _, name := range append(names, ".") {
		if err := os.Chown(filepath.Join(dest, name), account.UID, account.GID); err != nil {
			t.Fatal(err)
		}
	}
	if rep := restore(oldServer); rep.OwnerTaken != 4 || !slices.Equal(rep.OwnerTakenAt, want) || rep.OwnerMapped != 0 {
		t.Errorf("a second run reported %d, %q with the account's number and %d given to it, want 4, %q and 0", rep.OwnerTaken, rep.OwnerTakenAt, rep.OwnerMapped, want)
	}
	// Where the bundle does not say the account's number, no number is known to be another's.
	if rep := restore(TreeAccount{UID: UnknownID, GID: UnknownID}); rep.OwnerTaken != 0 {
		t.Errorf("a bundle that does not say the account's numbers: reported %q as another account's", rep.OwnerTakenAt)
	}
}

// A folder registered inside another one is in two trees of the backup: an entry of it is named once,
// also on a run that finds the folders there.
func TestAnEntryOfTwoRegisteredFoldersIsNamedOnce(t *testing.T) {
	c := seamCipher(t)
	folder := filepath.Join(t.TempDir(), "srv", "team")
	inner := filepath.Join(folder, "inner")
	seamWrite(t, filepath.Join(inner, "taken.md"), "another account's", 0o640)
	other := TreeAccount{UID: newServer.UID, GID: 100001}
	work, m := sourceBundle(t, c, oldServer, map[string]TreeAccount{inner: other, filepath.Join(inner, "taken.md"): other}, nil,
		TreeSource{Kind: TreeKindFolder, Name: "team", Path: folder}, TreeSource{Kind: TreeKindFolder, Name: "inner", Path: inner})
	restoreByRoot(t)
	dest := filepath.Join(t.TempDir(), "team")
	want := []string{filepath.Join(dest, "inner", "taken.md"), filepath.Join(dest, "inner")}
	for _, run := range []string{"first", "second"} {
		rep, err := RestoreTrees(c, work, []TreeTarget{
			{Tree: m.Trees[0], Dest: dest, Account: &newServer, Source: &oldServer},
			{Tree: m.Trees[1], Dest: filepath.Join(dest, "inner"), Account: &newServer, Source: &oldServer},
		})
		if err != nil {
			t.Fatal(err)
		}
		if rep.OwnerTaken != 2 || !slices.Equal(rep.OwnerTakenAt, want) {
			t.Errorf("the %s run reported %d, %q with this account's number, want %q", run, rep.OwnerTaken, rep.OwnerTakenAt, want)
		}
	}
}

// In a registered folder, nothing of root's is given to the service account, and nothing to root.
func TestARestoreMapsNoNumberFromOrToRoot(t *testing.T) {
	for name, tc := range map[string]struct {
		account, source, in, want TreeAccount
	}{
		"a source read as root":      {newServer, TreeAccount{}, TreeAccount{}, TreeAccount{}},
		"an account in root's group": {TreeAccount{UID: 987}, oldServer, oldServer, TreeAccount{UID: 987, GID: 989}},
		"root's account":             {TreeAccount{}, oldServer, oldServer, oldServer},
	} {
		tg := TreeTarget{Account: &tc.account, Source: &tc.source}
		hdr := &tar.Header{Uid: tc.in.UID, Gid: tc.in.GID}
		if uid, gid := tg.owner(hdr, hdr); uid != tc.want.UID || gid != tc.want.GID {
			t.Errorf("%s: %+v goes to %d:%d, want %+v", name, tc.in, uid, gid, tc.want)
		}
	}
}

// A folder the restore makes above a registered folder is counted as the folder's entries are when its
// recorded number, another account's there, is the service account's here.
func TestAFolderMadeAboveNamesWhatAnotherAccountsNumberGives(t *testing.T) {
	c := seamCipher(t)
	base := t.TempDir()
	folder := filepath.Join(base, "srv", "team", "project")
	seamWrite(t, filepath.Join(folder, "plan.md"), "a plan", 0o640)
	work, m := sourceBundle(t, c, oldServer, nil, nil, TreeSource{Kind: TreeKindFolder, Name: "project", Path: folder})
	tree := m.Trees[0]
	n := len(tree.Parents)
	tree.Parents[n-2].UID, tree.Parents[n-2].GID = oldServer.UID, oldServer.GID
	tree.Parents[n-1].UID, tree.Parents[n-1].GID = newServer.UID, 100001
	if err := os.RemoveAll(filepath.Join(base, "srv")); err != nil {
		t.Fatal(err)
	}
	restoreByRoot(t)
	rep, err := RestoreTrees(c, work, []TreeTarget{{Tree: tree, Dest: folder, Account: &newServer, Source: &oldServer}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{filepath.Join(base, "srv", "team")}; rep.OwnerTaken != 1 || !slices.Equal(rep.OwnerTakenAt, want) {
		t.Errorf("reported %d, %q with this account's number, want %q", rep.OwnerTaken, rep.OwnerTakenAt, want)
	}
	if made := rep.ParentsMade; len(made) != 2 || !made[0].OwnerMapped || made[1].OwnerMapped {
		t.Errorf("the folders made above: %+v, want the first given to this server's account and the second as recorded", made)
	}
}

// A restore writes the entries the bundle holds and walks no directory: a file it does not hold,
// in the folder before, keeps its owner, and nothing is set through a link, whether the bundle
// holds the link or the folder has one where the bundle holds a directory.
func TestARestoreGivesNothingOutsideTheBundlesEntries(t *testing.T) {
	c := seamCipher(t)
	src, outside := t.TempDir(), t.TempDir()
	folder := filepath.Join(src, "srv", "platform-api")
	seamWrite(t, filepath.Join(folder, "docs", "plan.md"), "plan", 0o640)
	seamWrite(t, filepath.Join(outside, "shadow"), "root's", 0o600)
	if err := os.Symlink(outside, filepath.Join(folder, "leads-out")); err != nil {
		t.Fatal(err)
	}
	work, m := sourceBundle(t, c, oldServer, nil, nil, TreeSource{Kind: TreeKindFolder, Name: "platform-api", Path: folder})
	restoreByRoot(t)
	var given []string
	asRoot(t, func(path string, _ *os.File, _, _ int) error { given = append(given, path); return nil })

	dest := filepath.Join(t.TempDir(), "platform-api")
	seamWrite(t, filepath.Join(dest, "mounted", "another-filesystems.md"), "kept", 0o600)
	tg := TreeTarget{Tree: m.Trees[0], Dest: dest, Account: &newServer, Source: &oldServer}
	if _, err := RestoreTrees(c, work, []TreeTarget{tg}); err != nil {
		t.Fatal(err)
	}
	slices.Sort(given)
	if want := []string{dest, filepath.Join(dest, "docs"), filepath.Join(dest, "docs", "plan.md"), filepath.Join(dest, "leads-out")}; !slices.Equal(given, want) {
		t.Errorf("the restore set the owner of %q, want the bundle's entries %q", given, want)
	}

	if err := os.Chmod(outside, 0o711); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(t.TempDir(), "platform-api")
	if err := os.MkdirAll(linked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(linked, "docs")); err != nil {
		t.Fatal(err)
	}
	tg.Dest = linked
	if _, err := RestoreTrees(c, work, []TreeTarget{tg}); err == nil || !strings.Contains(err.Error(), "docs is not a plain directory") {
		t.Errorf("a restore over a link where the bundle holds a directory: %v, want it refused", err)
	}
	if info, err := os.Stat(outside); err != nil || info.Mode().Perm() != 0o711 {
		t.Errorf("the directory the link leads to has mode %v, %v, want 0711 as before", info.Mode().Perm(), err)
	}
}

// The service account of the server a backup was taken on comes from what the bundle records of its
// data directory, never from a registered folder's own owner; root is not taken for it, and what
// the bundle does not say, or says in two ways, is unknown.
func TestSourceAccountReadsTheDataDirectorysOwner(t *testing.T) {
	c := seamCipher(t)
	src := t.TempDir()
	data := filepath.Join(src, "olivares")
	tools, accounts, units := filepath.Join(data, "tools"), filepath.Join(data, "accounts"), filepath.Join(src, "scratch", "netfolders")
	for _, dir := range []string{tools, accounts, units, filepath.Join(src, "srv"), filepath.Join(data, "files")} {
		seamWrite(t, filepath.Join(dir, "f"), "f", 0o600)
	}
	toolsTree := TreeSource{Kind: TreeKindData, Name: "tools", Path: tools}
	accountsTree := TreeSource{Kind: TreeKindData, Name: "accounts", Path: accounts}
	unitsTree := TreeSource{Kind: TreeKindData, Name: "netfolders", Path: units}
	folder := TreeSource{Kind: TreeKindFolder, Name: "srv", Path: filepath.Join(src, "srv")}
	personal := TreeSource{Kind: TreeKindFolder, Name: "mine", Path: filepath.Join(data, "files")}
	unknown := TreeAccount{UID: UnknownID, GID: UnknownID}
	for _, tc := range []struct {
		name    string
		other   map[string]TreeAccount
		sources []TreeSource
		above   *TreeAccount // the owner recorded for the data directory above the personal folder
		want    TreeAccount
	}{
		{"its subtrees", nil, []TreeSource{toolsTree, accountsTree, folder}, nil, oldServer},
		{"one of them root's", map[string]TreeAccount{tools: {}}, []TreeSource{toolsTree, accountsTree}, nil, oldServer},
		{"all root's", map[string]TreeAccount{tools: {}}, []TreeSource{toolsTree, folder}, nil, unknown},
		{"only its group root's", map[string]TreeAccount{tools: {UID: 999}}, []TreeSource{toolsTree}, nil, TreeAccount{UID: 999, GID: UnknownID}},
		{"two accounts", map[string]TreeAccount{tools: {UID: 998, GID: 989}}, []TreeSource{toolsTree, accountsTree}, nil, TreeAccount{UID: UnknownID, GID: 989}},
		{"the directory above a personal folder", map[string]TreeAccount{tools: {UID: 998, GID: 998}}, []TreeSource{toolsTree, accountsTree, personal}, &oldServer, oldServer},
		{"a volume root owns", nil, []TreeSource{toolsTree, personal}, &TreeAccount{}, oldServer},
		{"not the network folders' units, which root wrote elsewhere", map[string]TreeAccount{units: {UID: 1001, GID: 1001}}, []TreeSource{unitsTree, toolsTree}, nil, oldServer},
		{"no tree of the data directory", nil, []TreeSource{folder}, nil, unknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work, m := sourceBundle(t, c, oldServer, tc.other, nil, tc.sources...)
			for i := range m.Trees {
				for j := range m.Trees[i].Parents {
					if tc.above != nil && m.Trees[i].Parents[j].Path == data {
						m.Trees[i].Parents[j].UID, m.Trees[i].Parents[j].GID = tc.above.UID, tc.above.GID
					}
				}
			}
			got, err := SourceAccount(c, work, m, []string{"tools", "accounts"})
			if err != nil || got != tc.want {
				t.Fatalf("SourceAccount = %+v, %v, want %+v", got, err, tc.want)
			}
		})
	}
}

// The manifest is JSON: it records a name that is not UTF-8 as another, and may record two as one (recordedName).
// One such file refused the copy of its whole folder, and so did one with a backslash in its name, which is also
// the second byte of many Shift JIS characters.
func TestRestoreFolderCopyTakesNamesThatAreNotUTF8(t *testing.T) {
	c := seamCipher(t)
	dir := t.TempDir()
	bodies := map[string]string{"plain.txt": "a plain name", "caf\xe9.txt": "one", "caf\xe8.txt": "two", "sub\xff/plan\xfe.txt": "in a folder",
		"same\xe9": "the same", "same\xe8": "the same", "\x95\x5c.txt": "a Shift JIS name", `a\b/c\d.txt`: "a backslash of its own"}
	for name, body := range bodies {
		seamWrite(t, filepath.Join(dir, name), body, 0o600)
	}
	tree, work := packTestFolder(t, c, "docs", dir)
	rep, err := RestoreFolderCopy(c, work, asRecorded(t, tree), holdFolder(t, dir), "copy", nil)
	if err != nil || rep.Files != len(bodies) {
		t.Fatalf("report = %+v, %v; want %d files", rep, err, len(bodies))
	}
	for name, body := range bodies {
		wantFile(t, filepath.Join(dir, "copy", name), body)
	}
}
