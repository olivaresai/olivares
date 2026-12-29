// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions"
)

// An agent that asks for Gemini gets Google's official tool: the launcher's Gemini CLI account
// where there is one, else their Antigravity account. A tool nobody replaced has no other.
func TestAnAgentThatAsksForGeminiStartsOnGooglesOfficialTool(t *testing.T) {
	type account struct {
		Ref      string `json:"profile_ref"`
		Driver   string `json:"driver"`
		Operable bool   `json:"operable"`
	}
	antigravity := account{"ppf_antigravity", "antigravity", true}
	for name, tc := range map[string]struct {
		tool, self string
		accounts   []account
		want       string // the account the child starts on; "" is a refusal
	}{
		"no Gemini CLI account":             {"gemini", "claude", []account{{"ppf_codex", "codex", true}, antigravity}, "ppf_antigravity"},
		"named by its key":                  {"gemini-cli", "claude", []account{antigravity}, "ppf_antigravity"},
		"a Gemini CLI account":              {"gemini", "claude", []account{antigravity, {"ppf_gemini", "gemini-cli", true}}, "ppf_gemini"},
		"a Gemini CLI account not ready":    {"gemini", "claude", []account{antigravity, {"ppf_gemini", "gemini-cli", false}}, "ppf_gemini"},
		"the calling session's Antigravity": {"gemini", "antigravity", []account{antigravity}, "ppf_parent"},
		"neither":                           {"gemini", "claude", []account{{"ppf_codex", "codex", true}}, ""},
		"another tool without an account":   {"grok", "claude", []account{antigravity}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			e := newAutonomyEdge(t)
			run := e.session.SessionRunRef
			e.module.sessions[run] = sessions.AgentSession{RunRef: run, Self: true, Tool: tc.self, PermissionMode: "acceptEdits", Status: "running"}
			e.serve = func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"items": tc.accounts})
			}
			e.call(t, "olivares_session_delegate", map[string]any{"prompt": "Check the build", "tool": tc.tool})
			if tc.want == "" {
				if len(e.launches) != 0 {
					t.Fatalf("a tool without an account started %+v", e.launches)
				}
				return
			}
			if len(e.launches) != 1 || e.launches[0].body["provider_profile_ref"] != tc.want {
				t.Fatalf("launches = %+v, want one on %s", e.launches, tc.want)
			}
		})
	}
}
