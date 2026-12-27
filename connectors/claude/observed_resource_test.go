// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claude

import (
	"strings"
	"testing"

	"github.com/olivaresai/olivares/sdk/model"
)

// What an access is recorded as names the program a command starts, without the operator
// after it, and the skill that ran. The policy decision keeps the reference its rules were
// written against.
func TestObservedResource(t *testing.T) {
	for _, tc := range []struct {
		tool, field, input, kind, ref string
	}{
		{"Bash", "command", "pwd; ls", "shell", "pwd"},
		{"Bash", "command", "git status && go test ./...", "shell", "git"},
		{"Bash", "command", "TOKEN=abc curl https://x.example", "shell", "curl"},
		{"Bash", "command", "if true; then ls; fi", "shell", "shell"},
		{"Skill", "skill", "plugin:release-notes", "claude.skill", "plugin:release-notes"},
		{"Skill", "skill", "", "claude.tool", "Skill"},
		{"Skill", "skill", "two\nlines", "claude.tool", "Skill"},
		{"Skill", "skill", strings.Repeat("x", 4096), "claude.tool", "Skill"},
		{"Read", "file_path", "/srv/a.txt", "file", "/srv/a.txt"},
	} {
		input := map[string]any{tc.field: tc.input}
		if kind, ref, _ := observedResource(tc.tool, input); kind != tc.kind || ref != tc.ref {
			t.Errorf("observedResource(%s %q) = %s %q, want %s %q", tc.tool, tc.input, kind, ref, tc.kind, tc.ref)
		}
	}
	if _, ref, mode := resourceFromTool("Bash", map[string]any{"command": "pwd; ls"}); ref != "pwd;" || mode != model.ModeUnknown {
		t.Errorf("the policy's reference changed to %q %s: a stored rule would match another command", ref, mode)
	}
	if kind, ref, _ := resourceFromTool("Skill", map[string]any{"skill": "release-notes"}); kind != "claude.tool" || ref != "Skill" {
		t.Errorf("the policy's reference of a skill changed to %s %s", kind, ref)
	}
}
