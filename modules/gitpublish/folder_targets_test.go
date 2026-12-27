// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"context"
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A folder's own remote keeps one target, set and removed by the folder (its registrar,
// through the sessions module), never by a target administrator: no target names a
// folder's binding unless it is that folder's, and a folder's target is neither edited
// nor deleted by hand.
func TestAFolderTargetFollowsItsFolderAndNoAdministratorWritesIt(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	folder := model.NewID()
	tg, err := h.m.SetFolderTarget(ctx, h.tenant, FolderTarget{Folder: folder, Ref: "ws-folder", Workspace: h.ws, Base: "main", Actor: "user:" + userA.String(), ActorKind: "user"})
	if err != nil {
		t.Fatal(err)
	}
	if tg.ID != folder || tg.Folder != folder || tg.CredentialBinding != FolderBinding(folder) || tg.RepositoryBinding != FolderBinding(folder) ||
		tg.PushPrefix != "olivares/" || len(tg.MergeBases) != 1 || tg.MergeBases[0] != "main" || tg.Workspace != h.ws {
		t.Fatalf("folder target = %+v", tg)
	}
	again, err := h.m.SetFolderTarget(ctx, h.tenant, FolderTarget{Folder: folder, Ref: "ws-folder", Workspace: h.ws, Base: "develop", Actor: "user:" + userA.String(), ActorKind: "user"})
	if err != nil || again.ID != folder || again.MergeBases[0] != "develop" || again.Version <= tg.Version {
		t.Fatalf("the remote set again = %+v, %v", again, err)
	}
	if got, err := h.m.FolderTargetOf(ctx, h.tenant, folder); err != nil || got.MergeBases[0] != "develop" {
		t.Fatalf("FolderTargetOf = %+v, %v", got, err)
	}
	if _, err := h.m.SetFolderTarget(ctx, h.tenant, FolderTarget{Folder: folder, Ref: "ws-folder", Workspace: h.ws, Base: "olivares/x"}); codeOf(err) != errInvalid.Code {
		t.Fatalf("a base under the push prefix = %v, want invalid", err)
	}

	// An administrator cannot point a target of their own at a folder's credential, nor
	// edit or delete the folder's.
	if _, err := h.m.CreateTarget(ctx, h.admin(), TargetInput{Workspace: h.ws, CredentialBinding: FolderBinding(folder), RepositoryBinding: "rb2", PushPrefix: "x/", MergeBases: []string{"main"}}); codeOf(err) != "folder_target" {
		t.Fatalf("a target naming a folder's credential = %v, want folder_target", err)
	}
	if _, err := h.m.UpdateTarget(ctx, h.admin(), folder, TargetUpdate{ExpectedVersion: again.Version, PushPrefix: "y/", MergeBases: []string{"main"}}); codeOf(err) != "folder_target" {
		t.Fatalf("editing a folder's target = %v, want folder_target", err)
	}
	if err := h.m.DeleteTarget(ctx, h.admin(), folder); codeOf(err) != "folder_target" {
		t.Fatalf("deleting a folder's target = %v, want folder_target", err)
	}
	if err := h.m.RemoveFolderTarget(ctx, h.tenant, h.target.ID, "user:x", "user"); codeOf(err) != "folder_target" {
		t.Fatalf("removing a target that is no folder's as a folder's = %v, want folder_target", err)
	}

	if err := h.m.RemoveFolderTarget(ctx, h.tenant, folder, "user:"+userA.String(), "user"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.FolderTargetOf(ctx, h.tenant, folder); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a removed folder target = %v, want not found", err)
	}
	if err := h.m.RemoveFolderTarget(ctx, h.tenant, folder, "user:"+userA.String(), "user"); err != nil {
		t.Fatalf("removing a folder target twice: %v", err)
	}
}

// From a session's Changes, a ship to its folder's own remote waits for ONE approval,
// asked as the session's request (so its launcher decides it, as a tool request), even
// with no tenant policy; refused without it, it publishes nothing. Once approved, the
// push lands under olivares/ and the pull request opens into the folder's base.
func TestChangesPublishesToTheFoldersRemoteAfterOneApproval(t *testing.T) {
	h, work, gate := shipHarness(t)
	ctx := context.Background()
	folder := model.NewID()
	h.custody.approved[FolderBinding(folder)] = true
	tg, err := h.m.SetFolderTarget(ctx, h.tenant, FolderTarget{Folder: folder, Ref: "ws-folder", Workspace: h.ws, Base: "main", Actor: "user:" + userA.String(), ActorKind: "user"})
	if err != nil {
		t.Fatal(err)
	}
	ship := func(op string) (ShipResult, error) {
		return h.m.Ship(ctx, h.user(), ShipInput{Target: tg.ID, OperationID: op, SessionRun: runOne, Message: "Add the feature", Title: "Add the feature", Body: "Why.", Base: "main"})
	}

	// No tenant policy, and still the session's person is asked.
	gate.ref = "appr-folder"
	gate.state = GatePending
	res, err := ship("ship-folder")
	if err != nil || res.State != ShipAwaitingApproval || res.Approval != "appr-folder" {
		t.Fatalf("a ship to a folder's remote = %+v %v, want it waiting for the approval", res, err)
	}
	if h.git.count() != 0 || h.host.creates != 0 {
		t.Fatal("something was published to a folder's remote before its approval")
	}
	if len(gate.asked) != 1 {
		t.Fatalf("the approval was asked %d times, want once for the whole publication", len(gate.asked))
	}
	ask := gate.asked[0]
	if !ask.RequireApproval || ask.SessionRef != runOne || ask.SubjectKind != FolderGateSubject || ask.Action != "gitpublish.push" ||
		ask.RequestedBy != (auth.Principal{Kind: auth.KindUser, UserID: userA}).Actor() || ask.SubjectRef != folder.String() {
		t.Fatalf("approval request = %+v, want a session's request its launcher decides", ask)
	}

	// Refused: nothing is published.
	gate.state = GateDenied
	if _, err := ship("ship-folder"); codeOf(err) != "approval_denied" {
		t.Fatalf("a refused approval = %v, want approval_denied", err)
	}
	if h.git.count() != 0 || h.host.creates != 0 {
		t.Fatal("a refused publication published")
	}

	// Approved: the push and the pull request, under one approval.
	gate.state = GateGranted
	res, err = ship("ship-folder")
	if err != nil || res.State != ShipShipped {
		t.Fatalf("an approved ship = %+v %v", res, err)
	}
	if got := h.host.ref("olivares/run-1"); got != work.head.Commit {
		t.Fatalf("the remote's olivares/run-1 = %q, want the session's commit", got)
	}
	if h.host.creates != 1 || res.PullRequest == nil {
		t.Fatalf("pull requests opened = %d, receipt %+v", h.host.creates, res.PullRequest)
	}
	if n := len(gate.asked); n != 3 {
		t.Fatalf("the approval was asked %d times over three tries, want once each (the pull request rides on the push's)", n)
	}
}

// A publication to a folder's remote comes from a session: a push naming no session run
// has no one to ask and is refused before anything is read.
func TestAFolderPublicationNeedsItsSession(t *testing.T) {
	h, _, gate := shipHarness(t)
	ctx := context.Background()
	folder := model.NewID()
	h.custody.approved[FolderBinding(folder)] = true
	tg, err := h.m.SetFolderTarget(ctx, h.tenant, FolderTarget{Folder: folder, Ref: "ws-folder", Workspace: h.ws, Base: "main", Actor: "user:" + userA.String(), ActorKind: "user"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.m.Push(ctx, h.user(), PushInput{Target: tg.ID, OperationID: "op-no-session", Ref: "refs/heads/olivares/x", Commit: shaCommit, Tree: shaTree})
	if err == nil || h.git.count() != 0 {
		t.Fatalf("a push to a folder's remote with no session = %v", err)
	}
	for _, ask := range gate.asked {
		if ask.SessionRef == "" && ask.SubjectKind == FolderGateSubject {
			t.Fatalf("an approval for a folder's remote was asked with no session: %+v", ask)
		}
	}
}

// A session that no person launched has no launcher to ask as: its publication names the
// person who publishes, whatever credential they use. An API token's own actor names nobody,
// so the person's approval policy, and a policy that wants someone else, would not hold.
func TestAFolderPublicationWithoutALauncherNamesThePersonWhoPublishes(t *testing.T) {
	token := auth.Principal{Kind: auth.KindToken, UserID: userA, CredID: model.NewID()}
	delegated := auth.Principal{Kind: auth.KindToken, UserID: adminU, CredID: model.NewID()}.WithActAs(userA)
	for name, publisher := range map[string]auth.Principal{
		"a person's API token": token, "a token that acts for them": delegated,
	} {
		t.Run(name, func(t *testing.T) {
			h, _, gate := shipHarness(t)
			gate.state = GatePending
			folder := model.NewID()
			h.custody.approved[FolderBinding(folder)] = true
			tg, err := h.m.SetFolderTarget(t.Context(), h.tenant, FolderTarget{Folder: folder, Ref: "ws-folder", Workspace: h.ws, Base: "main", Actor: "user:" + userA.String(), ActorKind: "user"})
			if err != nil {
				t.Fatal(err)
			}
			res, err := h.m.Ship(t.Context(), Caller{Tenant: h.tenant, Principal: publisher}, ShipInput{Target: tg.ID, OperationID: "ship-token", SessionRun: runOne, Message: "Add the feature", Title: "Add the feature", Body: "Why.", Base: "main"})
			if err != nil || res.State != ShipAwaitingApproval {
				t.Fatalf("ship = %+v %v, want it waiting for the approval", res, err)
			}
			if person := "user:" + userA.String(); len(gate.asked) != 1 || gate.asked[0].RequestedBy != person || gate.asked[0].LaunchedBy != person {
				t.Fatalf("approval asked = %+v, want it to name the person who publishes, also where a policy reads who launched the session", gate.asked)
			}
		})
	}
}
