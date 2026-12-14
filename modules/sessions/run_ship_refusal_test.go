// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// A ship whose commit is refused names the one cause (gitpublish.CommitRefusal), so the
// answer says it and no other: never "read-only, still working or no profile" at once.
func TestCommitRunNamesTheCauseOfARefusal(t *testing.T) {
	confine.RequireLandlock(t, 0)
	repo := gitRepoFixture(t)
	linked := filepath.Join(t.TempDir(), "linked")
	worktreeGitOut(t, repo, "worktree", "add", "-b", "olivares/refused", "--", linked, "main")
	m := New(WithConfinement([]string{t.TempDir()}, true), WithCheckpointRoot(t.TempDir()))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "ship-refused")
	workspace, _ := launchTargetWorkspaces(t, m, tenant)
	wsRef := registerTestWorkspace(t, m, tenant, repo)
	seedLaunchTargetRun(t, m, tenant, workspace, "refused-run", nil, func(rec model.Record) {
		rec[colRunWorkspacePath] = linked
		rec[colWorkspaceRef] = wsRef
		rec[colRunWorktreeBranch] = "olivares/refused"
		rec[colState] = stateStopped
	})
	user := auth.Principal{Kind: auth.KindUser, DisplayName: "Ship Author", Email: "ship@example.invalid"}
	ctx := t.Context()
	inTurn(t, m, tenant, "refused-run", func() { fixtureWrite(t, linked, "todo.txt", "a change the session made\n") })

	reasonOf := func(err error) string {
		var refused *gitpublish.CommitRefusal
		if !errors.As(err, &refused) || !errors.Is(err, gitpublish.ErrLocalInput) {
			t.Fatalf("err = %v, want a CommitRefusal that is ErrLocalInput", err)
		}
		return refused.Reason
	}
	for _, tc := range []struct {
		name, reason, message string
		who                   auth.Principal
	}{
		{"a profile with no name and email", gitpublish.CommitRefusedNoIdentity, "m", auth.Principal{Kind: auth.KindUser}},
		{"a caller who is no person", gitpublish.CommitRefusedNoIdentity, "m", auth.Principal{Kind: auth.KindToken, DisplayName: "A", Email: "a@example.invalid"}},
		{"no message", gitpublish.CommitRefusedMessage, "", user},
		{"a reserved trailer", gitpublish.CommitRefusedMessage, "Ship\n\nSigned-off-by: Someone <s@example.invalid>", user},
	} {
		if _, err := m.CommitRun(ctx, tc.who, tenant, workspace, "refused-run", tc.message); reasonOf(err) != tc.reason {
			t.Errorf("%s: reason = %q, want %q (%v)", tc.name, reasonOf(err), tc.reason, err)
		}
	}

	// A repository of its own inside the folder is named, as Ship would otherwise publish
	// a link no clone can fetch.
	nested := filepath.Join(linked, "vendored")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	inTurn(t, m, tenant, "refused-run", func() {
		worktreeGitOut(t, nested, "init", "-q")
		fixtureWrite(t, nested, "x", "x\n")
	})
	_, err := m.CommitRun(ctx, user, tenant, workspace, "refused-run", "Ship")
	if got := reasonOf(err); got != gitpublish.CommitRefusedNestedRepository {
		t.Fatalf("nested repository: reason = %q (%v)", got, err)
	}
}

// Ship runs on a governed route, whose principal is rebuilt from the person's account
// with their name and never their email (a sealed principal holds none). The commit
// still goes in as the person, with the email of their account, as the Git pane's does:
// before, every Ship was refused as if the profile had no email.
func TestCommitRunCommitsAsThePersonWhenThePrincipalCarriesNoEmail(t *testing.T) {
	confine.RequireLandlock(t, 0)
	repo := gitRepoFixture(t)
	linked := filepath.Join(t.TempDir(), "linked")
	worktreeGitOut(t, repo, "worktree", "add", "-b", "olivares/governed", "--", linked, "main")
	m := New(WithConfinement([]string{t.TempDir()}, true), WithCheckpointRoot(t.TempDir()))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "ship-governed")
	workspace, _ := launchTargetWorkspaces(t, m, tenant)
	wsRef := registerTestWorkspace(t, m, tenant, repo)
	seedLaunchTargetRun(t, m, tenant, workspace, "governed-run", nil, func(rec model.Record) {
		rec[colRunWorkspacePath] = linked
		rec[colWorkspaceRef] = wsRef
		rec[colRunWorktreeBranch] = "olivares/governed"
		rec[colState] = stateStopped
	})
	person := model.NewID()
	m.UseOwnerNames(func(_ context.Context, _ model.TenantID, users []model.ID) (map[model.ID]PersonName, error) {
		out := map[model.ID]PersonName{}
		for _, id := range users {
			if id == person {
				out[id] = PersonName{DisplayName: "Emma Carter", Email: "emma@example.invalid"}
			}
		}
		return out, nil
	})
	rebuilt := auth.Principal{Kind: auth.KindUser, UserID: person, DisplayName: "Emma Carter"}
	inTurn(t, m, tenant, "governed-run", func() { fixtureWrite(t, linked, "todo.txt", "a change the session made\n") })

	if _, err := m.CommitRun(t.Context(), rebuilt, tenant, workspace, "governed-run", "Add todo"); err != nil {
		t.Fatalf("CommitRun as the person with no email on the principal: %v", err)
	}
	if got := worktreeGitOut(t, linked, "log", "-1", "--format=%an <%ae>|%cn <%ce>|%s"); got != "Emma Carter <emma@example.invalid>|Emma Carter <emma@example.invalid>|Add todo" {
		t.Fatalf("commit = %q, want it authored and committed by the person's account", got)
	}

	// Someone the accounts do not know is still refused for want of an identity.
	inTurn(t, m, tenant, "governed-run", func() { fixtureWrite(t, linked, "todo.txt", "another change\n") })
	stranger := auth.Principal{Kind: auth.KindUser, UserID: model.NewID(), DisplayName: "Nobody"}
	_, err := m.CommitRun(t.Context(), stranger, tenant, workspace, "governed-run", "m")
	var refused *gitpublish.CommitRefusal
	if !errors.As(err, &refused) || refused.Reason != gitpublish.CommitRefusedNoIdentity {
		t.Fatalf("unknown person: err = %v, want a refusal for no identity", err)
	}
}
