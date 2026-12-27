// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// STARTS THAT NEED NOT WAIT DO NOT WAIT.
//
// A Claude Code start holds neither its tool home nor a place of the host's width while its tool
// initializes. It used to hold both for five seconds: twenty sessions of one person took 105 to
// 118 seconds. The tool here never says that it has initialized (homeToolRunner.hang): a start
// that waits for another one's tool is seen as a start that did not launch. What a start does
// wait for is a place to launch, which the launch gives back when it returns.

// claudeProfileIn makes a Claude Code profile with a tool home of its own.
func claudeProfileIn(t *testing.T, m *Module, tenant model.TenantID, name string) string {
	t.Helper()
	if m.rt.environmentRef == "" {
		m.UseExecutionEnvironmentRef(testEnvRef)
	}
	return mustCreateProfile(t, m, tenant, CreateProfileInput{
		Driver: "claude", ConfigHome: t.TempDir(), UserHome: t.TempDir(), DisplayName: name,
	}).Ref
}

func TestTwentyClaudeCodeSessionsOfOnePersonStartTogether(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		const n = 20
		tool := newHomeToolRunner(0)
		tool.hangNext = n
		// One launch at a time on the whole server: a launch that returned holds nobody.
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(tool), WithCredentialSource(staticCred()), WithStartsAtOnce(1))
		profile := claudeProfileIn(t, m, tenant, "One home")
		began := time.Now()
		done := make(chan []string, 1)
		go func() { done <- startMany(t, m, tenant, profile, n) }()
		var refs []string
		select {
		case refs = <-done:
		case <-time.After(15 * time.Second):
			t.Fatalf("after 15 s %d of %d sessions have launched their tool: they start one at a time", tool.launched(), n)
		}
		t.Logf("%d sessions running after %s", n, time.Since(began).Round(time.Millisecond))
		for _, ref := range refs {
			d, err := m.getRun(context.Background(), tenant, ref)
			if err != nil {
				t.Fatal(err)
			}
			if d.State != stateRunning || d.StartQueue != nil {
				t.Errorf("session %s is %s (queue %+v), want running", ref, d.State, d.StartQueue)
			}
		}
	})
}

// A Claude Code start does not wait for the tools that hold the server's places either, its
// own person's or another's.
func TestAClaudeCodeStartDoesNotWaitForOtherTools(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		tool := newHomeToolRunner(20 * time.Millisecond)
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(tool), WithCredentialSource(staticCred()), WithProviderDriver(standInDriver{}), WithStartsAtOnce(1))
		other, _ := standInProfile(t, m, tenant, "Held home")
		holdTheOnlySlot(t, m, tool, tenant, other, "user:u1")
		var wg sync.WaitGroup
		for _, actor := range []string{"user:u1", "user:u2"} {
			profile := claudeProfileIn(t, m, tenant, "Claude Code of "+actor)
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := startAs(m, tenant, profile, actor); err != nil {
					t.Errorf("the Claude Code start of %s: %v", actor, err)
				}
			}()
		}
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("a Claude Code start waits for another tool that never answers")
		}
	})
}

// heldLaunchRunner is the silent tool on a host where a launch takes a while (the confinement and
// the network boundary of a session are set up in it): each launch is in flight until finish
// closes, and it counts them.
type heldLaunchRunner struct {
	*homeToolRunner
	finish chan struct{}

	mu        sync.Mutex
	now, most int
}

func (r *heldLaunchRunner) Launch(ctx context.Context, spec LaunchSpec) (Process, error) {
	r.mu.Lock()
	r.now++
	r.most = max(r.most, r.now)
	r.mu.Unlock()
	select {
	case <-r.finish:
	case <-ctx.Done():
	}
	r.mu.Lock()
	r.now--
	r.mu.Unlock()
	return r.homeToolRunner.Launch(ctx, spec)
}

func (r *heldLaunchRunner) inFlight() (now, most int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.now, r.most
}

// No more tools are launched at once than the host has places for, whoever asks: a launch is
// processor work with a deadline, and twenty at once on two processors made thirteen miss it.
// Everyone's first session counts too: many people who start one each are the same load.
func TestNoMoreToolsAreLaunchedAtOnceThanTheHostHasPlacesFor(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		const people, each, width = 4, 3, 3
		tool := &heldLaunchRunner{homeToolRunner: newHomeToolRunner(0), finish: make(chan struct{})}
		finish := sync.OnceFunc(func() { close(tool.finish) })
		defer finish()
		tool.hangNext = people * each
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(tool), WithCredentialSource(staticCred()), WithStartsAtOnce(width))
		var wg sync.WaitGroup
		for i := range people {
			actor := "user:u" + strconv.Itoa(i)
			profile := claudeProfileIn(t, m, tenant, "Claude Code of "+actor)
			for range each {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if err := startAs(m, tenant, profile, actor); err != nil {
						t.Errorf("a start of %s: %v", actor, err)
					}
				}()
			}
		}
		for deadline := time.Now().Add(time.Minute); ; time.Sleep(20 * time.Millisecond) {
			now, _ := tool.inFlight()
			waiting := len(queuedOf(m, tenant))
			if now+waiting == people*each {
				break // every start is being launched or waits for its place
			}
			if time.Now().After(deadline) {
				t.Fatalf("after a minute %d starts are being launched and %d wait, want %d in all", now, waiting, people*each)
			}
		}
		if now, _ := tool.inFlight(); now != width {
			t.Errorf("%d tools are being launched at once on a host with %d places", now, width)
		}
		finish()
		wg.Wait()
		if _, most := tool.inFlight(); most > width {
			t.Errorf("%d tools were launched at once on a host with %d places", most, width)
		}
	})
}

// A start without a gate waits for its place to launch, is told so, goes as soon as the launch
// before it returns (its session still runs), and ends as the engine's stop when it is waiting then.
func TestAStartWithoutAGateWaitsOnlyForThePlaceToLaunch(t *testing.T) {
	t.Parallel()
	const person = "t\x00u1"
	a := newStartAdmission(1)
	first, err := a.waitAs(t.Context(), "t|r1", person, "", 0, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer first.release()
	type turn struct {
		ticket *startTicket
		err    error
	}
	enqueue := func(run, who string) chan turn {
		got := make(chan turn, 1)
		go func() {
			ticket, err := a.waitAs(context.Background(), run, who, "", 0, nil, nil)
			got <- turn{ticket, err}
		}()
		waitFor(t, run+" queued", func() bool { return a.position(run) != nil })
		return got
	}
	second := enqueue("t|r2", "t\x00u2")
	if p := a.position("t|r2"); p.Position != 1 || p.WaitingFor != "server" {
		t.Fatalf("the waiting start reads %+v, want place 1 waiting for the server", p)
	}
	first.launched()
	first.launched() // given back once
	got := <-second
	if got.err != nil {
		t.Fatalf("the start after a launch that returned: %v", got.err)
	}
	defer got.ticket.release()
	third := enqueue("t|r3", person)
	a.shutdown()
	if got := <-third; !errors.Is(got.err, errEngineStopping) {
		t.Fatalf("a start that waited to launch when the engine stopped answers %v", got.err)
	}
}

// A start that ends before its tool ran still says why and leaves no session running, with no
// timer between the two: the tool exits at once.
func TestAClaudeCodeStartWhoseToolExitsAtOnceDoesNotStayRunning(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		fr := &fakeRunner{}
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(fr), WithCredentialSource(staticCred()))
		profile := claudeProfileIn(t, m, tenant, "Broken tool")
		dto, err := m.createRun(context.Background(), tenant, CreateRunParams{
			Transport: TransportStreamJSON, Isolation: IsolationNative, ProviderProfileRef: profile, Actor: "user:u1", ActorKind: "user",
		})
		if err != nil {
			t.Fatal(err)
		}
		fr.lastProc().finish(1)
		waitFor(t, "the run ends", func() bool {
			d, _ := m.getRun(context.Background(), tenant, dto.RunRef)
			return d.State == stateFailed && d.Reason != ""
		})
	})
}

// After a restart the engine resumes the sessions it stopped. A session the same person starts
// meanwhile goes ahead of the resumes that still wait, in the same tool home; the resumes keep
// their order, and the places shown follow the turns.
func TestAPersonsNewStartGoesAheadOfTheEnginesOwnResumes(t *testing.T) {
	t.Parallel()
	const home, person = "opencode\x00/home/one", "t\x00u1"
	a := newStartAdmission(4)
	running, err := a.waitAs(t.Context(), "t|running", person, home, 0, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	order := make(chan string, 4)
	enqueue := func(ctx context.Context, run string) {
		go func() {
			ticket, err := a.waitAs(ctx, run, person, home, 0, nil, nil)
			if err != nil {
				t.Errorf("%s: %v", run, err)
				return
			}
			order <- run
			ticket.release()
		}()
		waitFor(t, run+" queued", func() bool { return a.position(run) != nil })
	}
	engine := withEngineResume(t.Context(), auth.Principal{})
	enqueue(engine, "t|resume-1")
	enqueue(engine, "t|resume-2")
	enqueue(t.Context(), "t|new-1")
	enqueue(t.Context(), "t|new-2")
	for run, want := range map[string]int{"t|new-1": 1, "t|new-2": 2, "t|resume-1": 3, "t|resume-2": 4} {
		if p := a.position(run); p == nil || p.Position != want || p.WaitingFor != "tool_home" {
			t.Errorf("%s reads %+v, want place %d waiting for its tool home", run, p, want)
		}
	}
	running.release()
	var got []string
	for range 4 {
		select {
		case run := <-order:
			got = append(got, run)
		case <-time.After(5 * time.Second):
			t.Fatalf("only %v had their turn", got)
		}
	}
	if want := []string{"t|new-1", "t|new-2", "t|resume-1", "t|resume-2"}; !slices.Equal(got, want) {
		t.Fatalf("the turns were %v, want %v", got, want)
	}
}
