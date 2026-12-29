// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A session's TITLE is a phrase cut from the first message the person sent, shown
// where the session has no name of its own. It is made on this host, from the
// transcript the engine already reads for GET /runs/{ref}/messages: no model is asked,
// so nothing leaves the session's bound provider and a session signed in with the
// person's own account (which gives the engine no credential to call a model with)
// is titled the same way as one on a key.
//
// The title is not the name. A name is the person's handle for the session (`session
// start` and `rename` keep it unique so that it picks one session), and a generated
// phrase would collide with it; the title is display-only, so two sessions may share
// one and a rename never loses to it.

// The styles are how much of the first message the title keeps. The default is the
// middle one.
const (
	titleStyleShort    = "short"
	titleStyleSentence = "sentence"
	titleStyleLong     = "long"
)

// titleLimits is the most runes, ellipsis included, a title of each style holds.
var titleLimits = map[string]int{titleStyleShort: 28, titleStyleSentence: 60, titleStyleLong: 100}

// titleMinPhrase is the fewest characters a sentence must have to end a title.
const titleMinPhrase = 12

var (
	// titleListMarker is a numbered-list marker such as "1." or "2)".
	titleListMarker = regexp.MustCompile(`^\d+[.)]\s+`)
	// titleSentenceEnd is a full stop, question or exclamation mark that ends a sentence:
	// followed by a space, so "v1.2" and "a.b" stay whole.
	titleSentenceEnd = regexp.MustCompile(`[.?!]\s`)
)

// titleFromMessage is the title a message makes in a style, or "" when it holds no
// words (empty, or only a code block). An unknown style takes the default; the route
// refuses one before it gets here.
func titleFromMessage(text, style string) string {
	limit, ok := titleLimits[style]
	if !ok {
		limit = titleLimits[titleStyleSentence]
	}
	line := titleFirstLine(text)
	if line == "" {
		return ""
	}
	// The title ends at the first sentence end that leaves a phrase with something to say:
	// "Hello. Please refactor the login" is not titled "Hello".
	for _, loc := range titleSentenceEnd.FindAllStringIndex(line+" ", -1) {
		if utf8.RuneCountInString(line[:loc[0]]) < titleMinPhrase {
			continue
		}
		// The mark stays when it is a question: it changes what the phrase says.
		end := loc[0]
		if line[end] == '?' {
			end++
		}
		line = line[:end]
		break
	}
	line = strings.TrimRight(line, ".:,;!")
	runes := []rune(line)
	if len(runes) <= limit {
		return line
	}
	cut := runes[:limit-1]
	// Back up to a word boundary when that keeps at least half the room.
	if !unicode.IsSpace(runes[limit-1]) {
		for i := len(cut) - 1; i >= limit/2; i-- {
			if unicode.IsSpace(cut[i]) {
				cut = cut[:i]
				break
			}
		}
	}
	return strings.TrimRight(string(cut), " .:,;!") + "…"
}

// titleFirstLine is the first line of the message that has words: code blocks are
// skipped, markdown markers, invisible characters and runs of space are dropped.
func titleFirstLine(text string) string {
	inFence := false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		line = strings.TrimLeft(line, "#>-+* \t")
		line = titleListMarker.ReplaceAllString(line, "")
		line = strings.Map(func(r rune) rune {
			switch {
			case r == '`' || r == '*':
				return -1
			case unicode.IsSpace(r):
				return ' '
			case invisibleInName(r):
				return -1
			}
			return r
		}, line)
		if line = strings.Join(strings.Fields(line), " "); line != "" {
			return line
		}
	}
	return ""
}

// generateRunTitleRequest is the body of POST /runs/{ref}/title. Both fields are
// optional: no style takes the default, and IfUntitled leaves a session that already
// has a name or a title as it is (the console asks for that when a first message shows
// up, so two people viewing one session cannot title it twice).
type generateRunTitleRequest struct {
	Style      string `json:"style"`
	IfUntitled bool   `json:"if_untitled"`
}

// handleGenerateRunTitle cuts the run's title from its first message. The route
// supplies run-write authorization in the run's workspace; the title is made from the
// conversation, so the caller must also be allowed to read its output. The ledger
// records that a title was made, with the run's reference and not the title.
func (m *Module) handleGenerateRunTitle(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if !mc.Admits(r.Context(), permRunOutput, mc.Resource) {
		writeRunErr(w, r, forbiddenErr("reading the session's output is required to title it from its first message"))
		return
	}
	if m.refuseForeignSteering(w, r, mc) {
		return
	}
	var body generateRunTitleRequest
	if !decodeOptionalJSONBody(w, r, &body) {
		return
	}
	if body.Style == "" {
		body.Style = titleStyleSentence
	}
	if _, ok := titleLimits[body.Style]; !ok {
		writeRunErr(w, r, badRequest("style must be short, sentence or long"))
		return
	}
	ref := chi.URLParam(r, "ref")
	if body.IfUntitled {
		// The row answers it, so the transcript is not scanned for a change that will not
		// be made. Two callers at once may both pass here: the write below asks again under
		// the run's lock.
		rec, err := m.loadRun(r.Context(), mc.Tenant, ref)
		if err != nil {
			writeRunErr(w, r, err)
			return
		}
		if rec.String(colRunName) != "" || rec.String(colRunTitle) != "" {
			dto := m.toRunDTO(rec)
			m.showContent(r.Context(), mc, rec, &dto)
			writeJSON(w, http.StatusOK, dto)
			return
		}
	}
	first, err := m.runMessages(r.Context(), mc.Tenant, ref, messageQuery{limit: 1, text: true})
	if err != nil {
		writeRunErr(w, r, err)
		return
	}
	title := ""
	if len(first.Items) > 0 {
		title = titleFromMessage(first.Items[0].Text, body.Style)
	}
	if title == "" {
		writeRunErr(w, r, conflictErr("this session has no message with words to title it from yet"))
		return
	}
	if err := checkRunName(title); err != nil {
		writeRunErr(w, r, err)
		return
	}
	m.changeRun(w, r, mc, "sessions.run.title_generated", func(_ context.Context, _ store.Scope, rec model.Record) (bool, error) {
		if body.IfUntitled && (rec.String(colRunName) != "" || rec.String(colRunTitle) != "") {
			return false, nil
		}
		if rec.String(colRunTitle) == title {
			return false, nil
		}
		rec[colRunTitle] = title
		return true, nil
	})
}

// titleFromFirstInput titles a run that has neither a name nor a title from the words a
// person sends it, so every session is titled from its first message on the engine, and
// not only one somebody opened in the console (which asked for the title). The input is
// already accepted and a title is display-only, so a failure here is logged and the
// input's answer does not change; the console still asks later, as before.
func (m *Module) titleFromFirstInput(ctx context.Context, mc api.ModuleContext, ref, text string) {
	title := titleFromMessage(text, titleStyleSentence)
	if title == "" || checkRunName(title) != nil {
		return
	}
	if _, err := m.applyRunChange(ctx, mc, ref, "sessions.run.title_generated", func(_ context.Context, _ store.Scope, rec model.Record) (bool, error) {
		if rec.String(colRunName) != "" || rec.String(colRunTitle) != "" {
			return false, nil
		}
		rec[colRunTitle] = title
		return true, nil
	}); err != nil {
		m.log.Warn("sessions: could not title a run from its first input", "run_ref", ref, "err", err)
	}
}

// inputLineText is the person's words in a raw input line: a Claude stream-json user
// frame has the shape of a transcript record, so the transcript's own reader says what
// in it the person wrote. Anything else holds no words.
func inputLineText(line []byte) string {
	var rec claudeLine
	if json.Unmarshal(line, &rec) != nil {
		return ""
	}
	if role, text, _ := claudeMessage(rec); role == messageRoleUser {
		return text
	}
	return ""
}

// showContent puts on dto what the caller reads of the run's conversation, by the rule
// GET /runs/{ref}/messages and /activity answer with (titleReadable): sessions:output:read
// on that run, in its own workspace, and a run that is not another person's. Its title is
// shown only then: run:read alone, which a viewer holds, is not enough, as the title is up
// to 100 characters of what the person typed; a caller refused sees the row as it was
// before titles, and the console falls back to the name ladder. reads_conversation and
// reads_agent_transcripts say true only then too, so a console asks for none of the
// conversation surfaces the engine would answer 404 (an administrator's list of other
// people's sessions under oversight). A run whose tool is not read asks nothing.
func (m *Module) showContent(ctx context.Context, mc api.ModuleContext, rec model.Record, dto *runDTO) {
	m.showLineage(ctx, mc, rec, dto)
	title := rec.String(colRunTitle)
	st := RunAgentStatusFromRecord(rec)
	if title == "" && st.StatusLine == "" && !dto.ReadsConversation && !dto.ReadsAgentTranscripts {
		return
	}
	if !titleReadable(ctx, mc, rec) {
		dto.ReadsConversation, dto.ReadsAgentTranscripts = false, false
		return
	}
	if title != "" {
		dto.Title = title
	}
	if st.StatusLine != "" {
		dto.StatusLine = st.StatusLine
		dto.Phase = st.Phase
		dto.StatusUpdatedAt = st.UpdatedAt
	}
}

// titleReadable is the rule a run's title is shown and searched by: the caller may read
// the conversation it was cut from, on that run in its own workspace, and the session is not
// another person's reached under oversight (readsContent): the title is what they typed.
func titleReadable(ctx context.Context, mc api.ModuleContext, rec model.Record) bool {
	return readsContent(rec, mc.Principal) && mc.Admits(auth.WithAuthorizationRecording(ctx, nil), permRunOutput, runResource(rec))
}

// runReadable is the question GET /runs/{ref} asks of its caller: sessions:run:read on
// the run in its own workspace.
func runReadable(ctx context.Context, mc api.ModuleContext, rec model.Record) bool {
	return mc.Admits(ctx, permRunRead, runResource(rec))
}

// runResource is the stored run as the run routes authorize it: its row id and workspace.
func runResource(rec model.Record) auth.ResourceAttrs {
	return auth.ResourceAttrs{Kind: permRunRead.Resource(), ID: rec.String(model.ColID), WorkspaceID: model.ID(rec.String(colRunAuthzWorkspaceID))}
}
