// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/governance"
)

// scripted is a person with a session and an API token exchanged from it.
type scripted struct{ id, session, token string }

func (h *harness) scripted(admin string, tenant model.TenantID, name, role, scope string) scripted {
	h.t.Helper()
	id, session := h.roleUser(admin, tenant, name+"@larkspur.example", role)
	return scripted{id, session, authtest.Exchange(h.t, h.authr, session, scope)}
}

// groupWorld is an organization with one agent, and what each credential gets when it renames it.
type groupWorld struct {
	*harness
	admin  string
	tenant model.TenantID
	agent  model.Agent
	writes int
}

func newGroupWorld(t *testing.T) *groupWorld {
	t.Helper()
	h := newHarness(t)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "larkspur")
	return &groupWorld{harness: h, admin: admin, tenant: tenant, agent: h.createAgent(tenant, "bot", "")}
}

func (w *groupWorld) rename(credential string) resp {
	w.t.Helper()
	w.writes++
	return w.do("PATCH", "/v1/agents/"+w.agent.ID.String(), credential,
		map[string]any{"name": fmt.Sprintf("bot-%d", w.writes)}, tenantHdr(w.tenant))
}

// expect checks what the person's session and their token get.
func (w *groupWorld) expect(who string, p scripted, session, token int) {
	w.t.Helper()
	if r := w.rename(p.session); r.code != session {
		w.t.Errorf("%s, with their session = %d %s, want %d", who, r.code, r.raw, session)
	}
	if r := w.rename(p.token); r.code != token {
		w.t.Errorf("%s, with their API token = %d %s, want %d", who, r.code, r.raw, token)
	}
}

// What the organization forbids a group holds for the API tokens of everybody in it, however
// they are in it and whenever the token was issued.
func TestAGroupsForbidHoldsForTheTokensOfItsMembers(t *testing.T) {
	w := newGroupWorld(t)
	mia := w.scripted(w.admin, w.tenant, "mia", auth.RoleEditor, "write")
	nils := w.scripted(w.admin, w.tenant, "nils", auth.RoleEditor, "write")
	lena := w.scripted(w.admin, w.tenant, "lena", auth.RoleEditor, "write")
	owen := w.scripted(w.admin, w.tenant, "owen", auth.RoleEditor, "write")
	contractors := w.createGroup(auth.Principal{}, w.tenant, "Contractors", "contractors", mia.id)
	nights := w.createGroup(auth.Principal{}, w.tenant, "Night shift", "night-shift", nils.id)
	w.nestGroup(auth.Principal{}, w.tenant, nights, contractors)
	everybody := map[string]scripted{
		"Mia, a contractor": mia, "Nils, in a group of contractors": nils,
		"Lena, a contractor since after her token was issued": lena, "Owen, in no group": owen,
	}
	for who, p := range everybody {
		w.expect(who+" (nothing forbidden yet)", p, http.StatusOK, http.StatusOK)
	}

	w.publishGrant(w.admin, w.tenant, `forbid(principal in Group::"`+contractors.String()+`", action == Action::"agent:write", resource);`)
	authtest.SetMembers(t, w.st, contractors, model.ID(mia.id), model.ID(lena.id))
	for who, p := range everybody {
		if p == owen {
			w.expect(who, p, http.StatusOK, http.StatusOK)
			continue
		}
		w.expect(who, p, http.StatusForbidden, http.StatusForbidden)
		if r := w.rename(authtest.Exchange(t, w.authr, p.session, "write")); r.code != http.StatusForbidden {
			t.Errorf("%s, with a token exchanged after the rule = %d %s, want 403", who, r.code, r.raw)
		}
		// The refusal says the same: a rule of the organization, not a role they lack.
		if s, a := errMessage(w.rename(p.session)), errMessage(w.rename(p.token)); s == "" || a != s {
			t.Errorf("%s is refused with %q by session and %q by token, want one sentence", who, s, a)
		}
	}

	// Lifting the rule gives every token back as it was.
	w.publishGrant(w.admin, w.tenant, "")
	for who, p := range everybody {
		w.expect(who+" (the rule lifted)", p, http.StatusOK, http.StatusOK)
	}
}

// A permit that leaves a group out leaves out the tokens of the people in it.
func TestAPermitThatLeavesAGroupOutLeavesOutTheTokensOfItsMembers(t *testing.T) {
	w := newGroupWorld(t)
	mia := w.scripted(w.admin, w.tenant, "mia", auth.RoleViewer, "read")
	owen := w.scripted(w.admin, w.tenant, "owen", auth.RoleViewer, "read")
	contractors := w.createGroup(auth.Principal{}, w.tenant, "Contractors", "contractors", mia.id)
	w.publishGrant(w.admin, w.tenant, `permit(principal in Role::"viewer", action == Action::"agent:write", resource) unless { principal in Group::"`+contractors.String()+`" };`)
	w.expect("Owen, whom the permit reaches", owen, http.StatusOK, http.StatusOK)
	w.expect("Mia, whom the permit leaves out", mia, http.StatusForbidden, http.StatusForbidden)
}

// What a role takes away from the people of a group it takes away from their tokens, and the
// refusal names the role to both.
func TestARolesDenyGivenToAGroupHoldsForTheTokensOfItsMembers(t *testing.T) {
	w := newGroupWorld(t)
	mia := w.scripted(w.admin, w.tenant, "mia", auth.RoleEditor, "write")
	owen := w.scripted(w.admin, w.tenant, "owen", auth.RoleEditor, "write")
	desk := w.createGroup(auth.Principal{}, w.tenant, "Help desk", "help-desk", mia.id)
	if err := governance.SeedStoredAuthorizationForTest(t.Context(), w.st, w.tenant, map[model.Kind][]model.Record{
		"governance.custom_role": {{"name": "desk", "base_role": auth.RoleViewer, "permissions": `[]`, "groups": `[]`, "denies": `["agent:read"]`, "created_by": "fixture"}},
		"governance.scoped_grant": {{"subject_kind": "group", "subject_ref": desk.String(), "grant_role": "desk", "role_custom": true,
			"scope_tree": "tenant", "scope_ref": "", "scope_class": "", "created_by": "fixture", "note": ""}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := w.gov.ReloadActivePDP(t.Context(), w.tenant); err != nil {
		t.Fatal(err)
	}
	read := func(credential string) resp {
		return w.do("GET", "/v1/agents/"+w.agent.ID.String(), credential, nil, tenantHdr(w.tenant))
	}
	for name, credential := range map[string]string{"session": owen.session, "API token": owen.token} {
		if r := read(credential); r.code != http.StatusOK {
			t.Errorf("Owen, whom no role denies the read, with their %s = %d %s, want 200", name, r.code, r.raw)
		}
	}
	session, token := read(mia.session), read(mia.token)
	if session.code == http.StatusOK || token.code != session.code || errMessage(token) != errMessage(session) {
		t.Errorf("Mia, whose group's role denies the read: session = %d %s, API token = %d %s; want the same refusal",
			session.code, session.raw, token.code, token.raw)
	}
}

// Every way the server asks the policies about a person's token finds what binds their group: a
// decision, one with its reasons, the evidence of one, a tool call and its evidence. A rule
// about a workspace refuses a tool call, which names none, for the token as for the person.
func TestEveryPolicyQuestionBindsATokenByTheGroupsOfItsPerson(t *testing.T) {
	w := newGroupWorld(t)
	mia := w.scripted(w.admin, w.tenant, "mia", auth.RoleEditor, "write")
	contractors := w.createGroup(auth.Principal{}, w.tenant, "Contractors", "contractors", mia.id)
	engine := w.gov.ScopedGrants()
	questions := []struct {
		name    string
		refused func(context.Context, auth.Request) (bool, error)
	}{
		{"a decision", func(ctx context.Context, req auth.Request) (bool, error) {
			d, err := engine.Scoped(ctx, req)
			return d.Effect == auth.EffectForbid, err
		}},
		{"a decision with its reasons", func(ctx context.Context, req auth.Request) (bool, error) {
			d, why, err := engine.(auth.ScopedExplanationAuthorizer).ScopedExplanation(ctx, req)
			return d.Effect == auth.EffectForbid && len(why.RemovedBy) > 0, err
		}},
		{"the evidence of a decision", func(ctx context.Context, req auth.Request) (bool, error) {
			d, err := engine.(auth.ScopedEvidenceAuthorizer).ScopedEvidence(ctx, req)
			return d.ForbidAbsence.Verdict == auth.CheckBroken, err
		}},
		{"a tool call", func(ctx context.Context, req auth.Request) (bool, error) {
			d, err := engine.(auth.PolicyEvaluator).Evaluate(ctx, req)
			return !d.Allow, err
		}},
		{"the evidence of a tool call", func(ctx context.Context, req auth.Request) (bool, error) {
			d, err := engine.(auth.PolicyEvidenceEvaluator).EvaluateEvidence(ctx, req)
			return d.ForbidAbsence.Verdict == auth.CheckBroken, err
		}},
	}
	ask := func(credential string) map[string]bool {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		answers := map[string]bool{}
		for _, q := range questions {
			refused, err := q.refused(ctx, auth.Request{
				Principal: w.principalOf(credential), Tenant: w.tenant, Permission: "agent:write",
				Resource: auth.ResourceAttrs{Kind: "agent", ID: w.agent.ID.String()},
			})
			if err != nil {
				t.Fatalf("%s: %v", q.name, err)
			}
			answers[q.name] = refused
		}
		return answers
	}

	w.publishGrant(w.admin, w.tenant, `forbid(principal in Group::"`+contractors.String()+`", action == Action::"agent:write", resource);`)
	session, token := ask(mia.session), ask(mia.token)
	for _, q := range questions {
		if !session[q.name] || !token[q.name] {
			t.Errorf("%s, with the group forbidden: refused to the session %t, to the API token %t; want both", q.name, session[q.name], token[q.name])
		}
	}

	w.createWorkspace(w.tenant, "payments")
	w.publishGrant(w.admin, w.tenant, `forbid(principal in Group::"`+contractors.String()+`", action == Action::"agent:write", resource in Workspace::"payments");`)
	session, token = ask(mia.session), ask(mia.token)
	if !session["a tool call"] || !token["a tool call"] {
		t.Errorf("a tool call, with the group forbidden in one workspace: refused to the session %t, to the API token %t; want both", session["a tool call"], token["a tool call"])
	}
	if session["a decision"] || token["a decision"] {
		t.Errorf("an agent outside that workspace: refused to the session %t, to the API token %t; want neither", session["a decision"], token["a decision"])
	}
}

// A group gives the tokens of its people nothing: neither a rule that permits the group, nor a
// role granted to it, nor its place outside what everybody else is forbidden.
func TestAGroupGivesTheTokensOfItsMembersNothing(t *testing.T) {
	t.Run("a permit for the group", func(t *testing.T) {
		w := newGroupWorld(t)
		mia := w.scripted(w.admin, w.tenant, "mia", auth.RoleViewer, "read")
		owen := w.scripted(w.admin, w.tenant, "owen", auth.RoleViewer, "read")
		operators := w.createGroup(auth.Principal{}, w.tenant, "Operators", "operators", mia.id)
		w.publishGrant(w.admin, w.tenant, `permit(principal in Group::"`+operators.String()+`", action == Action::"agent:write", resource);`)
		w.expect("Mia, whose group is permitted", mia, http.StatusOK, http.StatusForbidden)
		w.expect("Owen, in no group", owen, http.StatusForbidden, http.StatusForbidden)
	})
	t.Run("a role granted to the group", func(t *testing.T) {
		w := newGroupWorld(t)
		mia := w.scripted(w.admin, w.tenant, "mia", auth.RoleViewer, "read")
		operators := w.createGroup(auth.Principal{}, w.tenant, "Operators", "operators", mia.id)
		if err := governance.SeedStoredAuthorizationForTest(t.Context(), w.st, w.tenant, map[model.Kind][]model.Record{
			"governance.scoped_grant": {{"subject_kind": "group", "subject_ref": operators.String(), "grant_role": auth.RoleEditor, "role_custom": false,
				"scope_tree": "tenant", "scope_ref": "", "scope_class": "", "created_by": "fixture", "note": ""}},
		}); err != nil {
			t.Fatal(err)
		}
		if err := w.gov.ReloadActivePDP(t.Context(), w.tenant); err != nil {
			t.Fatal(err)
		}
		w.expect("Mia, whose group is an editor", mia, http.StatusOK, http.StatusForbidden)
	})
	t.Run("a rule that forbids everybody else", func(t *testing.T) {
		w := newGroupWorld(t)
		mia := w.scripted(w.admin, w.tenant, "mia", auth.RoleEditor, "write")
		owen := w.scripted(w.admin, w.tenant, "owen", auth.RoleEditor, "write")
		operators := w.createGroup(auth.Principal{}, w.tenant, "Operators", "operators", mia.id)
		w.publishGrant(w.admin, w.tenant, `forbid(principal, action == Action::"agent:write", resource) unless { principal in Group::"`+operators.String()+`" };`)
		w.expect("Mia, whose group is spared", mia, http.StatusOK, http.StatusForbidden)
		w.expect("Owen, in no group", owen, http.StatusForbidden, http.StatusForbidden)
	})
}

// A refusal of a token replays as the refusal it was, whatever the policies say now.
func TestReplayingARefusalOfATokenAnswersRefused(t *testing.T) {
	w := newGroupWorld(t)
	mia := w.scripted(w.admin, w.tenant, "mia", auth.RoleEditor, "write")
	contractors := w.createGroup(auth.Principal{}, w.tenant, "Contractors", "contractors", mia.id)
	replay := func(at time.Time) resp {
		t.Helper()
		return w.do("POST", "/v1/m/governance/decisions/replay", w.admin, map[string]any{
			"at": at.Format(time.RFC3339Nano), "principal": w.principalOf(mia.token).CredID.String(),
			"resource": w.agent.ID.String(), "resource_kind": "agent", "action": "agent:write",
			"source_instance": "olivares", "action_vocabulary": "olivares.permission.v1",
		}, tenantHdr(w.tenant))
	}
	expect := func(when string, at time.Time, outcome string) {
		t.Helper()
		if r := replay(at); r.code != http.StatusOK || r.body["status"] != "reconstructed" ||
			r.body["outcome"] != outcome || r.body["recorded_outcome"] != outcome || r.body["used_live_policy"] != false {
			t.Errorf("replay of the token's write %s = %d %s, want reconstructed as %s without the live policies", when, r.code, r.raw, outcome)
		}
	}

	if r := w.rename(mia.token); r.code != http.StatusOK {
		t.Fatalf("the token's write before the rule = %d %s, want 200", r.code, r.raw)
	}
	before := time.Now().UTC()
	w.publishGrant(w.admin, w.tenant, `forbid(principal in Group::"`+contractors.String()+`", action == Action::"agent:write", resource);`)
	if r := w.rename(mia.token); r.code != http.StatusForbidden {
		t.Fatalf("the token's write under the rule = %d %s, want 403", r.code, r.raw)
	}
	under := time.Now().UTC()
	expect("before the rule", before, "allow")
	expect("under the rule", under, "deny")
	w.publishGrant(w.admin, w.tenant, "")
	authtest.SetMembers(t, w.st, contractors)
	expect("under the rule, once it is lifted and the group is empty", under, "deny")
}
