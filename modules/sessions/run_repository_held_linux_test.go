// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Git publication fetches a session's commit from the repository the run worked in.
// That repository is held when the run's folder is judged: once the folder's name leads to
// another repository, what was handed out still is the judged repository, and a new ask is
// refused.
func TestTheRepositoryHeldForPublicationIsTheOneThatWasJudged(t *testing.T) {
	m := New()
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "held-repository")
	authzWorkspace, _ := launchTargetWorkspaces(t, m, tenant)
	repo, err := filepath.EvalSymlinks(committedRepo(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	other, err := filepath.EvalSymlinks(committedRepo(t, "another person's"))
	if err != nil {
		t.Fatal(err)
	}
	ours := strings.TrimSpace(gitFixture(t, repo, "rev-parse", "HEAD"))
	theirs := strings.TrimSpace(gitFixture(t, other, "rev-parse", "HEAD"))
	registered := h.doJSON("POST", "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": repo, "name": "held"}, tenantHdr(tenant))
	if registered.code != http.StatusCreated {
		t.Fatalf("register = %d %s", registered.code, registered.raw)
	}
	const run = "run-held-repository"
	seedLaunchTargetRun(t, m, tenant, authzWorkspace, run, nil, func(rec model.Record) {
		rec[colWorkspaceRef], rec[colRunWorkspacePath] = registered.body["workspace_ref"].(string), repo
	})
	ctx := context.Background()
	held, err := m.OpenRunRepository(ctx, tenant, authzWorkspace, run)
	if err != nil || held == nil {
		t.Fatalf("the run's repository = %v, %v, want it held", held, err)
	}
	defer held.Close()
	object := func(id string) string { return "objects/" + id[:2] + "/" + id[2:] }

	back := swapFolderName(t, repo, other)
	defer back()
	if _, err := held.Stat(object(ours)); err != nil {
		t.Errorf("the held repository lacks the run's own commit %s: %v", ours, err)
	}
	if _, err := held.Stat(object(theirs)); err == nil {
		t.Errorf("the held repository holds %s, a commit of the repository the folder's name leads to now", theirs)
	}
	if again, err := m.OpenRunRepository(ctx, tenant, authzWorkspace, run); !errors.Is(err, store.ErrNotFound) {
		if again != nil {
			_ = again.Close()
		}
		t.Errorf("a new ask once the folder's name leads elsewhere = %v, want it refused as a run with no folder is", err)
	}
}
