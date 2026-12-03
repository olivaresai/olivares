// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// addCommand queues text under a command id and answers the raw reply.
func (q queueRun) addCommand(token, text, id string) resp {
	return q.h.doJSON("POST", q.path("/queue"), token, map[string]any{"text": text, "command_id": id}, tenantHdr(q.tenant))
}

// A retried queue post carries the same command_id: the message is queued once, sent
// once, and every retry gets the first receipt, also after the message became a turn.
func TestAQueuedMessageRetriedWithItsCommandIDIsQueuedAndSentOnce(t *testing.T) {
	q := newQueueRun(t)
	id := model.NewID().String()

	first := q.addCommand(q.admin, "one", id)
	if first.code != http.StatusCreated {
		t.Fatalf("queue with a command_id = %d %s", first.code, first.raw)
	}
	if retry := q.addCommand(q.admin, "one", id); retry.code != http.StatusCreated || retry.raw != first.raw {
		t.Fatalf("retry = %d %s, want the first receipt %s", retry.code, retry.raw, first.raw)
	}
	if texts, _, _ := q.list(t, q.admin); !equalTexts(texts, []string{"one"}) {
		t.Fatalf("queue = %v, want the message once", texts)
	}

	q.endTurn(turnResultFrame)
	waitFor(t, "the queued message reached the child", func() bool { return q.proc.sentCount() == 2 })
	waitFor(t, "the sent message left the queue", func() bool {
		texts, _, _ := q.list(t, q.admin)
		return len(texts) == 0
	})
	if late := q.addCommand(q.admin, "one", id); late.code != http.StatusCreated || late.raw != first.raw {
		t.Fatalf("retry after the message became a turn = %d %s, want the first receipt %s", late.code, late.raw, first.raw)
	}
	if texts, _, _ := q.list(t, q.admin); len(texts) != 0 {
		t.Fatalf("queue after a late retry = %v, want no second item", texts)
	}
	if got := q.sentTexts(t); !equalTexts(got, []string{"first", "one"}) {
		t.Fatalf("the tool was given %v, want the queued message once", got)
	}
}

// An edit changes the text a queued message will send, not the receipt of the post that
// queued it: a retry of that post gets the first receipt, before and after the edited
// message is sent, and the tool is given the edited text once.
func TestAQueueRetryAfterAnEditAnswersTheFirstReceipt(t *testing.T) {
	q := newQueueRun(t)
	id := model.NewID().String()

	first := q.addCommand(q.admin, "one", id)
	if first.code != http.StatusCreated {
		t.Fatalf("queue with a command_id = %d %s", first.code, first.raw)
	}
	item, _ := first.body["id"].(string)
	if r := q.h.doJSON("PATCH", q.path("/queue/"+item), q.admin, map[string]any{"text": "two"}, tenantHdr(q.tenant)); r.code != http.StatusOK || r.body["text"] != "two" {
		t.Fatalf("edit = %d %s", r.code, r.raw)
	}
	if retry := q.addCommand(q.admin, "one", id); retry.code != http.StatusCreated || retry.raw != first.raw {
		t.Fatalf("retry after an edit = %d %s, want the first receipt %s", retry.code, retry.raw, first.raw)
	}
	if texts, _, _ := q.list(t, q.admin); !equalTexts(texts, []string{"two"}) {
		t.Fatalf("queue = %v, want the edited message once", texts)
	}

	q.endTurn(turnResultFrame)
	waitFor(t, "the edited message reached the child", func() bool { return q.proc.sentCount() == 2 })
	waitFor(t, "the sent message left the queue", func() bool {
		texts, _, _ := q.list(t, q.admin)
		return len(texts) == 0
	})
	if late := q.addCommand(q.admin, "one", id); late.code != http.StatusCreated || late.raw != first.raw {
		t.Fatalf("retry after the edited message was sent = %d %s, want the first receipt %s", late.code, late.raw, first.raw)
	}
	if got := q.sentTexts(t); !equalTexts(got, []string{"first", "two"}) {
		t.Fatalf("the tool was given %v, want the edited message once", got)
	}
}

// The same command_id with another text is a conflict, and queues nothing.
func TestAQueueCommandIDReusedForAnotherTextIsAConflict(t *testing.T) {
	q := newQueueRun(t)
	id := model.NewID().String()

	if first := q.addCommand(q.admin, "one", id); first.code != http.StatusCreated {
		t.Fatalf("queue with a command_id = %d %s", first.code, first.raw)
	}
	if other := q.addCommand(q.admin, "two", id); other.code != http.StatusConflict {
		t.Fatalf("same command_id, other text = %d %s, want 409", other.code, other.raw)
	}
	if texts, _, _ := q.list(t, q.admin); !equalTexts(texts, []string{"one"}) {
		t.Fatalf("queue = %v, want only the first message", texts)
	}
}

// The dedupe is per person: another person who queues under the same command_id on the
// same session gets their own message, and neither receives nor suppresses the other's.
func TestAQueueCommandIDOfAnotherPersonCannotSuppressAMessage(t *testing.T) {
	q := newQueueRun(t)
	q.h.m.rt.SteerOthers = steerOthersLicensed
	colleague := q.h.userToken(q.admin, q.tenant, "colleague@queue.io", "admin")
	id := model.NewID().String()

	theirs := q.addCommand(colleague, "one", id)
	if theirs.code != http.StatusCreated {
		t.Fatalf("colleague's queue = %d %s", theirs.code, theirs.raw)
	}
	mine := q.addCommand(q.admin, "one", id)
	if mine.code != http.StatusCreated || mine.body["id"] == theirs.body["id"] {
		t.Fatalf("launcher's queue with the colleague's id = %d %s, want a message of its own (colleague's %s)", mine.code, mine.raw, theirs.raw)
	}
	if texts, _, _ := q.list(t, q.admin); !equalTexts(texts, []string{"one", "one"}) {
		t.Fatalf("queue = %v, want both people's messages", texts)
	}
}

// The queue row hands its command to the turn it becomes: the turn row carries it, so
// the same person's same id on the session's input is that command reused.
func TestTheTurnAQueuedMessageBecomesCarriesItsCommandID(t *testing.T) {
	q := newQueueRun(t)
	id := model.NewID().String()

	if r := q.addCommand(q.admin, "one", id); r.code != http.StatusCreated {
		t.Fatalf("queue with a command_id = %d %s", r.code, r.raw)
	}
	q.endTurn(turnResultFrame)
	waitFor(t, "the queued message became a turn", func() bool { return lastTurnOf(t, q.h.m, q.tenant, q.ref).Ordinal == 2 })
	if turn := lastTurnOf(t, q.h.m, q.tenant, q.ref); turn.CommandID == nil {
		t.Fatalf("the turn of the queued message = %+v, want it to carry the message's command_id", turn)
	}
	if r := q.h.doJSON("POST", q.path("/input"), q.admin, map[string]any{"text": "one", "command_id": id}, tenantHdr(q.tenant)); r.code != http.StatusConflict {
		t.Fatalf("the queued message's command_id on the input = %d %s, want 409", r.code, r.raw)
	}
}
