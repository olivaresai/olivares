// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// ACP sessions (OpenCode, Gemini CLI, Grok Build, Cursor CLI, ACP Registry agents) do not
// store native Claude/Codex JSONL transcripts on disk, so activitySource answers 422 for
// them. Their conversation already flows through the engine's redacted live output ring as
// ACP session/update notifications (user_message_chunk and agent_message_chunk), and for a
// stopped OpenCode session through openCodeHistory. Cross-session agent delegation
// (agentSummary, olivares_session_read view=messages, olivares_session_search in_messages)
// falls back to those frames so a parent session on any tool can receive summaries from
// and read messages of children running on ACP tools.

// activityTranscriptPartial marks an ACP live-ring messages read whose head has evicted
// earlier frames of the current generation, so message positions and totals are partial.
const activityTranscriptPartial = "partial"

func acpMessagesDriver(driver string) bool {
	return driver == providerDriverOpenCode || driver == providerDriverGrok ||
		driver == providerDriverGemini || driver == providerDriverCursor ||
		acpGenericDriver(driver)
}

type acpMessageLine struct {
	data []byte
	at   string
}

// parseACPMessageLines folds ACP session/update frames (user_message_chunk and
// agent_message_chunk) into ordered conversation messages. Consecutive chunks of the same
// role and messageId are coalesced; tool calls and thought updates end an open message so
// the final post-tool assistant reply stands as the latest message for agentSummary.
func parseACPMessageLines(lines []acpMessageLine, redact *secretRedactor) []scannedMessage {
	var out []scannedMessage
	var curRole, curMsgID, curAt string
	var buf strings.Builder
	flush := func() {
		if curRole == "" {
			return
		}
		text := buf.String()
		if redact != nil {
			text = string(redact.apply([]byte(text)))
		}
		text = strings.TrimSpace(text)
		if text != "" {
			out = append(out, scannedMessage{
				id:   len(out) + 1,
				role: curRole,
				text: text,
				at:   curAt,
			})
		}
		curRole, curMsgID, curAt = "", "", ""
		buf.Reset()
	}

	for _, line := range lines {
		var f struct {
			Method string `json:"method"`
			Params struct {
				Update struct {
					SessionUpdate string `json:"sessionUpdate"`
					MessageID     string `json:"messageId"`
					Content       struct {
						Type string `json:"type"`
						Text string `json:"text"`
					} `json:"content"`
				} `json:"update"`
			} `json:"params"`
		}
		if json.Unmarshal(line.data, &f) != nil || f.Method != "session/update" {
			continue
		}
		u := f.Params.Update
		if acpBookkeeping[u.SessionUpdate] {
			continue
		}
		var role string
		switch u.SessionUpdate {
		case "user_message_chunk":
			role = messageRoleUser
		case "agent_message_chunk":
			role = messageRoleAssistant
		default:
			// Tool calls, plans and thought chunks separate pre-tool commentary from the
			// final assistant reply.
			flush()
			continue
		}
		if u.Content.Type != "text" || u.Content.Text == "" {
			continue
		}
		if curRole != "" && (curRole != role || (u.MessageID != "" && curMsgID != "" && u.MessageID != curMsgID)) {
			flush()
		}
		if curRole == "" {
			curRole = role
			curMsgID = u.MessageID
			curAt = line.at
		} else if curMsgID == "" && u.MessageID != "" {
			curMsgID = u.MessageID
		}
		buf.WriteString(u.Content.Text)
	}
	flush()
	return out
}

// pageScannedMessages applies messageQuery filtering and pagination to an in-memory slice
// of scanned messages, matching runMessages' wire contract.
func pageScannedMessages(driver, transcript string, msgs []scannedMessage, q messageQuery) (messagesDTO, error) {
	out := messagesDTO{Driver: driver, Transcript: transcript, Items: api.JSONArray[messageDTO]{}}
	var one *messageDTO
	var more bool
	for _, msg := range msgs {
		if q.id != 0 {
			out.Total++
			switch {
			case msg.id == q.id:
				one = &messageDTO{ID: msg.id, Role: msg.role, At: msg.at, FirstLine: messageFirstLine(msg.text), Text: msg.text}
			case one != nil && msg.role == one.Role && messageFirstLine(msg.text) == one.FirstLine:
				one.LaterSame++
			}
			continue
		}
		if !q.matches(msg) {
			continue
		}
		out.Total++
		item := func() messageDTO {
			d := messageDTO{ID: msg.id, Role: msg.role, At: msg.at, FirstLine: messageFirstLine(msg.text)}
			if q.text {
				d.wholeText(msg.text)
			}
			return d
		}
		switch {
		case q.desc && (q.cursor == 0 || msg.id < q.cursor):
			if out.Items = append(out.Items, item()); len(out.Items) > q.limit {
				out.Items, more = out.Items[1:], true
			}
		case !q.desc && msg.id > q.cursor:
			if len(out.Items) < q.limit {
				out.Items = append(out.Items, item())
			} else {
				more = true
			}
		}
	}
	if q.id != 0 {
		if one == nil {
			return messagesDTO{}, errMessageNone
		}
		out.Items = []messageDTO{*one}
		return out, nil
	}
	if more && len(out.Items) > 0 {
		next := out.Items[len(out.Items)-1].ID
		if q.desc {
			next = out.Items[0].ID
		}
		out.Next = strconv.Itoa(next)
	}
	return out, nil
}

// agentRunMessages reads messages for cross-session agent coordination (delegation
// summaries, olivares_session_read, olivares_session_search): native transcript readers
// first (Claude Code, Codex, Antigravity), falling back to the redacted ACP live output
// ring (and offline openCodeHistory for stopped OpenCode runs) when the tool is an ACP
// driver without a native transcript reader.
func (m *Module) agentRunMessages(ctx context.Context, tenant model.TenantID, rec model.Record, q messageQuery) (messagesDTO, error) {
	runRef := rec.String(colRunRef)
	out, err := m.runMessages(ctx, tenant, runRef, q)
	if err == nil || !errors.Is(err, errActivityOtherTool) {
		return out, err
	}
	driver := rec.String(colRunProfileDriver)
	if !acpMessagesDriver(driver) {
		return messagesDTO{}, errActivityOtherTool
	}
	if lr, live := m.rt.getLive(tenant, runRef); live && lr != nil && lr.ring != nil {
		// Read from seq 1 (not 0) so outputRing reports gap=true when earlier frames of
		// the current generation have been evicted from the bounded live buffer.
		rd := lr.ring.readFrom(1)
		lines := make([]acpMessageLine, 0, len(rd.frames))
		for _, f := range rd.frames {
			if f.Stream != streamStdout {
				continue
			}
			at := ""
			if !f.At.IsZero() {
				at = f.At.UTC().Format(time.RFC3339)
			}
			lines = append(lines, acpMessageLine{data: f.Data, at: at})
		}
		msgs := parseACPMessageLines(lines, lr.redact)
		transcript := activityTranscriptRead
		switch {
		case rd.gap || rd.earlier:
			transcript = activityTranscriptPartial
		case len(msgs) == 0 && activityRunState(rec.String(colState)):
			transcript = activityTranscriptPending
		}
		return pageScannedMessages(driver, transcript, msgs, q)
	}
	if driver == providerDriverOpenCode {
		if refuseGivenSecrets(rec, "shown") != nil {
			return messagesDTO{}, errActivitySecretBearing
		}
		if rec.String(colClaudeSessionID) != "" && m.usedRegistryTokens(ctx, tenant, rec) {
			return messagesDTO{}, errActivityRegistryToken
		}
		rawLines, herr := m.openCodeHistory(ctx, tenant, rec, nil)
		if IsToolHomeBusy(herr) || gateRefusal(herr) != nil {
			// A session's start keeps the home busy, or this server does not lead or has not taken
			// over yet: the refusal, not «another tool».
			return messagesDTO{}, herr
		}
		if herr != nil {
			return messagesDTO{}, errActivityOtherTool
		}
		lines := make([]acpMessageLine, 0, len(rawLines))
		for _, s := range rawLines {
			lines = append(lines, acpMessageLine{data: []byte(s)})
		}
		msgs := parseACPMessageLines(lines, nil)
		transcript := activityTranscriptRead
		if len(msgs) == 0 {
			transcript = activityTranscriptMissing
		}
		return pageScannedMessages(driver, transcript, msgs, q)
	}
	return messagesDTO{Driver: driver, Transcript: activityTranscriptMissing, Items: api.JSONArray[messageDTO]{}}, nil
}

// AgentMessages reads redacted conversation messages of ref for a calling session under
// its launcher's sessions:output:read authority, including ACP sessions (OpenCode,
// Gemini CLI, Grok Build, Cursor CLI, ACP Registry agents) whose native transcripts are
// not read by GET /runs/{ref}/messages. A person approves first the read of a session the
// calling one did not start (AgentReachApproval).
func (m *Module) AgentMessages(ctx context.Context, tenant model.TenantID, session, launcher auth.Principal, ref string, limit, beforeSeq, afterSeq int) (any, error) {
	sender, target, err := m.agentReach(ctx, tenant, session, launcher, ref, false)
	if err != nil {
		return nil, err
	}
	if !m.agentOutputReadable(ctx, tenant, launcher, target) {
		return nil, notFoundErr()
	}
	if err := m.refuseUnstarted(ctx, tenant, sender, target); err != nil {
		return nil, err
	}
	q := messageQuery{all: true, text: true, limit: messagesTextPageMax}
	if limit > 0 {
		q.limit = min(limit, messagesTextPageMax)
	}
	switch {
	case afterSeq > 0:
		q.cursor = afterSeq
	case beforeSeq > 0:
		q.desc = true
		q.cursor = beforeSeq
	default:
		q.desc = true
	}
	return m.agentRunMessages(withHomeReader(ctx, tenant, launcher.Actor()), tenant, target, q)
}
