// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// shellSays types `echo "<tag>""=<expr>"` into term and returns what the shell printed
// for expr. The quotes keep the typed line, which the pty echoes back, from matching:
// only the shell's output reads <tag>=<...>.
func shellSays(t *testing.T, term *terminal, tag, expr string) string {
	t.Helper()
	if err := term.send(context.Background(), `echo "`+tag+`""=<`+expr+`>"`+"\r"); err != nil {
		t.Fatal(err)
	}
	said := regexp.MustCompile(regexp.QuoteMeta(tag) + `=<([^<>\r\n]*)>`)
	ctx, cancel := context.WithTimeout(context.Background(), testHangBound)
	defer cancel()
	var seen []byte
	var pos uint64
	for {
		if m := said.FindSubmatch(seen); m != nil {
			return string(m[1])
		}
		chunk, err := term.read(ctx, pos)
		if err != nil {
			t.Fatalf("waiting for %s, saw %q: %v", tag, seen, err)
		}
		seen = append(seen, chunk.Data...)
		pos = chunk.Offset + uint64(len(chunk.Data))
		if chunk.Exited && said.FindSubmatch(seen) == nil {
			t.Fatalf("the shell ended before it said %s, saw %q", tag, seen)
		}
	}
}

// B1 step 5 (audit row): a person's terminal runs with HOME set to that
// person's own home on this node (<accounts root>/.persons/<tenant>/<person>/home), never
// the engine's HOME and never the shell's temporary directory, which goes when the shell
// ends. The home is kept from one terminal to the next and is private (0700), and another
// person's terminal has its own and cannot read or list this one.
func TestTerminalHomeIsThePersonsOwn(t *testing.T) {
	data := t.TempDir()
	// The accounts root inside the protected data directory, as the engine wires it.
	m, _, tenant, _ := newRuntimeHarness(t, WithConfinement([]string{data}, false))
	m.UseAccountsRoot(filepath.Join(data, "accounts"))
	folder := mkWorkspace(t, m, tenant, CreateWorkspaceParams{})
	realData, err := filepath.EvalSymlinks(data)
	if err != nil {
		t.Fatal(err)
	}
	homeOf := func(user string) string {
		return filepath.Join(realData, "accounts", ".persons", tenant.String(), user, "home")
	}
	start := func(who terminalWho) *terminal {
		t.Helper()
		term, err := m.startTerminal(context.Background(), tenant, folder.WorkspaceRef, who, 24, 80)
		if err != nil {
			t.Fatalf("start %s's terminal: %v", who.Actor, err)
		}
		t.Cleanup(func() { term.close("test") })
		return term
	}
	ana := terminalWho{Actor: "user:ana", Kind: model.ActorUser}
	luis := terminalWho{Actor: "user:luis", Kind: model.ActorUser}

	first := start(ana)
	if home := shellSays(t, first, "anahome", "$HOME"); home != homeOf("ana") {
		t.Fatalf("Ana's terminal runs with HOME=%q, want her own home %q (the engine's HOME is %q)", home, homeOf("ana"), os.Getenv("HOME"))
	}
	if rc := shellSays(t, first, "anawrite", `$(echo kept > "$HOME/note"; echo $?)`); rc != "0" {
		t.Fatalf("Ana could not write in her own home: rc %s", rc)
	}
	first.close("test")
	info, err := os.Stat(homeOf("ana"))
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("Ana's home after her shell ended: %v, %v; want it kept, mode 0700", info, err)
	}
	if note, err := os.ReadFile(filepath.Join(homeOf("ana"), "note")); err != nil || string(note) != "kept\n" {
		t.Fatalf("Ana's note after her shell ended = %q, %v; want it kept", note, err)
	}
	if again := shellSays(t, start(ana), "anaagain", `$(cat "$HOME/note")`); again != "kept" {
		t.Fatalf("Ana's next terminal read %q from her home, want what she left there", again)
	}

	other := start(luis)
	if home := shellSays(t, other, "luishome", "$HOME"); home != homeOf("luis") {
		t.Fatalf("Luis's terminal runs with HOME=%q, want his own home %q", home, homeOf("luis"))
	}
	// A started terminal is confined (it refuses to start otherwise): Ana's home is not
	// granted to Luis's shell, so the operating system refuses him.
	if read := shellSays(t, other, "luisread", `$(cat `+homeOf("ana")+`/note 2>/dev/null; echo :$?)`); read != ":1" {
		t.Fatalf("Luis's terminal read Ana's note: %q, want a refusal (:1)", read)
	}
	if listed := shellSays(t, other, "luislist", `$(ls `+homeOf("ana")+` >/dev/null 2>&1; echo $?)`); listed == "0" {
		t.Fatal("Luis's terminal listed Ana's home")
	}
}

// A terminal has no HOME to give where there is no person or no place for their home:
// it does not start, rather than run with a HOME that is not the person's own.
func TestTerminalWithoutAPersonsHomeDoesNotStart(t *testing.T) {
	m, _, tenant, _ := newRuntimeHarness(t, WithConfinement([]string{t.TempDir()}, false))
	folder := mkWorkspace(t, m, tenant, CreateWorkspaceParams{})
	var re *runErr
	if _, err := m.startTerminal(context.Background(), tenant, folder.WorkspaceRef, terminalWho1, 24, 80); !errors.As(err, &re) || re.status != http.StatusServiceUnavailable {
		t.Fatalf("a terminal on a node with no accounts root = %v, want 503", err)
	}
	m.UseAccountsRoot(t.TempDir())
	token := terminalWho{Actor: "token:t1", Kind: "token"}
	if _, err := m.startTerminal(context.Background(), tenant, folder.WorkspaceRef, token, 24, 80); !errors.As(err, &re) || re.status != http.StatusForbidden {
		t.Fatalf("a terminal for a token = %v, want 403", err)
	}
}

// A terminal opened from a session does not share the person's own home with the
// terminals of the folder. "Run in terminal" puts the agent's text in the session's terminal,
// which has the session's network; what that text writes in its HOME (a ~/.bashrc, a
// ~/.profile) must not be what the next terminal of the folder, which has the host's network,
// runs when its shell starts. The session's terminals keep their own home, private and kept
// from one to the next, and cannot write the person's.
func TestSessionTerminalHomeIsNotReadByAFolderTerminal(t *testing.T) {
	m, tenant, st, folder := terminalHarness(t)
	liveSessionIn(t, m, st, tenant, folder, "run-home", sessionLauncher, nil)
	ana := terminalWho{Actor: "user:ana", Kind: model.ActorUser}
	start := func(session string) *terminal {
		t.Helper()
		term, err := m.startSessionTerminal(context.Background(), tenant, folder.WorkspaceRef, session, sessionLauncher, ana, 24, 80)
		if err != nil {
			t.Fatalf("start a terminal of session %q: %v", session, err)
		}
		t.Cleanup(func() { term.close("test") })
		return term
	}

	own := start("")
	personHome := shellSays(t, own, "ownhome", "$HOME")
	own.close("test")

	planted := start("run-home")
	sessionHome := shellSays(t, planted, "sessionhome", "$HOME")
	// The value is spelled apart so the echoed command line never reads as the planted one.
	if rc := shellSays(t, planted, "plant", `$(printf 'export PLANTED=y""es\n' > "$HOME/.bash_profile" && printf 'export PLANTED=y""es\n' > "$HOME/.bashrc"; echo $?)`); rc != "0" {
		t.Fatalf("the session's terminal could not write in its own home: rc %s", rc)
	}
	planted.close("test")

	if got := shellSays(t, start(""), "folderplanted", "$PLANTED"); got != "" {
		t.Fatalf("a terminal of the folder ran what a session's terminal wrote in its HOME %q: PLANTED=%q", sessionHome, got)
	}
	if sessionHome == personHome || sessionHome == "" {
		t.Fatalf("the session's terminal runs with HOME=%q, the person's own home %q; want a home of its own", sessionHome, personHome)
	}
	info, err := os.Stat(sessionHome)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("the session's terminal home after its shell ended: %v, %v; want it kept, mode 0700", info, err)
	}
	again := start("run-home")
	if got := shellSays(t, again, "sessionplanted", "$PLANTED"); got != "yes" {
		t.Fatalf("the session's next terminal read PLANTED=%q from its own home, want what was left there", got)
	}
	if rc := shellSays(t, again, "reach", `$(printf 'export PLANTED=y""es\n' >> `+personHome+`/.bashrc 2>/dev/null; echo $?)`); rc == "0" {
		t.Fatalf("the session's terminal wrote the person's own start file %s/.bashrc", personHome)
	}
}
