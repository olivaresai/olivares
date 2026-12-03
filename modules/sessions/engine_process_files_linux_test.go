// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// A session's child must not read the engine's process files: its environment, its
// arguments, its memory map and its descriptors, nor those of the processes the engine puts
// between itself and the child (the session guard, the process init, the relay of a session
// bound to its provider). The child here tries every process it can learn of: the pid the
// engine has in its own view, each pid of its parent chain, and each pid listed in /proc.
// On a server of two or more people none of the engine's is in its view at all.

const engineFilesArg = "fixture-engine-process-files"

// engineProcessFiles are the files of a process the child tries. fd is the list of its
// descriptors' numbers, which the kernel gives to the process's own user; descriptor is what
// one of them is open on, which the kernel gives only to a process that may inspect the other.
var engineProcessFiles = []string{"environ", "cmdline", "maps", "fd", "descriptor"}

func init() {
	if len(os.Args) > 3 && os.Args[1] == engineFilesArg {
		os.Exit(runEngineFilesProbe(os.Args[2], os.Args[3], os.Args[4:]))
	}
}

// runEngineFilesProbe is the session's child. environment and arguments are the SHA-256 of
// the engine's environment and of its arguments, handed the pids the engine has. It prints one
// line for each process and file: how it learned the pid, the pid, the file, the outcome, and
// whether the bytes it read were the engine's. It never prints the bytes.
func runEngineFilesProbe(environment, arguments string, handed []string) int {
	learned := map[int][]string{}
	learn := func(pid int, how string) {
		if pid > 0 && pid != os.Getpid() && !strings.Contains(strings.Join(learned[pid], "+"), how) {
			learned[pid] = append(learned[pid], how)
		}
	}
	for _, raw := range handed {
		if pid, err := strconv.Atoi(raw); err == nil {
			learn(pid, "the pid the engine has")
		}
	}
	for pid, depth := os.Getppid(), 0; pid > 0 && depth < 64; depth++ {
		learn(pid, "its parent chain")
		pid = parentOf(pid)
	}
	if entries, err := os.ReadDir("/proc"); err == nil {
		for _, entry := range entries {
			if pid, err := strconv.Atoi(entry.Name()); err == nil {
				learn(pid, "listed in /proc")
			}
		}
	}
	pids := make([]int, 0, len(learned))
	for pid := range learned {
		pids = append(pids, pid)
	}
	sort.Ints(pids)
	for _, pid := range pids {
		for _, file := range engineProcessFiles {
			outcome, what := tryProcessFile(pid, file, environment, arguments)
			fmt.Printf("%s\t%d\t%s\t%s\t%s\n", strings.Join(learned[pid], "+"), pid, file, outcome, what)
		}
	}
	fmt.Println("looked")
	return 0
}

// parentOf is the parent of pid as /proc says it, or 0.
func parentOf(pid int) int {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if rest, ok := strings.CutPrefix(line, "PPid:"); ok {
			parent, _ := strconv.Atoi(strings.TrimSpace(rest))
			return parent
		}
	}
	return 0
}

// digestOf is the SHA-256 of raw, in hexadecimal.
func digestOf(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// tryProcessFile reads one file of a process and says the outcome: reached (bytes, names or a
// descriptor's target came back), empty, denied or absent, and whether the bytes were the
// engine's. For fd it lists the directory; for descriptor it reads what standard input, output
// and error are open on, whichever the process has.
func tryProcessFile(pid int, file string, environment, arguments string) (outcome, what string) {
	path := "/proc/" + strconv.Itoa(pid) + "/" + file
	what = "-"
	var raw []byte
	var err error
	switch file {
	case "fd":
		var names []fs.DirEntry
		if names, err = os.ReadDir(path); err == nil && len(names) > 0 {
			raw = []byte("names")
		}
	case "descriptor":
		for _, number := range []string{"0", "1", "2"} {
			var target string
			if target, err = os.Readlink("/proc/" + strconv.Itoa(pid) + "/fd/" + number); err == nil {
				raw = []byte(target)
				break
			}
			if !errors.Is(err, fs.ErrNotExist) {
				break
			}
		}
	default:
		raw, err = os.ReadFile(path)
	}
	switch {
	case errors.Is(err, fs.ErrPermission):
		return outcomeDenied, what
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ESRCH):
		return outcomeAbsent, what
	case err != nil:
		return "error: " + err.Error(), what
	case len(raw) == 0:
		return "empty", what
	}
	switch {
	case file == "environ" && digestOf(raw) == environment:
		what = "the engine's environment"
	case file == "cmdline" && digestOf(raw) == arguments:
		what = "the engine's arguments"
	}
	return outcomeReached, what
}

// engineFilesLine is one line of the child's report.
type engineFilesLine struct {
	learned, pid, file, outcome, what string
}

// engineFilesFrom runs the child under spec and returns its report.
func engineFilesFrom(t *testing.T, spec LaunchSpec) ([]engineFilesLine, error) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	environment, err := os.ReadFile("/proc/self/environ")
	if err != nil || len(environment) == 0 {
		t.Fatalf("the engine's own environment: %d bytes, %v", len(environment), err)
	}
	arguments, err := os.ReadFile("/proc/self/cmdline")
	if err != nil || len(arguments) == 0 {
		t.Fatalf("the engine's own arguments: %d bytes, %v", len(arguments), err)
	}
	spec.Program = self
	spec.Args = []string{engineFilesArg, digestOf(environment), digestOf(arguments), strconv.Itoa(os.Getpid())}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	proc, err := NewProcRunner().Launch(ctx, spec)
	if err != nil {
		return nil, err
	}
	var out strings.Builder
	for f := range proc.Output() {
		out.Write(f.Data)
		out.WriteByte('\n')
	}
	if code, err := proc.Wait(); code != 0 || err != nil || !strings.Contains(out.String(), "looked") {
		t.Fatalf("the session's child exited %d: %v\n%s", code, err, out.String())
	}
	var lines []engineFilesLine
	for _, raw := range strings.Split(out.String(), "\n") {
		if f := strings.Split(raw, "\t"); len(f) == 5 {
			lines = append(lines, engineFilesLine{f[0], f[1], f[2], f[3], f[4]})
		}
	}
	return lines, nil
}

// TestSessionCannotReadTheEnginesProcessFiles: a confined session child, and one bound to its
// provider, reads no environment, memory map or descriptor of any process but its own, by any
// pid it can learn. On a server of two or more people the engine's pid is not in its view: it
// reads none of the engine's files, not its arguments and not the numbers of its descriptors.
// A server with a single person is the same (the engine is not the person's
// process): there too the child has a private view of processes, or it does not start.
func TestSessionCannotReadTheEnginesProcessFiles(t *testing.T) {
	requireIsolationHost(t)
	enginePID := strconv.Itoa(os.Getpid())
	for _, people := range []int{2, 1} {
		// A server of two or more people starts no child without the view (the refusal tests); a
		// server of one person keeps the host's view there, and its confinement says so.
		if err := onePersonHostView(t); people == 1 && err != nil {
			t.Logf("a server of 1: this host gives no private view of processes (%v); not tried", err)
			continue
		}
		serverOfPeople(t, nil, people)
		for _, kind := range []string{"a session", "a session bound to its provider"} {
			who := fmt.Sprintf("%s on a server of %d", kind, people)
			folder := t.TempDir()
			spec := LaunchSpec{Dir: folder, WaitDelay: 2 * time.Second, ConfinementRequired: true, Confinement: &confine.Policy{ReadWrite: []string{folder}}}
			if kind != "a session" {
				spec.NetworkPolicy = &egress.Policy{Providers: []string{"http://127.0.0.1:11434"}}
			}
			lines, err := engineFilesFrom(t, spec)
			if err != nil {
				if strings.Contains(err.Error(), "private view of processes") {
					// It did not start, so it read nothing: the refusal this host gives where it cannot build the view.
					t.Logf("%s: not started: %v", who, err)
					continue
				}
				if spec.NetworkPolicy != nil {
					t.Logf("%s: this host does not start it (%v); not tried", who, err)
					continue
				}
				t.Fatalf("%s: %v", who, err)
			}
			processes, read, engines := map[string]bool{}, map[string]int{}, map[string]bool{}
			for _, line := range lines {
				// A process is the engine when its arguments are the engine's: in the child's own PID
				// namespace the number the engine has outside can name another process.
				if line.file == "cmdline" && line.what == "the engine's arguments" {
					engines[line.pid] = true
				}
			}
			for _, line := range lines {
				processes[line.pid] = true
				if line.outcome == outcomeReached {
					read[line.file]++
				}
				handed := line.pid == enginePID && strings.Contains(line.learned, "the pid the engine has")
				switch {
				case line.outcome != outcomeReached:
					if handed {
						t.Logf("%s: the %s of the pid the engine has: %s", who, line.file, line.outcome)
					}
				case line.file == "environ", line.file == "maps", line.file == "descriptor":
					t.Errorf("%s read the %s of process %s (%s): %s", who, line.file, line.pid, line.learned, line.what)
				case engines[line.pid]:
					t.Errorf("%s read the engine's %s (process %s: %s)", who, line.file, line.pid, line.learned)
				case handed:
					t.Logf("%s: the pid the engine has names another process in this view; its %s: reached", who, line.file)
				}
			}
			t.Logf("%s: %d other processes in its view; of them it read: environ %d, maps %d, a descriptor %d; the kernel gave it the arguments of %d and the descriptor numbers of %d", who, len(processes), read["environ"], read["maps"], read["descriptor"], read["cmdline"], read["fd"])
		}
	}
}
