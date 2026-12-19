// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package logtail

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEmitFinalCoverage(t *testing.T) {
	var seen []string
	rec := func(line []byte) error {
		seen = append(seen, string(line))
		return nil
	}

	if err := emitFinal(nil, rec); err != nil {
		t.Fatalf("emitFinal(nil) = %v", err)
	}
	if err := emitFinal([]byte{}, rec); err != nil {
		t.Fatalf("emitFinal(empty) = %v", err)
	}
	if err := emitFinal([]byte{'\r'}, rec); err != nil {
		t.Fatalf("emitFinal(CR-only) = %v", err)
	}
	if len(seen) != 0 {
		t.Fatalf("blank pending inputs emitted %v, want none", seen)
	}

	if err := emitFinal([]byte("hello\r"), rec); err != nil {
		t.Fatalf("emitFinal(hello+CR) = %v", err)
	}
	if err := emitFinal([]byte("world"), rec); err != nil {
		t.Fatalf("emitFinal(world) = %v", err)
	}
	if len(seen) != 2 || seen[0] != "hello" || seen[1] != "world" {
		t.Fatalf("seen = %v, want [hello world]", seen)
	}

	sentinel := errors.New("emit failed")
	if err := emitFinal([]byte("boom"), func([]byte) error { return sentinel }); !errors.Is(err, sentinel) {
		t.Fatalf("emitFinal error = %v, want sentinel", err)
	}
}

func TestRotatedAwayCoverage(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "audit.log")
	if err := os.WriteFile(p, []byte("a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}

	rotated, err := rotatedAway(p, fi)
	if err != nil || rotated {
		t.Fatalf("same file: rotated=%v err=%v, want false, nil", rotated, err)
	}

	if err := os.Rename(p, p+".1"); err != nil {
		t.Fatal(err)
	}
	rotated, err = rotatedAway(p, fi)
	if err == nil || rotated {
		t.Fatalf("missing file: rotated=%v err=%v, want false, error", rotated, err)
	}

	if err := os.WriteFile(p, []byte("b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rotated, err = rotatedAway(p, fi)
	if err != nil || !rotated {
		t.Fatalf("replaced file: rotated=%v err=%v, want true, nil", rotated, err)
	}
}

func TestWaitCoverage(t *testing.T) {
	if err := wait(context.Background(), time.Millisecond); err != nil {
		t.Fatalf("wait(1ms) = %v, want nil", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := wait(ctx, time.Minute); !errors.Is(err, context.Canceled) {
		t.Fatalf("wait(canceled) = %v, want context.Canceled", err)
	}

	dctx, dcancel := context.WithDeadline(context.Background(), time.Unix(0, 0))
	defer dcancel()
	if err := wait(dctx, time.Minute); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("wait(deadline) = %v, want context.DeadlineExceeded", err)
	}
}

func TestTailBatchFinalLineErrorAndCROnlyCoverage(t *testing.T) {
	dir := t.TempDir()

	pCR := filepath.Join(dir, "cr.log")
	if err := os.WriteFile(pCR, []byte("first\n\r"), 0o600); err != nil {
		t.Fatal(err)
	}
	var got []string
	err := Tail(context.Background(), pCR, Options{Follow: false, PollInterval: -time.Second}, func(line []byte) error {
		got = append(got, string(line))
		return nil
	})
	if err != nil {
		t.Fatalf("Tail(CR-only trailing) = %v", err)
	}
	if len(got) != 1 || got[0] != "first" {
		t.Fatalf("got = %v, want [first]", got)
	}

	pErr := filepath.Join(dir, "err.log")
	if err := os.WriteFile(pErr, []byte("ok\nfinal-no-nl\r"), 0o600); err != nil {
		t.Fatal(err)
	}
	sentinel := errors.New("final line error")
	err = Tail(context.Background(), pErr, Options{Follow: false}, func(line []byte) error {
		if string(line) == "final-no-nl" {
			return sentinel
		}
		return nil
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("Tail(final line error) = %v, want sentinel", err)
	}
}

func TestTailFollowRotationFlushesPendingLineCoverage(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "rotate.log")
	if err := os.WriteFile(p, []byte("first\npending-tail"), 0o600); err != nil {
		t.Fatal(err)
	}

	lines := make(chan string, 8)
	errc := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		errc <- Tail(ctx, p, Options{Follow: true, PollInterval: 5 * time.Millisecond}, func(line []byte) error {
			lines <- string(line)
			return nil
		})
	}()

	waitLine := func(want string) {
		t.Helper()
		select {
		case got := <-lines:
			if got != want {
				t.Fatalf("got line %q, want %q", got, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for %q", want)
		}
	}

	waitLine("first")
	if err := os.Rename(p, p+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("after-rotate\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitLine("pending-tail")
	waitLine("after-rotate")

	cancel()
	if err := <-errc; !errors.Is(err, context.Canceled) {
		t.Fatalf("Tail returned %v, want context.Canceled", err)
	}
}
