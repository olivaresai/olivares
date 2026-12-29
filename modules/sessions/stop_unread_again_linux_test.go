// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A database that has just come back may fail once more while the server continues the sessions. The server
// asks again at its next emergency check, and the session goes on then, once.
func TestTheServerContinuesASessionWhenTheDatabaseFailsOnceMoreMeanwhile(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		for _, tc := range []struct {
			name string
			fail func(s *outageServer, failed *atomic.Bool)
		}{
			{"while it lists the sessions", func(s *outageServer, failed *atomic.Bool) {
				var answers atomic.Bool
				reading := func(context.Context) error {
					s.m.rt.mu.Lock()
					_, continues := s.m.rt.approvalWorkers[engineResumeWorkerKey]
					s.m.rt.mu.Unlock()
					switch {
					case answers.Load():
					case continues:
						failed.Store(true)
						return store.ErrStoreUnavailable
					case failed.Load():
						answers.Store(true)
					}
					return nil
				}
				s.writes.reading.Store(&reading)
			}},
			{"while it restores the launcher", func(s *outageServer, failed *atomic.Bool) {
				restore := s.m.rt.QueuedLaunchAuthorization
				s.m.rt.QueuedLaunchAuthorization = func(ctx context.Context, tenant model.TenantID, c auth.QueuedCredential, run string, ws model.ID) (auth.Principal, error) {
					if failed.CompareAndSwap(false, true) {
						return auth.Principal{}, store.ErrStoreUnavailable
					}
					return restore(ctx, tenant, c, run, ws)
				}
			}},
			{"while it writes that the session starts", func(s *outageServer, failed *atomic.Bool) {
				var restored atomic.Bool
				restore := s.m.rt.QueuedLaunchAuthorization
				s.m.rt.QueuedLaunchAuthorization = func(ctx context.Context, tenant model.TenantID, c auth.QueuedCredential, run string, ws model.ID) (auth.Principal, error) {
					restored.Store(true)
					return restore(ctx, tenant, c, run, ws)
				}
				before := func(context.Context) error {
					if restored.CompareAndSwap(true, false) && failed.CompareAndSwap(false, true) {
						return store.ErrStoreUnavailable
					}
					return nil
				}
				s.writes.before.Store(&before)
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				s := newOutageServer(t)
				s.stop.unread.Store(true)
				waitFor(t, "the session to stop", func() bool { return s.row(s.run).String(colState) == stateStopped })
				awaitRunFollowUps(s.m)
				var failed atomic.Bool
				tc.fail(s, &failed)
				s.stop.unread.Store(false)

				waitFor(t, "the database to fail once more", failed.Load)
				for end := time.Now().Add(5 * time.Second); !s.runsHere(s.run); time.Sleep(20 * time.Millisecond) {
					if time.Now().After(end) {
						t.Fatalf("the session is %q, %q five seconds (250 emergency checks) after the database answers again", s.row(s.run).String(colState), s.reason())
					}
				}
				time.Sleep(100 * time.Millisecond)
				if n := launchCount(s.runner.fakeRunner); n != 2 {
					t.Errorf("%d launches, want the person's and one that continues it", n)
				}
			})
		}
	})
}

// What the server cannot continue for another reason is not asked again at every check.
func TestTheServerAsksOnceForASessionItMayNotContinue(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"its launcher may not start it", auth.ErrUnauthenticated},
		{"its launcher is never read", errors.New("no answer")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newOutageServer(t)
			s.stop.unread.Store(true)
			waitFor(t, "the session to stop", func() bool { return s.row(s.run).String(colState) == stateStopped })
			awaitRunFollowUps(s.m)
			var asked atomic.Int64
			s.m.rt.QueuedLaunchAuthorization = func(context.Context, model.TenantID, auth.QueuedCredential, string, model.ID) (auth.Principal, error) {
				asked.Add(1)
				return auth.Principal{}, tc.err
			}
			s.stop.unread.Store(false)
			waitFor(t, "the server to forget the session", func() bool {
				s.m.rt.mu.Lock()
				defer s.m.rt.mu.Unlock()
				return len(s.m.rt.unreadStops) == 0
			})
			want := int64(1)
			if !errors.Is(tc.err, auth.ErrUnauthenticated) {
				want = unreadStopTries
			}
			time.Sleep(200 * time.Millisecond)
			if n := asked.Load(); n != want {
				t.Errorf("asked %d times, want %d", n, want)
			}
		})
	}
}

// While the server asks again for the session it waits for, it does not ask again for another one that the
// engine stopped and that did not start: that one was asked for at the start.
func TestTheServerAsksAgainOnlyForTheSessionThatWaits(t *testing.T) {
	s := newOutageServer(t)
	other := s.session()
	awaitRunFollowUps(s.m)
	if _, err := s.m.stopRun(t.Context(), s.tenant, other, "user:test", model.ActorUser); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the other session to stop", func() bool { return s.row(other).String(colState) == stateStopped })
	awaitRunFollowUps(s.m)
	setRunColumns(t, s.m, s.tenant, other, model.Record{colReason: engineStoppedReason})
	otherID := s.row(other).String(model.ColID)

	s.stop.unread.Store(true)
	waitFor(t, "the session to stop", func() bool { return s.row(s.run).String(colState) == stateStopped })
	awaitRunFollowUps(s.m)
	var asked, askedOther atomic.Int64
	s.m.rt.QueuedLaunchAuthorization = func(_ context.Context, _ model.TenantID, _ auth.QueuedCredential, run string, _ model.ID) (auth.Principal, error) {
		if run == otherID {
			askedOther.Add(1)
		} else {
			asked.Add(1)
		}
		return auth.Principal{}, errors.New("no answer")
	}
	s.stop.unread.Store(false)
	waitFor(t, "the server to ask as often as it does", func() bool { return asked.Load() == unreadStopTries })
	if n := askedOther.Load(); n != 0 {
		t.Errorf("asked %d times for a session that does not wait, want none", n)
	}
}
