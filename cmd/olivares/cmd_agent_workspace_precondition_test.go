// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The workspace file write and move state what they replace: get --etag prints the
// version, put and mv send it as If-Match, and put --create sends If-None-Match: *.
func TestWorkspaceWriteAndMoveSendTheirPrecondition(t *testing.T) {
	const version = `"5-1700000000000000000-abc"`
	got := map[string]string{}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/m/sessions/workspaces/ws-1/files/raw":
			_, _ = w.Write([]byte(`{"path":"a.txt","encoding":"utf-8","content":"hello","etag":` + strconv.Quote(version) + `}`))
		case r.Method == http.MethodPut:
			got["put "+r.URL.Query().Get("path")] = r.Header.Get("If-Match") + "|" + r.Header.Get("If-None-Match")
			_, _ = w.Write([]byte(`{"path":"a.txt","size":5,"created":false}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/files/move"):
			got["mv"] = r.Header.Get("If-Match")
			_, _ = w.Write([]byte(`{"moved":true}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	conn := []string{"--server", server.URL, "--token", "olvs_workspace-fixture", "--tenant", "tenant-a", "--insecure"}
	src := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(src, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		t.Helper()
		out, stderr, err := execRoot(t, append(append([]string{"agent", "workspace"}, args...), conn...)...)
		if err != nil {
			t.Fatalf("%v: %v; %s", args, err, stderr)
		}
		return out
	}
	if out := strings.TrimSpace(run("get", "ws-1", "a.txt", "--etag")); out != version {
		t.Fatalf("get --etag = %q, want %q", out, version)
	}
	run("put", "ws-1", "a.txt", "--from", src, "--if-match", version)
	run("put", "ws-1", "b.txt", "--from", src, "--create")
	run("mv", "ws-1", "b.txt", "a.txt", "--if-match", version)
	want := map[string]string{"put a.txt": version + "|", "put b.txt": "|*", "mv": version}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s sent %q, want %q", k, got[k], v)
		}
	}
}
