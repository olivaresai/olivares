// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"context"
	"errors"
	"net"
	"reflect"
	"testing"
	"time"
)

func TestWithReservedAuthorizationAndNesting(t *testing.T) {
	ctx := context.Background()
	if ReservedAuthorizedFor(ctx, "10.0.0.1:443") {
		t.Fatal("background context authorized a reserved IP")
	}

	input := []net.IP{net.ParseIP("10.0.0.1"), net.ParseIP("fd00::1")}
	authCtx := WithReservedAuthorization(ctx, input)
	// Mutating caller slice must not affect context value.
	input[0] = net.ParseIP("192.168.1.1")

	cases := []struct {
		name string
		ctx  context.Context
		addr string
		want bool
	}{
		{name: "matching IPv4", ctx: authCtx, addr: "10.0.0.1:443", want: true},
		{name: "matching IPv6", ctx: authCtx, addr: "[fd00::1]:8443", want: true},
		{name: "non-matching IP", ctx: authCtx, addr: "10.0.0.2:443", want: false},
		{name: "mutated caller slice IP not authorized", ctx: authCtx, addr: "192.168.1.1:443", want: false},
		{name: "hostname rejected", ctx: authCtx, addr: "siem.internal:443", want: false},
		{name: "unparseable addr rejected", ctx: authCtx, addr: "10.0.0.1", want: false},
		{name: "empty nested override clears outer authorization", ctx: WithReservedAuthorization(authCtx, nil), addr: "10.0.0.1:443", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ReservedAuthorizedFor(tc.ctx, tc.addr); got != tc.want {
				t.Fatalf("ReservedAuthorizedFor(%q) = %v, want %v", tc.addr, got, tc.want)
			}
		})
	}
}

func TestWithPinAndPinOf(t *testing.T) {
	ctx := context.Background()
	if got := PinOf(ctx); got != nil {
		t.Fatalf("PinOf(background) = %v, want nil", got)
	}
	if same := WithPin(ctx, nil); PinOf(same) != nil {
		t.Fatal("WithPin(nil) must not attach a pin")
	}
	if same := WithPin(ctx, []net.IP{}); PinOf(same) != nil {
		t.Fatal("WithPin(empty) must not attach a pin")
	}

	ips := []net.IP{net.ParseIP("203.0.113.10")}
	pinnedCtx := WithPin(ctx, ips)
	ips[0] = net.ParseIP("203.0.113.99")

	got := PinOf(pinnedCtx)
	if len(got) != 1 || !got[0].Equal(net.ParseIP("203.0.113.10")) {
		t.Fatalf("PinOf = %v, want [203.0.113.10]", got)
	}
}

func TestDialPinned(t *testing.T) {
	t.Run("no pin delegates unchanged", func(t *testing.T) {
		d := &pinCoverageDialer{}
		conn, err := DialPinned(context.Background(), d, "tcp", "example.com:443")
		if err != nil || conn == nil {
			t.Fatalf("DialPinned = (%v, %v), want non-nil conn", conn, err)
		}
		if !reflect.DeepEqual(d.addrs, []string{"example.com:443"}) {
			t.Fatalf("dialed = %v, want [example.com:443]", d.addrs)
		}
	})

	t.Run("unparseable addr returns ErrOffPin", func(t *testing.T) {
		ctx := WithPin(context.Background(), []net.IP{net.ParseIP("203.0.113.1")})
		d := &pinCoverageDialer{}
		if _, err := DialPinned(ctx, d, "tcp", "not-host-port"); !errors.Is(err, ErrOffPin) {
			t.Fatalf("err = %v, want ErrOffPin", err)
		}
		if len(d.addrs) != 0 {
			t.Fatalf("dialer should not have been called: %v", d.addrs)
		}
	})

	t.Run("IP literal verified against pin", func(t *testing.T) {
		ctx := WithPin(context.Background(), []net.IP{net.ParseIP("203.0.113.1"), net.ParseIP("2001:db8::1")})
		d := &pinCoverageDialer{}
		if _, err := DialPinned(ctx, d, "tcp", "203.0.113.1:443"); err != nil {
			t.Fatalf("authorized IPv4 literal failed: %v", err)
		}
		if _, err := DialPinned(ctx, d, "tcp", "[2001:db8::1]:443"); err != nil {
			t.Fatalf("authorized IPv6 literal failed: %v", err)
		}
		if _, err := DialPinned(ctx, d, "tcp", "203.0.113.2:443"); !errors.Is(err, ErrOffPin) {
			t.Fatalf("unauthorized IP literal err = %v, want ErrOffPin", err)
		}
	})

	t.Run("hostname substitutes pinned IPs and falls back across failures", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		ctx = WithPin(ctx, []net.IP{
			net.ParseIP("203.0.113.1"),
			net.ParseIP("2001:db8::2"),
			net.ParseIP("203.0.113.3"),
		})
		d := &pinCoverageDialer{
			failFor: map[string]error{
				"203.0.113.1:443":   errors.New("refused-1"),
				"[2001:db8::2]:443": errors.New("refused-2"),
			},
		}
		conn, err := DialPinned(ctx, d, "tcp", "api.example.com:443")
		if err != nil || conn == nil {
			t.Fatalf("DialPinned fallback = (%v, %v), want success on third IP", conn, err)
		}
		wantAddrs := []string{"203.0.113.1:443", "[2001:db8::2]:443", "203.0.113.3:443"}
		if !reflect.DeepEqual(d.addrs, wantAddrs) {
			t.Fatalf("dialed = %v, want %v", d.addrs, wantAddrs)
		}
	})

	t.Run("all pinned IPs fail returns last dial error", func(t *testing.T) {
		ctx := WithPin(context.Background(), []net.IP{
			net.ParseIP("203.0.113.1"),
			net.ParseIP("203.0.113.2"),
		})
		errLast := errors.New("last-failure")
		d := &pinCoverageDialer{
			failFor: map[string]error{
				"203.0.113.1:443": errors.New("first-failure"),
				"203.0.113.2:443": errLast,
			},
		}
		if _, err := DialPinned(ctx, d, "tcp", "api.example.com:443"); !errors.Is(err, errLast) {
			t.Fatalf("err = %v, want %v", err, errLast)
		}
	})
}

func TestPartialDeadline(t *testing.T) {
	bg := context.Background()
	got, cancel := partialDeadline(bg, 3)
	cancel()
	if _, ok := got.Deadline(); ok {
		t.Fatal("partialDeadline invented a deadline for unbounded context")
	}

	parent, parentCancel := context.WithTimeout(context.Background(), time.Second)
	defer parentCancel()
	parentDeadline, _ := parent.Deadline()

	// remaining <= 1 returns parent unchanged.
	single, singleCancel := partialDeadline(parent, 1)
	singleCancel()
	if d, _ := single.Deadline(); !d.Equal(parentDeadline) {
		t.Fatalf("remaining=1 deadline = %v, want parent %v", d, parentDeadline)
	}

	// remaining > 1 gives a strictly earlier deadline than parent.
	split, splitCancel := partialDeadline(parent, 3)
	defer splitCancel()
	if d, ok := split.Deadline(); !ok || !d.Before(parentDeadline) {
		t.Fatalf("remaining=3 deadline = (%v, %v), want strictly before %v", d, ok, parentDeadline)
	}

	// Expired parent returns unchanged without panicking.
	expired, expCancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer expCancel()
	gotExp, cancelExp := partialDeadline(expired, 2)
	cancelExp()
	if gotExp != expired {
		t.Fatal("expired parent should be returned unchanged")
	}
}

type pinCoverageDialer struct {
	addrs   []string
	failFor map[string]error
}

func (d *pinCoverageDialer) DialContext(_ context.Context, _, address string) (net.Conn, error) {
	d.addrs = append(d.addrs, address)
	if err, ok := d.failFor[address]; ok {
		return nil, err
	}
	c1, c2 := net.Pipe()
	_ = c2.Close()
	return c1, nil
}
