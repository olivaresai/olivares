// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"bytes"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// entryIn is the entry name of the folder at root, looked at and judged to be kept by rule.
func entryIn(t *testing.T, root, name string, rule recordsRule) *namedEntry {
	t.Helper()
	ws := &resolvedWorkspace{rootReal: root, root: mustHoldRoot(t, root)}
	e, err := ws.entryBelow(name)
	if err == nil {
		err = e.look()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.close)
	e.rule = rule
	return e
}

// Whatever comes to stand at a name after it was judged is not what was judged: no act
// destroys it, and each one can be asked again.
func TestAnActLeavesWhatItWasNotJudgedFor(t *testing.T) {
	t.Parallel()
	free := recordsRule{judged: true}
	for name, act := range map[string]func(t *testing.T, root string, e *namedEntry) error{
		"remove":           func(_ *testing.T, _ string, e *namedEntry) error { return e.remove(false) },
		"remove recursive": func(_ *testing.T, _ string, e *namedEntry) error { return e.remove(true) },
		"write":            func(_ *testing.T, _ string, e *namedEntry) error { return e.write([]byte("ours"), false) },
		"write a new file": func(_ *testing.T, _ string, e *namedEntry) error { return e.write([]byte("ours"), true) },
		"move onto it": func(t *testing.T, root string, e *namedEntry) error {
			return moveEntry(entryIn(t, root, "from.txt", free), e)
		},
		"move it": func(t *testing.T, root string, e *namedEntry) error {
			return moveEntry(e, entryIn(t, root, "to.txt", free))
		},
		"restore it": func(t *testing.T, root string, e *namedEntry) error {
			staged := filepath.Join(t.TempDir(), "staged")
			fixtureWrite(t, filepath.Dir(staged), "staged", "ours")
			return (&checkpointRestore{root: mustHoldRoot(t, root)}).place(staged, e, false)
		},
	} {
		for _, stood := range []bool{true, false} {
			t.Run(name+map[bool]string{true: "/a file replaced since", false: "/a file made since"}[stood], func(t *testing.T) {
				root := mustEval(t, t.TempDir())
				fixtureWrite(t, root, "from.txt", "from")
				if stood {
					fixtureWrite(t, root, "it.txt", "judged")
				}
				e := entryIn(t, root, "it.txt", free)
				fixtureWrite(t, root, "theirs", "theirs")
				mustNoErr(t, os.Rename(filepath.Join(root, "theirs"), filepath.Join(root, "it.txt")))
				if err := act(t, root, e); err == nil {
					t.Error("the act went on over a file nobody judged")
				}
				wantFile(t, filepath.Join(root, "it.txt"), "theirs")
				wantFile(t, filepath.Join(root, "from.txt"), "from")
				if left, _ := filepath.Glob(filepath.Join(root, ".olivares-*")); len(left) != 0 {
					t.Errorf("left behind: %v", left)
				}
			})
		}
	}
}

// A writer outside the product keeps exchanging, under one name, a file past its retention
// period with one inside it, while each door acts on that name. Whatever the door answers, the
// file inside its period stays in the folder with its bytes.
func TestAFileInsideItsPeriodSurvivesAnExchangeUnderTheAct(t *testing.T) {
	h, admin, _ := syncHoldSetup(t)
	doors := map[string]func(hdr map[string]string, base string) int{
		"delete": func(hdr map[string]string, base string) int {
			return heldEntryRemove(h, admin, hdr, base, "ret/slot", false)
		},
		"delete recursive": func(hdr map[string]string, base string) int {
			return heldEntryRemove(h, admin, hdr, base, "ret/slot", true)
		},
		"write": func(hdr map[string]string, base string) int {
			return heldEntryWriteRaw(h, admin, hdr, base, "ret/slot", "written")
		},
		"move onto it": func(hdr map[string]string, base string) int {
			return heldEntryMove(h, admin, hdr, base, "incoming", "ret/slot")
		},
		"move it out": func(hdr map[string]string, base string) int {
			return heldEntryMove(h, admin, hdr, base, "ret/slot", "out")
		},
	}
	for name, door := range doors {
		t.Run(name, func(t *testing.T) {
			root := mustEval(t, t.TempDir())
			in := func(p string) string { return filepath.Join(root, p) }
			mustNoErr(t, os.MkdirAll(in("ret"), 0o755))
			_, hdr, register := syncHoldTenant(t, h, admin, "exchange")
			base, inner := "/v1/m/sessions/workspaces/"+register(root), register(in("ret"))
			r := h.doJSON(http.MethodPatch, "/v1/m/sessions/workspaces/"+inner, admin, map[string]any{"retention_days": 30}, hdr)
			wantStatus(t, "PATCH retention_days", r.code, http.StatusOK)
			ret, err := os.Open(in("ret"))
			mustNoErr(t, err)
			defer ret.Close()

			past := time.Now().Add(-60 * 24 * time.Hour)
			answers := map[int]int{}
			for i := 0; i < 200 && !t.Failed(); i++ {
				// The round starts with the old file at the name, so the check passes.
				fixtureWrite(t, root, "ret/slot", "old")
				mustNoErr(t, os.Chtimes(in("ret/slot"), past, past))
				fixtureWrite(t, root, "ret/other", "fresh")
				fixtureWrite(t, root, "incoming", "incoming")

				var stop atomic.Bool
				var wg sync.WaitGroup
				wg.Go(func() {
					for !stop.Load() {
						_ = unix.Renameat2(int(ret.Fd()), "slot", int(ret.Fd()), "other", unix.RENAME_EXCHANGE)
						time.Sleep(20 * time.Microsecond)
					}
				})
				answers[door(hdr, base)]++
				stop.Store(true)
				wg.Wait()

				entries, err := os.ReadDir(in("ret"))
				mustNoErr(t, err)
				kept := false
				for _, e := range entries {
					b, err := os.ReadFile(in("ret/" + e.Name()))
					mustNoErr(t, err)
					kept = kept || string(b) == "fresh"
				}
				if !kept {
					t.Errorf("round %d: the file inside its period is gone from the folder; it holds %v", i, entries)
				}
				for _, e := range entries {
					mustNoErr(t, os.Remove(in("ret/"+e.Name())))
				}
				_ = os.Remove(in("out"))
			}
			t.Logf("answers: %v", answers)
		})
	}
}

// A file replaced by a write is still that file: its mode and extended attributes stay, and a
// new one is made as the server makes any file.
func TestAWriteKeepsTheFilesModeAndAttributes(t *testing.T) {
	f := newRawPutFixture(t, 0)
	fixtureWrite(t, f.root, "a.sh", "old")
	at := filepath.Join(f.root, "a.sh")
	mustNoErr(t, os.Chmod(at, 0o750))
	attrs := true
	if err := unix.Setxattr(at, "user.note", []byte("mine"), 0); errors.Is(err, unix.ENOTSUP) {
		attrs = false
	} else {
		mustNoErr(t, err)
	}
	if r := f.put("a.sh", "new", nil); r.code != http.StatusOK {
		t.Fatalf("PUT = %d %s", r.code, r.raw)
	}
	wantFile(t, at, "new")
	st, err := os.Stat(at)
	mustNoErr(t, err)
	if st.Mode().Perm() != 0o750 {
		t.Errorf("mode = %v, want 0750", st.Mode())
	}
	if value := make([]byte, 64); attrs {
		n, err := unix.Getxattr(at, "user.note", value)
		if err != nil || !bytes.Equal(value[:n], []byte("mine")) {
			t.Errorf("user.note = %q, %v; want it kept", value[:max(n, 0)], err)
		}
	}

	// The folder gives new files an ACL (one more user may write); the file that is saved has
	// none, and still has none after.
	acl := []byte{2, 0, 0, 0}
	for _, entry := range [][8]byte{
		{0x01, 0, 7, 0, 0xff, 0xff, 0xff, 0xff}, // the owner
		{0x02, 0, 7, 0, 0x39, 0x30, 0, 0},       // user 12345
		{0x04, 0, 5, 0, 0xff, 0xff, 0xff, 0xff}, // the group
		{0x10, 0, 7, 0, 0xff, 0xff, 0xff, 0xff}, // the mask
		{0x20, 0, 5, 0, 0xff, 0xff, 0xff, 0xff}, // the others
	} {
		acl = append(acl, entry[:]...)
	}
	if err := unix.Setxattr(f.root, "system.posix_acl_default", acl, 0); !errors.Is(err, unix.ENOTSUP) {
		mustNoErr(t, err)
		if r := f.put("a.sh", "newer", nil); r.code != http.StatusOK {
			t.Fatalf("PUT = %d %s", r.code, r.raw)
		}
		if n, err := unix.Getxattr(at, accessACL, make([]byte, 128)); !errors.Is(err, unix.ENODATA) {
			t.Errorf("the saved file has an ACL of %d bytes (%v); want none, as before", n, err)
		}
		if st, err := os.Stat(at); err != nil || st.Mode().Perm() != 0o750 {
			t.Errorf("stat = %+v, %v; want mode 0750", st, err)
		}
		mustNoErr(t, unix.Removexattr(f.root, "system.posix_acl_default"))
	}

	fixtureWrite(t, f.root, "made-here", "x")
	here, err := os.Stat(filepath.Join(f.root, "made-here"))
	mustNoErr(t, err)
	if r := f.put("made-there", "x", nil); r.code != http.StatusOK {
		t.Fatalf("PUT = %d %s", r.code, r.raw)
	}
	there, err := os.Stat(filepath.Join(f.root, "made-there"))
	mustNoErr(t, err)
	if there.Mode() != here.Mode() {
		t.Errorf("a new file's mode = %v, want %v", there.Mode(), here.Mode())
	}
}

// A request that names the version it replaces leaves one written since, in the same file too.
func TestAReplaceOfANamedVersionLeavesALaterOne(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	fixtureWrite(t, root, "a.txt", "old")
	e := entryIn(t, root, "a.txt", recordsRule{judged: true})
	e.exact = true
	at := filepath.Join(root, "a.txt")
	mustNoErr(t, os.WriteFile(at, []byte("written since"), 0o644))
	var refused *versionErr
	if err := e.write([]byte("ours"), false); !errors.As(err, &refused) || refused.status != http.StatusPreconditionFailed {
		t.Errorf("write = %v, want 412", err)
	}
	wantFile(t, at, "written since")
}

// In a folder that takes no new file the engine writes the file as it stands, as it always
// did, unless that would write in another name of it.
func TestAWriteWhereNoFileCanBeMade(t *testing.T) {
	f := newRawPutFixture(t, 0)
	fixtureWrite(t, f.root, "shut/alone", "old")
	fixtureWrite(t, f.root, "shut/linked", "old")
	mustNoErr(t, os.Link(filepath.Join(f.root, "shut/linked"), filepath.Join(f.root, "other-name")))
	mustNoErr(t, os.Chmod(filepath.Join(f.root, "shut"), 0o555))
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(f.root, "shut"), 0o755) })

	if r := f.put("shut/alone", "new", nil); r.code != http.StatusOK {
		t.Errorf("PUT of a file with one name = %d %s, want 200", r.code, r.raw)
	}
	wantFile(t, filepath.Join(f.root, "shut/alone"), "new")

	want, now := http.StatusForbidden, "old"
	if os.Geteuid() == 0 {
		want, now = http.StatusOK, "new" // no folder is closed to root: the file is replaced
	}
	if r := f.put("shut/linked", "new", nil); r.code != want {
		t.Errorf("PUT of a file with two names = %d %s, want %d", r.code, r.raw, want)
	}
	wantFile(t, filepath.Join(f.root, "shut/linked"), now)
	wantFile(t, filepath.Join(f.root, "other-name"), "old")
}

// Where nothing may be deleted from the folder, or only the file itself may be written, the file
// API and an agent write the file that stands and make none beside it. A file with another hard
// link is refused there, so the other name keeps its bytes.
func TestAWriteStaysInTheFileWhereNoRenameIsAllowed(t *testing.T) {
	f := newRawPutFixture(t, 0)
	for name, folder := range map[string]*resolvedWorkspace{
		"a write-without-delete folder":  {mountMode: mountNoDelete},
		"a file allowed, not its folder": {mountMode: mountRW, allowSubpaths: []string{"a.txt", "linked.txt"}},
	} {
		t.Run(name, func(t *testing.T) {
			root := mustEval(t, t.TempDir())
			at := func(name string) string { return filepath.Join(root, name) }
			fixtureWrite(t, root, "a.txt", "the old content")
			fixtureWrite(t, root, "linked.txt", "the old content")
			mustNoErr(t, os.Link(at("linked.txt"), at("other-name")))
			body := map[string]any{"root_path": root, "name": name, "mount_mode": folder.mountMode}
			if folder.allowSubpaths != nil {
				body["allow_subpaths"] = folder.allowSubpaths
			}
			r := f.h.doJSON("POST", "/v1/m/sessions/workspaces", f.admin, body, f.tenant)
			if r.code != http.StatusCreated {
				t.Fatalf("register = %d %s", r.code, r.raw)
			}
			here := f
			here.root, here.ref = root, r.body["workspace_ref"].(string)
			before, err := os.Stat(at("a.txt"))
			mustNoErr(t, err)

			if r := here.put("a.txt", "a save", nil); r.code != http.StatusOK {
				t.Errorf("PUT = %d %s, want 200", r.code, r.raw)
			}
			wantFile(t, at("a.txt"), "a save")
			if r := here.put("linked.txt", "a save", nil); r.code != http.StatusForbidden {
				t.Errorf("PUT of a file with two names = %d %s, want 403", r.code, r.raw)
			}

			scope := newFileScope(root, false, PresetAsk, folder, nil, confine.Mounts{})
			mustNoErr(t, scope.writeFile(at("a.txt"), "an edit", nil))
			wantFile(t, at("a.txt"), "an edit")
			var refused fileRefusal
			if err := scope.writeFile(at("linked.txt"), "an edit", nil); !errors.As(err, &refused) {
				t.Errorf("an agent's write of a file with two names = %v, want a refusal", err)
			}

			wantFile(t, at("linked.txt"), "the old content")
			wantFile(t, at("other-name"), "the old content")
			if after, err := os.Stat(at("a.txt")); err != nil || !os.SameFile(before, after) {
				t.Errorf("the file was replaced by another (%v)", err)
			}
			if left, _ := filepath.Glob(at(".olivares-*")); len(left) != 0 {
				t.Errorf("left behind: %v", left)
			}
		})
	}
}

// failingFile is a file whose disk stops taking data after room bytes, or that fails when
// its data is flushed or its end is cut, once.
type failingFile struct {
	*os.File
	room            int
	syncErr, cutErr error
}

func (f *failingFile) WriteAt(p []byte, off int64) (int, error) {
	if f.room >= 0 && len(p) > f.room {
		n, _ := f.File.WriteAt(p[:f.room], off)
		f.room = -1
		return n, unix.ENOSPC
	}
	return f.File.WriteAt(p, off)
}

func (f *failingFile) Sync() error {
	err := f.syncErr
	f.syncErr = nil
	return err
}

func (f *failingFile) Truncate(size int64) error {
	if err := f.cutErr; err != nil {
		f.cutErr = nil
		return err
	}
	return f.File.Truncate(size)
}

func TestOverwriteInPlacePutsTheOldContentBack(t *testing.T) {
	old := []byte("the old content")
	longer, shorter := strings.Repeat("n", 40), "new"
	for name, tc := range map[string]struct {
		content string
		file    failingFile
		want    error
	}{
		"longer, the disk is full":     {longer, failingFile{room: 20}, unix.ENOSPC},
		"shorter, the disk is full":    {shorter, failingFile{room: 1}, unix.ENOSPC},
		"longer, the flush fails":      {longer, failingFile{room: -1, syncErr: unix.EIO}, unix.EIO},
		"shorter, the cut fails":       {shorter, failingFile{room: -1, cutErr: unix.EIO}, unix.EIO},
		"nothing fails":                {shorter, failingFile{room: -1}, nil},
		"longer, and nothing fails":    {longer, failingFile{room: -1}, nil},
		"empty, and nothing fails":     {"", failingFile{room: -1}, nil},
		"empty, and the flush fails":   {"", failingFile{room: -1, syncErr: unix.EIO}, unix.EIO},
		"the same size, the disk full": {strings.Repeat("s", len(old)), failingFile{room: 3}, unix.ENOSPC},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "a.txt")
			writeFile(t, path, string(old))
			file, err := os.OpenFile(path, os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			tc.file.File = file
			if err := overwriteInPlace(&tc.file, file, int64(len(old)), tc.content); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			want := old
			if tc.want == nil {
				want = []byte(tc.content)
			}
			if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want) {
				t.Fatalf("content = %q (%v), want %q", got, err, want)
			}
		})
	}
}

// A folder's place is told by the mount it was opened through and never by a device number,
// so a Btrfs subvolume, whose files give another device than its mount, is still found where
// a second mount shows it.
func TestAMountOfAPartOfAFolderIsFound(t *testing.T) {
	t.Parallel()
	held := mustEval(t, t.TempDir())
	dir, err := os.Open(held)
	mustNoErr(t, err)
	defer dir.Close()
	id, err := mountID(dir)
	mustNoErr(t, err)
	mounts := mountTable{
		id:  {dev: "0:30", root: "/@srv", point: filepath.Dir(held)},
		"x": {dev: "0:30", root: "/@srv/" + filepath.Base(held) + "/sub", point: "/elsewhere/part"},
		"y": {dev: "0:31", root: "/@srv/" + filepath.Base(held), point: "/other/disk"},
		"z": {dev: "0:30", root: "/@home", point: "/another/part"},
	}
	at, err := mounts.place(dir, held)
	if want := (fsPlace{"0:30", "/@srv/" + filepath.Base(held)}); err != nil || at != want {
		t.Fatalf("place = %+v, %v; want %+v", at, err, want)
	}
	for below, want := range map[string]bool{"/elsewhere": true, "/other": false, "/another": false} {
		if got := mounts.showsBelow(below, at); got != want {
			t.Errorf("a mount below %s shows the folder: %v, want %v", below, got, want)
		}
	}
	part := dirPlace{at: "/elsewhere/part", above: []fileID{{1, 1}}, fs: fsPlace{"0:30", at.path + "/sub"}}
	if folder := (dirPlace{at: held, above: []fileID{{2, 2}}, fs: at}); !part.inside(folder) || folder.inside(part) {
		t.Error("the mounted part is not told as a part of the folder")
	}
	if _, err := (mountTable{}).place(dir, held); err == nil {
		t.Error("a mount the table does not have was given a place")
	}
	if got := unescapeMount(`/a\040b\011c\134040`); got != "/a b\tc\\040" {
		t.Errorf("unescaped = %q", got)
	}
}

// A rewind removes what a turn added and the folders that leaves empty, and no other; what is
// already gone is no failure.
func TestARewindRemovesOnlyTheFoldersItEmpties(t *testing.T) {
	t.Parallel()
	root := mustEval(t, t.TempDir())
	fixtureWrite(t, root, "a/b/added", "x")
	fixtureWrite(t, root, "a/mine", "x")
	r := &checkpointRestore{root: mustHoldRoot(t, root)}
	mustNoErr(t, r.remove(entryIn(t, root, "a/b/added", recordsRule{judged: true})))
	wantGone(t, filepath.Join(root, "a/b"))
	wantFile(t, filepath.Join(root, "a/mine"), "x")
	mustNoErr(t, r.remove(entryIn(t, root, "a/b/added", recordsRule{judged: true})))
}
