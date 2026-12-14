// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// COMMITS MADE BY THIS SESSION'S SHIPS (run_ship_commits). A ship pushes the branch's HEAD,
// which can include commits already on the branch that this session did not make (for example
// from the Git pane, a terminal, or another session). Recording each commit CommitRun creates
// lets the Ship preview say as a fact how many commits already on the branch will be pushed
// with it and how many were not made by this session, without naming another person.

const runShipCommitKind model.Kind = "sessions.run_ship_commit"

const (
	colShipCommitRunRef = "run_ref"
	colShipCommitSHA    = "commit_sha"
	colShipCommitBranch = "branch"
	colShipCommitUser   = "author_user_id"
)

func (m *Module) registerRunShipCommitSchema(reg store.ExtensionRegistry) error {
	return reg.Register(model.EntityDescriptor{
		Kind: runShipCommitKind, Table: "sessions_run_ship_commits",
		Fields: []model.FieldSpec{
			{Name: colShipCommitRunRef, Kind: model.KindText, Principal: model.None("the engine's run reference for the session that made the commit: run_ship_commits.go:58")},
			{Name: colShipCommitSHA, Kind: model.KindText, Principal: model.None("the Git object id of a commit CommitRun created: run_ship_commits.go:58")},
			{Name: colShipCommitBranch, Kind: model.KindText, Principal: model.None("the Git branch name the commit was created on: run_ship_commits.go:58")},
			{Name: colShipCommitUser, Kind: model.KindUUID, Nullable: true, Principal: model.Ref(model.EncodeUserID, model.ClassEvidence)},
		},
		Indexes: []model.IndexSpec{
			{Name: "run", Columns: []string{model.ColTenantID, colShipCommitRunRef}},
			{Name: "sha", Columns: []string{model.ColTenantID, colShipCommitSHA}},
		},
		// A ship commit row belongs to the person who committed it, so a department-confined
		// caller can record their own commits while other people's rows stay unreachable
		// through a confined scope.
		OwnerLineage: model.OwnerLineageSpec{Column: colShipCommitUser, Encoding: model.OwnerLineageUserID},
	})
}

// recordShipCommit records one commit SHA created by CommitRun for runRef.
func (m *Module) recordShipCommit(ctx context.Context, tenant model.TenantID, runRef, sha, branch string, author model.ID) error {
	if m.Data == nil || runRef == "" || sha == "" {
		return nil
	}
	return m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runShipCommitKind)
		if err != nil {
			return err
		}
		rec := model.Record{
			colShipCommitRunRef: runRef,
			colShipCommitSHA:    sha,
			colShipCommitBranch: branch,
		}
		if !author.IsZero() {
			rec[colShipCommitUser] = author.String()
		}
		_, err = repo.Create(ctx, rec)
		return err
	})
}

// runShipPushPreview describes what commits already on the branch would be pushed along with
// (or without) a new commit from this ship.
type runShipPushPreview struct {
	// Ahead is the total number of commits already on the branch ahead of its upstream or base.
	Ahead int `json:"ahead"`
	// OtherCommits is how many of those commits were not made by this session's ships.
	OtherCommits int `json:"other_commits"`
	// Commits lists up to 20 of those commits, newest first.
	Commits []runShipBranchCommit `json:"commits,omitempty"`
	// Truncated is true when more than 20 commits are ahead.
	Truncated bool `json:"truncated,omitempty"`
}

// runShipBranchCommit is one commit already on the branch that will be pushed. Author is set
// only when Yours is true (another person is never named).
type runShipBranchCommit struct {
	SHA           string `json:"sha"`
	Subject       string `json:"subject"`
	ByThisSession bool   `json:"by_this_session"`
	Yours         bool   `json:"yours,omitempty"`
	Author        string `json:"author,omitempty"`
}

const shipPushPreviewLimit = 20

// shipPushPreview reads the commits already on the branch ahead of its upstream or base,
// compares them against the commits recorded for this session, and applies the viewer name
// rule (another person is never named).
func (m *Module) shipPushPreview(ctx context.Context, tenant model.TenantID, runRef string, g sessionGit, base string, viewer auth.Principal) *runShipPushPreview {
	viewer = m.committer(ctx, tenant, viewer)
	ownSHAs := map[string]bool{}
	authorBySHA := map[string]model.ID{}
	engineCtx := api.EngineAuthority(ctx)
	if data := m.runtimeData(engineCtx); data != nil {
		_ = data.View(engineCtx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(runShipCommitKind)
			if err != nil {
				return err
			}
			rows, err := listAll(engineCtx, repo)
			if err != nil {
				return err
			}
			for _, r := range rows {
				sha := r.String(colShipCommitSHA)
				if sha == "" {
					continue
				}
				if r.String(colShipCommitRunRef) == runRef {
					ownSHAs[sha] = true
				}
				if uid := model.ID(r.String(colShipCommitUser)); !uid.IsZero() {
					authorBySHA[sha] = uid
				}
			}
			return nil
		})
	}
	ahead, err := g.local().AheadCommits(ctx, base, shipPushPreviewLimit, func(sha string) bool { return ownSHAs[sha] })
	if err != nil || !ahead.Known {
		return nil
	}
	out := &runShipPushPreview{
		Ahead:        ahead.Total,
		OtherCommits: ahead.Other,
		Truncated:    ahead.Truncated,
	}
	if len(ahead.Commits) > 0 {
		out.Commits = make([]runShipBranchCommit, 0, len(ahead.Commits))
		for _, c := range ahead.Commits {
			bc := runShipBranchCommit{
				SHA:           c.SHA,
				Subject:       c.Subject,
				ByThisSession: ownSHAs[c.SHA],
			}
			yours := false
			if viewer.Kind == auth.KindUser && !viewer.UserID.IsZero() {
				if uid, ok := authorBySHA[c.SHA]; ok {
					yours = uid == viewer.UserID
				} else if viewer.Email != "" && strings.EqualFold(strings.TrimSpace(c.AuthorEmail), strings.TrimSpace(viewer.Email)) {
					yours = true
				}
			}
			if yours {
				bc.Yours = true
				bc.Author = firstSet(c.AuthorName, viewer.DisplayName)
			}
			out.Commits = append(out.Commits, bc)
		}
	}
	return out
}
