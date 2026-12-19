// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package unixsock

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestTooLongErrorMessage(t *testing.T) {
	err := &TooLong{N: 142}
	msg := err.Error()
	for _, want := range []string{"142", "107", "/proc", "TMPDIR"} {
		if !strings.Contains(msg, want) {
			t.Errorf("TooLong.Error() = %q, want substring %q", msg, want)
		}
	}
}

func TestRouteShortAndBoundaryPath(t *testing.T) {
	short := "/tmp/short.sock"
	route, done, err := Route(short)
	if err != nil {
		t.Fatalf("Route(%q): %v", short, err)
	}
	if route != short {
		t.Fatalf("route = %q, want %q", route, short)
	}
	done()
	done() // idempotent

	exact := "/" + strings.Repeat("a", PathMax-1)
	if len(exact) != PathMax {
		t.Fatalf("len(exact) = %d, want %d", len(exact), PathMax)
	}
	route, done, err = Route(exact)
	if err != nil {
		t.Fatalf("Route(exact PathMax): %v", err)
	}
	if route != exact {
		t.Fatalf("route = %q, want %q", route, exact)
	}
	done()
}

func TestRouteOverPathMaxWithoutProcReturnsTooLong(t *testing.T) {
	orig := ProcFDRoute
	ProcFDRoute = func() bool { return false }
	t.Cleanup(func() { ProcFDRoute = orig })

	longPath := "/" + strings.Repeat("b", PathMax+10)
	route, done, err := Route(longPath)
	if route != "" || done != nil {
		t.Fatalf("expected empty route and nil done on error, got route=%q doneNonNil=%t", route, done != nil)
	}
	var tl *TooLong
	if !errors.As(err, &tl) {
		t.Fatalf("expected *TooLong error, got %T: %v", err, err)
	}
	if tl.N != len(longPath) {
		t.Fatalf("TooLong.N = %d, want %d", tl.N, len(longPath))
	}
}

func TestRouteOverPathMaxMissingDir(t *testing.T) {
	if runtime.GOOS != "linux" || !ProcFDRoute() {
		t.Skip("requires Linux /proc/self/fd")
	}
	missing := filepath.Join(t.TempDir(), strings.Repeat("missing/", 16), "s.sock")
	if len(missing) <= PathMax {
		t.Fatalf("test path len = %d, want > %d", len(missing), PathMax)
	}
	route, done, err := Route(missing)
	if err == nil || route != "" || done != nil {
		t.Fatalf("expected error for missing dir, got route=%q doneNonNil=%t err=%v", route, done != nil, err)
	}
	if !strings.Contains(err.Error(), "socket's directory") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRouteOverPathMaxOversizedBasenameReturnsTooLong(t *testing.T) {
	if runtime.GOOS != "linux" || !ProcFDRoute() {
		t.Skip("requires Linux /proc/self/fd")
	}
	dir := t.TempDir()
	longBase := filepath.Join(dir, strings.Repeat("x", PathMax)+".sock")
	route, done, err := Route(longBase)
	if route != "" || done != nil {
		t.Fatalf("expected empty route and nil done, got route=%q doneNonNil=%t", route, done != nil)
	}
	var tl *TooLong
	if !errors.As(err, &tl) {
		t.Fatalf("expected *TooLong for oversized basename, got %T: %v", err, err)
	}
}

func TestBindPermissionsAndDialShortAndLongPaths(t *testing.T) {
	shortSock := filepath.Join(t.TempDir(), "short.sock")
	if len(shortSock) > PathMax {
		t.Skipf("t.TempDir() already exceeds PathMax (%d)", len(shortSock))
	}
	exerciseSocketRoundTrip(t, shortSock)

	if runtime.GOOS != "linux" || !ProcFDRoute() {
		return
	}
	nested := filepath.Join(t.TempDir(), strings.Repeat("d", 40), strings.Repeat("e", 40), strings.Repeat("f", 40))
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	longSock := filepath.Join(nested, "relay.sock")
	if len(longSock) <= PathMax {
		t.Fatalf("longSock len = %d, want > %d", len(longSock), PathMax)
	}
	exerciseSocketRoundTrip(t, longSock)
}

func exerciseSocketRoundTrip(t *testing.T, sockPath string) {
	t.Helper()
	route, done, err := Route(sockPath)
	if err != nil {
		t.Fatalf("Route(%q): %v", sockPath, err)
	}
	if len(route) > PathMax {
		done()
		t.Fatalf("len(route) = %d, exceeds PathMax %d", len(route), PathMax)
	}
	ln, err := net.Listen("unix", route)
	if err != nil {
		done()
		t.Fatalf("net.Listen(%q): %v", route, err)
	}
	t.Cleanup(func() {
		_ = ln.Close()
		done()
		done() // verify cleanup is idempotent
	})

	if err := os.Chmod(sockPath, 0o600); err != nil {
		t.Fatalf("Chmod(%q): %v", sockPath, err)
	}
	info, err := os.Stat(sockPath)
	if err != nil {
		t.Fatalf("Stat(%q): %v", sockPath, err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("expected socket mode for %q, got %v", sockPath, info.Mode())
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("socket perm = %#o, want 0600", perm)
	}

	accepted := make(chan []byte, 1)
	go func() {
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			return
		}
		defer conn.Close()
		msg, _ := io.ReadAll(conn)
		accepted <- msg
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := Dial(ctx, sockPath)
	if err != nil {
		t.Fatalf("Dial(%q): %v", sockPath, err)
	}
	want := []byte("ping-unixsock")
	if _, err := conn.Write(want); err != nil {
		_ = conn.Close()
		t.Fatalf("Write: %v", err)
	}
	if err := conn.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	select {
	case got := <-accepted:
		if !bytes.Equal(got, want) {
			t.Fatalf("received %q, want %q", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for server accept")
	}
}

func TestDialErrors(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if _, err := Dial(ctx, filepath.Join(t.TempDir(), "nonexistent.sock")); err == nil {
		t.Fatal("expected error dialing nonexistent socket")
	}

	orig := ProcFDRoute
	ProcFDRoute = func() bool { return false }
	t.Cleanup(func() { ProcFDRoute = orig })

	longPath := "/" + strings.Repeat("z", PathMax+5)
	_, err := Dial(ctx, longPath)
	var tl *TooLong
	if !errors.As(err, &tl) {
		t.Fatalf("expected *TooLong from Dial without /proc, got %T: %v", err, err)
	}
}
