// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The start queue's parts on their own: the memory a host gives the width, a stop that comes
// before a resume joins, the per-home gate of a read, and the words of an engine's stop.

func writeCgroupFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// N5: under systemd without a cgroup namespace the engine's limit is its unit's MemoryMax=,
// in its own cgroup, not at the root. The width reads the engine's cgroup (and its parents).
func TestTheHostMemoryReadsTheEnginesOwnCgroup(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	meminfo := filepath.Join(dir, "meminfo")
	writeCgroupFile(t, meminfo, "MemTotal:       16384000 kB\nMemFree:         1000 kB\n")
	root := filepath.Join(dir, "cgroup")
	// cgroup v2: the unit sets 2 GiB, its slice none, the root has no memory.max at all.
	writeCgroupFile(t, filepath.Join(root, "system.slice", "memory.max"), "max\n")
	writeCgroupFile(t, filepath.Join(root, "system.slice", "olivares.service", "memory.max"), "2147483648\n")
	self := filepath.Join(dir, "self-cgroup")
	writeCgroupFile(t, self, "0::/system.slice/olivares.service\n")
	if got := hostMemoryMiBFrom(meminfo, self, root); got != 2048 {
		t.Fatalf("cgroup v2: the host gives %d MiB, want the unit's 2048", got)
	}
	// A parent's limit holds its children too.
	writeCgroupFile(t, filepath.Join(root, "system.slice", "memory.max"), "1073741824\n")
	if got := hostMemoryMiBFrom(meminfo, self, root); got != 1024 {
		t.Fatalf("cgroup v2: the host gives %d MiB, want the slice's 1024", got)
	}
	// cgroup v1: the memory controller's own hierarchy.
	v1 := filepath.Join(dir, "v1")
	writeCgroupFile(t, filepath.Join(v1, "memory", "system.slice", "olivares.service", "memory.limit_in_bytes"), "3221225472\n")
	writeCgroupFile(t, filepath.Join(v1, "memory", "memory.limit_in_bytes"), "9223372036854771712\n")
	selfV1 := filepath.Join(dir, "self-cgroup-v1")
	writeCgroupFile(t, selfV1, "12:cpu,cpuacct:/system.slice/olivares.service\n7:memory:/system.slice/olivares.service\n")
	if got := hostMemoryMiBFrom(meminfo, selfV1, v1); got != 3072 {
		t.Fatalf("cgroup v1: the host gives %d MiB, want the unit's 3072", got)
	}
	// No limit anywhere: the host's memory.
	if got := hostMemoryMiBFrom(meminfo, filepath.Join(dir, "absent"), filepath.Join(dir, "none")); got != 16000 {
		t.Fatalf("no cgroup: the host gives %d MiB, want MemTotal's 16000", got)
	}
}

// N6: a stop that comes while a resume is still in setup, before it joins the queue, cancels
// it there: the resume never takes its turn, and the stop is told once its run has ended.
func TestAStopBeforeTheResumeJoinsTheQueueCancelsIt(t *testing.T) {
	t.Parallel()
	a := newStartAdmission(1)
	unreserve := a.reserve("t|r1")
	done, waiting := a.cancel("t|r1")
	if !waiting {
		t.Fatal("a stop found no start for a resume that holds its run's lock")
	}
	_, err := a.waitAs(t.Context(), "t|r1", "t\x00u1", "home", 0, nil, nil)
	if !errors.Is(err, errStartCanceled) {
		t.Fatalf("the resume that joined after its stop answered %v", err)
	}
	if a.position("t|r1") != nil {
		t.Fatal("the canceled resume still waits")
	}
	select {
	case <-done:
		t.Fatal("the stop went on before the resume ended its run")
	default:
	}
	a.ended("t|r1")
	unreserve()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("the stop was never told the resume ended")
	}
	// The slot is free: the next start goes at once.
	ticket, err := a.wait(t.Context(), "t|r2", "home", 0, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ticket.release()
}

// N2: a read holds the home's folders, not a slot of the width, and waits for a start that
// initializes the same home at most its own bound; a start waits for the read to end.
func TestAReadHoldsTheHomeNotTheWidth(t *testing.T) {
	t.Parallel()
	a := newStartAdmission(1)
	start, err := a.wait(t.Context(), "t|r1", "opencode\x00/h/one\x00/h/shared", 0, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Any folder in common is the same home.
	if _, err := a.holdHome(t.Context(), "opencode\x00/h/shared", 100*time.Millisecond); !errors.Is(err, errToolHomeBusy) {
		t.Fatalf("a read of a home a start initializes answered %v", err)
	}
	// Another home is read at once, with the only slot taken.
	other, err := a.holdHome(t.Context(), "opencode\x00/h/two", 100*time.Millisecond)
	if err != nil {
		t.Fatalf("a read of a free home waited for the width: %v", err)
	}
	start.release()
	read, err := a.holdHome(t.Context(), "opencode\x00/h/shared", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan error, 1)
	go func() {
		ticket, err := a.wait(context.Background(), "t|r2", "opencode\x00/h/shared", 0, nil, nil)
		ticket.release()
		got <- err
	}()
	select {
	case <-got:
		t.Fatal("a start initialized a home a read was running in")
	case <-time.After(100 * time.Millisecond):
	}
	read.release()
	other.release()
	if err := <-got; err != nil {
		t.Fatal(err)
	}
}

// N3: a start the engine's stop ended says so with the words for what it was, ends its run
// stopped with the engine's reason, and a start that comes after the stop does not wait.
func TestAnEngineStopEndsEveryWaitingStartAsItsOwnStop(t *testing.T) {
	t.Parallel()
	a := newStartAdmission(1)
	held, err := a.wait(t.Context(), "t|r1", "home", 0, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer held.release()
	got := make(chan error, 1)
	go func() {
		_, err := a.waitAs(context.Background(), "t|r2", "t\x00u1", "home", 0, nil, nil)
		got <- err
	}()
	waitFor(t, "the start queued", func() bool { return a.position("t|r2") != nil })
	a.shutdown()
	if err := <-got; !errors.Is(err, errEngineStopping) {
		t.Fatalf("the waiting start answered %v", err)
	}
	if _, err := a.waitAs(context.Background(), "t|r3", "t\x00u1", "other", 0, nil, nil); !errors.Is(err, errEngineStopping) {
		t.Fatalf("a start after the stop answered %v", err)
	}
	for resuming, want := range map[bool]string{true: "resume", false: "start"} {
		refusal := startQueueRefusal(providerDriverOpenCode, resuming, errEngineStopping)
		var re *runErr
		if !errors.As(refusal, &re) || re.status != http.StatusServiceUnavailable || !strings.Contains(re.msg, "session's "+want) || strings.Contains(re.msg, "create") {
			t.Fatalf("a waiting %s the engine's stop ended answers %v", want, refusal)
		}
		if event, state, detail := launchEndOf(startQueueStage, refusal); event != "stopped" || state != stateStopped || detail != engineStoppedReason {
			t.Fatalf("its run ends %s/%s %q, want stopped with the engine's reason", event, state, detail)
		}
	}
	canceled := startQueueRefusal(providerDriverOpenCode, true, context.Canceled)
	if !strings.Contains(canceled.Error(), "resume request") {
		t.Fatalf("a resume whose request left answers %v", canceled)
	}
}
