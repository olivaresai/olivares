// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// linkFolder fills root with links as a project has them, and with some that lead out of it, to
// outside, which holds secret.txt.
func linkFolder(t *testing.T, root string) (outside string) {
	t.Helper()
	root, outside = mustEval(t, root), mustEval(t, t.TempDir())
	for name, text := range map[string]string{"AGENTS.md": "rules\n", "docs/README.md": "readme\n", "docs/deep/x.txt": "x\n"} {
		writeFile(t, filepath.Join(root, filepath.FromSlash(name)), text)
	}
	writeFile(t, filepath.Join(outside, "secret.txt"), "secret\n")
	up, err := filepath.Rel(root, outside)
	if err != nil {
		t.Fatal(err)
	}
	symlinks(t, root, map[string]string{
		"README.md": "docs/README.md", "CLAUDE.md": "AGENTS.md", "-n": "AGENTS.md", "new\nline": "AGENTS.md",
		"manual": "docs", "docs/up": "../AGENTS.md", "chain": "manual/up", "whole": filepath.Join(root, "docs"),
		"dots": "./docs//deep/../", "a-file": "AGENTS.md/", "self": "self", "there": "back", "back": "there",
		"nowhere": "does/not/exist", "out": filepath.Join(outside, "secret.txt"), "out-dir": outside, "climbs": up,
	})
	return outside
}

// A path leads to the same place, or fails alike, whoever reads its links. One program reads
// each link, in the directory that holds it.
func TestAPathLeadsToTheSamePlaceWhoeverReadsItsLinks(t *testing.T) {
	root := mustEval(t, t.TempDir())
	linkFolder(t, root)
	type answer struct {
		to              string
		failed, missing bool
		there, made     string // the jail's: for a file that must exist, and for one to make
	}
	ask := func() map[string]answer {
		answers := map[string]answer{}
		for _, p := range []string{
			"", "AGENTS.md", "docs/deep/x.txt", "README.md", "CLAUDE.md", "-n", "new\nline", "manual", "manual/README.md",
			"docs/up", "chain", "whole/deep/x.txt", "dots/README.md", "a-file", "AGENTS.md/x", "CLAUDE.md/x", "self", "there/x",
			"nowhere", "nowhere/x", "nowhere/x/y", "manual/none", "none/x", "whole/none/x/y", "dots/none/x", "docs/deep/x.txt/y/z",
			"self/x/y", "out", "out-dir/secret.txt", "out-dir/none/x", "climbs/secret.txt", "climbs/none/x", "manual" + strings.Repeat("/a", pathMax/2),
		} {
			to, err := evalLinks(filepath.Join(root, p))
			there, thereErr := resolveBeneath(root, p, true)
			made, madeErr := resolveBeneath(root, p, false)
			answers[p] = answer{to, err != nil, errors.Is(err, fs.ErrNotExist), fmt.Sprint(there, " ", thereErr), fmt.Sprint(made, " ", madeErr)}
		}
		return answers
	}
	want := ask() // filepath.EvalSymlinks
	if want["manual/README.md"].to != filepath.Join(root, "docs", "README.md") || !want["a-file"].failed || !want["nowhere"].missing {
		t.Fatalf("the links do not lead where this test needs: %+v", want)
	}
	started := linksApart(t)
	for p, got := range ask() {
		if got != want[p] {
			t.Errorf("%q leads to %+v, want %+v", p, got, want[p])
		}
	}
	started()
	for _, p := range []string{"docs/deep/x.txt", "chain"} {
		if _, err := evalLinks(filepath.Join(root, p)); err != nil {
			t.Fatal(err)
		}
	}
	read := "readlink " + root + " 3" // -z, -- and the name
	if got, want := started(), []string{read, read, "readlink " + root + "/docs 3"}; !slices.Equal(got, want) {
		t.Errorf("the programs that read the links of chain = %q, want %q", got, want)
	}
	// However many folders are to be made, a link is read to see that the file is not there, to
	// find the last folder that is, and to judge that folder.
	made, err := resolveBeneath(root, "manual"+strings.Repeat("/a", 500), false)
	if want := filepath.Join(root, "docs") + strings.Repeat("/a", 500); err != nil || made != want {
		t.Errorf("500 folders to make in manual = %q, %v", made, err)
	}
	if got, want := started(), []string{read, read, read}; !slices.Equal(got, want) {
		t.Errorf("the programs that read the link above them = %d, want %d", len(got), len(want))
	}
}

// A path goes through as many links as the kernel would follow, and through no more.
func TestAPathGoesThroughAsManyLinksAsTheKernelFollows(t *testing.T) {
	linksApart(t)
	root := mustEval(t, t.TempDir())
	writeFile(t, filepath.Join(root, "l0"), "text")
	for i := range linksInAPath + 1 {
		symlinks(t, root, map[string]string{fmt.Sprintf("l%d", i+1): fmt.Sprintf("l%d", i)})
	}
	for _, links := range []int{linksInAPath, linksInAPath + 1} {
		p := filepath.Join(root, fmt.Sprintf("l%d", links))
		_, err := evalLinks(p)
		_, kernel := os.Stat(p)
		if (err == nil) != (kernel == nil) || errors.Is(err, syscall.ELOOP) != errors.Is(kernel, syscall.ELOOP) {
			t.Errorf("a path of %d links = %v, and the kernel says %v", links, err, kernel)
		}
	}
}

// The jail judges where a path leads, whoever reads its links.
func TestTheJailJudgesWhereAPathLeadsWhoeverReadsItsLinks(t *testing.T) {
	for name, apart := range map[string]bool{"the engine reads them": false, "programs read them": true} {
		t.Run(name, func(t *testing.T) {
			root := mustEval(t, t.TempDir())
			linkFolder(t, root)
			if apart {
				linksApart(t)
			}
			for _, c := range []struct {
				rel       string
				mustExist bool
				to        string
				err       error
			}{
				{"README.md", true, "docs/README.md", nil},
				{"README.md", false, "docs/README.md", nil},
				{"chain", true, "AGENTS.md", nil},
				{"whole/deep/x.txt", true, "docs/deep/x.txt", nil},
				{"manual/new.txt", true, "", errFileNotExist},
				{"manual/new.txt", false, "docs/new.txt", nil},
				{"manual/new/sub/x.txt", false, "docs/new/sub/x.txt", nil},
				{"nowhere", true, "", errFileNotExist},
				{"nowhere", false, "nowhere", nil}, // the link's own name: a write follows no link there
				{"nowhere/x", false, "", errTraversal},
				{"self", true, "", errTraversal},
				{"CLAUDE.md/x", false, "", errTraversal},
				{"manual" + strings.Repeat("/a", pathMax/2), false, "", errTraversal}, // longer than a path may be
				{"out", true, "", errTraversal},
				{"out", false, "", errTraversal},
				{"out-dir/secret.txt", true, "", errTraversal},
				{"out-dir/new.txt", false, "", errTraversal},
				{"out-dir/new/x.txt", false, "", errTraversal},
				{"climbs/secret.txt", true, "", errTraversal},
				{"climbs/new.txt", false, "", errTraversal},
			} {
				want := ""
				if c.err == nil {
					want = filepath.Join(root, c.to)
				}
				if got, err := resolveBeneath(root, c.rel, c.mustExist); got != want || !errors.Is(err, c.err) {
					t.Errorf("%s (must exist: %v) leads to %q, %v; want %q, %v", c.rel, c.mustExist, got, err, want, c.err)
				}
			}
			docs := &resolvedWorkspace{rootReal: root, allowSubpaths: []string{"docs"}}
			if _, err := docs.jail("README.md", true); err != nil {
				t.Errorf("a link into the allowed folder = %v", err)
			}
			if _, err := docs.jail("docs/up", true); !errors.Is(err, errTraversal) {
				t.Errorf("a link out of the allowed folder = %v, want %v", err, errTraversal)
			}
		})
	}
}

// The console's file view goes through a link inside the folder and refuses one that leads out
// of it (olivaresai/olivares), whoever reads the links.
func TestTheFileViewGoesThroughALinkInsideTheFolder(t *testing.T) {
	for name, apart := range map[string]bool{"the engine reads them": false, "programs read them": true} {
		t.Run(name, func(t *testing.T) {
			f := newRawPutFixture(t, 0)
			outside := linkFolder(t, f.root)
			if apart {
				linksApart(t)
			}
			for p, want := range map[string]string{"README.md": "readme\n", "manual/README.md": "readme\n", "chain": "rules\n", "-n": "rules\n"} {
				if r := f.read(p); r.code != http.StatusOK || r.body["content"] != want {
					t.Errorf("read %s = %d %s, want %q", p, r.code, r.raw, want)
				}
			}
			for p, want := range map[string]int{
				"out": http.StatusForbidden, "out-dir/secret.txt": http.StatusForbidden, "climbs/secret.txt": http.StatusForbidden,
				"self": http.StatusForbidden, "nowhere": http.StatusNotFound,
			} {
				if r := f.read(p); r.code != want {
					t.Errorf("read %s = %d %s, want %d", p, r.code, r.raw, want)
				}
			}
			files := "/v1/m/sessions/workspaces/" + f.ref + "/files"
			for what, want := range map[string]int{
				"GET " + files + "?path=manual": http.StatusOK, "GET " + files + "?path=out-dir": http.StatusForbidden,
				"GET " + files + "/stat?path=CLAUDE.md": http.StatusOK, "GET " + files + "/stat?path=out": http.StatusForbidden,
				"GET " + files + "/archive?path=README.md": http.StatusOK, "GET " + files + "/archive?path=out": http.StatusForbidden,
				"POST " + files + "/dir?path=manual/new/sub": http.StatusCreated, "POST " + files + "/dir?path=out-dir/new": http.StatusForbidden,
			} {
				method, target, _ := strings.Cut(what, " ")
				if r := f.h.do(method, target, f.admin, f.tenant); r.code != want {
					t.Errorf("%s = %d %s, want %d", what, r.code, r.raw, want)
				}
			}
			for p, want := range map[string]int{
				"CLAUDE.md": http.StatusOK, "manual/new.md": http.StatusOK,
				"out": http.StatusForbidden, "out-dir/new.md": http.StatusForbidden, "climbs/new.md": http.StatusForbidden,
			} {
				if r := f.put(p, "saved\n", nil); r.code != want {
					t.Errorf("save %s = %d %s, want %d", p, r.code, r.raw, want)
				}
			}
			holds := textsAndLinks(t, f.root)
			for p, want := range map[string]string{"AGENTS.md": "saved\n", "CLAUDE.md": "-> AGENTS.md", "docs/new.md": "saved\n"} {
				if holds[p] != want {
					t.Errorf("after the saves %s holds %q, want %q", p, holds[p], want)
				}
			}
			if info, err := os.Lstat(filepath.Join(f.root, "docs", "new", "sub")); err != nil || !info.IsDir() {
				t.Errorf("the folder made through a linked folder: %v", err)
			}
			if got := textsAndLinks(t, outside); !maps.Equal(got, map[string]string{"secret.txt": "secret\n"}) {
				t.Errorf("the folder outside holds %q", got)
			}
		})
	}
}

// A delete and a move go through a linked folder on the way, whoever reads the link, and act on
// the entry they name: a link there is the entry itself, and nobody reads it.
func TestADeleteAndAMoveGoThroughALinkedFolder(t *testing.T) {
	for name, apart := range map[string]bool{"the engine reads the links": false, "programs read the links": true} {
		t.Run(name, func(t *testing.T) {
			f := newRawPutFixture(t, 0)
			outside := linkFolder(t, f.root)
			started := func() []string { return nil }
			if apart {
				started = linksApart(t)
			}
			files := "/v1/m/sessions/workspaces/" + f.ref + "/files"
			remove := func(p string) resp {
				return f.h.do(http.MethodDelete, files+"?recursive=true&path="+url.QueryEscape(p), f.admin, f.tenant)
			}
			move := func(from, to string) resp {
				return f.h.doJSON(http.MethodPost, files+"/move", f.admin, map[string]string{"from": from, "to": to}, f.tenant)
			}
			want := textsAndLinks(t, f.root)
			for _, act := range []struct {
				what string
				r    func() resp
			}{
				{"delete a link to a file", func() resp { return remove("CLAUDE.md") }},
				{"delete a link to a folder", func() resp { return remove("whole") }},
				{"delete a link that leads out", func() resp { return remove("out-dir") }},
				{"move a link", func() resp { return move("README.md", "READ.md") }},
			} {
				if r := act.r(); r.code != http.StatusOK {
					t.Errorf("%s = %d %s", act.what, r.code, r.raw)
				}
			}
			if got := started(); len(got) != 0 {
				t.Errorf("the programs that read a link nobody goes through = %q", got)
			}
			if r := remove("manual/deep/x.txt"); r.code != http.StatusOK {
				t.Errorf("delete a file of a linked folder = %d %s", r.code, r.raw)
			}
			if r := move("manual/README.md", "manual/up2"); r.code != http.StatusOK {
				t.Errorf("move a file of a linked folder = %d %s", r.code, r.raw)
			}
			for _, r := range []resp{remove("climbs/secret.txt"), move("climbs/secret.txt", "taken"), move("AGENTS.md", "climbs/given")} {
				if r.code != http.StatusForbidden {
					t.Errorf("an act through a link that leads out = %d %s, want %d", r.code, r.raw, http.StatusForbidden)
				}
			}
			want["READ.md"], want["docs/up2"] = want["README.md"], want["docs/README.md"]
			for _, gone := range []string{"CLAUDE.md", "whole", "out-dir", "README.md", "docs/README.md", "docs/deep/x.txt"} {
				delete(want, gone)
			}
			if got := textsAndLinks(t, f.root); !maps.Equal(got, want) {
				t.Errorf("the folder holds %q, want %q", got, want)
			}
			if got := textsAndLinks(t, outside); !maps.Equal(got, map[string]string{"secret.txt": "secret\n"}) {
				t.Errorf("the folder outside holds %q", got)
			}
		})
	}
}

// A read-only path is protected where it leads, whoever reads the link in it.
func TestAReadOnlyPathIsProtectedWhereItLeads(t *testing.T) {
	for name, apart := range map[string]bool{"the engine reads the link": false, "a program reads the link": true} {
		t.Run(name, func(t *testing.T) {
			dir := mustEval(t, t.TempDir())
			writeFile(t, filepath.Join(dir, "conf", "settings.json"), "{}")
			symlinks(t, dir, map[string]string{"shown": "conf"})
			started := func() []string { return nil }
			if apart {
				started = linksApart(t)
			}
			readOnly := confine.Mounts{ReadOnly: []string{filepath.Join(dir, "shown", "settings.json")}}
			settings := filepath.Join(dir, "conf", "settings.json")
			var refusal fileRefusal
			if err := newFileScope(dir, false, PresetAsk, nil, nil, readOnly).writeFile(settings, "changed", nil); !errors.As(err, &refusal) {
				t.Errorf("a write where a read-only path leads = %v, want a refusal", err)
			}
			if got := mustRead(t, settings); got != "{}" {
				t.Errorf("the read-only file holds %q", got)
			}
			if got := started(); apart && len(got) != 1 {
				t.Errorf("the programs that read the link of the read-only path = %q, want one", got)
			}
		})
	}
}

// The refusals by link hold where programs read the links: these are their own tests, run so.
func TestTheRefusalsByLinkHoldWhereProgramsReadTheLinks(t *testing.T) {
	started := linksApart(t)
	for name, test := range map[string]func(*testing.T){
		"a tool writes what it may not":              TestFileScopeRefusesWhatTheSessionFolderDoesNotHold,
		"a tool writes through a link in its folder": TestFileScopeWritesThroughALinkThatStaysInsideTheFolder,
		"a tool writes by a link that leads nowhere": TestFileScopeRefusesALinkThatLeadsNowhere,
		"the Git directories of a shared folder":     TestSharedFolderFileAPIRefusesGitDirectories,
	} {
		t.Run(name, func(t *testing.T) {
			started()
			test(t)
			if len(started()) == 0 {
				t.Error("no program read a link")
			}
		})
	}
}
