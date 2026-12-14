// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// last_message: the session's last words, for the tile of a session (V25).
//
// ⛔ THE WORDS ARE CONVERSATION. The live rows hold structure (counts, a tool, a folder), never
// what was said, and the live permission (sessions:live:read) is not the one that reads a
// conversation. So the words are read at the moment of the answer, from the transcript the tool
// keeps, through the same reader and the same door as GET /runs/{ref}/messages:
// sessions:output:read over THIS run (its stored workspace included), the run's reach and
// oversight rules, the redactor, and the read recorded. A caller the door does not admit gets
// the row without the words and with last_message_withheld, so a tile tells «you may not read
// them» from «nothing said yet», as a caller without finops:spend:read gets the row without the
// cost. Nothing is stored, so no migration and no new surface for tenant isolation: the run is
// loaded through the request's own tenant.

const (
	// lastMessageMax is what two lines of a tile show, in characters.
	lastMessageMax = 280
	// lastMessageRows bounds the rows of one list answer that read a transcript.
	//
	// ponytail: each read scans a whole transcript (runMessages); the list reads at most this
	// many, the newest first, so a page of rows cannot turn into a page of file scans. Keep an
	// index per run when a tile list is measured too slow.
	lastMessageRows = 20
)

// lastMessageOf is the words as two lines of a tile show them: the message as one run of words
// (its lines and spaces collapsed), cut at lastMessageMax characters and marked when it was cut.
func lastMessageOf(text string) string {
	words := strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(words) <= lastMessageMax {
		return words
	}
	return strings.TrimSpace(string([]rune(words)[:lastMessageMax-1])) + "…"
}

// lastMessageRead is a row the door admitted, with its run.
type lastMessageRead struct {
	dto *liveDTO
	rec model.Record
}

// withLastMessages sets LastMessage on the rows of one live answer (at most lastMessageRows of
// those that have a run), each to the last assistant message of its run, when the caller may read
// that conversation. A row the door refuses gets LastMessageWithheld instead. A row with no run,
// a run with no answer yet and a transcript that cannot be read get neither: the words are
// absent, never replaced by anything the engine composed. A session another person started
// keeps its words from the caller, under Business oversight included (admitsConversation).
func (m *Module) withLastMessages(ctx context.Context, mc api.ModuleContext, route string, rows []liveDTO) {
	var admitted []lastMessageRead
	read := 0
	for i := range rows {
		dto := &rows[i]
		if dto.RunRef == "" {
			continue
		}
		if read == lastMessageRows {
			break
		}
		read++
		rec, err := m.loadRun(ctx, mc.Tenant, dto.RunRef)
		if err != nil {
			continue
		}
		if !m.admitsConversation(ctx, mc, rec) {
			dto.LastMessageWithheld = true
			continue
		}
		admitted = append(admitted, lastMessageRead{dto: dto, rec: rec})
	}
	for _, one := range admitted {
		msgs, err := m.runMessages(ctx, mc.Tenant, one.dto.RunRef, messageQuery{assistant: true, desc: true, limit: 1, text: true})
		if err != nil || len(msgs.Items) == 0 {
			continue
		}
		words := lastMessageOf(msgs.Items[len(msgs.Items)-1].Text)
		if words == "" {
			continue
		}
		// A message is conversation: a read of whole texts keeps its record, as the messages route's.
		m.auditActivityRead(ctx, mc, one.dto.RunRef, "sessions.run.messages.text")
		one.dto.LastMessage = words
	}
}

// conversationReader answers, per run ref of a live answer, whether the caller reads what that
// session is doing as conversation: what its tool is touching (current_resource: a file path, a
// command line), its summary and its goal. A run's row: the rule of the run's title
// (titleReadable: sessions:output:read over the run, and not another person's session reached
// under oversight, readsContent). A row with no run, which the plane only observes: an
// administrator of runs (sessions:run:admin), the only reader of such rows before the read of
// what sessions are (sessions:oversight:read) let the helpdesk list them. It asks the store and the admission
// seam, so it is asked outside any store transaction, and it remembers each run's answer for
// the rest of the answer; an unread run is not remembered, and withholds.
func (m *Module) conversationReader(ctx context.Context, mc api.ModuleContext) func(runRef string) bool {
	seen := map[string]bool{}
	return func(runRef string) bool {
		if v, ok := seen[runRef]; ok {
			return v
		}
		var v bool
		if runRef == "" {
			v = mc.Admits(auth.WithAuthorizationRecording(ctx, nil), permRunAdmin, mc.Resource)
		} else {
			rec, err := m.loadRun(ctx, mc.Tenant, runRef)
			if err != nil {
				return false
			}
			v = titleReadable(ctx, mc, rec)
		}
		seen[runRef] = v
		return v
	}
}

// withoutConversation clears what a live row says of its session's conversation, leaving
// what the session is: its state, tool, folder, times, tokens and cost.
func withoutConversation(dto *liveDTO) {
	dto.CurrentResource, dto.Summary, dto.Goal = "", "", ""
}

// withholdConversation applies conversationReader to the rows of one live answer: a row whose
// conversation the caller does not read keeps only what the session is (withoutConversation),
// as the live stream sends it.
func (m *Module) withholdConversation(ctx context.Context, mc api.ModuleContext, rows []liveDTO) {
	reads := m.conversationReader(ctx, mc)
	for i := range rows {
		if !reads(rows[i].RunRef) {
			withoutConversation(&rows[i])
		}
	}
}

// admitsConversation is the door of GET /runs/{ref}/messages for rec: the permission over this
// run and its stored workspace, then the run's reach rule. A session another person started is
// not its caller's conversation, under Business oversight included (readsContent).
func (m *Module) admitsConversation(ctx context.Context, mc api.ModuleContext, rec model.Record) bool {
	if !readsContent(rec, mc.Principal) {
		return false
	}
	resource := auth.ResourceAttrs{
		Kind:        permRunRead.Resource(),
		ID:          rec.String(model.ColID),
		WorkspaceID: model.ID(rec.String(colRunAuthzWorkspaceID)),
	}
	probeCtx := auth.WithAuthorizationRecording(ctx, nil)
	if !mc.Admits(probeCtx, permRunOutput, resource) {
		return false
	}
	// The reach rule asks about the resource of the route, which here is the live list: ask it
	// of the run, as the run route does.
	onRun := mc
	onRun.Resource = resource
	return m.refuseUnreachedRun(probeCtx, onRun, rec) == nil
}
