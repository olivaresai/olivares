// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// A session with a private view of processes ends when its program does: the process init
// reports the program's end and the guard ends by that report (review of round 2,
// finding 2). The kernel then tears down the init's namespaces, which takes seconds on a
// loaded host. The guard used to wait for that before it read the result, and the engine's
// escalation, sent to what looked like a session ignoring its stop, turned a clean end into a
// kill: 6 of 600 stops on a loaded runner, none on the launch chain without the view.

// requirePrivateView skips where the host cannot confine or cannot give a private view of processes.
func requirePrivateView(t *testing.T) {
	t.Helper()
	confine.RequireLandlock(t, 0)
	confine.RequireProcessView(t)
}

// stopAnswered is the program of these tests: it answers a stop at once with exit 7, and
// leaves a process of its own behind.
const stopAnswered = "trap 'exit 7' TERM; sleep 600 & echo up; wait"

// startStopAnswered starts stopAnswered confined to folder and returns once it is up.
func startStopAnswered(t *testing.T, policy *confine.Policy, folder string) Process {
	t.Helper()
	proc, err := NewProcRunner().Launch(context.Background(), LaunchSpec{
		Program: "/bin/sh", Args: []string{"-c", stopAnswered}, Dir: folder,
		WaitDelay: 2 * time.Second, ConfinementRequired: true, Confinement: policy,
	})
	if err != nil {
		t.Fatal(err)
	}
	if f, ok := <-proc.Output(); !ok || strings.TrimSpace(string(f.Data)) != "up" {
		t.Fatalf("the program did not come up: %q", f.Data)
	}
	go func() {
		for range proc.Output() {
		}
	}()
	return proc
}

// TestACleanStopIsReadWhileTheKernelStillEndsTheSession makes the kernel wait without any load.
// The init of a PID namespace cannot finish its exit while a process of the namespace that is
// traced from outside it has not been collected by its tracer, and here the test is that
// tracer: the program has ended with exit 7 and the init has said so, and its exit stays held.
// The engine must read exit 7, and before its wait delay runs out.
func TestACleanStopIsReadWhileTheKernelStillEndsTheSession(t *testing.T) {
	requirePrivateView(t)
	serverOfPeople(t, nil, 2)
	folder := t.TempDir()
	proc := startStopAnswered(t, &confine.Policy{ReadWrite: []string{folder}}, folder)
	t.Cleanup(func() { _ = proc.Stop(context.Background()) })
	left := 0
	for deadline := time.Now().Add(10 * time.Second); left == 0 && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		left = processBelow(proc.PID(), "sleep")
	}
	if left == 0 {
		t.Fatal("the process the program left behind was not found below the guard")
	}
	traced, release, released := make(chan error, 1), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(released)
		runtime.LockOSThread() // a tracer is a thread; it ends with this goroutine, and the kernel then lets the tracee go
		err := unix.PtraceSeize(left)
		traced <- err
		if err != nil {
			return
		}
		<-release
		_ = unix.Kill(left, unix.SIGKILL) // the test's own leftover, if the session's end has not reached it
		for {
			var status unix.WaitStatus
			if _, err := unix.Wait4(left, &status, unix.WALL, nil); err != unix.EINTR && (err != nil || status.Exited() || status.Signaled()) {
				return
			}
		}
	}()
	if err := <-traced; err != nil {
		t.Skipf("this host does not let the engine's user trace a process of its own session (%v), so the kernel cannot be held here", err)
	}
	defer func() { close(release); <-released }()
	start := time.Now()
	stopErr := proc.Stop(context.Background())
	code, waitErr := proc.Wait()
	took := time.Since(start)
	if code != 7 || waitErr != nil || stopErr != nil {
		t.Errorf("a stop the program answered with exit 7 was read as (%d, %v), stop error %v, after %s; want (7, <nil>)", code, waitErr, stopErr, took.Round(time.Millisecond))
	}
	if took >= 2*time.Second {
		t.Errorf("the stop took %s: the engine waited out its 2s for a session whose program had ended", took.Round(time.Millisecond))
	}
}

// processBelow is the pid, in the engine's view, of a process named comm below pid, or 0.
func processBelow(pid int, comm string) int {
	kids, _, _ := listedChildren("/proc", pid)
	for _, kid := range kids {
		if name, _ := os.ReadFile("/proc/" + strconv.Itoa(kid) + "/comm"); strings.TrimSpace(string(name)) == comm {
			return kid
		}
		if found := processBelow(kid, comm); found != 0 {
			return found
		}
	}
	return 0
}

// stopPairsEnv sets how many pairs of stops TestCleanStopsAreReadAsTheProgramsEnd makes. The
// default is a regression check; 600 on a loaded host is the measurement the review made.
const stopPairsEnv = "OLIVARES_TEST_STOP_PAIRS"

// TestCleanStopsAreReadAsTheProgramsEnd is the review's interleaved stop test: stops of a
// program that ends at once on SIGTERM, alternating a child with the private view (two people)
// and one without (a single person, the launch chain as it was), in one process, so both meet
// the same host conditions. No stop may be read as anything but exit 7.
func TestCleanStopsAreReadAsTheProgramsEnd(t *testing.T) {
	requirePrivateView(t)
	pairs := 8
	if v, err := strconv.Atoi(os.Getenv(stopPairsEnv)); err == nil && v > 0 {
		pairs = v
	}
	saved := serverPeople.Load()
	t.Cleanup(func() { serverPeople.Store(saved) })
	data, folder := t.TempDir(), t.TempDir()
	policy := New(WithConfinement([]string{data}, true)).sessionConfinement(folder, nil, PresetNone)
	arms := []string{"with the view (process init)", "without the view (a single person)"}
	took := make([][]time.Duration, len(arms))
	misread, slow := make([]int, len(arms)), make([]int, len(arms))
	var initsLeft []int // process inits the kernel had not finished with when their guard ended
	stop := func(arm, pair int) {
		people := 2 - arm
		UseServerPeople(func(context.Context, int) (int, bool, error) { return people, people > 1, nil })
		proc := startStopAnswered(t, policy, folder)
		time.Sleep(100 * time.Millisecond) // the shell is in wait by now
		initPID := 0
		if arm == 0 {
			if kids, _, _ := listedChildren("/proc", proc.PID()); len(kids) == 1 {
				initPID = kids[0]
			}
		}
		start := time.Now()
		stopErr := proc.Stop(context.Background())
		code, waitErr := proc.Wait()
		d := time.Since(start)
		if state, _, _ := processState("/proc", initPID); initPID != 0 && state != "" {
			initsLeft = append(initsLeft, initPID)
		}
		took[arm] = append(took[arm], d)
		if d > 300*time.Millisecond {
			slow[arm]++
		}
		if code != 7 || waitErr != nil || stopErr != nil {
			misread[arm]++
			t.Errorf("%s, pair %d: a clean stop was read as (%d, %v), stop error %v, after %s (load %s)", arms[arm], pair, code, waitErr, stopErr, d.Round(time.Millisecond), loadAverage())
		}
	}
	t.Logf("host load at start: %s", loadAverage())
	for i := 0; i < pairs; i++ {
		stop(i%2, i)
		stop((i+1)%2, i)
	}
	t.Logf("host load at end: %s", loadAverage())
	for arm, name := range arms {
		slices.Sort(took[arm])
		n := len(took[arm])
		t.Logf("%-36s stops=%d not-exit-7=%d over-300ms=%d median=%s p90=%s longest=%s", name, n, misread[arm], slow[arm],
			took[arm][n/2].Round(10*time.Microsecond), took[arm][n*9/10].Round(10*time.Microsecond), took[arm][n-1].Round(10*time.Microsecond))
	}
	// An init the kernel was still ending when its guard ended goes to whoever adopts the
	// guard's children, and is gone once the kernel is done and that process has collected it.
	remain := len(initsLeft)
	for deadline := time.Now().Add(30 * time.Second); remain > 0 && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		remain = 0
		for _, pid := range initsLeft {
			if state, _, _ := processState("/proc", pid); state != "" {
				remain++
			}
		}
	}
	t.Logf("process inits the kernel was still ending when their guard ended: %d of %d; still listed 30s later: %d", len(initsLeft), len(took[0]), remain)
}

// loadAverage is the host's load over 1, 5 and 15 minutes.
func loadAverage() string {
	raw, _ := os.ReadFile("/proc/loadavg")
	fields := strings.Fields(string(raw))
	return strings.Join(fields[:min(3, len(fields))], " ")
}

// What a session left running is listed below its process init, which is a zombie while the
// kernel ends its namespaces: the tree kill of a reported end reads every level.
func TestDescendantsAreListedBelowAZombie(t *testing.T) {
	root := t.TempDir()
	writeFakeProcess(t, root, 1, "S", 0)
	writeFakeChildren(t, root, 1, 1, "10 ")
	writeFakeProcess(t, root, 10, "Z", 1)        // the process init, ending
	writeFakeChildren(t, root, 10, 11, "20 21 ") // under a thread of it that still exits
	writeFakeProcess(t, root, 20, "S", 10)
	writeFakeChildren(t, root, 20, 20, "30 ")
	writeFakeProcess(t, root, 21, "Z", 10)
	writeFakeProcess(t, root, 30, "R", 20)
	live, zombies, err := descendantsAt(root, 1)
	if err != nil || fmt.Sprint(live) != "[20 30]" || zombies != 2 {
		t.Fatalf("descendants = %v live, %d zombies, %v; want [20 30], 2 zombies", live, zombies, err)
	}
}

// The process init that reported is waited for, not counted as a process that could not be
// killed: the kernel may hold its last thread in its exit for seconds.
func TestAReportedEndDoesNotCountItsEndingInitAsRunning(t *testing.T) {
	root := t.TempDir()
	writeFakeProcess(t, root, 1, "S", 0)
	writeFakeChildren(t, root, 1, 1, "10 ")
	writeFakeProcess(t, root, 10, "D", 1) // its last thread is the leader, held by the kernel
	writeFakeChildren(t, root, 10, 10, "")
	saved := killPassPause
	killPassPause = 0
	t.Cleanup(func() { killPassPause = saved })
	if survivors, err := killReported(root, 1, 10, nil); err != nil || survivors != 0 {
		t.Fatalf("killReported = %d survivors, %v; want none: the init is ending", survivors, err)
	}
}
