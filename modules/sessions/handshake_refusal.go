// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/sensitivity"
)

// A REFUSED START SAYS WHY.
//
// A tool that refuses a session's start (its handshake failed, ended, or did not answer in
// time) used to leave only a reason code on the run: the tool's own error reached no log line,
// and the person read a generic failure. endHandshake (runtime.go) now writes one line with the
// session, the code and that error, and the person reads the tool's name and what to do.

// driverKey is the driver this live run's session speaks, "" on the Claude path.
func (lr *liveRun) driverKey() string {
	if lr.driver == nil {
		return providerDriverClaude
	}
	return lr.driver.Key()
}

// redactedCause is err for the engine log: the refusal a person reads, then the tool's own
// error, the one a driver kept behind its refusal (causedRunErr) or err's own. A tool's
// JSON-RPC error (*rpcError, what the connection returns for a refused session/new,
// session/resume or thread/start) is written with its code and its own message. Each part is
// masked, then made one line and clipped on its own, so the refusal's sentence never pushes
// the tool's error out of the line. The masks, in order: what this launch handed its tool
// (secretRedactor); where the tool repeats words of the person (maskPersonsWords): the message
// this launch sent it, the session's title and instructions, and stored, the person's messages
// of the stored conversation a resume handed it (storedPersonWords); then every credential
// whoever wrote it, by the floor and the catalog the console's log view applies
// (api.RedactLogFloor, sensitivity.RedactCredentials), so the journal and the terminal hold no
// more of it than the console shows.
func (lr *liveRun) redactedCause(err error, stored ...string) string {
	if err == nil {
		return ""
	}
	lr.mu.Lock()
	words := append(append([]string{lr.sentMessage}, lr.personWords...), stored...)
	lr.mu.Unlock()
	mask := func(text string) string {
		if lr.redact != nil {
			text = string(lr.redact.apply([]byte(text)))
		}
		text = maskPersonsWords(logLine(text, maskedTextMax), words...)
		text, _ = sensitivity.RedactCredentials(api.RedactLogFloor(text))
		return text
	}
	refusal, tool := err.Error(), ""
	var caused *causedRunErr
	if errors.As(err, &caused) {
		refusal, tool = caused.Error(), toolErrorText(caused.cause)
	} else if own := toolErrorText(err); own != refusal {
		tool = strings.TrimPrefix(own, refusal+": ")
	}
	line := logLine(mask(refusal), refusalLogMax)
	if tool != "" {
		line += ": " + logLine(mask(tool), toolErrorLogMax)
	}
	return line
}

const (
	// refusalLogMax bounds the refusal's own sentence in a log line.
	refusalLogMax = 160
	// toolErrorLogMax bounds the tool's own error in a log line, apart from the refusal.
	toolErrorLogMax = 320
)

// sentMessageRun is the shortest run of the tool's words, in characters, that is masked when
// a text of the person holds it: long enough that a common word or phrase the tool says on
// its own stays.
const sentMessageRun = 24

// sentMessageMark replaces what the person wrote where a tool's error repeats it.
const sentMessageMark = "[the person's message]"

// maskedTextMax bounds, in bytes, a part of the line before it is masked: more than the line
// keeps of it (refusalLogMax, toolErrorLogMax), so a run the line keeps is masked whole.
const maskedTextMax = 4 << 10

// maskPersonsWords is text with every run of sentMessageRun or more characters that one of
// words, texts of the person, also holds replaced by sentMessageMark (adjacent runs make one
// mark). The runs are taken of text, which maskedTextMax bounds, so each word is read once,
// whatever its length and however many there are.
func maskPersonsWords(text string, words ...string) string {
	t := []rune(text)
	if len(t) < sentMessageRun {
		return text
	}
	at := make(map[string][]int, len(t)-sentMessageRun+1)
	for i := 0; i+sentMessageRun <= len(t); i++ {
		w := string(t[i : i+sentMessageRun])
		at[w] = append(at[w], i)
	}
	covered := make([]bool, len(t))
	found := false
	for _, word := range words {
		// As the line has it: one line, its spaces collapsed (logLine).
		s := []rune(logLine(word, len(word)))
		for i := 0; i+sentMessageRun <= len(s); i++ {
			for _, j := range at[string(s[i:i+sentMessageRun])] {
				for k := j; k < j+sentMessageRun; k++ {
					covered[k] = true
				}
				found = true
			}
		}
	}
	if !found {
		return text
	}
	var b strings.Builder
	for i := 0; i < len(t); {
		if !covered[i] {
			b.WriteRune(t[i])
			i++
			continue
		}
		b.WriteString(sentMessageMark)
		for i < len(t) && covered[i] {
			i++
		}
	}
	return b.String()
}

// launchPersonWords are the texts of the person a launch carries besides its messages: the
// session's title and its instructions.
func launchPersonWords(texts ...string) []string {
	var out []string
	for _, t := range texts {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// storedWordsMax bounds, in bytes, the person's messages a refused resume reads to mask.
const storedWordsMax = 4 << 20

// storedPersonWords are the person's messages of the stored conversation lr resumed, read
// where the engine reads that tool's conversation itself (conversationReaders: the tool is not
// run), the most recent storedWordsMax bytes of them; nil where it does not or cannot. They are
// read only to mask a refused resume's line, never shown, so a session given secrets is read
// too, through its own redactor.
func (m *Module) storedPersonWords(lr *liveRun) []string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rec, err := m.loadRun(ctx, lr.tenant, lr.runRef)
	if err != nil {
		return nil
	}
	src := storedProfileSnapshot(rec)
	reader, ok := conversationReaders[src.Driver]
	if !ok || src.ProfileID == "" {
		return nil
	}
	tr, err := reader.open(m, ctx, lr.tenant, rec, src)
	if err != nil {
		return nil
	}
	defer tr.Close()
	var words []string
	size := 0
	_, _ = scanMessages(ctx, io.LimitReader(tr.f, tr.info.Size()), src.Driver, rec.String(colClaudeSessionID), lr.redact, func(msg scannedMessage) {
		if msg.role != messageRoleUser || msg.text == "" {
			return
		}
		words = append(words, msg.text)
		for size += len(msg.text); size > storedWordsMax && len(words) > 1; words = words[1:] {
			size -= len(words[0])
		}
	})
	return words
}

// toolReasonInLog ends the answer of a refused step whose own reason only the engine's log
// holds (endHandshake), so the person knows where it is.
const toolReasonInLog = "; the server's log has the tool's own reason"

// toolErrorText is err's text with what the tool's JSON-RPC error it carries says, which
// rpcError.Error leaves out (it names only the code).
func toolErrorText(err error) string {
	text := err.Error()
	var rpc *rpcError
	if !errors.As(err, &rpc) || rpc == nil {
		return text
	}
	for _, said := range []string{rpc.Message, rpcErrorDetail(rpc.Data)} {
		if said != "" && !strings.Contains(text, said) {
			text += ": " + said
		}
	}
	return text
}

// rpcErrorDetail is the reason a tool sends in its JSON-RPC error's data, "" when it sends
// none in a form known here: the data itself when it is a text, or its details, reason or
// message field. The ACP libraries answer an unexpected failure with the message «Internal
// error» and put what failed there.
func rpcErrorDetail(data json.RawMessage) string {
	var text string
	if json.Unmarshal(data, &text) == nil {
		return text
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		return ""
	}
	for _, key := range []string{"details", "reason", "message"} {
		if json.Unmarshal(fields[key], &text) == nil && text != "" {
			return text
		}
	}
	return ""
}

// logLine is text on one line (every line break and control character a space), clipped to
// limit bytes on a UTF-8 boundary.
func logLine(text string, limit int) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
	text = strings.Join(strings.Fields(text), " ")
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

// handshakeRefusal is the answer to a person whose session's tool refused its handshake.
// A refusal the driver worded keeps its status and text; any other error (the tool ended,
// its answer did not come within the handshake budget, a protocol error) is said with the
// tool's name and what to do, and the engine log holds its own error (endHandshake).
func handshakeRefusal(driver string, herr error) error {
	var own *runErr
	if errors.As(herr, &own) {
		return herr
	}
	tool := toolDisplayName(driver)
	if errors.Is(herr, context.DeadlineExceeded) {
		return errors.Join(&runErr{http.StatusGatewayTimeout, tool + " did not finish starting the session within " +
			driverHandshakeBudget.String() + "; start it again, and if it happens again the server's log names " + tool + "'s own error for this session"}, herr)
	}
	return errors.Join(&runErr{http.StatusBadGateway, tool + " stopped before it finished starting the session; start it again, and if it happens again the server's log names " +
		tool + "'s own error for this session"}, herr)
}

// causedRunErr is a refusal with what failed behind it: the tool's own error of a driver's, or
// the server's of a 500. A person reads the refusal (Error, and every *runErr method, are the
// refusal's); the cause goes only to the engine log, masked (redactedCause, logRunFault). It
// does not unwrap to the cause, so no check on the refusal reads the cause as its own.
type causedRunErr struct {
	*runErr
	cause error
}

func (e *causedRunErr) Unwrap() error { return e.runErr }

// refusalWithCause keeps cause behind re for the log line of the refusal.
func refusalWithCause(re *runErr, cause error) error {
	if cause == nil {
		return re
	}
	return &causedRunErr{runErr: re, cause: cause}
}
