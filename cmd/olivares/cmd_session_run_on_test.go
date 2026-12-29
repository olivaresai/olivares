// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"strings"
	"testing"
)

// `session start --run-on <node>` is the console's Run on from a terminal: the launch names
// the node in the API field run_on, names no folder of this server, and registers none.
func TestSessionStartRunsOnTheNamedNode(t *testing.T) {
	f := newFakeSessionEngine(t)
	_, stderr, err := execSessionCLI(t, nil, append([]string{"session", "start", "--run-on", "node-b", "--profile", "ppf-1", "--name", "remote"},
		sessionCreds(f.URL)...)...)
	if err != nil {
		t.Fatalf("start on a node: %v\n%s", err, stderr)
	}
	runs := f.postsTo(sessionRunsPath)
	if len(runs) != 1 || runs[0]["run_on"] != "node-b" || runs[0]["workspace_ref"] != "" || runs[0]["name"] != "remote" {
		t.Fatalf("launches = %v, want one on node-b with no folder of this server", runs)
	}
	if got := f.postsTo(sessionWorkspacesPath); len(got) != 0 {
		t.Fatalf("a start on a node registered a folder of this server: %v", got)
	}

	f = newFakeSessionEngine(t)
	if _, stderr, err = execSessionCLI(t, nil, append([]string{"session", "start", t.TempDir()}, sessionCreds(f.URL)...)...); err != nil {
		t.Fatalf("start on this server: %v\n%s", err, stderr)
	}
	if runs = f.postsTo(sessionRunsPath); len(runs) != 1 {
		t.Fatalf("%d launches", len(runs))
	}
	if _, ok := runs[0]["run_on"]; ok {
		t.Fatalf("a start without --run-on sent run_on = %v", runs[0]["run_on"])
	}
}

// What a node cannot serve is refused before anything is asked of the engine.
func TestSessionStartRefusesWhatANodeCannotServe(t *testing.T) {
	for _, extra := range [][]string{
		{"/srv/app", "a prompt"},
		{"--repository", "https://github.com/acme/widgets.git"},
		{"--worktree"},
		{"--worktree-from", "main"},
		{"--from", "https://github.com/acme/widgets/issues/17"},
		{"--credential", "prod-db"},
		{"--isolation", "container"},
	} {
		f := newFakeSessionEngine(t)
		_, _, err := execSessionCLI(t, nil, append(append([]string{"session", "start", "--run-on", "node-b"}, extra...), sessionCreds(f.URL)...)...)
		if err == nil || !strings.Contains(err.Error(), "With --run-on") {
			t.Errorf("%v: err = %v, want the --run-on refusal", extra, err)
		}
		if len(f.hits) != 0 {
			t.Errorf("%v: the refused start asked the engine: %v", extra, f.hits)
		}
	}
	f := newFakeSessionEngine(t)
	if _, _, err := execSessionCLI(t, nil, append([]string{"session", "start", "--run-on", " "}, sessionCreds(f.URL)...)...); err == nil || !strings.Contains(err.Error(), "--run-on needs") {
		t.Errorf("an empty node: err = %v", err)
	}
}

// A session on a node works in a folder of that node, so the terminal names the node and no folder of the server.
func TestSessionStartSaysOnWhichNodeASessionRuns(t *testing.T) {
	for _, runOn := range []string{"", "node-b"} {
		run := map[string]any{"name": "remote", "provider_driver": "claude", "workspace_path": "/srv/demo", "run_on": runOn}
		want, not := "Started remote (claude) in /srv/demo\n", "on the node"
		if runOn != "" {
			want, not = "Started remote (claude) on the node node-b\n", "/srv/demo"
		}
		var started, waits strings.Builder
		if err := printSessionStarted(&started, run); err != nil {
			t.Fatal(err)
		}
		if err := printSessionWaitsForApproval(&waits, run, "https://olivares.example/permissions", false); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(started.String(), want) || strings.Contains(started.String(), not) || strings.Contains(waits.String(), not) {
			t.Errorf("run_on %q:\n%s%s", runOn, started.String(), waits.String())
		}
	}
}

// `session show` names the node too: the folder in the record is one of this server, where the session never works.
func TestSessionShowNamesTheNodeASessionRunsOn(t *testing.T) {
	f := newFakeSessionEngine(t)
	f.runs = []map[string]any{
		{"run_ref": "r1", "name": "remote", "state": "running", "provider_driver": "claude", "workspace_path": "/srv/demo", "run_on": "node-b"},
		{"run_ref": "r2", "name": "here", "state": "running", "provider_driver": "claude", "workspace_path": "/srv/demo"},
	}
	for name, want := range map[string][2]string{"remote": {"node-b", "/srv/demo"}, "here": {"/srv/demo", "node-b"}} {
		out, errb, err := execSessionCLI(t, nil, append([]string{"session", "show", name}, sessionCreds(f.URL)...)...)
		if err != nil {
			t.Fatalf("show %s: %v\n%s", name, err, errb)
		}
		if !strings.Contains(out, want[0]) || strings.Contains(out, want[1]) {
			t.Errorf("show %s: want %s and no %s:\n%s", name, want[0], want[1], out)
		}
	}
}
