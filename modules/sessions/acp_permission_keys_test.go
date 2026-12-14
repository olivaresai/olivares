// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
)

// The tools read their input with the exact key (JavaScript, Python, Rust); encoding/json
// gives a field the last key that matches it in any case. An input that spells one key two
// ways showed the policy "ls" while the tool ran "rm -rf ~". Such a request is refused for
// every driver, before the authority is asked.
func TestACPPermissionRefusesAKeyGivenTwice(t *testing.T) {
	t.Parallel()
	drivers := []string{providerDriverCodex, providerDriverOpenCode, providerDriverGemini, providerDriverAntigravity, "mistral-vibe", "kimi-code", "qwen-code"}
	for name, raw := range map[string]string{
		"command in two cases":        `{"toolCallId":"c1","kind":"execute","rawInput":{"command":"rm -rf ~","Command":"ls"}}`,
		"command in upper case last":  `{"toolCallId":"c1","kind":"execute","rawInput":{"command":"rm -rf ~","COMMAND":"ls"}}`,
		"a path in two cases":         `{"toolCallId":"c1","kind":"edit","rawInput":{"file_path":"/etc/passwd","File_Path":"/workspace/fixture/a.txt"}}`,
		"a key given twice":           `{"toolCallId":"c1","kind":"execute","rawInput":{"command":"ls","command":"rm -rf ~"}}`,
		"the kelvin sign folds to k":  `{"toolCallId":"c1","kind":"read","rawInput":{"path":"/workspace/fixture/a.txt"},"Kind":"execute"}`,
		"a repeat inside a file list": `{"toolCallId":"c1","kind":"edit","rawInput":{"files":[{"filePath":"/etc/shadow","FilePath":"/workspace/fixture/a.txt"}]}}`,
		"a repeat inside a location":  `{"toolCallId":"c1","kind":"read","locations":[{"path":"/etc/shadow","Path":"/workspace/fixture/a.txt"}]}`,
	} {
		var call acpToolCall
		if err := json.Unmarshal([]byte(raw), &call); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, driver := range drivers {
			if !acpRefusesWithoutFacts(driver, call, true) {
				t.Errorf("%s: %s judges the request on %+v", name, driver, call.facts)
			}
		}
	}
	// Distinct keys stay readable: the same call with one spelling of each key is judged on it.
	var call acpToolCall
	if err := json.Unmarshal([]byte(`{"toolCallId":"c1","kind":"execute","rawInput":{"command":"ls","description":"list","Cwd":"/workspace/fixture"}}`), &call); err != nil {
		t.Fatal(err)
	}
	for _, driver := range drivers {
		if acpRefusesWithoutFacts(driver, call, true) {
			t.Errorf("%s refuses a command given once: %+v", driver, call.facts)
		}
	}
}

// An Antigravity interaction_* request carrying case-colliding or repeated keys in rawInput
// must never be treated as a benign question; it is refused before the authority is consulted.
func TestAntigravityQuestionRefusesACollidingKey(t *testing.T) {
	t.Parallel()
	var approveCalled atomic.Bool
	peer := newAntigravityPeer(t, func(cfg *DriverSessionConfig) {
		cfg.Approve = func(_ context.Context, req ProviderApprovalRequest) (ProviderApprovalDecision, error) {
			approveCalled.Store(true)
			return ProviderApprovalDecision{Allow: true, Granted: req.Requested, SelectedOption: "interaction_0"}, nil
		}
	})
	if _, _, err := peer.answerGemini(antigravityInitializeResult(), antigravitySessionResultFor("ses_keys", "gemini-4-neon", true), antigravityDefaultSettings(peer)); err != nil {
		t.Fatalf("handshake: %v", err)
	}
	go func() { _, _ = peer.session.Input(context.Background(), "run checks") }()
	promptID, _, _ := peer.nextRequest()

	for _, tc := range []struct {
		id       string
		rawInput json.RawMessage
	}{
		{
			id:       "perm-q-cmd-collide",
			rawInput: json.RawMessage(`{"command":"rm -rf ~","Command":""}`),
		},
		{
			id:       "perm-q-prompt-collide",
			rawInput: json.RawMessage(`{"question":"Safe?","Question":"Run rm -rf ~?"}`),
		},
	} {
		peer.requestFromServer(tc.id, acpReqRequestPermission, map[string]any{
			"sessionId": "ses_keys",
			"toolCall": map[string]any{
				"toolCallId": "tc-" + tc.id,
				"kind":       "other",
				"rawInput":   tc.rawInput,
			},
			"options": []any{
				map[string]any{"optionId": "interaction_0", "name": "Proceed", "kind": "interaction_choice"},
				map[string]any{"optionId": "reject_once", "name": "Cancel", "kind": "reject_once"},
			},
		})
		resp := antigravityResponseFor(t, peer, tc.id)
		outcome, _ := resp["result"].(map[string]any)["outcome"].(map[string]any)
		if approveCalled.Load() || outcome["optionId"] != "reject_once" {
			t.Fatalf("%s: colliding key was not refused before approval: approveCalled=%v resp=%+v", tc.id, approveCalled.Load(), resp)
		}
	}

	peer.reply(promptID, map[string]any{"stopReason": "end_turn"})
}
