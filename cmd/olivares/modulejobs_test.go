// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/runtime"
)

// jobTable is a job table whose entries each register one periodic job and count its passes.
func jobTable(rt *runtime.Runtime, modules map[string]string) ([]moduleJob, map[string]*atomic.Int64) {
	passes := map[string]*atomic.Int64{}
	var jobs []moduleJob
	for name, module := range modules {
		passes[name] = new(atomic.Int64)
		jobs = append(jobs, moduleJob{module, name, func() {
			_ = rt.SchedulePeriodic(name, 5*time.Millisecond, false, func(context.Context) error {
				passes[name].Add(1)
				return nil
			})
		}})
	}
	return jobs, passes
}

func startQuiet(t *testing.T) *runtime.Runtime {
	t.Helper()
	return runtime.New(runtime.Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
}

func waitPasses(t *testing.T, n *atomic.Int64, want int64, what string) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for n.Load() < want {
		select {
		case <-deadline:
			t.Fatalf("%s ran %d times, want at least %d", what, n.Load(), want)
		case <-time.After(2 * time.Millisecond):
		}
	}
}

// C2 item 1: boot schedules every job-table entry, and a job of a module runs only
// while the live profile runs that module. A core job (empty module) always runs;
// turning the module on later starts its job with no restart.
func TestScheduleModuleJobsRunsAJobOnlyWhileItsModuleRuns(t *testing.T) {
	profile, err := resolveModuleProfile([]string{"eventing"})
	if err != nil {
		t.Fatalf("resolveModuleProfile: %v", err)
	}
	live := newLiveModuleProfile(profile)
	rt := startQuiet(t)
	jobs, passes := jobTable(rt, map[string]string{"core-job": "", "eventing-dispatch": "eventing", "notify-dispatch": "notify"})
	scheduleModuleJobs(rt, live, jobs)
	if err := rt.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = rt.Stop(ctx)
	}()
	waitPasses(t, passes["core-job"], 3, "the core job")
	waitPasses(t, passes["eventing-dispatch"], 3, "a job of a module the profile runs")
	if n := passes["notify-dispatch"].Load(); n != 0 {
		t.Fatalf("the notify job ran %d times while notify is off, want 0", n)
	}

	on, err := resolveModuleProfile([]string{"eventing", "notify"})
	if err != nil {
		t.Fatal(err)
	}
	live.p.Store(&on)
	waitPasses(t, passes["notify-dispatch"], 1, "the notify job after notify was turned on")
}

// The zero profile (an engine composed without one) runs every module, so every job runs.
func TestScheduleModuleJobsZeroProfileRunsEverything(t *testing.T) {
	rt := startQuiet(t)
	jobs, passes := jobTable(rt, map[string]string{"core-job": "", "eventing-dispatch": "eventing", "notify-dispatch": "notify"})
	scheduleModuleJobs(rt, newLiveModuleProfile(moduleProfile{}), jobs)
	if err := rt.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = rt.Stop(ctx)
	}()
	for name, n := range passes {
		waitPasses(t, n, 1, name)
	}
}
