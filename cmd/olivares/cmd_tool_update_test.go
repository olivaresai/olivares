// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// ownerEngine answers the owner read with state and an update with job.
func ownerEngine(t *testing.T, state, job map[string]any) (*httptest.Server, *[]string) {
	t.Helper()
	hits := &[]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*hits = append(*hits, r.Method+" "+strings.TrimPrefix(r.URL.Path, agentToolsPath))
		w.Header().Set("Content-Type", "application/json")
		answer := map[string]any(nil)
		switch r.Method + " " + strings.TrimPrefix(r.URL.Path, agentToolsPath) {
		case "GET /updates":
			answer = state
		case "POST /updates":
			w.WriteHeader(http.StatusAccepted)
			answer = job
		case "POST /plans":
			answer = map[string]any{"driver": "codex", "version": "0.171.0", "digest": "d", "verification": "sigstore"}
		case "POST /installs":
			w.WriteHeader(http.StatusAccepted)
			answer = map[string]any{"id": "job", "driver": "codex", "version": "0.171.0", "state": "succeeded"}
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
		_ = json.NewEncoder(w).Encode(answer)
	}))
	t.Cleanup(srv.Close)
	return srv, hits
}

func npmState() map[string]any {
	return map[string]any{"driver": "codex", "installed": true, "owner": "npm", "update_with": "owner", "version": "0.170.0",
		"command": "/opt/node/bin/npm install -g @openai/codex@latest", "pinned": false, "live_sessions": 0}
}

func TestToolUpdateRunsTheOwningInstaller(t *testing.T) {
	srv, hits := ownerEngine(t, npmState(), map[string]any{"id": "job", "driver": "codex", "state": "succeeded", "kind": "update", "owner": "npm", "from_version": "0.170.0", "version": "0.171.0"})
	out, stderr, err := execSessionCLI(t, nil, append([]string{"tool", "update", "codex"}, sessionCreds(srv.URL)...)...)
	if err != nil {
		t.Fatalf("update: %v %s", err, stderr)
	}
	if out != "Updated Codex from 0.170.0 to 0.171.0.\n" || !strings.Contains(stderr, "with npm: /opt/node/bin/npm install -g @openai/codex@latest") {
		t.Fatalf("out %q, stderr %q", out, stderr)
	}
	if got := strings.Join(*hits, ", "); got != "GET /updates, POST /updates" {
		t.Fatalf("requests = %s", got)
	}
}

func TestToolUpdateShowsTheOutputOfAnUpdateThatChangedNothing(t *testing.T) {
	srv, _ := ownerEngine(t, npmState(), map[string]any{"id": "job", "driver": "codex", "state": "failed", "progress": "npm ERR! network\n", "error": "The update failed (exit status 1). Codex is still at 0.170.0."})
	_, stderr, err := execSessionCLI(t, nil, append([]string{"tool", "update", "codex"}, sessionCreds(srv.URL)...)...)
	if exitcode.From(err) != exitcode.Err || !strings.Contains(err.Error(), "still at 0.170.0") || !strings.Contains(stderr, "npm ERR! network") {
		t.Fatalf("update = %v, stderr %q", err, stderr)
	}
}

func TestToolUpdateSaysWhyItDoesNotUpdate(t *testing.T) {
	state := npmState()
	state["owner"], state["update_with"], state["reason"], state["command"] = "unknown", "none", "Olivares AI cannot prove which installer put it there.", "/usr/bin/codex update"
	srv, hits := ownerEngine(t, state, nil)
	_, _, err := execSessionCLI(t, nil, append([]string{"tool", "update", "codex"}, sessionCreds(srv.URL)...)...)
	if exitcode.From(err) != exitcode.Conflict || !strings.Contains(err.Error(), "cannot prove") || !strings.Contains(err.Error(), "Command: /usr/bin/codex update") {
		t.Fatalf("update = %v", err)
	}
	if len(*hits) != 1 {
		t.Fatalf("a refused update went on: %v", *hits)
	}
	srv, hits = ownerEngine(t, npmState(), nil)
	_, _, err = execSessionCLI(t, nil, append([]string{"tool", "update", "codex", "--version", "0.169.0"}, sessionCreds(srv.URL)...)...)
	if exitcode.From(err) != exitcode.Usage || len(*hits) != 1 {
		t.Fatalf("a version npm's update cannot take = %v, %v", err, *hits)
	}
}

func TestToolUpdateKeepsTheVerifiedInstallerForItsOwnReleases(t *testing.T) {
	for version, want := range map[string]string{"0.170.0": "Installed Codex 0.171.0.", "0.171.0": "Codex is already at 0.171.0."} {
		srv, hits := ownerEngine(t, map[string]any{"driver": "codex", "installed": true, "owner": "olivares", "update_with": "install", "version": version}, nil)
		out, stderr, err := execSessionCLI(t, nil, append([]string{"tool", "update", "codex"}, sessionCreds(srv.URL)...)...)
		if err != nil || !strings.HasPrefix(out, want) {
			t.Fatalf("update from %s = %q, %v %s", version, out, err, stderr)
		}
		if got := strings.Join(*hits, ", "); got != "GET /updates, POST /plans, POST /installs" {
			t.Fatalf("requests = %s", got)
		}
	}
}
