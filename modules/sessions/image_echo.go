// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"sync"
)

// A tool that is sent an image echoes the whole message back, image included: Claude
// Code re-emits the user message with its base64 (--replay-user-messages, measured on
// 2.1.299 with a stub API) and Codex reports it as a userMessage item with a data URL.
// Carried through the output stream, that echo would
//   - lose its text when it is over the one-line limit (maxOutputLine: the pump
//     leaves any longer line out, oversize_frame.go), and
//   - push the image into the ring, the recorder and every attach client, which keep
//     frames and not files.
//
// So the engine does not carry it. The pump replaces an over-long echo with
// imageEchoOversize (it cannot read more than its limit), and the bridge replaces
// either form with one compact frame that names the stored attachments instead of
// holding them; the console shows the thumbnail from the attachment route.
//
// The turns waiting for their echo are kept in the order they were sent, and the tool
// echoes in that order. A turn the tool refused is dropped by the sender. When a
// message the tool accepted fails before being echoed, matching the incoming echo by
// its replay uuid (Claude) or message text and Codex item id skips stale un-echoed
// turns so the next echo keeps its own images instead of inheriting the failed turn's.
type imageEcho struct {
	mu      sync.Mutex
	pending []*imageTurn
	// item is the turn a Codex userMessage item has taken: the item is reported twice
	// (started, completed), and both reports are one message. itemID records the
	// Codex item id when present so a later turn never inherits an uncompleted item.
	item   *imageTurn
	itemID string
}

type imageTurn struct {
	text, inputID string
	images        []attachmentRef
}

// The two shapes of the echo. Claude Code writes the message it was sent, and the
// engine always puts the images first, so the echo opens with an image block. A
// tool_result that holds a screenshot also begins `{"type":"user"` but never with an
// image block, so it is not mistaken for an echo. Codex reports the message as a
// userMessage item of an item/started and an item/completed notification; a
// thread/read response, which also lists userMessage items, is not a notification.
var (
	claudeEchoHead     = []byte(`{"type":"user","message":{"role":"user","content":[{"type":"image"`)
	codexStartedHead   = []byte(`{"method":"item/started"`)
	codexCompletedHead = []byte(`{"method":"item/completed"`)
)

// imageEchoOversize is what the pump leaves in place of an echo it may not carry.
var imageEchoOversize = []byte(`{"type":"user","isReplay":true,"olivares_oversize":"image"}`)

// Codex's two reports, as the pump leaves them when they are over the limit.
var (
	codexStartedOversize   = []byte(`{"method":"item/started","params":{"olivares_oversize":"image"}}`)
	codexCompletedOversize = []byte(`{"method":"item/completed","params":{"olivares_oversize":"image"}}`)
)

func isCodexImageItem(head []byte) bool {
	return bytes.Contains(head, []byte(`"userMessage"`)) && bytes.Contains(head, []byte(";base64,"))
}

// oversizedImageEcho recognizes, from the first bytes of a line over the limit, the
// echo of a message that carried an image. Any other over-long line gets the
// generic compact frame (oversize_frame.go).
func oversizedImageEcho(prefix []byte) []byte {
	head := prefix[:min(len(prefix), 4<<10)]
	switch {
	case bytes.HasPrefix(head, claudeEchoHead):
		return imageEchoOversize
	case bytes.HasPrefix(head, codexStartedHead) && isCodexImageItem(head):
		return codexStartedOversize
	case bytes.HasPrefix(head, codexCompletedHead) && isCodexImageItem(head):
		return codexCompletedOversize
	}
	return nil
}

// queue notes a message with images that is about to be written to the tool, and the
// input id its echo carries ("" for none).
func (e *imageEcho) queue(text, inputID string, images []turnImage) *imageTurn {
	t := &imageTurn{text: text, inputID: inputID}
	for _, img := range images {
		t.images = append(t.images, img.ref())
	}
	e.mu.Lock()
	e.pending = append(e.pending, t)
	e.mu.Unlock()
	return t
}

// drop forgets a turn the tool did not accept. A write whose outcome is unknown is
// dropped too: if the tool did take it, only that one message shows its echo as the
// tool wrote it, where a turn kept for an echo that never comes would give every later
// message the wrong pictures.
func (e *imageEcho) drop(t *imageTurn) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.item == t {
		e.item = nil
		e.itemID = ""
	}
	for i, q := range e.pending {
		if q == t {
			copy(e.pending[i:], e.pending[i+1:])
			e.pending[len(e.pending)-1] = nil
			e.pending = e.pending[:len(e.pending)-1]
			if len(e.pending) == 0 {
				e.pending = nil
			}
			return
		}
	}
}

// replace decides what the stream gets for one tool frame. handled is false for any
// frame that is not the echo of a message with an image, and for an echo with no turn
// waiting: it passes as the tool wrote it. A handled frame is replaced by compact, or
// by nothing (compact nil) when it is the first of Codex's two reports of the message.
func (e *imageEcho) replace(frame []byte) (compact []byte, handled bool) {
	// Every stdout frame of every run passes here; almost none has an image turn waiting.
	e.mu.Lock()
	idle := len(e.pending) == 0 && e.item == nil
	e.mu.Unlock()
	if idle {
		return nil, false
	}
	var started, completed, isCodex bool
	switch {
	case bytes.HasPrefix(frame, claudeEchoHead) ||
		(bytes.HasPrefix(frame, []byte(`{"type":"user"`)) && bytes.Contains(frame, []byte(`"olivares_oversize":"image"`))):
		completed = true
	case bytes.HasPrefix(frame, codexStartedHead):
		isCodex = true
		started = isCodexImageItem(frame) || bytes.Contains(frame, []byte(`"olivares_oversize":"image"`))
	case bytes.HasPrefix(frame, codexCompletedHead):
		isCodex = true
		completed = isCodexImageItem(frame) || bytes.Contains(frame, []byte(`"olivares_oversize":"image"`))
	}
	if !started && !completed {
		return nil, false
	}
	uuid, itemID, text, hasText := parseImageEchoMeta(frame, isCodex)
	e.mu.Lock()
	defer e.mu.Unlock()
	if started {
		if e.item != nil {
			if itemID != "" && e.itemID == itemID {
				return nil, true
			}
			// A new item/started arrived before the prior item completed; if a
			// newer pending turn is waiting, discard the abandoned item so the
			// next turn does not inherit the failed turn's images.
			if len(e.pending) == 0 {
				return nil, true
			}
			e.item = nil
			e.itemID = ""
		}
		t, ok := e.popPendingLocked(uuid, text, hasText)
		if !ok {
			return nil, false
		}
		e.item = t
		e.itemID = itemID
		return nil, true
	}
	if e.item != nil && len(e.pending) > 0 {
		itemMismatch := itemID != "" && e.itemID != "" && itemID != e.itemID
		textMismatch := hasText && strings.TrimSpace(text) != strings.TrimSpace(e.item.text) && e.hasTextMatchLocked(text)
		if itemMismatch || textMismatch {
			e.item = nil
			e.itemID = ""
		}
	}
	t := e.item
	if t == nil {
		var ok bool
		t, ok = e.popPendingLocked(uuid, text, hasText)
		if !ok {
			return nil, false
		}
	}
	e.item = nil
	e.itemID = ""
	return compactImageEcho(t), true
}

func (e *imageEcho) hasTextMatchLocked(text string) bool {
	want := strings.TrimSpace(text)
	for _, q := range e.pending {
		if strings.TrimSpace(q.text) == want {
			return true
		}
	}
	return false
}

// popPendingLocked selects the waiting turn for an incoming echo and drops any
// earlier un-echoed turns that preceded a matched turn so failed turns never
// misattribute their images to subsequent messages.
func (e *imageEcho) popPendingLocked(uuid, text string, hasText bool) (*imageTurn, bool) {
	if len(e.pending) == 0 {
		return nil, false
	}
	idx := -1
	if uuid != "" {
		for i, q := range e.pending {
			if q.inputID == uuid {
				idx = i
				break
			}
		}
	}
	if idx < 0 && hasText {
		want := strings.TrimSpace(text)
		for i, q := range e.pending {
			if strings.TrimSpace(q.text) == want {
				idx = i
				break
			}
		}
	}
	if idx < 0 {
		idx = 0
	}
	t := e.pending[idx]
	clear(e.pending[:idx+1])
	e.pending = e.pending[idx+1:]
	if len(e.pending) == 0 {
		e.pending = nil
	}
	return t, true
}

func parseImageEchoMeta(frame []byte, isCodex bool) (uuid, itemID, text string, hasText bool) {
	if !isCodex {
		var msg struct {
			UUID    string `json:"uuid"`
			Message struct {
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(frame, &msg) != nil {
			return "", "", "", false
		}
		var b strings.Builder
		for _, c := range msg.Message.Content {
			if c.Type == "text" {
				b.WriteString(c.Text)
				hasText = true
			}
		}
		return msg.UUID, "", b.String(), hasText
	}
	var msg struct {
		Params struct {
			Item struct {
				ID      string `json:"id"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"item"`
		} `json:"params"`
	}
	if json.Unmarshal(frame, &msg) != nil {
		return "", "", "", false
	}
	var b strings.Builder
	for _, c := range msg.Params.Item.Content {
		if c.Type == "text" || c.Type == "input_text" {
			b.WriteString(c.Text)
			hasText = true
		}
	}
	return "", msg.Params.Item.ID, b.String(), hasText
}

// compactImageEcho is the user message as the console reads one, with the images by
// reference.
func compactImageEcho(t *imageTurn) []byte {
	content := []map[string]string{}
	if t.text != "" {
		content = append(content, map[string]string{"type": "text", "text": t.text})
	}
	frame := map[string]any{
		"type":        "user",
		"isReplay":    true,
		"message":     map[string]any{"role": "user", "content": content},
		"attachments": slices.Clone(t.images),
	}
	if t.inputID != "" {
		frame["input_id"] = t.inputID
	}
	b, err := json.Marshal(frame)
	if err != nil {
		return imageEchoOversize
	}
	return b
}
