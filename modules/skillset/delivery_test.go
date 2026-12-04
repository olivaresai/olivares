// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package skillset

import (
	"net/http"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/driverfacts"
)

func TestRefuseDeliveryIsTheLaunchRule(t *testing.T) {
	for _, c := range []struct {
		name   string
		tool   string
		remote bool
		kinds  []string
		status int
		reason string
	}{
		{"nothing assigned", "cursor", true, nil, 0, ""},
		{"Claude Code takes every kind", "claude", false, []string{"", "agent", "command", "rule"}, 0, ""},
		{"OpenCode takes every kind", "opencode", false, []string{"rule", "", "command"}, 0, ""},
		{"Codex takes skills", "codex", false, []string{"", ""}, 0, ""},
		{"Codex names the first component kind", "codex", false, []string{"", "rule", "command"}, http.StatusServiceUnavailable, `assigned command content cannot be delivered to "Codex": no documented native delivery`},
		{"Gemini CLI takes no agents", "gemini-cli", false, []string{"agent"}, http.StatusServiceUnavailable, `assigned agent content cannot be delivered to "Gemini CLI": no documented native delivery`},
		{"Cursor CLI has no skills folder", "cursor", false, []string{""}, http.StatusServiceUnavailable, `assigned skills cannot be delivered to "Cursor CLI": no documented native skills folder`},
		{"a tool the engine does not know", "other-tool", false, []string{""}, http.StatusServiceUnavailable, `assigned skills cannot be delivered to "other-tool": no documented native skills folder`},
		{"a remote session takes no files", "claude", true, []string{""}, http.StatusConflict, "remote sessions do not support centrally assigned skill files"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := RefuseDelivery(c.tool, c.remote, c.kinds)
			if c.status == 0 {
				if got != nil {
					t.Fatalf("refused: %d %q", got.Status, got.Reason)
				}
				return
			}
			if got == nil || got.Status != c.status || got.Reason != c.reason || got.Error() != c.reason {
				t.Fatalf("refusal = %+v, want %d %q", got, c.status, c.reason)
			}
		})
	}
}

func TestDeliveredKindsFollowTheRuleForEveryTool(t *testing.T) {
	want := map[string][]string{
		"claude": {"skill", "agent", "command", "rule"}, "opencode": {"skill", "agent", "command", "rule"},
		"codex": {"skill"}, "grok": {"skill"}, "gemini-cli": {"skill"}, "antigravity": {"skill"}, "cursor": {}, "ollama": {},
		// The ACP Registry tools document no native skills folder except Qwen Code (.agents/skills).
		"muse-code": {}, "qwen-code": {"skill"}, "mistral-vibe": {}, "kimi-code": {}, "glm-agent": {}, "github-copilot": {},
	}
	for _, f := range driverfacts.All() {
		got := DeliveredKinds(f.Key)
		expected, listed := want[f.Key]
		if !listed {
			t.Fatalf("%s is not in this test's table: add what a session of it receives", f.Key)
		}
		if got == nil || !slices.Equal(got, expected) {
			t.Fatalf("%s receives %q, want %q", f.Key, got, expected)
		}
	}
}
