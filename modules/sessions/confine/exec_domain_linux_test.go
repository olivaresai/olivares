// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"os"
	"path/filepath"
	"testing"
)

// A launch that names the terminal's domain on a host that cannot confine gets what
// CommandInFolder gives it there: a plain command and State ModeNone, so the session runner
// answers 502 with the sentence that names the fix, not a 500 ( review, finding 1).
func TestReview5544NamedDomainKeepsTheAnswerOfAHostWithoutLandlock(t *testing.T) {
	query := probe
	t.Cleanup(func() { probe = query })
	probe = func() State { return State{Mode: ModeNone, Reason: "no Landlock"} }
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	folder, err := OpenDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer folder.Close()
	want, wantState, wantErr := CommandInFolder(t.Context(), Policy{ReadWrite: []string{dir}}, false, folder, nil, nil, nil, "/bin/sh")
	if wantErr != nil || want == nil || wantState.Mode != ModeNone {
		t.Fatalf("CommandInFolder without Landlock = %v, %+v, %v; want a plain command and ModeNone", want, wantState, wantErr)
	}
	cmd, state, err := CommandWithExecDomain(t.Context(), Policy{ReadWrite: []string{dir}}, false, folder, nil, nil, nil, TerminalDomain, "/bin/sh")
	if err != nil || cmd == nil || state.Mode != ModeNone {
		t.Fatalf("CommandWithExecDomain(TerminalDomain) without Landlock = %v, %+v, %v; want what CommandInFolder gives: a plain command and ModeNone", cmd, state, err)
	}
	if state.Reason != wantState.Reason {
		t.Fatalf("the state names %q, want %q", state.Reason, wantState.Reason)
	}
}

// The branches that hold something refuse a launch on a host that cannot confine, with the
// State the session runner reads to answer 502 with the fix.
func TestHeldGrantsRefuseAHostWithoutLandlockWithItsState(t *testing.T) {
	query := probe
	t.Cleanup(func() { probe = query })
	probe = func() State { return State{Mode: ModeNone, Reason: "no Landlock"} }
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	held, err := OpenDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	p := Policy{ReadWrite: []string{dir}}
	for name, run := range map[string]func() (State, error){
		"read-only sub-paths": func() (State, error) {
			_, state, err := CommandWithHandles(t.Context(), p, []*os.File{held}, "/bin/sh")
			return state, err
		},
		"no-delete mount": func() (State, error) {
			_, state, err := CommandWithNoDelete(t.Context(), p, false, nil, []string{dir}, "/bin/sh")
			return state, err
		},
	} {
		if state, err := run(); err == nil || state.Mode != ModeNone {
			t.Errorf("%s without Landlock = %+v, %v; want a refusal with ModeNone", name, state, err)
		}
	}
}
