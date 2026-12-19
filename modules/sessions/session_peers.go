// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const (
	sameTemplatePeerRule = "same-template"
	// ownSessionsPeerRule opens a session's sends to every live session of its own launcher
	// in its workspace (sameLauncher), with no list to keep. It is also what a session that
	// never had its peers chosen follows: a person's sessions talk to each other by default.
	// Choosing peers (a list, even an empty one, or same-template) replaces it, and another
	// person's session is reached only by naming it.
	ownSessionsPeerRule = "own-sessions"
	maxRunPeers         = 128
)

type setRunPeersRequest struct {
	Peers     *[]string `json:"peers,omitempty"`
	PeersRule *string   `json:"peers_rule,omitempty"`
}

// handleSetRunPeers stores one operator choice on the existing run row. The
// route supplies run-write authorization in the run's recorded workspace.
func (m *Module) handleSetRunPeers(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if m.refuseForeignSteering(w, r, mc) {
		return
	}
	var body setRunPeersRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	if (body.Peers == nil) == (body.PeersRule == nil) || (body.PeersRule != nil && *body.PeersRule != sameTemplatePeerRule && *body.PeersRule != ownSessionsPeerRule) {
		writeJSON(w, http.StatusBadRequest, errorBody("choose peers or peers_rule: same-template or own-sessions"))
		return
	}
	peers, rule := []string{}, ""
	if body.Peers != nil {
		peers = *body.Peers
		if !validRunPeers(peers) {
			writeJSON(w, http.StatusBadRequest, errorBody("peers must be distinct canonical session IDs (at most 128)"))
			return
		}
	} else {
		rule = *body.PeersRule
	}
	if rule == sameTemplatePeerRule {
		if err := mc.GatedRouteEdition(http.MethodPost, "/v1/m/sessions/templates"); err != nil {
			writeRunErr(w, r, err)
			return
		}
	}
	ref := chi.URLParam(r, "ref")
	release, err := m.rt.lockRunContext(r.Context(), liveKey(mc.Tenant, ref))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	defer release()
	// Authorize after releasing the read transaction: the scoped-grant engine
	// may read the same store, and SQLite has only one connection. Keep the run
	// operation lock and revalidate the authorized peer's identity before writing.
	selected := make(map[string]model.Record, len(peers))
	if len(peers) > 0 {
		var sender model.Record
		err = mc.Data.View(r.Context(), func(sc store.Scope) error {
			repo, err := sc.Ext(runKind)
			if err != nil {
				return err
			}
			rec, err := findRunRec(r.Context(), repo, ref)
			if err != nil {
				return err
			}
			sender = rec
			if rec.String(colRunWorkspacePath) == "" || rec.String(colRunAuthzWorkspaceID) == "" {
				return &runErr{http.StatusUnprocessableEntity, "run folder is not recorded"}
			}
			for _, sid := range peers {
				peer, err := m.findSessionPeer(r.Context(), mc.Tenant, repo, rec, sid)
				if err != nil {
					return err
				}
				if peer == nil || sid == rec.String(colRunClaimSID) {
					return &runErr{http.StatusUnprocessableEntity, "peer must be another readable live session in this authorization workspace"}
				}
				selected[sid] = peer
			}
			return nil
		})
		if err != nil {
			writeRunErr(w, r, err)
			return
		}
		for _, sid := range peers {
			// Naming another person's or unowned session as a peer is team coordination
			// (rows K2/K3, Olivares AI Engineer); naming one's own sessions stays Community (S4).
			if !sameLauncher(sender, selected[sid]) {
				if err := mc.GatedRouteEdition(http.MethodPost, "/v1/m/sessions/channels"); err != nil {
					writeRunErr(w, r, err)
					return
				}
			}
			// The chooser reaches the peer, and the link is one whose sends deliver
			// (peerLinkDelivers): a link the send would always refuse is refused here.
			if !m.sessionPeerReached(r.Context(), mc.Tenant, mc.Principal, selected[sid]) || !m.peerLinkDelivers(r.Context(), mc.Tenant, sender, selected[sid], mc.Principal) {
				writeRunErr(w, r, &runErr{http.StatusUnprocessableEntity, "peer must be another readable live session in this authorization workspace"})
				return
			}
		}
	}
	// The tenant's peer links change only under this lock, so the idle policy's
	// peer check and its stop never straddle a link; held for the write alone, not
	// for the authorizer callouts above.
	releasePeers, err := m.rt.lockRunContext(r.Context(), idlePeerAdmissionKey(mc.Tenant))
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	defer releasePeers()
	var dto runDTO
	var rec model.Record
	err = mc.Data.Mutate(r.Context(), func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rec, err = findRunRec(r.Context(), repo, ref)
		if err != nil {
			return err
		}
		if rec.String(colRunWorkspacePath) == "" || rec.String(colRunAuthzWorkspaceID) == "" {
			return &runErr{http.StatusUnprocessableEntity, "run folder is not recorded"}
		}
		if rule == sameTemplatePeerRule && rec.String(colTemplateID) == "" {
			return &runErr{http.StatusUnprocessableEntity, "same-template requires a run launched from a template"}
		}
		for _, sid := range peers {
			peer, err := m.findSessionPeer(r.Context(), mc.Tenant, repo, rec, sid)
			if err != nil {
				return err
			}
			before := selected[sid]
			if peer == nil || sid == rec.String(colRunClaimSID) ||
				peer.String(model.ColID) != before.String(model.ColID) ||
				peer.String(colRunAuthzWorkspaceID) != before.String(colRunAuthzWorkspaceID) ||
				peer.String(colRunWorkspacePath) != before.String(colRunWorkspacePath) ||
				peer.Int(colClaimFence) != before.Int(colClaimFence) {
				return &runErr{http.StatusUnprocessableEntity, "peer must be another readable live session in this authorization workspace"}
			}
		}
		raw, _ := json.Marshal(peers)
		rec[colRunPeers], rec[colRunPeersRule] = string(raw), rule
		rec, err = repo.Update(r.Context(), rec)
		if err != nil {
			return err
		}
		_, err = sc.Audit().Append(r.Context(), model.AuditDraft{
			Actor: mc.Principal.Actor(), ActorKind: mc.Principal.ActorKind(),
			Action: "sessions.run.peers", TargetKind: runKind, TargetID: model.ID(rec.String(model.ColID)),
			Meta: map[string]any{"run_ref": ref, "peers": peers, "peers_rule": rule},
		})
		dto = m.toRunDTO(rec)
		return err
	})
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	m.showContent(r.Context(), mc, rec, &dto)
	writeJSON(w, http.StatusOK, dto)
}

// ownSessionsRule reports whether rec's sends follow the own-sessions rule: chosen as its
// rule, or the default of a session whose peers were never chosen (no list stored at all;
// an empty stored list is a choice of none).
func ownSessionsRule(rec model.Record) bool {
	rule := rec.String(colRunPeersRule)
	return rule == ownSessionsPeerRule || (rule == "" && rec.String(colRunPeers) == "")
}

func validRunPeers(peers []string) bool {
	if len(peers) > maxRunPeers {
		return false
	}
	seen := map[string]bool{}
	for _, sid := range peers {
		if !validCanonicalSID(sid) || seen[sid] {
			return false
		}
		seen[sid] = true
	}
	return true
}

// An absent historical selection conveys no authority. Invalid stored lists
// also fail closed; they cannot make the same-template rule a fallback grant.
func readRunPeers(rec model.Record) ([]string, bool) {
	peers := []string{}
	if raw := rec.String(colRunPeers); raw != "" {
		if json.Unmarshal([]byte(raw), &peers) != nil || peers == nil || !validRunPeers(peers) {
			return []string{}, false
		}
	}
	return peers, true
}

func runPeers(rec model.Record) []string {
	peers, _ := readRunPeers(rec)
	return peers
}

func (m *Module) findSessionPeer(ctx context.Context, tenant model.TenantID, repo store.GenericRepo, sender model.Record, sid string) (model.Record, error) {
	if !validCanonicalSID(sid) || sender.String(colRunWorkspacePath) == "" || sender.String(colRunAuthzWorkspaceID) == "" {
		return nil, nil
	}
	recs, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{
		eq(colRunClaimSID, sid), eq(colRunAuthzWorkspaceID, sender.String(colRunAuthzWorkspaceID)),
	}, Limit: 2})
	if err != nil || len(recs) != 1 {
		return nil, err
	}
	peer := recs[0]
	if m.WorkAuthorizer == nil || peer.String(colRunWorkspacePath) == "" || !m.runPeerLive(tenant, peer) {
		return nil, nil
	}
	return peer, nil
}

func (m *Module) sessionPeerReadable(ctx context.Context, tenant model.TenantID, p auth.Principal, peer model.Record) bool {
	workspace, err := model.ParseID(peer.String(colRunAuthzWorkspaceID))
	if err != nil {
		return false
	}
	// The resource the native run routes authorize: kind "run" and the stored ID.
	resource := auth.ResourceFor(permRunRead)
	resource.ID, resource.WorkspaceID = peer.String(model.ColID), workspace
	return m.WorkAuthorizer.Authorize(ctx, auth.Request{Principal: p, Tenant: tenant, Permission: permRunRead, Resource: resource}).Allow
}

// sessionPeerReached reports whether p may make peer a session its own session writes to: a
// peer send puts a work item in the peer's inbox, which is acting on that session. So the
// peer is asked the session owner rule (reachesRun), as every route on one run is, after the
// read permission in its workspace: p launched it, or p is an administrator of it and it
// records no person's account or Business oversight is on. It is asked when the peers are
// chosen (PUT /runs/{ref}/peers), of the person who chooses. The send does not ask it of
// the sending session's credential: that credential is whoever last started the process,
// not who started the session, so the send is decided on the two stored runs (peerDelivers).
func (m *Module) sessionPeerReached(ctx context.Context, tenant model.TenantID, p auth.Principal, peer model.Record) bool {
	if !m.sessionPeerReadable(ctx, tenant, p, peer) {
		return false
	}
	return m.reachesRun(peer, p, func() bool {
		return m.WorkAuthorizer.Authorize(ctx, auth.Request{Principal: p, Tenant: tenant, Permission: permRunAdmin, Resource: runResource(peer)}).Allow
	})
}

func (m *Module) runPeerLive(tenant model.TenantID, rec model.Record) bool {
	live, ok := m.rt.getLive(tenant, rec.String(colRunRef))
	if !ok {
		return false
	}
	live.mu.Lock()
	defer live.mu.Unlock()
	return !live.finalized && !live.stopRequested && live.context != nil && live.context.Err() == nil &&
		live.claim.SID == rec.String(colRunClaimSID) && live.claim.Fence == rec.Int(colClaimFence) &&
		live.companion.Dir == rec.String(colRunWorkspacePath)
}

// The caller holds the run operation lock through the work mutation to exclude revocation.
func (m *Module) sessionPeerAllowed(ctx context.Context, tenant model.TenantID, p auth.Principal, companion RuntimeCompanion, sid string) (bool, error) {
	allowed, listed := false, false
	var sender, peer model.Record
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		sender, err = findRunRec(ctx, repo, p.SessionRunRef)
		if err != nil {
			return err
		}
		workspace, _ := p.ConfinedWorkspaceIn(tenant)
		live, ok := m.rt.getLive(tenant, p.SessionRunRef)
		if !ok || live.launchID != companion.LaunchID || !m.runPeerLive(tenant, sender) || sender.String(colRunAuthzWorkspaceID) != workspace.String() || sender.String(colRunWorkspacePath) != companion.Dir {
			return nil
		}
		peers, valid := readRunPeers(sender)
		rule := sender.String(colRunPeersRule)
		if !valid || (rule != "" && ((rule != sameTemplatePeerRule && rule != ownSessionsPeerRule) || len(peers) != 0)) {
			return nil
		}
		peer, err = m.findSessionPeer(ctx, tenant, repo, sender, sid)
		if err != nil || peer == nil {
			return err
		}
		listed = slices.Contains(peers, sid)
		allowed = listed || (rule == sameTemplatePeerRule && sender.String(colTemplateID) != "" && sender.String(colTemplateID) == peer.String(colTemplateID) && sid != p.SessionIdentity) ||
			(ownSessionsRule(sender) && sameLauncher(sender, peer) && sid != p.SessionIdentity)
		return nil
	})
	// Authorize outside this View: SQLite's single connection cannot serve a nested View.
	if err == nil && peer != nil && allowed {
		allowed = m.peerDelivers(ctx, tenant, p, sender, peer, listed)
	}
	return allowed, err
}

// sameLauncher is the one relation between two sessions that makes one the other's own:
// both stored runs record the same launcher account. A recorded account with a recorded
// account, never none with none: a session that records no launcher is nobody's own. It is
// read from the rows, so it does not change with who runs the sending session now (a resume
// by another person mints that person's credential and never rewrites launcher_user_id).
func sameLauncher(a, b model.Record) bool {
	launcher := a.String(colRunLauncherUserID)
	return launcher != "" && launcher == b.String(colRunLauncherUserID)
}

// peerDelivers answers whether the stored run sender may put work in the stored run peer,
// for both branches of a peer send (listed: the peer is named in the sender's list; else it
// was resolved by the same-template rule), on behalf of the sending session's credential p:
//
//	reads   = p may read the peer in its workspace
//	own     = sameLauncher(sender, peer)
//	steered = p is the sending run's own launcher's credential, and that person administers
//	          the peer by the owner rule: one that records no launcher, or any under
//	          Business oversight (reachesRun's administrator term), and never one on
//	          another person's own login (peerAdministeredBy)
//
//	same-template: reads && own
//	listed:        reads && (own || steered)
//
// The same-template rule names no session, so nobody vouched for the pair: only own opens
// it, in every edition, whoever the sender is. A named peer was vouched for by the person
// who made the link (peerLinkDelivers, asked at the choice); the send admits it for the same
// reason, asked again now. The person in p never stands in for who started the sending
// session: when p is not that launcher's (the session was resumed by another person), only
// own decides, so the session keeps reaching its launcher's sessions and never the
// resumer's. TestWhoseSessionAPeerSendReachesByEverySenderTargetBranchAndOversight is this
// function's table.
func (m *Module) peerDelivers(ctx context.Context, tenant model.TenantID, p auth.Principal, sender, peer model.Record, listed bool) bool {
	if !m.sessionPeerReadable(ctx, tenant, p, peer) {
		return false
	}
	if sameLauncher(sender, peer) {
		return true
	}
	return listed && launches(sender, p) && m.peerAdministeredBy(ctx, tenant, p, peer)
}

// peerAdministeredBy is the administrator term of the owner rule asked of a peer, for an
// act: p is admitted for sessions:run:admin on it, and it records no person's account or
// Business oversight is on. A send puts work in the peer's inbox, which is acting on it, so
// the peer is also asked what every run route that acts asks (refuseAnotherPersonsRun): a
// session on a person's own login is acted on by that person only, an administrator under
// oversight included. A login that cannot be read is refused.
func (m *Module) peerAdministeredBy(ctx context.Context, tenant model.TenantID, p auth.Principal, peer model.Record) bool {
	if peer.String(colRunLauncherUserID) != "" && !m.overseesOthers() {
		return false
	}
	if !m.WorkAuthorizer.Authorize(ctx, auth.Request{Principal: p, Tenant: tenant, Permission: permRunAdmin, Resource: runResource(peer)}).Allow {
		return false
	}
	return m.refuseAnotherPersonsRun(ctx, tenant, peer, p) == nil
}

// peerLinkDelivers answers, when a person makes a link, whether its sends will deliver
// while the sending session runs for its launcher: the peer is the sending run's own
// (sameLauncher), or the chooser is that launcher and administers the peer, the question
// the send asks again as steered (peerAdministeredBy). A link an administrator would make
// between two other people's sessions delivers by neither, and neither does one to a
// session on another person's own login, so each is refused when it is made rather than
// stored and never delivered.
func (m *Module) peerLinkDelivers(ctx context.Context, tenant model.TenantID, sender, peer model.Record, chooser auth.Principal) bool {
	return sameLauncher(sender, peer) || (launches(sender, chooser) && m.peerAdministeredBy(ctx, tenant, chooser, peer))
}
