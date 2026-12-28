// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
)

type sseEvent struct {
	name string
	data string
}

func readSSEEvents(t *testing.T, body *bufio.Reader, wantEnd bool, maxEvents int) []sseEvent {
	t.Helper()
	var events []sseEvent
	var curName string
	for len(events) < maxEvents {
		line, err := body.ReadString('\n')
		if err != nil {
			break
		}
		line = strings.TrimRight(line, "\r\n")
		switch {
		case strings.HasPrefix(line, "event: "):
			curName = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			ev := sseEvent{name: curName, data: strings.TrimPrefix(line, "data: ")}
			events = append(events, ev)
			if wantEnd && curName == "end" {
				return events
			}
			curName = ""
		}
	}
	return events
}

// TestSubagentSSEStreamLiveResumeAndRedaction verifies:
//   - Streams event: meta (transcript_supported: true), redacted event: line, event: context,
//     and event: end for a Claude Code subagent.
//   - Resumes cleanly with ?after=<next> without duplicating or dropping records.
//   - Enforces owner-only readsContent (404 to non-owner and Business oversight administrator).
func TestSubagentSSEStreamLiveResumeAndRedaction(t *testing.T) {
	prevPoll := agentStreamPollInterval
	agentStreamPollInterval = 20 * time.Millisecond
	defer func() { agentStreamPollInterval = prevPoll }()

	// Phase 1: Live redaction using a real launch-time registry token (no unsynchronized
	// mutation of lr.redact on a live run).
	t.Run("redacts live subagent stream", func(t *testing.T) {
		const secretToken = "SUPER_SECRET_SUBAGENT_TOKEN"
		vault := newFakeVault()
		f := newMoveFixtureWith(t, func(f *moveFixture) {
			vault.values[f.tenant.String()+"|"+acmeRegistry.Secret] = secretToken
			f.declareRegistries(t, []SessionRegistry{acmeRegistry})
		}, WithProviderSecretVault(vault), WithClaudeHookPEP(t.TempDir(), "/bin/true"))
		ts := httptest.NewServer(f.h.srv.Handler())
		defer ts.Close()

		subDir := filepath.Join(f.homeA, "projects", moveTestProject, moveTestSID, "subagents")
		if err := os.MkdirAll(subDir, 0o700); err != nil {
			t.Fatal(err)
		}
		agentID := "subagent-redact-1"
		agentFile := filepath.Join(subDir, "agent-"+agentID+".jsonl")
		rec0 := `{"type":"user","isSidechain":true,"timestamp":"2026-12-25T10:00:00Z","message":{"role":"user","content":"Inspect module with secret ` + secretToken + `"}}`
		if err := os.WriteFile(agentFile, []byte(rec0+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/v1/m/sessions/runs/"+f.runRef+"/activity/agents/"+agentID+"/stream?after=0", nil)
		req.Header.Set("Authorization", "Bearer "+f.admin)
		req.Header.Set("X-Olivares-Tenant", f.tenant.String())
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("owner GET redacted subagent stream = %d, want 200", res.StatusCode)
		}

		stopCh := make(chan resp, 1)
		go func() {
			time.Sleep(80 * time.Millisecond)
			stopCh <- f.h.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+f.runRef+"/stop", f.admin, nil, f.hdr)
		}()

		events := readSSEEvents(t, bufio.NewReader(res.Body), true, 16)
		stopRes := <-stopCh
		if stopRes.code != http.StatusOK {
			t.Fatalf("stop = %d %s", stopRes.code, stopRes.raw)
		}
		gotLine := false
		for _, ev := range events {
			if strings.Contains(ev.data, secretToken) {
				t.Fatalf("secret leaked on subagent SSE stream: %s", ev.data)
			}
			if ev.name == "line" {
				gotLine = true
			}
		}
		if !gotLine {
			t.Fatalf("expected at least 1 redacted line event, got %+v", events)
		}
	})

	// Phase 2: Live append, owner-only concealment, clean end, and ?after=2 resume.
	f := newMoveFixture(t)
	ts := httptest.NewServer(f.h.srv.Handler())
	defer ts.Close()

	// Write a subagent JSONL beside the session's transcript in f.homeA.
	subDir := filepath.Join(f.homeA, "projects", moveTestProject, moveTestSID, "subagents")
	if err := os.MkdirAll(subDir, 0o700); err != nil {
		t.Fatal(err)
	}
	agentID := "subagent-live-1"
	agentFile := filepath.Join(subDir, "agent-"+agentID+".jsonl")
	rec0 := `{"type":"user","isSidechain":true,"timestamp":"2026-12-25T10:00:00Z","message":{"role":"user","content":"Inspect module"}}`
	rec1 := `{"type":"assistant","isSidechain":true,"timestamp":"2026-12-25T10:00:01Z","message":{"role":"assistant","model":"claude-sonnet-5-5","usage":{"input_tokens":1200,"output_tokens":300},"content":[{"type":"text","text":"Checking files now."}]}}`
	if err := os.WriteFile(agentFile, []byte(rec0+"\n"+rec1+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Another user and an administrator under Business oversight both receive concealed 404.
	colleague := f.h.userToken(f.admin, f.tenant, "colleague-sub@test.io", auth.RoleAdmin)
	f.m.rt.SteerOthers = steerOthersLicensed
	if r := f.h.do(http.MethodGet, "/v1/m/sessions/runs/"+f.runRef+"/activity/agents/"+agentID+"/stream", colleague, f.hdr); r.code != http.StatusNotFound {
		t.Fatalf("non-owner admin GET subagent stream = %d %s, want 404", r.code, r.raw)
	}

	// Stop the run after appending a 3rd record asynchronously while owner is streaming.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/v1/m/sessions/runs/"+f.runRef+"/activity/agents/"+agentID+"/stream?after=0", nil)
	req.Header.Set("Authorization", "Bearer "+f.admin)
	req.Header.Set("X-Olivares-Tenant", f.tenant.String())
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("owner GET subagent stream = %d, want 200", res.StatusCode)
	}

	stopCh := make(chan resp, 1)
	go func() {
		time.Sleep(60 * time.Millisecond)
		rec2 := `{"type":"assistant","isSidechain":true,"timestamp":"2026-12-25T10:00:02Z","message":{"role":"assistant","model":"claude-sonnet-5-5","usage":{"input_tokens":1500,"output_tokens":400},"content":[{"type":"text","text":"Subagent finished cleanly."}]}}`
		fh, err := os.OpenFile(agentFile, os.O_APPEND|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = fh.WriteString(rec2 + "\n")
			_ = fh.Close()
		}
		time.Sleep(80 * time.Millisecond)
		stopCh <- f.h.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+f.runRef+"/stop", f.admin, nil, f.hdr)
	}()

	events := readSSEEvents(t, bufio.NewReader(res.Body), true, 32)
	stopRes := <-stopCh
	if stopRes.code != http.StatusOK {
		t.Fatalf("stop = %d %s", stopRes.code, stopRes.raw)
	}
	var gotMeta, gotContext, gotEnd bool
	var lines []agentStreamLineDTO
	for _, ev := range events {
		switch ev.name {
		case "meta":
			var meta agentStreamMetaDTO
			if err := json.Unmarshal([]byte(ev.data), &meta); err != nil || !meta.TranscriptSupported {
				t.Fatalf("bad meta event: %s (%v)", ev.data, err)
			}
			gotMeta = true
		case "line":
			var ln agentStreamLineDTO
			if err := json.Unmarshal([]byte(ev.data), &ln); err != nil {
				t.Fatalf("bad line event: %s (%v)", ev.data, err)
			}
			lines = append(lines, ln)
		case "context":
			gotContext = true
		case "end":
			gotEnd = true
		}
	}
	if !gotMeta || !gotContext || !gotEnd {
		t.Fatalf("stream events incomplete: meta=%v context=%v end=%v (total=%d)", gotMeta, gotContext, gotEnd, len(events))
	}
	if len(lines) < 3 {
		t.Fatalf("expected at least 3 streamed subagent lines, got %d: %+v", len(lines), lines)
	}

	// Reconnect with ?after=2 on the now-stopped session -> receives ONLY index >= 2 and ends.
	req2, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/v1/m/sessions/runs/"+f.runRef+"/activity/agents/"+agentID+"/stream?after=2", nil)
	req2.Header.Set("Authorization", "Bearer "+f.admin)
	req2.Header.Set("X-Olivares-Tenant", f.tenant.String())
	res2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer res2.Body.Close()
	events2 := readSSEEvents(t, bufio.NewReader(res2.Body), true, 16)
	var resumedLines []agentStreamLineDTO
	for _, ev := range events2 {
		if ev.name == "line" {
			var ln agentStreamLineDTO
			if err := json.Unmarshal([]byte(ev.data), &ln); err != nil {
				t.Fatal(err)
			}
			resumedLines = append(resumedLines, ln)
		}
	}
	if len(resumedLines) != 1 || resumedLines[0].Index != 2 {
		t.Fatalf("resumed stream after=2 returned %+v, want single line with index 2", resumedLines)
	}
}

// TestSubagentSSEStreamAntigravityCursorSkipsNonLineRecords verifies that Antigravity SSE
// cursors track the raw record index so reconnecting with ?after=<next> never replays lines
// when non-display records were skipped.
func TestSubagentSSEStreamAntigravityCursorSkipsNonLineRecords(t *testing.T) {
	transcript := strings.Join([]string{
		`{"type":"SYSTEM_META","createdAt":"2026-12-25T10:00:00Z"}`,
		`{"type":"TOOL_RESULT","createdAt":"2026-12-25T10:00:01Z"}`,
		`{"type":"PLANNER_RESPONSE","createdAt":"2026-12-25T10:00:02Z","content":"First answer"}`,
		`{"type":"SYSTEM_META","createdAt":"2026-12-25T10:00:03Z"}`,
		`{"type":"PLANNER_RESPONSE","createdAt":"2026-12-25T10:00:04Z","content":"Second answer"}`,
	}, "\n") + "\n"

	var first agentStreamChunk
	if err := readAntigravityAgentStreamRecords(t.Context(), strings.NewReader(transcript), nil, 0, 1, &first); err != nil {
		t.Fatalf("first read: %v", err)
	}
	if len(first.lines) != 1 || first.lines[0].Index != 2 || first.lines[0].Next != 3 || first.next != 3 || !first.more {
		t.Fatalf("first chunk = %+v, want single line index=2 next=3 more=true", first)
	}

	var second agentStreamChunk
	if err := readAntigravityAgentStreamRecords(t.Context(), strings.NewReader(transcript), nil, first.next, 10, &second); err != nil {
		t.Fatalf("second read: %v", err)
	}
	if len(second.lines) != 1 || second.lines[0].Index != 4 || second.lines[0].Next != 5 || second.next != 5 || second.more {
		t.Fatalf("second chunk = %+v, want single line index=4 next=5 more=false", second)
	}

	var third agentStreamChunk
	if err := readAntigravityAgentStreamRecords(t.Context(), strings.NewReader(transcript), nil, second.next, 10, &third); err != nil {
		t.Fatalf("third read: %v", err)
	}
	if len(third.lines) != 0 || third.next != 0 {
		// Nothing beyond index 5; next stays at cursor (caller keeps max(cursor, chunk.next)).
		if len(third.lines) != 0 {
			t.Fatalf("third chunk replayed lines: %+v", third.lines)
		}
	}
}

// TestSubagentSSEStreamUnsupportedDriverMetaAndEnd verifies that tools keeping no per-subagent
// transcript (such as Codex) emit event: meta with transcript_supported: false and event: end.
func TestSubagentSSEStreamUnsupportedDriverMetaAndEnd(t *testing.T) {
	f := newMoveFixture(t)
	// Re-label the run's driver to codex to test unsupported subagent transcript behavior.
	setRunColumn(t, f, colRunProfileDriver, providerDriverCodex)

	ts := httptest.NewServer(f.h.srv.Handler())
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/v1/m/sessions/runs/"+f.runRef+"/activity/agents/sub-codex-1/stream", nil)
	req.Header.Set("Authorization", "Bearer "+f.admin)
	req.Header.Set("X-Olivares-Tenant", f.tenant.String())
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("Codex subagent stream status = %d, want 200 SSE", res.StatusCode)
	}
	events := readSSEEvents(t, bufio.NewReader(res.Body), true, 8)
	if len(events) < 2 || events[0].name != "meta" || events[1].name != "end" {
		t.Fatalf("expected [meta, end], got %+v", events)
	}
	var meta agentStreamMetaDTO
	if err := json.Unmarshal([]byte(events[0].data), &meta); err != nil || meta.TranscriptSupported {
		t.Fatalf("expected transcript_supported=false, got %s (%v)", events[0].data, err)
	}
}
