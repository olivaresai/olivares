// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/connectors/gitpublish"
)

// linksApart makes this process stand for an engine SELinux confines, so programs read and make
// the links of a session's folder (held_links.go). What it returns lists the programs started
// since it was last asked, each with the directory it was in and how many arguments it got.
func linksApart(t *testing.T) (started func() []string) {
	t.Helper()
	dir := t.TempDir()
	current, log, bin := filepath.Join(dir, "current"), filepath.Join(dir, "log"), filepath.Join(dir, "bin")
	if err := os.WriteFile(current, []byte("system_u:system_r:olivares_t:s0\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	was := selinuxCurrentAttrFile
	selinuxCurrentAttrFile = current
	t.Cleanup(func() { selinuxCurrentAttrFile = was })
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"readlink", "ln"} {
		program, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		script := fmt.Sprintf("#!/bin/sh\necho \"%s $(pwd -P) $#\" >>'%s'\nexec '%s' \"$@\"\n", name, log, program)
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() []string {
		t.Helper()
		raw, err := os.ReadFile(log)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		if err := os.WriteFile(log, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		return strings.FieldsFunc(string(raw), func(r rune) bool { return r == '\n' })
	}
}

func symlinks(t *testing.T, folder string, links map[string]string) {
	t.Helper()
	for name, to := range links {
		if err := os.Symlink(to, filepath.Join(folder, filepath.FromSlash(name))); err != nil {
			t.Fatal(err)
		}
	}
}

// putLinkBelow puts a link that leads to to at name in the held folder root, as a rewind does at
// a name where it saw nothing.
func putLinkBelow(root *os.Root, name, to string) error {
	e, err := (&resolvedWorkspace{root: root, rootReal: root.Name()}).entryBelow(name)
	if e != nil {
		defer e.close()
	}
	if err != nil {
		return err
	}
	return e.putLink(to)
}

// textsAndLinks is what a folder has: each file's text, and each link as «-> text».
func textsAndLinks(t *testing.T, folder string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(folder, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(folder, p)
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			to, err := os.Readlink(p)
			out[rel] = "-> " + to
			return err
		}
		text, err := os.ReadFile(p)
		out[rel] = string(text)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// A snapshot holds the same links whoever reads them, and one program reads all those of a
// directory.
func TestASnapshotWhoseLinksAProgramReadsIsTheSame(t *testing.T) {
	started := linksApart(t)
	f := newTreeFixture(t)
	f.write("a.txt", "v1\n", 0o644)
	f.write("sub/b.txt", "b\n", 0o644)
	symlinks(t, f.folder, map[string]string{
		"link": "a.txt", "-dash": "a.txt", "sp ace": "sub/b.txt", "nowhere": "does/not/exist", "outside": "/etc/hostname",
		"new\nline": "one\ntwo\n", "sub/up": "../a.txt", "sub/self": "self",
	})
	f.same("the snapshot of a folder with links")
	want := []string{"readlink " + f.folder + " 8", "readlink " + f.folder + "/sub 4"} // -z, -- and the names
	if got := started(); !slices.Equal(got, want) {
		t.Errorf("the programs that read the links = %q, want %q", got, want)
	}
}

// A link that goes away, or becomes a file, between the listing and its read is left out, and
// the others of its directory are kept.
func TestASnapshotLeavesOutALinkThatWentAway(t *testing.T) {
	for name, apart := range map[string]bool{"the engine reads them": false, "a program reads them": true} {
		t.Run(name, func(t *testing.T) {
			if apart {
				linksApart(t)
			}
			f := newTreeFixture(t)
			symlinks(t, f.folder, map[string]string{"gone": "a", "kept": "b", "now-a-file": "c"})
			held, err := holdRunDir(&resolvedWorkspace{}, f.folder)
			if err != nil {
				t.Fatal(err)
			}
			defer held.close()
			watch := &snapshotWatch{wentOn: new(atomic.Int64), step: func(stage, _ string) {
				if stage != "read" {
					return
				}
				for _, name := range []string{"gone", "now-a-file"} {
					if err := os.Remove(filepath.Join(f.folder, name)); err != nil {
						t.Error(err)
					}
				}
				f.write("now-a-file", "c", 0o644)
			}}
			ctx := context.Background()
			tree, err := watchedSnapshot(ctx, f.repo, held, false, watch)
			if err != nil {
				t.Fatal(err)
			}
			got, err := gitOK(ctx, f.repo, "--git-dir="+f.repo, "ls-tree", "-r", tree)
			if want := "120000 blob " + blobID("b") + "\tkept\n"; err != nil || got != want {
				t.Errorf("the snapshot holds %q, %v; want %q", got, err, want)
			}
		})
	}
}

// The program works in the directory the engine holds, whatever its name leads to by then: no
// link of another folder is read, and none is made there.
func TestAProgramReadsAndMakesLinksOnlyInTheHeldFolder(t *testing.T) {
	started := linksApart(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	folder, other := filepath.Join(base, "folder"), filepath.Join(base, "other")
	for _, dir := range []string{filepath.Join(folder, "sub"), filepath.Join(other, "sub")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	symlinks(t, folder, map[string]string{"x": "mine", "sub/x": "mine too"})
	symlinks(t, other, map[string]string{"x": "theirs", "sub/x": "theirs too"})
	root := mustHoldRoot(t, folder)
	ctx := context.Background()

	// The folder's own name leads to the other one: the folder held is still the one read.
	if err := os.Rename(folder, folder+".real"); err != nil {
		t.Fatal(err)
	}
	symlinks(t, base, map[string]string{"folder": "other"})
	for name, want := range map[string]string{"x": "mine", "sub/x": "mine too"} {
		if got, err := readHeldLink(ctx, root, name); err != nil || got != want {
			t.Errorf("the link %s of the held folder = %q, %v; want %q", name, got, err, want)
		}
	}
	if err := putLinkBelow(root, "sub/made", "x"); err != nil {
		t.Errorf("a link made in the held folder = %v", err)
	}
	if to, err := os.Readlink(filepath.Join(folder+".real", "sub", "made")); err != nil || to != "x" {
		t.Errorf("the link made in the held folder leads to %q, %v; want x", to, err)
	}
	if got := started(); len(got) != 3 {
		t.Errorf("%d programs were started, want 3: %q", len(got), got)
	}

	// A directory of the folder is now a link to the other one's: it is not entered.
	if err := os.Rename(filepath.Join(folder+".real", "sub"), filepath.Join(folder+".real", "sub.real")); err != nil {
		t.Fatal(err)
	}
	symlinks(t, folder+".real", map[string]string{"sub": filepath.Join(other, "sub")})
	if got, err := readHeldLink(ctx, root, "sub/x"); err == nil {
		t.Errorf("a link was read in a directory that leads out of the folder: %q", got)
	}
	if err := putLinkBelow(root, "sub/again", "x"); err == nil {
		t.Error("a link was made in a directory that leads out of the folder")
	}
	left, err := os.ReadDir(filepath.Join(other, "sub"))
	if err != nil || len(left) != 1 {
		t.Errorf("the other folder holds %v, %v; want its own link alone", left, err)
	}
}

// Where the program is missing the engine does the step itself, so its error is the kernel's.
func TestTheEngineReadsAndMakesALinkWhenNoProgramCan(t *testing.T) {
	linksApart(t)
	t.Setenv("PATH", t.TempDir())
	root := mustHoldRoot(t, t.TempDir())
	ctx := context.Background()
	if err := putLinkBelow(root, "link", "a.txt"); err != nil {
		t.Fatal(err)
	}
	if to, err := readHeldLink(ctx, root, "link"); err != nil || to != "a.txt" {
		t.Errorf("the link = %q, %v; want a.txt", to, err)
	}
	if err := putLinkBelow(root, "link", "b.txt"); !errors.Is(err, fs.ErrExist) {
		t.Errorf("a link made where one is = %v, want that it exists", err)
	}
	if _, err := readHeldLink(ctx, root, "none"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a link that is not there = %v, want that it does not exist", err)
	}
}

// What stands at a name after the rewind judged it is not what was judged: no link takes its
// place, whoever makes it, and the rewind says so.
func TestALinkPutBackLeavesWhatItWasNotJudgedFor(t *testing.T) {
	for name, apart := range map[string]bool{"the engine makes it": false, "a program makes it": true} {
		for _, stood := range []string{"a file", "a link", "nothing"} {
			t.Run(name+"/"+stood+" was judged", func(t *testing.T) {
				if apart {
					linksApart(t)
				}
				root := mustEval(t, t.TempDir())
				switch stood {
				case "a file":
					fixtureWrite(t, root, "it", "judged")
				case "a link":
					symlinks(t, root, map[string]string{"it": "judged"})
				}
				e := entryIn(t, root, "it", recordsRule{judged: true})
				fixtureWrite(t, root, "theirs", "theirs")
				mustNoErr(t, os.Rename(filepath.Join(root, "theirs"), filepath.Join(root, "it")))
				staged := filepath.Join(t.TempDir(), "staged")
				fixtureWrite(t, filepath.Dir(staged), "staged", "ours")
				if err := (&checkpointRestore{root: mustHoldRoot(t, root)}).place(staged, e, true); err == nil {
					t.Error("the link was put over a file nobody judged")
				}
				wantFile(t, filepath.Join(root, "it"), "theirs")
				if left, _ := filepath.Glob(filepath.Join(root, ".olivares-*")); len(left) != 0 {
					t.Errorf("left behind: %v", left)
				}
			})
		}
	}
}

// A Ship compares what a turn left in the folder with what is there: a link by its text.
func TestAShipComparesALinkByItsText(t *testing.T) {
	for name, apart := range map[string]bool{"the engine reads it": false, "a program reads it": true} {
		t.Run(name, func(t *testing.T) {
			if apart {
				linksApart(t)
			}
			folder := t.TempDir()
			symlinks(t, folder, map[string]string{"link": "a.txt"})
			root, err := os.OpenRoot(folder)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			for text, want := range map[string]bool{"a.txt": true, "b.txt": false} {
				entry := gitpublish.TreeEntry{Mode: "120000", ID: blobID(text)}
				if same, err := folderEntryMatches(context.Background(), root, "link", entry); err != nil || same != want {
					t.Errorf("the link to a.txt is a link to %s: %v, %v; want %v", text, same, err, want)
				}
			}
		})
	}
}

// A rewind puts back each link the turn changed, removed or replaced by a file, takes away the
// one it made, and its undo brings the turn's own back.
func TestARewindPutsTheLinksOfTheFolderBack(t *testing.T) {
	for name, apart := range map[string]bool{"the engine makes them": false, "a program makes them": true} {
		t.Run(name, func(t *testing.T) {
			started := func() []string { return nil }
			if apart {
				started = linksApart(t)
			}
			checkpointEveryTurn(t)
			h, fr, admin, tenant := attachHTTPHarness(t, WithCheckpointRoot(t.TempDir()))
			fr.initSID = "checkpoint-links"
			ref := launchHTTPRun(t, h, admin, tenant, map[string]any{"transport": "stream-json", "name": "links"})
			proc := fr.lastProc()
			base := "/v1/m/sessions/runs/" + ref
			run := h.do("GET", base, admin, tenantHdr(tenant))
			folder, _ := run.body["workspace_path"].(string)
			if folder == "" {
				t.Fatalf("run has no folder: %s", run.raw)
			}
			put := func(rel, text string) {
				t.Helper()
				p := filepath.Join(folder, filepath.FromSlash(rel))
				if err := os.RemoveAll(p); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				var err error
				if to, link := strings.CutPrefix(text, "-> "); link {
					err = os.Symlink(to, p)
				} else {
					err = os.WriteFile(p, []byte(text), 0o644)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			before := map[string]string{
				"a.txt": "v1\n", "changed": "-> a.txt", "sub/removed": "-> ../a.txt", "sub/file": "f\n",
				"was-a-link": "-> nowhere", "was-a-file": "text\n", "same": "-> /etc/hostname",
			}
			for rel, text := range before {
				put(rel, text)
			}
			if r := h.doJSON("POST", base+"/input", admin, map[string]any{"text": "change the links"}, tenantHdr(tenant)); r.code != http.StatusAccepted {
				t.Fatalf("message = %d %s", r.code, r.raw)
			}
			waitFor(t, "the message reached the child", func() bool { return proc.sentCount() == 1 })
			put("changed", "-> sub/file")
			if err := os.Remove(filepath.Join(folder, "sub", "removed")); err != nil {
				t.Fatal(err)
			}
			put("made", "-> sub")
			put("was-a-link", "a file now\n")
			put("was-a-file", "-> a.txt")
			after := textsAndLinks(t, folder)
			proc.out <- OutputFrame{Stream: streamStdout, Data: []byte(turnResultFrame)}
			waitFor(t, "the turn ended", func() bool {
				q := h.do("GET", base+"/queue", admin, tenantHdr(tenant))
				return q.code == http.StatusOK && q.body["hold"] == nil
			})
			for _, step := range []struct {
				to   string
				want map[string]string
			}{{"start", before}, {"end", after}} {
				started()
				if r := h.doJSON("POST", base+"/checkpoints/1/rewind", admin, map[string]any{"to": step.to}, tenantHdr(tenant)); r.code != http.StatusOK {
					t.Fatalf("rewind to the turn's %s = %d %s", step.to, r.code, r.raw)
				}
				if got := textsAndLinks(t, folder); !maps.Equal(got, step.want) {
					t.Errorf("after a rewind to the turn's %s the folder holds %q, want %q", step.to, got, step.want)
				}
				made := 0
				for _, program := range started() {
					if strings.HasPrefix(program, "ln ") {
						made++
					}
				}
				if apart && made != 3 {
					t.Errorf("programs made %d links in the rewind to the turn's %s, want 3", made, step.to)
				}
			}
		})
	}
}
