// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// hunkIDs reads the hunks of one file from the status read and returns their ids.
func hunkIDs(t *testing.T, got resp, side string) []string {
	t.Helper()
	hunks, _ := got.body["hunks"].(map[string]any)
	list, ok := hunks[side].([]any)
	if !ok {
		t.Fatalf("status names no %s hunks: %s", side, got.raw)
	}
	ids := make([]string, 0, len(list))
	for _, h := range list {
		id, _ := h.(map[string]any)["id"].(string)
		ids = append(ids, id)
	}
	return ids
}

func indexDigest(t *testing.T, repo string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repo, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// «Stage lines, not only files»: one hunk of a two-hunk file is
// staged and then unstaged through the session's Git routes, under the same permission,
// tenant, work-lease and audit as staging a file. The client names a hunk the engine
// listed; the patch Git applies is the engine's own diff, never the caller's text.
func TestSessionGitStagesAndUnstagesOneHunkHTTP(t *testing.T) {
	confine.RequireLandlock(t, 0)
	repo := gitRepoFixture(t)
	lines := make([]string, 20)
	for i := range lines {
		lines[i] = "line " + strconv.Itoa(i+1)
	}
	fixtureWrite(t, repo, "f.txt", strings.Join(lines, "\n")+"\n")
	worktreeGitOut(t, repo, "add", "f.txt")
	worktreeGitOut(t, repo, "commit", "-qm", "twenty lines")
	lines[1], lines[17] = "second changed", "eighteenth changed"
	fixtureWrite(t, repo, "f.txt", strings.Join(lines, "\n")+"\n")
	// A changed file under sub: the folder's name is not a file's.
	fixtureWrite(t, repo, "sub/inner.txt", "changed\n")

	m := New(WithConfinement([]string{t.TempDir()}, true))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "git-hunks")
	workspace, _ := launchTargetWorkspaces(t, m, tenant)
	ws := registerTestWorkspace(t, m, tenant, repo)
	seedLaunchTargetRun(t, m, tenant, workspace, "hunk-run", nil, func(rec model.Record) {
		rec[colRunWorkspacePath] = repo
		rec[colWorkspaceRef] = ws
		rec[colState] = stateStopped
		rec[colPermissionMode] = "dontAsk"
	})
	base := "/v1/m/sessions/runs/hunk-run/git"
	doc := api.ModuleOpenAPIDocument([]api.Module{m})
	statusOp := doc["paths"].(map[string]any)["/v1/m/sessions/runs/{ref}/git"].(map[string]any)["get"].(map[string]any)

	// Reading the hunks changes nothing: not the index, not the work tree.
	index := indexDigest(t, repo)
	read := h.do("GET", base+"?path=f.txt", admin, tenantHdr(tenant))
	if read.code != http.StatusOK {
		t.Fatalf("hunks read: %d %s", read.code, read.raw)
	}
	assertPublished(t, "Git status with hunks", statusOp, read)
	unstaged := hunkIDs(t, read, "unstaged")
	if len(unstaged) != 2 || len(hunkIDs(t, read, "staged")) != 0 {
		t.Fatalf("hunks = %s, want two unstaged", read.raw)
	}
	if indexDigest(t, repo) != index {
		t.Fatal("the hunks read wrote the index")
	}
	// Without path the status names no hunks, as before.
	if plain := h.do("GET", base, admin, tenantHdr(tenant)); plain.code != http.StatusOK || plain.body["hunks"] != nil {
		t.Fatalf("status without path: %d %s", plain.code, plain.raw)
	}

	// A viewer does not reach a session it did not start: the act answers as its read (404).
	reader := h.viewerToken(admin, tenant, "hunk-reader@example.invalid")
	stageFirst := map[string]any{"hunk": map[string]any{"path": "f.txt", "id": unstaged[0]}}
	if got := h.doJSON("POST", base+"/stage", reader, stageFirst, tenantHdr(tenant)); got.code != http.StatusNotFound {
		t.Fatalf("reader stage hunk: %d %s", got.code, got.raw)
	}
	other := h.createOrg(admin, "other-hunk-tenant")
	if got := h.doJSON("POST", base+"/stage", admin, stageFirst, tenantHdr(other)); got.code != http.StatusNotFound {
		t.Fatalf("foreign stage hunk: %d %s", got.code, got.raw)
	}
	if got := h.do("GET", base+"?path=f.txt", admin, tenantHdr(other)); got.code != http.StatusNotFound {
		t.Fatalf("foreign hunks read: %d %s", got.code, got.raw)
	}
	for name, body := range map[string]map[string]any{
		"traversal":       {"hunk": map[string]any{"path": "../f.txt", "id": unstaged[0]}},
		"git directory":   {"hunk": map[string]any{"path": ".git/config", "id": unstaged[0]}},
		"option as id":    {"hunk": map[string]any{"path": "f.txt", "id": "--cached"}},
		"paths and hunk":  {"paths": []string{"f.txt"}, "hunk": map[string]any{"path": "f.txt", "id": unstaged[0]}},
		"neither":         {},
		"caller's patch":  {"hunk": map[string]any{"path": "f.txt", "id": unstaged[0], "patch": "diff --git a/x b/x"}},
		"directory named": {"hunk": map[string]any{"path": "sub", "id": unstaged[0]}},
	} {
		if got := h.doJSON("POST", base+"/stage", admin, body, tenantHdr(tenant)); got.code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", name, got.code, got.raw)
		}
	}
	if got := h.do("GET", base+"?path=../outside", admin, tenantHdr(tenant)); got.code != http.StatusBadRequest {
		t.Fatalf("hunks read outside: %d %s", got.code, got.raw)
	}
	if staged := worktreeGitOut(t, repo, "diff", "--cached"); staged != "" {
		t.Fatalf("a refused request staged %q", staged)
	}

	got := h.doJSON("POST", base+"/stage", admin, stageFirst, tenantHdr(tenant))
	if got.code != http.StatusOK {
		t.Fatalf("stage hunk: %d %s", got.code, got.raw)
	}
	assertPublished(t, "stage hunk", runControlOperation(t, doc, "/runs/{ref}/git/stage"), got)
	if staged := worktreeGitOut(t, repo, "diff", "--cached"); !strings.Contains(staged, "+second changed") || strings.Contains(staged, "eighteenth") {
		t.Fatalf("staged = %q, want only the first hunk", staged)
	}
	// The id read before is spent: the same request again names nothing.
	if again := h.doJSON("POST", base+"/stage", admin, stageFirst, tenantHdr(tenant)); again.code != http.StatusConflict {
		t.Fatalf("stale hunk: %d %s, want 409", again.code, again.raw)
	}

	read = h.do("GET", base+"?path=f.txt", admin, tenantHdr(tenant))
	staged := hunkIDs(t, read, "staged")
	if len(staged) != 1 || len(hunkIDs(t, read, "unstaged")) != 1 {
		t.Fatalf("after staging: %s", read.raw)
	}
	got = h.doJSON("POST", base+"/unstage", admin, map[string]any{"hunk": map[string]any{"path": "f.txt", "id": staged[0]}}, tenantHdr(tenant))
	if got.code != http.StatusOK {
		t.Fatalf("unstage hunk: %d %s", got.code, got.raw)
	}
	assertPublished(t, "unstage hunk", runControlOperation(t, doc, "/runs/{ref}/git/unstage"), got)
	if staged := worktreeGitOut(t, repo, "diff", "--cached"); staged != "" {
		t.Fatalf("after unstaging: %q", staged)
	}
	if raw, err := os.ReadFile(filepath.Join(repo, "f.txt")); err != nil || string(raw) != strings.Join(lines, "\n")+"\n" {
		t.Fatalf("the work tree changed: %q %v", raw, err)
	}

	// Each hunk write is sealed in the ledger as its file's would be.
	sealed := map[string]int{}
	err := m.Data.View(t.Context(), tenant, func(sc store.Scope) error {
		return sc.Audit().Walk(t.Context(), 0, func(ev model.AuditEvent) error {
			sealed[ev.Action]++
			return nil
		})
	})
	if err != nil || sealed["sessions.workspace.git-stage"] < 1 || sealed["sessions.workspace.git-unstage"] < 1 {
		t.Fatalf("audit = %v %v, want git-stage and git-unstage", sealed, err)
	}
}
