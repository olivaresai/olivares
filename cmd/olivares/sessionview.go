// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/olivaresai/olivares/cmd/olivares/internal/termrender"
	"github.com/olivaresai/olivares/modules/sessions"
)

// sessionview.go renders a session's output frames for a person, by the rules of the
// console's conversation view (web/src/features/sessions/conversation-frames.ts):
// assistant text as text, a tool call as one line, the turn result as a footer,
// quiet system lines, and a line it cannot name kept rather than dropped. `-o json`
// bypasses it and prints the frames as they are.

// sessionSummaryCap is the width of a one-line summary, as in the console.
const sessionSummaryCap = 96

type sessionView struct {
	r *termrender.Renderer
	// driver is the run's tool, so a sign-in hint can name its command.
	driver string
	// engineSupplied is set when the engine supplies the run's credential: signing the tool
	// in would not fix its refusal.
	engineSupplied bool
	// noOneAsked is set when the run's permission mode answers every request of the tool
	// (dontAsk, bypassPermissions). A deployment review policy can still ask a person,
	// and the engine registers that wait later, so the line stays
	// neutral until a decision is known.
	noOneAsked bool
	// lastText is the last assistant text shown, so a result that only repeats it
	// (an API error arrives as both) is not printed twice.
	lastText  string
	lastReply string
	// interrupted: Claude Code confirmed the engine's interrupt of this turn, so its
	// result ends an interrupted turn, not a failed one; refused says the provider
	// refused the credential, which the engine also interrupts and which stays a failure.
	interrupted, refused bool
	// costSoFar is the last `total_cost_usd` Claude Code reported: the figure is the
	// whole process's, so a turn costs what it added.
	costSoFar float64
	// failed is set when the last turn ended in an error; signedOut when the tool
	// said it is not signed in.
	failed, signedOut bool
	limited           bool
	// readyShown: Claude repeats its init frame at every turn, so the ready line
	// is shown once (and never by send, whose start line already said it).
	readyShown bool
	// showsPrompts: follow reads a conversation it did not type, so the person's own
	// messages, which Claude Code replays on stdout (--replay-user-messages), are shown.
	showsPrompts bool
	// tools are the tool calls already on screen, so their progress stays quiet.
	tools map[string]bool
	// acpText gathers an ACP message's chunks (acpKind, acpMessage) until it ends.
	acpText             strings.Builder
	acpKind, acpMessage string
	// retries are the API retry causes already on screen, so a cause is said once.
	retries map[string]bool
	// lastStatus is the system status of the line just shown, so a repeat of it is said once.
	lastStatus string
}

func newSessionView(w io.Writer) *sessionView {
	return &sessionView{r: renderTo(w)}
}

// say writes one line of untrusted session text: control sequences are removed
// first (termSafe), then this CLI's own color is applied.
func (v *sessionView) say(s string, role termrender.Role) {
	v.r.Line(v.r.Paint(termSafe(s), role))
	v.lastStatus = ""
}

func (v *sessionView) quiet(s string) { v.say(s, termrender.RoleMuted) }

// render shows one output line and reports whether it ended a turn.
func (v *sessionView) render(line string) bool {
	line = strings.TrimRight(line, "\r\n")
	if strings.TrimSpace(line) == "" {
		return false
	}
	var frame map[string]any
	if json.Unmarshal([]byte(line), &frame) != nil {
		// Not a frame: the tool wrote plain text (stderr, a warning). Show it.
		v.say(line, termrender.RoleNone)
		return false
	}
	switch str(frame, "type") {
	case "olivares_notice":
		msg := str(frame, "message")
		if str(frame, "code") == "turn_interrupted" {
			v.interrupted = true
			if msg == "" {
				switch str(frame, "actor_kind") {
				case "agent":
					msg = "Turn interrupted by another session."
				case "system":
					msg = "Turn interrupted by the system."
				default:
					msg = "Turn interrupted."
				}
			}
		}
		if msg != "" {
			v.say(msg, termrender.RoleWarn)
		}
	case "system":
		v.system(frame)
	case "assistant":
		v.assistant(frame)
	case "user":
		v.prompt(frame)
		v.toolErrors(frame)
	case "result":
		v.result(frame)
		return true
	case "stream_event":
		// Partial text; the complete assistant message follows and is shown then.
	case "tool_progress":
		v.toolProgress(frame)
	case "control_response":
		// The answer to a control request the engine sent; the turn's own frames say
		// what happened. A confirmed interrupt makes its result an interrupted turn.
		if resp, _ := frame["response"].(map[string]any); str(resp, "subtype") == "success" &&
			strings.HasPrefix(str(resp, "request_id"), claudeInterruptRequest) {
			v.interrupted = true
		}
	case "rate_limit_event":
		if info, _ := frame["rate_limit_info"].(map[string]any); str(info, "status") != "allowed" {
			v.quiet("· rate limit: " + strings.ReplaceAll(str(info, "status"), "_", " "))
		}
	case "":
		// Codex, OpenCode and Grok Build: JSON-RPC peers with no "type", a method or an id.
		if ended, ok := v.acp(frame); ok {
			return ended
		}
		return v.codex(frame, line)
	default:
		if t := str(frame, "type"); t != "" {
			v.quiet("· " + truncateSummary(t))
		} else {
			v.quiet("· " + truncateSummary(line))
		}
	}
	return false
}

// codex reads a Codex app-server frame by the console's rules: an
// agentMessage item is the reply, a tool item (command, file change, MCP or
// dynamic tool, web search) one line, turn/completed the footer. The driver's own
// handshake responses and streaming deltas stay quiet; an error is shown. A
// notification it cannot name is one quiet line, never dropped.
func (v *sessionView) codex(frame map[string]any, line string) bool {
	method := str(frame, "method")
	params, _ := frame["params"].(map[string]any)
	if method == "" {
		if e, ok := frame["error"].(map[string]any); ok {
			v.say(termrender.StatusToken(termrender.RoleFail)+" "+str(e, "message"), termrender.RoleFail)
		} else if _, response := frame["result"]; !response {
			v.quiet("· " + truncateSummary(line))
		}
		return false
	}
	switch {
	case method == "item/completed":
		item, _ := params["item"].(map[string]any)
		switch str(item, "type") {
		case "agentMessage":
			if text := strings.TrimSpace(str(item, "text")); text != "" {
				v.say(text, termrender.RoleNone)
				v.lastText = text
				v.lastReply = text
			}
		case "commandExecution":
			v.say("→ command "+truncateSummary(str(item, "command")), termrender.RoleMuted)
			if code, ok := item["exitCode"].(float64); ok && code != 0 {
				v.say(fmt.Sprintf("  %s exit %.0f", termrender.StatusToken(termrender.RoleFail), code), termrender.RoleFail)
			}
		case "fileChange":
			changes, _ := item["changes"].([]any)
			for _, ch := range changes {
				if c, ok := ch.(map[string]any); ok {
					v.say("→ edit "+truncateSummary(str(c, "path")), termrender.RoleMuted)
				}
			}
		case "mcpToolCall", "dynamicToolCall":
			name := str(item, "tool")
			if server := str(item, "server"); server != "" {
				name = server + "." + name
			}
			line := "→ " + name
			if args := summariseArgs(item["arguments"]); args != "" {
				line += " " + args
			}
			v.say(line, termrender.RoleMuted)
			if e, ok := item["error"].(map[string]any); ok {
				v.say("  "+termrender.StatusToken(termrender.RoleFail)+" "+truncateSummary(str(e, "message")), termrender.RoleFail)
			}
		case "webSearch":
			v.say("→ web search "+truncateSummary(str(item, "query")), termrender.RoleMuted)
		case "userMessage", "reasoning", "hookPrompt":
			// The operator's own turn and the model's private reasoning are not shown.
		default:
			v.quiet("· " + truncateSummary(str(item, "type")))
		}
	case method == "turn/completed":
		turn, _ := params["turn"].(map[string]any)
		status := str(turn, "status")
		failed := status == "failed"
		v.limited = status == "interrupted"
		if e, ok := turn["error"].(map[string]any); ok && failed && str(e, "message") != v.lastText {
			v.say(str(e, "message"), termrender.RoleFail)
		}
		footer, role := "— turn finished", termrender.RoleMuted
		switch status {
		case "failed":
			footer, role = "— turn failed", termrender.RoleFail
		case "interrupted":
			footer = "— turn interrupted"
		}
		v.say(footer, role)
		v.failed, v.lastText = failed, ""
		return true
	case method == "error":
		if e, ok := params["error"].(map[string]any); ok && params["willRetry"] == true {
			v.say("! "+str(e, "message")+" (retrying)", termrender.RoleWarn)
		} else if ok {
			v.say(str(e, "message"), termrender.RoleFail)
			v.lastText = str(e, "message")
		}
	case method == "configWarning", method == "deprecationNotice":
		v.say("! "+str(params, "summary"), termrender.RoleWarn)
	case method == "warning", method == "guardianWarning":
		v.say("! "+str(params, "message"), termrender.RoleWarn)
	case strings.HasSuffix(method, "/requestApproval"), method == "execCommandApproval", method == "applyPatchApproval":
		// The engine's approval authority answers it; the operator sees that it waits.
		v.permissionRequest("Codex", str(params, "command"))
	case codexProgress(method):
		// Progress the completed item and the turn's end already tell.
	default:
		v.quiet("· " + truncateSummary(method))
	}
	return false
}

// permissionRequest is the line for a tool asking to run something. When the
// run's permissions answer every request, the session does not wait for a person by
// default, so it does not say so; nor does it say no one is asked, since a review
// policy may still ask one. It says the decision is pending.
func (v *sessionView) permissionRequest(tool, what string) {
	if what != "" {
		what = " to run " + truncateSummary(what)
	}
	if v.noOneAsked {
		v.quiet("· " + tool + " asks" + what + "; waiting for the approval decision")
		return
	}
	v.say("! "+tool+" is waiting for approval"+what, termrender.RoleWarn)
}

// noOneAsked reports whether a run's permission mode answers every tool request itself.
func noOneAsked(run map[string]any) bool {
	mode := str(run, "permission_mode")
	return mode == "dontAsk" || mode == "bypassPermissions"
}

// acp reads an Agent Client Protocol frame (OpenCode, Grok Build) by the same rules:
// the agent_message_chunk texts of one message joined into the reply, a tool call one
// line, a failed tool call its error, a permission request the line that says the
// session waits, and the session/prompt result (stopReason, usage) the turn's footer.
// The person's own message (user_message_chunk, sent when a conversation is replayed)
// is shown after "›". Private reasoning, command lists, mode, configuration and plan
// updates stay quiet; an update it cannot name is one quiet line. Follow once
// printed only "· session/update" and the reply was never shown.
func (v *sessionView) acp(frame map[string]any) (ended, handled bool) {
	method := str(frame, "method")
	params, _ := frame["params"].(map[string]any)
	switch {
	case method == "session/update":
		v.acpUpdate(params["update"])
		return false, true
	case method == "session/request_permission":
		v.flushACP()
		call, _ := params["toolCall"].(map[string]any)
		v.permissionRequest(toolName(v.driver), str(call, "title"))
		return false, true
	case method != "":
		return false, false
	}
	if e, ok := frame["error"].(map[string]any); ok && acpSessionDriver(v.driver) {
		// An ACP prompt that fails is answered with an error instead of a stopReason.
		v.flushACP()
		v.say(termrender.StatusToken(termrender.RoleFail)+" "+str(e, "message"), termrender.RoleFail)
		v.say("— turn failed", termrender.RoleFail)
		v.failed, v.lastText = true, ""
		return true, true
	}
	result, _ := frame["result"].(map[string]any)
	reason := str(result, "stopReason")
	v.limited = reason != "" && reason != "end_turn" && reason != "refusal"
	if reason == "" {
		return false, false
	}
	v.flushACP()
	footer, role := "— turn finished", termrender.RoleMuted
	switch reason {
	case "end_turn":
	case "cancelled": //nolint:misspell // external protocol value
		footer = "— turn interrupted"
	case "refusal":
		footer, role = "— turn refused by the model", termrender.RoleFail
	default:
		footer, role = "— turn stopped: "+strings.ReplaceAll(reason, "_", " "), termrender.RoleWarn
	}
	if usage, _ := result["usage"].(map[string]any); usage != nil {
		if n, ok := usage["totalTokens"].(float64); ok && n > 0 {
			footer += fmt.Sprintf(" · %.0f tokens", n)
		}
	}
	v.say(footer, role)
	v.failed, v.lastText = reason == "refusal", ""
	return true, true
}

func (v *sessionView) acpUpdate(raw any) {
	u, _ := raw.(map[string]any)
	switch kind := str(u, "sessionUpdate"); kind {
	case "agent_message_chunk", "user_message_chunk":
		if id := str(u, "messageId"); kind != v.acpKind || id != v.acpMessage {
			v.flushACP()
			v.acpKind, v.acpMessage = kind, id
		}
		if content, _ := u["content"].(map[string]any); str(content, "type") == "text" {
			v.acpText.WriteString(str(content, "text"))
		}
	case "agent_thought_chunk", "plan", "available_commands_update", "current_mode_update",
		"config_option_update", "session_info_update", "usage_update":
		// Reasoning and the session's own bookkeeping: the reply and the turn's end tell it.
	case "tool_call":
		v.flushACP()
		v.seenTool(str(u, "toolCallId"))
		line := "→ " + acpToolTitle(u)
		if args := summariseArgs(u["rawInput"]); args != "" && !strings.Contains(line, args) {
			line += " " + args
		}
		v.say(line, termrender.RoleMuted)
		if str(u, "status") == "failed" {
			v.say("  "+termrender.StatusToken(termrender.RoleFail)+" failed", termrender.RoleFail)
		}
	case "tool_call_update":
		if str(u, "status") != "failed" {
			return
		}
		v.flushACP()
		msg := acpToolText(u["content"])
		if msg == "" {
			msg = acpToolTitle(u) + " failed"
		}
		v.say("  "+termrender.StatusToken(termrender.RoleFail)+" "+truncateSummary(msg), termrender.RoleFail)
	case "":
		v.flushACP()
		v.quiet("· session/update")
	default:
		v.flushACP()
		v.quiet("· " + truncateSummary(strings.ReplaceAll(kind, "_", " ")))
	}
}

// finish shows what the view still holds when the stream stops before a turn's end
// (it ended, failed, or the command was canceled): an ACP reply already received is
// never dropped.
func (v *sessionView) finish() { v.flushACP() }

// flushACP shows the ACP message gathered so far: the agent's reply as text, the
// person's own message after "›".
func (v *sessionView) flushACP() {
	text, kind := strings.TrimSpace(v.acpText.String()), v.acpKind
	v.acpText.Reset()
	v.acpKind, v.acpMessage = "", ""
	switch {
	case text == "":
	case kind == "user_message_chunk":
		v.say("› "+text, termrender.RoleMuted)
	default:
		v.say(text, termrender.RoleNone)
		v.lastText = text
		v.lastReply = text
	}
}

func acpToolTitle(u map[string]any) string {
	for _, k := range []string{"title", "kind", "toolCallId"} {
		if s := strings.TrimSpace(str(u, k)); s != "" {
			return truncateSummary(s)
		}
	}
	return "a tool"
}

// acpToolText is the first text of a tool call's content ({"type":"content",
// "content":{"type":"text",...}}).
func acpToolText(raw any) string {
	items, _ := raw.([]any)
	for _, it := range items {
		m, _ := it.(map[string]any)
		inner, _ := m["content"].(map[string]any)
		if str(inner, "type") == "text" {
			if s := strings.TrimSpace(str(inner, "text")); s != "" {
				return s
			}
		}
	}
	return ""
}

// codexProgressPrefixes are the Codex 0.153.4 notifications (ServerNotification
// schema) that report progress or host state the reply and the turn's end already
// tell, or that the operator does not act on.
var codexProgressPrefixes = []string{
	"item/started", "item/autoApprovalReview/", "item/commandExecution/terminalInteraction",
	"item/fileChange/patchUpdated", "item/mcpToolCall/progress", "item/reasoning/",
	"turn/started", "turn/diff/", "turn/plan/", "turn/moderationMetadata",
	"thread/", "account/", "remoteControl/", "hook/", "mcpServer/", "model/", "modelProvider/",
	"process/", "fs/", "project/", "skills/", "app/", "serverRequest/", "fuzzyFileSearch/",
	"externalAgentConfig/", "windowsSandbox/",
}

func codexProgress(method string) bool {
	if strings.HasSuffix(strings.ToLower(method), "delta") {
		return true
	}
	for _, p := range codexProgressPrefixes {
		if strings.HasPrefix(method, p) {
			return true
		}
	}
	return false
}

func (v *sessionView) system(frame map[string]any) {
	switch sub := str(frame, "subtype"); {
	case sub == "init":
		// Claude Code repeats init when a turn starts: an interrupt confirmed before it
		// (on an idle session) is not this turn's.
		v.interrupted = false
		if v.readyShown {
			return
		}
		v.readyShown = true
		parts := []string{"● session ready"}
		for _, k := range []string{"model", "cwd"} {
			if s := str(frame, k); s != "" {
				parts = append(parts, s)
			}
		}
		v.quiet(strings.Join(parts, " · "))
	case strings.HasPrefix(sub, "hook_"), sub == "task_started", sub == "task_progress", sub == "thinking_tokens":
		// Hook, task and thinking-token bookkeeping: the tool call or the answer says it,
		// as the console leaves it out (conversation-frames.ts foldQuiet).
	case sub == "task_notification":
		if status := str(frame, "status"); status != "" {
			v.quiet("· task " + strings.ReplaceAll(status, "_", " "))
		}
	case sub == "api_retry":
		v.apiRetry(frame)
	case sub != "" && sub != v.lastStatus:
		// A status the view cannot name is said once while it repeats, not once per frame.
		v.quiet("· " + strings.ReplaceAll(sub, "_", " "))
		v.lastStatus = sub
	}
}

// apiRetry says why the tool retries its provider call, once per cause: a
// refused API key printed "· api retry" up to ten times and never the 401 every frame
// carried. A refused credential is a failure with what fixes it; another cause is one
// warning with its status.
func (v *sessionView) apiRetry(frame map[string]any) {
	cause := str(frame, "error")
	status, _ := frame["error_status"].(float64)
	key := fmt.Sprintf("%s/%.0f", cause, status)
	if v.retries[key] {
		return
	}
	if v.retries == nil {
		v.retries = map[string]bool{}
	}
	v.retries[key] = true
	name := toolName(v.driver)
	if name == "" {
		name = "The tool"
	}
	if cause == "authentication_failed" || status == 401 || status == 403 {
		v.refused = true
		v.say(termrender.StatusToken(termrender.RoleFail)+" "+fmt.Sprintf("%s's provider refused its credential (HTTP %.0f). Replace the API key in AI › Providers, "+
			"or sign it in: olivares tool login %s", name, status, v.driver), termrender.RoleFail)
		return
	}
	what := strings.ReplaceAll(cause, "_", " ")
	if what == "" {
		what = "the provider did not answer"
	}
	if status > 0 {
		what += fmt.Sprintf(" (HTTP %.0f)", status)
	}
	if limit, ok := frame["max_retries"].(float64); ok && limit > 0 {
		what += fmt.Sprintf("; retrying, up to %.0f times", limit)
	}
	v.say("! "+name+": "+what, termrender.RoleWarn)
}

func (v *sessionView) assistant(frame map[string]any) {
	if str(frame, "error") == "authentication_failed" {
		v.signedOut = true
	}
	for _, block := range contentBlocks(frame["message"]) {
		switch str(block, "type") {
		case "text":
			if text := strings.TrimSpace(str(block, "text")); text != "" {
				v.say(text, termrender.RoleNone)
				v.lastText = text
				v.lastReply = text
			}
		case "tool_use":
			v.seenTool(str(block, "id"))
			line := "→ " + str(block, "name")
			if args := summariseArgs(block["input"]); args != "" {
				line += " " + args
			}
			v.say(line, termrender.RoleMuted)
		}
	}
}

// toolProgress is Claude Code's clock for a running tool (every few seconds). A tool
// already on screen stays quiet; one this view has not seen (a sub-agent's) gets one
// line, once.
func (v *sessionView) toolProgress(frame map[string]any) {
	id := str(frame, "tool_use_id")
	if id != "" && v.tools[id] {
		return
	}
	v.seenTool(id)
	name := str(frame, "tool_name")
	if name == "" {
		name = "a tool"
	}
	v.quiet("· " + truncateSummary(name) + " is running")
}

func (v *sessionView) seenTool(id string) {
	if id == "" {
		return
	}
	if v.tools == nil {
		v.tools = map[string]bool{}
	}
	v.tools[id] = true
}

// toolErrors shows a tool result only when it failed: a successful result is the
// tool's raw output, which the assistant's next message describes.
// prompt shows a message the person sent, as the console's transcript does: "› " and its
// text, "[image]" for each image. Only Claude Code's replay of it counts (isReplay), not
// a subagent's prompt or a notice the tool feeds itself.
func (v *sessionView) prompt(frame map[string]any) {
	if !v.showsPrompts || frame["isReplay"] != true || frame["parent_tool_use_id"] != nil {
		return
	}
	var parts []string
	for _, block := range contentBlocks(frame["message"]) {
		switch str(block, "type") {
		case "text":
			if text := strings.TrimSpace(str(block, "text")); text != "" && !strings.HasPrefix(text, "<task-notification>") {
				parts = append(parts, text)
			}
		case "image":
			parts = append(parts, "[image]")
		}
	}
	if images, _ := frame["attachments"].([]any); len(images) > 0 {
		parts = append(parts, strings.TrimSpace(strings.Repeat("[image] ", len(images))))
	}
	if len(parts) > 0 {
		v.say("› "+strings.Join(parts, " "), termrender.RoleNone)
	}
}

func (v *sessionView) toolErrors(frame map[string]any) {
	for _, block := range contentBlocks(frame["message"]) {
		if str(block, "type") == "tool_result" && block["is_error"] == true {
			v.say("  "+termrender.StatusToken(termrender.RoleFail)+" "+truncateSummary(textOf(block["content"])), termrender.RoleFail)
		}
	}
}

func (v *sessionView) result(frame map[string]any) {
	interrupted := v.interrupted && !v.refused && !v.signedOut
	v.limited = interrupted || strings.HasPrefix(str(frame, "subtype"), "error_max_")
	if text := str(frame, "result"); text != "" {
		v.lastReply = text
	}
	failed := !interrupted && (frame["is_error"] == true || strings.HasPrefix(str(frame, "subtype"), "error"))
	if text := strings.TrimSpace(str(frame, "result")); failed && text != "" && text != v.lastText {
		v.say(text, termrender.RoleFail)
	}
	parts := []string{"turn finished"}
	switch {
	case interrupted:
		parts = []string{"turn interrupted"}
	case failed:
		parts = []string{"turn failed"}
	}
	if cost := v.turnCost(frame); cost > 0 {
		parts = append(parts, fmt.Sprintf("$%.4f", cost))
	}
	if ms, ok := frame["duration_ms"].(float64); ok && ms >= 1000 {
		parts = append(parts, fmt.Sprintf("%.1fs", ms/1000))
	} else if ok && ms > 0 {
		parts = append(parts, fmt.Sprintf("%.0fms", ms))
	}
	role := termrender.RoleMuted
	if failed {
		role = termrender.RoleFail
	}
	v.r.Line(v.r.Paint("— "+strings.Join(parts, " · "), role))
	if failed && v.signedOut {
		switch {
		case v.engineSupplied:
			v.r.Line("The credential the engine supplies for this session was refused by the provider. Ask the engine's operator to replace it (a key from Providers is replaced in Providers), then send again.")
		case toolSignsIn(v.driver):
			v.r.Line(fmt.Sprintf("%s is not signed in. Sign it in: olivares tool login %s", toolName(v.driver), v.driver))
		default:
			v.r.Line("The tool is not signed in on the engine's host: sign it in there, then send again.")
		}
	}
	v.failed, v.signedOut, v.lastText, v.interrupted, v.refused = failed, false, "", false, false
}

// claudeInterruptRequest prefixes the request id of the engine's interrupt of a Claude
// Code turn (modules/sessions/runtime_claude_interrupt.go).
const claudeInterruptRequest = "olv-interrupt-"

// turnCost is what this turn added to the `total_cost_usd` Claude Code reports for its
// whole process; a smaller figure is a new process, whose report is the turn's.
// ponytail: the previous result must be in the replay the engine still holds; when its
// ring has dropped it, the first footer shows the process's total. Upgrade trigger: the
// engine puts each turn's own cost on the result frame.
func (v *sessionView) turnCost(frame map[string]any) float64 {
	total, ok := frame["total_cost_usd"].(float64)
	if !ok {
		return 0
	}
	turn := total - v.costSoFar
	if turn < 0 {
		turn = total
	}
	v.costSoFar = total
	return turn
}

// replayed takes in a frame written before this view starts showing (send's replay):
// a turn's result there is the cost reported so far.
func (v *sessionView) replayed(line string) {
	var frame map[string]any
	if json.Unmarshal([]byte(line), &frame) == nil && str(frame, "type") == "result" {
		v.turnCost(frame)
	}
}

// contentBlocks returns a message's content blocks (a string content is one text).
func contentBlocks(message any) []map[string]any {
	m, _ := message.(map[string]any)
	switch c := m["content"].(type) {
	case string:
		return []map[string]any{{"type": "text", "text": c}}
	case []any:
		out := make([]map[string]any, 0, len(c))
		for _, b := range c {
			if bm, ok := b.(map[string]any); ok {
				out = append(out, bm)
			}
		}
		return out
	}
	return nil
}

func textOf(v any) string {
	switch c := v.(type) {
	case string:
		return c
	case []any:
		var parts []string
		for _, b := range c {
			if bm, ok := b.(map[string]any); ok && str(bm, "type") == "text" {
				parts = append(parts, str(bm, "text"))
			}
		}
		return strings.Join(parts, " ")
	}
	return ""
}

// summariseArgs is a tool call's input on one line: the value alone when there is
// one key (a command, a path), else compact JSON.
func summariseArgs(v any) string {
	m, ok := v.(map[string]any)
	if !ok || len(m) == 0 {
		return ""
	}
	if len(m) == 1 {
		for _, val := range m {
			if s, ok := val.(string); ok {
				return truncateSummary(s)
			}
		}
	}
	for _, k := range []string{"command", "file_path", "path", "pattern", "url", "query", "description"} {
		if s, ok := m[k].(string); ok && s != "" {
			return truncateSummary(s)
		}
	}
	b, _ := json.Marshal(m)
	return truncateSummary(string(b))
}

func truncateSummary(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > sessionSummaryCap {
		return strings.TrimRight(string(r[:sessionSummaryCap-1]), " ") + "…"
	}
	return s
}

// scanSSE reads a server-sent-events body and calls fn with each event's name and
// data until fn returns false or the body ends.
func scanSSE(body io.Reader, fn func(event, data string) bool) error {
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 0, 64*1024), sessions.MaxAttachEvent)
	event := ""
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			if !fn(event, strings.TrimPrefix(line, "data: ")) {
				return nil
			}
		}
	}
	return sc.Err()
}

// termSafe removes what a terminal would act on instead of print: see termrender.Safe.
// Session output, names and paths come from the engine and the agent, so none of
// them may drive the operator's terminal.
func termSafe(s string) string { return termrender.Safe(s) }
