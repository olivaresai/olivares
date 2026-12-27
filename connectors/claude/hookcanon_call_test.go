// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package claude

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The copy sent to the endpoint keeps the call recognizable: the path as the tool wrote
// it, and every number as written.
func TestResolvedPathKeepsTheCallAsWritten(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real, link := filepath.Join(dir, "real"), filepath.Join(dir, "link")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"hook_event_name":"PreToolUse","tool_name":"Edit","tool_input":{"file_path":"` + link + `/a","n":9007199254740993}}`)
	got, err := canonicalizeHookPayloadPaths(body)
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Input struct {
			Path string      `json:"file_path"`
			N    json.Number `json:"n"`
		} `json:"tool_input"`
		Original map[string]string `json:"olivares_original_paths"`
	}
	if err := json.Unmarshal(got, &m); err != nil {
		t.Fatal(err)
	}
	if m.Input.Path != real+"/a" || m.Original["file_path"] != link+"/a" || m.Input.N != "9007199254740993" {
		t.Fatalf("sent %s", got)
	}
}

// A call this client refuses by itself is told to the engine that started the session, and
// to no other endpoint; the refusal does not depend on it.
func TestRefusedPathIsReportedToTheSessionsEngine(t *testing.T) {
	broken := hookPathCalls{
		lstat:        func(string) (os.FileInfo, error) { return nil, os.ErrPermission },
		evalSymlinks: func(string) (string, error) { return "", errors.New("unreachable") },
	}
	const body = `{"hook_event_name":"PreToolUse","session_id":"s","tool_name":"Read","tool_use_id":"toolu_1","tool_input":{"file_path":"/root/x"}}`
	for _, c := range []struct {
		name, token string
		told        int
	}{{"a session the engine started", launchedSessionToken + "x", 1}, {"any other credential", "agent-token", 0}} {
		t.Run(c.name, func(t *testing.T) {
			told := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got, _ := io.ReadAll(r.Body)
				if r.Header.Get(hdrHookRefused) == "" || string(got) != body {
					t.Errorf("request = %v %s", r.Header, got)
				}
				told++
			}))
			defer srv.Close()
			var out bytes.Buffer
			err := RunHookClient(context.Background(), strings.NewReader(body), &out, HookClientConfig{Endpoint: srv.URL, Token: c.token, Timeout: 5 * time.Second, pathCalls: &broken})
			if err != nil || !strings.Contains(out.String(), `"permissionDecision":"deny"`) {
				t.Fatalf("answer = %s (%v), want deny", out.String(), err)
			}
			if told != c.told {
				t.Fatalf("told %d times, want %d", told, c.told)
			}
		})
	}
}

type allowEverything struct{ asked int }

func (a *allowEverything) Decide(context.Context, HookDecisionInput, string) (HookDecisionResult, error) {
	a.asked++
	return HookDecisionResult{Permission: DecisionAllow}, nil
}

// The report can only refuse: it is answered with a denial and nothing is decided.
func TestReportedRefusalIsNeverADecision(t *testing.T) {
	decider := &allowEverything{}
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"hook_event_name":"PreToolUse","session_id":"s","tool_name":"Read","tool_input":{"file_path":"/root/x"}}`))
	r.Header.Set(hdrHookRefused, "path")
	w := httptest.NewRecorder()
	NewHookPEP(decider, nil, nil).ServeHTTP(w, r)
	if decider.asked != 0 || !strings.Contains(w.Body.String(), `"permissionDecision":"deny"`) {
		t.Fatalf("asked %d, answer %s", decider.asked, w.Body)
	}
}
