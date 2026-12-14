// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// maskEngine is an engine that answers the two mask commands' one POST each with what a test
// gives it, and keeps each body it was sent.
type maskEngine struct {
	*httptest.Server
	mu     sync.Mutex
	bodies map[string][]map[string]any
}

func newMaskEngine(t *testing.T, status int, answer any) *maskEngine {
	t.Helper()
	e := &maskEngine{bodies: map[string][]map[string]any{}}
	e.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		e.mu.Lock()
		e.bodies[r.Method+" "+r.URL.Path] = append(e.bodies[r.Method+" "+r.URL.Path], body)
		e.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(answer)
	}))
	t.Cleanup(e.Close)
	return e
}

func (e *maskEngine) sent(key string) []map[string]any {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.bodies[key]
}

// `olivares session mask-forwarded`: the names and --dry-run reach the engine as its one POST;
// exit 0 when every file was masked, 7 when the engine lists files it could not mask (named on
// stdout, and the sentence says they stay listed and a backup names them, never that it refuses);
// the engine's refusals come back as they are, never as success; no name is a usage error.
func TestTheMaskForwardedCommand(t *testing.T) {
	t.Run("masked: exit 0", func(t *testing.T) {
		e := newMaskEngine(t, 200, map[string]any{"masked": 3, "files": 2})
		out, _, err := execSessionCLI(t, nil, append([]string{"session", "mask-forwarded", "DEPLOY_TOKEN", "REGISTRY_PASSWORD"}, sessionCreds(e.URL)...)...)
		if err != nil || !strings.Contains(out, "Masked 3 place(s) in 2 file(s).") {
			t.Fatalf("mask = %v\n%s", err, out)
		}
		got := e.sent("POST " + sessionForwardedMaskPath)
		if len(got) != 1 || got[0]["dry_run"] != false || len(got[0]["names"].([]any)) != 2 {
			t.Fatalf("the engine was sent %+v", got)
		}
	})
	t.Run("dry run: lists, exit 0", func(t *testing.T) {
		e := newMaskEngine(t, 200, map[string]any{"files": 1, "touched": []string{"/srv/homes/a/.claude/x.jsonl"}})
		out, _, err := execSessionCLI(t, nil, append([]string{"session", "mask-forwarded", "--dry-run", "DEPLOY_TOKEN"}, sessionCreds(e.URL)...)...)
		if err != nil || !strings.Contains(out, "Would mask in 1 file(s); nothing was changed.") || !strings.Contains(out, "/srv/homes/a/.claude/x.jsonl") {
			t.Fatalf("dry run = %v\n%s", err, out)
		}
		if got := e.sent("POST " + sessionForwardedMaskPath); len(got) != 1 || got[0]["dry_run"] != true {
			t.Fatalf("the engine was sent %+v", got)
		}
	})
	t.Run("files it could not mask: exit 7", func(t *testing.T) {
		e := newMaskEngine(t, 200, map[string]any{"masked": 1, "files": 1, "unproven": []string{"/srv/homes/a/.local/share/opencode/opencode.db"}})
		out, _, err := execSessionCLI(t, nil, append([]string{"session", "mask-forwarded", "DEPLOY_TOKEN"}, sessionCreds(e.URL)...)...)
		if exitcode.From(err) != exitcode.Degraded || !strings.Contains(out, "/srv/homes/a/.local/share/opencode/opencode.db") {
			t.Fatalf("unproven = %v (exit %d)\n%s", err, exitcode.From(err), out)
		}
		if msg := err.Error(); !strings.Contains(msg, "stay listed") || strings.Contains(msg, "refuse") {
			t.Fatalf("the sentence = %q", msg)
		}
	})
	for _, refusal := range []struct {
		status int
		text   string
	}{
		{403, "masking the values of this server's environment variables needs tenant administration"},
		{400, "DEPLOY_TOKEN is not set in this server's environment"},
	} {
		t.Run("refused with "+http.StatusText(refusal.status), func(t *testing.T) {
			e := newMaskEngine(t, refusal.status, map[string]any{"error": map[string]any{"message": refusal.text}})
			out, stderr, err := execSessionCLI(t, nil, append([]string{"session", "mask-forwarded", "DEPLOY_TOKEN"}, sessionCreds(e.URL)...)...)
			if err == nil || exitcode.From(err) == 0 || exitcode.From(err) == exitcode.Degraded || !strings.Contains(err.Error()+stderr, refusal.text) {
				t.Fatalf("refusal = %v (exit %d)\n%s%s", err, exitcode.From(err), out, stderr)
			}
		})
	}
	t.Run("no name: usage", func(t *testing.T) {
		e := newMaskEngine(t, 200, map[string]any{})
		_, _, err := execSessionCLI(t, nil, append([]string{"session", "mask-forwarded"}, sessionCreds(e.URL)...)...)
		if err == nil || len(e.sent("POST "+sessionForwardedMaskPath)) != 0 {
			t.Fatalf("no name = %v; want a usage error and no request", err)
		}
	})
}

// `olivares session give-up-mask`: the session and --dry-run reach the engine as its one POST;
// exit 0 when nothing stays listed, 7 when files stay listed for good (named); the engine's
// refusals (a session that still runs, none waiting) come back as they are.
func TestTheGiveUpMaskCommand(t *testing.T) {
	const run = "01JD7Q8W2N4M6P8R0T2V4X6Z8B"
	t.Run("complete: exit 0", func(t *testing.T) {
		e := newMaskEngine(t, 200, map[string]any{"run": run, "complete": true, "removed": true})
		out, _, err := execSessionCLI(t, nil, append([]string{"session", "give-up-mask", run}, sessionCreds(e.URL)...)...)
		if err != nil || !strings.Contains(out, "is complete") || !strings.Contains(out, "Its account was removed") {
			t.Fatalf("give up = %v\n%s", err, out)
		}
		if got := e.sent("POST " + sessionGiveUpMaskPath); len(got) != 1 || got[0]["run"] != run || got[0]["dry_run"] != false {
			t.Fatalf("the engine was sent %+v", got)
		}
	})
	t.Run("files stay listed: exit 7", func(t *testing.T) {
		e := newMaskEngine(t, 200, map[string]any{"run": run, "removed": true, "listed": []string{"/srv/homes/a/.claude/blob.bin"}})
		out, _, err := execSessionCLI(t, nil, append([]string{"session", "give-up-mask", run}, sessionCreds(e.URL)...)...)
		if exitcode.From(err) != exitcode.Degraded || !strings.Contains(out, "stay listed for good") || !strings.Contains(out, "/srv/homes/a/.claude/blob.bin") {
			t.Fatalf("give up with files left = %v (exit %d)\n%s", err, exitcode.From(err), out)
		}
	})
	t.Run("dry run changes nothing", func(t *testing.T) {
		e := newMaskEngine(t, 200, map[string]any{"run": run, "dry_run": true, "paths": []string{"/srv/homes/a/.claude"}})
		out, _, err := execSessionCLI(t, nil, append([]string{"session", "give-up-mask", "--dry-run", run}, sessionCreds(e.URL)...)...)
		if err != nil || !strings.Contains(out, "nothing was changed") || !strings.Contains(out, "/srv/homes/a/.claude") {
			t.Fatalf("dry run = %v\n%s", err, out)
		}
		if got := e.sent("POST " + sessionGiveUpMaskPath); len(got) != 1 || got[0]["dry_run"] != true {
			t.Fatalf("the engine was sent %+v", got)
		}
	})
	for _, refusal := range []struct {
		status int
		text   string
	}{
		{409, "the session still runs: its mask is done when it ends"},
		{404, "no mask of this session's tool files is waiting"},
		{403, "giving up the mask of a session's tool files needs tenant administration"},
	} {
		t.Run("refused with "+http.StatusText(refusal.status), func(t *testing.T) {
			e := newMaskEngine(t, refusal.status, map[string]any{"error": map[string]any{"message": refusal.text}})
			out, stderr, err := execSessionCLI(t, nil, append([]string{"session", "give-up-mask", run}, sessionCreds(e.URL)...)...)
			if err == nil || exitcode.From(err) == 0 || exitcode.From(err) == exitcode.Degraded || !strings.Contains(err.Error()+stderr, refusal.text) {
				t.Fatalf("refusal = %v (exit %d)\n%s%s", err, exitcode.From(err), out, stderr)
			}
		})
	}
}
