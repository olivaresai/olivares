// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// A shared folder's Git directories are out of every write the engine makes in it for a caller:
// what one person put in a repository's hooks or configuration would run in another person's next
// git command, in that person's terminal, with that person's own vendor logins.

// gitGuardFolder lays out, at root, a repository, a nested one, a bare repository Git finds by its
// content, a link into the repository's .git and an ordinary source file.
func gitGuardFolder(t *testing.T, root string) {
	t.Helper()
	for _, dir := range []string{".git/hooks", ".git/objects", ".git/refs", ".git/info", "sub/.git/objects", "sub/.git/refs",
		"crafted.git/hooks", "crafted.git/objects", "crafted.git/refs", "src"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{
		".git/HEAD": "ref: refs/heads/main\n", ".git/config": "[core]\n\tbare = false\n", ".git/hooks/pre-commit": "#!/bin/sh\n",
		"sub/.git/HEAD": "ref: refs/heads/main\n", "sub/.git/config": "[core]\n",
		"crafted.git/HEAD": "ref: refs/heads/main\n", "crafted.git/config": "[core]\n\tbare = true\n",
		"src/main.go": "package main\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(".git", filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
}

// Through the folder's file API, as the console and a client call it: a person with write rights
// on a shared folder writes, makes folders, moves and deletes its ordinary files, and is refused
// (403) every change of a Git directory: the repository's .git, a nested repository's, a bare
// repository's files, whatever the letter case, the spelling of the path or a link along it.
func TestSharedFolderFileAPIRefusesGitDirectories(t *testing.T) {
	h := newHarness(t, New())
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "git-guard")
	root := t.TempDir()
	gitGuardFolder(t, root)
	created := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": root}, tenantHdr(tenant))
	if created.code != http.StatusCreated {
		t.Fatalf("register = %d %s", created.code, created.raw)
	}
	base := "/v1/m/sessions/workspaces/" + created.body["workspace_ref"].(string)
	hdr := tenantHdr(tenant)
	write := func(path string) resp {
		return h.do(http.MethodPut, base+"/files/raw?path="+url.QueryEscape(path), admin, hdr)
	}
	mkdir := func(path string) resp {
		return h.do(http.MethodPost, base+"/files/dir?path="+url.QueryEscape(path), admin, hdr)
	}
	move := func(from, to string) resp {
		return h.doJSON(http.MethodPost, base+"/files/move", admin, map[string]string{"from": from, "to": to}, hdr)
	}
	remove := func(path string) resp {
		return h.do(http.MethodDelete, base+"/files?path="+url.QueryEscape(path), admin, hdr)
	}
	expect := func(what string, r resp, want int) {
		t.Helper()
		if r.code != want {
			t.Errorf("%s = %d %s, want %d", what, r.code, r.raw, want)
		}
	}

	// Ordinary files and folders, including names that only begin like Git's.
	for _, path := range []string{"newdir", "docs/git", "notgit"} {
		expect("mkdir "+path, mkdir(path), http.StatusCreated)
	}
	for _, path := range []string{"src/main.go", "src/new.go", ".gitignore", ".gitattributes", "docs/git/notes.md", "crafted.git.md", "notgit/config"} {
		expect("write "+path, write(path), http.StatusOK)
	}
	expect("move src/new.go", move("src/new.go", "src/app.go"), http.StatusOK)
	expect("delete src/app.go", remove("src/app.go"), http.StatusOK)

	for _, path := range []string{
		".git/config", ".git/hooks/post-checkout", ".git/hooks/pre-commit", ".git/info/attributes", ".git/config.worktree", ".git/commondir",
		".GIT/config", "./.git/config", "src/../.git/config", "sub/.git/config", "sub/.git", "newdir/.git",
		"crafted.git/config", "crafted.git/hooks/post-update", "alias/config", "alias/hooks/post-checkout",
	} {
		expect("write "+path, write(path), http.StatusForbidden)
	}
	for _, path := range []string{".git/hooks/extra", "newdir/.git", "crafted.git/hooks/more"} {
		expect("mkdir "+path, mkdir(path), http.StatusForbidden)
	}
	expect("move into .git/hooks", move("src/main.go", ".git/hooks/post-checkout"), http.StatusForbidden)
	expect("move a new .git into place", move("newdir", "sub2/.git"), http.StatusForbidden)
	expect("move .git/config out", move(".git/config", "stolen-config"), http.StatusForbidden)
	expect("move a bare repository's config out", move("crafted.git/config", "stolen-bare-config"), http.StatusForbidden)
	expect("delete .git/hooks/pre-commit", remove(".git/hooks/pre-commit"), http.StatusForbidden)
	expect("delete through the link", remove("alias/config"), http.StatusForbidden)

	for name, want := range map[string]string{".git/config": "[core]\n\tbare = false\n", "crafted.git/config": "[core]\n\tbare = true\n", ".git/hooks/pre-commit": "#!/bin/sh\n", "sub/.git/config": "[core]\n"} {
		if got, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(got) != want {
			t.Errorf("%s changed: %q %v", name, got, err)
		}
	}
	for _, name := range []string{".git/hooks/post-checkout", "crafted.git/hooks/post-update", "sub/.git/config.worktree", "stolen-config", "sub2"} {
		if _, err := os.Lstat(filepath.Join(root, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s exists after a refused change: %v", name, err)
		}
	}
}

// A delete and a move act on the entry named, so the rule judges that entry where it is: a link that
// leads into a Git directory is an entry outside it, and goes or moves alone. An entry that lies in a
// Git directory, by its name or through a link along its path, is refused as before, and a name is
// Git's only when it is .git exactly: a space is part of a name.
func TestSharedFolderGitRuleJudgesTheEntryNamed(t *testing.T) {
	h := newHarness(t, New())
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "git-guard-entry")
	root := t.TempDir()
	gitGuardFolder(t, root)
	in := func(name string) string { return filepath.Join(root, name) }
	for name, target := range map[string]string{"hook-link": ".git/hooks/pre-commit", "hooks-link": ".git/hooks", ".git/hooks/inside-link": "../config"} {
		if err := os.Symlink(target, in(name)); err != nil {
			t.Fatal(err)
		}
	}
	created := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": root}, tenantHdr(tenant))
	if created.code != http.StatusCreated {
		t.Fatalf("register = %d %s", created.code, created.raw)
	}
	base := "/v1/m/sessions/workspaces/" + created.body["workspace_ref"].(string)
	hdr := tenantHdr(tenant)
	write := func(path string) int {
		return h.do(http.MethodPut, base+"/files/raw?path="+url.QueryEscape(path), admin, hdr).code
	}
	move := func(from, to string) int {
		return h.doJSON(http.MethodPost, base+"/files/move", admin, map[string]string{"from": from, "to": to}, hdr).code
	}
	remove := func(path string, recursive bool) int {
		q := "?path=" + url.QueryEscape(path)
		if recursive {
			q += "&recursive=true"
		}
		return h.do(http.MethodDelete, base+"/files"+q, admin, hdr).code
	}

	// Still refused: an entry in a Git directory, a link there included, by its own path or
	// through a link along it; a write through a link into one; a name that is .git.
	wantStatus(t, "delete a link inside .git", remove(".git/hooks/inside-link", false), http.StatusForbidden)
	wantStatus(t, "delete through a link into .git", remove("hooks-link/pre-commit", false), http.StatusForbidden)
	wantStatus(t, "move out through a link into .git", move("hooks-link/pre-commit", "stolen-hook"), http.StatusForbidden)
	wantStatus(t, "move in through a link into .git", move("src/main.go", "hooks-link/post-checkout"), http.StatusForbidden)
	wantStatus(t, "write through a link to a hook", write("hook-link"), http.StatusForbidden)
	wantStatus(t, "move a file to the name .git", move("src/main.go", "src/.git"), http.StatusForbidden)
	wantStatus(t, "delete .git, recursive", remove(".git", true), http.StatusForbidden)
	wantLink(t, in(".git/hooks/inside-link"), "../config")
	wantGone(t, in("stolen-hook"))
	wantGone(t, in(".git/hooks/post-checkout"))
	wantFile(t, in("src/main.go"), "package main\n")

	// A link that leads into a Git directory, moved and deleted as the link it is.
	wantStatus(t, "move a link to a hook", move("hook-link", "hook-link-moved"), http.StatusOK)
	wantLink(t, in("hook-link-moved"), ".git/hooks/pre-commit")
	if code := write("incoming.txt"); code != http.StatusOK {
		t.Fatalf("write incoming.txt = %d", code)
	}
	wantStatus(t, "move a file onto a link to a hook", move("incoming.txt", "hook-link-moved"), http.StatusOK)
	wantFile(t, in("hook-link-moved"), "")
	wantStatus(t, "delete a link to .git/hooks, recursive", remove("hooks-link", true), http.StatusOK)
	wantGone(t, in("hooks-link"))
	wantStatus(t, "delete a link to .git", remove("alias", false), http.StatusOK)
	wantGone(t, in("alias"))
	wantFile(t, in(".git/hooks/pre-commit"), "#!/bin/sh\n")
	wantFile(t, in(".git/config"), "[core]\n\tbare = false\n")
	wantFile(t, in(".git/HEAD"), "ref: refs/heads/main\n")

	// A name with a space is not Git's.
	wantStatus(t, "write a file named .git with a space", write("src/.git "), http.StatusOK)
	wantFile(t, in("src/.git "), "")
	wantStatus(t, "delete a file named .git with a space", remove("src/.git ", false), http.StatusOK)
	wantGone(t, in("src/.git "))
}

// The rule is the shared folder's: a person's own My files and a session's own folder keep their
// repositories as they are.
func TestGitPathRefusalIsASharedFoldersOnly(t *testing.T) {
	root := t.TempDir()
	gitGuardFolder(t, root)
	abs := filepath.Join(root, ".git", "config")
	if err := (&resolvedWorkspace{rootReal: root}).refuseGitPath(".git/config", abs); statusOf(err) != http.StatusForbidden {
		t.Fatalf("a shared folder: %v, want 403", err)
	}
	for name, ws := range map[string]*resolvedWorkspace{
		"a person's own My files": {rootReal: root, personal: true},
		"a session's own folder":  {rootReal: root, ownRun: "run-own"},
	} {
		if err := ws.refuseGitPath(".git/config", abs); err != nil {
			t.Errorf("%s: %v, want the write admitted", name, err)
		}
	}
}

// A session tool's file requests (fs/write_text_file) in a shared folder are refused in every Git
// directory too: the engine writes them, outside the session's own guard of its root repository.
func TestSessionFileRequestsInASharedFolderLeaveGitDirectoriesAlone(t *testing.T) {
	root := t.TempDir()
	gitGuardFolder(t, root)
	scope := newFileScope(root, false, PresetNone, &resolvedWorkspace{rootReal: root}, nil, confine.Mounts{})
	if scope == nil {
		t.Fatal("no file scope for a writable folder")
	}
	if err := scope.writeFile(filepath.Join(root, "src", "edit.go"), "package main\n", nil); err != nil {
		t.Fatalf("an ordinary file request: %v", err)
	}
	for _, path := range []string{".git/info/exclude", "sub/.git/config", "crafted.git/hooks/post-update", "alias/hooks/post-checkout"} {
		var refusal fileRefusal
		if err := scope.writeFile(filepath.Join(root, path), "x", nil); !errors.As(err, &refusal) {
			t.Errorf("a file request for %s: %v, want a refusal", path, err)
		}
	}
	own := newFileScope(root, false, PresetNone, &resolvedWorkspace{rootReal: root, personal: true}, nil, confine.Mounts{})
	if err := own.writeFile(filepath.Join(root, "sub", ".git", "info", "exclude"), "x", nil); err != nil {
		t.Fatalf("a file request in a person's own My files: %v, want it written", err)
	}
}

// A repository may keep its objects or its refs elsewhere, with a link in their place. It is a Git
// directory wherever that link leads, also where the server cannot follow it, so its files stay out
// of the file API and of a session tool's file requests as any Git directory's do. A folder that
// lacks one of the three names is an ordinary folder.
func TestSharedFolderGitRuleTakesALinkForADirectory(t *testing.T) {
	h := newHarness(t, New())
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "git-guard-links")
	root := t.TempDir()
	in := func(name string) string { return filepath.Join(root, name) }
	for _, dir := range []string{"store/objects", "store/refs", "objects.git/refs", "refs.git/objects", "away.git/hooks", "away.git/objects", "notes/objects"} {
		if err := os.MkdirAll(in(dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{"objects.git/objects": "../store/objects", "refs.git/refs": "../store/refs", "away.git/refs": "../nowhere/refs"} {
		if err := os.Symlink(target, in(link)); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{"objects.git", "refs.git", "away.git", "notes"} {
		if err := os.WriteFile(in(dir+"/HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	created := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": root}, tenantHdr(tenant))
	if created.code != http.StatusCreated {
		t.Fatalf("register = %d %s", created.code, created.raw)
	}
	raw := "/v1/m/sessions/workspaces/" + created.body["workspace_ref"].(string) + "/files/raw?path="
	scope := newFileScope(root, false, PresetNone, &resolvedWorkspace{rootReal: root}, nil, confine.Mounts{})
	for _, path := range []string{"objects.git/config", "refs.git/config", "away.git/config", "away.git/hooks/post-checkout"} {
		if r := h.do(http.MethodPut, raw+url.QueryEscape(path), admin, tenantHdr(tenant)); r.code != http.StatusForbidden {
			t.Errorf("write %s = %d %s, want 403", path, r.code, r.raw)
		}
		var refusal fileRefusal
		if err := scope.writeFile(in(path), "x", nil); !errors.As(err, &refusal) {
			t.Errorf("a file request for %s: %v, want a refusal", path, err)
		}
		if _, err := os.Lstat(in(path)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s exists after a refused write: %v", path, err)
		}
	}
	if r := h.do(http.MethodPut, raw+"notes%2Fconfig", admin, tenantHdr(tenant)); r.code != http.StatusOK {
		t.Errorf("write in a folder that is no repository = %d %s, want 200", r.code, r.raw)
	}
}
