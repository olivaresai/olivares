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

// The «My files» of a person who left is listed to manage, and the list says so: who left,
// what it is listed for, and that its files stay theirs. Every other line is as it was.
func TestWorkspaceLsSaysWhoseHomeIsListedToManage(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{
			{"workspace_ref": "ws-own", "mount_mode": "rw", "dlp_mode": "off", "state": "active", "root_path": "/var/lib/olivares/files/own"},
			{"workspace_ref": "ws-left", "mount_mode": "rw", "dlp_mode": "off", "state": "active", "root_path": "/var/lib/olivares/files/left",
				"access": "manage", "personal_kind": "other", "owner_name": "Olivia Hayes", "owner_left": true},
		}})
	}))
	defer server.Close()
	out, stderr, err := execRoot(t, "agent", "workspace", "ls", "--server", server.URL, "--token", "olvs_workspace-fixture", "--tenant", "tenant-a", "--insecure")
	if err != nil {
		t.Fatalf("ls: %v\n%s", err, stderr)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 {
		t.Fatalf("ls printed %d lines:\n%s", len(lines), out)
	}
	if lines[0] != "ws-own\trw\toff\tactive\t/var/lib/olivares/files/own" {
		t.Errorf("an ordinary folder's line changed: %q", lines[0])
	}
	if !strings.HasPrefix(lines[1], "ws-left\trw\toff\tactive\t/var/lib/olivares/files/left\t(Olivia Hayes left the organization") ||
		!strings.Contains(lines[1], "rm-workspace") || !strings.Contains(lines[1], "the files stay theirs") {
		t.Errorf("the line of a home whose person left: %q", lines[1])
	}
}
