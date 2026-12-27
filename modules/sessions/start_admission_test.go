// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// THE START QUEUE: one initialization per tool home, a host width, interleaving homes, a
// hung tool that does not hold its home forever, a stop that cancels a queued start, and the
// queued state a person reads (start_admission.go).

// secondTestProfile makes a profile of the stand-in tool with a home of its own.
func secondTestProfile(t *testing.T, m *Module, tenant model.TenantID, name string) string {
	t.Helper()
	ref, _ := standInProfile(t, m, tenant, name)
	return ref
}

func TestStartsAcrossTwoHomesInterleaveWithinTheHostWidth(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		tool := newHomeToolRunner(standInInitDelay)
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(tool), WithCredentialSource(staticCred()), WithProviderDriver(standInDriver{}), WithStartsAtOnce(2))
		one := secondTestProfile(t, m, tenant, "First home")
		two := secondTestProfile(t, m, tenant, "Second home")

		var wg sync.WaitGroup
		for _, profile := range []string{one, two} {
			wg.Add(1)
			go func() { defer wg.Done(); startMany(t, m, tenant, profile, 4) }()
		}
		wg.Wait()

		corrupted, most, perHome, homesAtOnce := tool.facts()
		if corrupted {
			t.Fatalf("two processes initialized in one home at once: %v", perHome)
		}
		if most > 2 {
			t.Fatalf("%d tools initialized at once on a host whose width is 2", most)
		}
		if homesAtOnce < 2 {
			t.Fatalf("the two homes never initialized at the same time (most %d): a busy home held the other", homesAtOnce)
		}
	})
}

func TestTheHostWidthHoldsAcrossManyHomes(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		tool := newHomeToolRunner(standInInitDelay)
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(tool), WithCredentialSource(staticCred()), WithProviderDriver(standInDriver{}), WithStartsAtOnce(2))
		profiles := []string{secondTestProfile(t, m, tenant, "First home")}
		for i := range 3 {
			profiles = append(profiles, secondTestProfile(t, m, tenant, "Home "+strconv.Itoa(i)))
		}
		var wg sync.WaitGroup
		for _, profile := range profiles {
			wg.Add(1)
			go func() { defer wg.Done(); startMany(t, m, tenant, profile, 2) }()
		}
		wg.Wait()
		if _, most, _, _ := tool.facts(); most > 2 || most < 2 {
			t.Fatalf("the most tools initializing at once was %d, want the width 2", most)
		}
	})
}

// A start that fails its handshake keeps its home until its process has ended: the tool goes
// on writing in the home while it is stopped, and the next start waits for that.
func TestAFailedFirstStartKeepsItsHomeUntilItsToolHasEnded(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		tool := newHomeToolRunner(20 * time.Millisecond)
		tool.refuseNext, tool.refuseLinger = 1, 700*time.Millisecond
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(tool), WithCredentialSource(staticCred()), WithProviderDriver(standInDriver{}))
		profile := secondTestProfile(t, m, tenant, "Failed first")

		var wg sync.WaitGroup
		errs := make([]error, 3)
		for i := range errs {
			wg.Add(1)
			go func() { defer wg.Done(); errs[i] = startAs(m, tenant, profile, "user:u1") }()
		}
		wg.Wait()
		refused := 0
		for _, err := range errs {
			if err != nil {
				refused++
			}
		}
		if refused != 1 {
			t.Errorf("%d of 3 starts were refused (%v), want only the one whose tool refused", refused, errs)
		}
		if corrupted, _, perHome, _ := tool.facts(); corrupted {
			t.Fatalf("the next start initialized the home while the failed start's tool still ran in it: %v", perHome)
		}
		states := map[string]int{}
		for _, d := range runsOf(t, m, tenant) {
			states[d.State]++
			if d.State == stateFailed && d.Reason == "" {
				t.Errorf("the failed start %s says no reason", d.RunRef)
			}
		}
		if states[stateFailed] != 1 || states[stateRunning]+states[stateIdle] != 2 {
			t.Fatalf("the runs are %v, want one failed and two running: no session runs without its tool", states)
		}
	})
}

// A first start whose tool hangs holds its home; once it is stopped, the next one goes, and
// never beside it.
func TestTheStartAfterAHungOneGoesOnceItIsStopped(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		tool := newHomeToolRunner(20 * time.Millisecond)
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(tool), WithCredentialSource(staticCred()), WithProviderDriver(standInDriver{}))
		profile := secondTestProfile(t, m, tenant, "Hung first")
		holdTheOnlySlot(t, m, tool, tenant, profile, "user:u1")
		hung := m.liveRefs(tenant)
		next := make(chan error, 1)
		go func() { next <- startAs(m, tenant, profile, "user:u1") }()
		waitFor(t, "the next start waits for the home", func() bool { return len(queuedOf(m, tenant)) == 1 })
		for _, ref := range hung {
			if _, err := m.stopRun(context.Background(), tenant, ref, "user:u1", "user"); err != nil {
				t.Fatal(err)
			}
		}
		select {
		case err := <-next:
			if err != nil {
				t.Fatalf("the start after a hung one was refused: %v", err)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("the hung start was stopped and the next one still waits")
		}
		if corrupted, _, perHome, _ := tool.facts(); corrupted {
			t.Fatalf("the next start ran beside the hung one: %v", perHome)
		}
	})
}

// runsOf is every run of tenant.
func runsOf(t *testing.T, m *Module, tenant model.TenantID) []runDTO {
	t.Helper()
	rows, err := m.runsWhere(context.Background(), tenant)
	if err != nil {
		t.Fatal(err)
	}
	var out []runDTO
	for _, rec := range rows {
		out = append(out, m.toRunDTO(rec))
	}
	return out
}

func TestTheHoldCeilingReleasesAnAdmissionItsHolderNeverGaveBack(t *testing.T) {
	t.Parallel()
	a := newStartAdmission(1)
	a.holdCeiling = 100 * time.Millisecond
	hung := make(chan struct{})
	if _, err := a.wait(t.Context(), "r1", "home", 0, nil, func() { close(hung) }); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	ticket, err := a.wait(t.Context(), "r2", "home", 0, nil, nil)
	if err != nil {
		t.Fatalf("the second start in the home never got its turn: %v", err)
	}
	defer ticket.release()
	select {
	case <-hung:
	default:
		t.Fatal("the admission released by its ceiling said nothing")
	}
	if waited := time.Since(began); waited > 3*time.Second {
		t.Fatalf("waited %s for a ceiling of 100ms", waited)
	}
}

func TestTheQueueIsFirstComeFirstServedPerHomeAndLetsOtherHomesPass(t *testing.T) {
	t.Parallel()
	a := newStartAdmission(2)
	held, err := a.wait(t.Context(), "a1", "A", 0, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	order := make(chan string, 3)
	var wg sync.WaitGroup
	enqueue := func(run, key string) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ticket, err := a.wait(t.Context(), run, key, 0, nil, nil)
			if err != nil {
				t.Error(err)
				return
			}
			order <- run
			if key == "B" {
				ticket.release()
				return
			}
			time.Sleep(20 * time.Millisecond)
			ticket.release()
		}()
	}
	enqueue("a2", "A")
	waitFor(t, "a2 queued", func() bool { return a.position("a2") != nil })
	enqueue("a3", "A")
	waitFor(t, "a3 queued", func() bool { return a.position("a3") != nil })
	if p := a.position("a3"); p.Position != 2 || p.WaitingFor != "tool_home" {
		t.Fatalf("a3 position = %+v, want 2 waiting for its tool home", p)
	}
	enqueue("b1", "B") // another home passes the two that wait for A
	if got := <-order; got != "b1" {
		t.Fatalf("first admitted = %s, want b1 (another home)", got)
	}
	held.release()
	if got := <-order; got != "a2" {
		t.Fatalf("then %s, want a2 (first come in home A)", got)
	}
	if got := <-order; got != "a3" {
		t.Fatalf("then %s, want a3", got)
	}
	wg.Wait()
}

func TestAStopCancelsAQueuedStartAndTheRunEndsStopped(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		tool := newHomeToolRunner(20 * time.Millisecond)
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(tool), WithCredentialSource(staticCred()), WithProviderDriver(standInDriver{}), WithStartsAtOnce(1))
		one := secondTestProfile(t, m, tenant, "First home")
		two := secondTestProfile(t, m, tenant, "Queued home")
		ctx := context.Background()

		// The only slot is held by a tool that never answers.
		holdTheOnlySlot(t, m, tool, tenant, one, "user:u1")
		queued := make(chan error, 1)
		go func() {
			_, err := m.createRun(ctx, tenant, CreateRunParams{
				Transport: TransportStreamJSON, Isolation: IsolationNative, ProviderProfileRef: two, Actor: "user:u1", ActorKind: "user",
			})
			queued <- err
		}()
		var ref string
		waitFor(t, "the second start queued", func() bool {
			m.rt.starts.mu.Lock()
			defer m.rt.starts.mu.Unlock()
			for key := range m.rt.starts.byRun {
				ref = key[strings.IndexByte(key, '|')+1:]
			}
			return ref != ""
		})

		d, err := m.getRun(ctx, tenant, ref)
		if err != nil {
			t.Fatal(err)
		}
		if d.StartQueue == nil || d.StartQueue.Position != 1 || d.StartQueue.WaitingFor != "server" || d.State != statePending {
			t.Fatalf("a queued start reads %s with start_queue %+v, want pending, position 1, waiting for the server", d.State, d.StartQueue)
		}

		stopped, err := m.stopRun(ctx, tenant, ref, "user:u1", "user")
		if err != nil {
			t.Fatalf("the stop of a queued start was refused: %v", err)
		}
		if stopped.State != stateStopped || stopped.StartQueue != nil {
			t.Fatalf("after its stop the queued start is %s (queue %+v), want stopped", stopped.State, stopped.StartQueue)
		}
		err = <-queued
		var re *runErr
		if !errors.As(err, &re) || re.status != http.StatusConflict || !strings.Contains(re.msg, "stopped while its start waited") {
			t.Fatalf("the canceled start answered %v", err)
		}
		if n := tool.launched(); n != 1 {
			t.Fatalf("the canceled start spawned its tool (%d processes)", n)
		}
	})
}

// A resume waiting for its turn holds its run's lock; a stop cancels it first, and the run
// stays stopped without its tool starting.
func TestAStopCancelsAQueuedResume(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		tool := newHomeToolRunner(50 * time.Millisecond)
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(tool), WithCredentialSource(staticCred()), WithProviderDriver(standInDriver{}), WithStartsAtOnce(1))
		one := secondTestProfile(t, m, tenant, "First home")
		two := secondTestProfile(t, m, tenant, "Resumed home")
		ctx := context.Background()
		params := func(profile string) CreateRunParams {
			return CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, ProviderProfileRef: profile, Actor: "user:u1", ActorKind: "user"}
		}

		// A session to resume, stopped once its tool named its conversation.
		dto, err := m.createRun(ctx, tenant, params(two))
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, "session id captured", func() bool {
			d, _ := m.getRun(ctx, tenant, dto.RunRef)
			return d.ClaudeSessionID != ""
		})
		if _, err := m.stopRun(ctx, tenant, dto.RunRef, "user:u1", "user"); err != nil {
			t.Fatal(err)
		}
		before := tool.launched()

		// The only slot is held by a tool that never answers.
		holdTheOnlySlot(t, m, tool, tenant, one, "user:u1")
		queued := make(chan error, 1)
		go func() {
			_, err := m.resumeRun(ctx, tenant, dto.RunRef, "user:u1", "user", "")
			queued <- err
		}()
		waitFor(t, "the resume queued", func() bool { return m.rt.starts.position(liveKey(tenant, dto.RunRef)) != nil })

		stopped, err := m.stopRun(ctx, tenant, dto.RunRef, "user:u1", "user")
		if err != nil {
			t.Fatalf("the stop of a queued resume was refused: %v", err)
		}
		if stopped.State != stateStopped {
			t.Fatalf("after its stop the queued resume is %s, want stopped", stopped.State)
		}
		if err := <-queued; err == nil || !strings.Contains(err.Error(), "stopped while its resume waited") {
			t.Fatalf("the canceled resume answered %v", err)
		}
		if n := tool.launched(); n != before+1 {
			t.Fatalf("the canceled resume spawned its tool (%d processes, want %d)", n, before+1)
		}
	})
}

// Stopping and starting a Module must reopen start admission so launches and resumes
// after restart do not keep failing with engineStopErr.
func TestStartAdmissionReopensAfterStopStart(t *testing.T) {
	ctx := context.Background()
	a := newStartAdmission(1)
	a.shutdown()
	if _, err := a.wait(ctx, "r1", "home-1", 0, nil, nil); !errors.Is(err, errEngineStopping) {
		t.Fatalf("wait while stopped = %v, want errEngineStopping", err)
	}
	a.ended("r1")
	a.reopen()
	ticket, err := a.wait(ctx, "r2", "home-1", 0, nil, nil)
	if err != nil {
		t.Fatalf("wait after reopen = %v, want admission", err)
	}
	ticket.release()

	tool := newHomeToolRunner(10 * time.Millisecond)
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(tool), WithCredentialSource(staticCred()), WithProviderDriver(standInDriver{}), WithStartsAtOnce(1))
	profile := secondTestProfile(t, m, tenant, "First home")
	if err := m.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := m.Start(ctx); err != nil {
		t.Fatalf("Start after Stop: %v", err)
	}
	dto, err := m.createRun(ctx, tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative,
		ProviderProfileRef: profile, Actor: "user:u1", ActorKind: "user",
	})
	if err != nil {
		t.Fatalf("createRun after Stop/Start: %v", err)
	}
	waitFor(t, "run started after Stop/Start", func() bool {
		d, _ := m.getRun(ctx, tenant, dto.RunRef)
		return d.State == stateRunning && d.ClaudeSessionID != ""
	})
	if _, err := m.stopRun(ctx, tenant, dto.RunRef, "user:u1", "user"); err != nil {
		t.Fatalf("stopRun: %v", err)
	}
	resumed, err := m.resumeRun(ctx, tenant, dto.RunRef, "user:u1", "user", "")
	if err != nil {
		t.Fatalf("resumeRun after Stop/Start: %v", err)
	}
	// A resumed session of a tool with a handshake is idle until its first turn.
	if resumed.State != stateRunning && resumed.State != stateIdle {
		t.Fatalf("resumed state = %s, want running or idle", resumed.State)
	}
}
