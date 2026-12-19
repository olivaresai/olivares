// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/json"
	"strings"
	"testing"
)

func decodeCompactEcho(t *testing.T, raw []byte) (text, inputID string, attachmentIDs []string) {
	t.Helper()
	var frame struct {
		InputID string `json:"input_id"`
		Message struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"message"`
		Attachments []attachmentRef `json:"attachments"`
	}
	if err := json.Unmarshal(raw, &frame); err != nil {
		t.Fatalf("unmarshal compact echo %s: %v", raw, err)
	}
	for _, c := range frame.Message.Content {
		if c.Type == "text" {
			text += c.Text
		}
	}
	for _, a := range frame.Attachments {
		attachmentIDs = append(attachmentIDs, a.ID)
	}
	return text, frame.InputID, attachmentIDs
}

// When Claude accepts turn 1 and fails before replaying it, turn 2's replay carries
// turn 2's uuid and must receive turn 2's images (discarding the stale turn 1).
func TestImageEcho_ClaudeFailedTurnDoesNotMisattributeNextTurnByUUID(t *testing.T) {
	t.Parallel()

	var e imageEcho
	e.queue("failed turn 1", "in-1", []turnImage{{ID: "att_failed_1", MediaType: "image/png"}})
	e.queue("failed turn 2", "in-2", []turnImage{{ID: "att_failed_2", MediaType: "image/png"}})
	e.queue("succeeded turn 3", "in-3", []turnImage{{ID: "att_ok_3", MediaType: "image/webp"}})
	e.queue("succeeded turn 4", "in-4", []turnImage{{ID: "att_ok_4", MediaType: "image/jpeg"}})

	// Tool never echoed turns 1 or 2; now echoes turn 3 with uuid="in-3".
	echo3 := []byte(`{"type":"user","message":{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/webp","data":"AAAA"}},{"type":"text","text":"succeeded turn 3"}]},"uuid":"in-3","isReplay":true}`)
	compact3, handled := e.replace(echo3)
	if !handled {
		t.Fatal("turn 3 echo was not handled")
	}
	text, inputID, ids := decodeCompactEcho(t, compact3)
	if text != "succeeded turn 3" || inputID != "in-3" || len(ids) != 1 || ids[0] != "att_ok_3" {
		t.Fatalf("turn 3 compact = text:%q input_id:%q ids:%v, want succeeded turn 3 / in-3 / [att_ok_3]", text, inputID, ids)
	}

	// Next echo for turn 4 matches turn 4 and leaves pending empty.
	echo4 := []byte(`{"type":"user","message":{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"BBBB"}},{"type":"text","text":"succeeded turn 4"}]},"uuid":"in-4","isReplay":true}`)
	compact4, handled := e.replace(echo4)
	if !handled {
		t.Fatal("turn 4 echo was not handled")
	}
	text, inputID, ids = decodeCompactEcho(t, compact4)
	if text != "succeeded turn 4" || inputID != "in-4" || len(ids) != 1 || ids[0] != "att_ok_4" {
		t.Fatalf("turn 4 compact = text:%q input_id:%q ids:%v, want succeeded turn 4 / in-4 / [att_ok_4]", text, inputID, ids)
	}
	if len(e.pending) != 0 {
		t.Fatalf("pending = %d after matching all echoes, want 0", len(e.pending))
	}
}

// When a replay omits or rewrites uuid, matching on message text still skips a
// failed un-echoed turn and attributes the right images.
func TestImageEcho_FallbackTextMatchSkipsFailedTurn(t *testing.T) {
	t.Parallel()

	var e imageEcho
	e.queue("first failed", "in-1", []turnImage{{ID: "att_1", MediaType: "image/png"}})
	e.queue("second ok", "in-2", []turnImage{{ID: "att_2", MediaType: "image/png"}})

	echo := []byte(`{"type":"user","message":{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAAA"}},{"type":"text","text":"second ok"}]},"uuid":"rewritten-uuid","isReplay":true}`)
	compact, handled := e.replace(echo)
	if !handled {
		t.Fatal("echo was not handled")
	}
	text, inputID, ids := decodeCompactEcho(t, compact)
	if text != "second ok" || inputID != "in-2" || len(ids) != 1 || ids[0] != "att_2" {
		t.Fatalf("compact = text:%q input_id:%q ids:%v, want second ok / in-2 / [att_2]", text, inputID, ids)
	}
	if len(e.pending) != 0 {
		t.Fatalf("pending = %d, want 0", len(e.pending))
	}
}

// Codex turn 1 emits item/started then fails before item/completed; turn 2 emits
// item/started and item/completed and must receive turn 2's images.
func TestImageEcho_CodexAbandonedStartedTurnDoesNotPoisonNextTurn(t *testing.T) {
	t.Parallel()

	var e imageEcho
	e.queue("codex first", "cx-1", []turnImage{{ID: "att_cx1", MediaType: "image/png"}})
	e.queue("codex second", "cx-2", []turnImage{{ID: "att_cx2", MediaType: "image/webp"}})

	started1 := []byte(`{"method":"item/started","params":{"item":{"id":"item_1","type":"userMessage","content":[{"type":"image","url":"data:image/png;base64,AAAA"},{"type":"text","text":"codex first"}]}}}`)
	if got, handled := e.replace(started1); !handled || got != nil {
		t.Fatalf("started1 = %q handled=%v, want nil, true", got, handled)
	}

	// Turn 1 never completes. Turn 2 starts and completes.
	started2 := []byte(`{"method":"item/started","params":{"item":{"id":"item_2","type":"userMessage","content":[{"type":"image","url":"data:image/webp;base64,BBBB"},{"type":"text","text":"codex second"}]}}}`)
	if got, handled := e.replace(started2); !handled || got != nil {
		t.Fatalf("started2 = %q handled=%v, want nil, true", got, handled)
	}

	completed2 := []byte(`{"method":"item/completed","params":{"item":{"id":"item_2","type":"userMessage","content":[{"type":"image","url":"data:image/webp;base64,BBBB"},{"type":"text","text":"codex second"}]}}}`)
	compact, handled := e.replace(completed2)
	if !handled {
		t.Fatal("completed2 was not handled")
	}
	text, inputID, ids := decodeCompactEcho(t, compact)
	if text != "codex second" || inputID != "cx-2" || len(ids) != 1 || ids[0] != "att_cx2" {
		t.Fatalf("completed2 compact = text:%q input_id:%q ids:%v, want codex second / cx-2 / [att_cx2]", text, inputID, ids)
	}
	if strings.Contains(string(compact), "att_cx1") {
		t.Fatalf("abandoned turn 1 image leaked into turn 2 compact frame: %s", compact)
	}
	if e.item != nil || len(e.pending) != 0 {
		t.Fatalf("state not clean after completed2: item=%v pending=%d", e.item, len(e.pending))
	}
}

// Codex turn 1 emits item/started (item_1), then turn 2 jumps straight to
// item/completed (item_2): item.id mismatch discards stale item_1 and selects turn 2.
func TestImageEcho_CodexCompletedItemIDMismatchRecoversToPendingTurn(t *testing.T) {
	t.Parallel()

	var e imageEcho
	e.queue("first", "cx-1", []turnImage{{ID: "att_1", MediaType: "image/png"}})
	e.queue("second", "cx-2", []turnImage{{ID: "att_2", MediaType: "image/png"}})

	started1 := []byte(`{"method":"item/started","params":{"item":{"id":"item_1","type":"userMessage","content":[{"type":"image","url":"data:image/png;base64,AAAA"}]}}}`)
	if got, handled := e.replace(started1); !handled || got != nil {
		t.Fatalf("started1 = %q handled=%v, want nil, true", got, handled)
	}

	completed2 := []byte(`{"method":"item/completed","params":{"item":{"id":"item_2","type":"userMessage","content":[{"type":"image","url":"data:image/png;base64,BBBB"}]}}}`)
	compact, handled := e.replace(completed2)
	if !handled {
		t.Fatal("completed2 was not handled")
	}
	text, inputID, ids := decodeCompactEcho(t, compact)
	if text != "second" || inputID != "cx-2" || len(ids) != 1 || ids[0] != "att_2" {
		t.Fatalf("completed2 = text:%q input_id:%q ids:%v, want second / cx-2 / [att_2]", text, inputID, ids)
	}
}

func TestImageEcho_DropClearsActiveItemAndDoesNotAliasInputSlice(t *testing.T) {
	t.Parallel()

	var e imageEcho
	imgs := []turnImage{{ID: "att_a", MediaType: "image/png"}}
	turn := e.queue("hello", "id-1", imgs)
	// Mutating caller slice after queue must not affect queued turn.
	imgs[0].ID = "att_mutated"

	started := []byte(`{"method":"item/started","params":{"item":{"id":"item_1","type":"userMessage","content":[{"type":"image","url":"data:image/png;base64,AAAA"}]}}}`)
	if got, handled := e.replace(started); !handled || got != nil {
		t.Fatalf("started = %q handled=%v, want nil, true", got, handled)
	}
	if e.item != turn {
		t.Fatal("expected active item to be turn")
	}
	e.drop(turn)
	if e.item != nil || e.itemID != "" {
		t.Fatalf("drop did not clear active item: item=%v itemID=%q", e.item, e.itemID)
	}
	if turn.images[0].ID != "att_a" {
		t.Fatalf("queued turn aliased caller slice: got %q", turn.images[0].ID)
	}
}
