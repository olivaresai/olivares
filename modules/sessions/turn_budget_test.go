// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const usedUp = "the spend limit for this period is used up"

// exhaustibleBudget is a budget the test uses up and raises again.
type exhaustibleBudget struct {
	usedUp atomic.Bool
	asked  atomic.Int32
	last   atomic.Pointer[TurnIntent]
}

func (b *exhaustibleBudget) turn(_ context.Context, _ model.TenantID, turn TurnIntent) (LaunchDecision, error) {
	b.asked.Add(1)
	b.last.Store(&turn)
	if b.usedUp.Load() {
		return LaunchDecision{Reason: usedUp, DeniedStatus: http.StatusPaymentRequired}, nil
	}
	return LaunchDecision{Allowed: true}, nil
}

// A session already open takes no new turn once its limit is used up: a text, a raw line, a
// message with an image and a queued one are each refused with 402 and the reason, nothing
// reaches the tool, and the same session goes on when the limit is raised. Before it, only the
// launch asked: an open session spent past every limit.
func TestAnOpenSessionTakesNoTurnPastItsBudget(t *testing.T) {
	h, fr, admin, tenant := attachHTTPHarness(t, WithAttachmentRoot(t.TempDir()))
	budget := &exhaustibleBudget{}
	h.m.rt.TurnBudget = budget.turn
	fr.initSID = "budget-session"
	ref := launchHTTPRun(t, h, admin, tenant, map[string]any{"transport": "stream-json", "name": "budget"})
	q := queueRun{h: h, fr: fr, admin: admin, tenant: tenant, ref: ref, proc: fr.lastProc()}
	input := func(body map[string]any) resp {
		return h.doJSON("POST", q.path("/input"), admin, body, tenantHdr(tenant))
	}
	if r := input(map[string]any{"text": "first"}); r.code != http.StatusAccepted {
		t.Fatalf("message within the budget = %d %s", r.code, r.raw)
	}
	waitFor(t, "the first message reached the child", func() bool { return q.proc.sentCount() == 1 })
	if n := budget.asked.Load(); n != 1 {
		t.Fatalf("one message asked the budgets %d times; want once", n)
	}
	rec, err := h.m.loadRun(context.Background(), tenant, ref)
	if err != nil {
		t.Fatal(err)
	}
	if got := budget.last.Load(); got.RunRef != ref || got.Launcher.IsZero() || got.Launcher.String() != rec.String(colRunLauncherUserID) {
		t.Fatalf("the budgets were asked for %+v; want the session and the person it is of", got)
	} else if got.SessionRef == "" || got.SessionRef != rec.String(colRunClaimSID) || got.ProviderRef != providerDriverClaude {
		t.Fatalf("the budgets were asked for session %q of provider %q; want them as the ledger records them, %q of %q",
			got.SessionRef, got.ProviderRef, rec.String(colRunClaimSID), providerDriverClaude)
	}

	upload := h.doJSON("POST", q.path("/attachments"), admin, map[string]any{"media_type": "image/png", "data": tinyPNG}, tenantHdr(tenant))
	image, _ := upload.body["id"].(string)
	if upload.code != http.StatusCreated {
		t.Fatalf("upload = %d %s", upload.code, upload.raw)
	}
	budget.usedUp.Store(true)
	for name, body := range map[string]map[string]any{
		"text":              {"text": "second"},
		"raw line":          {"line": `{"type":"user","message":{"role":"user","content":"second"}}`},
		"image":             {"text": "look", "attachments": []string{image}},
		"tool result forge": {"line": `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"go on"}]}}`},
	} {
		if r := input(body); r.code != http.StatusPaymentRequired || !strings.Contains(r.raw, usedUp) {
			t.Errorf("%s past the budget = %d %s; want 402 with the reason", name, r.code, r.raw)
		}
	}

	// A queued message waits in its place, and the queue says why.
	q.add(t, "queued")
	q.endTurn(turnResultFrame)
	waitFor(t, "the queue says the limit is used up", func() bool {
		texts, _, body := q.list(t, admin)
		why, _ := body["error"].(string)
		return equalTexts(texts, []string{"queued"}) && strings.Contains(why, usedUp)
	})
	if n := q.proc.sentCount(); n != 1 {
		t.Fatalf("the child was given %d messages; want the first alone", n)
	}

	budget.usedUp.Store(false)
	if r := input(map[string]any{"text": "after the raise"}); r.code != http.StatusAccepted {
		t.Fatalf("message once the limit is raised = %d %s", r.code, r.raw)
	}
	waitFor(t, "the message after the raise reached the child", func() bool { return q.proc.sentCount() >= 2 })
	if got := q.sentTexts(t); got[1] != "after the raise" {
		t.Fatalf("the child was given %v", got)
	}
}

// A non-resumable (cleaned) session keeps its own 409 answer before its budget, while a
// resumable stopped session attempting wake-on-message checks its turn budget first and
// refuses with 402 without spawning a child process.
func TestAStoppedSessionAnswersItsStateBeforeItsBudget(t *testing.T) {
	q := newQueueRun(t)
	budget := &exhaustibleBudget{}
	budget.usedUp.Store(true)
	q.h.m.rt.TurnBudget = budget.turn
	if r := q.h.doJSON("POST", q.path("/stop"), q.admin, nil, tenantHdr(q.tenant)); r.code != http.StatusOK {
		t.Fatalf("stop = %d %s", r.code, r.raw)
	}
	procsBefore := len(q.fr.procs)
	if r := q.h.doJSON("POST", q.path("/input"), q.admin, map[string]any{"text": "again"}, tenantHdr(q.tenant)); r.code != http.StatusPaymentRequired {
		t.Fatalf("message to a stopped session with exhausted budget = %d %s; want 402", r.code, r.raw)
	}
	if len(q.fr.procs) != procsBefore {
		t.Fatalf("wake-on-message spawned a child process despite exhausted budget (%d -> %d)", procsBefore, len(q.fr.procs))
	}
	if r := q.h.doJSON("POST", q.path("/cleanup"), q.admin, nil, tenantHdr(q.tenant)); r.code != http.StatusOK {
		t.Fatalf("cleanup = %d %s", r.code, r.raw)
	}
	if r := q.h.doJSON("POST", q.path("/input"), q.admin, map[string]any{"text": "again"}, tenantHdr(q.tenant)); r.code != http.StatusConflict {
		t.Fatalf("message to a cleaned session = %d %s; want 409", r.code, r.raw)
	}
}

// The checked input port holds the same budget, before anything reaches the tool.
func TestCheckedRuntimeInputTakesNoTurnPastTheBudget(t *testing.T) {
	f, proc, request := runtimeInputRawFixture(t)
	budget := &exhaustibleBudget{}
	budget.usedUp.Store(true)
	f.m.rt.TurnBudget = budget.turn
	result, err := checkedRuntimeInputForTest(f.m, request, runtimeInputChecksAllowForTest())
	var refusal *runErr
	if !errors.Is(err, ErrRuntimeInputRefused) || !errors.As(err, &refusal) || refusal.status != http.StatusPaymentRequired || result.Attempted || proc.sentCount() != 0 {
		t.Fatalf("checked input past the budget = %#v, %v, %d sent; want refused with 402 and nothing sent", result, err, proc.sentCount())
	}
}

// So does the circuit breaker, before the money is asked for: this port writes to the process
// itself, and the console words the refusal by its status.
func TestCheckedRuntimeInputTakesNoTurnOfASuspendedSession(t *testing.T) {
	f, proc, request := runtimeInputRawFixture(t)
	budget := &exhaustibleBudget{}
	f.m.rt.TurnBudget = budget.turn
	f.m.rt.Suspended = func(context.Context, model.TenantID, string, string) string { return "suspended" }
	result, err := checkedRuntimeInputForTest(f.m, request, runtimeInputChecksAllowForTest())
	var refusal *runErr
	if !errors.Is(err, ErrRuntimeInputRefused) || !errors.As(err, &refusal) || refusal.status != http.StatusForbidden || result.Attempted || proc.sentCount() != 0 || budget.asked.Load() != 0 {
		t.Fatalf("checked input to a suspended session = %#v, %v, %d sent, budgets asked %d times; want refused with 403 and nothing sent or asked", result, err, proc.sentCount(), budget.asked.Load())
	}
}

// A budget that cannot be asked refuses the turn: it is never read as room to spend.
func TestATurnWhoseBudgetCannotBeAskedIsRefused(t *testing.T) {
	q := newQueueRun(t)
	q.h.m.rt.TurnBudget = func(context.Context, model.TenantID, TurnIntent) (LaunchDecision, error) {
		return LaunchDecision{Allowed: true}, store.ErrStoreUnavailable
	}
	if r := q.h.doJSON("POST", q.path("/input"), q.admin, map[string]any{"text": "again"}, tenantHdr(q.tenant)); r.code < 500 {
		t.Fatalf("message with no answer from the budgets = %d %s; want a 5xx refusal", r.code, r.raw)
	}
	if n := q.proc.sentCount(); n != 1 {
		t.Fatalf("the child was given %d messages; want the first alone", n)
	}
}

// A turn is asked for by the model the session's tool reports using, which its spend is recorded
// under, and before the first report by the exact id the launch handed the tool, also when the
// launch named none: a budget on that model holds the next message.
func TestATurnAsksForTheModelTheLedgerRecords(t *testing.T) {
	q := newQueueRun(t)
	budget := &exhaustibleBudget{}
	q.h.m.rt.TurnBudget = budget.turn
	q.say(t, "before the tool names a model")
	if got := budget.last.Load().Model; got != "claude-opus-5-5" {
		t.Fatalf("the budgets were asked for the model %q; want the one the launch handed the tool", got)
	}
	q.endTurn(`{"type":"result","subtype":"success","is_error":false,"result":"done","modelUsage":{"claude-sonnet-5-5":{"inputTokens":10,"outputTokens":3,"costUSD":0.25}}}`)
	waitFor(t, "the run keeps the model its tool used", func() bool {
		rec, err := q.h.m.loadRun(context.Background(), q.tenant, q.ref)
		return err == nil && rec.String(colRunUsageModelRef) != ""
	})
	q.say(t, "after it")
	if got := budget.last.Load().Model; got != "claude-sonnet-5-5" {
		t.Errorf("the budgets were asked for the model %q; want the one the ledger records", got)
	}
}

// The spend of a session started with an API token is recorded under the token, so its turns ask
// the budgets for the token beside the person it belongs to, also when that person sends them
// signed in. A session started signed in names no token.
func TestATurnNamesTheTokenItsSessionWasStartedWith(t *testing.T) {
	f := newSteeringFixture(t)
	budget := &exhaustibleBudget{}
	f.m.rt.TurnBudget = budget.turn
	issued := f.h.doJSON("POST", "/v1/tokens", f.admin, map[string]any{"name": "ci", "tenant": f.tenant.String(), "role": auth.RoleEditor}, nil)
	token, _ := issued.body["token"].(string)
	id, _ := issued.body["id"].(string)
	if issued.code != http.StatusCreated || token == "" || id == "" {
		t.Fatalf("token = %d %s", issued.code, issued.raw)
	}
	for credential, want := range map[string]string{f.admin: "", token: "token:" + id} {
		ref := f.launch(credential)
		rec, err := f.m.loadRun(t.Context(), f.tenant, ref)
		if err != nil {
			t.Fatal(err)
		}
		if got := f.do(f.admin, ref, steeringCalls[0]); got.code != http.StatusAccepted {
			t.Fatalf("message = %d %s", got.code, got.raw)
		}
		if got := budget.last.Load(); got.RunRef != ref || got.Token != want || got.Launcher.IsZero() || got.Launcher.String() != rec.String(colRunLauncherUserID) {
			t.Errorf("the budgets were asked for %+v; want the session %s, the token %q and the person both are of", got, ref, want)
		}
	}
}

// A launch names the provider its spend is recorded under, so a budget on it is asked.
func TestALaunchNamesTheProviderTheLedgerRecords(t *testing.T) {
	for driver, want := range map[string]string{"": providerDriverClaude, "codex": "codex"} {
		p := CreateRunParams{}
		if driver != "" {
			p.ProviderHome = &ProviderHomeSnapshot{Driver: driver}
		}
		lr := &liveRun{profile: p.ProviderHome}
		got := launchIntentFor(context.Background(), LaunchActionCreate, "run-1", p, nil, Lease{})
		if got.ProviderRef != want || lr.providerRefForCost() != want {
			t.Errorf("driver %q: the launch asks for %q and the ledger records %q; want %q", driver, got.ProviderRef, lr.providerRefForCost(), want)
		}
	}
}
