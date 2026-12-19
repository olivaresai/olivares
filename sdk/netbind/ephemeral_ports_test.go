// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package netbind

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"runtime"
	"strings"
	"testing"
)

type stubListener struct {
	addr   net.Addr
	closed bool
}

func (s *stubListener) Accept() (net.Conn, error) { return nil, net.ErrClosed }
func (s *stubListener) Close() error              { s.closed = true; return nil }
func (s *stubListener) Addr() net.Addr            { return s.addr }

// standInHost makes the package see a host that runs goos.
func standInHost(t *testing.T, goos string) {
	t.Helper()
	old := hostOS
	t.Cleanup(func() { hostOS = old })
	hostOS = goos
}

// captureLog returns the buffer the default logger writes to during the test.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var out bytes.Buffer
	old := slog.Default()
	t.Cleanup(func() { slog.SetDefault(old) })
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
	return &out
}

// sequentialPorts stands in for a kernel that hands out ephemeral ports in order
// from first, as macOS does from 49152.
func sequentialPorts(first int, opened *[]*stubListener) func(context.Context, string, string) (net.Listener, error) {
	return func(context.Context, string, string) (net.Listener, error) {
		s := &stubListener{addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: first + len(*opened)}}
		*opened = append(*opened, s)
		return s, nil
	}
}

func TestIsReservedSELinuxEphemeralPort(t *testing.T) {
	reserved := []int{
		33060,
		35357,
		38465, 38466, 38467, 38468, 38469,
		40040,
		43273,
		49000,
		49152, 49200, 49216, 49251,
		50000, 50002,
		50006, 50007, 50008,
		50010,
		51235,
		51954,
		60000,
		63132, 63150, 63164,
	}
	for _, port := range reserved {
		if !IsReservedSELinuxEphemeralPort(port) {
			t.Errorf("IsReservedSELinuxEphemeralPort(%d) = false, want true", port)
		}
	}

	safe := []int{
		32768,
		33059, 33061,
		35356, 35358,
		38464, 38470,
		40000, 40039, 40041,
		43272, 43274,
		48999, 49001,
		49151, 49252,
		49999, 50001, 50003, 50005, 50009, 50011,
		51234, 51236,
		51953, 51955,
		59999, 60001,
		60999,
		63131, 63165,
	}
	for _, port := range safe {
		if IsReservedSELinuxEphemeralPort(port) {
			t.Errorf("IsReservedSELinuxEphemeralPort(%d) = true, want false", port)
		}
	}
}

func TestListenAvoidReservedEphemeralPassesThroughOffLinux(t *testing.T) {
	for _, goos := range []string{"darwin", "windows", "freebsd"} {
		t.Run(goos, func(t *testing.T) {
			standInHost(t, goos)
			logged := captureLog(t)
			var opened []*stubListener
			ln, err := ListenAvoidReservedEphemeral(context.Background(), "tcp", "127.0.0.1:0", sequentialPorts(49152, &opened))
			if err != nil {
				t.Fatalf("the first port was refused: %v", err)
			}
			if len(opened) != 1 || ln != opened[0] || opened[0].closed {
				t.Fatalf("want the first port after one bind, got %v after %d", ln.Addr(), len(opened))
			}
			if logged.Len() != 0 {
				t.Errorf("unexpected log: %s", logged)
			}
		})
	}
}

func TestListenAvoidReservedEphemeralRetriesUntilSafePort(t *testing.T) {
	standInHost(t, "linux")
	seq := []*stubListener{
		{addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 38465}}, // gluster_port_t
		{addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 49152}}, // virt_migration_port_t
		{addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 41234}}, // safe ephemeral_port_t
	}
	attempts := 0
	ln, err := ListenAvoidReservedEphemeral(context.Background(), "tcp", "127.0.0.1:0", func(_ context.Context, _, _ string) (net.Listener, error) {
		for i := 0; i < attempts; i++ {
			if seq[i].closed {
				t.Errorf("rejected listener %d (%v) was closed before attempt %d completed", i, seq[i].addr, attempts)
			}
		}
		got := seq[attempts]
		attempts++
		return got, nil
	})
	if err != nil {
		t.Fatalf("ListenAvoidReservedEphemeral returned error: %v", err)
	}
	if attempts != 3 {
		t.Fatalf("attempts = %d, want 3", attempts)
	}
	if ln != seq[2] {
		t.Fatalf("returned listener %v, want %v", ln.Addr(), seq[2].addr)
	}
	if !seq[0].closed || !seq[1].closed {
		t.Errorf("rejected listeners must be closed on return: closed=[%v, %v]", seq[0].closed, seq[1].closed)
	}
	if seq[2].closed {
		t.Error("accepted listener was closed")
	}
}

func TestListenAvoidReservedEphemeralUsesLastPortWhenAllAttemptsReserved(t *testing.T) {
	standInHost(t, "linux")
	logged := captureLog(t)
	var opened []*stubListener
	ln, err := ListenAvoidReservedEphemeral(context.Background(), "tcp4", "127.0.0.1:0", sequentialPorts(49152, &opened))
	if err != nil {
		t.Fatalf("running out of retries refused the bind: %v", err)
	}
	if len(opened) != maxEphemeralPortRetries {
		t.Fatalf("attempts = %d, want %d", len(opened), maxEphemeralPortRetries)
	}
	last := opened[len(opened)-1]
	if ln != last || last.closed {
		t.Fatalf("returned %v (closed=%v), want the last listener open", ln.Addr(), last.closed)
	}
	for i, s := range opened[:len(opened)-1] {
		if !s.closed {
			t.Errorf("rejected listener %d was leaked open", i)
		}
	}
	if got := logged.String(); strings.Count(got, "level=WARN") != 1 || !strings.Contains(got, "port=49215") {
		t.Errorf("want one warning that names port 49215, got %q", got)
	}
}

// Holding the rejected listeners can itself exhaust the process's descriptors.
func TestListenAvoidReservedEphemeralUsesLastPortWhenNoMoreSockets(t *testing.T) {
	standInHost(t, "linux")
	logged := captureLog(t)
	var opened []*stubListener
	next := sequentialPorts(49152, &opened)
	ln, err := ListenAvoidReservedEphemeral(context.Background(), "tcp", "127.0.0.1:0", func(ctx context.Context, network, addr string) (net.Listener, error) {
		if len(opened) == 3 {
			return nil, errors.New("too many open files")
		}
		return next(ctx, network, addr)
	})
	if err != nil {
		t.Fatalf("a failed retry refused the bind: %v", err)
	}
	if ln != opened[2] || opened[2].closed || !opened[0].closed || !opened[1].closed {
		t.Fatalf("want only the last listener open, got %v", ln.Addr())
	}
	if !strings.Contains(logged.String(), "port=49154") {
		t.Errorf("want a warning that names port 49154, got %q", logged)
	}
}

func TestListenAvoidReservedEphemeralReportsFirstOpenError(t *testing.T) {
	standInHost(t, "linux")
	wantErr := errors.New("synthetic bind failure")
	ln, err := ListenAvoidReservedEphemeral(context.Background(), "tcp", "127.0.0.1:0", func(context.Context, string, string) (net.Listener, error) {
		return nil, wantErr
	})
	if !errors.Is(err, wantErr) || ln != nil {
		t.Fatalf("got (%v, %v), want only %v", ln, err, wantErr)
	}
}

func TestListenAvoidReservedEphemeralStopsWhenCanceled(t *testing.T) {
	standInHost(t, "linux")
	ctx, cancel := context.WithCancel(context.Background())
	first := &stubListener{addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 38465}}
	calls := 0
	ln, err := ListenAvoidReservedEphemeral(ctx, "tcp", "127.0.0.1:0", func(ctx context.Context, _, _ string) (net.Listener, error) {
		if calls++; calls == 1 {
			cancel()
			return first, nil
		}
		return nil, ctx.Err()
	})
	if !errors.Is(err, context.Canceled) || ln != nil {
		t.Fatalf("got (%v, %v), want only %v", ln, err, context.Canceled)
	}
	if !first.closed {
		t.Error("rejected listener was leaked open")
	}
}

func TestListenAvoidReservedEphemeralDoesNotRetryExplicitPort(t *testing.T) {
	standInHost(t, "linux")
	explicit := &stubListener{addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 38465}}
	calls := 0
	ln, err := ListenAvoidReservedEphemeral(context.Background(), "tcp", "127.0.0.1:38465", func(_ context.Context, _, _ string) (net.Listener, error) {
		calls++
		return explicit, nil
	})
	if err != nil {
		t.Fatalf("explicit port returned error: %v", err)
	}
	if calls != 1 || ln != explicit || explicit.closed {
		t.Fatalf("explicit port should pass through once without retry: calls=%d closed=%v", calls, explicit.closed)
	}
}

func TestListenReturnsSafeEphemeralPort(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only Linux has SELinux port labels")
	}
	ln, err := Listen(context.Background(), "tcp", "127.0.0.1:0", testPolicy())
	if err != nil {
		t.Fatalf("Listen(127.0.0.1:0) failed: %v", err)
	}
	defer ln.Close()
	port, ok := boundTCPPort(ln.Addr())
	if !ok {
		t.Fatalf("bound address %v has no TCP port", ln.Addr())
	}
	if IsReservedSELinuxEphemeralPort(port) {
		t.Fatalf("Listen(127.0.0.1:0) returned reserved SELinux port %d", port)
	}
}
