// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// TestStoppingAConfinedSessionReapsEveryProcessOfIt: a confined session (the product's launch:
// the session guard, Landlock, and a private view of processes wherever the host gives one) that
// leaves a process running in its own process group and one in a session of its own (setsid) is
// stopped, and no process of it survives; on a server of two people the other person's confined
// child, started beside it, is untouched. The processes are found from the host by a number only
// they carry in their command line, so the check does not depend on the pid a child sees in its
// own namespace (which a private view of processes renumbers).
func TestStoppingAConfinedSessionReapsEveryProcessOfIt(t *testing.T) {
	requireIsolationHost(t)
	for _, people := range []int{1, 2} {
		t.Run(fmt.Sprintf("a server of %d", people), func(t *testing.T) {
			serverOfPeople(t, nil, people)
			ana := startMarkedSession(t, "ana")
			var luis markedSession
			if people > 1 {
				luis = startMarkedSession(t, "luis")
			}
			for _, pid := range ana.pids {
				if !processRunning(pid) {
					t.Fatalf("Ana's process %d is not running before the stop: the probe proves nothing", pid)
				}
			}
			if err := ana.proc.Stop(context.Background()); err != nil {
				t.Fatalf("stop Ana's session: %v", err)
			}
			for name, pid := range ana.pids {
				if !endsWithin(pid, 5*time.Second) {
					t.Errorf("Ana's %s (pid %d) outlived the stop of her confined session", name, pid)
				}
			}
			if left := pidsMarked(ana.markers...); len(left) != 0 {
				t.Errorf("processes of Ana's stopped session are still running: %v", left)
			}
			for name, pid := range luis.pids {
				if !processRunning(pid) {
					t.Errorf("Luis's %s (pid %d) ended when Ana's session was stopped", name, pid)
				}
			}
		})
	}
}

// markedSession is a confined session started by startMarkedSession, with the host pids of the
// processes it left running, by what they are, and the numbers that mark them.
type markedSession struct {
	proc    Process
	pids    map[string]int
	markers []string
}

// startMarkedSession launches, for person, a confined session that starts a process in its own
// process group and one in a session of its own, each a sleep for a number only it carries, then
// waits; it returns once the host sees both. The session is stopped at the end of the test.
func startMarkedSession(t *testing.T, person string) markedSession {
	t.Helper()
	dir := t.TempDir()
	group := strconv.Itoa(5_000_000 + rand.IntN(4_000_000))
	detached := strconv.Itoa(5_000_000 + rand.IntN(4_000_000))
	proc, err := NewProcRunner().Launch(context.Background(), LaunchSpec{
		Program: "/bin/sh", Dir: dir, WaitDelay: 2 * time.Second, Person: person,
		ConfinementRequired: true, Confinement: &confine.Policy{ReadWrite: []string{dir}},
		Args: []string{"-c", "sleep " + group + " </dev/null >/dev/null 2>&1 & setsid sleep " + detached +
			" </dev/null >/dev/null 2>&1 & : > ready; exec sleep 600"},
	})
	if err != nil {
		t.Fatalf("launch %s's confined session: %v", person, err)
	}
	t.Cleanup(func() { _ = proc.Stop(context.Background()) })
	if !waitForFile(filepath.Join(dir, "ready")) {
		t.Fatalf("%s's session never started its processes", person)
	}
	s := markedSession{proc: proc, pids: map[string]int{"process in its group": 0, "process in a session of its own": 0}, markers: []string{group, detached}}
	deadline := time.Now().Add(testHangBound)
	for {
		found := pidsMarked(group, detached)
		if len(found[group]) == 1 && len(found[detached]) == 1 {
			s.pids["process in its group"], s.pids["process in a session of its own"] = found[group][0], found[detached][0]
			return s
		}
		if time.Now().After(deadline) {
			t.Fatalf("the host does not see %s's two processes: %v", person, found)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// pidsMarked returns, for each marker, the host pids of the running processes whose command line
// is exactly «sleep <marker>».
func pidsMarked(markers ...string) map[string][]int {
	out := map[string][]int{}
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		cmdline, err := os.ReadFile("/proc/" + e.Name() + "/cmdline")
		if err != nil {
			continue
		}
		for _, marker := range markers {
			if bytes.Equal(cmdline, []byte("sleep\x00"+marker+"\x00")) && processRunning(pid) {
				out[marker] = append(out[marker], pid)
			}
		}
	}
	return out
}
