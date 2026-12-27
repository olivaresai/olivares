// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// TestNotSignedInIsOneSentenceAndOneExitCode: the CLI audit of 09b found three answers
// to one condition on a computer with no sign-in. session, tool, mcp and provider said
// "Not signed in: no server is set and no context is active (config: <path>). Sign in
// first ..." (exit 2); status and auth status said "no server: set --server,
// OLIVARES_SERVER_URL, or an active client context" (exit 1); logout said "no client
// context selected; pass --context" (exit 1). Every one now says the same sentence, without
// the config path, and exits 2.
// notSignedInCommands are the commands that answer the one sentence without a sign-in. A test
// file the Community export withholds with its command adds that command's row in its init.
var notSignedInCommands = [][]string{
	{"session", "ls"}, {"tool", "ls"}, {"provider", "ls"}, {"status"}, {"auth", "status"},
}

func TestNotSignedInIsOneSentenceAndOneExitCode(t *testing.T) {
	prepareModelstackCLITest(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("OLIVARES_DATA_DIR", t.TempDir())
	const want = "Not signed in. Sign in first: olivares login (scripts: --server or OLIVARES_SERVER_URL)"
	for _, args := range notSignedInCommands {
		_, _, err := execRoot(t, args...)
		if exitcode.From(err) != exitcode.Usage || err == nil || err.Error() != want {
			t.Errorf("olivares %s: err = %v (exit %d)\nwant %q", strings.Join(args, " "), err, exitcode.From(err), want)
		}
	}
	_, _, err := execRoot(t, "logout")
	if exitcode.From(err) != exitcode.Usage || err == nil || err.Error() != "Not signed in: there is no saved sign-in to remove." {
		t.Errorf("olivares logout: err = %v (exit %d)", err, exitcode.From(err))
	}
}

// A sign-in belongs to the account that runs the CLI. A command run with sudo said "Sign in
// first: olivares login", which signs in the person's own account and changes nothing for root.
func TestNotSignedInUnderSudoNamesTheSignInThatWorks(t *testing.T) {
	restore := processEUID
	processEUID = func() int { return 0 }
	t.Cleanup(func() { processEUID = restore })
	for sudoUser, want := range map[string]string{"ann": "Sign in first: sudo olivares login", "": "Sign in first: olivares login"} {
		t.Setenv("SUDO_USER", sudoUser)
		for _, err := range []error{notSignedIn("--server", "OLIVARES_SERVER_URL"), notSignedInTo("https://ai.example:8443", "--token-file", "OLIVARES_TOKEN")} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("SUDO_USER=%q: %q, want %q", sudoUser, err, want)
			}
		}
	}
}
