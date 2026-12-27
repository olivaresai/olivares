// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/claude"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

const (
	reportsAgent   = "agent:nightly-reports"
	reportsSponsor = "directory:reports-sponsor"
)

// agentStops are the decisions that stop an agent: what each one writes in the agent's lifecycle,
// what ends it, and why the agent is refused meanwhile.
var agentStops = []struct {
	name       string
	stop, undo model.Record
	why        string
}{
	{"retired", model.Record{"offboard_state": "soft_deleted", "enforcement": "blocked"},
		model.Record{"offboard_state": "none", "enforcement": "monitor"}, "is offboarded"},
	// The block is not written: a server of an earlier release that shares the database clears it.
	{"quarantined", model.Record{"quarantine": "guardian rule 'contain' quarantine (exfil_attempt)"},
		model.Record{"quarantine": nil}, "is quarantined"},
}

// registerReportsAgent makes sponsor the sponsor of reportsAgent. It returns what writes in the
// agent's lifecycle row.
func registerReportsAgent(t *testing.T, eng *engine, tenant model.TenantID, sponsor model.ID) (write func(*testing.T, model.Record)) {
	t.Helper()
	const kind = model.Kind("governance.nhi_lifecycle")
	authtest.EditUser(t, eng.store, sponsor, func(u *model.User) {
		u.ExternalID, u.PasswordChangeRequired = reportsSponsor, false
	})
	row := (&consentEstate{t: t, eng: eng}).seedFenced(tenant, kind, nhiRecord(reportsAgent, "sponsor_ref", reportsSponsor), sponsor)
	return func(t *testing.T, fields model.Record) {
		t.Helper()
		ctx := context.Background()
		if err := eng.store.Mutate(ctx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(kind)
			if err != nil {
				return err
			}
			rec, err := repo.Get(ctx, row)
			if err != nil {
				return err
			}
			for column, value := range fields {
				rec[column] = value
			}
			_, err = repo.Update(ctx, rec)
			return err
		}); err != nil {
			t.Fatalf("write %v in the agent's lifecycle: %v", fields, err)
		}
	}
}

// reportsAgentToken is the agent's own credential: its sponsor's sign-in exchanged for it.
func reportsAgentToken(t *testing.T, a *auth.Authenticator, sponsorLogin string) string {
	t.Helper()
	sponsor, err := a.Authenticate(t.Context(), sponsorLogin)
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.ExchangeToken(t.Context(), sponsor, auth.ExchangeRequest{
		SubjectToken: sponsorLogin, SubjectTokenType: auth.TokenTypeAccessToken, RequestedActorRef: reportsAgent,
		Scope: []string{auth.VerbWrite},
	})
	if err != nil {
		t.Fatalf("exchange the sponsor's sign-in for the agent: %v", err)
	}
	return res.AccessToken
}

// The product asks the lifecycle at each use of an agent's token, on both engines, through
// the wiring it boots with: the token of an agent that somebody stopped works nowhere.
func TestAStoppedAgentsTokenIsRefusedAtOnce(t *testing.T) {
	onConsentEngines(t, func(t *testing.T, e *consentEstate) {
		const email = "sponsor@stopped-agent.test"
		write := registerReportsAgent(t, e.eng, e.tT, e.onboard(e.tT, email, auth.RoleAdmin))
		login := e.login(email, consentMemberPassword)
		token := reportsAgentToken(t, e.eng.authr, login)
		reads := func(token string) int { return e.do(http.MethodGet, "/v1/agents", token, e.tT, nil).code }
		creates := func(name string) int {
			return e.do(http.MethodPost, "/v1/agents", token, e.tT, map[string]any{"name": name, "kind": "claude-code"}).code
		}

		for _, tc := range agentStops {
			if read, created := reads(token), creates("before it is "+tc.name); read != http.StatusOK || created != http.StatusCreated {
				t.Fatalf("the agent before it is %s reads %d and creates %d", tc.name, read, created)
			}
			write(t, tc.stop)
			if read, created := reads(token), creates("once it is "+tc.name); read != http.StatusUnauthorized || created != http.StatusUnauthorized {
				t.Errorf("the %s agent reads %d and creates %d, want both refused", tc.name, read, created)
			}
			if read := reads(login); read != http.StatusOK {
				t.Errorf("the sponsor of the %s agent reads %d, want the person's own sign-in untouched", tc.name, read)
			}
			write(t, tc.undo)
			if read := reads(token); read != http.StatusOK {
				t.Errorf("the agent that is not %s any more reads %d", tc.name, read)
			}
		}
	})
}

// A stopped agent starts no session, and its tools are refused and told why. The sessions it had
// running end and say whose access ended. When the stop is over the agent works again.
func TestAStoppedAgentsSessionsStop(t *testing.T) {
	r, write, token := newReportsAgentRig(t)
	for _, tc := range agentStops {
		t.Run(tc.name, func(t *testing.T) {
			r.in(t).agentStopsAndComesBack(token, tc.why, func() { write(t, tc.stop) }, func() { write(t, tc.undo) })
		})
	}
}

// newReportsAgentRig is a server whose hooks are at their defaults, with reportsAgent registered:
// write writes in the agent's lifecycle row, and token is the agent's own.
func newReportsAgentRig(t *testing.T) (r *agentBoundRig, write func(*testing.T, model.Record), token string) {
	t.Helper()
	t.Setenv("OLIVARES_HOOK_PEP_CONFIG", "")
	// newAgentBoundRig shares its fixture profile via shareProfile; lift the edition route gate
	// so non-admin agent tokens can launch on it in the unlicensed enterprise test build too.
	holdOrganizationKeys(t)
	const email = "sponsor@stopped-agent.test"
	r = newAgentBoundRig(t)
	owner, err := r.eng.authr.Authenticate(t.Context(), r.owner)
	if err != nil {
		t.Fatal(err)
	}
	sponsor, err := r.eng.authr.CreateUser(t.Context(), owner, auth.NewUser{
		Email: email, Password: consentMemberPassword, Tenant: r.tenant, Role: auth.RoleAdmin,
	})
	if err != nil {
		t.Fatal(err)
	}
	write = registerReportsAgent(t, r.eng, r.tenant, sponsor.ID)
	login, _, err := r.eng.authr.Login(t.Context(), email, consentMemberPassword, "10.0.0.9")
	if err != nil {
		t.Fatal(err)
	}
	return r, write, reportsAgentToken(t, r.eng.authr, login)
}

// agentStopsAndComesBack does stop and then undo to reportsAgent while it has two sessions
// running, one of which does nothing. In between its token, those sessions and its tools are
// refused, for why. Afterwards the token works, the sessions are resumed and new ones start.
func (r *agentBoundRig) agentStopsAndComesBack(token, why string, stop, undo func()) {
	r.t.Helper()
	reads := func(when string, want int) {
		r.t.Helper()
		if code, _, raw := r.console(token, r.tenantID, http.MethodGet, "/v1/agents", nil); code != want {
			r.t.Errorf("the agent's token reads %s = %d %s, want %d", when, code, raw, want)
		}
	}
	idle, busy := r.startAs(token), r.startAs(token)
	bearer := r.bearer(busy)
	if p, _, err := r.eng.sessionHooks.Resolve(r.t.Context(), bearer); err != nil || p.AgentIdentity != reportsAgent {
		r.t.Fatalf("the session acts as %q, %v", p.AgentIdentity, err)
	}
	reads("before", http.StatusOK)
	r.toolReads("the agent's session", bearer, busy, "")
	r.toolReads("the agent's token", token, "", "")

	stop()
	reads("while it is stopped", http.StatusUnauthorized)
	if code, _, raw := r.runAs(token); code != http.StatusUnauthorized {
		r.t.Errorf("the stopped agent starts a session = %d %s, want it refused", code, raw)
	}
	r.toolReads("the stopped agent's token", token, "", "the agent "+why)
	r.toolReads("the stopped agent's session", bearer, busy, "the agent "+why)
	for _, run := range []string{idle, busy} {
		if reason, want := r.stoppedFor(run), "Access ended for agent "+reportsAgent+", which "+why; reason != want {
			r.t.Errorf("the session stopped with %q, want %q", reason, want)
		}
	}
	r.toolReads("the ended session", bearer, busy, "the agent "+why)

	undo()
	reads("afterwards", http.StatusOK)
	r.toolReads("the agent's token again", token, "", "")
	if _, _, err := r.eng.sessionHooks.Resolve(r.t.Context(), bearer); err == nil {
		r.t.Error("the credential of the session that ended works again")
	}
	if code, _, raw := r.console(token, r.tenantID, http.MethodPost, "/v1/m/sessions/runs/"+busy+"/resume", nil); code != http.StatusOK {
		r.t.Fatalf("the agent resumes its session = %d %s", code, raw)
	}
	r.toolReads("the resumed session", r.bearer(busy), busy, "")
	r.startAs(token)
}

// runAs asks for a session as the holder of token.
func (r *agentBoundRig) runAs(token string) (code int, ref, raw string) {
	r.t.Helper()
	code, body, raw := r.console(token, r.tenantID, http.MethodPost, "/v1/m/sessions/runs", map[string]any{
		"transport": "stream-json", "permission_mode": "plan", "isolation": "native", "provider_profile_ref": r.profile,
	})
	ref, _ = body["run_ref"].(string)
	return code, ref, raw
}

// startAs is runAs for a session that has to start; it ends with the test.
func (r *agentBoundRig) startAs(token string) (ref string) {
	r.t.Helper()
	code, ref, raw := r.runAs(token)
	if code != http.StatusCreated {
		r.t.Fatalf("the agent starts a session = %d %s", code, raw)
	}
	r.t.Cleanup(func() { r.console(token, r.tenantID, http.MethodPost, "/v1/m/sessions/runs/"+ref+"/stop", nil) })
	return ref
}

// toolReads sends the hook call of a tool that is about to read a file, with bearer, from session
// run or from no session, to the endpoint the server boots without a hook policy of its own. The
// call has to be allowed, or denied with the reason refused.
func (r *agentBoundRig) toolReads(who, bearer, run, refused string) {
	r.t.Helper()
	hooks, err := buildClaudeHookPEPServer(r.eng, discardLogger())
	if err != nil {
		r.t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(
		`{"hook_event_name":"PreToolUse","session_id":"tool-session","tool_name":"Read","tool_use_id":"tool-read","tool_input":{"file_path":"/tmp/fixture"}}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("X-Olivares-Hook-Tenant", r.tenantID)
	if stamp, ok := r.eng.sessionsMod.RunStamp(r.tenant, run); ok {
		req.Header.Set(egress.OriginHeader, stamp) // as the session's own proxy does
	}
	rec := httptest.NewRecorder()
	hooks.Handler.ServeHTTP(rec, req)
	var answer struct {
		Output map[string]any `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		r.t.Fatalf("%s: the hook answers %d %q", who, rec.Code, rec.Body)
	}
	decision, reason, want := decisionOf(answer.Output), reasonOf(answer.Output), claude.DecisionAllow
	if refused != "" {
		want = claude.DecisionDeny
	}
	if decision != want || !strings.Contains(reason, refused) {
		r.t.Errorf("%s: a tool-call is answered %q (%s), want %q %s", who, decision, reason, want, refused)
	}
}

// stoppedFor waits for session run to stop and is the reason it stopped with.
func (r *agentBoundRig) stoppedFor(run string) string {
	r.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		state, reason := r.storedRun(run)
		if state == "stopped" {
			return reason
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("the stopped agent's session is still %s", state)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// storedRun reads a session's state and reason from its row: the agent that owned it can no
// longer ask, and another person's session is not an administrator's to read in Community.
func (r *agentBoundRig) storedRun(ref string) (state, reason string) {
	r.t.Helper()
	ctx := context.Background()
	if err := r.eng.store.View(ctx, r.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext("sessions.run")
		if err != nil {
			return err
		}
		rows, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{{Column: "run_ref", Op: model.OpEq, Value: ref}}, Limit: 1})
		if err != nil {
			return err
		}
		if len(rows) != 1 {
			return store.ErrNotFound
		}
		state, reason = rows[0].String("state"), rows[0].String("reason")
		return nil
	}); err != nil {
		r.t.Fatalf("read session %s: %v", ref, err)
	}
	return state, reason
}
