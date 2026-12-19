// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestSessionDelegationCoverageStartModesAndBounds(t *testing.T) {
	t.Parallel()

	modeCases := []struct {
		name string
		mode string
		want []string
	}{
		{name: "plan", mode: "plan", want: []string{"plan"}},
		{name: "default", mode: "default", want: []string{"plan", "default"}},
		{name: "acceptEdits", mode: "acceptEdits", want: []string{"plan", "default", "acceptEdits"}},
		{name: "dontAsk", mode: permModeDontAsk, want: []string{"plan", "default", "acceptEdits", permModeDontAsk}},
		{name: "auto", mode: permModeAuto, want: []string{"plan", "default", "acceptEdits", permModeDontAsk, permModeAuto}},
		{name: "bypassPermissions", mode: permModeBypass, want: []string{"plan", "default", "acceptEdits", permModeDontAsk, permModeAuto, permModeBypass}},
		{name: "empty defaults to read-only", mode: "", want: []string{"plan"}},
		{name: "unknown defaults to read-only", mode: "custom", want: []string{"plan"}},
		{name: "padded defaults to read-only", mode: " default ", want: []string{"plan"}},
		{name: "wrong case defaults to read-only", mode: "PLAN", want: []string{"plan"}},
	}

	for _, tc := range modeCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := AgentStartModes(tc.mode)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("AgentStartModes(%q) = %v, want %v", tc.mode, got, tc.want)
			}
		})
	}

	if got := storedMode(""); got != "none" {
		t.Fatalf("storedMode(\"\") = %q, want \"none\"", got)
	}
	if got := storedMode("   "); got != "none" {
		t.Fatalf("storedMode(\"   \") = %q, want \"none\"", got)
	}
	if got := storedMode("plan"); got != `"plan"` {
		t.Fatalf("storedMode(\"plan\") = %q, want %q", got, `"plan"`)
	}
}

func TestSessionDelegationCoverageStartTerms(t *testing.T) {
	t.Parallel()

	heldErr := &runErr{http.StatusConflict, "template held"}

	cases := []struct {
		name         string
		grant        AgentStartGrant
		asked        string
		wantMode     string
		wantTemplate string
		wantStatus   int
		wantErr      error
	}{
		{
			name:         "unknown stored mode with empty asked falls back to plan without template",
			grant:        AgentStartGrant{PermissionMode: "bogus", TemplateID: "tpl-1", TemplateHeld: heldErr},
			asked:        "",
			wantMode:     "plan",
			wantTemplate: "",
		},
		{
			name:         "known stored mode with empty asked inherits mode and template",
			grant:        AgentStartGrant{PermissionMode: "acceptEdits", TemplateID: "tpl-1"},
			asked:        "",
			wantMode:     "acceptEdits",
			wantTemplate: "tpl-1",
		},
		{
			name:       "same mode propagates TemplateHeld refusal",
			grant:      AgentStartGrant{PermissionMode: "acceptEdits", TemplateID: "tpl-1", TemplateHeld: heldErr},
			asked:      "acceptEdits",
			wantStatus: http.StatusConflict,
			wantErr:    heldErr,
		},
		{
			name:         "narrower mode drops template and ignores TemplateHeld",
			grant:        AgentStartGrant{PermissionMode: permModeDontAsk, TemplateID: "tpl-1", TemplateHeld: heldErr},
			asked:        "default",
			wantMode:     "default",
			wantTemplate: "",
		},
		{
			name:       "wider mode than known ceiling is forbidden",
			grant:      AgentStartGrant{PermissionMode: "default"},
			asked:      "acceptEdits",
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "wider mode than unknown stored mode is forbidden",
			grant:      AgentStartGrant{PermissionMode: ""},
			asked:      "default",
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "invalid asked mode returns bad request",
			grant:      AgentStartGrant{PermissionMode: permModeBypass},
			asked:      "invalid_mode",
			wantStatus: http.StatusBadRequest,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mode, tpl, err := tc.grant.StartTerms(tc.asked)
			if tc.wantStatus != 0 {
				var re *runErr
				if !errors.As(err, &re) || re.status != tc.wantStatus {
					t.Fatalf("StartTerms(%q) err = %v, want *runErr status %d", tc.asked, err, tc.wantStatus)
				}
				if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
					t.Fatalf("StartTerms(%q) err = %v, want %v", tc.asked, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("StartTerms(%q) unexpected err = %v", tc.asked, err)
			}
			if mode != tc.wantMode || tpl != tc.wantTemplate {
				t.Fatalf("StartTerms(%q) = (%q, %q), want (%q, %q)", tc.asked, mode, tpl, tc.wantMode, tc.wantTemplate)
			}
		})
	}
}

func TestSessionDelegationCoverageRefuseModeAndSecrets(t *testing.T) {
	t.Parallel()

	modeCases := []struct {
		name       string
		bound      agentBound
		mode       string
		wantStatus int
		wantSubstr string
	}{
		{
			name:  "start allows empty mode under default ceiling",
			bound: agentBound{mode: "default"},
			mode:  "",
		},
		{
			name:       "start refuses empty mode under plan ceiling",
			bound:      agentBound{mode: "plan"},
			mode:       "",
			wantStatus: http.StatusForbidden,
			wantSubstr: "wider than the session that starts it",
		},
		{
			name:       "start with unknown stored mode refuses default",
			bound:      agentBound{mode: "unexpected"},
			mode:       "default",
			wantStatus: http.StatusForbidden,
			wantSubstr: "read only (plan) at most",
		},
		{
			name:  "start with unknown stored mode allows plan",
			bound: agentBound{mode: "unexpected"},
			mode:  "plan",
		},
		{
			name:       "start refuses unknown settled mode",
			bound:      agentBound{mode: permModeBypass},
			mode:       "weird",
			wantStatus: http.StatusForbidden,
		},
		{
			name:  "resume within both bounds succeeds",
			bound: agentBound{mode: "acceptEdits", resume: true, resumes: "default"},
			mode:  "default",
		},
		{
			name:       "resume wider than resumed session fails",
			bound:      agentBound{mode: "acceptEdits", resume: true, resumes: "plan"},
			mode:       "default",
			wantStatus: http.StatusForbidden,
			wantSubstr: "only within both",
		},
		{
			name:       "resume wider than sender session fails",
			bound:      agentBound{mode: "plan", resume: true, resumes: "acceptEdits"},
			mode:       "default",
			wantStatus: http.StatusForbidden,
			wantSubstr: "only within both",
		},
		{
			name:       "resume of unknown stored mode fails even for plan",
			bound:      agentBound{mode: permModeBypass, resume: true, resumes: "unknown"},
			mode:       "plan",
			wantStatus: http.StatusForbidden,
			wantSubstr: "a session does not resume it",
		},
	}

	for _, tc := range modeCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.bound.refuseMode(tc.mode)
			if tc.wantStatus == 0 {
				if err != nil {
					t.Fatalf("refuseMode(%q) unexpected err = %v", tc.mode, err)
				}
				return
			}
			var re *runErr
			if !errors.As(err, &re) || re.status != tc.wantStatus {
				t.Fatalf("refuseMode(%q) err = %v, want *runErr status %d", tc.mode, err, tc.wantStatus)
			}
			if tc.wantSubstr != "" && !strings.Contains(re.msg, tc.wantSubstr) {
				t.Fatalf("refuseMode(%q) msg = %q, want substring %q", tc.mode, re.msg, tc.wantSubstr)
			}
		})
	}

	bound := agentBound{
		mode: "default",
		secretEnv: []SecretEnvRef{
			{Env: "API_TOKEN", Secret: "env/api-token"},
		},
	}

	secretCases := []struct {
		name       string
		lists      [][]SecretEnvRef
		wantStatus int
	}{
		{name: "no secrets requested"},
		{
			name:  "held secret with whitespace matches",
			lists: [][]SecretEnvRef{{{Env: " API_TOKEN ", Secret: " env/api-token "}}},
		},
		{
			name:  "withheld secret is ignored",
			lists: [][]SecretEnvRef{{{Env: "OTHER_KEY", Secret: "env/other", Withheld: "revoked"}}},
		},
		{
			name:       "unheld env var refused",
			lists:      [][]SecretEnvRef{{{Env: "OTHER_KEY", Secret: "env/api-token"}}},
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "different secret name for same env var refused",
			lists:      [][]SecretEnvRef{{{Env: "API_TOKEN", Secret: "env/different"}}},
			wantStatus: http.StatusForbidden,
		},
		{
			name: "second list unheld secret refused",
			lists: [][]SecretEnvRef{
				{{Env: "API_TOKEN", Secret: "env/api-token"}},
				{{Env: "GRANTED_KEY", Secret: "env/granted"}},
			},
			wantStatus: http.StatusForbidden,
		},
	}

	for _, tc := range secretCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := bound.refuseSecrets(tc.lists...)
			if tc.wantStatus == 0 {
				if err != nil {
					t.Fatalf("refuseSecrets unexpected err = %v", err)
				}
				return
			}
			var re *runErr
			if !errors.As(err, &re) || re.status != tc.wantStatus {
				t.Fatalf("refuseSecrets err = %v, want *runErr status %d", err, tc.wantStatus)
			}
		})
	}
}

func TestSessionDelegationCoverageAdmitsResumeAndAgentBoundOf(t *testing.T) {
	t.Parallel()

	encodedHeld := encodeSecretEnv([]SecretEnvRef{{Env: "API_TOKEN", Secret: "env/api-token"}})
	encodedExtra := encodeSecretEnv([]SecretEnvRef{{Env: "EXTRA_TOKEN", Secret: "env/extra"}})

	senderRec := model.Record{
		colPermissionMode: "acceptEdits",
		colRunSecretEnv:   encodedHeld,
	}
	bound, err := agentBoundOf(senderRec)
	if err != nil {
		t.Fatalf("agentBoundOf(valid) err = %v", err)
	}
	if bound.mode != "acceptEdits" || len(bound.secretEnv) != 1 || bound.secretEnv[0].Env != "API_TOKEN" {
		t.Fatalf("unexpected agentBoundOf result: %+v", bound)
	}

	if _, err := agentBoundOf(model.Record{colPermissionMode: "plan", colRunSecretEnv: "{not-json"}); err == nil {
		t.Fatalf("agentBoundOf(corrupt secret_env) succeeded, want error")
	}

	// Admits target within mode and secrets.
	resumed, err := bound.admitsResumeOf(model.Record{
		colPermissionMode: "default",
		colRunSecretEnv:   encodedHeld,
	})
	if err != nil {
		t.Fatalf("admitsResumeOf(valid) err = %v", err)
	}
	if !resumed.resume || resumed.resumes != "default" {
		t.Fatalf("unexpected resumed bound: %+v", resumed)
	}

	// Rejects wider mode, unknown mode, corrupt secrets, and extra secrets.
	rejectTargets := []struct {
		name   string
		target model.Record
	}{
		{name: "wider mode", target: model.Record{colPermissionMode: permModeBypass}},
		{name: "unknown mode", target: model.Record{colPermissionMode: "bogus"}},
		{name: "corrupt secrets", target: model.Record{colPermissionMode: "plan", colRunSecretEnv: "[bad"}},
		{name: "unheld secret", target: model.Record{colPermissionMode: "plan", colRunSecretEnv: encodedExtra}},
	}
	for _, tc := range rejectTargets {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := bound.admitsResumeOf(tc.target); err == nil {
				t.Fatalf("admitsResumeOf(%s) succeeded, want error", tc.name)
			}
		})
	}
}

func TestSessionDelegationCoverageTemplateCarryAndContextGuards(t *testing.T) {
	t.Parallel()

	// agentTemplateUnreadable wraps store.ErrNotFound as 409 and passes other errors through.
	otherErr := errors.New("io timeout")
	if got := agentTemplateUnreadable(otherErr); !errors.Is(got, otherErr) {
		t.Fatalf("agentTemplateUnreadable(other) = %v, want %v", got, otherErr)
	}
	var conflict *runErr
	if err := agentTemplateUnreadable(fmt.Errorf("wrapped: %w", store.ErrNotFound)); !errors.As(err, &conflict) || conflict.status != http.StatusConflict {
		t.Fatalf("agentTemplateUnreadable(ErrNotFound) = %v, want 409 *runErr", err)
	}

	// editsAndCommandsCarried and narrowerOrConsole.
	if got := narrowerOrConsole("plan"); got != "start it from the console" {
		t.Fatalf("narrowerOrConsole(plan) = %q", got)
	}
	if got := narrowerOrConsole("default"); got != "name a narrower permission_mode, or start it from the console" {
		t.Fatalf("narrowerOrConsole(default) = %q", got)
	}
	if ref, ver, err := editsAndCommandsCarried(permModeDontAsk); err != nil || ref != EditsAndCommandsRef || ver != 0 {
		t.Fatalf("editsAndCommandsCarried(dontAsk) = (%q, %d, %v), want (%q, 0, nil)", ref, ver, err, EditsAndCommandsRef)
	}
	var forbidden *runErr
	if _, _, err := editsAndCommandsCarried("acceptEdits"); !errors.As(err, &forbidden) || forbidden.status != http.StatusForbidden {
		t.Fatalf("editsAndCommandsCarried(acceptEdits) = %v, want 403 *runErr", err)
	}

	// WithAgentStart & AgentStartTemplateVersion & refuseBeyondAgentStart.
	grant := AgentStartGrant{
		PermissionMode:  "default",
		TemplateID:      "tpl-42",
		TemplateVersion: 7,
		secretEnv:       []SecretEnvRef{{Env: "KEEP", Secret: "env/keep"}},
	}
	startCtx := WithAgentStart(context.Background(), grant)
	if v := AgentStartTemplateVersion(startCtx, " tpl-42 "); v != 7 {
		t.Fatalf("AgentStartTemplateVersion(matching) = %d, want 7", v)
	}
	if v := AgentStartTemplateVersion(startCtx, "other"); v != 0 {
		t.Fatalf("AgentStartTemplateVersion(other) = %d, want 0", v)
	}
	if v := AgentStartTemplateVersion(context.Background(), "tpl-42"); v != 0 {
		t.Fatalf("AgentStartTemplateVersion(plain ctx) = %d, want 0", v)
	}
	if err := refuseBeyondAgentStart(context.Background(), &CreateRunParams{PermissionMode: permModeBypass}); err != nil {
		t.Fatalf("refuseBeyondAgentStart(plain ctx) = %v, want nil", err)
	}
	if err := refuseBeyondAgentStart(startCtx, &CreateRunParams{
		PermissionMode: "plan",
		SecretEnv:      []SecretEnvRef{{Env: "KEEP", Secret: "env/keep"}},
	}); err != nil {
		t.Fatalf("refuseBeyondAgentStart(within grant) = %v, want nil", err)
	}
	if err := refuseBeyondAgentStart(startCtx, &CreateRunParams{PermissionMode: "acceptEdits"}); err == nil {
		t.Fatalf("refuseBeyondAgentStart(wider mode) succeeded, want error")
	}
	if err := refuseBeyondAgentStart(startCtx, &CreateRunParams{
		PermissionMode:   "plan",
		grantedSecretEnv: []SecretEnvRef{{Env: "LEAK", Secret: "env/leak"}},
	}); err == nil {
		t.Fatalf("refuseBeyondAgentStart(unheld granted secret) succeeded, want error")
	}

	// WithAgentResume, WithOwnResume, and refuseBeyondAgentResume.
	rec := model.Record{
		colPermissionMode:  "default",
		colTemplateID:      "tpl-99",
		colTemplateVersion: int64(3),
		colRunSecretEnv:    encodeSecretEnv([]SecretEnvRef{{Env: "KEEP", Secret: "env/keep"}}),
	}
	resumeCtx := WithAgentResume(context.Background(), AgentDelivery{
		bound: agentBound{
			mode:      "acceptEdits",
			secretEnv: []SecretEnvRef{{Env: "KEEP", Secret: "env/keep"}},
		},
	})
	if err := refuseBeyondAgentResume(context.Background(), rec, templateDTO{Version: 999}, &CreateRunParams{PermissionMode: permModeBypass}); err != nil {
		t.Fatalf("refuseBeyondAgentResume(plain ctx) = %v, want nil", err)
	}
	if err := refuseBeyondAgentResume(resumeCtx, rec, templateDTO{Version: 3}, &CreateRunParams{
		PermissionMode: "default",
		SecretEnv:      []SecretEnvRef{{Env: "KEEP", Secret: "env/keep"}},
	}); err != nil {
		t.Fatalf("refuseBeyondAgentResume(exact match) = %v, want nil", err)
	}
	// Edited template version -> 409 Conflict.
	var stale *runErr
	if err := refuseBeyondAgentResume(resumeCtx, rec, templateDTO{Version: 4}, &CreateRunParams{PermissionMode: "default"}); !errors.As(err, &stale) || stale.status != http.StatusConflict {
		t.Fatalf("refuseBeyondAgentResume(edited template) = %v, want 409 *runErr", err)
	}
	// Builtin template skips version pin.
	if err := refuseBeyondAgentResume(resumeCtx, rec, templateDTO{Version: 99, Builtin: true}, &CreateRunParams{PermissionMode: "default"}); err != nil {
		t.Fatalf("refuseBeyondAgentResume(builtin template) = %v, want nil", err)
	}
	// WithOwnResume reads bound from rec itself and refuses widening.
	ownCtx := WithOwnResume(context.Background())
	if err := refuseBeyondAgentResume(ownCtx, rec, templateDTO{Version: 3}, &CreateRunParams{PermissionMode: "default"}); err != nil {
		t.Fatalf("refuseBeyondAgentResume(own within mode) = %v, want nil", err)
	}
	if err := refuseBeyondAgentResume(ownCtx, rec, templateDTO{Version: 3}, &CreateRunParams{PermissionMode: "acceptEdits"}); err == nil {
		t.Fatalf("refuseBeyondAgentResume(own wider mode) succeeded, want error")
	}
}

func TestSessionDelegationCoverageLineageWaitersClipAndNotice(t *testing.T) {
	t.Parallel()

	// lineageOf, agentStartKey, agentActor.
	rec := model.Record{
		model.ColID:            "id-1",
		colDelegationRun:       "run-child",
		colDelegationParent:    "run-parent",
		colDelegationParentSID: "osn_parent",
		colDelegationRoot:      "run-root",
		colDelegationRelation:  AgentRelationChild,
		colDelegationNoticed:   "session.completed:4",
		colDelegationDepth:     int64(2),
	}
	lin := lineageOf(rec)
	if lin.id != "id-1" || lin.run != "run-child" || lin.parent != "run-parent" ||
		lin.parentSID != "osn_parent" || lin.root != "run-root" || lin.relation != AgentRelationChild ||
		lin.noticed != "session.completed:4" || lin.depth != 2 {
		t.Fatalf("unexpected lineageOf: %+v", lin)
	}
	tenant := model.NewTenantID()
	if got := agentStartKey(tenant, "run-1"); !strings.HasPrefix(got, "agent-start|") || !strings.Contains(got, "run-1") {
		t.Fatalf("unexpected agentStartKey: %q", got)
	}
	if got := agentActor(auth.Principal{SessionIdentity: "osn_abc"}); got != "session:osn_abc" {
		t.Fatalf("agentActor = %q, want %q", got, "session:osn_abc")
	}

	// AgentEvent.Terminal across all event kinds.
	terminalCases := []struct {
		event string
		want  bool
	}{
		{event: agentEventTurn, want: false},
		{event: agentEventApproval, want: false},
		{event: agentEventCompleted, want: true},
		{event: agentEventFailed, want: true},
		{event: agentEventCancelled, want: true},
		{event: "", want: false},
	}
	for _, tc := range terminalCases {
		if got := (AgentEvent{Event: tc.event}).Terminal(); got != tc.want {
			t.Fatalf("AgentEvent{Event:%q}.Terminal() = %v, want %v", tc.event, got, tc.want)
		}
	}

	// WatchAgentSession, tellWaiters, agentWaitersOn, and idempotent stop.
	runRef := "run-cov-" + model.NewID().String()
	if agentWaitersOn(tenant, runRef) {
		t.Fatalf("agentWaitersOn before watch = true, want false")
	}
	if tellWaiters(tenant, AgentEvent{ChildRunRef: runRef, Event: agentEventTurn}) {
		t.Fatalf("tellWaiters with no waiters = true, want false")
	}
	ch1, stop1 := WatchAgentSession(tenant, runRef)
	ch2, stop2 := WatchAgentSession(tenant, runRef)
	defer stop1()
	defer stop2()

	if !agentWaitersOn(tenant, runRef) {
		t.Fatalf("agentWaitersOn with active waiters = false, want true")
	}
	ev := AgentEvent{Event: agentEventCompleted, ChildRunRef: runRef, Status: "completed"}
	if !tellWaiters(tenant, ev) {
		t.Fatalf("tellWaiters with active waiters = false, want true")
	}
	if got := <-ch1; got != ev {
		t.Fatalf("waiter 1 got %+v, want %+v", got, ev)
	}
	if got := <-ch2; got != ev {
		t.Fatalf("waiter 2 got %+v, want %+v", got, ev)
	}
	stop1()
	stop1() // idempotent
	if !agentWaitersOn(tenant, runRef) {
		t.Fatalf("agentWaitersOn with one remaining waiter = false, want true")
	}
	stop2()
	if agentWaitersOn(tenant, runRef) {
		t.Fatalf("agentWaitersOn after all stops = true, want false")
	}

	// clipUTF8 preserves valid UTF-8 boundaries.
	clipCases := []struct {
		name string
		in   string
		n    int
		want string
	}{
		{name: "within limit unchanged", in: "hello", n: 5, want: "hello"},
		{name: "ascii truncated with ellipsis", in: "abcdef", n: 3, want: "abc…"},
		{name: "multibyte boundary backs off cleanly", in: "a\u00e9\u00e9", n: 2, want: "a…"},
		{name: "zero limit yields ellipsis", in: "abc", n: 0, want: "…"},
	}
	for _, tc := range clipCases {
		got := clipUTF8(tc.in, tc.n)
		if got != tc.want || !utf8.ValidString(got) {
			t.Fatalf("clipUTF8(%q, %d) = %q (valid=%v), want %q", tc.in, tc.n, got, utf8.ValidString(got), tc.want)
		}
	}

	// agentNoticeText formats every event kind with valid embedded JSON.
	noticeCases := []struct {
		event      string
		wantPhrase string
	}{
		{event: agentEventTurn, wantPhrase: "finished its turn"},
		{event: agentEventApproval, wantPhrase: "waits for a person's approval"},
		{event: agentEventCompleted, wantPhrase: "completed"},
		{event: agentEventFailed, wantPhrase: "failed"},
		{event: agentEventCancelled, wantPhrase: "was canceled"},
	}
	for _, tc := range noticeCases {
		in := AgentEvent{
			Event:       tc.event,
			ChildRunRef: "run-child-1",
			Status:      "running",
			At:          "2026-12-14T19:00:00Z",
		}
		text, err := agentNoticeText(in)
		if err != nil {
			t.Fatalf("agentNoticeText(%q) err = %v", tc.event, err)
		}
		if !strings.Contains(text, tc.wantPhrase) {
			t.Fatalf("agentNoticeText(%q) missing phrase %q: %s", tc.event, tc.wantPhrase, text)
		}
		const openTag = "<olivares_session_event>\n"
		const closeTag = "\n</olivares_session_event>"
		start := strings.Index(text, openTag)
		end := strings.Index(text, closeTag)
		if start < 0 || end <= start {
			t.Fatalf("agentNoticeText(%q) missing XML wrapper: %s", tc.event, text)
		}
		var parsed AgentEvent
		if err := json.Unmarshal([]byte(text[start+len(openTag):end]), &parsed); err != nil {
			t.Fatalf("agentNoticeText(%q) invalid JSON payload: %v", tc.event, err)
		}
		if parsed.Event != tc.event || parsed.ChildRunRef != in.ChildRunRef {
			t.Fatalf("agentNoticeText(%q) round-tripped %+v", tc.event, parsed)
		}
	}
}
