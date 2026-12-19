// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package cliruntime

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
)

type p13Pump struct {
	frames   chan Frame
	pid      int
	waitCode int
	waitErr  error
	stopErr  error

	mu   sync.Mutex
	sent [][]byte
	once sync.Once
}

func newP13Pump(pid, waitCode int, waitErr, stopErr error) *p13Pump {
	return &p13Pump{
		frames:   make(chan Frame, 8),
		pid:      pid,
		waitCode: waitCode,
		waitErr:  waitErr,
		stopErr:  stopErr,
	}
}

func (p *p13Pump) Send(_ context.Context, line []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	cp := append([]byte(nil), line...)
	p.sent = append(p.sent, cp)
	return nil
}

func (p *p13Pump) Frames() <-chan Frame { return p.frames }
func (p *p13Pump) Wait() (int, error)   { return p.waitCode, p.waitErr }
func (p *p13Pump) PID() int             { return p.pid }

func (p *p13Pump) Stop(_ context.Context) error {
	p.closeFrames()
	return p.stopErr
}

func (p *p13Pump) closeFrames() {
	p.once.Do(func() { close(p.frames) })
}

func TestKindsAndDriverFactsLookupP13(t *testing.T) {
	t.Parallel()

	kinds := Kinds()
	if !slices.Equal(kinds, []string{KindClaude, KindCodex, KindGrok}) {
		t.Fatalf("Kinds() = %v", kinds)
	}
	// Mutating the returned slice must not affect subsequent calls.
	kinds[0] = "mutated"
	if Kinds()[0] != KindClaude {
		t.Fatalf("Kinds() did not return a fresh copy")
	}

	for _, k := range []string{KindClaude, KindCodex, KindGrok} {
		if ConfigHomeEnv(k) == "" {
			t.Errorf("ConfigHomeEnv(%q) is empty", k)
		}
		if OfficialProgram(k) == "" {
			t.Errorf("OfficialProgram(%q) is empty", k)
		}
	}
	for _, bad := range []string{"", "unknown", "CLAUDE"} {
		if got := ConfigHomeEnv(bad); got != "" {
			t.Errorf("ConfigHomeEnv(%q) = %q, want empty", bad, got)
		}
		if got := OfficialProgram(bad); got != "" {
			t.Errorf("OfficialProgram(%q) = %q, want empty", bad, got)
		}
	}
}

func TestSessionIDFromFrameP13(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		data string
		want string
	}{
		{"session_id", `{"session_id":"sess-1"}`, "sess-1"},
		{"thread_id", `{"thread_id":"thr-2"}`, "thr-2"},
		{"nested_result_thread_id", `{"result":{"thread_id":"thr-3"}}`, "thr-3"},
		{"session_id_wins_over_thread_id", `{"session_id":"s1","thread_id":"t1"}`, "s1"},
		{"bare_id_ignored", `{"id":"not-a-session"}`, ""},
		{"empty_json_object", `{}`, ""},
		{"invalid_json", `not-json`, ""},
		{"empty_bytes", ``, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sessionIDFromFrame([]byte(tc.data)); got != tc.want {
				t.Errorf("sessionIDFromFrame(%q) = %q, want %q", tc.data, got, tc.want)
			}
		})
	}
}

func TestHostedLifecycleAndAttachReconnectP13(t *testing.T) {
	t.Parallel()

	pump := newP13Pump(4242, 0, nil, nil)
	h := Host(pump, HostedMeta{
		Ref:        "sess-ref-1",
		Kind:       KindClaude,
		Generation: 3,
	})

	if h.Ref() != "sess-ref-1" || h.Generation() != 3 || h.PID() != 4242 {
		t.Fatalf("unexpected metadata: ref=%q gen=%d pid=%d", h.Ref(), h.Generation(), h.PID())
	}

	ctx := context.Background()
	if err := h.Send(ctx, []byte("ping\n")); err != nil {
		t.Fatalf("Send while live failed: %v", err)
	}

	ch, cancel, err := h.Reconnect(1)
	if err != nil {
		t.Fatalf("Reconnect while live failed: %v", err)
	}
	defer cancel()

	// Emit a frame with empty Stream (should default to StreamStdout) carrying session_id.
	pump.frames <- Frame{Data: []byte(`{"session_id":"conv-99"}`)}
	pump.frames <- Frame{Stream: StreamStderr, Data: []byte("warn\n")}
	pump.closeFrames()

	var got []Frame
	for f := range ch {
		got = append(got, f)
	}
	if len(got) != 2 {
		t.Fatalf("got %d frames, want 2", len(got))
	}
	if got[0].Stream != StreamStdout {
		t.Fatalf("frame[0].Stream = %q, want %q", got[0].Stream, StreamStdout)
	}
	if got[1].Stream != StreamStderr {
		t.Fatalf("frame[1].Stream = %q, want %q", got[1].Stream, StreamStderr)
	}

	res, err := h.Wait()
	if err != nil {
		t.Fatalf("Wait() unexpected error: %v", err)
	}
	if !res.ProcessExited || res.ExitCode != 0 || res.Generation != 3 {
		t.Fatalf("Wait() result = %+v, want exited=true code=0 gen=3", res)
	}
	if h.ConversationID() != "conv-99" {
		t.Fatalf("ConversationID() = %q, want conv-99", h.ConversationID())
	}
	if err := h.Send(ctx, []byte("after-exit")); !errors.Is(err, ErrProcessGone) {
		t.Fatalf("Send after exit = %v, want ErrProcessGone", err)
	}
	if _, _, err := h.Reconnect(1); !errors.Is(err, ErrProcessGone) {
		t.Fatalf("Reconnect after exit = %v, want ErrProcessGone", err)
	}
}

func TestHostedStopWaitFailureSemanticsP13(t *testing.T) {
	t.Parallel()

	waitErr := errors.New("wait failed: unreaped child")
	stopErr := errors.New("kill failed")
	pump := newP13Pump(9999, -1, waitErr, stopErr)
	h := Host(pump, HostedMeta{
		Ref:            "sess-ref-2",
		Kind:           KindCodex,
		ConversationID: "preset-conv",
		Generation:     1,
	})

	res, err := h.Stop(context.Background())
	if !errors.Is(err, stopErr) {
		t.Fatalf("Stop() err = %v, want %v", err, stopErr)
	}
	if res.ProcessExited {
		t.Fatalf("ProcessExited must be false when pump.Wait() returns an error")
	}
	if res.ExitCode != -1 || res.Generation != 1 {
		t.Fatalf("unexpected Stop result: %+v", res)
	}
	if h.ConversationID() != "preset-conv" {
		t.Fatalf("ConversationID() = %q, want preset-conv", h.ConversationID())
	}
}
