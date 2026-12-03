// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// fakeProbe makes the probe run script (sh -c) instead of the engine, and forgets any
// earlier result.
func fakeProbe(t *testing.T, script func(n int64) string) *atomic.Int64 {
	t.Helper()
	var calls atomic.Int64
	saved, savedOK := probeHelper, probeOK
	probeOK = map[bool]bool{}
	probeHelper = func(ctx context.Context, _ string, _ bool) (*exec.Cmd, error) {
		return exec.CommandContext(ctx, "/bin/sh", "-c", script(calls.Add(1))), nil
	}
	t.Cleanup(func() { probeHelper, probeOK = saved, savedOK })
	return &calls
}

// A capable host under load: the probe's process is slow to start, not refused.
// Killing it after ten seconds made every confined child that must be kept away from the
// user manager answer 502 on a host that can keep it away.
func TestASlowMountsProbeIsNotARefusal(t *testing.T) {
	fakeProbe(t, func(int64) string { return "sleep 11" })
	if err := probeMounts(); err != nil {
		t.Fatalf("a probe that took 11 s failed: %v", err)
	}
}

// The launches that waited for one probe share its answer: before, each ran its own
// after the one before it failed, so the last of them waited for all of them (16-68 s in
// ). The failure names its cause, and the next launch probes again.
func TestLaunchesThatWaitedForAProbeShareItsFailure(t *testing.T) {
	var waiting sync.WaitGroup
	const launches = 5
	waiting.Add(launches)
	calls := fakeProbe(t, func(int64) string { return "sleep 0.5; echo refused by policy; exit 126" })
	errs := make(chan error, launches)
	for range launches {
		go func() {
			waiting.Done()
			errs <- probeMounts()
		}()
	}
	waiting.Wait()
	for range launches {
		if err := <-errs; err == nil || !strings.Contains(err.Error(), "refused by policy") {
			t.Fatalf("probe = %v, want the probe's own refusal", err)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("%d launches waiting together ran the probe %d times, want once", launches, n)
	}
	if err := probeMounts(); err == nil || calls.Load() != 2 {
		t.Fatalf("a later launch: probe = %v after %d runs, want it probed again", err, calls.Load())
	}
}
