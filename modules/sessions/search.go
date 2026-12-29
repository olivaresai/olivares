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

// searchKindSession tags the sessions the console's one search box finds. Its ID is the
// session's address in the console (`run:<ref>`), so a hit opens that session.
const searchKindSession = "sessions.run"

// searchScanRuns bounds the runs one search reads, most recent first: the console's
// search is a bounded name scan (core/api/search.go), and the Sessions list, with its
// own paging, is the exhaustive surface.
const searchScanRuns = 500

// SearchKinds puts sessions in the federated console search (GET /v1/search), gated on
// the permission GET /runs requires, so the search never widens what a caller can list.
func (m *Module) SearchKinds() []api.SearchKind {
	return []api.SearchKind{{
		Kind:       searchKindSession,
		Permission: permRunRead,
		Search:     m.searchRuns,
	}}
}

// searchRuns finds a session by its name, by its reference and, for a caller who may
// read the conversation, by its title and redacted message text. Transcript reads
// happen outside the list transaction. q is already lower-cased.
func (m *Module) searchRuns(ctx context.Context, mc api.ModuleContext, q string, limit int) ([]api.SearchResult, error) {
	var out []api.SearchResult
	var recs []model.Record
	// The search lists only the runs the caller may list (GET /runs): their own,
	// unless they read other people's runs. Asked before the view: for a person of a
	// department the admission seam reads the store, which a store of one connection
	// cannot do from inside it.
	own, ownOnly := m.readableRuns(auth.WithAuthorizationRecording(ctx, nil), mc)
	err := mc.Data.View(ctx, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		query := model.Query{
			Limit: searchScanRuns,
			Sort:  []model.Sort{{Column: model.ColCreatedAt, Desc: true}},
		}
		if ownOnly {
			query.Filters = storeFilters(own)
		}
		recs, _, err = repo.List(ctx, query)
		return err
	})
	if err != nil {
		return nil, err
	}

	for _, rec := range recs {
		ref, name := rec.String(colRunRef), rec.String(colRunName)
		title := rec.String(colRunTitle)
		byTitle := title != "" && strings.Contains(strings.ToLower(title), q)
		if byTitle && !titleReadable(ctx, mc, rec) {
			byTitle, title = false, ""
		}
		matched := byTitle || strings.Contains(strings.ToLower(name), q) || strings.Contains(strings.ToLower(ref), q)
		if !matched && m.opensConversation(ctx, mc, rec) {
			messages, readErr := m.runMessages(ctx, mc.Tenant, ref, messageQuery{all: true, needle: q, limit: 1})
			if readErr != nil {
				if ctxErr := ctx.Err(); ctxErr != nil {
					return nil, ctxErr
				}
				// A transcript the messages route refuses (another tool, given secrets, a
				// registry token, a session from before profiles) matches nothing, and
				// never fails the search of every other session.
				m.debugf("sessions: search skipped an unreadable transcript", "run_ref", ref, "err", redactErr(readErr))
				continue
			}
			m.auditActivityRead(ctx, mc, ref, "sessions.run.messages")
			matched = messages.Total > 0
		}
		if !matched {
			continue
		}
		shown := name
		if shown == "" && title != "" && titleReadable(ctx, mc, rec) {
			shown = title
		}
		if shown == "" {
			shown = ref
		}
		out = append(out, api.SearchResult{
			Kind: searchKindSession, ID: "run:" + ref, Name: shown, Detail: m.toRunDTO(rec).State,
		})
		if limit > 0 && len(out) >= limit {
			return out, nil
		}
	}
	return out, nil
}

// opensConversation is the question GET /runs/{ref}/messages asks of its caller, asked of
// one listed run: the owner gate on the run's own resource (refuseUnreachedRun, whose admin
// question is not the list's workspace-less one), then the read and output permissions on
// the run in its own workspace.
func (m *Module) opensConversation(ctx context.Context, mc api.ModuleContext, rec model.Record) bool {
	probeCtx := auth.WithAuthorizationRecording(ctx, nil)
	admin := func() bool { return mc.Admits(probeCtx, permRunAdmin, runResource(rec)) }
	return m.reachesRun(rec, mc.Principal, admin) && runReadable(probeCtx, mc, rec) && titleReadable(probeCtx, mc, rec)
}
