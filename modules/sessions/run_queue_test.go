// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const turnResultFrame = `{"type":"result","subtype":"success","is_error":false,"result":"done"}`

const failedResultFrame = `{"type":"result","subtype":"error_during_execution","is_error":true,"result":"failed"}`

const usageLimitResultFrame = `{"type":"result","subtype":"success","is_error":true,"api_error_status":429,"api_error":"usage_limit_reached","result":"You've hit your session limit"}`

// queueRun is a Claude Code session in the middle of a turn: the person sent a first
// message and the tool has not answered it yet.
type queueRun struct {
	h      *harness
	fr     *fakeRunner
	admin  string
	tenant model.TenantID
	ref    string
	proc   *fakeProc
}

func newQueueRun(t *testing.T) queueRun {
	t.Helper()
	h, fr, admin, tenant := attachHTTPHarness(t)
	fr.initSID = "queue-session"
	ref := launchHTTPRun(t, h, admin, tenant, map[string]any{"transport": "stream-json", "name": "queue"})
	q := queueRun{h: h, fr: fr, admin: admin, tenant: tenant, ref: ref, proc: fr.lastProc()}
	if r := h.doJSON("POST", q.path("/input"), admin, map[string]any{"text": "first"}, tenantHdr(tenant)); r.code != http.StatusAccepted {
		t.Fatalf("first message = %d %s", r.code, r.raw)
	}
	waitFor(t, "the first message reached the child", func() bool { return q.proc.sentCount() == 1 })
	return q
}

func (q queueRun) path(suffix string) string { return "/v1/m/sessions/runs/" + q.ref + suffix }

func (q queueRun) endTurn(frame string) {
	q.proc.out <- OutputFrame{Stream: streamStdout, Data: []byte(frame)}
}

// sentTexts is what the child has been given, one user message per entry.
func (q queueRun) sentTexts(t *testing.T) []string {
	t.Helper()
	q.proc.mu.Lock()
	defer q.proc.mu.Unlock()
	var out []string
	for _, line := range q.proc.sent {
		var frame struct {
			Type    string `json:"type"`
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &frame) == nil && frame.Type == "user" {
			out = append(out, frame.Message.Content)
		}
	}
	return out
}

func (q queueRun) add(t *testing.T, text string) string {
	t.Helper()
	r := q.h.doJSON("POST", q.path("/queue"), q.admin, map[string]any{"text": text}, tenantHdr(q.tenant))
	if r.code != http.StatusCreated {
		t.Fatalf("queue %q = %d %s", text, r.code, r.raw)
	}
	id, _ := r.body["id"].(string)
	if id == "" || r.body["text"] != text || r.body["queued_by"] == "" || r.body["queued_at"] == "" {
		t.Fatalf("queued item = %s, want id, text, queued_by and queued_at", r.raw)
	}
	return id
}

// list reads the queue as a person reloading the page does: the texts in order, and
// the line that says why the first one has not gone.
func (q queueRun) list(t *testing.T, token string) (texts []string, hold string, body map[string]any) {
	t.Helper()
	r := q.h.do("GET", q.path("/queue"), token, tenantHdr(q.tenant))
	if r.code != http.StatusOK {
		t.Fatalf("queue = %d %s", r.code, r.raw)
	}
	items, _ := r.body["items"].([]any)
	for _, it := range items {
		texts = append(texts, it.(map[string]any)["text"].(string))
	}
	hold, _ = r.body["hold"].(string)
	return texts, hold, r.body
}

func equalTexts(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Two messages queued during a turn are saved on the server, in order, and a reader
// that knows nothing of the first (a reload, a second device) sees both. Nothing
// reaches the tool while its turn runs.
func TestQueuedMessagesAreSavedOnTheServerInOrder(t *testing.T) {
	q := newQueueRun(t)
	q.add(t, "run the tests")
	q.add(t, "then the linter")

	// The same account signed in again: a session's queue is its launcher's to read.
	login := q.h.doJSON("POST", "/v1/auth/login", "", map[string]any{"email": "root@x.io", "password": "supersecret1"}, nil)
	second, _ := login.body["token"].(string)
	if login.code != http.StatusOK || second == "" {
		t.Fatalf("second login = %d %s", login.code, login.raw)
	}
	for name, token := range map[string]string{"the same person": q.admin, "a second device": second} {
		texts, hold, body := q.list(t, token)
		if !equalTexts(texts, []string{"run the tests", "then the linter"}) {
			t.Fatalf("%s sees %v, want both messages in order", name, texts)
		}
		if hold != "turn" {
			t.Fatalf("%s: hold = %q, want turn while the tool answers", name, hold)
		}
		if body["can_steer"] != true {
			t.Fatalf("%s: can_steer = %v, want true for Claude Code", name, body["can_steer"])
		}
	}
	if got := q.sentTexts(t); !equalTexts(got, []string{"first"}) {
		t.Fatalf("the tool was given %v while its turn ran, want only the first message", got)
	}
}

func TestQueuedMessagesCanBeEditedReorderedAndRemoved(t *testing.T) {
	q := newQueueRun(t)
	a := q.add(t, "a")
	b := q.add(t, "b")
	c := q.add(t, "c")

	if r := q.h.doJSON("PATCH", q.path("/queue/"+a), q.admin, map[string]any{"text": "a edited"}, tenantHdr(q.tenant)); r.code != http.StatusOK || r.body["text"] != "a edited" {
		t.Fatalf("edit = %d %s", r.code, r.raw)
	}
	if r := q.h.doJSON("PUT", q.path("/queue"), q.admin, map[string]any{"ids": []string{c, a, b}}, tenantHdr(q.tenant)); r.code != http.StatusOK {
		t.Fatalf("reorder = %d %s", r.code, r.raw)
	}
	if texts, _, _ := q.list(t, q.admin); !equalTexts(texts, []string{"c", "a edited", "b"}) {
		t.Fatalf("after edit and reorder: %v", texts)
	}
	if r := q.h.doJSON("DELETE", q.path("/queue/"+a), q.admin, nil, tenantHdr(q.tenant)); r.code != http.StatusOK {
		t.Fatalf("remove = %d %s", r.code, r.raw)
	}
	if texts, _, _ := q.list(t, q.admin); !equalTexts(texts, []string{"c", "b"}) {
		t.Fatalf("after remove: %v", texts)
	}
	// An order that is not the queue's own items refuses, and changes nothing.
	if r := q.h.doJSON("PUT", q.path("/queue"), q.admin, map[string]any{"ids": []string{b, b}}, tenantHdr(q.tenant)); r.code != http.StatusBadRequest {
		t.Fatalf("a reorder naming an item twice = %d %s, want 400", r.code, r.raw)
	}
	if r := q.h.doJSON("PUT", q.path("/queue"), q.admin, map[string]any{"ids": []string{b}}, tenantHdr(q.tenant)); r.code != http.StatusBadRequest {
		t.Fatalf("a reorder that leaves a message out = %d %s, want 400", r.code, r.raw)
	}
	if texts, _, _ := q.list(t, q.admin); !equalTexts(texts, []string{"c", "b"}) {
		t.Fatalf("a refused reorder changed the queue: %v", texts)
	}
	if r := q.h.doJSON("PATCH", q.path("/queue/"+b), q.admin, map[string]any{"text": "   "}, tenantHdr(q.tenant)); r.code != http.StatusBadRequest {
		t.Fatalf("an empty edit = %d %s, want 400", r.code, r.raw)
	}
}

// When the turn ends the first queued message is sent by itself, exactly once, and
// the next one waits for the turn that message starts.
func TestTheFirstQueuedMessageIsSentOnceWhenTheTurnEnds(t *testing.T) {
	q := newQueueRun(t)
	q.add(t, "one")
	q.add(t, "two")

	q.endTurn(turnResultFrame)
	waitFor(t, "the first queued message reached the child", func() bool { return q.proc.sentCount() == 2 })
	waitFor(t, "the sent message left the queue", func() bool {
		texts, _, _ := q.list(t, q.admin)
		return equalTexts(texts, []string{"two"})
	})
	if got := q.sentTexts(t); !equalTexts(got, []string{"first", "one"}) {
		t.Fatalf("the tool was given %v, want the first queued message once", got)
	}
	// The turn that message started is running: the next one still waits.
	if _, hold, _ := q.list(t, q.admin); hold != "turn" {
		t.Fatalf("hold = %q, want turn while the second turn runs", hold)
	}

	q.endTurn(turnResultFrame)
	waitFor(t, "the second queued message reached the child", func() bool { return q.proc.sentCount() == 3 })
	waitFor(t, "the queue emptied", func() bool {
		texts, _, _ := q.list(t, q.admin)
		return len(texts) == 0
	})
	if got := q.sentTexts(t); !equalTexts(got, []string{"first", "one", "two"}) {
		t.Fatalf("the tool was given %v, want each message once, in order", got)
	}
}

// A message queued after the turn already ended does not wait for a turn that will not
// come: it goes at once.
func TestAMessageQueuedWhileTheToolWaitsGoesAtOnce(t *testing.T) {
	q := newQueueRun(t)
	q.endTurn(turnResultFrame)
	waitFor(t, "the session waits for the person", func() bool {
		r := q.h.do("GET", q.path(""), q.admin, tenantHdr(q.tenant))
		return r.body["state"] == stateIdle
	})
	q.add(t, "late")
	waitFor(t, "the late message reached the child", func() bool { return q.proc.sentCount() == 2 })
	if texts, _, _ := q.list(t, q.admin); len(texts) != 0 {
		t.Fatalf("queue still holds %v after the send", texts)
	}
}

// A limit ends the turn too, but the account cannot take the next message: the queue
// stays and says why.
func TestALimitKeepsTheQueueAndSaysWhy(t *testing.T) {
	q := newQueueRun(t)
	q.add(t, "after the limit")
	q.endTurn(usageLimitResultFrame)
	waitFor(t, "the queue says it waits on the limit", func() bool {
		_, hold, _ := q.list(t, q.admin)
		return hold == "limit"
	})
	if q.proc.sentCount() != 1 {
		t.Fatalf("the child was given %d lines, want the first message only", q.proc.sentCount())
	}
	if texts, _, _ := q.list(t, q.admin); !equalTexts(texts, []string{"after the limit"}) {
		t.Fatalf("the queue after a limit: %v", texts)
	}
}

// A session that waits for the person to approve something does not take the next
// message either: the queue stays and says so.
func TestAnApprovalKeepsTheQueueAndSaysWhy(t *testing.T) {
	q := newQueueRun(t)
	q.add(t, "after the approval")
	lr, ok := q.h.m.rt.getLive(q.tenant, q.ref)
	if !ok {
		t.Fatal("the session has no live handle")
	}
	lr.mu.Lock()
	lr.pendingApprovals = append(lr.pendingApprovals, &runApprovalWait{})
	lr.mu.Unlock()
	q.endTurn(turnResultFrame)
	waitFor(t, "the bridge counted the turn as ended", func() bool {
		lr.mu.Lock()
		defer lr.mu.Unlock()
		return lr.claudeTurnsEnded == 1
	})
	// The send, if it were going to happen, runs off the bridge right after that count.
	time.Sleep(300 * time.Millisecond)
	texts, hold, _ := q.list(t, q.admin)
	if !equalTexts(texts, []string{"after the approval"}) || hold != "approval" || q.proc.sentCount() != 1 {
		t.Fatalf("while an approval waits: queue %v hold=%q, child given %d lines; want the message kept, hold=approval and the first message only", texts, hold, q.proc.sentCount())
	}
}

// The person interrupted the turn to stop the agent: the next queued message does not
// start another one behind their back. It stays, and the queue says the session is stopped.
func TestAnInterruptedTurnDoesNotSendTheNextQueuedMessage(t *testing.T) {
	q := newQueueRun(t)
	q.add(t, "after the interrupt")
	seen := claudeProtocolStub(t, q.proc, "success")
	if r := q.h.doJSON("POST", q.path("/interrupt"), q.admin, nil, tenantHdr(q.tenant)); r.code != http.StatusOK {
		t.Fatalf("interrupt = %d %s", r.code, r.raw)
	}
	<-seen
	// The tool's own result for the interrupted turn follows its acknowledgement.
	q.endTurn(turnResultFrame)
	time.Sleep(300 * time.Millisecond)
	texts, hold, _ := q.list(t, q.admin)
	if !equalTexts(texts, []string{"after the interrupt"}) || hold != "stopped" {
		t.Fatalf("after an interrupt: queue %v hold=%q, want the message kept and hold=stopped", texts, hold)
	}
	if got := q.sentTexts(t); !equalTexts(got, []string{"first"}) {
		t.Fatalf("the tool was given %v after an interrupt, want only the first message", got)
	}
}

// A send the session refuses before any byte reaches the tool puts the message back,
// where it was: nothing the person typed is lost to a refusal.
func TestARefusedSteerPutsTheMessageBack(t *testing.T) {
	q := newQueueRun(t)
	if r := q.h.doJSON("POST", q.path("/stop"), q.admin, nil, tenantHdr(q.tenant)); r.code != http.StatusOK {
		t.Fatalf("stop = %d %s", r.code, r.raw)
	}
	first := q.add(t, "one")
	q.add(t, "two")
	r := q.h.doJSON("POST", q.path("/queue/"+first+"/steer"), q.admin, nil, tenantHdr(q.tenant))
	if r.code < 400 || r.code >= 500 {
		t.Fatalf("steer into a stopped session = %d %s, want a 4xx refusal", r.code, r.raw)
	}
	if texts, _, _ := q.list(t, q.admin); !equalTexts(texts, []string{"one", "two"}) {
		t.Fatalf("after the refused steer the queue holds %v, want both messages in their places", texts)
	}
}

// A stopped session keeps its queue, and resuming it is the moment the queue goes: no turn
// ends to send it, and the queue would otherwise promise a send that never comes.
func TestResumingAStoppedSessionSendsItsQueue(t *testing.T) {
	q := newQueueRun(t)
	waitFor(t, "the tool's session id was captured, so the session can resume", func() bool {
		r := q.h.do("GET", q.path(""), q.admin, tenantHdr(q.tenant))
		return r.body["claude_session_id"] != nil && r.body["claude_session_id"] != ""
	})
	q.add(t, "after the resume")
	if r := q.h.doJSON("POST", q.path("/stop"), q.admin, nil, tenantHdr(q.tenant)); r.code != http.StatusOK {
		t.Fatalf("stop = %d %s", r.code, r.raw)
	}
	if texts, hold, _ := q.list(t, q.admin); !equalTexts(texts, []string{"after the resume"}) || hold != "stopped" {
		t.Fatalf("after stop: %v hold=%q", texts, hold)
	}
	if r := q.h.doJSON("POST", q.path("/resume"), q.admin, nil, tenantHdr(q.tenant)); r.code != http.StatusOK {
		t.Fatalf("resume = %d %s", r.code, r.raw)
	}
	waitFor(t, "the queued message reached the resumed child", func() bool {
		p := q.fr.lastProc()
		return p != q.proc && p.sentCount() >= 1
	})
	waitFor(t, "the queue emptied", func() bool {
		texts, _, _ := q.list(t, q.admin)
		return len(texts) == 0
	})
}

// Stop keeps the queue, and says the session stopped; releasing the session hands back
// what it discards, so the person can copy it.
func TestStopKeepsTheQueueAndReleaseReportsWhatItDiscarded(t *testing.T) {
	q := newQueueRun(t)
	q.add(t, "keep me")
	q.add(t, "and me")

	if r := q.h.doJSON("POST", q.path("/stop"), q.admin, nil, tenantHdr(q.tenant)); r.code != http.StatusOK {
		t.Fatalf("stop = %d %s", r.code, r.raw)
	}
	texts, hold, _ := q.list(t, q.admin)
	if !equalTexts(texts, []string{"keep me", "and me"}) || hold != "stopped" {
		t.Fatalf("after stop: %v hold=%q, want both messages and hold=stopped", texts, hold)
	}

	r := q.h.doJSON("POST", q.path("/cleanup"), q.admin, nil, tenantHdr(q.tenant))
	if r.code != http.StatusOK {
		t.Fatalf("cleanup = %d %s", r.code, r.raw)
	}
	discarded, _ := r.body["discarded_queue"].([]any)
	if len(discarded) != 2 || discarded[0].(map[string]any)["text"] != "keep me" || discarded[1].(map[string]any)["text"] != "and me" {
		t.Fatalf("cleanup discarded_queue = %s, want both messages in order", r.raw)
	}
	if texts, _, _ := q.list(t, q.admin); len(texts) != 0 {
		t.Fatalf("a released session still holds %v", texts)
	}
}

// A session can only be deleted once it is released, and the release is where the queue
// is shown and dropped: a released session takes no new message, so there is nothing
// left for a delete to discard unseen.
func TestAReleasedSessionTakesNoMessage(t *testing.T) {
	q := newQueueRun(t)
	if r := q.h.doJSON("POST", q.path("/stop"), q.admin, nil, tenantHdr(q.tenant)); r.code != http.StatusOK {
		t.Fatalf("stop = %d %s", r.code, r.raw)
	}
	if r := q.h.doJSON("POST", q.path("/cleanup"), q.admin, nil, tenantHdr(q.tenant)); r.code != http.StatusOK {
		t.Fatalf("cleanup = %d %s", r.code, r.raw)
	}
	if r := q.h.doJSON("POST", q.path("/queue"), q.admin, map[string]any{"text": "too late"}, tenantHdr(q.tenant)); r.code != http.StatusConflict {
		t.Fatalf("queueing on a released session = %d %s, want 409", r.code, r.raw)
	}
}

// Steer sends one queued message into the running turn through the tool's own input,
// and takes it out of the queue; the others stay.
func TestSteerSendsTheChosenMessageIntoTheRunningTurn(t *testing.T) {
	q := newQueueRun(t)
	q.add(t, "later")
	steer := q.add(t, "now")

	r := q.h.doJSON("POST", q.path("/queue/"+steer+"/steer"), q.admin, nil, tenantHdr(q.tenant))
	if r.code != http.StatusAccepted {
		t.Fatalf("steer = %d %s", r.code, r.raw)
	}
	waitFor(t, "the steered message reached the child", func() bool { return q.proc.sentCount() == 2 })
	if got := q.sentTexts(t); !equalTexts(got, []string{"first", "now"}) {
		t.Fatalf("the tool was given %v, want the steered message", got)
	}
	if texts, _, _ := q.list(t, q.admin); !equalTexts(texts, []string{"later"}) {
		t.Fatalf("after steer the queue holds %v, want the other message", texts)
	}
	if r := q.h.doJSON("POST", q.path("/queue/"+steer+"/steer"), q.admin, nil, tenantHdr(q.tenant)); r.code != http.StatusNotFound {
		t.Fatalf("steering a message that already went = %d %s, want 404", r.code, r.raw)
	}
}

// replayFrame is Claude Code's echo of an input it read (--replay-user-messages).
func replayFrame(text string) string {
	return `{"type":"user","message":{"role":"user","content":"` + text + `"},"parent_tool_use_id":null,"session_id":"queue-session","isReplay":true}`
}

// Claude Code takes a steered message into the turn that is running: it replays the
// message and ends the turn with ONE result (measured on Claude Code 2.1.337: three
// inputs, one of them mid-turn, gave two results). The queue goes on after that result;
// before, the steered input was counted as a turn of its own that never ended, and every
// later message waited behind "The tool is working" for good.
func TestTheQueueMovesOnAfterASteeredTurnEnds(t *testing.T) {
	q := newQueueRun(t)
	q.endTurn(replayFrame("first"))
	q.add(t, "later")
	steer := q.add(t, "now")
	if r := q.h.doJSON("POST", q.path("/queue/"+steer+"/steer"), q.admin, nil, tenantHdr(q.tenant)); r.code != http.StatusAccepted {
		t.Fatalf("steer = %d %s", r.code, r.raw)
	}
	waitFor(t, "the steered message reached the child", func() bool { return q.proc.sentCount() == 2 })
	q.endTurn(replayFrame("now"))
	q.endTurn(turnResultFrame)

	waitFor(t, "the queued message went when the steered turn ended", func() bool { return q.proc.sentCount() == 3 })
	if got := q.sentTexts(t); !equalTexts(got, []string{"first", "now", "later"}) {
		t.Fatalf("the tool was given %v, want the steered message, then the queued one", got)
	}
	// The queued message started a turn of its own, which is running.
	if _, hold, _ := q.list(t, q.admin); hold != "turn" {
		t.Fatalf("hold = %q, want turn while the queued message's turn runs", hold)
	}
	q.endTurn(replayFrame("later"))
	q.endTurn(turnResultFrame)
	waitFor(t, "the session waits for the person", func() bool {
		_, hold, _ := q.list(t, q.admin)
		return hold == ""
	})
}

// turnStates is the state of each of the run's turn rows (sessions_run_turn), oldest first.
func (q queueRun) turnStates(t *testing.T) []string {
	t.Helper()
	ctx := context.Background()
	var states []string
	if err := q.h.m.Data.View(ctx, q.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runTurnKind)
		if err != nil {
			return err
		}
		rows, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{eq("run_ref", q.ref)}, Sort: []model.Sort{{Column: "ordinal"}}})
		for _, row := range rows {
			states = append(states, row.String("state"))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return states
}

// lastTurnState is the run's last_turn.state as the API answers it.
func (q queueRun) lastTurnState(t *testing.T) string {
	t.Helper()
	r := q.h.do("GET", q.path(""), q.admin, tenantHdr(q.tenant))
	if r.code != http.StatusOK {
		t.Fatalf("run = %d %s", r.code, r.raw)
	}
	last, _ := r.body["last_turn"].(map[string]any)
	state, _ := last["state"].(string)
	return state
}

// A steered input ends with the turn it joined in the store too: the row of every input the
// result ended takes that turn's outcome. Left open, the steered input's row reported the
// idle session's last turn as running, took the next turn's outcome (whose own row stayed
// open in its place), and was cut at a clean stop of the engine, so the restart sent the
// idle session "[Engine restart]" to continue a turn that had ended.
func TestASteeredTurnSettlesTheRowOfEveryInputItEnded(t *testing.T) {
	q := newQueueRun(t)
	q.endTurn(replayFrame("first"))
	steer := q.add(t, "now")
	if r := q.h.doJSON("POST", q.path("/queue/"+steer+"/steer"), q.admin, nil, tenantHdr(q.tenant)); r.code != http.StatusAccepted {
		t.Fatalf("steer = %d %s", r.code, r.raw)
	}
	waitFor(t, "the steered message reached the child", func() bool { return q.proc.sentCount() == 2 })
	q.endTurn(replayFrame("now"))
	q.endTurn(turnResultFrame)
	waitFor(t, "both inputs' turn rows completed", func() bool { return slices.Equal(q.turnStates(t), []string{"completed", "completed"}) })
	if got := q.lastTurnState(t); got != "completed" {
		t.Fatalf("last_turn.state = %q after the steered turn ended, want completed", got)
	}

	// The next turn fails, and its own row says so.
	if r := q.h.doJSON("POST", q.path("/input"), q.admin, map[string]any{"text": "third"}, tenantHdr(q.tenant)); r.code != http.StatusAccepted {
		t.Fatalf("third message = %d %s", r.code, r.raw)
	}
	waitFor(t, "the third message reached the child", func() bool { return q.proc.sentCount() == 3 })
	q.endTurn(replayFrame("third"))
	q.endTurn(failedResultFrame)
	waitFor(t, "the third turn failed on its own row", func() bool {
		return slices.Equal(q.turnStates(t), []string{"completed", "completed", "failed"})
	})
	if got := q.lastTurnState(t); got != "failed" {
		t.Fatalf("last_turn.state = %q after the third turn failed, want failed", got)
	}

	// A clean stop cuts the turns still open (stopAllRuns): none is, so a restart has no
	// turn to continue.
	lr, ok := q.h.m.rt.getLive(q.tenant, q.ref)
	if !ok {
		t.Fatal("the run is not live")
	}
	if err := q.h.m.settleRunTurns(t.Context(), lr, "cut", "", true); err != nil {
		t.Fatal(err)
	}
	if cut, _, err := q.h.m.cutTurnAndRecentContinuations(t.Context(), q.tenant, q.ref); err != nil || cut {
		t.Fatalf("after a clean stop of an idle session: cut %v (%v), want no turn to continue", cut, err)
	}
	if got := q.turnStates(t); !slices.Equal(got, []string{"completed", "completed", "failed"}) {
		t.Fatalf("after a clean stop the turn rows are %v, want them as they ended", got)
	}
}

// Only the session's own replays count as inputs the tool read. Two inputs are at the tool
// when the first turn ends: the second was steered in and not taken into that turn (the
// tool replays an input when it reads it). A subagent's replay before the result is not an
// input: the result ends the first input's turn alone, the second keeps the session at
// work, and the queued message waits. Counted, the subagent's replay ended both turns and
// sent the queued message into the turn still running.
func TestOnlyTheSessionsOwnReplaysCountAsInputs(t *testing.T) {
	q := newQueueRun(t)
	q.endTurn(replayFrame("first"))
	steer := q.add(t, "unabsorbed")
	if r := q.h.doJSON("POST", q.path("/queue/"+steer+"/steer"), q.admin, nil, tenantHdr(q.tenant)); r.code != http.StatusAccepted {
		t.Fatalf("steer = %d %s", r.code, r.raw)
	}
	waitFor(t, "the steered message reached the child", func() bool { return q.proc.sentCount() == 2 })
	q.add(t, "third")
	q.endTurn(`{"type":"user","message":{"role":"user","content":"sub"},"parent_tool_use_id":"toolu_1","session_id":"queue-session","isReplay":true}`)
	q.endTurn(turnResultFrame)
	waitFor(t, "the first input's turn row completed", func() bool {
		states := q.turnStates(t)
		return len(states) > 0 && states[0] == "completed"
	})
	if _, hold, _ := q.list(t, q.admin); hold != "turn" {
		t.Fatalf("hold = %q, want turn: the steered input's turn is still running", hold)
	}
	if got := q.sentTexts(t); !equalTexts(got, []string{"first", "unabsorbed"}) {
		t.Fatalf("the tool was given %v while the steered input's turn runs, want the queued message held", got)
	}

	// The tool reads the steered input now. Its turn fails, on its own row, and then the
	// queued message goes and starts a turn of its own.
	q.endTurn(replayFrame("unabsorbed"))
	q.endTurn(failedResultFrame)
	waitFor(t, "the queued message went when the steered input's turn ended", func() bool { return q.proc.sentCount() == 3 })
	waitFor(t, "each input's row holds its own turn's outcome", func() bool {
		return slices.Equal(q.turnStates(t), []string{"completed", "failed", "open"})
	})
	if _, hold, _ := q.list(t, q.admin); hold != "turn" {
		t.Fatalf("hold = %q, want turn while the queued message's turn runs", hold)
	}
}

// Turn accounting cases for a steered Claude Code input: each input's turn row settles once,
// with the outcome of the turn that ended it; the session leaves Working when, and only when,
// nothing it was given is at work; no message is lost or sent twice; and the count of inputs at
// the tool is never negative and is zero at rest. The subagent's replay is
// TestOnlyTheSessionsOwnReplaysCountAsInputs.

// taskNotificationFrame is the notice Claude Code writes when a background command or a
// subagent finishes, as Claude Code 2.1.309 wrote it (claudeSubagentsFixture, line 57): a
// top-level user frame marked replayed that no person sent.
const taskNotificationFrame = `{"type":"user","isReplay":true,"parent_tool_use_id":null,"origin":{"kind":"task-notification","producer":"session-task"},"session_id":"queue-session","message":{"role":"user","content":"<task-notification><task-id>a1</task-id><status>completed</status></task-notification>"}}`

// steer queues text and steers it into the running turn; it is at the tool on return.
func (q queueRun) steer(t *testing.T, text string) {
	t.Helper()
	id := q.add(t, text)
	sent := q.proc.sentCount()
	if r := q.h.doJSON("POST", q.path("/queue/"+id+"/steer"), q.admin, nil, tenantHdr(q.tenant)); r.code != http.StatusAccepted {
		t.Fatalf("steer %q = %d %s", text, r.code, r.raw)
	}
	waitFor(t, "the steered message "+text+" reached the child", func() bool { return q.proc.sentCount() == sent+1 })
}

// say sends text as the person's next input; it is at the tool on return.
func (q queueRun) say(t *testing.T, text string) {
	t.Helper()
	sent := q.proc.sentCount()
	if r := q.h.doJSON("POST", q.path("/input"), q.admin, map[string]any{"text": text}, tenantHdr(q.tenant)); r.code != http.StatusAccepted {
		t.Fatalf("input %q = %d %s", text, r.code, r.raw)
	}
	waitFor(t, "the message "+text+" reached the child", func() bool { return q.proc.sentCount() == sent+1 })
}

func (q queueRun) live(t *testing.T) *liveRun {
	t.Helper()
	lr, ok := q.h.m.rt.getLive(q.tenant, q.ref)
	if !ok {
		t.Fatal("the run is not live")
	}
	return lr
}

// accounting is the live run's turn accounting: the inputs at the tool, the replays read
// since the last result, the turn rows still open in memory and the results read.
type accounting struct{ pending, replays, rows, results int }

func (q queueRun) accounting(t *testing.T) accounting {
	t.Helper()
	lr := q.live(t)
	lr.mu.Lock()
	defer lr.mu.Unlock()
	return accounting{lr.claudePendingTurns, lr.claudeTurnReplays, len(lr.durableTurns), int(lr.claudeTurnsEnded)}
}

func (q queueRun) waitAccounting(t *testing.T, what string, want accounting) {
	t.Helper()
	waitFor(t, what, func() bool { return q.accounting(t) == want })
}

// waitTurns waits for the run's turn rows to read want, oldest first.
func (q queueRun) waitTurns(t *testing.T, what string, want ...string) {
	t.Helper()
	waitFor(t, what+": turn rows "+strings.Join(want, ","), func() bool { return slices.Equal(q.turnStates(t), want) })
}

// at is the run's state and its queue's hold as a person reloading the page reads them.
func (q queueRun) at(t *testing.T) (state, hold string) {
	t.Helper()
	r := q.h.do("GET", q.path(""), q.admin, tenantHdr(q.tenant))
	if r.code != http.StatusOK {
		t.Fatalf("run = %d %s", r.code, r.raw)
	}
	state, _ = r.body["state"].(string)
	_, hold, _ = q.list(t, q.admin)
	return state, hold
}

// wantAt fails unless the run reads state and hold, the turn rows want and the tool was
// given sent, in order.
func (q queueRun) wantAt(t *testing.T, state, hold string, sent []string, turns ...string) {
	t.Helper()
	gotState, gotHold := q.at(t)
	if gotState != state || gotHold != hold || !equalTexts(q.sentTexts(t), sent) || !slices.Equal(q.turnStates(t), turns) {
		t.Fatalf("state %q hold %q, the tool was given %v, turn rows %v; want %q %q %v %v",
			gotState, gotHold, q.sentTexts(t), q.turnStates(t), state, hold, sent, turns)
	}
}

// 2.1. Two steered inputs the tool took into its turn end with it, and the message queued
// behind goes once that turn ends.
func TestTwoSteeredInputsTheTurnTookEndWithIt(t *testing.T) {
	q := newQueueRun(t)
	q.endTurn(replayFrame("first"))
	q.steer(t, "steer1")
	q.steer(t, "steer2")
	q.add(t, "queued_after")
	q.endTurn(replayFrame("steer1"))
	q.endTurn(replayFrame("steer2"))
	q.endTurn(turnResultFrame)
	q.waitTurns(t, "the three inputs ended with their turn, the queued one started its own", "completed", "completed", "completed", "open")
	q.wantAt(t, stateRunning, queueHoldTurn, []string{"first", "steer1", "steer2", "queued_after"}, "completed", "completed", "completed", "open")
	q.endTurn(replayFrame("queued_after"))
	q.endTurn(turnResultFrame)
	q.waitAccounting(t, "nothing at the tool", accounting{0, 0, 0, 2})
	q.wantAt(t, stateIdle, "", []string{"first", "steer1", "steer2", "queued_after"}, "completed", "completed", "completed", "completed")
}

// 2.2. Of two steered inputs the tool took one into its turn: the result ends that one with
// the turn, the other keeps the session at work, and the queued message waits for it.
func TestASteeredInputTheTurnDidNotTakeKeepsTheSessionAtWork(t *testing.T) {
	q := newQueueRun(t)
	q.endTurn(replayFrame("first"))
	q.steer(t, "steer1")
	q.steer(t, "steer2")
	q.add(t, "queued_after")
	q.endTurn(replayFrame("steer1"))
	q.endTurn(turnResultFrame)
	q.waitAccounting(t, "the second steered input is still at the tool", accounting{1, 0, 1, 1})
	q.wantAt(t, stateRunning, queueHoldTurn, []string{"first", "steer1", "steer2"}, "completed", "completed", "open")
	q.endTurn(replayFrame("steer2"))
	q.endTurn(turnResultFrame)
	q.waitTurns(t, "the second steered input ended on its own row", "completed", "completed", "completed", "open")
	q.endTurn(replayFrame("queued_after"))
	q.endTurn(turnResultFrame)
	q.waitAccounting(t, "nothing at the tool", accounting{0, 0, 0, 3})
	q.wantAt(t, stateIdle, "", []string{"first", "steer1", "steer2", "queued_after"}, "completed", "completed", "completed", "completed")
}

// 2.3. A steer that races the result: whichever wins, the message goes to the tool once
// and its turn ends on its own row.
func TestASteerRacingTheResultSendsTheMessageOnce(t *testing.T) {
	q := newQueueRun(t)
	q.endTurn(replayFrame("first"))
	id := q.add(t, "racer")
	steered := make(chan int, 1)
	go func() {
		steered <- q.h.doJSON("POST", q.path("/queue/"+id+"/steer"), q.admin, nil, tenantHdr(q.tenant)).code
	}()
	q.endTurn(turnResultFrame)
	if code := <-steered; code != http.StatusAccepted && code != http.StatusNotFound {
		t.Fatalf("a steer racing the result = %d, want 202 (steered) or 404 (the queue sent it first)", code)
	}
	waitFor(t, "the racing message reached the child", func() bool { return q.proc.sentCount() == 2 })
	q.endTurn(replayFrame("racer"))
	q.endTurn(turnResultFrame)
	q.waitAccounting(t, "nothing at the tool", accounting{0, 0, 0, 2})
	q.wantAt(t, stateIdle, "", []string{"first", "racer"}, "completed", "completed")
}

// 2.5. A notice the tool wrote itself is not an input: the
// steered input the tool has not read keeps its own row open and the session at work, the
// queued message waits, and that input's failure lands on its own row.
func TestAToolsOwnNoticeIsNotAnInputOfTheSession(t *testing.T) {
	q := newQueueRun(t)
	q.endTurn(replayFrame("first"))
	q.endTurn(taskNotificationFrame)
	q.steer(t, "unabsorbed_steer")
	q.add(t, "queued_third")
	q.endTurn(turnResultFrame)
	q.waitTurns(t, "the first input's turn ended alone", "completed", "open")
	q.wantAt(t, stateRunning, queueHoldTurn, []string{"first", "unabsorbed_steer"}, "completed", "open")
	if got := q.accounting(t); got != (accounting{1, 0, 1, 1}) {
		t.Fatalf("accounting %+v, want the steered input alone at the tool", got)
	}
	q.endTurn(replayFrame("unabsorbed_steer"))
	q.endTurn(failedResultFrame)
	q.waitTurns(t, "the steered input failed on its own row and the queued one started", "completed", "failed", "open")
	q.wantAt(t, stateRunning, queueHoldTurn, []string{"first", "unabsorbed_steer", "queued_third"}, "completed", "failed", "open")
}

// 2.6. A result that no input started (a background task finishing at rest) ends no input
// and no row, and the session stays waiting for its person.
func TestAResultNoInputStartedEndsNoInput(t *testing.T) {
	q := newQueueRun(t)
	q.endTurn(replayFrame("first"))
	q.endTurn(turnResultFrame)
	q.waitAccounting(t, "the first turn ended", accounting{0, 0, 0, 1})
	q.endTurn(taskNotificationFrame)
	q.endTurn(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"the task finished"}]},"parent_tool_use_id":null,"session_id":"queue-session"}`)
	q.endTurn(turnResultFrame)
	q.waitAccounting(t, "the background turn ended", accounting{0, 0, 0, 2})
	q.wantAt(t, stateIdle, "", []string{"first"}, "completed")
}

// 2.7. The tool killed in a steered turn fails the row of every input at it.
func TestAToolKilledInASteeredTurnFailsEveryRowOfIt(t *testing.T) {
	q := newQueueRun(t)
	q.endTurn(replayFrame("first"))
	q.steer(t, "steer1")
	q.endTurn(replayFrame("steer1"))
	q.waitAccounting(t, "both inputs in the turn", accounting{2, 2, 2, 0})
	q.proc.finish(137)
	q.waitTurns(t, "the killed turn failed every row", "failed", "failed")
}

// 2.8. The engine crashing in a steered turn: the next start cuts every row of it.
func TestAnEngineCrashInASteeredTurnCutsEveryRowOfIt(t *testing.T) {
	q := newQueueRun(t)
	q.h.m.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) { return []model.TenantID{q.tenant}, nil }
	q.endTurn(replayFrame("first"))
	q.steer(t, "steer1")
	q.endTurn(replayFrame("steer1"))
	q.waitAccounting(t, "both inputs in the turn", accounting{2, 2, 2, 0})
	q.h.m.rt.dropLive(q.tenant, q.ref)
	if err := q.h.m.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	q.waitTurns(t, "the next start cut every row of the turn", "cut", "cut")
}

// 2.9. Messages sent with Enter (queued) and Ctrl+Enter (steered) each go once, each
// input's row settles once, and the session rests at the end.
func TestQueuedAndSteeredInputsEachEndOnce(t *testing.T) {
	q := newQueueRun(t)
	q.endTurn(replayFrame("first"))
	q.steer(t, "s1")
	q.add(t, "q1")
	q.add(t, "q2")
	q.endTurn(replayFrame("s1"))
	q.endTurn(turnResultFrame)
	q.waitTurns(t, "the steered turn ended, q1 started", "completed", "completed", "open")
	q.endTurn(replayFrame("q1"))
	q.endTurn(turnResultFrame)
	q.waitTurns(t, "q1 ended, q2 started", "completed", "completed", "completed", "open")
	q.endTurn(replayFrame("q2"))
	q.endTurn(turnResultFrame)
	q.waitAccounting(t, "nothing at the tool", accounting{0, 0, 0, 3})
	q.wantAt(t, stateIdle, "", []string{"first", "s1", "q1", "q2"}, "completed", "completed", "completed", "completed")
}

// 2.10a. A usage limit that ends a steered turn fails the row of every input in it and
// keeps the queue, saying why.
func TestALimitEndsEveryInputOfTheSteeredTurnAndKeepsTheQueue(t *testing.T) {
	q := newQueueRun(t)
	q.endTurn(replayFrame("first"))
	q.steer(t, "s1")
	q.add(t, "wait_behind_limit")
	q.endTurn(replayFrame("s1"))
	q.endTurn(usageLimitResultFrame)
	q.waitAccounting(t, "nothing at the tool", accounting{0, 0, 0, 1})
	q.waitTurns(t, "the limit failed both rows", "failed", "failed")
	if texts, hold, _ := q.list(t, q.admin); !equalTexts(texts, []string{"wait_behind_limit"}) || hold != queueHoldLimit {
		t.Fatalf("queue %v hold %q, want the message kept behind the limit", texts, hold)
	}
}

// interruptSteeredTurn is a turn that took a steered input, interrupted by the person and
// confirmed by the tool, with a message queued behind it.
func interruptSteeredTurn(t *testing.T) queueRun {
	t.Helper()
	q := newQueueRun(t)
	q.endTurn(replayFrame("first"))
	q.steer(t, "steered_before_interrupt")
	q.add(t, "queued_behind")
	q.endTurn(replayFrame("steered_before_interrupt"))
	q.waitAccounting(t, "both inputs in the turn", accounting{2, 2, 2, 0})
	seen := claudeProtocolStub(t, q.proc, "success")
	if r := q.h.doJSON("POST", q.path("/interrupt"), q.admin, nil, tenantHdr(q.tenant)); r.code != http.StatusOK {
		t.Fatalf("interrupt = %d %s", r.code, r.raw)
	}
	<-seen
	return q
}

// 2.10b. An interrupted steered turn settles every row it opened when the tool confirms,
// before its own result, and the session's state agrees with its rows: idle, with no row
// open and nothing counted at the tool. The tool's own result for that turn changes nothing,
// and nothing queued goes behind the person's back.
func TestAnInterruptedSteeredTurnSettlesEveryRowItOpened(t *testing.T) {
	sent := []string{"first", "steered_before_interrupt"}
	t.Run("before its result", func(t *testing.T) {
		q := interruptSteeredTurn(t)
		q.wantAt(t, stateIdle, queueHoldStopped, sent, "interrupted", "interrupted")
		if got := q.lastTurnState(t); got != "interrupted" {
			t.Fatalf("last_turn.state = %q, want interrupted", got)
		}
		if got := q.accounting(t); got != (accounting{0, 0, 0, 0}) {
			t.Fatalf("accounting %+v after the interrupt, want nothing at the tool", got)
		}
	})
	t.Run("its result after", func(t *testing.T) {
		q := interruptSteeredTurn(t)
		q.endTurn(failedResultFrame)
		q.waitAccounting(t, "the interrupted turn's result was read", accounting{0, 0, 0, 1})
		q.wantAt(t, stateIdle, queueHoldStopped, sent, "interrupted", "interrupted")
	})
	t.Run("a clean stop right after", func(t *testing.T) {
		q := interruptSteeredTurn(t)
		if err := q.h.m.settleRunTurns(t.Context(), q.live(t), "cut", "", true); err != nil {
			t.Fatal(err)
		}
		if cut, _, err := q.h.m.cutTurnAndRecentContinuations(t.Context(), q.tenant, q.ref); err != nil || cut {
			t.Fatalf("after a clean stop: cut %v (%v), want no turn to continue", cut, err)
		}
		if got := q.turnStates(t); !slices.Equal(got, []string{"interrupted", "interrupted"}) {
			t.Fatalf("after a clean stop the turn rows are %v, want them interrupted", got)
		}
	})
	t.Run("an input right after waits for the interrupted turn's result", func(t *testing.T) {
		q := interruptSteeredTurn(t)
		before := q.proc.sentCount()
		said := make(chan resp, 1)
		go func() {
			said <- q.h.doJSON("POST", q.path("/input"), q.admin, map[string]any{"text": "next"}, tenantHdr(q.tenant))
		}()
		// Claude Code confirms an interrupt before the interrupted turn's own result: the next
		// input is not written into that gap (beginSessionTurn), and opens no row while it waits.
		time.Sleep(300 * time.Millisecond)
		select {
		case r := <-said:
			t.Fatalf("the input went before the interrupted turn's result: %d %s", r.code, r.raw)
		default:
		}
		q.wantAt(t, stateIdle, queueHoldStopped, sent, "interrupted", "interrupted")
		q.endTurn(failedResultFrame)
		if r := <-said; r.code != http.StatusAccepted {
			t.Fatalf("input %q after the interrupted turn's result = %d %s", "next", r.code, r.raw)
		}
		waitFor(t, "the message next reached the child", func() bool { return q.proc.sentCount() == before+1 })
		// The interrupted turn's own result ended the next input's turn neither in the store
		// nor in the count.
		q.waitAccounting(t, "the next input at the tool", accounting{1, 0, 1, 1})
		q.wantAt(t, stateRunning, queueHoldTurn, append(slices.Clone(sent), "next"), "interrupted", "interrupted", "open")
		q.endTurn(replayFrame("next"))
		q.endTurn(turnResultFrame)
		q.waitTurns(t, "the next input ended on its own row, and the queue went on", "interrupted", "interrupted", "completed", "open")
	})
	t.Run("an input with no result for the interrupted turn is refused and changes nothing", func(t *testing.T) {
		q := interruptSteeredTurn(t)
		old := claudeInterruptWait
		claudeInterruptWait = 200 * time.Millisecond
		t.Cleanup(func() { claudeInterruptWait = old })
		before := q.proc.sentCount()
		if r := q.h.doJSON("POST", q.path("/input"), q.admin, map[string]any{"text": "next"}, tenantHdr(q.tenant)); r.code != http.StatusGatewayTimeout || !strings.Contains(r.raw, "has not finished") {
			t.Fatalf("input before the interrupted turn's result = %d %s, want 504", r.code, r.raw)
		}
		if q.proc.sentCount() != before {
			t.Fatal("a refused input reached the tool")
		}
		q.wantAt(t, stateIdle, queueHoldStopped, sent, "interrupted", "interrupted")
		if got := q.accounting(t); got != (accounting{0, 0, 0, 0}) {
			t.Fatalf("accounting %+v after a refused input, want nothing at the tool", got)
		}
		// Once the tool's result for the interrupted turn is read, the person's input goes.
		q.endTurn(failedResultFrame)
		q.waitAccounting(t, "the interrupted turn's result was read", accounting{0, 0, 0, 1})
		q.say(t, "next")
		q.endTurn(replayFrame("next"))
		q.endTurn(turnResultFrame)
		q.waitTurns(t, "the next input completed on its own row", "interrupted", "interrupted", "completed", "open")
	})
}

// An interrupt ends the turn the tool is running, not a steered input it has not read yet:
// that input owns the next turn, so its row stays open and the session at work, and it
// ends on its own row.
func TestAnInterruptLeavesTheSteeredInputTheTurnDidNotTakeAtWork(t *testing.T) {
	q := newQueueRun(t)
	q.endTurn(replayFrame("first"))
	q.steer(t, "unread")
	q.waitAccounting(t, "the first input in the turn, the steered one at the tool", accounting{2, 1, 2, 0})
	seen := claudeProtocolStub(t, q.proc, "success")
	if r := q.h.doJSON("POST", q.path("/interrupt"), q.admin, nil, tenantHdr(q.tenant)); r.code != http.StatusOK {
		t.Fatalf("interrupt = %d %s", r.code, r.raw)
	}
	<-seen
	q.wantAt(t, stateRunning, queueHoldTurn, []string{"first", "unread"}, "interrupted", "open")
	q.endTurn(failedResultFrame)
	q.waitAccounting(t, "the interrupted turn's result was read", accounting{1, 0, 1, 1})
	q.wantAt(t, stateRunning, queueHoldTurn, []string{"first", "unread"}, "interrupted", "open")
	q.endTurn(replayFrame("unread"))
	q.endTurn(turnResultFrame)
	q.waitAccounting(t, "nothing at the tool", accounting{0, 0, 0, 2})
	q.wantAt(t, stateIdle, "", []string{"first", "unread"}, "interrupted", "completed")
}

// 2.10c. A refused credential ends a steered turn (the engine's interrupt, then the tool's
// failed result): every row of it fails and the session waits for its person.
func TestARefusedCredentialFailsEveryRowOfTheSteeredTurn(t *testing.T) {
	q := newQueueRun(t)
	q.endTurn(replayFrame("first"))
	q.steer(t, "s1")
	q.endTurn(replayFrame("s1"))
	q.waitAccounting(t, "both inputs in the turn", accounting{2, 2, 2, 0})
	seen := claudeProtocolStub(t, q.proc, "success")
	q.endTurn(`{"type":"system","subtype":"api_retry","attempt":1,"max_retries":10,"error_status":401,"error":"authentication_failed","session_id":"queue-session"}`)
	<-seen
	q.endTurn(failedResultFrame)
	q.waitAccounting(t, "nothing at the tool", accounting{0, 0, 0, 1})
	q.waitTurns(t, "the refused turn failed every row", "failed", "failed")
	if state, _ := q.at(t); state != stateIdle {
		t.Fatalf("state %q after the refused turn ended, want idle", state)
	}
}

// 2.11. A long turn with four steered inputs ends as one turn: five rows completed, and the
// session at work until then.
func TestALongTurnWithFourSteeredInputsEndsAsOne(t *testing.T) {
	q := newQueueRun(t)
	q.endTurn(replayFrame("first"))
	for i := 0; i < 500; i++ {
		q.endTurn(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"working"}]},"parent_tool_use_id":null,"session_id":"queue-session"}`)
		if i%125 == 60 {
			text := "steer" + strconv.Itoa(i/125+1)
			q.steer(t, text)
			q.endTurn(replayFrame(text))
		}
	}
	q.waitAccounting(t, "five inputs in the turn", accounting{5, 5, 5, 0})
	if state, _ := q.at(t); state != stateRunning {
		t.Fatalf("state %q in the long turn, want running", state)
	}
	q.endTurn(turnResultFrame)
	q.waitAccounting(t, "nothing at the tool", accounting{0, 0, 0, 1})
	q.wantAt(t, stateIdle, "", []string{"first", "steer1", "steer2", "steer3", "steer4"}, "completed", "completed", "completed", "completed", "completed")
}

// Steer is offered natively where the tool takes input into a running turn; ACP tools
// without mid-turn steer expose can_interrupt_and_send instead.
func TestOnlyToolsThatTakeInputInATurnCanSteer(t *testing.T) {
	cases := []struct {
		driver           string
		transport        Transport
		wantSteer        bool
		wantInterruptNow bool
	}{
		{"", TransportStreamJSON, true, false}, // Claude Code, the historical path
		{providerDriverClaude, TransportStreamJSON, true, false},
		{providerDriverClaude, TransportRemoteControl, false, false},
		{providerDriverCodex, TransportStreamJSON, true, false},
		{providerDriverGrok, TransportStreamJSON, false, true},
		{providerDriverGemini, TransportStreamJSON, false, true},
		{providerDriverOpenCode, TransportStreamJSON, false, true},
		{providerDriverAntigravity, TransportStreamJSON, false, true},
		{providerDriverCursor, TransportStreamJSON, false, true},
	}
	for _, tc := range cases {
		rec := model.Record{colRunProfileDriver: tc.driver, colTransport: string(tc.transport)}
		if got := queueCanSteer(rec); got != tc.wantSteer {
			t.Errorf("queueCanSteer(%q, %q) = %v, want %v", tc.driver, tc.transport, got, tc.wantSteer)
		}
		if got := queueCanInterruptAndSend(rec); got != tc.wantInterruptNow {
			t.Errorf("queueCanInterruptAndSend(%q, %q) = %v, want %v", tc.driver, tc.transport, got, tc.wantInterruptNow)
		}
	}
}

func TestQueuedMessagesCarryAndDeliverAttachedImages(t *testing.T) {
	const pngB64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="
	h, fr, admin, tenant := attachHTTPHarness(t, WithAttachmentRoot(t.TempDir()))
	fr.initSID = "queue-attach-session"
	ref := launchHTTPRun(t, h, admin, tenant, map[string]any{"transport": "stream-json", "name": "queue-attach"})
	q := queueRun{h: h, fr: fr, admin: admin, tenant: tenant, ref: ref, proc: fr.lastProc()}
	if r := h.doJSON("POST", q.path("/input"), admin, map[string]any{"text": "first"}, tenantHdr(tenant)); r.code != http.StatusAccepted {
		t.Fatalf("first message = %d %s", r.code, r.raw)
	}
	waitFor(t, "the first message reached the child", func() bool { return q.proc.sentCount() == 1 })

	upload := h.doJSON("POST", q.path("/attachments"), admin, map[string]any{"media_type": "image/png", "data": pngB64}, tenantHdr(tenant))
	if upload.code != http.StatusCreated {
		t.Fatalf("upload attachment = %d %s", upload.code, upload.raw)
	}
	attID, _ := upload.body["id"].(string)

	// Reject unknown or duplicate attachment ids.
	if bad := h.doJSON("POST", q.path("/queue"), admin, map[string]any{"text": "bad", "attachments": []string{"att_" + model.NewID().String()}}, tenantHdr(tenant)); bad.code != http.StatusNotFound {
		t.Fatalf("unknown attachment id = %d %s, want 404", bad.code, bad.raw)
	}
	if dup := h.doJSON("POST", q.path("/queue"), admin, map[string]any{"text": "dup", "attachments": []string{attID, attID}}, tenantHdr(tenant)); dup.code != http.StatusBadRequest {
		t.Fatalf("duplicate attachment id = %d %s, want 400", dup.code, dup.raw)
	}

	// Queue with attachment.
	added := h.doJSON("POST", q.path("/queue"), admin, map[string]any{"text": "inspect this shot", "attachments": []string{attID}}, tenantHdr(tenant))
	if added.code != http.StatusCreated {
		t.Fatalf("queue add with attachment = %d %s", added.code, added.raw)
	}
	msgID, _ := added.body["id"].(string)
	atts, _ := added.body["attachments"].([]any)
	if len(atts) != 1 || atts[0].(map[string]any)["id"] != attID || atts[0].(map[string]any)["media_type"] != "image/png" {
		t.Fatalf("queued attachments = %s, want %s image/png", added.raw, attID)
	}

	// Editing text alone preserves attachments.
	edited := h.doJSON("PATCH", q.path("/queue/"+msgID), admin, map[string]any{"text": "inspect this screenshot"}, tenantHdr(tenant))
	if edited.code != http.StatusOK {
		t.Fatalf("queue edit = %d %s", edited.code, edited.raw)
	}
	editedAtts, _ := edited.body["attachments"].([]any)
	if len(editedAtts) != 1 || editedAtts[0].(map[string]any)["id"] != attID {
		t.Fatalf("edit lost attachments: %s", edited.raw)
	}

	// End the running turn: the queued message arrives with the image content block.
	q.endTurn(turnResultFrame)
	waitFor(t, "queued message with image reached the child", func() bool { return q.proc.sentCount() == 2 })
	waitFor(t, "queue emptied", func() bool {
		texts, _, _ := q.list(t, q.admin)
		return len(texts) == 0
	})
	q.proc.mu.Lock()
	rawLine := string(q.proc.sent[1])
	q.proc.mu.Unlock()
	var frame struct {
		Type    string `json:"type"`
		Message struct {
			Content []struct {
				Type   string `json:"type"`
				Text   string `json:"text"`
				Source *struct {
					MediaType string `json:"media_type"`
					Data      string `json:"data"`
				} `json:"source"`
			} `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal([]byte(rawLine), &frame); err != nil {
		t.Fatalf("parse child frame %s: %v", rawLine, err)
	}
	if frame.Type != "user" || len(frame.Message.Content) < 2 {
		t.Fatalf("expected user frame with image and text blocks, got %s", rawLine)
	}
	var gotText, gotImage bool
	for _, block := range frame.Message.Content {
		if block.Type == "text" && block.Text == "inspect this screenshot" {
			gotText = true
		}
		if block.Type == "image" && block.Source != nil && block.Source.MediaType == "image/png" && block.Source.Data == pngB64 {
			gotImage = true
		}
	}
	if !gotText || !gotImage {
		t.Fatalf("child frame missing text (%v) or image (%v): %s", gotText, gotImage, rawLine)
	}
}

// Who may message a session is unchanged: a reader who may not write cannot queue (and,
// not having started the session, is told what its read tells: 404), and another
// organization cannot see the queue at all.
func TestTheQueueFollowsTheSessionsOwnAccessRules(t *testing.T) {
	q := newQueueRun(t)
	q.add(t, "mine")
	viewer := q.h.viewerToken(q.admin, q.tenant, "v@queue.io")
	if r := q.h.doJSON("POST", q.path("/queue"), viewer, map[string]any{"text": "x"}, tenantHdr(q.tenant)); r.code != http.StatusNotFound {
		t.Fatalf("a viewer queueing = %d %s, want 404", r.code, r.raw)
	}
	other := q.h.createOrg(q.admin, "globex")
	if r := q.h.do("GET", q.path("/queue"), q.admin, tenantHdr(other)); r.code != http.StatusNotFound {
		t.Fatalf("another organization reading the queue = %d %s, want 404", r.code, r.raw)
	}
}

// A queued follow-up must re-check that the queuing user still holds write permission on
// the session and workspace at dispatch time. If access is revoked between enqueue and
// turn completion, the queued item is canceled and audited rather than sent to the tool.
func TestRunQueue_RevokedWriteAuthorizationBlocksDispatch(t *testing.T) {
	launchAs := func(t *testing.T, h *harness, admin, caller, callerID string, tenant model.TenantID, wsName, runName string) (string, string) {
		t.Helper()
		wr := h.doJSON("POST", "/v1/m/sessions/workspaces", admin, map[string]any{
			"root_path": t.TempDir(), "name": wsName, "mount_mode": "rw",
		}, tenantHdr(tenant))
		if wr.code != http.StatusCreated {
			t.Fatalf("create workspace = %d %s", wr.code, wr.raw)
		}
		wsRef, _ := wr.body["workspace_ref"].(string)
		profileRef := ownRuntimeTestProfileRef(t, h.m, tenant)
		setProfileOwner(t, h.m, tenant, profileRef, callerID)
		r := h.doJSON("POST", "/v1/m/sessions/runs", caller, map[string]any{
			"workspace_ref":        wsRef,
			"provider_profile_ref": profileRef,
			"isolation":            "native",
			"permission_mode":      "default",
			"transport":            "stream-json",
			"name":                 runName,
		}, tenantHdr(tenant))
		if r.code != http.StatusCreated {
			t.Fatalf("create run = %d %s", r.code, r.raw)
		}
		ref, _ := r.body["run_ref"].(string)
		if ref == "" {
			t.Fatalf("run_ref missing: %s", r.raw)
		}
		return ref, wsRef
	}

	waitCanceledAndAudited := func(t *testing.T, h *harness, tenant model.TenantID, ref, queueID, what string) {
		t.Helper()
		ctx := context.Background()
		waitFor(t, what, func() bool {
			var remaining int
			var auditFound bool
			_ = h.m.Data.View(ctx, tenant, func(sc store.Scope) error {
				rows, err := queueRows(ctx, sc, ref)
				if err != nil {
					return err
				}
				remaining = len(rows)
				cw, ok := sc.Audit().(store.CanonicalWalker)
				if !ok {
					return nil
				}
				return cw.WalkCanonical(ctx, 0, func(ev model.AuditEvent, raw string, _ []byte) error {
					if ev.Action != "sessions.run.queue_dispatch_denied" {
						return nil
					}
					var meta map[string]any
					if err := json.Unmarshal([]byte(raw), &meta); err != nil {
						return nil
					}
					if meta["queue_id"] == queueID && meta["run_ref"] == ref && meta["reason"] != "" {
						auditFound = true
					}
					return nil
				})
			})
			return remaining == 0 && auditFound
		})
	}

	t.Run("role downgraded to viewer before turn ends", func(t *testing.T) {
		h, fr, admin, tenant := attachHTTPHarness(t)
		fr.initSID = "queue-revoke-role"
		// Create an editor who starts a session and enqueues a follow-up.
		created := h.doJSON("POST", "/v1/users", admin, map[string]any{
			"email": "editor@queue-revoke.test", "password": "userpass12",
			"tenant": tenant.String(), "role": auth.RoleEditor,
		}, nil)
		if created.code != http.StatusCreated {
			t.Fatalf("create editor = %d %s", created.code, created.raw)
		}
		editorID, _ := created.body["id"].(string)
		login := h.doJSON("POST", "/v1/auth/login", "", map[string]any{
			"email": "editor@queue-revoke.test", "password": "userpass12",
		}, nil)
		editor, _ := login.body["token"].(string)
		if login.code != http.StatusOK || editor == "" {
			t.Fatalf("login editor = %d %s", login.code, login.raw)
		}

		ref, _ := launchAs(t, h, admin, editor, editorID, tenant, "ws-role-revoke", "queue-revoke")
		proc := fr.lastProc()
		path := "/v1/m/sessions/runs/" + ref
		if r := h.doJSON("POST", path+"/input", editor, map[string]any{"text": "first"}, tenantHdr(tenant)); r.code != http.StatusAccepted {
			t.Fatalf("first message = %d %s", r.code, r.raw)
		}
		waitFor(t, "first message reached child", func() bool { return proc.sentCount() == 1 })

		added := h.doJSON("POST", path+"/queue", editor, map[string]any{"text": "must-not-run"}, tenantHdr(tenant))
		if added.code != http.StatusCreated {
			t.Fatalf("enqueue = %d %s", added.code, added.raw)
		}
		queueID, _ := added.body["id"].(string)

		// Revoke write permission by demoting the queuing user to viewer before the turn ends.
		ctx := context.Background()
		if err := h.st.AuthMutate(ctx, func(sc store.AuthScope) error {
			rows, _, err := sc.Memberships().List(ctx, model.Query{
				Filters: []model.Filter{{Column: "user_id", Op: model.OpEq, Value: editorID}},
			})
			if err != nil {
				return err
			}
			for _, row := range rows {
				if row.TargetTenantID == tenant {
					row.Role = auth.RoleViewer
					_, err = sc.Memberships().Update(ctx, row)
					return err
				}
			}
			t.Fatalf("membership for %s not found", editorID)
			return nil
		}); err != nil {
			t.Fatalf("demote editor: %v", err)
		}

		// End the running turn so drainRunQueue attempts to dispatch the queued item.
		proc.out <- OutputFrame{Stream: streamStdout, Data: []byte(turnResultFrame)}

		// Wait for the queue item to be canceled and the denial audit event to be recorded.
		waitCanceledAndAudited(t, h, tenant, ref, queueID, "revoked queued item canceled and audited")

		// Verify the revoked message was NEVER sent to the child process.
		if got := proc.sentCount(); got != 1 {
			t.Fatalf("child received %d messages, want 1 (revoked queued follow-up must not execute)", got)
		}
		// Verify the live handle recorded the denial error.
		lr, ok := h.m.rt.getLive(tenant, ref)
		if !ok {
			t.Fatal("live run missing")
		}
		lr.mu.Lock()
		sendErr := lr.queueSendErr
		lr.mu.Unlock()
		if !strings.Contains(sendErr, "revoked") && !strings.Contains(sendErr, "write permission") {
			t.Fatalf("queue send error = %q, want revocation status", sendErr)
		}
	})

	t.Run("workspace disabled before turn ends", func(t *testing.T) {
		h, fr, admin, tenant := attachHTTPHarness(t)
		fr.initSID = "queue-revoke-ws"
		created := h.doJSON("POST", "/v1/users", admin, map[string]any{
			"email": "ws-editor@queue-revoke.test", "password": "userpass12",
			"tenant": tenant.String(), "role": auth.RoleEditor,
		}, nil)
		if created.code != http.StatusCreated {
			t.Fatalf("create editor = %d %s", created.code, created.raw)
		}
		editorID, _ := created.body["id"].(string)
		login := h.doJSON("POST", "/v1/auth/login", "", map[string]any{
			"email": "ws-editor@queue-revoke.test", "password": "userpass12",
		}, nil)
		editor, _ := login.body["token"].(string)
		if login.code != http.StatusOK || editor == "" {
			t.Fatalf("login editor = %d %s", login.code, login.raw)
		}

		ref, wsRef := launchAs(t, h, admin, editor, editorID, tenant, "ws-queue", "queue-ws-revoke")
		proc := fr.lastProc()
		path := "/v1/m/sessions/runs/" + ref
		if r := h.doJSON("POST", path+"/input", editor, map[string]any{"text": "first"}, tenantHdr(tenant)); r.code != http.StatusAccepted {
			t.Fatalf("first message = %d %s", r.code, r.raw)
		}
		waitFor(t, "first message reached child", func() bool { return proc.sentCount() == 1 })

		added := h.doJSON("POST", path+"/queue", editor, map[string]any{"text": "must-not-run-ws"}, tenantHdr(tenant))
		if added.code != http.StatusCreated {
			t.Fatalf("enqueue = %d %s", added.code, added.raw)
		}
		queueID, _ := added.body["id"].(string)

		// Disable the workspace before the turn completes.
		ctx := context.Background()
		if err := h.m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(workspaceKind)
			if err != nil {
				return err
			}
			wsRec, err := findWorkspaceRec(ctx, repo, wsRef)
			if err != nil {
				return err
			}
			wsRec[colWsState] = wsDisabled
			_, err = repo.Update(ctx, wsRec)
			return err
		}); err != nil {
			t.Fatalf("disable workspace: %v", err)
		}

		proc.out <- OutputFrame{Stream: streamStdout, Data: []byte(turnResultFrame)}

		waitCanceledAndAudited(t, h, tenant, ref, queueID, "disabled-workspace queued item canceled and audited")

		if got := proc.sentCount(); got != 1 {
			t.Fatalf("child received %d messages, want 1 (workspace-revoked follow-up must not execute)", got)
		}
		queueBody := h.do("GET", path+"/queue", editor, tenantHdr(tenant))
		if queueBody.code != http.StatusOK {
			t.Fatalf("GET queue = %d %s", queueBody.code, queueBody.raw)
		}
		if errMsg, _ := queueBody.body["error"].(string); !strings.Contains(errMsg, "workspace") {
			t.Fatalf("GET queue error = %q, want workspace denial message", errMsg)
		}
	})
}

type interceptScopedData struct {
	st          store.Store
	tenant      model.TenantID
	afterMutate func(sc store.Scope) error
}

func (d interceptScopedData) View(ctx context.Context, fn func(store.Scope) error) error {
	return d.st.View(ctx, d.tenant, fn)
}

func (d interceptScopedData) Mutate(ctx context.Context, fn func(store.Scope) error) error {
	return d.st.Mutate(ctx, d.tenant, func(sc store.Scope) error {
		if err := fn(sc); err != nil {
			return err
		}
		if d.afterMutate != nil {
			return d.afterMutate(sc)
		}
		return nil
	})
}

func (d interceptScopedData) Export(ctx context.Context, fn func(store.ExportScope) error) error {
	return d.st.Export(ctx, d.tenant, fn)
}

// TestQueuedPrincipalRememberedBeforeCommitAndForgottenOnRollback verifies that
// handleRunQueueAdd and handleRunQueueEdit record the queuing principal before the
// store transaction commits (so a concurrent drainRunQueue can never observe a
// committed row without its principal ref), that a rolled-back add forgets the
// principal, and that a rolled-back edit restores the previous committed principal.
func TestQueuedPrincipalRememberedBeforeCommitAndForgottenOnRollback(t *testing.T) {
	q := newQueueRun(t)
	q.h.m.rt.SteerOthers = func() error { return nil }

	authenticator := auth.NewAuthenticator(q.h.st, nil)
	authenticateUser := func(email string) (auth.Principal, auth.PrincipalRef) {
		t.Helper()
		token := q.h.userToken(q.admin, q.tenant, email, auth.RoleEditor)
		principal, err := authenticator.Authenticate(context.Background(), token)
		if err != nil {
			t.Fatalf("authenticate %s: %v", email, err)
		}
		ref, ok := principal.Ref()
		if !ok {
			t.Fatalf("%s principal.Ref() = false", email)
		}
		return principal, ref
	}
	addPrincipal, wantAddRef := authenticateUser("queue-add@example.test")
	editPrincipal, wantEditRef := authenticateUser("queue-edit@example.test")
	rollbackEditPrincipal, wantRollbackEditRef := authenticateUser("queue-edit-rollback@example.test")
	if wantAddRef == wantEditRef || wantEditRef == wantRollbackEditRef || wantAddRef == wantRollbackEditRef {
		t.Fatal("expected distinct authenticated principal refs")
	}

	// 1. handleRunQueueAdd records the principal inside the Mutate callback before commit.
	var createdID string
	var sawBeforeCommit bool
	addReq := httptest.NewRequest(http.MethodPost, q.path("/queue"), strings.NewReader(`{"text":"remember-before-commit"}`))
	addRoute := chi.NewRouteContext()
	addRoute.URLParams.Add("ref", q.ref)
	addReq = addReq.WithContext(context.WithValue(addReq.Context(), chi.RouteCtxKey, addRoute))
	addW := httptest.NewRecorder()
	q.h.m.handleRunQueueAdd(addW, addReq, api.ModuleContext{
		Principal: addPrincipal,
		Tenant:    q.tenant,
		Data: interceptScopedData{
			st:     q.h.st,
			tenant: q.tenant,
			afterMutate: func(sc store.Scope) error {
				rows, err := queueRows(context.Background(), sc, q.ref)
				if err != nil {
					return err
				}
				if len(rows) != 1 {
					t.Fatalf("expected 1 queued row inside tx, got %d", len(rows))
				}
				createdID = rows[0].String(model.ColID)
				gotRef, found := q.h.m.lookupQueuedPrincipal(createdID)
				sawBeforeCommit = found && gotRef == wantAddRef
				return nil
			},
		},
	})
	if addW.Code != http.StatusCreated {
		t.Fatalf("handleRunQueueAdd status = %d, want 201: %s", addW.Code, addW.Body.String())
	}
	if !sawBeforeCommit {
		t.Fatal("handleRunQueueAdd did not remember principal before transaction commit")
	}

	// 2. handleRunQueueAdd forgets the principal when the transaction rolls back.
	var rolledBackAddID string
	rbAddReq := httptest.NewRequest(http.MethodPost, q.path("/queue"), strings.NewReader(`{"text":"rollback-add"}`))
	rbAddRoute := chi.NewRouteContext()
	rbAddRoute.URLParams.Add("ref", q.ref)
	rbAddReq = rbAddReq.WithContext(context.WithValue(rbAddReq.Context(), chi.RouteCtxKey, rbAddRoute))
	rbAddW := httptest.NewRecorder()
	q.h.m.handleRunQueueAdd(rbAddW, rbAddReq, api.ModuleContext{
		Principal: addPrincipal,
		Tenant:    q.tenant,
		Data: interceptScopedData{
			st:     q.h.st,
			tenant: q.tenant,
			afterMutate: func(sc store.Scope) error {
				rows, err := queueRows(context.Background(), sc, q.ref)
				if err != nil {
					return err
				}
				for _, row := range rows {
					if id := row.String(model.ColID); id != createdID {
						rolledBackAddID = id
					}
				}
				if rolledBackAddID == "" {
					t.Fatal("failed to locate rolled-back queue row id inside tx")
				}
				if gotRef, found := q.h.m.lookupQueuedPrincipal(rolledBackAddID); !found || gotRef != wantAddRef {
					t.Fatal("expected add principal to be remembered before simulated add rollback")
				}
				return errors.New("simulated add commit failure")
			},
		},
	})
	if rbAddW.Code == http.StatusCreated {
		t.Fatalf("handleRunQueueAdd rollback unexpectedly succeeded: %d", rbAddW.Code)
	}
	if _, found := q.h.m.lookupQueuedPrincipal(rolledBackAddID); found {
		t.Fatal("handleRunQueueAdd leaked remembered principal after transaction rollback")
	}

	// 3. handleRunQueueEdit records the updated principal inside the Mutate callback before commit.
	var sawEditBeforeCommit bool
	editReq := httptest.NewRequest(http.MethodPatch, q.path("/queue/"+createdID), strings.NewReader(`{"text":"edited-before-commit"}`))
	editRoute := chi.NewRouteContext()
	editRoute.URLParams.Add("ref", q.ref)
	editRoute.URLParams.Add("id", createdID)
	editReq = editReq.WithContext(context.WithValue(editReq.Context(), chi.RouteCtxKey, editRoute))
	editW := httptest.NewRecorder()
	q.h.m.handleRunQueueEdit(editW, editReq, api.ModuleContext{
		Principal: editPrincipal,
		Tenant:    q.tenant,
		Data: interceptScopedData{
			st:     q.h.st,
			tenant: q.tenant,
			afterMutate: func(_ store.Scope) error {
				gotRef, found := q.h.m.lookupQueuedPrincipal(createdID)
				sawEditBeforeCommit = found && gotRef == wantEditRef
				return nil
			},
		},
	})
	if editW.Code != http.StatusOK {
		t.Fatalf("handleRunQueueEdit status = %d, want 200: %s", editW.Code, editW.Body.String())
	}
	if !sawEditBeforeCommit {
		t.Fatal("handleRunQueueEdit did not remember principal before transaction commit")
	}

	// 4. handleRunQueueEdit restores the previous committed principal when the transaction rolls back.
	rbEditReq := httptest.NewRequest(http.MethodPatch, q.path("/queue/"+createdID), strings.NewReader(`{"text":"rollback-edit"}`))
	rbEditRoute := chi.NewRouteContext()
	rbEditRoute.URLParams.Add("ref", q.ref)
	rbEditRoute.URLParams.Add("id", createdID)
	rbEditReq = rbEditReq.WithContext(context.WithValue(rbEditReq.Context(), chi.RouteCtxKey, rbEditRoute))
	rbEditW := httptest.NewRecorder()
	q.h.m.handleRunQueueEdit(rbEditW, rbEditReq, api.ModuleContext{
		Principal: rollbackEditPrincipal,
		Tenant:    q.tenant,
		Data: interceptScopedData{
			st:     q.h.st,
			tenant: q.tenant,
			afterMutate: func(_ store.Scope) error {
				gotRef, found := q.h.m.lookupQueuedPrincipal(createdID)
				if !found || gotRef != wantRollbackEditRef {
					t.Fatal("expected rollbackEditPrincipal to be remembered before simulated edit rollback")
				}
				return errors.New("simulated edit commit failure")
			},
		},
	})
	if rbEditW.Code == http.StatusOK {
		t.Fatalf("handleRunQueueEdit rollback unexpectedly succeeded: %d", rbEditW.Code)
	}
	gotRef, found := q.h.m.lookupQueuedPrincipal(createdID)
	if !found {
		t.Fatal("handleRunQueueEdit deleted previous committed principal after transaction rollback")
	}
	if gotRef != wantEditRef {
		t.Fatal("handleRunQueueEdit did not restore previous committed principal after transaction rollback")
	}
}
