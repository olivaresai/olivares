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
// compare (ObservedSessionFor, ReplayTimelineFor and ReachesObservedSessionFor, carrying
// tools and resources, asked the content rule readsContent), so a door in another module
// answers a person what this module's own routes answer them.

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

// ReplayTimelineFor is the replay timeline of the session sessionRef or liveRef names, for a
// person (ObservedSessionFor). A session reader does not reach answers as one that is not
// there: no action and no error.
func (m *Module) ReplayTimelineFor(ctx context.Context, tenant model.TenantID, reader SessionReader, sessionRef, liveRef string, limit int) ([]ReplayEvent, bool, error) {
	session, reached, err := m.ObservedSessionFor(ctx, tenant, reader, sessionRef, liveRef)
	if err != nil || !reached {
		return nil, false, err
	}
	if session.LiveRef != "" {
		return m.ReplayTimelineByLiveRef(ctx, tenant, session.LiveRef, limit)
	}
	return m.ReplayTimeline(ctx, tenant, session.SessionRef, limit)
}

// ReachesObservedSessionFor reports whether reader reaches the content of the session
// sessionRef or liveRef names (ObservedSessionFor). What another module stored from a session
// (a sandbox replay's steps and outputs, or a session comparison) is read under this answer.
func (m *Module) ReachesObservedSessionFor(ctx context.Context, tenant model.TenantID, reader SessionReader, sessionRef, liveRef string) (bool, error) {
	_, reached, err := m.ObservedSessionFor(ctx, tenant, reader, sessionRef, liveRef)
	return reached, err
}

// ObservedSession names one observed session: the live row LiveRef, or, with none, the
// events recorded on the legacy channel under SessionRef.
type ObservedSession struct {
	SessionRef string
	LiveRef    string
}

// ObservedSessionFor resolves the session a person names to the one observed session whose
// content they reach. liveRef is the opaque id of a live row. sessionRef is any id Olivares
// shows for a session: the run, its core session, its canonical ID or its live row, or the
// tool's own id of an observed session. It answers false for an id that names nothing and for
// a session reader does not reach, alike, by the session content rule asked of the run the
// session belongs to (liveReach.content, matching contentRuns on GET /live/.../timeline):
// another person's launched run stays its launcher's even when oversight is enabled.
func (m *Module) ObservedSessionFor(ctx context.Context, tenant model.TenantID, reader SessionReader, sessionRef, liveRef string) (ObservedSession, bool, error) {
	if m.Data == nil {
		return ObservedSession{}, false, errNoData
	}
	var named []namedSession
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		var err error
		if liveRef != "" {
			named, err = liveRowNamed(ctx, sc, liveRef)
		} else {
			named, err = sessionsNamed(ctx, sc, sessionRef)
		}
		return err
	})
	if err != nil {
		return ObservedSession{}, false, err
	}
	reach := m.liveReachOf(tenant, reader)
	for _, n := range named {
		if reached, err := reach.content(ctx, n.runRef); err != nil || reached {
			return n.session, reached, err
		}
	}
	return ObservedSession{}, false, nil
}

// namedSession is a session an id names, with the run it belongs to ("" for one the plane
// only observes).
type namedSession struct {
	session ObservedSession
	runRef  string
}

// sessionsNamed lists what ref may name, best first. An id the plane minted names one run,
// and the run's own live row holds its actions. The tool's own id is not unique (two homes
// may announce it), so on its own it names the row of the legacy channel, else the only live
// row that carries it.
func sessionsNamed(ctx context.Context, sc store.Scope, ref string) ([]namedSession, error) {
	if ref == "" {
		return nil, nil
	}
	runs, err := sc.Ext(runKind)
	if err != nil {
		return nil, err
	}
	lives, err := sc.Ext(liveKind)
	if err != nil {
		return nil, err
	}
	var named []namedSession
	for _, column := range []string{colRunRef, colRunCoreSessionID, colRunClaimSID} {
		rec, err := newestRun(ctx, runs, eq(column, ref)) // a resumed session keeps its canonical ID
		if err != nil {
			return nil, err
		}
		if rec == nil {
			continue
		}
		run := namedSession{runRef: rec.String(colRunRef)}
		run.session.SessionRef = run.runRef
		rows, _, err := lives.List(ctx, model.Query{Filters: []model.Filter{eq(colLiveRunRef, run.runRef)}, Sort: []model.Sort{{Column: model.ColID, Desc: true}}, Limit: 1})
		if err != nil {
			return nil, err
		}
		if len(rows) == 1 {
			run.session = ObservedSession{LiveRef: rows[0].String(model.ColID)}
		}
		named = append(named, run)
		break
	}
	legacy, _, err := lives.List(ctx, model.Query{Filters: liveKeyFilters(ref, ""), Limit: 1})
	if err != nil {
		return nil, err
	}
	for _, row := range legacy {
		named = append(named, namedSession{session: ObservedSession{SessionRef: ref}, runRef: row.String(colLiveRunRef)})
	}
	rows, err := liveRowNamed(ctx, sc, ref)
	if err != nil {
		return nil, err
	}
	named = append(named, rows...)
	scoped, _, err := lives.List(ctx, model.Query{Filters: []model.Filter{eq(colSessionRef, ref), {Column: colObservationScope, Op: model.OpNotNull}}, Limit: 2})
	if err != nil {
		return nil, err
	}
	if len(scoped) == 1 {
		named = append(named, namedSession{session: ObservedSession{LiveRef: scoped[0].String(model.ColID)}, runRef: scoped[0].String(colLiveRunRef)})
	}
	return named, nil
}

// liveRowNamed is the live row whose opaque id is ref, or none.
func liveRowNamed(ctx context.Context, sc store.Scope, ref string) ([]namedSession, error) {
	id, ok := parseLiveRef(ref)
	if !ok {
		return nil, nil
	}
	rec, err := findLiveByID(ctx, sc, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return []namedSession{{session: ObservedSession{LiveRef: id.String()}, runRef: rec.String(colLiveRunRef)}}, nil
}
