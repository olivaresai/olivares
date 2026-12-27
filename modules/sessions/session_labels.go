// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"cmp"
	"context"
	"path/filepath"
	"strings"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk/event"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// metaRunRef is where a core Session names the run whose launch attempt opened it. The run
// keeps only its latest attempt's Session (colRunCoreSessionID); an earlier one is told by
// this. A label: it authorizes nothing.
const metaRunRef = "run_ref"

// shownTitle is what a session is called where a page names it: the name a person gave its
// run, or the title cut from its first message; "" when it has neither or the caller may not
// read them (titleReadable). Ask it after the View closes: an admission check reads the store
// itself.
func shownTitle(ctx context.Context, mc api.ModuleContext, rec model.Record) string {
	if !titleReadable(ctx, mc, rec) {
		return ""
	}
	return cmp.Or(rec.String(colRunName), rec.String(colRunTitle))
}

// SessionLabels tells the given core Sessions for the modules that show sessions by that id
// (api.SessionLabel); the composition root wires it in (cmd/olivares boot.go).
//
// Who started a session and where is a fact of that session, so it follows the owner rule
// every run read asks (readableRuns): a caller learns it for their own sessions; an
// administrator, also for the ones no person started and, under Business oversight, for
// everyone's. Its title and its folder are its launcher's words and place, shown where the
// run itself shows them (titleReadable). The program alone is told of every session: the
// access map's own edges name it already. A session no run opened is absent, never guessed.
// It reads and writes nothing else.
func (m *Module) SessionLabels(ctx context.Context, mc api.ModuleContext, sessions []model.ID) (map[model.ID]api.SessionLabel, error) {
	out := map[model.ID]api.SessionLabel{}
	ids := make([]string, 0, len(sessions))
	for _, id := range sessions {
		if !id.IsZero() {
			ids = append(ids, id.String())
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	own, ownOnly := m.readableRuns(auth.WithAuthorizationRecording(ctx, nil), mc)
	var titles []func() // asked after the view (shownTitle)
	tell := func(session model.ID, rec model.Record) {
		label := api.SessionLabel{Engine: cmp.Or(rec.String(colRunProfileDriver), providerDriverClaude)}
		if !ownOnly || readsRun(own, rec) {
			label.RunRef = rec.String(colRunRef)
			label.PersonID = model.ID(rec.String(colRunLauncherUserID))
			titles = append(titles, func() {
				label := out[session]
				label.Title = shownTitle(ctx, mc, rec)
				if rec.String(colWorkspaceRef) != "" && rec.String(colRunWorkspacePath) != "" &&
					(label.Title != "" || titleReadable(ctx, mc, rec)) {
					label.Folder = filepath.Base(rec.String(colRunWorkspacePath))
				}
				out[session] = label
			})
		}
		out[session] = label
	}
	err := m.runtimeData(ctx).View(ctx, mc.Tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		if err := eachRowIn(ctx, repo, colRunCoreSessionID, ids, func(rec model.Record) error {
			tell(model.ID(rec.String(colRunCoreSessionID)), rec)
			return nil
		}); err != nil {
			return err
		}
		// The rest are earlier attempts of a run that has started again since.
		earlier := map[string][]model.ID{}
		var refs, rest []string
		for _, id := range ids {
			if _, told := out[model.ID(id)]; !told {
				rest = append(rest, id)
			}
		}
		if len(rest) == 0 {
			return nil
		}
		if err := eachRowIn(ctx, sc.Sessions(), model.ColID, rest, func(s model.Session) error {
			if ref, _ := s.Metadata[metaRunRef].(string); ref != "" {
				if earlier[ref] == nil {
					refs = append(refs, ref)
				}
				earlier[ref] = append(earlier[ref], s.ID)
			}
			return nil
		}); err != nil || len(refs) == 0 {
			return err
		}
		return eachRowIn(ctx, repo, colRunRef, refs, func(rec model.Record) error {
			for _, session := range earlier[rec.String(colRunRef)] {
				tell(session, rec)
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	for _, title := range titles {
		title()
	}
	return out, nil
}

// AttributeStoredSessionEdge completes a session edge stored before 1.0.6, when what a
// session did was recorded under its canonical sid, a second Session beside the one its
// launch opened. It answers the edge as RecordSessionObservation publishes one today: the
// core Session of the run that holds the sid, the launch grant that covers the access and
// the names of a configured MCP server's tool. Once the launch's own terms are gone, only the
// session's folder, its assigned servers and its program's tools are judged, and any other
// access is undecided. found is false for a sid no run holds: a session this server observed
// and did not start keeps its edges as they are.
func (m *Module) AttributeStoredSessionEdge(ctx context.Context, tenant model.TenantID, edge sdkmodel.EdgeObservation) (out sdkmodel.EdgeObservation, found bool, err error) {
	rec, found, err := m.runOfSID(ctx, tenant, edge.OriginRef)
	if err != nil || !found {
		return edge, false, err
	}
	runRef := rec.String(colRunRef)
	lr, live := m.rt.getLive(tenant, runRef)
	if live = live && lr.claim.SID == edge.OriginRef; !live {
		lr = &liveRun{tenant: tenant, runRef: runRef, companion: LaunchSpec{Dir: rec.String(colRunWorkspacePath)}}
	}
	if edge.ResourceKind == "shell" {
		edge.ResourceRef = strings.TrimRight(edge.ResourceRef, ";&|") // "pwd;" is the program pwd
	}
	out = m.attributeSessionEdge(ctx, lr, edge)
	if !live && (out.Labels[event.SessionGrantLabel] == "" || edge.ResourceKind == resourceKindURL) {
		out.Labels[event.SessionGrantLabel] = event.SessionGrantUndecided
	}
	out.Labels[event.SessionCoreIDLabel] = rec.String(colRunCoreSessionID)
	return out, true, nil
}

// CoreSessionOfSID is the core Session of the run that holds a canonical sid, for a module
// that stored a session under the sid before 1.0.6. found is false when no run holds it.
func (m *Module) CoreSessionOfSID(ctx context.Context, tenant model.TenantID, sid string) (session model.ID, found bool, err error) {
	rec, found, err := m.runOfSID(ctx, tenant, sid)
	if err != nil || !found {
		return "", false, err
	}
	return model.ID(rec.String(colRunCoreSessionID)), true, nil
}

// runOfSID is the newest run that holds a canonical sid; found is false when it opened no
// core Session.
func (m *Module) runOfSID(ctx context.Context, tenant model.TenantID, sid string) (rec model.Record, found bool, err error) {
	if !validCanonicalSID(sid) {
		return nil, false, nil
	}
	err = m.runtimeData(ctx).View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rec, err = newestRun(ctx, repo, eq(colRunClaimSID, sid))
		found = rec.String(colRunCoreSessionID) != ""
		return err
	})
	return rec, found, err
}
