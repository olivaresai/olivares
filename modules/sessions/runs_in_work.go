// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// THE COCKPIT READ (GET /v1/m/sessions/cockpit): a person's own sessions in work, at once,
// each with what it needs from them, and how many are working, idle and waiting for them.
// It is Olivares AI Engineer (COURSE.md, Editions 2026-11-12: «el cockpit va a partir
// de engineer»): the route gate places it (core/api placedRoutes), so the Community build
// answers 403 edition_required and a license for Engineer or above opens it.
//
// It is the person's OWN sessions and nobody else's, whatever their role: the filter is the
// launcher, never readableRuns. An administrator reads another person's session only under
// Business oversight, and that view is the Business cockpit's; here an
// administrator sees their own sessions like anyone else, and a run no person launched is
// nobody's own.
//
// The Go names here say "runs in work" and not the product noun on purpose: the Community
// artifact carries only the session-cockpit literals scripts/community-session-cockpit-
// strings.allow lists, and a symbol name is a literal of the binary.

// The attention of a run in work: what it needs from its person now.
const (
	attentionNeedsYou = "needs_you"
	attentionWorking  = "working"
	attentionIdle     = "idle"
)

// runsInWorkStates are the stored states of a run in work: alive (pending, running and the
// idle it derives to) or held for a person (waiting_approval). An ended run is in the
// Sessions list, not here.
var runsInWorkStates = []string{statePending, stateRunning, stateWaitingApproval}

// runInWorkDTO is a run as the runs list answers it, with its attention.
type runInWorkDTO struct {
	runDTO
	Attention string `json:"attention"`
}

// runsInWorkCounts are the totals over every run in work of the person, not over a page.
type runsInWorkCounts struct {
	Sessions int `json:"sessions"`
	Working  int `json:"working"`
	Idle     int `json:"idle"`
	NeedsYou int `json:"needs_you"`
}

type runsInWorkResponse struct {
	Items  api.JSONArray[runInWorkDTO] `json:"items"`
	Counts runsInWorkCounts            `json:"counts"`
	// HasMore says the person has more runs in work than one read scans; the counts are
	// then over the scanned runs only.
	HasMore bool `json:"has_more"`
}

// runAttention is the one rule of what a run in work needs, the console's runWantsAPerson,
// isWorkingRun and isLiveRun (web/src/features/sessions/provenance.ts) for these states:
// its provider needs a sign-in, its launch waits for an approval, a tool call of the live
// run waits on one, or it stopped after repeated denials; else it works, or it is idle.
func runAttention(dto runDTO) string {
	live := dto.State == statePending || dto.State == stateRunning || dto.State == stateIdle
	switch {
	case dto.ProviderAuthState == "required",
		dto.State == stateWaitingApproval,
		live && dto.PendingApprovalRef != "",
		live && dto.NeedsPerson != nil:
		return attentionNeedsYou
	case dto.State == stateIdle:
		return attentionIdle
	default:
		return attentionWorking
	}
}

// handleRunsInWork lists the caller's own sessions in work, each with what it needs from
// them, and how many are working, idle and waiting for them.
func (m *Module) handleRunsInWork(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	out := runsInWorkResponse{Items: api.JSONArray[runInWorkDTO]{}}
	// A credential that names no person has no sessions of its own: an empty filter value
	// must never reach the store, where it could match the runs nobody launched.
	if mc.Principal.UserID.IsZero() {
		writeJSON(w, http.StatusOK, out)
		return
	}
	q := model.Query{
		Filters: []model.Filter{
			eq(colRunLauncherUserID, mc.Principal.UserID.String()),
			{Column: colState, Op: model.OpIn, Value: runsInWorkStates},
		},
		Sort:  []model.Sort{{Column: model.ColCreatedAt, Desc: true}},
		Limit: runListScanPage,
	}
	var shown []model.Record
	err := mc.Data.View(r.Context(), func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		recs, page, err := repo.List(r.Context(), q)
		if err != nil {
			return err
		}
		out.HasMore = page.HasMore
		items := make([]runDTO, 0, len(recs))
		for _, rec := range recs {
			dto := m.toRunDTO(rec)
			dto.WorkLeaseState = runWorkLeaseState(r.Context(), sc, rec)
			items = append(items, dto)
		}
		m.attachRunFacts(r.Context(), sc, mc.Tenant, items, recs)
		shown = recs
		for _, dto := range items {
			out.Items = append(out.Items, runInWorkDTO{runDTO: dto})
		}
		return nil
	})
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	facts := make([]runDTO, len(out.Items))
	for i := range out.Items {
		facts[i] = out.Items[i].runDTO
	}
	m.attachSourcedFacts(r.Context(), mc.Tenant, facts, shown)
	for i := range out.Items {
		out.Items[i].runDTO = facts[i]
		m.showContent(r.Context(), mc, shown[i], &out.Items[i].runDTO)
		attention := runAttention(out.Items[i].runDTO)
		out.Items[i].Attention = attention
		switch attention {
		case attentionNeedsYou:
			out.Counts.NeedsYou++
		case attentionIdle:
			out.Counts.Idle++
		default:
			out.Counts.Working++
		}
	}
	out.Counts.Sessions = len(out.Items)
	writeJSON(w, http.StatusOK, out)
}
