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

func secondTestProfile(t *testing.T, m *Module, tenant model.TenantID, name string) string {
	t.Helper()
	return mustCreateProfile(t, m, tenant, CreateProfileInput{
		Driver: "claude", ConfigHome: t.TempDir(), UserHome: t.TempDir(), DisplayName: name,
	}).Ref
}

func TestStartsAcrossTwoHomesInterleaveWithinTheHostWidth(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		tool := newHomeToolRunner(standInInitDelay)
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(tool), WithCredentialSource(staticCred()), WithStartsAtOnce(2))
		one := ensureRuntimeTestProfileRef(t, m, tenant)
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
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(tool), WithCredentialSource(staticCred()), WithStartsAtOnce(2))
		profiles := []string{ensureRuntimeTestProfileRef(t, m, tenant)}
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

func TestAHungToolDoesNotHoldItsHomeForever(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		t.Parallel()
		tool := newHomeToolRunner(20 * time.Millisecond)
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(tool), WithCredentialSource(staticCred()))
		m.rt.starts.settle = 300 * time.Millisecond
		profile := ensureRuntimeTestProfileRef(t, m, tenant)
		ctx := context.Background()

		// The first start's tool never answers in this home.
		tool.mu.Lock()
		tool.hangNext = 1
		tool.mu.Unlock()
		if _, err := m.createRun(ctx, tenant, CreateRunParams{
			Transport: TransportStreamJSON, Isolation: IsolationNative, ProviderProfileRef: profile, Actor: "user:u1", ActorKind: "user",
		}); err != nil {
			t.Fatalf("first start: %v", err)
		}

		began := time.Now()
		if _, err := m.createRun(ctx, tenant, CreateRunParams{
			Transport: TransportStreamJSON, Isolation: IsolationNative, ProviderProfileRef: profile, Actor: "user:u1", ActorKind: "user",
		}); err != nil {
			t.Fatalf("the start after a hung one was refused: %v", err)
		}
		if waited := time.Since(began); waited > 5*time.Second {
			t.Fatalf("the next start in the home waited %s", waited)
		}
	})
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
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(tool), WithCredentialSource(staticCred()), WithStartsAtOnce(1))
		m.rt.starts.settle = time.Minute
		one := ensureRuntimeTestProfileRef(t, m, tenant)
		two := secondTestProfile(t, m, tenant, "Queued home")
		ctx := context.Background()

		// The only slot is held by a tool that never answers.
		tool.mu.Lock()
		tool.hangNext = 1
		tool.mu.Unlock()
		if _, err := m.createRun(ctx, tenant, CreateRunParams{
			Transport: TransportStreamJSON, Isolation: IsolationNative, ProviderProfileRef: one, Actor: "user:u1", ActorKind: "user",
		}); err != nil {
			t.Fatal(err)
		}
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
		m, _, tenant, _ := newRuntimeHarness(t, WithRunner(tool), WithCredentialSource(staticCred()), WithStartsAtOnce(1))
		m.rt.starts.settle = time.Minute
		one := ensureRuntimeTestProfileRef(t, m, tenant)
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
		tool.mu.Lock()
		tool.hangNext = 1
		tool.mu.Unlock()
		if _, err := m.createRun(ctx, tenant, params(one)); err != nil {
			t.Fatal(err)
		}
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
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(tool), WithCredentialSource(staticCred()), WithStartsAtOnce(1))
	profile := ensureRuntimeTestProfileRef(t, m, tenant)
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
	if resumed.State != stateRunning {
		t.Fatalf("resumed state = %s, want running", resumed.State)
	}
}
