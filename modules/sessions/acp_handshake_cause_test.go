// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"fmt"
	"strings"
	"sync"
	"testing"
)

// A tool that refuses session/new (or initialize) gave the person «the provider refused
// session/new for this launch» and left the engine's log with no reason at all. The answer
// still keeps the tool's own words out; the log now says which step, the tool's error code
// and its message, one line, bounded, with anything shaped like a credential masked.
func TestACPHandshakeRefusalLogsTheToolsReason(t *testing.T) {
	t.Parallel()
	for _, step := range []string{acpMethodInitialize, acpMethodSessionNew} {
		var mu sync.Mutex
		var logged []string
		m := registryAgentsMeasured(t)["glm-agent"]
		peer := newRegistryAgentPeer(t, "glm-agent", func(cfg *DriverSessionConfig) {
			cfg.Warn = func(msg string, args ...any) {
				mu.Lock()
				defer mu.Unlock()
				logged = append(logged, msg+" "+fmt.Sprint(args...))
			}
		})
		_, _, err := peer.answerGemini(m.Initialize, m.SessionNew, map[string]func(int64){
			step: func(id int64) {
				peer.replyError(id, -32603, "MCP server olivares failed: 403 Forbidden\nwith Bearer sk-live-abcdef0123456789 attached")
			},
		})
		if err == nil || !strings.Contains(err.Error(), "the provider refused "+step+" for this launch") {
			t.Fatalf("%s: err = %v, want the unchanged refusal", step, err)
		}
		if !strings.Contains(err.Error(), "the server's log has the tool's own reason") {
			t.Fatalf("%s: the answer does not say where the reason is: %v", step, err)
		}
		if strings.Contains(err.Error(), "403") {
			t.Fatalf("%s: the answer carries the tool's own words: %v", step, err)
		}
		mu.Lock()
		all := strings.Join(logged, "\n")
		mu.Unlock()
		if !strings.Contains(all, step) || !strings.Contains(all, "-32603") || !strings.Contains(all, "MCP server olivares failed: 403 Forbidden") {
			t.Fatalf("%s: the log does not say why: %q", step, all)
		}
		if strings.Contains(all, "sk-live-abcdef0123456789") || strings.Contains(all, "\nwith") {
			t.Fatalf("%s: the log carries a credential or a second line: %q", step, all)
		}
	}
}
