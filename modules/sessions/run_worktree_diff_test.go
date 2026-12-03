// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// The session worktree's diff (K4.A2), over the real routes: a session opened at the
// work a handoff names shows what that branch holds against where it began.

func TestWorktreeDiffFileHonorsWorkspaceReadLimit(t *testing.T) {
	repo := gitRepoFixture(t)
	old := strings.Repeat("a", 8192)
	newText := strings.Repeat("b", 8192)
	multi := strings.Repeat("c", 1023) + "€" + strings.Repeat("d", 8192)
	for name, text := range map[string]string{"changed.txt": old, "deleted.txt": old, "utf8.txt": multi} {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	worktreeGitOut(t, repo, "add", ".")
	worktreeGitOut(t, repo, "commit", "-qm", "large base files")
	sha := branchWithCommit(t, repo, "work/limited", map[string]string{
		"changed.txt": newText, "added.txt": newText, "utf8.txt": multi + "end",
	}, "deleted.txt")
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{initSID: "sess-limit"}), WithCredentialSource(staticCred()))
	if err := m.UseSessionWorktrees(t.TempDir(), ""); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "wt-limit")
	ws := h.doJSON("POST", "/v1/m/sessions/workspaces", admin, map[string]any{
		"root_path": repo, "name": "limited", "max_read_bytes": 1024,
	}, tenantHdr(tenant))
	if ws.code != http.StatusCreated {
		t.Fatalf("workspace = %d %s", ws.code, ws.raw)
	}
	run := h.doJSON("POST", "/v1/m/sessions/runs", admin, map[string]any{
		"provider_profile_ref": ensureRuntimeTestProfileRef(t, m, tenant),
		"transport":            "stream-json", "permission_mode": "default", "isolation": "native",
		"workspace_ref": ws.body["workspace_ref"], "worktree": true, "worktree_from": sha,
	}, tenantHdr(tenant))
	if run.code != http.StatusCreated {
		t.Fatalf("run = %d %s", run.code, run.raw)
	}
	for name, want := range map[string][2]string{
		"changed.txt": {old[:1024], newText[:1024]},
		"added.txt":   {"", newText[:1024]},
		"deleted.txt": {old[:1024], ""},
		"utf8.txt":    {multi[:1023], multi[:1023]},
	} {
		t.Run(name, func(t *testing.T) {
			r := h.do("GET", fmt.Sprintf("/v1/m/sessions/runs/%s/diff/file?path=%s", run.body["run_ref"], name), admin, tenantHdr(tenant))
			original, _ := r.body["original"].(string)
			modified, _ := r.body["modified"].(string)
			if r.code != http.StatusOK || original != want[0] || modified != want[1] || r.body["truncated"] != true || r.body["binary"] != false || !utf8.ValidString(original) || !utf8.ValidString(modified) {
				t.Fatalf("diff = %d, original bytes=%d modified bytes=%d truncated=%v binary=%v; want %d/%d bytes, truncated text", r.code, len(original), len(modified), r.body["truncated"], r.body["binary"], len(want[0]), len(want[1]))
			}
		})
	}
}

func TestWorktreeDiffShowsTheBranchAgainstItsBase(t *testing.T) {
	repo := gitRepoFixture(t)
	big := strings.Repeat("0123456789abcdef\n", 5000) // 85 000 bytes: past the 64 KiB read cap
	many := map[string]string{"big.txt": big}
	for i := 0; i < worktreeDiffMaxFiles+1; i++ {
		many[fmt.Sprintf("many/f%03d.txt", i)] = "x\n"
	}
	handed := branchWithCommit(t, repo, "work/handoff",
		map[string]string{"feature.txt": "handed over\n", "README": "base\nmore\n", "blob.bin": "a\x00b"}, "sub/inner.txt")
	crowded := branchWithCommit(t, repo, "work/crowded", many)
	mainSHA := worktreeGitOut(t, repo, "rev-parse", "main")

	fr := &fakeRunner{initSID: "sess-diff"}
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(fr), WithCredentialSource(staticCred()))
	if err := m.UseSessionWorktrees(t.TempDir(), ""); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "wt-diff")
	wr := h.doJSON("POST", "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": repo, "name": "repo"}, tenantHdr(tenant))
	if wr.code != http.StatusCreated {
		t.Fatalf("workspace = %d %s", wr.code, wr.raw)
	}
	ws, _ := wr.body["workspace_ref"].(string)
	create := func(extra map[string]any) resp {
		body := map[string]any{"provider_profile_ref": ensureRuntimeTestProfileRef(t, m, tenant), "transport": "stream-json", "permission_mode": "default", "isolation": "native", "workspace_ref": ws}
		for k, v := range extra {
			body[k] = v
		}
		return h.doJSON("POST", "/v1/m/sessions/runs", admin, body, tenantHdr(tenant))
	}
	open := func(from string) (ref, dir string) {
		r := create(map[string]any{"worktree": true, "worktree_from": from})
		if r.code != http.StatusCreated {
			t.Fatalf("create from %q = %d %s", from, r.code, r.raw)
		}
		ref, _ = r.body["run_ref"].(string)
		dir, _ = r.body["workspace_path"].(string)
		return ref, dir
	}
	diff := func(ref string) resp {
		return h.do("GET", "/v1/m/sessions/runs/"+ref+"/diff", admin, tenantHdr(tenant))
	}
	file := func(ref, p string) resp {
		return h.do("GET", "/v1/m/sessions/runs/"+ref+"/diff/file?path="+url.QueryEscape(p), admin, tenantHdr(tenant))
	}

	ref, dir := open(handed)
	if got := worktreeGitOut(t, dir, "rev-parse", "HEAD"); got != handed {
		t.Fatalf("the session opened at %s, want the handoff's %s", got, handed)
	}

	t.Run("lists what the branch changed, with its status", func(t *testing.T) {
		r := diff(ref)
		if r.code != http.StatusOK || r.body["base"] != mainSHA || r.body["head"] != handed || r.body["truncated"] != false {
			t.Fatalf("diff = %d %s, want base %s head %s", r.code, r.raw, mainSHA, handed)
		}
		got := map[string]string{}
		files, _ := r.body["files"].([]any)
		for _, f := range files {
			e, _ := f.(map[string]any)
			got[fmt.Sprint(e["path"])] = fmt.Sprint(e["status"])
		}
		want := map[string]string{"feature.txt": "added", "README": "modified", "sub/inner.txt": "deleted", "blob.bin": "added"}
		if len(got) != len(want) {
			t.Fatalf("files = %v, want %v", got, want)
		}
		for p, s := range want {
			if got[p] != s {
				t.Fatalf("files = %v, want %v", got, want)
			}
		}
	})

	// The blob id is the file's content at the branch tip, as git names it: a file whose id
	// is unchanged since the console last read it did not change again. A deleted file has none.
	t.Run("names each file's blob at the branch tip", func(t *testing.T) {
		r := diff(ref)
		blobs := map[string]any{}
		files, _ := r.body["files"].([]any)
		for _, f := range files {
			e, _ := f.(map[string]any)
			blobs[fmt.Sprint(e["path"])] = e["blob"]
		}
		for _, p := range []string{"feature.txt", "README", "blob.bin"} {
			if want := worktreeGitOut(t, repo, "rev-parse", handed+":"+p); blobs[p] != want {
				t.Fatalf("%s blob = %v, want %s (%s)", p, blobs[p], want, r.raw)
			}
		}
		if b, ok := blobs["sub/inner.txt"]; !ok || b != nil {
			t.Fatalf("deleted file blob = %v (listed %v), want none", b, ok)
		}
	})

	t.Run("gives a path's text at the base and at the branch tip", func(t *testing.T) {
		for p, want := range map[string][3]string{
			"feature.txt":   {"added", "", "handed over\n"},
			"README":        {"modified", "base\n", "base\nmore\n"},
			"sub/inner.txt": {"deleted", "inner\n", ""},
		} {
			r := file(ref, p)
			if r.code != http.StatusOK || r.body["status"] != want[0] || r.body["original"] != want[1] ||
				r.body["modified"] != want[2] || r.body["binary"] != false || r.body["truncated"] != false {
				t.Fatalf("%s = %d %s, want %v", p, r.code, r.raw, want)
			}
		}
		if r := file(ref, "blob.bin"); r.code != http.StatusOK || r.body["binary"] != true || r.body["modified"] != "" {
			t.Fatalf("binary file = %d %s", r.code, r.raw)
		}
	})

	t.Run("refuses what is not a file of the repository", func(t *testing.T) {
		for name, c := range map[string]struct {
			path string
			code int
		}{
			"no path":          {"", http.StatusBadRequest},
			"parent":           {"../outside", http.StatusBadRequest},
			"absolute":         {"/etc/passwd", http.StatusBadRequest},
			"not clean":        {"sub//inner.txt", http.StatusBadRequest},
			"dot":              {".", http.StatusBadRequest},
			"a folder":         {"sub", http.StatusBadRequest},
			"absent":           {"nothing.txt", http.StatusNotFound},
			"a revision":       {"HEAD", http.StatusNotFound},
			"an object syntax": {"README^{tree}", http.StatusNotFound},
		} {
			if r := file(ref, c.path); r.code != c.code {
				t.Errorf("%s: %q = %d %s, want %d", name, c.path, r.code, r.raw, c.code)
			}
		}
	})

	t.Run("shows committed work only, including the session's own commits", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(dir, "scratch.txt"), []byte("not committed\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if r := diff(ref); strings.Contains(r.raw, "scratch.txt") {
			t.Fatalf("an uncommitted file is in the diff: %s", r.raw)
		}
		worktreeGitOut(t, dir, "add", "scratch.txt")
		worktreeGitOut(t, dir, "commit", "-qm", "the receiver's own work")
		own := worktreeGitOut(t, dir, "rev-parse", "HEAD")
		if r := diff(ref); r.body["head"] != own || !strings.Contains(r.raw, "scratch.txt") {
			t.Fatalf("the session's commit is not in the diff: %s", r.raw)
		}
	})

	t.Run("says when a listing or a text is cut", func(t *testing.T) {
		crowdedRef, _ := open(crowded)
		r := diff(crowdedRef)
		files, _ := r.body["files"].([]any)
		if r.code != http.StatusOK || len(files) != worktreeDiffMaxFiles || r.body["truncated"] != true {
			t.Fatalf("a branch of %d files listed %d (truncated=%v)", len(many), len(files), r.body["truncated"])
		}
		r = file(crowdedRef, "big.txt")
		text, _ := r.body["modified"].(string)
		if r.code != http.StatusOK || r.body["truncated"] != true || len(text) != worktreeGitOutputLimit {
			t.Fatalf("an 85 000-byte file came back as %d bytes (truncated=%v, %d)", len(text), r.body["truncated"], r.code)
		}
	})

	// A session without a worktree of its own answers from its Git folder (the folder diff,
	// 3f44eb69c), which runs Git confined: this server wires no confinement, so the read is
	// refused and shows nothing (deny closed; the folder answers are in
	// TestFolderSessionDiffComparesHeadWithTheWorkingTree). A session that does not run Git
	// natively keeps the 404 it always had.
	t.Run("a session without a worktree, an unknown one and another tenant have none", func(t *testing.T) {
		plain := create(nil)
		plainRef, _ := plain.body["run_ref"].(string)
		if r := diff(plainRef); r.code != http.StatusServiceUnavailable || !strings.Contains(r.raw, "requires OS confinement") {
			t.Fatalf("a session without a worktree, on a server with no confinement = %d %s, want 503 requiring OS confinement", r.code, r.raw)
		}
		boxed, _ := launchTargetWorkspaces(t, m, tenant)
		seedLaunchTargetRun(t, m, tenant, boxed, "boxed-run", nil, func(rec model.Record) {
			rec[colIsolation] = string(IsolationContainer)
			rec[colState] = stateStopped
		})
		if r := diff("boxed-run"); r.code != http.StatusNotFound {
			t.Fatalf("a session that does not run Git natively = %d %s, want 404", r.code, r.raw)
		}
		if r := diff("no-such-run"); r.code != http.StatusNotFound {
			t.Fatalf("an unknown run = %d %s, want 404", r.code, r.raw)
		}
		other := h.createOrg(admin, "wt-diff-other")
		for _, route := range []string{"/diff", "/diff/file?path=README"} {
			if r := h.do("GET", "/v1/m/sessions/runs/"+ref+route, admin, tenantHdr(other)); r.code != http.StatusNotFound {
				t.Fatalf("another tenant read %s = %d %s, want 404", route, r.code, r.raw)
			}
		}
	})
}

// A branch that was deleted under a running session is a 409 that says so, not an empty
// diff that reads as "nothing changed".
func TestWorktreeDiffOfAGoneBranchIsRefused(t *testing.T) {
	t.Parallel()
	h, ctx := newWorktreeHarness(t)
	dto := h.launch(ctx, true)
	worktreeGitOut(t, filepath.Join(h.root, dto.RunRef), "checkout", "-q", "--detach")
	worktreeGitOut(t, h.repo, "branch", "-D", dto.WorktreeBranch)

	_, err := h.m.worktreeDiffRange(ctx, h.tenant, dto.RunRef)

	wantRunErr(t, err, http.StatusConflict, "is gone")
}

// The base is the merge base with the workspace's CURRENT commit, not a commit recorded
// when the session started: the workspace moving on does not move where the branch left
// it, and a branch that shares no history has no base to compare, a 409, not an empty diff.
func TestWorktreeDiffBaseIsTheMergeBaseWithTheWorkspace(t *testing.T) {
	t.Parallel()
	h, ctx := newWorktreeHarness(t)
	sha := handoffBranch(t, h)
	forkPoint := worktreeGitOut(t, h.repo, "rev-parse", "main")
	dto, err := h.launchFrom(sha)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.repo, "later.txt"), []byte("main moved on\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	worktreeGitOut(t, h.repo, "add", "later.txt")
	worktreeGitOut(t, h.repo, "commit", "-qm", "the workspace moves on")

	cmp, err := h.m.worktreeDiffRange(ctx, h.tenant, dto.RunRef)
	if err != nil {
		t.Fatal(err)
	}
	if cmp.base != forkPoint || cmp.head != sha || cmp.branch != dto.WorktreeBranch {
		t.Fatalf("compared %s..%s on %s, want %s..%s on %s", cmp.base, cmp.head, cmp.branch, forkPoint, sha, dto.WorktreeBranch)
	}

	root := worktreeGitOut(t, h.repo, "commit-tree", worktreeGitOut(t, h.repo, "rev-parse", "HEAD^{tree}"), "-m", "unrelated history")
	worktreeGitOut(t, h.repo, "branch", "unrelated/root", root)
	other, err := h.launchFrom("unrelated/root")
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.m.worktreeDiffRange(ctx, h.tenant, other.RunRef)
	wantRunErr(t, err, http.StatusConflict, "shares no history")
}

// The diff keeps the workspace's own rules for its files: only the allowed subpaths are
// listed or read, a posture that denies denies, and a file past the read limit is refused.
func TestWorktreeDiffKeepsTheWorkspacesFileRules(t *testing.T) {
	repo := gitRepoFixture(t)
	handed := branchWithCommit(t, repo, "work/handoff", map[string]string{
		"feature.txt": "outside the allowed subpath\n", "sub/new.txt": "inside\n",
		"huge.bin.txt": strings.Repeat("x", worktreeDiffMaxBlob+1),
	}, "sub/inner.txt")

	fr := &fakeRunner{initSID: "sess-diff-rules"}
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(fr), WithCredentialSource(staticCred()))
	if err := m.UseSessionWorktrees(t.TempDir(), ""); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "wt-diff-rules")
	open := func(workspace map[string]any) string {
		wr := h.doJSON("POST", "/v1/m/sessions/workspaces", admin, workspace, tenantHdr(tenant))
		if wr.code != http.StatusCreated {
			t.Fatalf("workspace = %d %s", wr.code, wr.raw)
		}
		ref, _ := wr.body["workspace_ref"].(string)
		r := h.doJSON("POST", "/v1/m/sessions/runs", admin, map[string]any{
			"provider_profile_ref": ensureRuntimeTestProfileRef(t, m, tenant),
			"transport":            "stream-json", "permission_mode": "default", "isolation": "native",
			"workspace_ref": ref, "worktree": true, "worktree_from": handed,
		}, tenantHdr(tenant))
		if r.code != http.StatusCreated {
			t.Fatalf("create = %d %s", r.code, r.raw)
		}
		run, _ := r.body["run_ref"].(string)
		return run
	}
	get := func(run, route string) resp {
		return h.do("GET", "/v1/m/sessions/runs/"+run+route, admin, tenantHdr(tenant))
	}

	scoped := open(map[string]any{"root_path": repo, "name": "scoped", "allow_subpaths": []string{"sub"}})
	list := get(scoped, "/diff")
	if list.code != http.StatusOK || strings.Contains(list.raw, "feature.txt") ||
		!strings.Contains(list.raw, "sub/new.txt") || !strings.Contains(list.raw, "sub/inner.txt") {
		t.Fatalf("a workspace limited to sub/ lists %s", list.raw)
	}
	if r := get(scoped, "/diff/file?path=feature.txt"); r.code != http.StatusNotFound {
		t.Fatalf("a path outside the allowed subpaths = %d %s, want 404", r.code, r.raw)
	}
	if r := get(scoped, "/diff/file?path=sub/new.txt"); r.code != http.StatusOK || r.body["modified"] != "inside\n" {
		t.Fatalf("a path inside = %d %s", r.code, r.raw)
	}

	// A folder is registered once: the other two workspaces are clones of the repository, which carry
	// the handed commit.
	clone := func() string {
		dir := filepath.Join(t.TempDir(), "repo")
		if out, err := exec.Command("git", "clone", "-q", repo, dir).CombinedOutput(); err != nil {
			t.Fatalf("git clone: %v\n%s", err, out)
		}
		return dir
	}
	whole := open(map[string]any{"root_path": clone(), "name": "whole"})
	if r := get(whole, "/diff/file?path=huge.bin.txt"); r.code != http.StatusRequestEntityTooLarge {
		t.Fatalf("a file past the limit = %d, want 413", r.code)
	}

	denied := open(map[string]any{"root_path": clone(), "name": "denying", "dlp_mode": "deny"})
	if r := get(denied, "/diff/file?path=sub/new.txt"); r.code != http.StatusForbidden {
		t.Fatalf("a workspace whose posture denies = %d %s, want 403", r.code, r.raw)
	}
}

// A session can write the repository's git config. A partial clone it plants would make
// git fetch a missing object through a remote of its choosing and run the ssh command it
// names, as the engine: the engine's git has no transport, so a missing object is an
// error and nothing runs.
func TestWorktreeDiffRunsNoTransportCommandFromTheRepositoryConfig(t *testing.T) {
	t.Parallel()
	h, ctx := newWorktreeHarness(t)
	sha := handoffBranch(t, h)
	if _, err := h.launchFrom(sha); err != nil {
		t.Fatal(err)
	}
	blob := worktreeGitOut(t, h.repo, "rev-parse", sha+":feature.txt")
	if err := os.Remove(filepath.Join(h.repo, ".git", "objects", blob[:2], blob[2:])); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "ran")
	script := filepath.Join(t.TempDir(), "ssh.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho ran >> "+marker+"\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{
		"core.repositoryformatversion": "1", "extensions.partialClone": "lazy",
		"remote.lazy.url": "ssh://example.invalid/repo", "remote.lazy.promisor": "true",
		"core.sshCommand": script,
	} {
		worktreeGitOut(t, h.repo, "config", k, v)
	}

	// The plant works: plain git asks the remote for the missing object.
	plain := exec.Command("git", "-C", h.repo, "cat-file", "-t", blob)
	plain.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
	_ = plain.Run()
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("the planted partial clone does not make plain git run its ssh command, so this test proves nothing: %v", err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}

	if _, _, _, _, err := worktreeBlobAt(ctx, h.repo, sha, "feature.txt", worktreeGitOutputLimit); err == nil {
		t.Fatal("a missing object was read without error")
	}
	if b, err := os.ReadFile(marker); err == nil {
		t.Fatalf("the engine's git ran a command the repository config named:\n%s", b)
	}
}

// TestFolderSessionDiffComparesHeadWithTheWorkingTree: a session that works in its Git
// folder itself, with no worktree of its own, sees what it changed against the folder's
// HEAD: a modified tracked file, a deleted one and an untracked new one, each file's two
// sides through the workspace's own governed reads.
func TestFolderSessionDiffComparesHeadWithTheWorkingTree(t *testing.T) {
	confine.RequireLandlock(t, 0)
	repo := gitRepoFixture(t)
	m := New(WithConfinement([]string{t.TempDir()}, true))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "folder-diff")
	workspace, _ := launchTargetWorkspaces(t, m, tenant)
	ws := registerTestWorkspace(t, m, tenant, repo)
	seedLaunchTargetRun(t, m, tenant, workspace, "folder-run", nil, func(rec model.Record) {
		rec[colRunWorkspacePath] = repo
		rec[colWorkspaceRef] = ws
		rec[colState] = stateStopped
		rec[colPermissionMode] = "dontAsk"
	})
	fixtureWrite(t, repo, "README", "changed in session\n")
	fixtureWrite(t, repo, "notes.txt", "new note\n")
	fixtureWrite(t, repo, ".gitignore", ".env\n")
	fixtureWrite(t, repo, ".env", "TOKEN=not-a-change\n")
	if err := os.Remove(filepath.Join(repo, "sub", "inner.txt")); err != nil {
		t.Fatal(err)
	}
	base := "/v1/m/sessions/runs/folder-run/diff"
	got := h.do("GET", base, admin, tenantHdr(tenant))
	if got.code != http.StatusOK || got.body["working_tree"] != true || got.body["head"] != "" || got.body["branch"] != "main" {
		t.Fatalf("folder diff = %d %s, want 200 on branch main, working_tree true and no head commit", got.code, got.raw)
	}
	if b, _ := got.body["base"].(string); !validGitObjectID(b) {
		t.Fatalf("base = %q, want HEAD's commit id", b)
	}
	status := map[string]string{}
	for _, f := range got.body["files"].([]any) {
		row := f.(map[string]any)
		status[row["path"].(string)] = row["status"].(string)
	}
	if want := map[string]string{".gitignore": "added", "README": "modified", "notes.txt": "added", "sub/inner.txt": "deleted"}; fmt.Sprint(status) != fmt.Sprint(want) {
		t.Fatalf("files = %v, want %v", status, want)
	}
	for file, want := range map[string][2]string{
		"README":        {"base\n", "changed in session\n"},
		"notes.txt":     {"", "new note\n"},
		"sub/inner.txt": {"inner\n", ""},
	} {
		r := h.do("GET", base+"/file?path="+url.QueryEscape(file), admin, tenantHdr(tenant))
		if r.code != http.StatusOK || r.body["original"] != want[0] || r.body["modified"] != want[1] || r.body["status"] != status[file] {
			t.Errorf("%s = %d %s, want original %q and modified %q", file, r.code, r.raw, want[0], want[1])
		}
	}
	// Only a listed change is read: not the repository's own files, an ignored file or
	// an unchanged one.
	for _, file := range []string{".git/config", ".env", "sub"} {
		if r := h.do("GET", base+"/file?path="+url.QueryEscape(file), admin, tenantHdr(tenant)); r.code != http.StatusNotFound {
			t.Errorf("%s = %d %s, want 404: it is not a change", file, r.code, r.raw)
		}
	}
}

// TestFolderSessionDiffNamesWhyItCannotCompare: a folder session's diff answers 409 with
// a code that says why, so the console can say it: a repository with no commit yet
// (no_commit), and a session folder that no longer matches its workspace
// (folder_mismatch).
func TestFolderSessionDiffNamesWhyItCannotCompare(t *testing.T) {
	confine.RequireLandlock(t, 0)
	unborn, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	worktreeGitOut(t, unborn, "init", "-q", "-b", "main")
	moved := gitRepoFixture(t)
	m := New(WithConfinement([]string{t.TempDir()}, true))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "folder-diff-codes")
	workspace, _ := launchTargetWorkspaces(t, m, tenant)
	for run, folders := range map[string][2]string{
		"unborn-run": {unborn, unborn},
		"moved-run":  {moved, gitRepoFixture(t)},
	} {
		ws := registerTestWorkspace(t, m, tenant, folders[0])
		seedLaunchTargetRun(t, m, tenant, workspace, run, nil, func(rec model.Record) {
			rec[colRunWorkspacePath] = folders[1]
			rec[colWorkspaceRef] = ws
			rec[colState] = stateStopped
			rec[colPermissionMode] = "dontAsk"
		})
	}
	for run, want := range map[string]string{"unborn-run": "no_commit", "moved-run": "folder_mismatch"} {
		r := h.do("GET", "/v1/m/sessions/runs/"+run+"/diff", admin, tenantHdr(tenant))
		errBody, _ := r.body["error"].(map[string]any)
		if r.code != http.StatusConflict || errBody["code"] != want {
			t.Errorf("%s diff = %d %s, want 409 with code %s", run, r.code, r.raw, want)
		}
	}
}

// TestFolderSessionDiffSaysTheFolderIsNotAGitRepository: a folder session whose folder
// is not a Git repository answers 404, as it always has, with its own code, so the
// console tells it from a session that is not there.
func TestFolderSessionDiffSaysTheFolderIsNotAGitRepository(t *testing.T) {
	confine.RequireLandlock(t, 0)
	plain, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := New(WithConfinement([]string{t.TempDir()}, true))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "folder-diff-not-git")
	workspace, _ := launchTargetWorkspaces(t, m, tenant)
	ws := registerTestWorkspace(t, m, tenant, plain)
	seedLaunchTargetRun(t, m, tenant, workspace, "plain-run", nil, func(rec model.Record) {
		rec[colRunWorkspacePath] = plain
		rec[colWorkspaceRef] = ws
		rec[colState] = stateStopped
		rec[colPermissionMode] = "dontAsk"
	})
	r := h.do("GET", "/v1/m/sessions/runs/plain-run/diff", admin, tenantHdr(tenant))
	errBody, _ := r.body["error"].(map[string]any)
	if r.code != http.StatusNotFound || errBody["code"] != "not_a_git_repository" {
		t.Errorf("diff = %d %s, want 404 with code not_a_git_repository", r.code, r.raw)
	}
}

// TestFolderSessionDiffListsARealRepositorysChanges: a folder session's diff on a
// repository shaped like a real one (a binary file, a rename, a file with no trailing
// newline, CRLF lines, a large file, a submodule) lists every change with its counts,
// from the session's first turn, when all it did was create a file nobody tracks yet.
func TestFolderSessionDiffListsARealRepositorysChanges(t *testing.T) {
	confine.RequireLandlock(t, 0)
	repo := gitRepoFixture(t)
	var big strings.Builder
	for i := range 20000 {
		fmt.Fprintf(&big, "line %d\n", i)
	}
	fixtureWrite(t, repo, "image.bin", "PNG\x00\x01\x02binary")
	fixtureWrite(t, repo, "old-name.txt", "moved\nalong\n")
	fixtureWrite(t, repo, "tail.txt", "a\nb\n")
	fixtureWrite(t, repo, "crlf.txt", "one\r\ntwo\r\n")
	fixtureWrite(t, repo, "big.txt", big.String())
	worktreeGitOut(t, repo, "add", ".")
	// A submodule as a clone leaves it: the gitlink is committed, its folder empty.
	commit := worktreeGitOut(t, repo, "rev-parse", "HEAD")
	worktreeGitOut(t, repo, "update-index", "--add", "--cacheinfo", "160000,"+commit+",vendor/lib")
	if err := os.MkdirAll(filepath.Join(repo, "vendor", "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	worktreeGitOut(t, repo, "commit", "-qm", "a real repository")

	m := New(WithConfinement([]string{t.TempDir()}, true))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "folder-diff-real")
	workspace, _ := launchTargetWorkspaces(t, m, tenant)
	ws := registerTestWorkspace(t, m, tenant, repo)
	seedLaunchTargetRun(t, m, tenant, workspace, "real-run", nil, func(rec model.Record) {
		rec[colRunWorkspacePath] = repo
		rec[colWorkspaceRef] = ws
		rec[colState] = stateStopped
		rec[colPermissionMode] = "dontAsk"
	})
	type row struct {
		status string
		counts string
	}
	diff := func() map[string]row {
		t.Helper()
		got := h.do("GET", "/v1/m/sessions/runs/real-run/diff", admin, tenantHdr(tenant))
		if got.code != http.StatusOK {
			t.Fatalf("folder diff = %d %s, want 200", got.code, got.raw)
		}
		rows := map[string]row{}
		for _, f := range got.body["files"].([]any) {
			r := f.(map[string]any)
			counts := "none"
			if a, ok := r["added"].(float64); ok {
				counts = fmt.Sprintf("+%v -%v", a, r["removed"])
			}
			rows[r["path"].(string)] = row{r["status"].(string), counts}
		}
		return rows
	}

	// The first turn: one new file, untracked, and nothing tracked changed.
	fixtureWrite(t, repo, "notes.txt", "new note\n")
	if got, want := diff(), map[string]row{"notes.txt": {"added", "none"}}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("first turn files = %v, want %v", got, want)
	}

	// Later turns: every kind of change a developer makes.
	fixtureWrite(t, repo, "image.bin", "PNG\x00\x03\x04changed")
	worktreeGitOut(t, repo, "mv", "old-name.txt", "new-name.txt")
	fixtureWrite(t, repo, "tail.txt", "a\nb")
	fixtureWrite(t, repo, "crlf.txt", "one\r\nTWO\r\n")
	fixtureWrite(t, repo, "big.txt", big.String()+"one more\n")
	if err := os.Remove(filepath.Join(repo, "README")); err != nil {
		t.Fatal(err)
	}
	want := map[string]row{
		"README":       {"deleted", "+0 -1"},
		"big.txt":      {"modified", "+1 -0"},
		"crlf.txt":     {"modified", "+1 -1"},
		"image.bin":    {"modified", "none"},
		"new-name.txt": {"added", "+2 -0"},
		"notes.txt":    {"added", "none"},
		"old-name.txt": {"deleted", "+0 -2"},
		"tail.txt":     {"modified", "+1 -1"},
	}
	if got := diff(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("files = %v, want %v", got, want)
	}
}

// folderDiffFixture is a stopped folder session over repo, as the folder diff tests seed it:
// a run named run, its folder registered with the given allowed subpaths.
func folderDiffFixture(t *testing.T, repo string, allow []string) (h *harness, admin string, tenant model.TenantID, run string) {
	t.Helper()
	m := New(WithConfinement([]string{t.TempDir()}, true))
	h = newHarness(t, m)
	admin = h.adminLogin()
	tenant = h.createOrg(admin, "folder-diff-fixture")
	workspace, _ := launchTargetWorkspaces(t, m, tenant)
	dto, err := m.createWorkspace(context.Background(), tenant, CreateWorkspaceParams{
		RootPath: repo, AllowSubpaths: allow, Actor: "user:u1", ActorKind: "user",
	})
	if err != nil {
		t.Fatalf("register %q: %v", repo, err)
	}
	run = "fixture-run"
	seedLaunchTargetRun(t, m, tenant, workspace, run, nil, func(rec model.Record) {
		rec[colRunWorkspacePath] = repo
		rec[colWorkspaceRef] = dto.WorkspaceRef
		rec[colState] = stateStopped
		rec[colPermissionMode] = "dontAsk"
	})
	return h, admin, tenant, run
}

// A folder diff whose raw listing is longer than the 64 KiB cap of the worktree route is not
// cut: the confined Git behind it fails past 1 MiB instead of cutting, so a complete listing
// of 120 changes with long paths (about 84 KB raw, 73 KB of line counts) lists every one with
// its counts and does not say truncated.
func TestFolderSessionDiffOfALongListingIsNotCut(t *testing.T) {
	confine.RequireLandlock(t, 0)
	repo := gitRepoFixture(t)
	const files = 120
	dir := strings.Repeat(strings.Repeat("d", 100)+"/", 5)
	name := func(i int) string { return dir + strings.Repeat("n", 90) + fmt.Sprintf("%03d.txt", i) }
	for i := 0; i < files; i++ {
		fixtureWrite(t, repo, name(i), "one\n")
	}
	worktreeGitOut(t, repo, "add", ".")
	worktreeGitOut(t, repo, "commit", "-qm", "many long paths")
	for i := 0; i < files; i++ {
		fixtureWrite(t, repo, name(i), "one\ntwo\n")
	}
	h, admin, tenant, run := folderDiffFixture(t, repo, nil)
	got := h.do("GET", "/v1/m/sessions/runs/"+run+"/diff", admin, tenantHdr(tenant))
	list, _ := got.body["files"].([]any)
	if got.code != http.StatusOK || len(list) != files || got.body["truncated"] != false {
		t.Fatalf("%d changed files listed %d (truncated=%v, status %d), want all of them and no cut", files, len(list), got.body["truncated"], got.code)
	}
	for _, f := range list {
		row := f.(map[string]any)
		if row["added"] != float64(1) || row["removed"] != float64(0) {
			t.Fatalf("%v has counts +%v -%v, want +1 -0 for every listed file", row["path"], row["added"], row["removed"])
		}
	}
}

// A folder session of a workspace limited to allowed subpaths lists and reads only changes
// under them: a tracked edit, a deletion and an untracked file outside are not there, and
// the file route answers for them as for a path that is not a change.
func TestFolderSessionDiffKeepsToTheAllowedSubpaths(t *testing.T) {
	confine.RequireLandlock(t, 0)
	repo := gitRepoFixture(t)
	fixtureWrite(t, repo, "README", "changed outside\n")
	fixtureWrite(t, repo, "outside.txt", "untracked outside\n")
	fixtureWrite(t, repo, "sub/inner.txt", "changed inside\n")
	fixtureWrite(t, repo, "sub/new.txt", "untracked inside\n")
	h, admin, tenant, run := folderDiffFixture(t, repo, []string{"sub"})
	base := "/v1/m/sessions/runs/" + run + "/diff"
	got := h.do("GET", base, admin, tenantHdr(tenant))
	status := map[string]string{}
	files, _ := got.body["files"].([]any)
	for _, f := range files {
		row := f.(map[string]any)
		status[row["path"].(string)] = row["status"].(string)
	}
	if want := map[string]string{"sub/inner.txt": "modified", "sub/new.txt": "added"}; got.code != http.StatusOK || fmt.Sprint(status) != fmt.Sprint(want) {
		t.Fatalf("a workspace limited to sub/ lists %v (%d %s), want %v", status, got.code, got.raw, want)
	}
	for file, want := range map[string]int{"sub/inner.txt": http.StatusOK, "sub/new.txt": http.StatusOK, "README": http.StatusNotFound, "outside.txt": http.StatusNotFound} {
		if r := h.do("GET", base+"/file?path="+url.QueryEscape(file), admin, tenantHdr(tenant)); r.code != want {
			t.Errorf("%s = %d %s, want %d", file, r.code, r.raw, want)
		}
	}
}

// A submodule as a developer has it: its folder is a populated repository, and the commit it
// is at moved after the gitlink was committed. The listing names the submodule as one modified
// path, with the one-line count git gives a moved "Subproject commit", and none of the files
// inside it.
func TestFolderSessionDiffListsAPopulatedSubmodule(t *testing.T) {
	confine.RequireLandlock(t, 0)
	repo := gitRepoFixture(t)
	inner := filepath.Join(repo, "vendor", "lib")
	if err := os.MkdirAll(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	worktreeGitOut(t, inner, "init", "-q", "-b", "main")
	fixtureWrite(t, inner, "lib.go", "package lib\n")
	worktreeGitOut(t, inner, "add", ".")
	worktreeGitOut(t, inner, "commit", "-qm", "lib")
	worktreeGitOut(t, repo, "add", "vendor/lib")
	worktreeGitOut(t, repo, "commit", "-qm", "the submodule")
	fixtureWrite(t, inner, "lib.go", "package lib\n\nvar Moved = true\n")
	worktreeGitOut(t, inner, "commit", "-qam", "moves the submodule")
	h, admin, tenant, run := folderDiffFixture(t, repo, nil)
	got := h.do("GET", "/v1/m/sessions/runs/"+run+"/diff", admin, tenantHdr(tenant))
	files, _ := got.body["files"].([]any)
	if got.code != http.StatusOK || len(files) != 1 {
		t.Fatalf("a moved submodule: %d %s, want 200 and one changed path", got.code, got.raw)
	}
	row := files[0].(map[string]any)
	if row["path"] != "vendor/lib" || row["status"] != "modified" || row["added"] != float64(1) || row["removed"] != float64(1) || got.body["truncated"] != false {
		t.Fatalf("the submodule's row = %v (truncated=%v), want vendor/lib modified, +1 -1", row, got.body["truncated"])
	}
}

// Output is taken for a cut only when it fills the cap its caller read it under: the worktree
// route's git call cuts at 64 KiB, the folder route's confined git fails at 1 MiB instead (cap 0).
func TestWorktreeDiffListingIsCutOnlyAtTheCallersCap(t *testing.T) {
	const id = "1111111111111111111111111111111111111111"
	var raw, numstat string
	for _, p := range []string{"a.txt", "b.txt", "c.txt"} {
		raw += ":100644 100644 " + id + " " + id + " M\x00" + p + "\x00"
		numstat += "1\t0\t" + p + "\x00"
	}
	for _, tc := range []struct {
		name      string
		limit     int
		wantFiles int
		wantCut   bool
	}{
		{"a cap the output does not fill", len(raw) + 1, 3, false},
		{"a caller whose git fails instead of cutting", 0, 3, false},
		{"a cap the output fills", len(raw), 2, true},
	} {
		files, cut := worktreeDiffFiles(raw, nil, tc.limit)
		if len(files) != tc.wantFiles || cut != tc.wantCut {
			t.Errorf("%s: listed %d files (truncated=%v), want %d (%v)", tc.name, len(files), cut, tc.wantFiles, tc.wantCut)
		}
	}
	for _, tc := range []struct {
		name      string
		limit     int
		wantCount int
	}{
		{"a cap the output does not fill", len(numstat) + 1, 3},
		{"a caller whose git fails instead of cutting", 0, 3},
		{"a cap the output fills", len(numstat), 2},
	} {
		files, _ := worktreeDiffFiles(raw, nil, 0)
		if err := applyLineCounts(numstat, files, tc.limit); err != nil {
			t.Fatal(err)
		}
		counted := 0
		for _, f := range files {
			if f.Added != nil {
				counted++
			}
		}
		if counted != tc.wantCount {
			t.Errorf("%s: %d files counted, want %d", tc.name, counted, tc.wantCount)
		}
	}
}
