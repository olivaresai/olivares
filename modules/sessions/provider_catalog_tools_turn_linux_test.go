// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/store"
)

// silentTool starts tools that print nothing, so that a read of one goes on until it is cut off.
type silentTool struct {
	started chan *fakeProc
	stuck   bool // whether the process outlives its stop
}

func (r *silentTool) Launch(context.Context, LaunchSpec) (Process, error) {
	p := &fakeProc{out: make(chan OutputFrame, 1), stopped: make(chan struct{})}
	if r.stuck {
		p.stopLeavesLive, p.stopErr = true, ErrChildNotReaped
	}
	r.started <- p
	return p, nil
}

// readingHAServer is a server that leads and is reading from driver's tool: Claude Code's sign-in,
// which comes before its model list, or the list itself. answered gets what the read answers.
func readingHAServer(ctx context.Context, t *testing.T, driver string, stuck bool) (s *haServer, proc *fakeProc, answered chan error) {
	t.Helper()
	before := firstHAServer(t)
	s = before.nextHAServer("server-b")
	tool := &silentTool{started: make(chan *fakeProc, 1), stuck: stuck}
	s.m.rt.Runner = tool
	before.firstTurnEnds()
	s.election.lead(2)
	s.start()
	home := ProviderHomeSnapshot{Driver: driver, UserHome: t.TempDir(), ConfigHome: t.TempDir()}
	answered = make(chan error, 1)
	go func() {
		_, err := s.m.readToolModelCatalog(ctx, home)
		answered <- err
	}()
	select {
	case proc = <-tool.started:
	case err := <-answered:
		t.Fatalf("the read answered before it asked the tool: %v", err)
	case <-time.After(testHangBound):
		t.Fatal("the read never asked the tool")
	}
	return s, proc, answered
}

// A read of a tool that the end of its server's turn cuts off says so, and not that the tool or its
// sign-in failed. The data directory is given back once the tool's process has ended, which can be
// after the answer.
func TestAToolsReadEndsWithItsServersTurn(t *testing.T) {
	for _, driver := range []string{providerDriverClaude, providerDriverGrok} {
		for _, stuck := range []bool{false, true} {
			name := driver + ", ends when it is stopped"
			if stuck {
				name = driver + ", outlives its stop"
			}
			t.Run(name, func(t *testing.T) {
				s, proc, answered := readingHAServer(t.Context(), t, driver, stuck)
				s.election.tell(store.LeadershipLost)
				s.election.tell(store.LeadershipElsewhere)
				var refused *runErr
				select {
				case err := <-answered:
					if !errors.Is(err, store.ErrNotLeader) || !errors.As(err, &refused) || refused.msg != errToolReadNotLeader.Error() {
						t.Fatalf("the read answered %v, want that this server does not lead", err)
					}
				case <-time.After(testHangBound):
					t.Fatal("the read went on after its server's turn")
				}
				if stuck {
					time.Sleep(200 * time.Millisecond)
					if !s.directoryHeld() {
						t.Fatal("the data directory was given back while the tool of a read still ran")
					}
					proc.finish(0)
				}
				waitFor(t, "the data directory to be given back", func() bool { return !s.directoryHeld() })

				// On a server that stands by nothing is asked.
				_, err := s.m.readToolModelCatalog(context.Background(), ProviderHomeSnapshot{Driver: driver, UserHome: t.TempDir(), ConfigHome: t.TempDir()})
				if !errors.Is(err, store.ErrNotLeader) || !errors.As(err, &refused) {
					t.Fatalf("a read on a server that stands by: %v, want that it does not lead", err)
				}
			})
		}
	}
}

// A server that stops keeps the data directory while the tool of a read still runs, as it does while
// a session's process does: its lock ends with its own process then.
func TestAServerThatStopsKeepsTheDataDirectoryDuringAToolsRead(t *testing.T) {
	s, proc, answered := readingHAServer(t.Context(), t, providerDriverGrok, true)
	if err := s.m.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !s.directoryHeld() {
		t.Fatal("the data directory was given back while the tool of a read still ran")
	}
	proc.finish(0)
	select {
	case <-answered:
	case <-time.After(testHangBound):
		t.Fatal("the read never answered")
	}
}

// Who asks and goes away is not told that the server no longer leads.
func TestAToolsReadEndsWithWhoAskedForIt(t *testing.T) {
	ctx, leave := context.WithCancel(t.Context())
	defer leave()
	_, _, answered := readingHAServer(ctx, t, providerDriverClaude, false)
	leave()
	select {
	case err := <-answered:
		if !errors.Is(err, context.Canceled) || errors.Is(err, store.ErrNotLeader) {
			t.Fatalf("the read answered %v, want that its caller went away", err)
		}
	case <-time.After(testHangBound):
		t.Fatal("the read went on after its caller")
	}
}

// ProfileModelCatalog propagates non-leader and leader-takeover refusals as 503 errors rather
// than returning a 200 failed catalog payload without Retry-After.
func TestProfileModelCatalogPropagatesStandbyAndTakeoverRefusals(t *testing.T) {
	before := firstHAServer(t, WithProviderDriver(NewGrokDriver()), WithDriverProgram(providerDriverGrok, "/bin/true"))
	before.m.UseExecutionEnvironmentRef(testEnvRef)
	prof := mustCreateProfile(t, before.m, before.tenant, CreateProfileInput{
		Driver:     providerDriverGrok,
		UserHome:   t.TempDir(),
		ConfigHome: t.TempDir(),
		AuthSource: AuthSourceAccountHome,
	})

	s := before.nextHAServer("server-b")
	s.start()

	// Standby node refuses with 503 store.ErrNotLeader.
	_, err := s.m.ProfileModelCatalog(t.Context(), s.tenant, prof.Ref, true)
	var refused *runErr
	if !errors.Is(err, store.ErrNotLeader) || !errors.As(err, &refused) || refused.HTTPStatusCode() != 503 {
		t.Fatalf("standby ProfileModelCatalog err = %v, want 503 ErrNotLeader", err)
	}

	// Promoted leader still waiting for before's data-directory lock refuses with 503 takingOverErr and Retry-After.
	s.election.lead(2)
	waitFor(t, "the new leader to say that it waits", func() bool { _, why := s.m.WaitsForDataDirectory(); return why != nil })
	short, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	_, err = s.m.ProfileModelCatalog(short, s.tenant, prof.Ref, true)
	var taking *takingOverErr
	if seconds, ok := RetryAfter(err); !ok || seconds == 0 || !errors.As(err, &taking) || taking.HTTPStatusCode() != 503 || !strings.Contains(taking.Error(), `"server-a"`) {
		t.Fatalf("takeover ProfileModelCatalog err = %v, want 503 takingOverErr naming server-a with Retry-After", err)
	}
}
