// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

func gitPanelFixture(t *testing.T) sessionGit {
	t.Helper()
	confine.RequireLandlock(t, 0)
	repo := gitRepoFixture(t)
	m := New(WithConfinement([]string{t.TempDir()}, true))
	return sessionGit{module: m, dir: repo, preset: PresetEditsAndCommands}
}

// A paused rebase continues as the person, and one whose remaining steps run commands
// is refused: the engine does not run a command the session's tool wrote.
// Continuing this rebase runs session Git under Linux Landlock.
func TestSessionGitContinuesARebaseAndRefusesItsCommands(t *testing.T) {
	g := gitPanelFixture(t)
	repo := conflictFixture(t)
	g.dir = repo
	ctx := t.Context()
	p := auth.Principal{Kind: auth.KindUser, DisplayName: "Session Person", Email: "person@example.invalid"}
	worktreeGitOut(t, repo, "switch", "-q", "other")
	gitStopsOnConflict(t, repo, "rebase", "main")
	if kind := g.operation(); kind != "rebase" {
		t.Fatalf("operation = %q, want rebase", kind)
	}
	if err := g.resolve(ctx, "README", "theirs", nil); err != nil {
		t.Fatal(err)
	}
	if err := g.continueOperation(ctx, p); err != nil {
		t.Fatal(err)
	}
	if got := worktreeGitOut(t, repo, "log", "-1", "--format=%cn|%s"); got != "Session Person|theirs" || g.operation() != "" {
		t.Fatalf("rebased = %q, operation %q", got, g.operation())
	}

	marker := filepath.Join(t.TempDir(), "ran")
	worktreeGitOut(t, repo, "reset", "-q", "--hard", "other@{1}")
	gitStopsOnConflict(t, repo, "rebase", "--exec", "touch "+marker, "main")
	if err := g.resolve(ctx, "README", "theirs", nil); err != nil {
		t.Fatal(err)
	}
	if err := g.continueOperation(ctx, p); statusOf(err) != http.StatusConflict {
		t.Fatalf("continue with exec steps = %v, want 409", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("the rebase's command ran")
	}
	if err := g.continueOperation(ctx, auth.Principal{}); err == nil {
		t.Fatal("continue without a person accepted")
	}
	g.preset = PresetReadOnly
	if err := g.abortOperation(ctx); statusOf(err) != http.StatusForbidden {
		t.Fatalf("read-only abort = %v, want 403", err)
	}
	if g.operation() != "rebase" {
		t.Fatal("a refused abort ended the rebase")
	}
}

// Reading real Git hunks uses Linux Landlock even in a read-only session.
func TestSessionGitReadOnlySessionCannotStageAHunk(t *testing.T) {
	g := gitPanelFixture(t)
	fixtureWrite(t, g.dir, "README", "changed\n")
	ctx := t.Context()
	hunks, err := g.hunks(ctx, "README")
	if err != nil || len(hunks.Unstaged) != 1 {
		t.Fatalf("hunks = %+v %v", hunks, err)
	}
	g.preset = PresetReadOnly
	if hunks, err := g.hunks(ctx, "README"); err != nil || len(hunks.Unstaged) != 1 {
		t.Fatalf("read-only hunks = %+v %v", hunks, err)
	}
	if err := g.stageHunk(ctx, "README", hunks.Unstaged[0].ID, false); statusOf(err) != http.StatusForbidden {
		t.Fatalf("read-only stage hunk = %v, want 403", err)
	}
	if staged := worktreeGitOut(t, g.dir, "diff", "--cached"); staged != "" {
		t.Fatalf("a read-only session staged %q", staged)
	}
}

func TestSessionGitActions(t *testing.T) {
	g := gitPanelFixture(t)
	ctx := context.Background()
	principal := auth.Principal{Kind: auth.KindUser, DisplayName: "Session Author", Email: "session@example.invalid"}
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(g.dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("README", "changed\n")
	write("new file.txt", "new\n")
	status, err := g.status(ctx)
	if err != nil || len(status.Files) != 2 || status.Branch != "main" {
		t.Fatalf("status=%+v err=%v", status, err)
	}
	if err := g.stage(ctx, []string{"README", "new file.txt"}, false); err != nil {
		t.Fatal(err)
	}
	status, err = g.status(ctx)
	if err != nil || len(status.Files) != 2 || status.Files[0].Index == " " {
		t.Fatalf("staged=%+v err=%v", status, err)
	}
	if err := g.stage(ctx, []string{"README"}, true); err != nil {
		t.Fatal(err)
	}
	if got := worktreeGitOut(t, g.dir, "diff", "--cached", "--name-only"); got != "new file.txt" {
		t.Fatalf("unstage changed other paths: %q", got)
	}
	if raw, err := os.ReadFile(filepath.Join(g.dir, "README")); err != nil || string(raw) != "changed\n" {
		t.Fatalf("unstage discarded working contents: %q %v", raw, err)
	}
	if err := g.commit(ctx, "Add the session file", principal); err != nil {
		t.Fatal(err)
	}
	if got := worktreeGitOut(t, g.dir, "log", "-1", "--format=%an <%ae>|%cn <%ce>|%s"); got != "Session Author <session@example.invalid>|Session Author <session@example.invalid>|Add the session file" {
		t.Fatalf("profile identity: %q", got)
	}
	if err := g.branch(ctx, "session/topic", true); err != nil {
		t.Fatal(err)
	}
	status, err = g.status(ctx)
	if err != nil || status.Branch != "session/topic" || strings.Join(status.Branches, ",") != "main,session/topic" {
		t.Fatalf("branches=%+v err=%v", status, err)
	}
	if err := g.branch(ctx, "main", false); err != nil {
		t.Fatal(err)
	}
	if got := worktreeGitOut(t, g.dir, "branch", "--show-current"); got != "main" {
		t.Fatalf("switch=%q", got)
	}
	if err := g.branch(ctx, "--force", true); err == nil {
		t.Fatal("option accepted as a branch")
	}
	if err := g.stage(ctx, []string{"../escape"}, false); err == nil {
		t.Fatal("path left session")
	}
	if err := g.commit(ctx, "", principal); err == nil {
		t.Fatal("empty message accepted")
	}
	if err := g.commit(ctx, "message", auth.Principal{}); err == nil {
		t.Fatal("commit without user identity accepted")
	}
}

// A session folder that is not a Git repository is made one from the session, under the
// same confinement as every session Git command: status says it is none (404), init makes
// it one on branch main, a second init is refused, and a read-only session cannot init.
func TestSessionGitInitializesAFolder(t *testing.T) {
	confine.RequireLandlock(t, 0)
	ctx := context.Background()
	m := New(WithConfinement([]string{t.TempDir()}, true))
	g := sessionGit{module: m, dir: t.TempDir(), preset: PresetEditsAndCommands}
	if _, err := g.status(ctx); statusOf(err) != http.StatusNotFound {
		t.Fatalf("status of a plain folder = %v, want 404", err)
	}
	if err := g.initialize(ctx); err != nil {
		t.Fatalf("init: %v", err)
	}
	if status, err := g.status(ctx); err != nil || status.Branch != "main" {
		t.Fatalf("status after init = %+v, %v; want branch main", status, err)
	}
	if err := g.initialize(ctx); statusOf(err) != http.StatusConflict {
		t.Fatalf("second init = %v, want 409", err)
	}
	ro := sessionGit{module: m, dir: t.TempDir(), preset: PresetReadOnly}
	if err := ro.initialize(ctx); statusOf(err) != http.StatusForbidden {
		t.Fatalf("read-only init = %v, want 403", err)
	}
	if _, err := os.Stat(filepath.Join(ro.dir, ".git")); !os.IsNotExist(err) {
		t.Fatalf("a refused init wrote .git: %v", err)
	}
}

func TestSessionGitUnbornAndLiteralPaths(t *testing.T) {
	g := gitPanelFixture(t)
	g.dir = t.TempDir()
	worktreeGitOut(t, g.dir, "init", "-q", "-b", "main")
	for _, name := range []string{"one.txt", "two.txt", ":(glob)*", "line\nbreak.txt"} {
		if err := os.WriteFile(filepath.Join(g.dir, name), []byte("new\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := g.stage(t.Context(), []string{":(glob)*"}, false); err != nil {
		t.Fatal(err)
	}
	if got := worktreeGitOut(t, g.dir, "diff", "--cached", "--name-only"); got != ":(glob)*" {
		t.Fatalf("pathspec expanded: %q", got)
	}
	if err := g.stage(t.Context(), []string{":(glob)*"}, true); err != nil {
		t.Fatal(err)
	}
	if got := worktreeGitOut(t, g.dir, "diff", "--cached", "--name-only"); got != "" {
		t.Fatalf("unborn unstage=%q", got)
	}
	if err := g.stage(t.Context(), []string{":(glob)*", "two.txt"}, false); err != nil {
		t.Fatal(err)
	}
	fixtureWrite(t, g.dir, ":(glob)*", "edited after staging\n")
	if err := g.stage(t.Context(), []string{":(glob)*"}, true); err != nil {
		t.Fatalf("unstage edited unborn file: %v", err)
	}
	if got := worktreeGitOut(t, g.dir, "diff", "--cached", "--name-only"); got != "two.txt" {
		t.Fatalf("unstage changed unrelated staged file: %q", got)
	}
	if got := worktreeGitOut(t, g.dir, "show", ":two.txt"); got != "new" {
		t.Fatalf("unrelated staged contents changed: %q", got)
	}
	if raw, err := os.ReadFile(filepath.Join(g.dir, ":(glob)*")); err != nil || string(raw) != "edited after staging\n" {
		t.Fatalf("unborn unstage discarded later edit: %q %v", raw, err)
	}
	if err := g.stage(t.Context(), []string{":(glob)*"}, false); err != nil {
		t.Fatal(err)
	}
	fixtureWrite(t, g.dir, ":(glob)*", "edited again after staging\n")
	if err := g.stage(t.Context(), []string{":(glob)*", "two.txt"}, true); err != nil {
		t.Fatalf("unstage mixed unborn selection: %v", err)
	}
	if got := worktreeGitOut(t, g.dir, "diff", "--cached", "--name-only"); got != "" {
		t.Fatalf("mixed unborn selection remains staged: %q", got)
	}
	if raw, err := os.ReadFile(filepath.Join(g.dir, ":(glob)*")); err != nil || string(raw) != "edited again after staging\n" {
		t.Fatalf("mixed unborn unstage discarded later edit: %q %v", raw, err)
	}
	status, err := g.status(t.Context())
	if err != nil || len(status.Files) != 4 || status.Branch != "main" {
		t.Fatalf("unborn status=%+v err=%v", status, err)
	}
}

func TestSessionGitPolicyAndHostileConfiguration(t *testing.T) {
	g := gitPanelFixture(t)
	g.preset = PresetReadOnly
	if err := g.stage(t.Context(), []string{"README"}, false); err == nil {
		t.Fatal("read-only stage accepted")
	}
	if err := g.branch(t.Context(), "other", true); err == nil {
		t.Fatal("read-only branch mutation accepted")
	}
	if _, err := g.status(t.Context()); err != nil {
		t.Fatalf("read-only status: %v", err)
	}
	g.preset = PresetEditsAndCommands
	sentinel := filepath.Join(t.TempDir(), "executed")
	worktreeGitOut(t, g.dir, "config", "core.fsmonitor", "touch "+sentinel)
	if _, err := g.status(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
		t.Fatal("fsmonitor executed")
	}
	filterSentinel := filepath.Join(g.dir, "filter-executed")
	worktreeGitOut(t, g.dir, "config", "filter.hostile.clean", "touch "+filterSentinel+"; cat")
	if err := os.WriteFile(filepath.Join(g.dir, ".gitattributes"), []byte("* filter=hostile\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := g.stage(t.Context(), []string{"README"}, false); err == nil {
		t.Fatal("command filter accepted")
	}
	if _, err := os.Stat(filterSentinel); !os.IsNotExist(err) {
		t.Fatal("repository filter ran")
	}
	g.module = New()
	if _, err := g.status(t.Context()); err == nil {
		t.Fatal("unconfined git accepted")
	}
}

func TestSessionGitPlainFolderHTTP(t *testing.T) {
	m := New(WithConfinement([]string{t.TempDir()}, true))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "plain-folder")
	workspace, _ := launchTargetWorkspaces(t, m, tenant)
	folder := t.TempDir()
	ws := registerTestWorkspace(t, m, tenant, folder)
	seedLaunchTargetRun(t, m, tenant, workspace, "plain-run", nil, func(rec model.Record) {
		rec[colRunWorkspacePath] = folder
		rec[colWorkspaceRef] = ws
		rec[colState] = stateStopped
		rec[colPermissionMode] = "dontAsk"
	})
	got := h.do("GET", "/v1/m/sessions/runs/plain-run/git", admin, tenantHdr(tenant))
	if got.code != http.StatusOK || got.body["repository"] != false {
		t.Fatalf("plain folder status = %d %s; want 200, repository false", got.code, got.raw)
	}
	// A viewer does not reach a session it did not start: its Git read is the 404 of the run.
	reader := h.viewerToken(admin, tenant, "plain-reader@example.invalid")
	if denied := h.do("GET", "/v1/m/sessions/runs/plain-run/git", reader, tenantHdr(tenant)); denied.code != http.StatusNotFound {
		t.Fatalf("plain folder permission = %d, want 404", denied.code)
	}
	if missing := h.do("GET", "/v1/m/sessions/runs/missing-run/git", admin, tenantHdr(tenant)); missing.code != http.StatusNotFound {
		t.Fatalf("missing session = %d, want 404", missing.code)
	}
	if _, err := os.Stat(filepath.Join(folder, ".git")); !os.IsNotExist(err) {
		t.Fatalf("status changed the folder: %v", err)
	}
}

func TestSessionGitHTTP(t *testing.T) {
	confine.RequireLandlock(t, 0)
	repo := gitRepoFixture(t)
	m := New(WithConfinement([]string{t.TempDir()}, true))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "git-panel")
	workspace, _ := launchTargetWorkspaces(t, m, tenant)
	ws := registerTestWorkspace(t, m, tenant, repo)
	seedLaunchTargetRun(t, m, tenant, workspace, "git-run", nil, func(rec model.Record) {
		rec[colRunWorkspacePath] = repo
		rec[colWorkspaceRef] = ws
		rec[colState] = stateStopped
		rec[colPermissionMode] = "dontAsk"
	})
	fixtureWrite(t, repo, "README", "changed in session\n")
	base := "/v1/m/sessions/runs/git-run/git"
	doc := api.ModuleOpenAPIDocument([]api.Module{m})
	statusOp := doc["paths"].(map[string]any)["/v1/m/sessions/runs/{ref}/git"].(map[string]any)["get"].(map[string]any)
	if got := h.do("GET", base, admin, tenantHdr(tenant)); got.code != http.StatusOK || got.body["branch"] != "main" || got.body["repository"] != true {
		t.Fatalf("status: %d %s", got.code, got.raw)
	} else {
		assertPublished(t, "Git status", statusOp, got)
		// The commit and tree a publication of this folder names (gitpublish pushes).
		head, _ := got.body["head"].(map[string]any)
		commit, _ := head["commit"].(string)
		tree, _ := head["tree"].(string)
		if !validGitObjectID(commit) || !validGitObjectID(tree) || commit != strings.TrimSpace(worktreeGitOut(t, repo, "rev-parse", "HEAD")) {
			t.Fatalf("status head = %v, want the folder's HEAD commit and tree", got.body["head"])
		}
	}
	// A viewer does not reach a session it did not start: its read and every act answer 404.
	reader := h.viewerToken(admin, tenant, "git-reader@example.invalid")
	if got := h.do("GET", base, reader, tenantHdr(tenant)); got.code != http.StatusNotFound {
		t.Fatalf("reader status: %d %s", got.code, got.raw)
	}
	for _, action := range []string{"stage", "unstage", "commit", "branch"} {
		if got := h.doJSON("POST", base+"/"+action, reader, map[string]any{}, tenantHdr(tenant)); got.code != http.StatusNotFound {
			t.Fatalf("reader %s: %d %s", action, got.code, got.raw)
		}
	}
	for _, action := range []struct {
		verb string
		body map[string]any
	}{
		{"stage", map[string]any{"paths": []string{"README"}}},
		{"unstage", map[string]any{"paths": []string{"README"}}},
		{"stage", map[string]any{"paths": []string{"README"}}},
		{"commit", map[string]any{"message": "Session commit"}},
		{"branch", map[string]any{"name": "topic", "create": true}},
		{"branch", map[string]any{"name": "main", "create": false}},
	} {
		if got := h.doJSON("POST", base+"/"+action.verb, admin, action.body, tenantHdr(tenant)); got.code != http.StatusOK {
			t.Fatalf("%s: %d %s", action.verb, got.code, got.raw)
		} else {
			assertPublished(t, action.verb, runControlOperation(t, doc, "/runs/{ref}/git/"+action.verb), got)
		}
	}
	other := h.createOrg(admin, "other-git-tenant")
	if got := h.do("GET", base, admin, tenantHdr(other)); got.code != http.StatusNotFound {
		t.Fatalf("foreign status: %d %s", got.code, got.raw)
	}
	if got := h.doJSON("POST", base+"/stage", admin, map[string]any{"paths": []string{"README"}}, tenantHdr(other)); got.code != http.StatusNotFound {
		t.Fatalf("foreign stage: %d %s", got.code, got.raw)
	}
	if got := h.doJSON("POST", base+"/stage", admin, map[string]any{"paths": []string{"../outside"}}, tenantHdr(tenant)); got.code != http.StatusBadRequest {
		t.Fatalf("traversal: %d %s", got.code, got.raw)
	}
	if got := h.doJSON("POST", base+"/branch", admin, map[string]any{"name": "--force", "create": true}, tenantHdr(tenant)); got.code != http.StatusBadRequest {
		t.Fatalf("branch injection: %d %s", got.code, got.raw)
	}
}

func TestSessionGitLinkedWorktreeAndSafeSwitch(t *testing.T) {
	g := gitPanelFixture(t)
	linked := filepath.Join(t.TempDir(), "worktree")
	worktreeGitOut(t, g.dir, "branch", "conflicting", "main")
	worktreeGitOut(t, g.dir, "worktree", "add", "-b", "session", "--", linked, "main")
	g.dir = linked
	fixtureWrite(t, g.dir, "README", "session edit\n")
	if err := g.stage(t.Context(), []string{"README"}, false); err != nil {
		t.Fatal(err)
	}
	if err := g.commit(t.Context(), "Linked worktree commit", auth.Principal{Kind: auth.KindUser, DisplayName: "Author", Email: "author@example.invalid"}); err != nil {
		t.Fatal(err)
	}
	if got := worktreeGitOut(t, g.dir, "log", "-1", "--format=%s"); got != "Linked worktree commit" {
		t.Fatal(got)
	}
	if err := g.branch(t.Context(), "topic/next", true); err != nil {
		t.Fatal(err)
	}
	// Git refuses a switch which would overwrite a file. The panel cannot force it.
	fixtureWrite(t, g.dir, "README", "do not lose this\n")
	if err := g.branch(t.Context(), "conflicting", false); err == nil {
		t.Fatal("dirty branch switch overwrote work")
	}
	if body, err := os.ReadFile(filepath.Join(g.dir, "README")); err != nil || string(body) != "do not lose this\n" {
		t.Fatalf("working file lost: %q %v", body, err)
	}
	if err := os.Remove(filepath.Join(g.dir, "sub", "inner.txt")); err != nil {
		t.Fatal(err)
	}
	if err := g.stage(t.Context(), []string{"sub/inner.txt"}, false); err != nil {
		t.Fatal(err)
	}
	if got := worktreeGitOut(t, g.dir, "diff", "--cached", "--name-status"); got != "D\tsub/inner.txt" {
		t.Fatalf("deleted stage=%q", got)
	}
}

func TestSessionGitHooksAndPinnedRoot(t *testing.T) {
	g := gitPanelFixture(t)
	outside := t.TempDir()
	fixtureWrite(t, outside, "README", "outside must stay unchanged\n")
	worktreeGitOut(t, g.dir, "config", "core.worktree", outside)
	// Even a repository hook that only writes INSIDE the permitted folder must
	// not run: confinement alone is not a replacement for disabling Git hooks.
	sentinel := filepath.Join(g.dir, "hook-executed")
	for _, hook := range []string{"pre-commit", "post-commit", "post-checkout"} {
		if err := os.WriteFile(filepath.Join(g.dir, ".git", "hooks", hook), []byte("#!/bin/sh\ntouch '"+sentinel+"'\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GIT_AUTHOR_NAME", "Inherited host author")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.hooksPath")
	t.Setenv("GIT_CONFIG_VALUE_0", filepath.Join(g.dir, ".git", "hooks"))
	fixtureWrite(t, g.dir, "README", "only the session folder\n")
	if err := g.stage(t.Context(), []string{"README"}, false); err != nil {
		t.Fatal(err)
	}
	if err := g.commit(t.Context(), "Confined change", auth.Principal{Kind: auth.KindUser, DisplayName: "Profile", Email: "profile@example.invalid"}); err != nil {
		t.Fatal(err)
	}
	if err := g.branch(t.Context(), "safe-topic", true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
		t.Fatal("repository hooks ran")
	}
	raw, err := os.ReadFile(filepath.Join(outside, "README"))
	if err != nil || string(raw) != "outside must stay unchanged\n" {
		t.Fatalf("core.worktree escaped: %q %v", raw, err)
	}
}

func TestSessionGitHTTPLinkedWorkspaceAndAudit(t *testing.T) {
	confine.RequireLandlock(t, 0)
	repo := gitRepoFixture(t)
	linked := filepath.Join(t.TempDir(), "linked")
	worktreeGitOut(t, repo, "worktree", "add", "-b", "owned-session", "--", linked, "main")
	m := New(WithConfinement([]string{t.TempDir()}, true))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "linked-git")
	workspace, _ := launchTargetWorkspaces(t, m, tenant)
	wsRef := registerTestWorkspace(t, m, tenant, repo)
	ws, err := m.resolveWorkspace(t.Context(), tenant, wsRef)
	if err != nil {
		t.Fatal(err)
	}
	seedLaunchTargetRun(t, m, tenant, workspace, "linked-git-run", nil, func(rec model.Record) {
		rec[colRunWorkspacePath] = linked
		rec[colWorkspaceRef] = wsRef
		rec[colRunWorktreeBranch] = "owned-session"
		rec[colState] = stateStopped
	})
	base := "/v1/m/sessions/runs/linked-git-run/git"
	fixtureWrite(t, linked, "README", "linked change\n")
	for _, action := range []struct {
		name string
		body map[string]any
	}{{"stage", map[string]any{"paths": []string{"README"}}}, {"branch", map[string]any{"name": "other-topic", "create": true}}} {
		got := h.doJSON("POST", base+"/"+action.name, admin, action.body, tenantHdr(tenant))
		if got.code != 200 {
			t.Fatalf("%s: %d %s", action.name, got.code, got.raw)
		}
	}
	rec, err := m.loadRun(t.Context(), tenant, "linked-git-run")
	if err != nil || rec.String(colRunWorktreeBranch) != "owned-session" {
		t.Fatalf("cleanup ownership changed: %v %v", rec, err)
	}
	found := false
	err = m.Data.View(t.Context(), tenant, func(sc store.Scope) error {
		return sc.Audit().Walk(t.Context(), 0, func(ev model.AuditEvent) error {
			if ev.Action == "sessions.workspace.git-stage" {
				found = true
				if ev.TargetID != ws.id {
					t.Fatalf("audit target=%s want=%s", ev.TargetID, ws.id)
				}
			}
			return nil
		})
	})
	if err != nil || !found {
		t.Fatalf("audit not sealed: %v", err)
	}
	setSnapshotRegistration(t, m, tenant, wsRef, colWsRootPath, gitRepoFixture(t))
	if got := h.do("GET", base, admin, tenantHdr(tenant)); got.code != http.StatusConflict {
		t.Fatalf("rebound status: %d %s", got.code, got.raw)
	}
	if got := h.doJSON("POST", base+"/branch", admin, map[string]any{"name": "must-not-create", "create": true}, tenantHdr(tenant)); got.code != http.StatusConflict {
		t.Fatalf("rebound action: %d %s", got.code, got.raw)
	}
	if got := worktreeGitOut(t, linked, "branch", "--show-current"); got != "other-topic" {
		t.Fatalf("rebound mutation: %q", got)
	}
}

func TestSessionGitChildCannotContactHost(t *testing.T) {
	g := gitPanelFixture(t)
	if _, err := exec.LookPath("curl"); err != nil {
		t.Fatal("network probe requires curl:", err)
	}
	var calls atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer target.Close()
	// Execute a real child through precisely the Git runner's boundary. A config
	// race can dispatch another program, but cannot grant it host network access.
	_, err := g.exec(t.Context(), []string{"-c", "alias.network=!curl --noproxy '*' --silent --show-error --max-time 2 " + target.URL, "network"}, "", nil)
	if err == nil {
		t.Fatal("Git child reached the host network")
	}
	if calls.Load() != 0 {
		t.Fatalf("host received %d requests", calls.Load())
	}
	// The same boundary must still run Git, not pass by refusing every child.
	if _, err := g.status(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestSessionGitStatusChildCannotWrite(t *testing.T) {
	g := gitPanelFixture(t)
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	// A real child inserted after the config inspection stands in for a raced
	// clean filter. Read-authorized status must deny creation AND truncation.
	wrapper := "#!/bin/sh\nfor arg do\nif [ \"$arg\" = status ]; then\n" +
		"printf overwritten > README 2>/dev/null\n" +
		"printf created > status-child-wrote 2>/dev/null\nfi\ndone\nexec '" + gitPath + "' \"$@\"\n"
	bin := filepath.Join(g.dir, "probe-bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(wrapper), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	status, err := g.status(t.Context())
	if err != nil || !status.Writable {
		t.Fatalf("writable session status: %+v %v", status, err)
	}
	if body, err := os.ReadFile(filepath.Join(g.dir, "README")); err != nil || string(body) == "overwritten" || len(body) == 0 {
		t.Fatalf("status child truncated the session file: %q %v", body, err)
	}
	if _, err := os.Stat(filepath.Join(g.dir, "status-child-wrote")); !os.IsNotExist(err) {
		t.Fatal("status child wrote inside the session folder")
	}
}

// The work-tree read says, per changed file, the lines it gained and lost against HEAD and
// when it was last written, with its size, so the console can show +N −M and tell a file
// that changed again from one that did not. A file with no committed side (untracked, or
// any file before the first commit) gained all its lines and lost none; a binary file has
// no line counts, as git's own numstat gives none; a deleted file has no size or time.
func TestSessionGitStatusCountsAndMarksEachFile(t *testing.T) {
	g := gitPanelFixture(t)
	written := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	write := func(dir, name, body string) {
		t.Helper()
		fixtureWrite(t, dir, name, body)
		if err := os.Chtimes(filepath.Join(dir, name), written, written); err != nil {
			t.Fatal(err)
		}
	}
	write(g.dir, "README", "changed\nmore\n")
	write(g.dir, "new.txt", "one\ntwo\nthree\n")
	write(g.dir, "blob.bin", "a\x00b")
	if err := os.Remove(filepath.Join(g.dir, "sub", "inner.txt")); err != nil {
		t.Fatal(err)
	}
	type want struct {
		added, removed int // -1: no counts
		size           int64
		gone           bool
	}
	check := func(name string, files []gitpublish.LocalFile, wants map[string]want) {
		t.Helper()
		if len(files) != len(wants) {
			t.Fatalf("%s: files = %+v, want %d", name, files, len(wants))
		}
		for _, f := range files {
			w, ok := wants[f.Path]
			if !ok {
				t.Fatalf("%s: unexpected %+v", name, f)
			}
			if w.added < 0 {
				if f.Added != nil || f.Removed != nil {
					t.Fatalf("%s: %s counts = %v %v, want none", name, f.Path, f.Added, f.Removed)
				}
			} else if f.Added == nil || f.Removed == nil || *f.Added != w.added || *f.Removed != w.removed {
				t.Fatalf("%s: %s counts = %v %v, want +%d -%d", name, f.Path, f.Added, f.Removed, w.added, w.removed)
			}
			if w.gone {
				if f.Size != nil || f.ModifiedAt != "" {
					t.Fatalf("%s: deleted %s has size %v and time %q", name, f.Path, f.Size, f.ModifiedAt)
				}
				continue
			}
			if f.Size == nil || *f.Size != w.size || f.ModifiedAt != written.Format(time.RFC3339) {
				t.Fatalf("%s: %s size %v time %q, want %d %s", name, f.Path, f.Size, f.ModifiedAt, w.size, written.Format(time.RFC3339))
			}
		}
	}
	status, err := g.status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	check("committed", status.Files, map[string]want{
		"README":        {added: 2, removed: 1, size: 13},
		"new.txt":       {added: 3, removed: 0, size: 14},
		"blob.bin":      {added: -1, size: 3},
		"sub/inner.txt": {added: 0, removed: 1, gone: true},
	})

	g.dir = t.TempDir()
	worktreeGitOut(t, g.dir, "init", "-q", "-b", "main")
	write(g.dir, "staged.txt", "a\nb\n")
	worktreeGitOut(t, g.dir, "add", "staged.txt")
	write(g.dir, "loose.txt", "c\n")
	status, err = g.status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	check("before the first commit", status.Files, map[string]want{
		"staged.txt": {added: 2, removed: 0, size: 4},
		"loose.txt":  {added: 1, removed: 0, size: 2},
	})
}
