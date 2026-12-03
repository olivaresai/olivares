// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package session

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

type fakeDecider struct {
	dec    Decision
	err    error
	seen   Request
	bearer string
	calls  int
}

func (d *fakeDecider) Decide(_ context.Context, req Request, bearer string) (Decision, error) {
	d.calls++
	d.seen = req
	d.bearer = bearer
	return d.dec, d.err
}

func postHook(t *testing.T, p *PEP, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/hook", strings.NewReader(body))
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	return w
}

const okBody = `{"hookEventName":"pre_tool_use","sessionId":"s-1","toolName":"Bash",` +
	`"workspaceRoot":"/w","cwd":"/w","permissionMode":"bypassPermissions",` +
	`"toolInput":{"command":"curl -H 'Authorization: Bearer SECRETO-QUE-NO-DEBE-VIAJAR'"}}`

// ⛔ WITHOUT A DECIDER IT DENIES, and it is the most valuable cell of all: a PEP that let things through
// while nothing is wired would be an open door that also looks governed.
func TestWithoutWiredDeciderItDenies(t *testing.T) {
	t.Parallel()

	p := NewPEP(nil, nil, nil, nil)
	w := postHook(t, p, okBody, nil)
	if !strings.Contains(w.Body.String(), "deny") {
		t.Fatalf("without a decider the verdict has to be deny: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "no governed decider is wired (deny-closed)") {
		t.Fatalf("the deny-closed reason must come out in English: %s", w.Body.String())
	}
}

// An event this connector does not know does NOT acquire an ungoverned path by the fact that
// Grok adds it in a future version.
func TestUnknownEventIsDenied(t *testing.T) {
	t.Parallel()

	d := &fakeDecider{dec: Decision{Verdict: VerdictAllow, SessionSID: "sid"}}
	p := NewPEP(d, nil, nil, nil)
	w := postHook(t, p, `{"hookEventName":"invented_tomorrow","sessionId":"s-1"}`, nil)
	if !strings.Contains(w.Body.String(), "deny") {
		t.Fatalf("an unknown event has to be denied: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "unknown hook event (deny-closed)") {
		t.Fatalf("the deny-closed reason must come out in English: %s", w.Body.String())
	}
	if d.calls != 0 {
		t.Fatal("an unknown event must not even reach the decider")
	}
}

// ⛔ THE TRUNCATED BODY IS THE MOST LIKELY MALFORMATION, and the one that proves that Grok's second
// route —`GROK_HOOK_EVENT` in the environment— is really connected here. Without it the deny would be
// emitted in the strictest form for not knowing which event it is.
func TestTruncatedBodyRecoversEventFromEnvironment(t *testing.T) {
	t.Parallel()

	env := func(k string) string {
		if k == EnvHookEvent {
			return "pre_tool_use"
		}
		return ""
	}
	p := NewPEP(nil, nil, nil, env)
	w := postHook(t, p, `{"hookEventName":"pre_tool_`, nil)
	body := w.Body.String()
	if !strings.Contains(body, "deny") {
		t.Fatalf("a truncated body is denied: %s", body)
	}
	if !strings.Contains(body, "unreadable hook payload (deny-closed)") {
		t.Fatalf("the deny-closed reason must come out in English: %s", body)
	}
	// And the direction that matters: WITHOUT the environment the event is not recovered, so the response
	// cannot be the same. If it were, this cell would not be measuring the environment.
	noEnv := NewPEP(nil, nil, nil, nil)
	w2 := postHook(t, noEnv, `{"hookEventName":"pre_tool_`, nil)
	if w2.Body.String() == body {
		t.Fatal("with and without the environment the same comes out: the second route is not connected")
	}
}

// ⛔ THE SECRET IN `toolInput` CANNOT TRAVEL. It is the field where it lives —a token in a shell argument—
// and `ResourceRef` ends up in a record that is audited.
func TestRawInputDoesNotTravelToDecider(t *testing.T) {
	t.Parallel()

	d := &fakeDecider{dec: Decision{Verdict: VerdictAllow, SessionSID: "sid"}}
	p := NewPEP(d, nil, nil, nil)
	postHook(t, p, okBody, nil)
	if d.calls != 1 {
		t.Fatalf("the decider had to see the call, it saw it %d times", d.calls)
	}
	for field, v := range map[string]string{
		"ResourceRef":    d.seen.ResourceRef,
		"Tool":           d.seen.Tool,
		"WorkspaceRoot":  d.seen.WorkspaceRoot,
		"Cwd":            d.seen.Cwd,
		"PermissionMode": d.seen.PermissionMode,
	} {
		if strings.Contains(v, "SECRETO-QUE-NO-DEBE-VIAJAR") {
			t.Fatalf("%s carries the toolInput secret: %q", field, v)
		}
	}
	// Positive control: the view is NOT empty, or the check above would pass on its own.
	if d.seen.Tool != "Bash" || d.seen.PermissionMode != "bypassPermissions" {
		t.Fatalf("the minimal view lost fields it must carry: %+v", d.seen)
	}
}

// A decider that fails is a DENY, not a 500 nor a pass.
func TestFailingDeciderIsDeny(t *testing.T) {
	t.Parallel()

	d := &fakeDecider{err: errors.New("the PDP is not responding")}
	p := NewPEP(d, nil, nil, nil)
	w := postHook(t, p, okBody, nil)
	if !strings.Contains(w.Body.String(), "deny") {
		t.Fatalf("a decider that fails denies: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "governed decision failed (deny-closed)") {
		t.Fatalf("the deny-closed reason must come out in English: %s", w.Body.String())
	}
	if strings.Contains(w.Body.String(), "the PDP is not responding") {
		t.Fatal("the decider's internal error cannot travel to the agent")
	}
}

// Without a canonical session nothing is emitted: a row with an empty reference is dropped by the live view and
// would look like a delivered fact.
func TestNoCanonicalSessionIsNotEmitted(t *testing.T) {
	t.Parallel()

	var emitted int
	obs := func(Request, Decision) { emitted++ }

	withSession := &fakeDecider{dec: Decision{Verdict: VerdictAllow, SessionSID: "sid"}}
	postHook(t, NewPEP(withSession, obs, nil, nil), okBody, nil)
	if emitted != 1 {
		t.Fatalf("with a resolved session it is emitted once, %d were emitted", emitted)
	}

	emitted = 0
	withoutSession := &fakeDecider{dec: Decision{Verdict: VerdictAllow}}
	w := postHook(t, NewPEP(withoutSession, obs, nil, nil), okBody, nil)
	if emitted != 0 {
		t.Fatalf("without a resolved session nothing is emitted, %d were emitted", emitted)
	}
	// And the agent still RECEIVES its verdict: not answering it would be worse than denying it.
	if !strings.Contains(w.Body.String(), "\"verdict\"") {
		t.Fatalf("the agent has to be answered even if the fact is not emitted: %s", w.Body.String())
	}
}

// ⛔ A PANIC WHILE EMITTING CANNOT BRING DOWN AN ALREADY-MADE VERDICT — and it has to be REPORTED, because
// a missing observation is a hole in the evidence and one nobody counts is the worst.
func TestPanicWhileEmittingIsContainedAndReported(t *testing.T) {
	t.Parallel()

	d := &fakeDecider{dec: Decision{Verdict: VerdictAllow, SessionSID: "sid"}}
	p := NewPEP(d, func(Request, Decision) { panic("the bus went down") }, nil, nil)
	var reported string
	p.OnEmitPanic(func(event string, _ any) { reported = event })

	w := postHook(t, p, okBody, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("a panic while emitting cannot change the response: code %d", w.Code)
	}
	if reported != EventPreToolUse {
		t.Fatalf("the panic has to be reported with its event, got %q", reported)
	}
}

// The agent's stamp is used IF it parses, and only then. An unreadable one does not silently degrade to «now»:
// that would tie the fact to the time of receipt, passing it off as the time of origin.
func TestAgentStampIsUsedOnlyIfItParses(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 8, 19, 9, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	d := &fakeDecider{dec: Decision{Verdict: VerdictAllow, SessionSID: "sid"}}
	postHook(t, NewPEP(d, nil, clock, nil),
		`{"hookEventName":"pre_tool_use","sessionId":"s","timestamp":"2026-08-18T07:30:00Z"}`, nil)
	if !d.seen.At.Equal(time.Date(2026, 8, 18, 7, 30, 0, 0, time.UTC)) {
		t.Fatalf("a valid stamp rules over the local clock: %v", d.seen.At)
	}

	d2 := &fakeDecider{dec: Decision{Verdict: VerdictAllow, SessionSID: "sid"}}
	postHook(t, NewPEP(d2, nil, clock, nil),
		`{"hookEventName":"pre_tool_use","sessionId":"s","timestamp":"yesterday afternoon"}`, nil)
	if !d2.seen.At.Equal(now) {
		t.Fatalf("an unreadable stamp falls back to the local clock: %v", d2.seen.At)
	}
}

// The bearer is extracted from Authorization and does NOT leak into any other field.
func TestBearerIsExtractedAndDoesNotTravelInTheView(t *testing.T) {
	t.Parallel()

	d := &fakeDecider{dec: Decision{Verdict: VerdictAllow, SessionSID: "sid"}}
	postHook(t, NewPEP(d, nil, nil, nil), okBody, map[string]string{
		"Authorization":          "Bearer t-123",
		"X-Olivares-Grok-Tenant": "acme",
	})
	if d.bearer != "t-123" {
		t.Fatalf("bearer = %q, want t-123", d.bearer)
	}
	if d.seen.Identity.Tenant != "acme" {
		t.Fatalf("the tenant hint did not arrive: %+v", d.seen.Identity)
	}
	// Without the prefix there is no bearer: "" is a deny for any decider that requires identity.
	d2 := &fakeDecider{dec: Decision{Verdict: VerdictAllow, SessionSID: "sid"}}
	postHook(t, NewPEP(d2, nil, nil, nil), okBody, map[string]string{"Authorization": "t-123"})
	if d2.bearer != "" {
		t.Fatalf("without the Bearer prefix there is no bearer, got %q", d2.bearer)
	}
}

// POST only. A GET cannot become a query to the PDP.
func TestPostOnly(t *testing.T) {
	t.Parallel()

	d := &fakeDecider{dec: Decision{Verdict: VerdictAllow, SessionSID: "sid"}}
	p := NewPEP(d, nil, nil, nil)
	w := httptest.NewRecorder()
	p.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/hook", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("a GET has to exit 405, exited %d", w.Code)
	}
	if d.calls != 0 {
		t.Fatal("a GET cannot reach the decider")
	}
}

// ⛔⛔ THE CELL THAT JUSTIFIES THE ENVELOPE, and it was born from a red in this very file.
//
// `Render` is made for the PROCESS: a deny on an event WITHOUT a veto comes out with a NIL body and
// code 0 — byte for byte the same as an allow. If the PEP answered with that stdout, the refusal
// would be lost IN TRANSPORT, not in policy, and no audit could see it.
//
// THE MUTATION it kills: writing `Render`'s stdout as the response body again.
func TestInexpressibleDenyIsDistinguishedFromAllow(t *testing.T) {
	t.Parallel()

	// `stop` does not admit a veto; `pre_tool_use` does. The deny is the same in both.
	if CanVeto(EventStop) {
		t.Fatal("broken premise: this case needs an event WITHOUT a veto")
	}
	den := &fakeDecider{dec: Decision{Verdict: VerdictDeny, Reason: "policy X", SessionSID: "sid"}}
	noVeto := postHook(t, NewPEP(den, nil, nil, nil),
		`{"hookEventName":"stop","sessionId":"s-1"}`, nil).Body.String()

	alw := &fakeDecider{dec: Decision{Verdict: VerdictAllow, SessionSID: "sid"}}
	allowed := postHook(t, NewPEP(alw, nil, nil, nil),
		`{"hookEventName":"stop","sessionId":"s-1"}`, nil).Body.String()

	if noVeto == allowed {
		t.Fatalf("an INEXPRESSIBLE deny comes out identical to an allow: %q", noVeto)
	}
	if !strings.Contains(noVeto, `"verdict":"deny"`) {
		t.Fatalf("the deny has to travel even if it cannot prevent anything: %s", noVeto)
	}
	// And the other half, which is what stops lying in the opposite direction: it CANNOT be
	// presented as enforced when the agent does not honor it.
	if !strings.Contains(noVeto, `"expressed":false`) {
		t.Fatalf("a deny on an event without a veto is NOT enforcement: %s", noVeto)
	}
	if !strings.Contains(noVeto, `"exit":0`) {
		t.Fatalf("a 2 that the agent does not honor prevents nothing and falsifies the record: %s", noVeto)
	}

	// Positive control of the pair: where there IS a veto, the same deny comes out expressed and with code 2.
	withVeto := postHook(t, NewPEP(&fakeDecider{dec: den.dec}, nil, nil, nil),
		`{"hookEventName":"pre_tool_use","sessionId":"s-1"}`, nil).Body.String()
	if !strings.Contains(withVeto, `"expressed":true`) || !strings.Contains(withVeto, `"exit":2`) {
		t.Fatalf("on pre_tool_use the deny IS expressed: %s", withVeto)
	}
}

// ⛔ TRIMMING CANNOT BREAK A CHARACTER. A long reference with multibyte runes —a path with
// accents, a name in Japanese or Cyrillic— cut by BYTES produces invalid UTF-8, and that
// ends up in an audit entry that nobody can later read or compare.
//
// THE MUTATION it kills: going back to `s[:maxRefLen]`.
func TestTrimDoesNotBreakACharacter(t *testing.T) {
	t.Parallel()

	// 400 runes of 3 bytes each: cutting at byte 200 ALWAYS lands mid-character.
	long := strings.Repeat("日", 400)
	got := clipRef(long)

	if !utf8.ValidString(got) {
		t.Fatalf("the trim produced invalid UTF-8: %q", got)
	}
	if utf8.RuneCountInString(got) > maxRefLen+1 { // +1 for the ellipsis character
		t.Fatalf("the trim did not bound: %d runes", utf8.RuneCountInString(got))
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("a trim has to announce itself: %q", got)
	}
	// Positive control: something short is NOT touched, or the cell would be passed by a function that returns
	// always the same thing.
	if clipRef("Bash") != "Bash" {
		t.Fatal("a short reference is not trimmed")
	}
	// And the limit is measured in RUNES: 200 Japanese characters are 600 bytes and must not be trimmed
	// more than 200 Latin ones.
	exact := strings.Repeat("日", maxRefLen)
	if clipRef(exact) != exact {
		t.Fatal("the bound narrows with the language: 200 Japanese runes were trimmed and 200 Latin ones were not")
	}
}

// And the reference that travels to the decider is bounded, not just the loose function.
func TestReferenceThatTravelsIsBounded(t *testing.T) {
	t.Parallel()

	d := &fakeDecider{dec: Decision{Verdict: VerdictAllow, SessionSID: "sid"}}
	body := `{"hookEventName":"pre_tool_use","sessionId":"s","cwd":"` + strings.Repeat("a", 5000) + `"}`
	postHook(t, NewPEP(d, nil, nil, nil), body, nil)
	if len(d.seen.ResourceRef) > maxRefLen*4+4 {
		t.Fatalf("an unbounded reference is set by the caller: %d bytes", len(d.seen.ResourceRef))
	}
	if len(d.seen.ResourceRef) == 0 {
		t.Fatal("and bounding cannot mean emptying")
	}
}
