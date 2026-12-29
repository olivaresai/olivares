// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/store"
)

// databaseRoute is the network between the server and its PostgreSQL. cut ends every connection and
// refuses the new ones, as a restart of the database or a lost network does, until restore.
type databaseRoute struct {
	database string
	mu       sync.Mutex
	away     bool
	open     map[net.Conn]struct{}
}

// newDatabaseRoute gives the DSN that reaches the database of dsn through the route.
func newDatabaseRoute(t *testing.T, dsn string) (*databaseRoute, string) {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal("the DSN of the test database is not a URL") // its text holds the password
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r := &databaseRoute{database: u.Host, open: map[net.Conn]struct{}{}}
	var connections sync.WaitGroup
	t.Cleanup(func() { _ = ln.Close(); r.cut(); connections.Wait() })
	connections.Go(func() {
		for {
			client, err := ln.Accept()
			if err != nil {
				return
			}
			connections.Go(func() { r.serve(client) })
		}
	})
	u.Host = ln.Addr().String()
	return r, u.String()
}

func (r *databaseRoute) serve(client net.Conn) {
	defer r.end(client)
	if !r.begin(client) {
		return
	}
	database, err := net.Dial("tcp", r.database)
	if err != nil {
		return
	}
	defer r.end(database)
	if !r.begin(database) {
		return
	}
	go func() { _, _ = io.Copy(database, client); r.end(database) }()
	_, _ = io.Copy(client, database)
}

func (r *databaseRoute) begin(c net.Conn) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.away {
		r.open[c] = struct{}{}
	}
	return !r.away
}

func (r *databaseRoute) end(c net.Conn) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.open, c)
	_ = c.Close()
}

func (r *databaseRoute) cut() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.away = true
	for c := range r.open {
		_ = c.Close()
	}
}

func (r *databaseRoute) restore() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.away = false
}

// PostgreSQL goes away for a moment and comes back. The server had to end the session, because it could not
// read whether an emergency stop covered it, and it continues it by itself, with its conversation. A stop
// pressed while the database is away answers an error and does not count. One pressed after that holds, also
// from a page that closes before the answer.
func TestASessionGoesOnAfterPostgreSQLWasAwayForAMoment(t *testing.T) {
	if !enginetest.PostgresAvailable(t) {
		t.Skipf("%s unset: an outage of PostgreSQL is NOT exercised", enginetest.EnvSuperuserDSN)
	}
	route, dsn := newDatabaseRoute(t, enginetest.IsolatedPostgres(t).App)
	s := newOutageServerOn(t, store.Config{Engine: store.EnginePostgres, DSN: dsn, Debug: true})
	s.stop.data.Store(&s.m.Data) // the emergency stop is read in that database
	conversation := s.conversation(s.run)
	goesAway := func() (ended *liveRun) {
		t.Helper()
		ended = s.handle()
		route.cut()
		closed(t, "the server to end the session while PostgreSQL is away", ended.finalizedCh)
		return ended
	}

	for outage := range 2 {
		ended := goesAway()
		answer, _ := s.stopFromAPage()
		if code := answered(t, answer); code == http.StatusOK {
			t.Fatal("a stop pressed while PostgreSQL is away answers that it is done")
		}
		route.restore()
		waitFor(t, "the session to go on by itself", func() bool {
			lr, live := s.m.rt.getLive(s.tenant, s.run) // the row says running until its end is written
			return live && lr != ended && s.runsHere(s.run)
		})
		if got := s.conversation(s.run); got != conversation {
			t.Errorf("it went on with the conversation %q, want its own, %q", got, conversation)
		}
		if n, want := launchCount(s.runner.fakeRunner), outage+2; n != want {
			t.Fatalf("%d launches after %d outage(s), want %d", n, outage+1, want)
		}
	}

	goesAway()
	s.stop.unread.Store(true) // the person is faster than the server's next read of the emergency stop
	route.restore()
	waitFor(t, "the row to say that the server ended the session", func() bool {
		rec, err := s.m.loadRun(context.Background(), s.tenant, s.run)
		return err == nil && rec.String(colReason) == stopUnreadReason
	})
	key := liveKey(s.tenant, s.run)
	release := s.m.rt.lockRun(key)
	answer, leave := s.stopFromAPage()
	waitOpRefs(t, s.m.rt, key, 2)
	leave()
	time.Sleep(100 * time.Millisecond) // a stop that ends with its page has ended
	release()
	answered(t, answer) // nobody reads it
	s.staysStopped(t)
}
