// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeProcessViewProbe makes the process view probe run script (sh -c) instead of the
// engine, and forgets any earlier answer. The script's standard input stays open until the
// test calls the release it returns, so a script that reads it waits until then; the probe
// runs are counted.
func fakeProcessViewProbe(t *testing.T, script string) (runs *atomic.Int64, release func()) {
	t.Helper()
	held, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	runs = new(atomic.Int64)
	savedHelper, savedBound, savedWaits, savedOK := processViewHelper, processViewBound, processViewWaits, processViewOK
	processViewOK = false
	processViewHelper = func(ctx context.Context) (*exec.Cmd, error) {
		runs.Add(1)
		cmd := exec.CommandContext(ctx, "/bin/sh", "-c", script)
		cmd.Stdin = held
		return cmd, nil
	}
	var once sync.Once
	release = func() { once.Do(func() { _ = writer.Close() }) }
	t.Cleanup(func() {
		release()
		_ = held.Close()
		processViewHelper, processViewBound, processViewWaits, processViewOK = savedHelper, savedBound, savedWaits, savedOK
	})
	return runs, release
}

// launchTogether starts n launches that ask for a private view of processes and lets the
// probe end only once every one of them waits for its answer.
func launchTogether(t *testing.T, n int, release func()) []error {
	t.Helper()
	waiting := make(chan struct{}, n)
	processViewWaits = func() { waiting <- struct{}{} }
	answers := make(chan error, n)
	for range n {
		go func() { answers <- ProcessViewUnavailable() }()
	}
	for range n {
		<-waiting
	}
	processViewWaits = func() {}
	release()
	errs := make([]error, n)
	for i := range errs {
		errs[i] = <-answers
	}
	return errs
}

// The launches that waited for one probe share its answer: each running its own in turn
// after the one before it failed made the last of them wait for all of them, on a loaded
// server of several people long enough to refuse the session. The failure names its cause,
// and the next launch probes again, as the mount probe does.
func TestLaunchesThatWaitedForTheProcessViewProbeShareItsFailure(t *testing.T) {
	const launches = 5
	runs, release := fakeProcessViewProbe(t, "read line; echo refused by policy; exit 126")
	for _, err := range launchTogether(t, launches, release) {
		if !errors.Is(err, ErrProcessViewUnavailable) || !strings.Contains(err.Error(), "refused by policy") {
			t.Fatalf("probe = %v, want the probe's own refusal", err)
		}
	}
	if n := runs.Load(); n != 1 {
		t.Fatalf("%d launches waiting together ran the probe %d times, want once", launches, n)
	}
	if err := ProcessViewUnavailable(); err == nil || runs.Load() != 2 {
		t.Fatalf("a later launch: probe = %v after %d runs, want it probed again", err, runs.Load())
	}
}

// A success is kept: the launches that waited share it and the later ones do not probe.
func TestTheProcessViewProbeKeepsASuccess(t *testing.T) {
	const launches = 5
	runs, release := fakeProcessViewProbe(t, "read line; exit 0")
	for _, err := range launchTogether(t, launches, release) {
		if err != nil {
			t.Fatalf("probe = %v, want the host's success", err)
		}
	}
	if err := ProcessViewUnavailable(); err != nil || runs.Load() != 1 {
		t.Fatalf("a later launch: probe = %v after %d runs, want the kept success", err, runs.Load())
	}
}

// A probe that never ends is ended at the bound and refused by name, not as a bare signal.
func TestAProcessViewProbePastItsBoundIsRefusedByName(t *testing.T) {
	fakeProcessViewProbe(t, "read line")
	processViewBound = 10 * time.Millisecond
	err := ProcessViewUnavailable()
	if !errors.Is(err, ErrProcessViewUnavailable) || !strings.Contains(err.Error(), "the process view probe did not end within 10ms") {
		t.Fatalf("probe = %v, want it refused by name at its bound", err)
	}
}
