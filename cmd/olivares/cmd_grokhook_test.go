// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"strings"
	"testing"
)

// The command has to be REGISTERED at the root, not merely exist. A command that compiles and
// nobody mounts is exactly the defect that already cost us a 4484 s run with the
// connector: wired, green and not offered.
func TestGrokHookIsMountedAtTheRoot(t *testing.T) {
	t.Parallel()

	root := newRootCmd()
	var seen bool
	for _, c := range root.Commands() {
		if c.Name() == "grok-hook" {
			seen = true
			if c.Short == "" {
				t.Fatal("a command without Short does not appear usable in the help")
			}
		}
	}
	if !seen {
		t.Fatal("grok-hook is not mounted at the root: it exists and nobody can reach it")
	}
	// Positive control of the sweep: if `Commands()` came back empty, the loop would pass on its own.
	if len(root.Commands()) < 5 {
		t.Fatalf("the root only mounts %d commands: the sweep examined nothing", len(root.Commands()))
	}
}

// ⛔ WITHOUT A CONTROL PLANE, AN EVENT WITHOUT A VETO EXITS 0 AND STILL LEAVES A TRACE. It is the path that
// tests the three pieces together —command, client and render— and the only deny-closed that can be
// exercised IN PROCESS: the one for `pre_tool_use` ends in `os.Exit(2)`, which would kill the test
// binary itself.
//
// ⚠ That gap is stated and not covered up: exit 2 is covered by a BINARY test, like the
// `codexhookpep_e2e_test.go` of the sibling. Everything else on the path is verified here.
func TestGrokHookDenyClosedWithoutEndpointLeavesTraceAndDoesNotBlock(t *testing.T) {
	t.Parallel()

	root := newRootCmd()
	var out, errb bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errb)
	root.SetIn(strings.NewReader(`{"hookEventName":"stop","sessionId":"s-1"}`))
	root.SetArgs([]string{"grok-hook"})

	if _, err := root.ExecuteC(); err != nil {
		t.Fatalf("an event without a veto cannot return an error: %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("without a veto there is no body for the agent to read: %q", out.String())
	}
	// The phrase is emitted by `session.render` (hookclient.go:149) and is the SAME one that its sibling asserts,
	// `TestInexpressibleDenyGoesToStderrEvenIfItBlocksNothing` (hookclient_test.go:119). It has been in English
	// since 1629672cb («emit user-facing diagnostics in English»), which updated every test in
	// `connectors/grok/` and missed this one, which lives in another package.
	if !strings.Contains(errb.String(), "nothing was blocked") {
		t.Fatalf("the refusal has to reach the operator saying that it prevented nothing: %q", errb.String())
	}
	if !strings.Contains(errb.String(), "deny-closed") {
		t.Fatalf("and it has to say why: %q", errb.String())
	}
}
