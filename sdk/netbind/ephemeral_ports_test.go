// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package netbind

import (
	"context"
	"errors"
	"net"
	"testing"
)

type stubListener struct {
	addr   net.Addr
	closed bool
}

func (s *stubListener) Accept() (net.Conn, error) { return nil, net.ErrClosed }
func (s *stubListener) Close() error              { s.closed = true; return nil }
func (s *stubListener) Addr() net.Addr            { return s.addr }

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

func TestListenAvoidReservedEphemeralRetriesUntilSafePort(t *testing.T) {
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

func TestListenAvoidReservedEphemeralFailsWhenAllAttemptsReserved(t *testing.T) {
	var opened []*stubListener
	ln, err := ListenAvoidReservedEphemeral(context.Background(), "tcp4", "127.0.0.1:0", func(_ context.Context, _, _ string) (net.Listener, error) {
		s := &stubListener{addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 38465}}
		opened = append(opened, s)
		return s, nil
	})
	if err == nil {
		t.Fatal("expected error when every attempt returns a reserved port")
	}
	if ln != nil {
		t.Fatalf("expected nil listener on exhaustion, got %v", ln.Addr())
	}
	if len(opened) != maxEphemeralPortRetries {
		t.Fatalf("attempts = %d, want %d", len(opened), maxEphemeralPortRetries)
	}
	for i, s := range opened {
		if !s.closed {
			t.Errorf("rejected listener %d was leaked open", i)
		}
	}
}

func TestListenAvoidReservedEphemeralClosesRejectedOnOpenError(t *testing.T) {
	first := &stubListener{addr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 38465}}
	wantErr := errors.New("synthetic bind failure")
	calls := 0
	ln, err := ListenAvoidReservedEphemeral(context.Background(), "tcp", "127.0.0.1:0", func(_ context.Context, _, _ string) (net.Listener, error) {
		calls++
		if calls == 1 {
			return first, nil
		}
		return nil, wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
	if ln != nil {
		t.Fatalf("expected nil listener on error, got %v", ln)
	}
	if !first.closed {
		t.Error("rejected listener from earlier attempt was not closed on error")
	}
}

func TestListenAvoidReservedEphemeralDoesNotRetryExplicitPort(t *testing.T) {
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
