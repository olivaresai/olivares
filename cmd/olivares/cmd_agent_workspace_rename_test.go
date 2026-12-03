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
)

// `olivares agent workspace rename <ref> <name>` is the CLI door to the console's rename
// (journey 4): one PATCH naming only the folder's name, as the caller, and the engine's own
// refusal back.
func TestWorkspaceRenameCLISendsOnlyTheName(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
	}{
		{"renamed", http.StatusOK},
		{"refused", http.StatusConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.Method != http.MethodPatch || r.URL.Path != "/v1/m/sessions/workspaces/ws-books" || r.Header.Get("Authorization") != "Bearer olvs_workspace-fixture" || r.Header.Get("X-Olivares-Tenant") != "tenant-a" {
					t.Errorf("rename used %s %s with the wrong authority", r.Method, r.URL.Path)
				}
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if len(body) != 1 || body["name"] != "Contabilidad 2026" {
					t.Errorf("PATCH body = %v, want only name", body)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				if tc.status != http.StatusOK {
					_, _ = w.Write([]byte(`{"error":{"code":"conflict","message":"A person's own folder keeps its name, My files."}}`))
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"workspace_ref": "ws-books", "name": "Contabilidad 2026", "root_path": "/srv/brezo/contabilidad", "mount_mode": "rw"})
			}))
			defer server.Close()
			out, stderr, err := execRoot(t, "agent", "workspace", "rename", "ws-books", "Contabilidad 2026",
				"--server", server.URL, "--token", "olvs_workspace-fixture", "--tenant", "tenant-a", "--insecure", "-o", "json")
			if tc.status != http.StatusOK {
				if err == nil || !strings.Contains(err.Error(), "keeps its name") {
					t.Fatalf("the engine's refusal was lost: error=%v stdout=%s stderr=%s", err, out, stderr)
				}
			} else {
				var renamed map[string]any
				if err != nil || json.Unmarshal([]byte(out), &renamed) != nil || renamed["name"] != "Contabilidad 2026" {
					t.Fatalf("rename = %v, stdout %s, stderr %s", err, out, stderr)
				}
			}
			if calls != 1 {
				t.Fatalf("PATCH calls = %d, want 1", calls)
			}
		})
	}
}
