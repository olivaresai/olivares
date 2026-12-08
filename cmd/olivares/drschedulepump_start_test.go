// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/runtime"
	"github.com/olivaresai/olivares/core/store"
)

// startDRProbe reports each seed and due evaluation the pump asks for, from the job's goroutine.
type startDRProbe struct {
	seeded    chan struct{}
	evaluated chan struct{}
	seedCalls atomic.Int32
	evalCalls atomic.Int32
	seedErr   error
}

func (p *startDRProbe) SeedDefaultBackupSchedule(context.Context) error {
	p.seedCalls.Add(1)
	if p.seeded != nil {
		select {
		case p.seeded <- struct{}{}:
		default:
		}
	}
	return p.seedErr
}

func (p *startDRProbe) ScheduledBackupConfigured(context.Context) (bool, error) { return false, nil }

func (p *startDRProbe) RunDueScheduledBackup(context.Context, time.Time) (bool, error) {
	p.evalCalls.Add(1)
	if p.evaluated != nil {
		select {
		case p.evaluated <- struct{}{}:
		default:
		}
	}
	return false, nil
}

type switchableLeaderStore struct {
	store.Store
	active atomic.Bool
}

func (s *switchableLeaderStore) Leader() store.LeaderElector {
	return leaderElectorStub{active: s.active.Load()}
}

// The first pass at Start stores the default schedule on an unseeded leader so
// `olivares dr status` and the console report protection immediately, without
// running an unattended backup until the periodic interval ticks.
func TestDRSchedulePumpEvaluatesAtStart(t *testing.T) {
	spy := &spyScheduler{}
	if err := (&drSchedulePump{interval: defaultDRScheduleInterval}).register(spy); err != nil {
		t.Fatal(err)
	}
	if spy.calls != 1 || spy.name != drScheduleJobName || spy.interval != time.Minute {
		t.Fatalf("registered %d time(s) as %q every %s, want once as %q every 1m", spy.calls, spy.name, spy.interval, drScheduleJobName)
	}
	if !spy.immediate {
		t.Fatal("the backup schedule pump must run its first pass at Start, not one interval later")
	}

	t.Run("leader seeds at Start without running due backup until periodic tick", func(t *testing.T) {
		probe := &startDRProbe{seeded: make(chan struct{}, 2), evaluated: make(chan struct{}, 2)}
		rt := runtime.New(runtime.Options{Logger: discardLog()})
		pump := &drSchedulePump{st: fakeStoreLeader(true), api: probe, interval: time.Minute, clock: time.Now, log: discardLog()}
		if err := pump.register(rt); err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		if err := rt.Start(ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = rt.Stop(ctx) })
		select {
		case <-probe.seeded:
		case <-time.After(20 * time.Second):
			t.Fatal("the pump did not seed the default schedule at Start")
		}
		if got := probe.evalCalls.Load(); got != 0 {
			t.Fatalf("Start ran %d due-backup evaluation(s), want 0", got)
		}

		// With a short interval, Start seeds once and periodic ticks evaluate due backups.
		shortProbe := &startDRProbe{seeded: make(chan struct{}, 4), evaluated: make(chan struct{}, 4)}
		shortRT := runtime.New(runtime.Options{Logger: discardLog()})
		shortPump := &drSchedulePump{st: fakeStoreLeader(true), api: shortProbe, interval: 15 * time.Millisecond, clock: time.Now, log: discardLog()}
		if err := shortPump.register(shortRT); err != nil {
			t.Fatal(err)
		}
		if err := shortRT.Start(ctx); err != nil {
			t.Fatal(err)
		}
		select {
		case <-shortProbe.seeded:
		case <-time.After(5 * time.Second):
			t.Fatal("short-interval pump did not seed at Start")
		}
		select {
		case <-shortProbe.evaluated:
		case <-time.After(5 * time.Second):
			t.Fatal("short-interval pump did not evaluate due backups on periodic tick")
		}
		if err := shortRT.Stop(ctx); err != nil {
			t.Fatal(err)
		}
		if got := shortProbe.seedCalls.Load(); got != 1 {
			t.Fatalf("SeedDefaultBackupSchedule called %d times, want exactly 1 at Start", got)
		}
	})

	t.Run("standby skips seeding at Start and evaluates after promotion", func(t *testing.T) {
		ctx := context.Background()
		st := &switchableLeaderStore{}
		probe := &startDRProbe{}
		pump := &drSchedulePump{st: st, api: probe, interval: time.Minute, clock: time.Now, log: discardLog()}
		if err := pump.runPass(ctx); err != nil {
			t.Fatal(err)
		}
		if probe.seedCalls.Load() != 0 || probe.evalCalls.Load() != 0 {
			t.Fatalf("standby Start pass called seed=%d eval=%d, want 0, 0", probe.seedCalls.Load(), probe.evalCalls.Load())
		}
		st.active.Store(true)
		if err := pump.runPass(ctx); err != nil {
			t.Fatal(err)
		}
		if probe.seedCalls.Load() != 0 || probe.evalCalls.Load() != 1 {
			t.Fatalf("promoted tick called seed=%d eval=%d, want 0, 1", probe.seedCalls.Load(), probe.evalCalls.Load())
		}
	})

	t.Run("seed error at Start does not throttle the first periodic tick", func(t *testing.T) {
		ctx := context.Background()
		probe := &startDRProbe{seedErr: errors.New("temporary store error")}
		pump := &drSchedulePump{st: fakeStoreLeader(true), api: probe, interval: time.Minute, clock: time.Now, log: discardLog()}
		if err := pump.runPass(ctx); err != nil {
			t.Fatalf("Start pass returned error on seed failure: %v", err)
		}
		if !pump.lastEval.IsZero() {
			t.Fatal("Start pass must not set lastEval")
		}
		if err := pump.runPass(ctx); err != nil {
			t.Fatalf("first periodic tick returned error: %v", err)
		}
		if probe.seedCalls.Load() != 1 || probe.evalCalls.Load() != 1 {
			t.Fatalf("after seed error and one tick: seed=%d eval=%d, want 1, 1", probe.seedCalls.Load(), probe.evalCalls.Load())
		}
	})

	t.Run("boot seeds default schedule with zero backups created", func(t *testing.T) {
		ctx := context.Background()
		src := t.TempDir()
		prepareCompositionTestBoot(t)
		eng, err := boot(ctx, bootConfig{DataDir: src, Engine: "sqlite", Version: "test"})
		if err != nil {
			t.Fatalf("boot: %v", err)
		}
		closed := false
		t.Cleanup(func() {
			if !closed {
				_ = eng.Close()
			}
		})
		serveDataDir(t, eng, src)

		deadline := time.Now().Add(10 * time.Second)
		for {
			configured, err := eng.api.ScheduledBackupConfigured(ctx)
			if err != nil {
				t.Fatalf("ScheduledBackupConfigured: %v", err)
			}
			if configured {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("default DR schedule was not seeded after boot")
			}
			time.Sleep(25 * time.Millisecond)
		}

		code, login, raw := doDemoViewJSON(t, eng.api.Handler(), http.MethodPost, "/v1/auth/login", "", "", map[string]any{
			"email": "root@x.io", "password": "supersecret1",
		})
		if code != http.StatusOK {
			t.Fatalf("login = %d: %s", code, raw)
		}
		tok, _ := login["token"].(string)
		code, sched, raw := doDemoViewJSON(t, eng.api.Handler(), http.MethodGet, "/v1/console/dr/schedule", tok, "", nil)
		if code != http.StatusOK {
			t.Fatalf("GET /v1/console/dr/schedule = %d: %s", code, raw)
		}
		if sched["enabled"] != true || sched["cron"] != "0 2 * * *" || sched["verify_cron"] != "0 3 * * 0" ||
			sched["rpo_hours"] != float64(24) || sched["retain_days"] != float64(30) || sched["last_run"] != nil {
			t.Fatalf("boot seeded schedule = %s", raw)
		}

		if err := eng.Close(); err != nil {
			t.Fatalf("close engine: %v", err)
		}
		closed = true
		if entries := drBackupCreatedEntries(t, src); len(entries) != 0 {
			t.Fatalf("boot created %d dr.backup.created entries (%v), want 0", len(entries), entries)
		}
	})
}
