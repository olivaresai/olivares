// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The observed operation of a session (its live row: state, tokens, cost; its timeline: the
// tools and resources it touched) is read by this module's own routes (GET /live under
// readableRuns; GET /live/.../timeline under contentRuns). Other modules read the same rows
// through this module for a person who called one of their routes: the evals monitor
// (SampleLiveFor, behavioral signals only, asked the owner rule) and the sandbox replay and
// compare (ReplayTimelineFor and ReachesObservedSessionFor, carrying tools and resources,
// asked the content rule readsContent), so a door in another module answers a person what
// this module's own routes answer them.

// SessionReader is the person a read of observed sessions answers, as the route that serves
// the read authenticated them.
type SessionReader struct {
	Principal auth.Principal
	// Admits answers whether the engine admits Principal for a permission on a resource:
	// the admission seam of the route that serves the read (api.ModuleContext.Admits). The
	// rule asks it sessions:run:admin. With none the reader administers nothing.
	Admits func(ctx context.Context, perm auth.Permission, resource auth.ResourceAttrs) bool
}

// liveReach answers, for one reader, which observed rows it reaches, by the run each row
// belongs to. It asks the store and the admission seam, so it is asked outside any store
// transaction, and it remembers each run's answer for the rest of the read.
type liveReach struct {
	m      *Module
	tenant model.TenantID
	reader SessionReader
	runs   map[string]bool
}

func (m *Module) liveReachOf(tenant model.TenantID, reader SessionReader) *liveReach {
	return &liveReach{m: m, tenant: tenant, reader: reader, runs: map[string]bool{}}
}

// admits answers the administrator's question of the live plane: sessions:run:admin. The read
// of what sessions are (sessions:oversight:read) does not reach it: these reads carry what a
// session touched (a replay's tools and resources, a sandbox's stored steps and outputs), which
// is its launcher's content (readsContent), as GET /live/{ref}/timeline keeps it (contentRuns).
func (r *liveReach) admits(ctx context.Context, resource auth.ResourceAttrs) bool {
	return r.reader.Admits != nil && r.reader.Admits(ctx, permRunAdmin, resource)
}

// run reports whether the reader reaches the observed row of the run runRef names: the
// session owner rule asked of that run (reachesRun). A row the plane only observes (no run)
// is no person's session and an administrator's read, as in the live list; a row whose run
// is no longer stored is read only under oversight, as there.
func (r *liveReach) run(ctx context.Context, runRef string) (bool, error) {
	if reached, seen := r.runs[runRef]; seen {
		return reached, nil
	}
	var reached bool
	if runRef == "" {
		reached = r.admits(ctx, auth.ResourceFor(permRunAdmin))
	} else {
		rec, err := r.m.loadRun(ctx, r.tenant, runRef)
		switch {
		case runMissing(err):
			reached = r.m.overseesOthers() && r.admits(ctx, auth.ResourceFor(permRunAdmin))
		case err != nil:
			return false, err
		default:
			reached = r.m.reachesRun(rec, r.reader.Principal, func() bool { return r.admits(ctx, runResource(rec)) })
		}
	}
	r.runs[runRef] = reached
	return reached, nil
}

// content reports whether the reader reaches the content of the observed row of runRef (its
// timeline of tools and resources, or a sandbox run/comparison stored from it): the content
// rule of GET /live/.../timeline (contentRuns / readsContent). Another person's launched run
// is refused even when oversight is enabled; an administrator still reads their own runs,
// runs no person launched, and rows the plane only observes (empty runRef). A non-empty
// runRef whose run row is missing is refused fail-closed, as ownsRunRef does.
func (r *liveReach) content(ctx context.Context, runRef string) (bool, error) {
	if reached, seen := r.runs[runRef]; seen {
		return reached, nil
	}
	var reached bool
	if runRef == "" {
		reached = r.admits(ctx, auth.ResourceFor(permRunAdmin))
	} else {
		rec, err := r.m.loadRun(ctx, r.tenant, runRef)
		switch {
		case runMissing(err):
			reached = false
		case err != nil:
			return false, err
		default:
			reached = readsContent(rec, r.reader.Principal) &&
				r.m.reachesRun(rec, r.reader.Principal, func() bool { return r.admits(ctx, runResource(rec)) })
		}
	}
	r.runs[runRef] = reached
	return reached, nil
}

// SampleLiveFor is SampleLive for a person: the sample keeps the rows reader reaches.
// ponytail: the sample is narrowed after the read, as an administrator's live list is, so it
// may hold fewer rows than the limit asked for.
func (m *Module) SampleLiveFor(ctx context.Context, tenant model.TenantID, reader SessionReader, q LiveSampleQuery) ([]LiveSample, error) {
	samples, err := m.SampleLive(ctx, tenant, q)
	if err != nil {
		return nil, err
	}
	reach := m.liveReachOf(tenant, reader)
	probeCtx := auth.WithAuthorizationRecording(ctx, nil)
	kept := make([]LiveSample, 0, len(samples))
	for _, s := range samples {
		reached, err := reach.run(probeCtx, s.runRef)
		if err != nil {
			return nil, err
		}
		if reached {
			kept = append(kept, s)
		}
	}
	return kept, nil
}

// ReplayTimelineFor is ReplayTimeline (sessionRef, the legacy row of that external id) or
// ReplayTimelineByLiveRef (liveRef) for a person. A session reader does not reach answers
// as one that is not there: no action and no error.
func (m *Module) ReplayTimelineFor(ctx context.Context, tenant model.TenantID, reader SessionReader, sessionRef, liveRef string, limit int) ([]ReplayEvent, bool, error) {
	reached, err := m.ReachesObservedSessionFor(ctx, tenant, reader, sessionRef, liveRef)
	if err != nil || !reached {
		return nil, false, err
	}
	if liveRef != "" {
		return m.ReplayTimelineByLiveRef(ctx, tenant, liveRef, limit)
	}
	return m.ReplayTimeline(ctx, tenant, sessionRef, limit)
}

// ReachesObservedSessionFor reports whether reader reaches the content of the observed
// session sessionRef (the legacy row of that external id) or liveRef names, by the session
// content rule asked of the run the row belongs to (liveReach.content, matching contentRuns
// on GET /live/.../timeline). Another person's launched run stays its launcher's even when
// oversight is enabled. What another module stored from a session (a sandbox replay's steps
// and outputs, or a session comparison) is read under this answer. A session with no observed
// row names nobody's session, and nobody reaches it.
func (m *Module) ReachesObservedSessionFor(ctx context.Context, tenant model.TenantID, reader SessionReader, sessionRef, liveRef string) (bool, error) {
	if m.Data == nil {
		return false, errNoData
	}
	var runRef string
	found := false
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		if liveRef != "" {
			id, ok := parseLiveRef(liveRef)
			if !ok {
				return nil
			}
			rec, err := findLiveByID(ctx, sc, id)
			if errors.Is(err, store.ErrNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			runRef, found = rec.String(colLiveRunRef), true
			return nil
		}
		repo, err := sc.Ext(liveKind)
		if err != nil {
			return err
		}
		recs, _, err := repo.List(ctx, model.Query{Filters: liveKeyFilters(sessionRef, ""), Limit: 1})
		if err != nil {
			return err
		}
		if len(recs) == 1 {
			runRef, found = recs[0].String(colLiveRunRef), true
		}
		return nil
	})
	if err != nil || !found {
		// No observed row: nothing names whose session this was, so nobody reaches it.
		return false, err
	}
	return m.liveReachOf(tenant, reader).content(ctx, runRef)
}
