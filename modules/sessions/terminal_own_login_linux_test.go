// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// B1 §2.4 (row 49, state of 2026-11-12 step 5): the vendor's tool a person types in their own
// terminal uses that person's own account of it, as their session does: the shell's
// CLAUDE_CONFIG_DIR is the configuration home of their own Claude Code account on this
// node, which the shell may write (a sign-in from the terminal lands there). Another
// person's terminal is pointed at no such home and cannot read hers. A terminal opened from
// a session is left without it: the agent's text runs there.
func TestTheTerminalsVendorToolUsesThePersonsOwnLogin(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	m, st, tenant, _ := newRuntimeHarness(t, WithConfinement([]string{data}, false))
	m.UseExecutionEnvironmentRef(testEnvRef)
	m.UseAccountsRoot(filepath.Join(data, "accounts"))
	folder := mkWorkspace(t, m, tenant, CreateWorkspaceParams{})
	req, luisID := accountRetirementRequest(t, st, tenant)
	anaID := req.User
	account, err := m.CreateProviderAccount(ctx, auth.Principal{}, tenant, CreateProviderAccountInput{Driver: "claude", Name: "ana-claude"})
	if err != nil {
		t.Fatal(err)
	}
	accountRetirementSet(t, st, tenant, providerProfileKind, "profile_ref", account.Ref, "owner_ref", anaID.String())
	config := acctRow(t, m, tenant, account.Ref).String(colPPConfigHome)
	if real, err := filepath.EvalSymlinks(config); err == nil {
		config = real
	}
	start := func(id model.ID) *terminal {
		t.Helper()
		term, err := m.startTerminal(ctx, tenant, folder.WorkspaceRef, terminalWho{Actor: "user:" + id.String(), Kind: model.ActorUser}, 24, 80)
		if err != nil {
			t.Fatalf("start a terminal: %v", err)
		}
		t.Cleanup(func() { term.close("test") })
		return term
	}

	ana := start(anaID)
	got := shellSays(t, ana, "anaconfig", "$CLAUDE_CONFIG_DIR")
	if real, err := filepath.EvalSymlinks(got); err == nil {
		got = real
	}
	if got != config {
		t.Fatalf("Ana's terminal has CLAUDE_CONFIG_DIR=%q, want her own account's home %q", got, config)
	}
	if rc := shellSays(t, ana, "anawrite", `$(echo signed > "$CLAUDE_CONFIG_DIR/.terminal-probe"; echo $?)`); rc != "0" {
		t.Fatalf("Ana's terminal could not write her own account's home: rc %s", rc)
	}

	luis := start(luisID)
	if got := shellSays(t, luis, "luisconfig", "$CLAUDE_CONFIG_DIR"); got == config {
		t.Fatal("Luis's terminal is pointed at Ana's own account")
	}
	if read := shellSays(t, luis, "luisread", `$(cat `+config+`/.terminal-probe 2>/dev/null; echo :$?)`); read != ":1" {
		t.Fatalf("Luis's terminal read Ana's account home: %q, want a refusal (:1)", read)
	}
}

// Row 49, the other vendor tools: Gemini CLI, OpenCode and Cursor CLI typed in a person's own
// terminal use that person's own account of each, as their session does. Gemini CLI is pointed
// by its own variable (GEMINI_CLI_HOME names the home that holds .gemini). OpenCode and Cursor
// keep their login under HOME, which in the terminal is the person's own home, so the
// terminal runs each through a launcher beside that home that starts it with the account's HOME
// and configuration home (and, for OpenCode, its XDG directories): what their session gets.
// Another person's terminal runs neither tool on her accounts.
func TestTheTerminalsOtherVendorToolsUseThePersonsOwnLogin(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	m, st, tenant, _ := newRuntimeHarness(t, WithConfinement([]string{data}, false))
	m.UseExecutionEnvironmentRef(testEnvRef)
	m.UseAccountsRoot(filepath.Join(data, "accounts"))
	folder := mkWorkspace(t, m, tenant, CreateWorkspaceParams{})
	req, luisID := accountRetirementRequest(t, st, tenant)
	anaID := req.User
	homes := map[string][2]string{}
	for _, driver := range []string{providerDriverGemini, providerDriverOpenCode, providerDriverCursor} {
		account, err := m.CreateProviderAccount(ctx, auth.Principal{}, tenant, CreateProviderAccountInput{Driver: driver, Name: "ana-" + driver})
		if err != nil {
			t.Fatalf("create Ana's %s account: %v", driver, err)
		}
		accountRetirementSet(t, st, tenant, providerProfileKind, "profile_ref", account.Ref, "owner_ref", anaID.String())
		row := acctRow(t, m, tenant, account.Ref)
		homes[driver] = [2]string{row.String(colPPConfigHome), row.String(colPPUserHome)}
	}
	// The managed tools the terminal may run: stand-ins that say which homes they were started with.
	bin := t.TempDir()
	for name, says := range map[string]string{
		"opencode": `$HOME|$XDG_DATA_HOME|$OPENCODE_CONFIG_DIR`,
		"agent":    `$HOME|$CURSOR_CONFIG_DIR`,
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\necho \""+says+"\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tools := []string{filepath.Join(bin, "opencode"), filepath.Join(bin, "agent")}
	start := func(id model.ID) *terminal {
		t.Helper()
		term, err := m.startTerminal(ctx, tenant, folder.WorkspaceRef, terminalWho{Actor: "user:" + id.String(), Kind: model.ActorUser}, 24, 80, tools...)
		if err != nil {
			t.Fatalf("start a terminal: %v", err)
		}
		t.Cleanup(func() { term.close("test") })
		return term
	}

	ana := start(anaID)
	gemini, opencode, cursor := homes[providerDriverGemini], homes[providerDriverOpenCode], homes[providerDriverCursor]
	if got := realPathOr(shellSays(t, ana, "anagemini", "$GEMINI_CLI_HOME")); got != realPathOr(filepath.Dir(gemini[0])) {
		t.Errorf("Ana's terminal has GEMINI_CLI_HOME=%q, want the home that holds her own account's .gemini %q", got, filepath.Dir(gemini[0]))
	}
	if rc := shellSays(t, ana, "anagwrite", `$(echo signed > "$GEMINI_CLI_HOME/.gemini/.terminal-probe"; echo $?)`); rc != "0" {
		t.Errorf("Ana's terminal could not write her own Gemini CLI account's home: rc %s", rc)
	}
	want := opencode[1] + "|" + filepath.Join(opencode[1], ".local", "share") + "|" + opencode[0]
	if got := shellSays(t, ana, "anaopencode", "$(opencode)"); got != want {
		t.Errorf("OpenCode in Ana's terminal started with %q, want her own account's %q", got, want)
	}
	if got := shellSays(t, ana, "anacursor", "$(agent)"); got != cursor[1]+"|"+cursor[0] {
		t.Errorf("Cursor CLI in Ana's terminal started with %q, want her own account's %q", got, cursor[1]+"|"+cursor[0])
	}

	// The launchers are the engine's, beside Ana's home and not in it (the engine writes nothing
	// in a person's home): her shell runs them and cannot rewrite them.
	home := realPathOr(shellSays(t, ana, "anahome", "$HOME"))
	for _, tool := range []string{"opencode", "agent"} {
		launcher := realPathOr(shellSays(t, ana, "ana"+tool+"path", "$(command -v "+tool+")"))
		if launcher == "" || strings.HasPrefix(launcher, home+"/") {
			t.Errorf("%s in Ana's terminal runs from %q, want a launcher outside her home %q", tool, launcher, home)
		}
		if rc := shellSays(t, ana, "ana"+tool+"rewrite", `$(echo exit >> "$(command -v `+tool+`)" 2>/dev/null; echo $?)`); rc == "0" {
			t.Errorf("Ana's shell rewrote the engine's %s launcher", tool)
		}
	}
	if _, err := os.Lstat(filepath.Join(home, ".olivares")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the engine wrote in Ana's home: %s/.olivares: %v", home, err)
	}

	luis := start(luisID)
	if got := shellSays(t, luis, "luisgemini", "$GEMINI_CLI_HOME"); got != "" {
		t.Errorf("Luis's terminal has GEMINI_CLI_HOME=%q, want none", got)
	}
	for _, tool := range []string{"opencode", "agent"} {
		if got := shellSays(t, luis, "luis"+tool, "$("+tool+")"); strings.Contains(got, opencode[1]) || strings.Contains(got, cursor[1]) {
			t.Errorf("%s in Luis's terminal started on Ana's account: %q", tool, got)
		}
	}
}

// realPathOr is path with its links resolved, or path as it is when it cannot be.
func realPathOr(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}
