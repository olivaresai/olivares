// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package cliruntime

import (
	"bytes"
	"testing"
	"time"
)

func TestSeqRingDefaultsAndAppendRead(t *testing.T) {
	t.Parallel()

	r := newSeqRing(0, 0)
	if r.maxCount != 4096 {
		t.Fatalf("default maxCount = %d, want 4096", r.maxCount)
	}
	if r.maxBytes != 8<<20 {
		t.Fatalf("default maxBytes = %d, want %d", r.maxBytes, 8<<20)
	}

	// Empty ring read reports nextSeq = 1 and no gap.
	empty := r.readFrom(0)
	if len(empty.frames) != 0 || empty.next != 1 || empty.gap || empty.dropped != 0 || empty.closed {
		t.Fatalf("empty readFrom(0) = %+v, want empty with next=1", empty)
	}

	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	buf := []byte("hello")
	seq1 := r.append(StreamStdout, buf, now)
	if seq1 != 1 {
		t.Fatalf("first seq = %d, want 1", seq1)
	}
	// Mutating caller slice must not mutate stored frame.
	buf[0] = 'X'

	seq2 := r.append(StreamStderr, []byte("world"), now.Add(time.Second))
	if seq2 != 2 {
		t.Fatalf("second seq = %d, want 2", seq2)
	}

	rd := r.readFrom(1)
	if rd.gap || rd.dropped != 0 || rd.next != 3 || len(rd.frames) != 2 {
		t.Fatalf("readFrom(1) = %+v, want 2 frames with next=3", rd)
	}
	if string(rd.frames[0].Data) != "hello" || rd.frames[0].Stream != StreamStdout || rd.frames[0].Seq != 1 {
		t.Fatalf("frame[0] = %+v, want seq=1 stdout hello", rd.frames[0])
	}
	if string(rd.frames[1].Data) != "world" || rd.frames[1].Stream != StreamStderr || rd.frames[1].Seq != 2 {
		t.Fatalf("frame[1] = %+v, want seq=2 stderr world", rd.frames[1])
	}

	// Mutating returned frame must not mutate ring storage.
	rd.frames[0].Data[0] = 'Z'
	rd2 := r.readFrom(1)
	if string(rd2.frames[0].Data) != "hello" {
		t.Fatalf("frame data mutated through returned copy: got %q, want %q", rd2.frames[0].Data, "hello")
	}

	// Cursor at nextSeq returns zero frames and no gap.
	caughtUp := r.readFrom(3)
	if len(caughtUp.frames) != 0 || caughtUp.next != 3 || caughtUp.gap {
		t.Fatalf("readFrom(3) = %+v, want 0 frames, next=3, gap=false", caughtUp)
	}
}

func TestSeqRingEvictionAndGapReporting(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	t.Run("eviction by maxCount", func(t *testing.T) {
		t.Parallel()
		r := newSeqRing(2, 1024)
		r.append(StreamStdout, []byte("a"), now)
		r.append(StreamStdout, []byte("b"), now)
		r.append(StreamStdout, []byte("c"), now)
		r.append(StreamStdout, []byte("d"), now)

		// Cursor 0 (initial attach) clamps to firstSeq without reporting a gap.
		rd0 := r.readFrom(0)
		if rd0.gap || rd0.dropped != 0 || len(rd0.frames) != 2 || rd0.frames[0].Seq != 3 || rd0.frames[1].Seq != 4 {
			t.Fatalf("readFrom(0) = %+v, want seqs 3,4 without gap", rd0)
		}

		// Cursor 1 (slow subscriber) reports a gap of 2 dropped frames (seqs 1 and 2).
		rd1 := r.readFrom(1)
		if !rd1.gap || rd1.dropped != 2 || len(rd1.frames) != 2 || rd1.frames[0].Seq != 3 {
			t.Fatalf("readFrom(1) = %+v, want gap=true dropped=2 starting at seq 3", rd1)
		}
	})

	t.Run("eviction by maxBytes retains at least newest frame", func(t *testing.T) {
		t.Parallel()
		r := newSeqRing(10, 5)
		r.append(StreamStdout, []byte("1234"), now)
		r.append(StreamStdout, []byte("5678"), now)
		// Single frame larger than maxBytes is still retained because len(frames) > 1 guards eviction.
		r.append(StreamStdout, []byte("oversized-frame"), now)

		rd := r.readFrom(1)
		if !rd.gap || rd.dropped != 2 || len(rd.frames) != 1 {
			t.Fatalf("readFrom(1) = %+v, want 1 retained frame with dropped=2", rd)
		}
		if !bytes.Equal(rd.frames[0].Data, []byte("oversized-frame")) {
			t.Fatalf("retained data = %q, want oversized-frame", rd.frames[0].Data)
		}
	})
}

func TestSeqRingCloseWaitAndFollow(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	t.Run("wait notifies on append and close is idempotent", func(t *testing.T) {
		t.Parallel()
		r := newSeqRing(16, 1024)
		w1 := r.wait()
		r.append(StreamStdout, []byte("one"), now)
		select {
		case <-w1:
		case <-time.After(time.Second):
			t.Fatal("wait channel did not close after append")
		}

		w2 := r.wait()
		r.close()
		select {
		case <-w2:
		case <-time.After(time.Second):
			t.Fatal("wait channel did not close after close")
		}
		// Second close must be a safe no-op.
		r.close()
		rd := r.readFrom(1)
		if !rd.closed || len(rd.frames) != 1 {
			t.Fatalf("readFrom after close = %+v, want closed=true with 1 frame", rd)
		}
	})

	t.Run("followRing drains and closes when ring closes", func(t *testing.T) {
		t.Parallel()
		r := newSeqRing(16, 1024)
		r.append(StreamStdout, []byte("first"), now)
		stop := make(chan struct{})
		defer close(stop)

		ch := followRing(r, 1, stop)
		f1 := <-ch
		if f1.Seq != 1 || string(f1.Data) != "first" {
			t.Fatalf("first followed frame = %+v, want seq=1 first", f1)
		}

		r.append(StreamStderr, []byte("second"), now)
		r.close()

		f2, ok := <-ch
		if !ok || f2.Seq != 2 || string(f2.Data) != "second" {
			t.Fatalf("second followed frame = %+v (ok=%v), want seq=2 second", f2, ok)
		}
		if _, ok := <-ch; ok {
			t.Fatal("expected followRing channel to close after ring.close()")
		}
	})

	t.Run("followRing stops when stop channel closes", func(t *testing.T) {
		t.Parallel()
		r := newSeqRing(16, 1024)
		stop := make(chan struct{})
		ch := followRing(r, 1, stop)
		close(stop)
		select {
		case _, ok := <-ch:
			if ok {
				t.Fatal("unexpected frame after stop")
			}
		case <-time.After(time.Second):
			t.Fatal("followRing did not exit after stop closed")
		}
	})
}

func TestKindsAndDriverFactLookups(t *testing.T) {
	t.Parallel()

	kinds := Kinds()
	if len(kinds) != 3 {
		t.Fatalf("Kinds() = %v, want 3 kinds", kinds)
	}
	// Mutating returned slice must not affect subsequent calls.
	kinds[0] = "mutated"
	if again := Kinds(); again[0] != KindClaude {
		t.Fatalf("Kinds() was mutated: got %v", again)
	}

	for _, k := range Kinds() {
		if env := ConfigHomeEnv(k); env == "" {
			t.Errorf("ConfigHomeEnv(%q) = empty, want non-empty", k)
		}
		if prog := OfficialProgram(k); prog == "" {
			t.Errorf("OfficialProgram(%q) = empty, want non-empty", k)
		}
	}
	if got := ConfigHomeEnv("unknown-cli"); got != "" {
		t.Fatalf("ConfigHomeEnv(unknown) = %q, want empty", got)
	}
	if got := OfficialProgram("unknown-cli"); got != "" {
		t.Fatalf("OfficialProgram(unknown) = %q, want empty", got)
	}
}
