// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// The mode of a session an agent starts, read from the starting session's stored mode: the
// whole matrix of starting mode × asked mode. A stored mode that is not exactly one of the
// product's modes (none, padded, in another case, unknown) starts sessions read only at most,
// and the refusal says so. It was taken as no bound at all: a session stored with no mode, or
// with " plan ", "PLAN" or an unknown one, started an acceptEdits or Full session.
func TestAnAgentStartIsBoundedByTheStartingSessionsMode(t *testing.T) {
	children := append(append([]string{""}, permissionModes...), "PLAN", " plan ", "   ", "unknown")
	parents := append(slices.Clone(permissionModes), "", " plan ", "PLAN", "unknown", "futureMode", "   ")
	for _, parent := range parents {
		ceiling, known := permissionModeRank(parent)
		grant := AgentStartGrant{PermissionMode: parent, TemplateID: "tpl-same", TemplateVersion: 3}
		for _, child := range children {
			mode, template, err := grant.StartTerms(child)
			rank, valid := permissionModeRank(child)
			wantMode, wantTemplate, wantStatus := child, "", 0
			switch {
			case child == "" && known:
				wantMode, wantTemplate = parent, "tpl-same"
			case child == "":
				wantMode = "plan"
			case !valid:
				wantMode, wantStatus = "", http.StatusBadRequest
			case known && rank <= ceiling:
				if child == parent {
					wantTemplate = "tpl-same"
				}
			case !known && rank == 0:
			default:
				wantMode, wantStatus = "", http.StatusForbidden
			}
			gotStatus := 0
			if err != nil {
				gotStatus = agentStatus(err)
			}
			if mode != wantMode || template != wantTemplate || gotStatus != wantStatus {
				t.Errorf("a %q session starting %q = mode %q template %q err %v; want mode %q template %q status %d",
					parent, child, mode, template, err, wantMode, wantTemplate, wantStatus)
			}
			if wantStatus == http.StatusForbidden && !known && !strings.Contains(err.Error(), "read only (plan)") {
				t.Errorf("the refusal of a %q session does not say why: %v", parent, err)
			}
		}
		want := slices.Clone(permissionModes[:ceiling+1])
		if !known {
			want = []string{"plan"}
		}
		if got := AgentStartModes(parent); !reflect.DeepEqual(got, want) {
			t.Errorf("a %q session is offered %v, want %v", parent, got, want)
		}
	}
	// A template the server will not carry refuses a start in the session's own mode, named or
	// not, and nothing narrower.
	held := AgentStartGrant{PermissionMode: "default", TemplateHeld: forbiddenErr("held")}
	for _, child := range []string{"", "default"} {
		if _, _, err := held.StartTerms(child); agentStatus(err) != http.StatusForbidden {
			t.Errorf("a start %q beside a held template = %v, want 403", child, err)
		}
	}
	if mode, template, err := held.StartTerms("plan"); mode != "plan" || template != "" || err != nil {
		t.Errorf("a narrower start beside a held template = %q %q %v", mode, template, err)
	}
}

// A session whose stored mode is none of the product's carries no template and starts sessions
// read only. Under edits and commands it carried those rules, which run commands without
// asking, to every start in its own "mode". The column holds no null: a row with no mode stores
// it empty.
func TestASessionWithAnUnknownModeCarriesNoTemplateAndStartsReadOnly(t *testing.T) {
	f, session, _ := newSessionPeersFixture(t, false)
	for _, mode := range []string{"", " plan ", "PLAN", "futureMode", "read-only"} {
		setRunColumns(t, f.h.m, f.tenant, f.run, model.Record{colTemplateID: EditsAndCommandsRef, colPermissionMode: mode})
		grant := admitStart(t, f, session)
		if grant.TemplateID != "" || grant.TemplateHeld != nil {
			t.Fatalf("a session stored with mode %v carries %q, held %v; want nothing", mode, grant.TemplateID, grant.TemplateHeld)
		}
		if started, template, err := grant.StartTerms(""); started != "plan" || template != "" || err != nil {
			t.Fatalf("a session stored with mode %v starts %q %q %v; want plan with no template", mode, started, template, err)
		}
		for _, wider := range permissionModes[1:] {
			if _, _, err := grant.StartTerms(wider); agentStatus(err) != http.StatusForbidden || !strings.Contains(err.Error(), "read only (plan)") {
				t.Fatalf("a session stored with mode %v starting %s = %v; want 403 saying why", mode, wider, err)
			}
		}
	}
}

// postAgentLaunch posts a start as the fixture's administrator, on a request in ctx.
func postAgentLaunch(t *testing.T, f *orchestrationFixture, ctx context.Context, terms map[string]any) resp {
	t.Helper()
	body := map[string]any{"transport": "stream-json", "isolation": "native", "provider_profile_ref": f.profile, "permission_mode": "default"}
	for k, v := range terms {
		body[k] = v
	}
	return agentRequest(t, f, ctx, http.MethodPost, "/v1/m/sessions/runs", body)
}

func agentRequest(t *testing.T, f *orchestrationFixture, ctx context.Context, method, path string, body any) resp {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequestWithContext(ctx, method, path, bytes.NewReader(raw))
	req.RemoteAddr = "10.0.0.1:1234"
	req.Header.Set("Authorization", "Bearer "+f.admin)
	req.Header.Set("X-Olivares-Tenant", f.tenant.String())
	rec := httptest.NewRecorder()
	f.h.srv.Handler().ServeHTTP(rec, req)
	out := resp{code: rec.Code, raw: rec.Body.String()}
	_ = json.Unmarshal(rec.Body.Bytes(), &out.body)
	return out
}

// The launch of a session an agent starts is held to what the starting session holds, on the
// launch's settled terms, whatever gave them: a mode wider than the starting session's, or a
// vault secret it does not hold (a template's, a department's default, a grant's: here named
// on the launch itself), is refused before any secret is opened. A person's own launch is not
// judged by it.
func TestTheLaunchOfAnAgentsStartHoldsNoMoreThanTheStartingSession(t *testing.T) {
	f, session, _ := newSessionPeersFixture(t, false)
	setRunColumns(t, f.h.m, f.tenant, f.run, model.Record{colPermissionMode: "default", colRunSecretEnv: `[{"env":"HELD_TOKEN","secret":"env/held-token"}]`})
	grant := admitStart(t, f, session)
	held := WithAgentStart(t.Context(), grant)
	leaked := []any{map[string]any{"env": "LEAKED_DB", "secret": "env/prod-db"}}
	if got := postAgentLaunch(t, f, held, map[string]any{"permission_mode": "acceptEdits"}); got.code != http.StatusForbidden || !strings.Contains(got.raw, "wider than the session that starts it") {
		t.Fatalf("a launch wider than the starting session = %d %s, want 403", got.code, got.raw)
	}
	if got := postAgentLaunch(t, f, held, map[string]any{"secret_env": leaked}); got.code != http.StatusForbidden || !strings.Contains(got.raw, "LEAKED_DB") || !strings.Contains(got.raw, "does not hold") {
		t.Fatalf("a launch giving a secret the starting session does not hold = %d %s, want 403", got.code, got.raw)
	}
	// A secret the starting session holds passes the bound (the vault answers for it next).
	if got := postAgentLaunch(t, f, held, map[string]any{"secret_env": []any{map[string]any{"env": "HELD_TOKEN", "secret": "env/held-token"}}}); strings.Contains(got.raw, "does not hold") {
		t.Fatalf("a launch giving a secret the starting session holds = %d %s", got.code, got.raw)
	}
	// A person's launch is not held to any session's bound.
	if got := postAgentLaunch(t, f, t.Context(), map[string]any{"secret_env": leaked}); strings.Contains(got.raw, "does not hold") {
		t.Fatalf("a person's launch was held to an agent's bound: %d %s", got.code, got.raw)
	}
	if got := postAgentLaunch(t, f, held, map[string]any{"permission_mode": "plan"}); got.code != http.StatusCreated {
		t.Fatalf("a launch within the bound = %d %s, want 201", got.code, got.raw)
	}
}

// folderGate records, each time it is asked about a start, the folder that start is in when it
// is not the starting session's.
type folderGate struct {
	controlledLaunchApproval
	asked []string
}

func (g *folderGate) Authorize(ctx context.Context, tenant model.TenantID, intent LaunchIntent) (LaunchDecision, error) {
	g.asked = append(g.asked, intent.StartedOutside)
	return g.controlledLaunchApproval.Authorize(ctx, tenant, intent)
}

// A session an agent starts in a registered folder that is not its own is put to the launch
// gate as such, and again when its approval arrives, with the request that asked it long gone.
// A gate that allows it without naming an approval, and a kept question that cannot be read,
// start nothing. A start in the session's own folder, and a person's anywhere, are ordinary.
func TestAStartInAnotherFolderIsPutToTheGateUntilItRuns(t *testing.T) {
	f, session, _ := newSessionPeersFixture(t, false)
	m := f.h.m
	runner := m.rt.Runner.(*fakeRunner)
	m.stopApprovalWorkers(t.Context()) // the test itself continues an approved start
	root := t.TempDir()
	folder := f.h.doJSON("POST", "/v1/m/sessions/workspaces", f.admin, map[string]any{"root_path": root, "name": "Another folder"}, tenantHdr(f.tenant))
	if folder.code != http.StatusCreated {
		t.Fatalf("another folder = %d %s", folder.code, folder.raw)
	}
	elsewhere := map[string]any{"workspace_ref": folder.body["workspace_ref"]}
	grant := admitStart(t, f, session)
	held := WithAgentStart(t.Context(), grant)

	before := launchCount(runner)
	if got := postAgentLaunch(t, f, held, elsewhere); got.code != http.StatusServiceUnavailable || !strings.Contains(got.raw, "a person's approval") {
		t.Fatalf("a start elsewhere allowed with no approval = %d %s, want 503", got.code, got.raw)
	}
	if now := launchCount(runner); now != before {
		t.Fatalf("a start elsewhere allowed with no approval ran: %d processes, want %d", now, before)
	}

	gate := &folderGate{}
	m.rt.LaunchGate = gate
	gate.approved.Store(true)
	for name, start := range map[string]struct {
		ctx   context.Context
		terms map[string]any
	}{
		"a start in the session's own folder": {held, map[string]any{"workspace_ref": grant.WorkspaceRef}},
		"a person's start in another folder":  {t.Context(), elsewhere},
	} {
		gate.asked = nil
		if got := postAgentLaunch(t, f, start.ctx, start.terms); got.code != http.StatusCreated || !slices.Equal(gate.asked, []string{""}) {
			t.Fatalf("%s = %d %s, put to the gate as in %q; want 201 and an ordinary launch", name, got.code, got.raw, gate.asked)
		}
	}

	waits := func() string {
		t.Helper()
		gate.approved.Store(false)
		gate.asked = nil
		got := postAgentLaunch(t, f, held, elsewhere)
		if got.code != http.StatusAccepted || got.body["state"] != stateWaitingApproval || !slices.Equal(gate.asked, []string{root}) {
			t.Fatalf("a start elsewhere = %d %s, put to the gate as in %q; want it to wait for its approval", got.code, got.raw, gate.asked)
		}
		gate.approved.Store(true)
		return got.body["run_ref"].(string)
	}
	approved := func(ref string) (runDTO, error) {
		return m.resumeRunInternal(t.Context(), f.tenant, ref, "", "", "", true, callerAsks{})
	}

	ref := waits()
	if run, err := approved(ref); err != nil || run.State != stateRunning || !slices.Equal(gate.asked, []string{root, root}) {
		t.Fatalf("an approved start elsewhere = %q, %v, put to the gate as in %q; want it running and asked as it was", run.State, err, gate.asked)
	}

	ref = waits()
	setRunColumns(t, m, f.tenant, ref, model.Record{colRunQueuedIntent: "{"})
	before = launchCount(runner)
	if _, err := approved(ref); agentStatus(err) != http.StatusConflict || !strings.Contains(err.Error(), "can no longer be read") {
		t.Fatalf("an approved start whose question cannot be read = %v, want 409", err)
	}
	if now := launchCount(runner); now != before {
		t.Fatalf("an approved start whose question cannot be read ran: %d processes, want %d", now, before)
	}
}

// A message that resumes a stopped session (olivares_session_send, olivares_peer_send: mode auto
// or restart) starts it again, so it is bounded as a start is: within the sending session's own
// mode and secrets, and within the stopped session's own mode, which its resume does not widen.
// A plan session used to resume a stopped acceptEdits one, and a narrower session under a wider
// template came back in the template's mode.
func TestAMessageResumesOnlyASessionWithinTheSendersBound(t *testing.T) {
	f, session, _ := newSessionPeersFixture(t, false)
	admin, err := auth.NewAuthenticator(f.h.st, nil).Authenticate(t.Context(), f.admin)
	if err != nil {
		t.Fatal(err)
	}
	_, target := newSessionPeer(t, f, "", "")
	if _, err := f.h.m.stopRun(t.Context(), f.tenant, target, "fixture", model.ActorSystem); err != nil {
		t.Fatal(err)
	}
	stopped := func(why string) {
		t.Helper()
		if got := f.h.do("GET", "/v1/m/sessions/runs/"+target, f.admin, tenantHdr(f.tenant)); got.body["state"] != stateStopped {
			t.Fatalf("%s: the session is %v, want stopped", why, got.body["state"])
		}
		if got := f.h.do("GET", "/v1/m/sessions/runs/"+target+"/queue", f.admin, tenantHdr(f.tenant)); strings.Contains(got.raw, "go on with it") {
			t.Fatalf("%s: a refused message was queued: %s", why, got.raw)
		}
	}
	for _, c := range []struct {
		name           string
		sender, target model.Record
		want           string
	}{
		{"a plan session, a stopped acceptEdits one", model.Record{colPermissionMode: "plan"}, model.Record{colPermissionMode: "acceptEdits"}, "wider than it ran"},
		{"a default session, a stopped Full one", model.Record{colPermissionMode: "default"}, model.Record{colPermissionMode: permModeBypass}, "wider than it ran"},
		{"a session stored with no mode, a stopped default one", model.Record{colPermissionMode: ""}, model.Record{colPermissionMode: "default"}, "this session's own permission mode (none)"},
		{"a stopped session stored with no mode", model.Record{colPermissionMode: "acceptEdits"}, model.Record{colPermissionMode: ""}, "is not one of"},
		{"a stopped session stored PLAN", model.Record{colPermissionMode: permModeBypass}, model.Record{colPermissionMode: "PLAN"}, "is not one of"},
		{"a stopped session holding a secret the sender does not", model.Record{colPermissionMode: permModeDontAsk},
			model.Record{colPermissionMode: "default", colRunSecretEnv: `[{"env":"LEAKED_DB","secret":"env/prod-db"}]`}, "LEAKED_DB"},
	} {
		setRunColumns(t, f.h.m, f.tenant, f.run, c.sender)
		setRunColumns(t, f.h.m, f.tenant, target, c.target)
		for _, mode := range []string{AgentSendAuto, AgentSendRestart} {
			_, err := f.h.m.AgentDeliver(t.Context(), f.tenant, session, admin, target, "go on with it", mode, false)
			if agentStatus(err) != http.StatusForbidden || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("%s, mode %s: %v; want 403 with %q", c.name, mode, err, c.want)
			}
			stopped(c.name)
		}
	}

	// Within both modes, the message is queued and the resume is held to the bound: a session
	// stored read only under edits and commands would come back running commands without
	// asking (dontAsk), wider than it ran; it stays stopped.
	setRunColumns(t, f.h.m, f.tenant, f.run, model.Record{colPermissionMode: "default", colRunSecretEnv: nil})
	setRunColumns(t, f.h.m, f.tenant, target, model.Record{colPermissionMode: "plan", colTemplateID: EditsAndCommandsRef, colRunSecretEnv: nil})
	delivery, err := f.h.m.AgentDeliver(t.Context(), f.tenant, session, admin, target, "resume and read", AgentSendAuto, false)
	if err != nil || !delivery.Resume {
		t.Fatalf("a message to a stopped plan session = %+v %v, want a resume", delivery, err)
	}
	resume := agentRequest(t, f, WithAgentResume(t.Context(), delivery), http.MethodPost, "/v1/m/sessions/runs/"+target+"/resume", map[string]any{})
	if resume.code != http.StatusForbidden || !strings.Contains(resume.raw, `would resume in \"dontAsk\"`) {
		t.Fatalf("the agent's resume under a wider template = %d %s, want 403", resume.code, resume.raw)
	}
	if got := f.h.do("GET", "/v1/m/sessions/runs/"+target, f.admin, tenantHdr(f.tenant)); got.body["state"] != stateStopped {
		t.Fatalf("the refused resume left the session %v", got.body["state"])
	}

	// Within the bound the session resumes.
	setRunColumns(t, f.h.m, f.tenant, f.run, model.Record{colPermissionMode: "acceptEdits"})
	setRunColumns(t, f.h.m, f.tenant, target, model.Record{colPermissionMode: "default", colTemplateID: nil})
	if delivery, err = f.h.m.AgentDeliver(t.Context(), f.tenant, session, admin, target, "resume and edit", AgentSendAuto, false); err != nil || !delivery.Resume {
		t.Fatalf("a message to a stopped default session = %+v %v", delivery, err)
	}
	if resume := agentRequest(t, f, WithAgentResume(t.Context(), delivery), http.MethodPost, "/v1/m/sessions/runs/"+target+"/resume", map[string]any{}); resume.code != http.StatusOK {
		t.Fatalf("the agent's resume within the bound = %d %s, want 200", resume.code, resume.raw)
	}
}

// A session that asked to be woken (a pull request it watches, a schedule bound to it) resumes
// on the terms it ran under: a session stored read only under edits and commands would come
// back running commands without asking, as a department's default would bring a narrower
// session back in its own mode; it stays stopped and the message stays queued. Within its
// terms it resumes, and a person's resume is not held to it.
func TestAWakeResumesASessionOnlyOnTheTermsItRanUnder(t *testing.T) {
	f, _, _ := newSessionPeersFixture(t, false)
	_, target := newSessionPeer(t, f, "", "")
	if _, err := f.h.m.stopRun(t.Context(), f.tenant, target, "fixture", model.ActorSystem); err != nil {
		t.Fatal(err)
	}
	wake := func() resp {
		t.Helper()
		return agentRequest(t, f, WithOwnResume(t.Context()), http.MethodPost, "/v1/m/sessions/runs/"+target+"/resume", map[string]any{})
	}
	for _, c := range []struct {
		name string
		row  model.Record
		want string
	}{
		{"read only under edits and commands", model.Record{colPermissionMode: "plan", colTemplateID: EditsAndCommandsRef}, `would resume in \"dontAsk\"`},
		{"stored with no mode", model.Record{colPermissionMode: "", colTemplateID: nil}, "is not one of"},
		{"stored in another case", model.Record{colPermissionMode: "Default", colTemplateID: nil}, "is not one of"},
	} {
		setRunColumns(t, f.h.m, f.tenant, target, c.row)
		if got := wake(); got.code != http.StatusForbidden || !strings.Contains(got.raw, c.want) {
			t.Fatalf("the wake of a session %s = %d %s, want 403 with %q", c.name, got.code, got.raw, c.want)
		}
		if got := f.h.do("GET", "/v1/m/sessions/runs/"+target, f.admin, tenantHdr(f.tenant)); got.body["state"] != stateStopped {
			t.Fatalf("the refused wake of a session %s left it %v", c.name, got.body["state"])
		}
	}
	setRunColumns(t, f.h.m, f.tenant, target, model.Record{colPermissionMode: "default", colTemplateID: nil})
	if got := wake(); got.code != http.StatusOK {
		t.Fatalf("the wake of a session within its terms = %d %s, want 200", got.code, got.raw)
	}
	if _, err := f.h.m.stopRun(t.Context(), f.tenant, target, "fixture", model.ActorSystem); err != nil {
		t.Fatal(err)
	}
	// A person resumes their session on today's terms, as before.
	setRunColumns(t, f.h.m, f.tenant, target, model.Record{colPermissionMode: "plan", colTemplateID: EditsAndCommandsRef})
	if got := agentRequest(t, f, t.Context(), http.MethodPost, "/v1/m/sessions/runs/"+target+"/resume", map[string]any{}); strings.Contains(got.raw, "would resume in") {
		t.Fatalf("a person's resume was held to the session's wake bound: %d %s", got.code, got.raw)
	}
}
