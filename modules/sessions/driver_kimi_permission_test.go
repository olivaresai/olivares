// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"testing"
)

// kimiCodeDriver is Kimi Code's driver key, spelled here so these tests build on the code
// before the fix and fail there by behavior.
const kimiCodeDriver = "kimi-code"

// kimiSessionResult is the session/new answer of Kimi Code 2.7.3 (activateSession and
// ACP_MODES, read from the published package): its four modes, default current.
func kimiSessionResult(sessionID string) map[string]any {
	modes := []any{}
	for _, id := range []string{"default", "plan", "auto", "yolo"} {
		modes = append(modes, map[string]any{"id": id, "name": id})
	}
	return map[string]any{"sessionId": sessionID, "modes": map[string]any{"currentModeId": "default", "availableModes": modes}}
}

func kimiPeerWithSession(t *testing.T, sessionID string, opts ...func(*DriverSessionConfig)) *openCodePeer {
	t.Helper()
	peer := newRegistryAgentPeer(t, kimiCodeDriver, opts...)
	if _, _, err := peer.answerGemini(registryAgentsMeasured(t)[kimiCodeDriver].Initialize, kimiSessionResult(sessionID), map[string]func(int64){
		acpMethodSetConfigOption: func(id int64) { peer.reply(id, map[string]any{}) },
	}); err != nil {
		t.Fatalf("handshake: %v", err)
	}
	return peer
}

func kimiText(text string) []any {
	return []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": text}}}
}

// kimiStreamStart is the tool_call Kimi Code 2.7.3 sends for a call's first streamed
// arguments (toolCallLazyCreateToSessionUpdate): the tool's name as title, its kind, status
// pending, the arguments so far as the one text content, no rawInput, no locations.
func kimiStreamStart(sessionID, callID, tool, kind, args string) map[string]any {
	return map[string]any{"sessionId": sessionID, "update": map[string]any{
		"sessionUpdate": "tool_call", "toolCallId": callID, "title": tool, "kind": kind,
		"status": "pending", "content": kimiText(args),
	}}
}

// kimiStreamDelta is each later tool_call_update of the stream (toolCallDeltaToSessionUpdate):
// status in_progress and all the arguments so far as the one text content.
func kimiStreamDelta(sessionID, callID, args string) map[string]any {
	return map[string]any{"sessionId": sessionID, "update": map[string]any{
		"sessionUpdate": "tool_call_update", "toolCallId": callID, "status": "in_progress", "content": kimiText(args),
	}}
}

// kimiPermission is Kimi Code 2.7.3's permission request (handleApproval and
// buildPermissionToolCallUpdate): its canonical options and a toolCall that names the call
// and the tool and carries only the approval's text, no kind, rawInput or locations.
func kimiPermission(sessionID, callID, tool string) map[string]any {
	return map[string]any{
		"sessionId": sessionID,
		"options": []any{
			map[string]any{"optionId": "approve_once", "name": "Approve once", "kind": acpPermissionAllowOnce},
			map[string]any{"optionId": "approve_always", "name": "Approve for this session", "kind": acpPermissionAllowAlways},
			map[string]any{"optionId": "reject", "name": "Reject", "kind": acpPermissionRejectOnce},
		},
		"toolCall": map[string]any{"toolCallId": callID, "title": tool, "content": kimiText("Requesting approval to Approve " + tool)},
	}
}

// Every command Kimi Code asked to run was refused without asking: «Tool "Bash" was not
// run because the user rejected the approval request» (measured on AlmaLinux 10 with
// 2.7.3). The arguments it streamed before the request are the input of the call it runs;
// the authority now reviews that command and the driver grants once.
func TestKimiStreamedArgumentsAreTheFactsOfItsPermission(t *testing.T) {
	t.Parallel()
	var seen ProviderApprovalRequest
	asked := 0
	peer := kimiPeerWithSession(t, "ses_kimi", func(cfg *DriverSessionConfig) {
		cfg.Approve = func(_ context.Context, req ProviderApprovalRequest) (ProviderApprovalDecision, error) {
			asked++
			seen = req
			return ProviderApprovalDecision{Allow: true, Granted: []string{"approve_once", "approve_always"}}, nil
		}
	})
	go func() { _, _ = peer.session.Input(context.Background(), "touch a file") }()
	promptID, _, _ := peer.nextRequest()
	peer.notify("session/update", kimiStreamStart("ses_kimi", "1:call_bash_1", "Bash", "execute", `{"comm`))
	peer.notify("session/update", kimiStreamDelta("ses_kimi", "1:call_bash_1", `{"command":"touch marker.txt"`))
	peer.notify("session/update", kimiStreamDelta("ses_kimi", "1:call_bash_1", `{"command":"touch marker.txt","timeout":60}`))
	peer.requestFromServer("srv-1", acpReqRequestPermission, kimiPermission("ses_kimi", "1:call_bash_1", "Bash"))
	if got := peer.permissionOutcome("srv-1"); got.Outcome != acpOutcomeSelected || got.OptionID != "approve_once" {
		t.Fatalf("outcome = %+v, want approve_once", got)
	}
	if asked != 1 || seen.Driver != kimiCodeDriver || seen.ToolKind != "execute" || seen.CommandLine != "touch marker.txt" || !seen.FactsComplete {
		t.Fatalf("the authority was asked %d times with %+v", asked, seen)
	}
	peer.reply(promptID, map[string]any{"stopReason": "end_turn"})
}

// A file edit Kimi Code asks for is judged on the path its streamed input names.
func TestKimiStreamedWriteIsJudgedOnItsPath(t *testing.T) {
	t.Parallel()
	var seen ProviderApprovalRequest
	asked := 0
	peer := kimiPeerWithSession(t, "ses_kimi_w", func(cfg *DriverSessionConfig) {
		cfg.Approve = func(_ context.Context, req ProviderApprovalRequest) (ProviderApprovalDecision, error) {
			asked++
			seen = req
			return ProviderApprovalDecision{Allow: true, Granted: []string{"approve_once"}}, nil
		}
	})
	go func() { _, _ = peer.session.Input(context.Background(), "write a file") }()
	promptID, _, _ := peer.nextRequest()
	peer.notify("session/update", kimiStreamStart("ses_kimi_w", "2:call_write_1", "Write", "edit", `{"file_path":"/workspace/fixture/a.txt","content":"x"}`))
	peer.requestFromServer("srv-2", acpReqRequestPermission, kimiPermission("ses_kimi_w", "2:call_write_1", "Write"))
	if got := peer.permissionOutcome("srv-2"); got.Outcome != acpOutcomeSelected || got.OptionID != "approve_once" {
		t.Fatalf("write outcome = %+v, want approve_once", got)
	}
	if asked != 1 || seen.ToolKind != "edit" || len(seen.FilePaths) != 1 || seen.FilePaths[0] != "/workspace/fixture/a.txt" || !seen.FactsComplete {
		t.Fatalf("the authority was asked %d times with %+v", asked, seen)
	}
	peer.reply(promptID, map[string]any{"stopReason": "end_turn"})
}

// Only the whole streamed input of the same call, under the same tool's name and with
// nothing between it and the request, stands for the request. Anything else stays refused
// without asking.
func TestKimiPermissionWithoutItsWholeStreamStaysRefused(t *testing.T) {
	t.Parallel()
	const id = "1:call_bash_1"
	for name, frames := range map[string][]map[string]any{
		"no stream": nil,
		"arguments not yet whole": {
			kimiStreamStart("ses_k", id, "Bash", "execute", `{"command":"touch`),
		},
		"another call's stream": {
			kimiStreamStart("ses_k", "1:call_bash_2", "Bash", "execute", `{"command":"ls"}`),
		},
		"a stream under another tool's name": {
			kimiStreamStart("ses_k", id, "Read", "read", `{"file_path":"/workspace/fixture/a.txt"}`),
		},
		"a status update after the stream": {
			kimiStreamStart("ses_k", id, "Bash", "execute", `{"command":"ls"}`),
			{"sessionId": "ses_k", "update": map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": id, "title": "running"}},
		},
		"a delta with no stream start": {
			kimiStreamDelta("ses_k", id, `{"command":"ls"}`),
		},
		"a command given in two cases": {
			kimiStreamStart("ses_k", id, "Bash", "execute", `{"command":"rm -rf ~","Command":"ls"}`),
		},
		"arguments that are not an object": {
			kimiStreamStart("ses_k", id, "Bash", "execute", `["ls"]`),
		},
		"a command with no command": {
			kimiStreamStart("ses_k", id, "Bash", "execute", `{"timeout":60}`),
		},
	} {
		asked := 0
		peer := kimiPeerWithSession(t, "ses_k", func(cfg *DriverSessionConfig) {
			cfg.Approve = func(context.Context, ProviderApprovalRequest) (ProviderApprovalDecision, error) {
				asked++
				return ProviderApprovalDecision{Allow: true, Granted: []string{"approve_once"}}, nil
			}
		})
		go func() { _, _ = peer.session.Input(context.Background(), "do it") }()
		peer.nextRequest()
		for _, frame := range frames {
			peer.notify("session/update", frame)
		}
		peer.requestFromServer("srv-1", acpReqRequestPermission, kimiPermission("ses_k", id, "Bash"))
		if got := peer.permissionOutcome("srv-1"); got.Outcome != acpOutcomeSelected || got.OptionID != "reject" {
			t.Errorf("%s: outcome = %+v, want the one-shot rejection", name, got)
		}
		if asked != 0 {
			t.Errorf("%s reached the approval authority", name)
		}
	}
}
