// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package unixsock

import (
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func p40MakeLongSocketPath(t *testing.T, baseName string) string {
	t.Helper()
	dir := t.TempDir()
	for len(filepath.Join(dir, baseName)) <= PathMax {
		dir = filepath.Join(dir, "segment-p40-padding")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("MkdirAll(%q): %v", dir, err)
	}
	sock := filepath.Join(dir, baseName)
	if len(sock) <= PathMax {
		t.Fatalf("generated path length %d is not > PathMax (%d)", len(sock), PathMax)
	}
	return sock
}

func TestTooLongErrorMessageP40(t *testing.T) {
	err := &TooLong{N: 142}
	msg := err.Error()
	for _, want := range []string{"142", "107", "/proc", "TMPDIR"} {
		if !strings.Contains(msg, want) {
			t.Errorf("TooLong.Error() = %q, want substring %q", msg, want)
		}
	}
}

func TestRouteShortAndExactPathMaxP40(t *testing.T) {
	orig := ProcFDRoute
	ProcFDRoute = func() bool { return false }
	defer func() { ProcFDRoute = orig }()

	shortPath := "/tmp/olivares-p40.sock"
	route, done, err := Route(shortPath)
	if err != nil {
		t.Fatalf("Route(short) error = %v", err)
	}
	if route != shortPath {
		t.Fatalf("Route(short) = %q, want %q", route, shortPath)
	}
	if done == nil {
		t.Fatal("Route(short) returned nil done func")
	}
	done()
	done()

	exactPath := "/" + strings.Repeat("a", PathMax-1)
	if len(exactPath) != PathMax {
		t.Fatalf("exactPath len = %d, want %d", len(exactPath), PathMax)
	}
	routeExact, doneExact, err := Route(exactPath)
	if err != nil {
		t.Fatalf("Route(exact PathMax) error = %v", err)
	}
	if routeExact != exactPath {
		t.Fatalf("Route(exact PathMax) = %q, want %q", routeExact, exactPath)
	}
	doneExact()
}

func TestRouteOverPathMaxWithoutProcFDRouteP40(t *testing.T) {
	orig := ProcFDRoute
	ProcFDRoute = func() bool { return false }
	defer func() { ProcFDRoute = orig }()

	for _, length := range []int{PathMax + 1, PathMax + 50} {
		longPath := "/" + strings.Repeat("b", length-1)
		route, done, err := Route(longPath)
		if route != "" || done != nil {
			t.Fatalf("Route(len=%d) = (%q, done!=nil:%v), want empty route and nil done", length, route, done != nil)
		}
		var tl *TooLong
		if !errors.As(err, &tl) {
			t.Fatalf("Route(len=%d) error = %v, want *TooLong", length, err)
		}
		if tl.N != length {
			t.Fatalf("TooLong.N = %d, want %d", tl.N, length)
		}
	}
}

func TestRouteOverPathMaxViaProcLinuxP40(t *testing.T) {
	if runtime.GOOS != "linux" || !ProcFDRoute() {
		t.Skip("requires Linux with /proc/self/fd")
	}

	sockPath := p40MakeLongSocketPath(t, "s.sock")
	route, done, err := Route(sockPath)
	if err != nil {
		t.Fatalf("Route(long existing dir) error = %v", err)
	}
	defer done()

	if !strings.HasPrefix(route, "/proc/self/fd/") || !strings.HasSuffix(route, "/s.sock") {
		t.Fatalf("Route(long) = %q, want /proc/self/fd/<fd>/s.sock", route)
	}
	if len(route) > PathMax {
		t.Fatalf("Route(long) length = %d, exceeds PathMax (%d)", len(route), PathMax)
	}
	// Closing must be idempotent.
	done()
	done()

	// Missing directory returns a wrapped error.
	missing := filepath.Join(filepath.Dir(sockPath), "nonexistent-dir-p40", "s.sock")
	if _, _, err := Route(missing); err == nil || !strings.Contains(err.Error(), "the socket's directory") {
		t.Fatalf("Route(missing dir) error = %v, want directory open error", err)
	}

	// Basename so long that even /proc/self/fd/<fd>/<base> exceeds PathMax returns *TooLong.
	hugeBase := strings.Repeat("x", PathMax) + ".sock"
	hugePath := filepath.Join(filepath.Dir(sockPath), hugeBase)
	_, _, err = Route(hugePath)
	var tl *TooLong
	if !errors.As(err, &tl) {
		t.Fatalf("Route(huge basename) error = %v, want *TooLong", err)
	}
	if tl.N != len(hugePath) {
		t.Fatalf("TooLong.N = %d, want %d", tl.N, len(hugePath))
	}
}

func TestDialOverPathMaxErrorAndLocalRoundTripP40(t *testing.T) {
	// Without /proc/self/fd, Dial surfaces *TooLong immediately.
	orig := ProcFDRoute
	ProcFDRoute = func() bool { return false }
	longPath := "/" + strings.Repeat("c", PathMax+10)
	_, err := Dial(t.Context(), longPath)
	ProcFDRoute = orig

	var tl *TooLong
	if !errors.As(err, &tl) || tl.N != len(longPath) {
		t.Fatalf("Dial without /proc error = %v, want *TooLong{N:%d}", err, len(longPath))
	}

	if runtime.GOOS != "linux" || !ProcFDRoute() {
		t.Skip("requires Linux with /proc/self/fd for local unix socket round-trip")
	}

	sockPath := p40MakeLongSocketPath(t, "echo.sock")
	bindRoute, bindDone, err := Route(sockPath)
	if err != nil {
		t.Fatalf("Route for listen: %v", err)
	}
	defer bindDone()

	ln, err := net.Listen("unix", bindRoute)
	if err != nil {
		t.Fatalf("net.Listen(%q): %v", bindRoute, err)
	}
	defer ln.Close()

	accepted := make(chan error, 1)
	go func() {
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			accepted <- acceptErr
			return
		}
		defer conn.Close()
		_, writeErr := io.WriteString(conn, "pong-p40")
		accepted <- writeErr
	}()

	client, err := Dial(t.Context(), sockPath)
	if err != nil {
		t.Fatalf("Dial(%q): %v", sockPath, err)
	}
	defer client.Close()

	payload, err := io.ReadAll(client)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if string(payload) != "pong-p40" {
		t.Fatalf("received %q, want %q", string(payload), "pong-p40")
	}
	if acceptErr := <-accepted; acceptErr != nil {
		t.Fatalf("server handler: %v", acceptErr)
	}
}
