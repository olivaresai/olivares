// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

// Package boundedhttptest answers the outbound calls of a test that runs on synctest's clock,
// so a test of minutes takes none.
package boundedhttptest

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/netbind"
)

// Serve answers every outbound connection of the process with h until the test ends. It is
// called inside the synctest bubble, with http:// addresses.
func Serve(t *testing.T, h http.HandlerFunc) {
	t.Helper()
	lis := &pipes{conns: make(chan net.Conn), done: make(chan struct{})}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: time.Minute}
	go func() { _ = srv.Serve(lis) }()
	old := http.DefaultTransport
	netbind.RegisterOutboundDialerWrapper(func(netbind.DialContextFunc) netbind.DialContextFunc { return lis.dial })
	http.DefaultTransport = netbind.WrapOutboundTransport(&http.Transport{})
	t.Cleanup(func() {
		netbind.RegisterOutboundDialerWrapper(nil)
		http.DefaultTransport = old
		_ = srv.Close()
		time.Sleep(time.Second) // the clients' connections see the close before the bubble ends
	})
}

// Slowly answers after first, then sends n parts of a body with gap before each one after the
// first.
func Slowly(first time.Duration, n int, gap time.Duration, part string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		for i := range n {
			wait := gap
			if i == 0 {
				wait = first
			}
			select {
			case <-r.Context().Done():
				return
			case <-time.After(wait):
			}
			_, _ = io.WriteString(w, part)
			_ = http.NewResponseController(w).Flush()
		}
	}
}

// JSON is a JSON object that takes n parts to send.
func JSON(first time.Duration, n int, gap time.Duration) http.HandlerFunc {
	slowly := Slowly(first, n, gap, " ")
	return func(w http.ResponseWriter, r *http.Request) {
		slowly(w, r)
		if r.Context().Err() == nil {
			_, _ = io.Copy(w, strings.NewReader(`{"ok":true}`))
		}
	}
}

type pipes struct {
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
}

func (p *pipes) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	client, server := net.Pipe()
	select {
	case p.conns <- server:
		return client, nil
	case <-p.done:
		return nil, net.ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (p *pipes) Accept() (net.Conn, error) {
	select {
	case c := <-p.conns:
		return c, nil
	case <-p.done:
		return nil, net.ErrClosed
	}
}

func (p *pipes) Close() error   { p.once.Do(func() { close(p.done) }); return nil }
func (p *pipes) Addr() net.Addr { return &net.TCPAddr{} }
