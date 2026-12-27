// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package egress

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"sync"
)

// A SERVICE OF THE ENGINE FOR ONE SESSION ALONE.
//
// A Listener has an address on the loopback of one session's own network, and nothing behind that
// address on this server: no port and no unix socket. What connects to it inside the session goes
// the way of every other connection of the session, through the session's own proxy, and the proxy
// hands it to the Listener in this process's memory. Another session, a terminal and any process of
// this server have nowhere to connect to, so what listens needs no check of which process is asking.
//
// It carries any protocol over TCP, where a Control (Policy.Controls) carries one HTTP endpoint of
// the engine: a database client and ssh speak their own.

const (
	// listenerHost is a loopback address that nothing else in a session's network has: the
	// engine's own endpoints and a provider on this server keep theirs, 127.0.0.1, so a Listener
	// never takes a port one of them needs.
	listenerHost = "127.0.0.2"
	// firstListenerPort is inside the range Linux gives a network namespace for ports it picks
	// (32768 to 60999), which SELinux asks no port label for.
	firstListenerPort = 40100
)

// Listener is a net.Listener that only the session of its policy reaches (Policy.Listen).
type Listener struct {
	// Address is the host:port the session connects to. It is all the session's network helper
	// is told, which binds it there.
	Address string
	conns   chan net.Conn
	done    chan struct{}
	once    sync.Once
}

// Listen adds a service of the engine for this session alone and returns what the engine serves it
// on. It lives until it is closed, whether or not the session starts. A policy whose session has no
// network of its own has nowhere to put one.
func (p *Policy) Listen() (net.Listener, error) {
	if p == nil || p.Offline || p.OwnNetwork || p.PassThrough {
		return nil, errors.New("this session has no network of its own for a service of the engine to listen in")
	}
	l := &Listener{
		Address: net.JoinHostPort(listenerHost, strconv.Itoa(firstListenerPort+len(p.Listeners))),
		conns:   make(chan net.Conn), done: make(chan struct{}),
	}
	p.Listeners = append(p.Listeners, l)
	return l, nil
}

// Accept waits for the session's next connection.
func (l *Listener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

// Close stops the Listener. The connections it accepted are their server's to close.
func (l *Listener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

// Addr is the address the session connects to.
func (l *Listener) Addr() net.Addr {
	at, _ := netip.ParseAddrPort(l.Address)
	return net.TCPAddrFromAddrPort(at)
}

// dial is one connection of the session, once Accept takes its other end.
func (l *Listener) dial(ctx context.Context) (net.Conn, error) {
	session, engine := net.Pipe()
	err := net.ErrClosed
	select {
	case l.conns <- engine:
		return session, nil
	case <-l.done:
	case <-ctx.Done():
		err = ctx.Err()
	}
	_ = session.Close()
	_ = engine.Close()
	return nil, err
}

// withListeners hands the session's connections to the policy's Listeners. A session whose policy
// has none is refused their addresses, as it is refused the rest of this server's loopback.
func withListeners(listeners []*Listener) proxyOption {
	return func(p *proxy) {
		p.listeners = make(map[string]*Listener, len(listeners))
		for _, l := range listeners {
			p.listeners[l.Address] = l
		}
	}
}

// listenerDestinations are the Listeners as the session's network helper relays them: each a raw
// tunnel from its own address to the proxy.
func listenerDestinations(listeners []*Listener) ([]destination, error) {
	var out []destination
	for _, l := range listeners {
		at, err := netip.ParseAddrPort(l.Address)
		if err != nil || !at.Addr().IsLoopback() {
			return nil, errors.New("a service of the engine has no loopback address in this session's network")
		}
		out = append(out, destination{host: at.Addr().String(), port: strconv.Itoa(int(at.Port())), scheme: schemeTunnel})
	}
	return out, nil
}
