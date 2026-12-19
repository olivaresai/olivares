// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package logtail

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
)

func TestEmitFinalTrimsCRAndSkipsBlankP56(t *testing.T) {
	var got []string
	collect := func(line []byte) error {
		got = append(got, string(line))
		return nil
	}

	if err := emitFinal([]byte("alpha\r"), collect); err != nil {
		t.Fatalf("emitFinal(alpha\\r): %v", err)
	}
	if err := emitFinal([]byte("\r"), collect); err != nil {
		t.Fatalf("emitFinal(\\r): %v", err)
	}
	if err := emitFinal(nil, collect); err != nil {
		t.Fatalf("emitFinal(nil): %v", err)
	}
	if err := emitFinal([]byte("beta"), collect); err != nil {
		t.Fatalf("emitFinal(beta): %v", err)
	}
	if !reflect.DeepEqual(got, []string{"alpha", "beta"}) {
		t.Fatalf("emitted = %v, want [alpha beta]", got)
	}

	sentinel := errors.New("stop")
	if err := emitFinal([]byte("gamma"), func([]byte) error { return sentinel }); !errors.Is(err, sentinel) {
		t.Fatalf("emitFinal error = %v, want sentinel", err)
	}
}

func TestRotatedAwayAndWaitHelpersP56(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.log")
	if err := os.WriteFile(path, []byte("one\n"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	fi1, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}

	rotated, err := rotatedAway(path, fi1)
	if err != nil || rotated {
		t.Fatalf("rotatedAway(same) = (%v, %v), want (false, nil)", rotated, err)
	}

	rotatedPath := filepath.Join(dir, "audit.log.1")
	if err := os.Rename(path, rotatedPath); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if _, err := rotatedAway(path, fi1); err == nil {
		t.Fatal("rotatedAway(missing) succeeded, want error")
	}

	if err := os.WriteFile(path, []byte("two\n"), 0o600); err != nil {
		t.Fatalf("WriteFile new: %v", err)
	}
	rotated, err = rotatedAway(path, fi1)
	if err != nil || !rotated {
		t.Fatalf("rotatedAway(replaced) = (%v, %v), want (true, nil)", rotated, err)
	}

	if err := wait(context.Background(), time.Millisecond); err != nil {
		t.Fatalf("wait(1ms) = %v, want nil", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := wait(ctx, time.Minute); !errors.Is(err, context.Canceled) {
		t.Fatalf("wait(canceled) = %v, want context.Canceled", err)
	}
}

func TestTailBatchCRLFBlankLinesAndFinalLineErrorP56(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "batch.log")
	content := "\r\nfirst\r\n\n\r\nsecond\nfinal-no-newline\r"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	var got []string
	err := Tail(context.Background(), path, Options{Follow: false}, func(line []byte) error {
		got = append(got, string(line))
		return nil
	})
	if err != nil {
		t.Fatalf("Tail(batch): %v", err)
	}
	want := []string{"first", "second", "final-no-newline"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("lines = %v, want %v", got, want)
	}

	sentinel := errors.New("final line rejected")
	err = Tail(context.Background(), path, Options{Follow: false}, func(line []byte) error {
		if string(line) == "final-no-newline" {
			return sentinel
		}
		return nil
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("Tail final-line error = %v, want sentinel", err)
	}
}

func TestTailFollowDefaultPollAndCopyTruncateP56(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "follow.log")
	if err := os.WriteFile(path, []byte("init\npartial-"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var (
		mu    sync.Mutex
		lines []string
	)
	gotLine := make(chan string, 8)
	done := make(chan error, 1)
	go func() {
		done <- Tail(ctx, path, Options{Follow: true, PollInterval: 5 * time.Millisecond}, func(line []byte) error {
			s := string(line)
			mu.Lock()
			lines = append(lines, s)
			mu.Unlock()
			gotLine <- s
			return nil
		})
	}()

	waitFor := func(want string) {
		t.Helper()
		select {
		case got := <-gotLine:
			if got != want {
				t.Fatalf("got line %q, want %q", got, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for line %q", want)
		}
	}

	waitFor("init")

	// Copytruncate: truncating to 0 and writing a shorter new line drops the stale partial line.
	if err := os.Truncate(path, 0); err != nil {
		t.Fatalf("Truncate: %v", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	if _, err := f.WriteString("fresh\n"); err != nil {
		_ = f.Close()
		t.Fatalf("WriteString: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	waitFor("fresh")
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Tail(follow) = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Tail to exit after cancel")
	}

	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(lines, []string{"init", "fresh"}) {
		t.Fatalf("collected lines = %v, want [init fresh]", lines)
	}
}
