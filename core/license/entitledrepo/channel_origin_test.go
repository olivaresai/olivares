// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package entitledrepo

import (
	"strings"
	"testing"
)

// The package credential reaches plain http only at a literal loopback address on a host whose root opted in; any
// other plain-http origin is refused before a file holding the credential exists, and https is written as before.
func TestChannelFilesPlainHTTPOnlyToALoopbackAddress(t *testing.T) {
	managers := []string{ManagerAPT, ManagerDNF, ManagerZypper}
	for _, origin := range []string{"http://127.0.0.1:8787", "http://127.8.9.10:8787", "http://[::1]:8787"} {
		for _, m := range managers {
			files, err := ChannelFilesForOrigin(m, origin, "license", "tok123", true)
			if err != nil {
				t.Fatalf("%s %s: loopback http refused: %v", m, origin, err)
			}
			named := false
			for _, f := range files {
				named = named || strings.Contains(string(f.Content), origin+"/connect/v2/")
			}
			if !named {
				t.Fatalf("%s %s: no file names the channel with its http:// scheme", m, origin)
			}
		}
	}
	refused := []string{
		"http://licenses.olivares.ai", "http://10.0.0.5:8787", "http://localhost:8787", "http://LOCALHOST:8787",
		"http://127.0.0.1.nip.io:8787", "http://0.0.0.0:8787", "http://[fe80::1]:8787", "http://[::]:8787",
	}
	for _, origin := range refused {
		for _, m := range managers {
			for _, allow := range []bool{true, false} {
				files, err := ChannelFilesForOrigin(m, origin, "license", "tok123", allow)
				if err == nil || files != nil {
					t.Fatalf("%s %s (allow %v): plain http accepted", m, origin, allow)
				}
				if !strings.Contains(err.Error(), "plain http") || strings.Contains(err.Error(), "tok123") {
					t.Fatalf("%s %s: the refusal does not say why, or carries the credential: %v", m, origin, err)
				}
			}
		}
	}
	for _, origin := range []string{"http://127.0.0.1:8787", "http://[::1]:8787"} {
		if _, err := ChannelFiles(ManagerAPT, origin, "license", "tok123"); err == nil {
			t.Fatalf("%s accepted without the root opt-in", origin)
		}
	}
	for _, m := range managers {
		files := mustChannelFiles(t, m, "https://licenses.olivares.ai")
		for _, f := range files {
			text := string(f.Content)
			if strings.Contains(text, "http://") {
				t.Fatalf("%s %s: an https channel names http://: %q", m, f.Path, text)
			}
			if f.Path == APTAuth && !strings.HasPrefix(text, "machine licenses.olivares.ai/connect/v2/apt/ login license password tok123\n") {
				t.Fatalf("https APT auth changed: %q", text)
			}
		}
	}
}
