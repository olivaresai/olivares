// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// commandServer answers a library of two commands and keeps the last change it was asked for.
type commandServer struct {
	*httptest.Server
	reads, method, path, body string
	changes                   int
	status                    int // of a change; 0 is the route's own
}

func newCommandServer(t *testing.T) *commandServer {
	t.Helper()
	s := &commandServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			s.reads = r.URL.EscapedPath()
			_, _ = io.WriteString(w, `{"items":[`+
				`{"id":"id-1","name":"Release notes","prompt":"Write the notes.","version":1},`+
				`{"id":"id-2","name":"Review","prompt":"Review this\u001b]52;c;eA==\u0007 branch.\nSay what is wrong.","version":7}]}`)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		s.method, s.path, s.body = r.Method, r.URL.EscapedPath(), string(raw)
		s.changes++
		if s.status != 0 {
			w.WriteHeader(s.status)
			_, _ = io.WriteString(w, `{"error":{"code":"conflict","message":"the command was changed since you read it: read it again"}}`)
			return
		}
		switch r.Method {
		case http.MethodPost:
			w.WriteHeader(http.StatusCreated)
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = io.WriteString(w, `{"id":"id-2","name":"Review","prompt":"p","version":8}`)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *commandServer) run(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	out, _, err := execSessionCLI(t, strings.NewReader(stdin), append(append([]string{"agent", "quick-command"}, args...), sessionCreds(s.URL)...)...)
	return out, err
}

func TestQuickCommandsAreListedAndShown(t *testing.T) {
	s := newCommandServer(t)
	out, err := s.run(t, "", "ls")
	if err != nil || s.reads != "/v1/m/sessions/quick-commands" {
		t.Fatalf("ls read %s, %v", s.reads, err)
	}
	if !strings.Contains(out, "id-1\tRelease notes\tWrite the notes.\n") || !strings.Contains(out, "id-2\tReview\tReview this branch. …\n") {
		t.Errorf("ls printed %q", out)
	}
	if _, err := s.run(t, "", "ls", "--workspace", "ws 1/2"); err != nil || s.reads != "/v1/m/sessions/workspaces/ws%201%2F2/quick-commands" {
		t.Errorf("ls --workspace read %s, %v", s.reads, err)
	}

	// show prints the prompt alone, and nothing the terminal would act on.
	for _, typed := range []string{"id-2", "Review", "review"} {
		if out, err := s.run(t, "", "show", typed); err != nil || out != "Review this branch.\nSay what is wrong.\n" {
			t.Errorf("show %s = %q, %v", typed, out, err)
		}
	}
	if _, err := s.run(t, "", "show", "Missing"); exitcode.From(err) != exitcode.NotFound {
		t.Errorf("show of a name not there = %v, want exit %d", err, exitcode.NotFound)
	}
	if s.changes != 0 {
		t.Error("a read changed something")
	}
}

func TestQuickCommandsAreChanged(t *testing.T) {
	s := newCommandServer(t)
	sent := func(method, path string, want map[string]any) {
		t.Helper()
		if s.method != method || s.path != path {
			t.Fatalf("sent %s %s, want %s %s", s.method, s.path, method, path)
		}
		if want == nil {
			return
		}
		got := decodeCreateBody(t, s.body)
		if len(got) != len(want) {
			t.Errorf("body %s, want %v", s.body, want)
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("body %s = %v, want %v", k, got[k], v)
			}
		}
	}

	if _, err := s.run(t, "", "add", "Review", "Review it."); err != nil {
		t.Fatal(err)
	}
	sent(http.MethodPost, "/v1/m/sessions/quick-commands", map[string]any{"name": "Review", "prompt": "Review it."})
	if _, err := s.run(t, "from a file\n", "add", "Review", "--workspace", "ws-1"); err != nil {
		t.Fatal(err)
	}
	sent(http.MethodPost, "/v1/m/sessions/workspaces/ws-1/quick-commands", map[string]any{"name": "Review", "prompt": "from a file"})

	// A change names the version it was made on.
	if _, err := s.run(t, "", "update", "Review", "--name", "Review the branch"); err != nil {
		t.Fatal(err)
	}
	sent(http.MethodPatch, "/v1/m/sessions/quick-commands/id-2", nil)
	if got := s.body; !strings.Contains(got, `"name":"Review the branch"`) || !strings.Contains(got, `"version":7`) || strings.Contains(got, "prompt") {
		t.Errorf("update sent %s, want the name and the version read", got)
	}
	if _, err := s.run(t, "new text\n", "update", "id-2", "--prompt", "-"); err != nil || !strings.Contains(s.body, `"prompt":"new text"`) {
		t.Errorf("update --prompt - sent %s, %v", s.body, err)
	}
	s.status = http.StatusConflict
	if _, err := s.run(t, "", "update", "Review", "--prompt", "late"); exitcode.From(err) != exitcode.Conflict {
		t.Errorf("a change on an old version = %v, want exit %d", err, exitcode.Conflict)
	}
	s.status = 0

	changes := s.changes
	if _, err := s.run(t, "", "update", "Review"); exitcode.From(err) != exitcode.Usage {
		t.Errorf("update of nothing = %v, want a usage error", err)
	}
	if _, err := s.run(t, "", "rm", "Review"); exitcode.From(err) != exitcode.Usage {
		t.Errorf("rm without --yes away from a terminal = %v, want a refusal", err)
	}
	if s.changes != changes {
		t.Fatal("a refused command reached the server")
	}
	if out, err := s.run(t, "", "rm", "Review", "--yes"); err != nil || out != "Deleted Review.\n" {
		t.Fatalf("rm = %q, %v", out, err)
	}
	sent(http.MethodDelete, "/v1/m/sessions/quick-commands/id-2", nil)
}
