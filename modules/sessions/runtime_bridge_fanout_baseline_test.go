// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// ⛔ THESE THREE WITNESSES ARE WRITTEN BEFORE THE CHANGE, AND THAT IS HALF OF THEIR VALUE.
//
// K2 option 4 —"always consume, defer only the row writes"— touches the pump of `bridge`
// (runtime_bridge.go:30-56), which does THREE things for each frame:
//
//	seq := lr.ring.append(...)                      (1) the RING, source of truth for attach
//	if lr.recordIO { recorder.Record(...) }         (2) the RECORDER
//	if stdout { m.onStdout(...) }                   (3) the ROWS  <- the only thing that is deferred
//
// That (1) and (2) survive intact is **structurally obvious**, and that is why it has to be
// measured: the obvious is exactly what nobody checks. PLAN asked for witnesses that are "proven,
// not quoted".
//
// A witness written AFTER the change gets shaped to pass it. Written before, it measures today's
// behavior and option 4 will have to keep satisfying it without touching it.

type countingRecorder struct {
	mu    sync.Mutex
	seqs  []int64
	final int
}

func (c *countingRecorder) Record(_ context.Context, _ model.TenantID, _ string, f RecordedFrame) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seqs = append(c.seqs, f.Seq)
	return nil
}

func (c *countingRecorder) Finalize(context.Context, model.TenantID, string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.final++
	return nil
}

func (c *countingRecorder) snapshot() ([]int64, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]int64(nil), c.seqs...), c.final
}

// newFanoutRun starts a live run with a fake process on an UNBUFFERED channel, which is the
// synchronization point: the send does not return until the pump has received the frame.
func newFanoutRun(t *testing.T, rec Recorder, record bool) (*Module, *fakeProc, *liveRun) {
	t.Helper()
	proc := &fakeProc{out: make(chan OutputFrame), stopped: make(chan struct{})}
	opts := []Option{
		WithRunner(&handoffRunner{proc: proc}),
		WithCredentialSource(staticCred()),
		WithLaunchGate(&spyGate{inner: LaunchDecision{Allowed: true, RecordIO: record}}),
	}
	m, _, tenant, _ := newRuntimeHarness(t, opts...)
	if rec != nil {
		WithRecorder(rec)(m)
	}
	dto, err := createProfiledTestRun(t, m, context.Background(), tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative,
		WorkspaceRef: registerTestWorkspace(t, m, tenant, t.TempDir()),
		Actor:        "user:u1", ActorKind: model.ActorUser,
	})
	if err != nil {
		t.Fatalf("createRun: %v", err)
	}
	lr, ok := m.rt.getLive(tenant, dto.RunRef)
	if !ok {
		t.Fatalf("run %s has no live handle", dto.RunRef)
	}
	t.Cleanup(func() {
		proc.finish(0)
		select {
		case <-lr.finalizedCh:
		case <-time.After(30 * time.Second):
		}
	})
	return m, proc, lr
}

// ringWithAtLeast waits until the ring has PUBLISHED n frames and returns the read. It exists
// because `proc.out` HAS NO BUFFER and that is misleading: the send returns when the pump
// RECEIVES the frame (`runtime_bridge.go:72`, `for frame := range`), not when it PUBLISHES it
// (`:74`, `ring.append`) — and between receiving and publishing there is an `m.now()`, a
// `Record` and an `onStdout`. Reading right after the last send is reading the writer midway:
// measured, 7 of 20 runs with `-count=20 -parallel 16` came up exactly one frame short, which is
// what turned `control-plane` red on the runner and never on an idle box.
//
// It waits on the SAME path attach uses (`runtime_api.go:322`): a snapshot of `wait()` BEFORE
// reading, so an append between the read and the select is not a lost wakeup.
//
// It is NOT a tolerance: the caller still requires == n and the sequence 1..N without gaps. If
// a frame is truly LOST, the wait times out and the short read reaches the assertion anyway,
// which fails with the same message.
func ringWithAtLeast(r *outputRing, n int, within time.Duration) ringRead {
	deadline := time.After(within)
	for {
		wake := r.wait()
		rd := r.readFrom(0)
		if len(rd.frames) >= n {
			return rd
		}
		select {
		case <-wake:
		case <-deadline:
			return rd
		}
	}
}

// TestTheRingAndTheRecorderSeeEveryFrame — witnesses T1 and T2 together, because they share a
// run and comparing their sequences WITH EACH OTHER is stronger than checking them separately.
func TestTheRingAndTheRecorderSeeEveryFrame(t *testing.T) {
	t.Parallel()

	rec := &countingRecorder{}
	_, proc, lr := newFanoutRun(t, rec, true)

	const n = 12
	for i := 0; i < n; i++ {
		proc.out <- OutputFrame{Stream: streamStderr, Data: []byte(fmt.Sprintf("frame-%02d", i))}
	}

	// T1 · THE RING. It is read on the SAME path attach uses (runtime_api.go:323), and it is
	// WAITED on the same path too: the unbuffered send only proves that the pump received
	// the frame, not that it published it.
	read := ringWithAtLeast(lr.ring, n, 30*time.Second)
	if len(read.frames) != n {
		t.Fatalf("the ring has %d frames of %d: attach would serve an incomplete "+
			"stream, and that is the source of truth for whoever attaches", len(read.frames), n)
	}
	for i, f := range read.frames {
		if want := int64(i + 1); f.Seq != want {
			t.Fatalf("seq[%d] = %d, want %d — the ring sequence is not 1..N without gaps: %v",
				i, f.Seq, want, read.frames)
		}
		if got, want := string(f.Data), fmt.Sprintf("frame-%02d", i); got != want {
			t.Fatalf("frames[%d] = %q, want %q: they arrived in a different ORDER", i, got, want)
		}
	}
	if read.gap {
		t.Fatalf("the ring declares a gap (dropped=%d) with only %d frames: there should be "+
			"no eviction at this size", read.dropped, n)
	}

	// T2 · THE RECORDER, and with the SAME seq as the ring.
	seqs, _ := rec.snapshot()
	if len(seqs) != n {
		t.Fatalf("the recorder received %d frames of %d: the governed I/O evidence "+
			"would have a gap that nobody declares", len(seqs), n)
	}
	for i, s := range seqs {
		if s != read.frames[i].Seq {
			t.Fatalf("recorder seq[%d]=%d but the ring says %d: the two outputs of the same "+
				"frame stopped matching", i, s, read.frames[i].Seq)
		}
	}
}

// TestTheBridgeKeepsDrainingUnderAnUnbufferedProducer — witness T3, and the ONLY one of the three
// that can really break.
//
// ⛔ NO `t.Parallel()`, ON PURPOSE: it measures a SPAN OF TIME. Under parallelism the number stops
// measuring the pump and starts measuring the box — the same reason as in runtime_finalize_wait_test.go.
//
// ⛔ AND ITS FAILURE HAS TO TELL "IT BLOCKED" FROM "IT WAS SLOW". The channel is UNBUFFERED, so if the
// pump stopped draining, send N+1 would never return and the test would HANG instead of failing. That
// is why the send runs against a deadline and the message says HOW MANY got in before it stopped: a
// timeout that only says "expired" cannot tell a stopped pump from a slow box.
func TestTheBridgeKeepsDrainingUnderAnUnbufferedProducer(t *testing.T) {
	_, proc, lr := newFanoutRun(t, nil, false)

	const n = 24
	const perFrame = 5 * time.Second
	delivered := 0
	for i := 0; i < n; i++ {
		select {
		case proc.out <- OutputFrame{Stream: streamStderr, Data: []byte("x")}:
			delivered++
		case <-time.After(perFrame):
			t.Fatalf("the send of frame %d did not return within %s: with an UNBUFFERED channel that "+
				"means the pump STOPPED DRAINING — %d of %d got in before it stopped. "+
				"It is not slowness: it is backpressure that did not exist before",
				i, perFrame, delivered, n)
		}
	}
	if got := len(ringWithAtLeast(lr.ring, n, 30*time.Second).frames); got != n {
		t.Fatalf("all %d sends went in but the ring has %d: the pump accepted frames "+
			"that it then did not publish", n, got)
	}
}
