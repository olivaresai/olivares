// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package egress

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The key reaches the session proxy without crossing a process boundary: the proxy runs in
// the engine, and the helpers that bridge the session's network to it receive their policy
// in their arguments, which never hold the key (GUARDRAILS.md check 27). The helper's
// arguments, its environment and its policy JSON are read back here.
func TestKeyReachesTheProxyOnlyOverAPipe(t *testing.T) {
	policy := swapPolicy([]string{"https://127.0.0.1:47811", "http://127.0.0.1:47812"}, &refusals{})
	requireNoKeyIn := func(where string, texts ...string) {
		t.Helper()
		for _, text := range texts {
			for _, form := range keyForms(heldKey) {
				if strings.Contains(text, form) {
					t.Fatalf("the key is in %s", where)
				}
			}
		}
	}

	t.Run("native", func(t *testing.T) {
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(self, "__olivares_confine", "--landlock-v1", "{}", "tool")
		cmd.Env = []string{"PATH=/usr/bin:/bin", "OPENAI_API_KEY=" + sessionToken}
		_, release, _, err := Wrap(context.Background(), cmd, policy)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		requireNoKeyIn("the helper's arguments", cmd.Args...)
		requireNoKeyIn("the helper's environment", cmd.Env...)
		if !strings.Contains(strings.Join(cmd.Args, " "), namespaceArg) {
			t.Fatalf("the helper was not given the session network policy: %v", cmd.Args)
		}
	})

	t.Run("container", func(t *testing.T) {
		args, _, _, release, err := PrepareContainer(context.Background(), policy, []string{"tool", "--flag"})
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		requireNoKeyIn("the container relay's arguments", args...)
	})
}
