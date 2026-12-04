// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Ana starts a session, the engine restarts, and she signs in again. Her own
// list (GET /runs, narrowed to the runs she launched) holds the session, nobody else's
// does, and it never reads as working with nothing at work. The engine restarts two ways,
// and both end at the same resume: a clean stop marks its runs with engineStoppedReason,
// and after a crash (kill -9: no Stop, the row still says running and no engine holds its
// process) the next start marks them with engineDiedDetail (stopOrphanedRuns).
var engineRestarts = []engineRestart{
	{"clean stop", engineStoppedReason, false},
	{"kill -9", engineDiedDetail, true},
}

type engineRestart struct {
	name, reason string
	killed       bool
}

// s19Session is Ana's session before the restart.
type s19Session struct {
	ctx     context.Context
	runner  *fakeRunner
	options []Option
	m       *Module
	st      store.Store
	tenant  model.TenantID
	ana     model.ID
	runRef  string
}

// startS19Session launches Ana's session. With a conversation it gets a reply first, so
// the run records the conversation; without one it never gets a reply and records none.
func startS19Session(t *testing.T, conversation string) s19Session {
	t.Helper()
	s := s19Session{ctx: context.Background(), runner: &fakeRunner{initSID: conversation}, ana: model.NewID()}
	s.options = []Option{WithSessionWorkspaceRoot(t.TempDir()), WithRunner(s.runner), WithCredentialSource(staticCred())}
	s.m, s.st, s.tenant, _ = newRuntimeHarness(t, s.options...)
	s.m.QueuedCredentialCapture = sealCredential
	run, err := createRestartableTestRun(t, s.m, s.ctx, s.tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: actorU, ActorKind: actorKindU, queuedCredential: launchCredential(s.ana)})
	if err != nil {
		t.Fatal(err)
	}
	s.runRef = run.RunRef
	if conversation == "" {
		waitFor(t, "the session running", func() bool { d, _ := s.m.getRun(s.ctx, s.tenant, s.runRef); return d.ProcessState == stateRunning })
		if d, _ := s.m.getRun(s.ctx, s.tenant, s.runRef); d.ClaudeSessionID != "" {
			t.Fatalf("fixture captured a conversation id %q; this session must never have got a reply", d.ClaudeSessionID)
		}
		return s
	}
	waitFor(t, "conversation id", func() bool { d, _ := s.m.getRun(s.ctx, s.tenant, s.runRef); return d.ClaudeSessionID == conversation })
	if err := s.m.sendInput(s.ctx, s.tenant, s.runRef, []byte(claudeUserTurn)); err != nil {
		t.Fatal(err)
	}
	s.runner.lastProc().out <- OutputFrame{Stream: streamStdout, Data: []byte(resultFrame)}
	waitFor(t, "the reply", func() bool { d, _ := s.m.getRun(s.ctx, s.tenant, s.runRef); return d.State == stateIdle })
	return s
}

// restart ends the engine the given way and returns the next boot, not yet started. A
// killed engine writes nothing: its handle on the process is gone and the row is left
// running, exactly as the next start finds it after kill -9.
func (s s19Session) restart(t *testing.T, restart engineRestart, opts ...Option) *Module {
	t.Helper()
	if restart.killed {
		s.m.rt.dropLive(s.tenant, s.runRef)
		if d, _ := s.m.getRun(s.ctx, s.tenant, s.runRef); d.ProcessState != stateRunning {
			t.Fatalf("the killed engine left the row %q, want it still running for the next start to find", d.ProcessState)
		}
	} else if err := s.m.Stop(s.ctx); err != nil {
		t.Fatal(err)
	}
	s.runner.initSID = ""
	return restartModule(t, s.m, s.st, s.tenant, append(slices.Clone(s.options), opts...)...)
}

// listedFor is the run as GET /v1/m/sessions/runs answers it to a member (no
// administration), nil when that member's list does not hold it.
func listedFor(t *testing.T, m *Module, st store.Store, tenant model.TenantID, member model.ID, runRef string) *runDTO {
	t.Helper()
	rec := httptest.NewRecorder()
	m.handleListRuns(rec, httptest.NewRequest(http.MethodGet, "/v1/m/sessions/runs", nil), api.ModuleContext{
		Tenant: tenant, Principal: auth.Principal{Kind: auth.KindUser, UserID: member, CredID: model.NewID()}, Data: api.NewScopedData(st, tenant),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("list of member %s = %d %s", member, rec.Code, rec.Body)
	}
	var list listResponse[runDTO]
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	for i := range list.Items {
		if list.Items[i].RunRef == runRef {
			return &list.Items[i]
		}
	}
	return nil
}

// resumeAs is POST /v1/m/sessions/runs/{ref}/resume as a member (no administration).
func resumeAs(t *testing.T, m *Module, st store.Store, tenant model.TenantID, member model.ID, runRef string) *httptest.ResponseRecorder {
	t.Helper()
	route := chi.NewRouteContext()
	route.URLParams.Add("ref", runRef)
	r := httptest.NewRequest(http.MethodPost, "/v1/m/sessions/runs/"+runRef+"/resume", nil)
	r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, route))
	w := httptest.NewRecorder()
	m.handleResumeRun(w, r, api.ModuleContext{
		Tenant: tenant, Principal: auth.Principal{Kind: auth.KindUser, UserID: member, CredID: model.NewID()}, Data: api.NewScopedData(st, tenant),
	})
	return w
}

// (a) A session that got a reply, resumed by the engine after the restart: the process that
// served the reply is gone, and the resume continued a conversation whose last turn had
// ended. It is live and reads idle, never running (the console's «Working»). Before the fix
// of the resumed-at-rest state it read running until the idle window passed, because only a
// turn the new process itself ended counted.
func TestARunResumedAfterARestartIsListedForItsLauncherAndReadsAtRest(t *testing.T) {
	for _, restart := range engineRestarts {
		t.Run(restart.name, func(t *testing.T) {
			s := startS19Session(t, "s19-conversation")
			before := launchCount(s.runner)
			restarted := s.restart(t, restart)
			if err := restarted.Start(s.ctx); err != nil {
				t.Fatal(err)
			}
			restarted.rt.approvalWG.Wait()
			if launchCount(s.runner) != before+1 {
				t.Fatalf("launches at the restart = %d, want one resume", launchCount(s.runner)-before)
			}
			if id, _ := resumeFlagValue(s.runner.lastSpec()); id != "s19-conversation" {
				t.Fatalf("the engine resumed into conversation %q, want the session's own", id)
			}
			got := listedFor(t, restarted, s.st, s.tenant, s.ana, s.runRef)
			if got == nil {
				t.Fatalf("Ana's list after the restart does not hold her session %s", s.runRef)
			}
			if got.State != stateIdle || got.ProcessState != stateRunning {
				t.Fatalf("her session after the restart reads %q (process %q), want idle on a live process: nothing is working on it", got.State, got.ProcessState)
			}
			if other := listedFor(t, restarted, s.st, s.tenant, model.NewID(), s.runRef); other != nil {
				t.Fatalf("another member's list holds Ana's session %s after the restart", s.runRef)
			}
		})
	}
}

// (b) The same session when the engine cannot resume it (its launcher's credential no
// longer authorizes the resume): Ana's list holds it stopped with the engine's own reason,
// which the console offers to resume, and her POST /runs/{ref}/resume continues the
// conversation.
func TestARunTheEngineCannotResumeAfterARestartReadsStoppedAndResumes(t *testing.T) {
	for _, restart := range engineRestarts {
		t.Run(restart.name, func(t *testing.T) {
			s := startS19Session(t, "s19-unresumed")
			before := launchCount(s.runner)
			// A person's resume carries no launcher principal in this harness; the gate under
			// test is the credential's revalidation, which refuses the engine's resume first.
			allow := launchGateFunc(func(context.Context, model.TenantID, LaunchIntent) (LaunchDecision, error) {
				return LaunchDecision{Allowed: true}, nil
			})
			restarted := s.restart(t, restart, WithLaunchGate(allow))
			restarted.QueuedLaunchAuthorization = func(context.Context, model.TenantID, auth.QueuedCredential, string, model.ID) (auth.Principal, error) {
				return auth.Principal{}, auth.ErrUnauthenticated
			}
			if err := restarted.Start(s.ctx); err != nil {
				t.Fatal(err)
			}
			restarted.rt.approvalWG.Wait()
			if got := launchCount(s.runner) - before; got != 0 {
				t.Fatalf("launches at the restart = %d, want none: the launcher's credential no longer authorizes the resume", got)
			}
			got := listedFor(t, restarted, s.st, s.tenant, s.ana, s.runRef)
			if got == nil {
				t.Fatalf("Ana's list after the restart does not hold her session %s", s.runRef)
			}
			if got.State != stateStopped || got.Reason != restart.reason {
				t.Fatalf("her session the engine could not resume reads %q with reason %q, want stopped with %q", got.State, got.Reason, restart.reason)
			}
			if other := listedFor(t, restarted, s.st, s.tenant, model.NewID(), s.runRef); other != nil {
				t.Fatalf("another member's list holds Ana's session %s after the restart", s.runRef)
			}
			if w := resumeAs(t, restarted, s.st, s.tenant, s.ana, s.runRef); w.Code != http.StatusOK {
				t.Fatalf("Ana's POST /runs/%s/resume of the session the engine left stopped = %d %s, want it resumed", s.runRef, w.Code, w.Body)
			}
			if id, _ := resumeFlagValue(s.runner.lastSpec()); launchCount(s.runner) != before+1 || id != "s19-unresumed" {
				t.Fatalf("Ana's resume: launches %d, conversation %q, want one launch into the session's own", launchCount(s.runner)-before, id)
			}
		})
	}
}

// (c) A session that never got a reply records no conversation. The engine's resume after
// the restart starts it again with no input, so nothing is at work on it either: it reads
// idle, never running for the idle window (five minutes) with nothing at work.
func TestARunThatNeverGotAReplyResumedAfterARestartReadsAtRest(t *testing.T) {
	for _, restart := range engineRestarts {
		t.Run(restart.name, func(t *testing.T) {
			s := startS19Session(t, "")
			before := launchCount(s.runner)
			restarted := s.restart(t, restart)
			if err := restarted.Start(s.ctx); err != nil {
				t.Fatal(err)
			}
			restarted.rt.approvalWG.Wait()
			if launchCount(s.runner) != before+1 {
				t.Fatalf("launches at the restart = %d, want one resume", launchCount(s.runner)-before)
			}
			if id, ok := resumeFlagValue(s.runner.lastSpec()); ok {
				t.Fatalf("a session with no conversation was resumed into %q", id)
			}
			got := listedFor(t, restarted, s.st, s.tenant, s.ana, s.runRef)
			if got == nil {
				t.Fatalf("Ana's list after the restart does not hold her session %s", s.runRef)
			}
			if got.State != stateIdle || got.ProcessState != stateRunning {
				t.Fatalf("her session that never got a reply reads %q (process %q) after the restart, want idle on a live process: nothing is working on it", got.State, got.ProcessState)
			}
			if other := listedFor(t, restarted, s.st, s.tenant, model.NewID(), s.runRef); other != nil {
				t.Fatalf("another member's list holds Ana's session %s after the restart", s.runRef)
			}
		})
	}
}
