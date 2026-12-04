// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// gitStopsOnConflict runs a Git command in dir that must stop on a conflict.
func gitStopsOnConflict(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=K4A1", "-c", "user.email=k4a1@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.editor=true", "-C", dir}, args...)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LANG=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("git %v did not stop on a conflict: %s", args, out)
	}
}

// conflictFixture is gitRepoFixture with README changed on main and on branch other:
// merging other stops on README.
func conflictFixture(t *testing.T) string {
	t.Helper()
	repo := gitRepoFixture(t)
	worktreeGitOut(t, repo, "switch", "-q", "-c", "other")
	fixtureWrite(t, repo, "README", "theirs\n")
	worktreeGitOut(t, repo, "commit", "-qam", "theirs")
	worktreeGitOut(t, repo, "switch", "-q", "main")
	fixtureWrite(t, repo, "README", "ours\n")
	worktreeGitOut(t, repo, "commit", "-qam", "ours")
	return repo
}

func fileDigest(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		return "absent"
	}
	return string(raw)
}

// Row 4, «Resolve conflicts»: a paused merge shows in the status with its conflicted
// files; the file's base, ours, theirs and work-tree texts are read without changing
// anything; the person resolves it by hand, continues, and aborts another, under the
// permission, tenant, work lease and audit of every session Git write.
func TestSessionGitResolvesAPausedMergeHTTP(t *testing.T) {
	confine.RequireLandlock(t, 0)
	repo := conflictFixture(t)
	gitStopsOnConflict(t, repo, "merge", "--no-edit", "other")

	m := New(WithConfinement([]string{t.TempDir()}, true))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "git-conflicts")
	workspace, _ := launchTargetWorkspaces(t, m, tenant)
	ws := registerTestWorkspace(t, m, tenant, repo)
	seedLaunchTargetRun(t, m, tenant, workspace, "conflict-run", nil, func(rec model.Record) {
		rec[colRunWorkspacePath] = repo
		rec[colWorkspaceRef] = ws
		rec[colState] = stateStopped
		rec[colPermissionMode] = "dontAsk"
	})
	base := "/v1/m/sessions/runs/conflict-run/git"
	doc := api.ModuleOpenAPIDocument([]api.Module{m})
	statusOp := doc["paths"].(map[string]any)["/v1/m/sessions/runs/{ref}/git"].(map[string]any)["get"].(map[string]any)

	// Reading the paused merge changes nothing.
	index, mergeHead := fileDigest(t, filepath.Join(repo, ".git", "index")), fileDigest(t, filepath.Join(repo, ".git", "MERGE_HEAD"))
	got := h.do("GET", base, admin, tenantHdr(tenant))
	if got.code != http.StatusOK {
		t.Fatalf("status: %d %s", got.code, got.raw)
	}
	assertPublished(t, "Git status of a paused merge", statusOp, got)
	if op, _ := got.body["operation"].(map[string]any); op["kind"] != "merge" {
		t.Fatalf("operation = %v, want merge", got.body["operation"])
	}
	if !strings.Contains(got.raw, `"path":"README","index":"U","worktree":"U"`) {
		t.Fatalf("status names no conflicted README: %s", got.raw)
	}
	read := h.do("GET", base+"?path=README", admin, tenantHdr(tenant))
	if read.code != http.StatusOK {
		t.Fatalf("conflict read: %d %s", read.code, read.raw)
	}
	assertPublished(t, "Git status with a conflict", statusOp, read)
	conflict, _ := read.body["conflict"].(map[string]any)
	if conflict["text"] != true || conflict["base"] != "base\n" || conflict["ours"] != "ours\n" || conflict["theirs"] != "theirs\n" ||
		!strings.Contains(conflict["working"].(string), "<<<<<<<") || read.body["hunks"] != nil {
		t.Fatalf("conflict = %s", read.raw)
	}
	if fileDigest(t, filepath.Join(repo, ".git", "index")) != index || fileDigest(t, filepath.Join(repo, ".git", "MERGE_HEAD")) != mergeHead {
		t.Fatal("reading the paused merge changed the repository")
	}

	// A viewer does not reach a session it did not start: every act answers as its read (404).
	reader := h.viewerToken(admin, tenant, "conflict-reader@example.invalid")
	resolve := map[string]any{"path": "README", "content": "ours and theirs\n"}
	for _, action := range []string{"resolve", "continue", "abort"} {
		if got := h.doJSON("POST", base+"/"+action, reader, resolve, tenantHdr(tenant)); got.code != http.StatusNotFound {
			t.Fatalf("reader %s: %d %s", action, got.code, got.raw)
		}
	}
	other := h.createOrg(admin, "other-conflict-tenant")
	if got := h.doJSON("POST", base+"/resolve", admin, resolve, tenantHdr(other)); got.code != http.StatusNotFound {
		t.Fatalf("foreign resolve: %d %s", got.code, got.raw)
	}
	for name, body := range map[string]map[string]any{
		"outside":       {"path": "../README", "side": "ours"},
		"neither":       {"path": "README"},
		"both":          {"path": "README", "side": "ours", "content": "x\n"},
		"unknown side":  {"path": "README", "side": "--theirs"},
		"no path":       {"side": "ours"},
		"git directory": {"path": ".git/MERGE_HEAD", "content": "x\n"},
	} {
		if got := h.doJSON("POST", base+"/resolve", admin, body, tenantHdr(tenant)); got.code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", name, got.code, got.raw)
		}
	}
	if got := h.doJSON("POST", base+"/resolve", admin, map[string]any{"path": "sub/inner.txt", "side": "ours"}, tenantHdr(tenant)); got.code != http.StatusConflict {
		t.Fatalf("a file with no conflict: %d %s, want 409", got.code, got.raw)
	}
	if fileDigest(t, filepath.Join(repo, ".git", "index")) != index {
		t.Fatal("a refused request changed the index")
	}

	got = h.doJSON("POST", base+"/resolve", admin, resolve, tenantHdr(tenant))
	if got.code != http.StatusOK {
		t.Fatalf("resolve: %d %s", got.code, got.raw)
	}
	assertPublished(t, "resolve", runControlOperation(t, doc, "/runs/{ref}/git/resolve"), got)
	if raw := fileDigest(t, filepath.Join(repo, "README")); raw != "ours and theirs\n" {
		t.Fatalf("README = %q", raw)
	}
	got = h.doJSON("POST", base+"/continue", admin, map[string]any{}, tenantHdr(tenant))
	if got.code != http.StatusOK {
		t.Fatalf("continue: %d %s", got.code, got.raw)
	}
	assertPublished(t, "continue", runControlOperation(t, doc, "/runs/{ref}/git/continue"), got)
	if parents := strings.Fields(worktreeGitOut(t, repo, "log", "-1", "--format=%P")); len(parents) != 2 {
		t.Fatalf("continue made no merge commit: %v", parents)
	}
	if got := h.do("GET", base, admin, tenantHdr(tenant)); got.body["operation"] != nil {
		t.Fatalf("operation after continue = %v", got.body["operation"])
	}
	if got := h.doJSON("POST", base+"/continue", admin, map[string]any{}, tenantHdr(tenant)); got.code != http.StatusConflict {
		t.Fatalf("continue with nothing paused: %d %s, want 409", got.code, got.raw)
	}

	// Another merge stops; abort puts the branch back.
	worktreeGitOut(t, repo, "switch", "-q", "-c", "again", "other~1")
	fixtureWrite(t, repo, "README", "again\n")
	worktreeGitOut(t, repo, "commit", "-qam", "again")
	worktreeGitOut(t, repo, "switch", "-q", "main")
	head := worktreeGitOut(t, repo, "rev-parse", "HEAD")
	gitStopsOnConflict(t, repo, "merge", "--no-edit", "again")
	got = h.doJSON("POST", base+"/abort", admin, map[string]any{}, tenantHdr(tenant))
	if got.code != http.StatusOK {
		t.Fatalf("abort: %d %s", got.code, got.raw)
	}
	assertPublished(t, "abort", runControlOperation(t, doc, "/runs/{ref}/git/abort"), got)
	if now := worktreeGitOut(t, repo, "rev-parse", "HEAD"); now != head || fileDigest(t, filepath.Join(repo, ".git", "MERGE_HEAD")) != "absent" {
		t.Fatalf("abort left HEAD %s (want %s) or MERGE_HEAD", now, head)
	}

	sealed := map[string]int{}
	err := m.Data.View(t.Context(), tenant, func(sc store.Scope) error {
		return sc.Audit().Walk(t.Context(), 0, func(ev model.AuditEvent) error {
			sealed[ev.Action]++
			return nil
		})
	})
	for _, action := range []string{"sessions.workspace.git-resolve", "sessions.workspace.git-continue", "sessions.workspace.git-abort"} {
		if err != nil || sealed[action] < 1 {
			t.Errorf("audit = %v %v, want %s", sealed, err, action)
		}
	}
}
