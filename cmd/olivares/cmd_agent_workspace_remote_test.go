// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// `olivares agent workspace remote set` reads the token from a file, sends it once to the
// folder's remote route as the caller, and prints the remote without it; with no file it
// refuses before sending anything.
func TestWorkspaceRemoteCLITakesTheTokenFromAFileOnly(t *testing.T) {
	const token = "glpat-CLI-CANARY-7171"
	var bodies []map[string]any
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/m/sessions/workspaces/ws-books/remote" || r.Header.Get("Authorization") != "Bearer olvs_workspace-fixture" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"workspace_ref": "ws-books", "remote": "https://git.brezo.test/team/books.git", "kind": "gitea", "base": "main", "pull_requests": true, "can_set": true})
	}))
	defer server.Close()
	base := []string{"--server", server.URL, "--token", "olvs_workspace-fixture", "--tenant", "tenant-a", "--insecure"}
	if _, _, err := execRoot(t, append([]string{"agent", "workspace", "remote", "set", "ws-books", "--remote", "https://git.brezo.test/team/books.git", "--kind", "gitea"}, base...)...); exitcode.From(err) != exitcode.Usage || len(bodies) != 0 {
		t.Fatalf("set with no --credential-file = %v, %d requests, want exit 2 and none", err, len(bodies))
	}
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errOut, err := execRoot(t, append([]string{"agent", "workspace", "remote", "set", "ws-books", "--remote", "https://git.brezo.test/team/books.git", "--kind", "gitea", "--credential-file", file}, base...)...)
	if err != nil || len(bodies) != 1 || bodies[0]["credential"] != token || bodies[0]["kind"] != "gitea" || bodies[0]["base"] != "main" {
		t.Fatalf("set = %v, bodies %v", err, bodies)
	}
	if strings.Contains(out+errOut, token) || !strings.Contains(out, "publishes to https://git.brezo.test/team/books.git") {
		t.Fatalf("set printed %q %q", out, errOut)
	}
	if out, _, err := execRoot(t, append([]string{"agent", "workspace", "remote", "show", "ws-books"}, base...)...); err != nil || !strings.Contains(out, "gitea") {
		t.Fatalf("show = %v %q", err, out)
	}
}
