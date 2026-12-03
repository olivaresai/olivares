// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// `olivares users reset-password` finds the member by email in the tenant's roster, posts
// the temporary password it read from a file or stdin to the member's password route, and
// never takes the password from argv nor prints it. A subtest of
// TestUsersTOTPResetRequiresYesAndPosts, the other reset an administrator makes for a
// member, so the root package does not grow (scripts/check-root-test-count.py).
func usersResetPasswordPostsTheTemporaryPasswordFromAFileOrStdin(t *testing.T) {
	const (
		id   = "018f2c2e-0000-7000-8000-000000000002"
		temp = "temporary-pass-9"
	)
	var posted []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Olivares-Tenant") != "tenant-a" {
			http.Error(w, "tenant", http.StatusBadRequest)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/members":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{
				map[string]any{"user_id": id, "email": "Noah@Larkspur.example"},
			}})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/members/"+id+"/password":
			raw, _ := io.ReadAll(r.Body)
			var body map[string]string
			_ = json.Unmarshal(raw, &body)
			posted = append(posted, body["password"])
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	file := filepath.Join(t.TempDir(), "temp-pw")
	if err := os.WriteFile(file, []byte(temp+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	conn := []string{"--server", srv.URL, "--token", "olvk_reset", "--tenant", "tenant-a"}

	out, stderr, err := execRoot(t, append([]string{"users", "reset-password", "noah@larkspur.example", "--password-file", file}, conn...)...)
	if err != nil {
		t.Fatalf("reset by email: %v\n%s", err, stderr)
	}
	if !strings.Contains(out, "Noah@Larkspur.example") || strings.Contains(out+stderr, temp) {
		t.Fatalf("output %q / %q: want the member named and the password never printed", out, stderr)
	}

	if _, stderr, err := execRootStdin(t, temp, append([]string{"users", "reset-password", id, "--password-file", "-"}, conn...)...); err != nil {
		t.Fatalf("reset by id from stdin: %v\n%s", err, stderr)
	}
	if len(posted) != 2 || posted[0] != temp || posted[1] != temp {
		t.Fatalf("posted passwords = %q, want the file's and stdin's", posted)
	}

	if _, _, err := execRoot(t, append([]string{"users", "reset-password", id}, conn...)...); err == nil {
		t.Fatal("a reset with no password file ran; it must ask for --password-file")
	}
	if _, _, err := execRoot(t, append([]string{"users", "reset-password", "ava@larkspur.example", "--password-file", file}, conn...)...); err == nil || !strings.Contains(err.Error(), "not a member") {
		t.Fatalf("a person who is no member = %v, want «not a member»", err)
	}
	if len(posted) != 2 {
		t.Fatalf("a refused run posted a password (%d posts)", len(posted))
	}
}
