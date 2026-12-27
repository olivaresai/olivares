// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// publicationChanges lists, for an approval policy that decides by them, the paths a publication
// changes on the host. Nothing is read until the gate asks, and then with a capability that only
// observes. actx names who the credential is opened for, as in published.
func (m *Module) publicationChanges(ctx, actx context.Context, c Caller, tg Target, cb CredentialBinding, rb RepositoryBinding, s spec) func(context.Context) ([]string, error) {
	return func(context.Context) ([]string, error) {
		if s.effect == effectIssueComment {
			return nil, nil // a comment changes no file, so there is nothing to ask the host
		}
		return m.observed(ctx, actx, c, tg, cb, rb, func(host gp.Host, tok gp.Token) ([]string, error) {
			return m.readPublicationPaths(actx, host, tok, tg, rb, s)
		})
	}
}

// readPublicationPaths is readChangedPaths for each effect: a merge brings what its pull request
// changes, by its own method, and a ship what its push changes and what its pull request will.
func (m *Module) readPublicationPaths(ctx context.Context, host gp.Host, tok gp.Token, tg Target, rb RepositoryBinding, s spec) ([]string, error) {
	if s.effect == effectMerge {
		ch, e := changeToMerge(ctx, host, tok, tg, s)
		if e != nil {
			return nil, e
		}
		if !ch.Open {
			return nil, nil // merged already: nothing is left to change
		}
		s.req.Base, s.req.Commit = ch.BaseRef, ch.HeadSHA
	}
	paths, err := m.readChangedPaths(ctx, host, tok, tg, rb, s)
	if err != nil || s.pullBase == "" {
		return paths, err
	}
	s.effect, s.req.Base = effectPullRequest, s.pullBase
	pull, err := m.readChangedPaths(ctx, host, tok, tg, rb, s)
	if err != nil {
		return nil, err
	}
	return bothPaths(paths, pull), nil
}

// bothPaths is the paths of a and of b, sorted and without duplicates.
func bothPaths(a, b []string) []string {
	paths := slices.Concat(a, b)
	slices.Sort(paths)
	return slices.Compact(paths)
}

// observed answers what read learns from the target's host with a capability that only observes,
// released on every path. A lookup that failed is logged with its cause.
func (m *Module) observed(ctx, actx context.Context, c Caller, tg Target, cb CredentialBinding, rb RepositoryBinding, read func(gp.Host, gp.Token) ([]string, error)) ([]string, error) {
	rel, e := m.open(ctx, actx, c, tg, cb, rb, gp.EffectObserve)
	if e != nil {
		return nil, e
	}
	defer func() {
		if code := rel.release(ctx); code != "" {
			m.recordReleaseFailure(ctx, c, "", tg.ID, code)
		}
	}()
	out, err := read(rel.host, rel.tok)
	var failed *Error
	if errors.As(err, &failed) {
		m.lookupFailed(tg.ID, failed)
	}
	return out, err
}

// changeToMerge is the pull request a merge names, as the host shows it now: open with the
// reviewed head into a base the target merges to, or, with Open false, merged already at that
// head. Any other refuses.
func changeToMerge(ctx context.Context, host gp.Host, tok gp.Token, tg Target, s spec) (gp.Change, *Error) {
	ch, err := host.GetChange(ctx, tok, s.req.Number)
	switch {
	case err != nil:
		return gp.Change{}, incomplete(err)
	case !ch.Open && ch.Merged && ch.HeadSHA == s.req.ExpectedHead:
		return ch, nil
	case !ch.Open:
		return gp.Change{}, refuse("not_mergeable", http.StatusConflict)
	case !contains(tg.MergeBases, ch.BaseRef):
		return gp.Change{}, refuse("base_not_allowed", http.StatusUnprocessableEntity)
	case ch.HeadSHA != s.req.ExpectedHead:
		return gp.Change{}, refuse("head_mismatch", http.StatusConflict)
	}
	return ch, nil
}

// changeLauncher is who launched the session whose change a publication carries, for a policy
// that requires someone else to approve it. named is the launcher of the session the publication
// names. One that names none (a pull request, a merge, a push from the server's repository) may
// carry a session's change all the same: that of the latest session publication on this
// repository that pushed its commit or, for a merge, that opened its pull request. That
// publication's record says who it was, and where it names nobody, who published it stands for
// them. Zero is a change of no session.
func (m *Module) changeLauncher(ctx context.Context, tenant model.TenantID, repoID string, s spec, named model.ID) (model.ID, error) {
	if s.session != "" || s.effect == effectIssueComment {
		return named, nil
	}
	carries := []model.Filter{eq("req_commit", s.req.Commit)}
	if s.effect == effectMerge {
		carries = []model.Filter{eq("req_commit", s.req.ExpectedHead), eq("obs_number", int64(s.req.Number))}
	}
	var made Intent
	if err := m.data.View(ctx, tenant, func(sc store.Scope) error {
		for _, carry := range carries {
			recs, err := listAll(ctx, sc, kindIntent, eq("repo_id", repoID), carry)
			if err != nil {
				return err
			}
			for _, rec := range recs {
				if in := intentFrom(rec); in.SessionRun != "" && !in.ClaimedAt.Before(made.ClaimedAt) {
					made = in
				}
			}
			if made.SessionRun != "" {
				break
			}
		}
		return nil
	}); err != nil {
		return "", storeError(err)
	}
	return model.ID(cmp.Or(made.SessionLauncher, made.SubjectUser)), nil
}
