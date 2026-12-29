// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// A peer is a session whose inbox the chooser's own session may write into (the session
// tool olivares_peer_send makes a work item that peer owns). That is acting on the peer, so
// the peer is asked the session owner rule (reachesRun), as every route on one run is: the
// person who started it, or an administrator under Business oversight. The permission to
// read sessions in the folder, which every colleague there holds, is not that rule.

// peerOwnerFixture is three live sessions in one folder: Luis's sender, Luis's second
// session and Ana's session. Luis and Ana are Editors, so each holds every permission the
// peer choice and the send ask.
type peerOwnerFixture struct {
	f                *orchestrationFixture
	ana, luis        string // bearer tokens
	anaSID, luisSID  string // the two candidate peers
	session          auth.Principal
	templateID       string
	anaRun, luisPeer string
}

func newPeerOwnerFixture(t *testing.T, templated bool, opts ...Option) *peerOwnerFixture {
	t.Helper()
	f, _, templateID := newSessionPeersFixture(t, templated, opts...)
	ctx := t.Context()
	authr := auth.NewAuthenticator(f.h.st, nil)
	person := func(email string) (string, auth.Principal) {
		t.Helper()
		token := f.h.userToken(f.admin, f.tenant, email, auth.RoleEditor)
		p, err := authr.Authenticate(ctx, token)
		if err != nil || p.UserID.IsZero() {
			t.Fatalf("%s = account %q, %v", email, p.UserID, err)
		}
		return token, p
	}
	x := &peerOwnerFixture{f: f, templateID: templateID}
	var anaP, luisP auth.Principal
	x.ana, anaP = person("ana@peers.test")
	x.luis, luisP = person("luis@peers.test")
	x.anaSID, x.anaRun = newSessionPeer(t, f, templateID, "")
	x.luisSID, x.luisPeer = newSessionPeer(t, f, templateID, "")
	// The fixture's sessions are started in process and record no launcher: record who
	// started each, as a person's launch does (runtime.go, launcher_user_id).
	for run, who := range map[string]auth.Principal{f.run: luisP, x.luisPeer: luisP, x.anaRun: anaP} {
		setRunColumns(t, f.h.m, f.tenant, run, model.Record{colRunLauncherUserID: who.UserID.String()})
	}
	// The credential of Luis's sender session: his own rights, narrowed to the session.
	live, ok := f.h.m.rt.getLive(f.tenant, f.run)
	if !ok {
		t.Fatal("the sender has no supervised process")
	}
	issuer := auth.NewSessionCredentials(authr, func(context.Context, auth.SessionScope) error { return nil })
	bearer, err := issuer.Mint(ctx, luisP, auth.SessionScope{
		TenantID: f.tenant, WorkspaceID: f.workspace, FolderRef: "test-folder", FolderPath: live.companion.Dir,
		SessionRef: f.sid, RunRef: f.run, AgentRef: live.agentRef, Holder: live.claim.Holder, Fence: live.claim.Fence,
	})
	if err != nil {
		t.Fatal(err)
	}
	if x.session, err = issuer.Authenticate(ctx, bearer); err != nil {
		t.Fatal(err)
	}
	return x
}

// choose is PUT /runs/{sender}/peers.
func (x *peerOwnerFixture) choose(token string, body map[string]any) resp {
	return x.f.h.doJSON("PUT", "/v1/m/sessions/runs/"+x.f.run+"/peers", token, body, tenantHdr(x.f.tenant))
}

func TestColleagueCannotChooseAnotherPersonsSessionAsAPeer(t *testing.T) {
	x := newPeerOwnerFixture(t, false)
	// What a session ID that names no session answers.
	absent := x.choose(x.luis, map[string]any{"peers": []string{"osn_" + model.NewID().String()}})
	if absent.code != http.StatusUnprocessableEntity {
		t.Fatalf("an unknown session ID as a peer = %d %s, want 422", absent.code, absent.raw)
	}

	// Luis chooses Ana's session as a peer of his own: refused as a session that is not
	// there for him, the answer an unknown session ID gets, and nothing is stored.
	got := x.choose(x.luis, map[string]any{"peers": []string{x.anaSID}})
	if got.code != http.StatusUnprocessableEntity || got.raw != absent.raw {
		t.Errorf("Luis chooses Ana's session as a peer = %d %s, want the unknown session's 422 %s", got.code, got.raw, absent.raw)
	}
	if got := x.choose(x.luis, map[string]any{"peers": []string{x.luisSID, x.anaSID}}); got.code != http.StatusUnprocessableEntity {
		t.Errorf("Luis chooses his own and Ana's session = %d %s, want 422", got.code, got.raw)
	}
	if rec, err := x.f.h.m.loadRun(t.Context(), x.f.tenant, x.f.run); err != nil || len(runPeers(rec)) != 0 {
		t.Errorf("a refused choice stored peers %v, %v", runPeers(rec), err)
	}

	// His own second session is his to choose.
	if got := x.choose(x.luis, map[string]any{"peers": []string{x.luisSID}}); got.code != http.StatusOK {
		t.Fatalf("Luis chooses his own session as a peer = %d %s, want 200", got.code, got.raw)
	}

	// Business oversight admits administrators, not every colleague: the Editor is still
	// refused.
	x.f.h.m.rt.SteerOthers = steerOthersLicensed
	if got := x.choose(x.luis, map[string]any{"peers": []string{x.anaSID}}); got.code != http.StatusUnprocessableEntity {
		t.Errorf("under oversight, Luis chooses Ana's session = %d %s, want 422", got.code, got.raw)
	}
	// The administrator reaches both sessions, and Luis's session still does not reach
	// Ana's: a link whose sends are always refused is refused when it is made
	// (TestAPeerLinkIsStoredOnlyWhenItsSendsDeliver holds the links that are stored; the
	// sends are in TestAPeerSendAsksTheSessionOwnerRuleAgain).
	if got := x.choose(x.f.admin, map[string]any{"peers": []string{x.anaSID}}); got.code != http.StatusUnprocessableEntity || got.raw != absent.raw {
		t.Errorf("an administrator under oversight links Luis's session to Ana's = %d %s, want the unknown session's 422", got.code, got.raw)
	}
}
