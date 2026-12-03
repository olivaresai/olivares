// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only

//go:build linux

package sessions

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

// A KEYSTROKE IS TYPED EXACTLY ONCE. A console sends its input with its tab's stream id and
// a number per request, and sends a request again when its answer is lost: the engine types
// each input once, in order, and answers a repeat as already applied.
func TestTerminalTypesAStreamsInputOnceInOrder(t *testing.T) {
	m, tenant, st, folder := terminalHarness(t)
	term := startTestTerminal(t, m, tenant, folder.WorkspaceRef)
	ctx := context.Background()

	// The engine applies input 1; its answer is lost and the console sends it again.
	if applied, err := term.sendInStream(ctx, "tab-a", 1, "echo once-$((1+1))\r"); err != nil || !applied {
		t.Fatalf("first input = %v %v, want applied", applied, err)
	}
	if applied, err := term.sendInStream(ctx, "tab-a", 1, "echo once-$((1+1))\r"); err != nil || applied {
		t.Fatalf("the same input sent again = %v %v, want already applied and nothing typed", applied, err)
	}
	// A number skipped is refused, so the console sends the one before it first.
	var refused *runErr
	if _, err := term.sendInStream(ctx, "tab-a", 3, "echo skipped\r"); !errors.As(err, &refused) || refused.status != http.StatusConflict {
		t.Fatalf("an input that skips a number = %v, want 409", err)
	}
	// Another tab of the same person is another stream: its input 1 is its own.
	if applied, err := term.sendInStream(ctx, "tab-b", 1, "echo other-$((2+2))\r"); err != nil || !applied {
		t.Fatalf("another tab's first input = %v %v, want applied", applied, err)
	}
	if applied, err := term.sendInStream(ctx, "tab-a", 2, "echo next-$((3+3))\r"); err != nil || !applied {
		t.Fatalf("the next input of the first tab = %v %v, want applied", applied, err)
	}
	readUntil(t, term, "next-6")

	commands := auditActions(t, st, tenant)["sessions.terminal.command"]
	count := func(line string) int {
		want := terminalPayloadHash(terminalLineInput{ref: folder.WorkspaceRef, terminal: term.id, line: line})
		n := 0
		for _, h := range commands {
			if hasHash([][]byte{h}, want) {
				n++
			}
		}
		return n
	}
	for line, want := range map[string]int{
		"echo once-$((1+1))": 1, "echo other-$((2+2))": 1, "echo next-$((3+3))": 1, "echo skipped": 0,
	} {
		if got := count(line); got != want {
			t.Errorf("%q ran %d times, want %d", line, got, want)
		}
	}
}
