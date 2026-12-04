// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// Every session and terminal runs as the engine's one OS user, so the mode of a file or of a
// terminal device does not keep one person out of another's (review of round 2,
// finding 5; CS-02). A confined child was granted the host's /dev/pts and
// /dev/shm: from B's session a line could be written to A's terminal, and a 0600 file A's
// terminal left in /dev/shm could be read. On a server of two or more people each confined
// child now has a /dev/pts and a /dev/shm of its own.

// TestSessionCannotOpenAnotherPersonsTerminal: A's terminal device is refused to B's session
// and to B's terminal, for writing and for reading. An unconfined child of the engine opens it
// first, so the refusal is the confinement's.
func TestSessionCannotOpenAnotherPersonsTerminal(t *testing.T) {
	requireIsolationHost(t)
	requireProcessView(t)
	m, tenant, _, folder := terminalHarness(t)
	termA := startTestTerminal(t, m, tenant, folder.WorkspaceRef)
	number, err := unix.IoctlGetInt(int(termA.master.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatalf("the number of A's terminal device: %v", err)
	}
	device := "/dev/pts/" + strconv.Itoa(number)
	probes := []isolationProbe{
		{Name: "A's terminal device (write)", Kind: "write", Path: device},
		{Name: "A's terminal device (read)", Kind: "open", Path: device},
	}
	s := newIsolationServer(t)
	expectReached(t, "an unconfined child of the engine", runProbes(t, LaunchSpec{Dir: s.b.folder, WaitDelay: 2 * time.Second}, probes), probes)
	expectRefused(t, "B's session", runProbes(t, s.sessionSpec(s.b), probes), probes)
	term := s.m.terminalSpec(&resolvedWorkspace{rootReal: s.b.folder}, t.TempDir())
	term.WaitDelay = 2 * time.Second
	expectRefused(t, "B's terminal", runProbes(t, term, probes), probes)
}

// TestSessionHasASharedMemoryDirectoryOfItsOwn: on a server of two or more people /dev/shm in
// a confined child is that child's own. A file the engine's user has in the host's /dev/shm,
// which an unconfined child of the engine reads first, is not in B's session or B's terminal;
// and a 0600 file A's terminal makes there is A's alone: A reads it back, the host's /dev/shm
// does not get it, and B does not find it.
func TestSessionHasASharedMemoryDirectoryOfItsOwn(t *testing.T) {
	requireIsolationHost(t)
	confine.RequireProcessView(t)
	if info, err := os.Stat("/dev/shm"); err != nil || !info.IsDir() {
		t.Skip("this host has no /dev/shm directory")
	}
	if self, _ := os.Executable(); strings.HasPrefix(self, "/dev/shm/") || strings.HasPrefix(os.TempDir(), "/dev/shm") {
		t.Skip("this test run lives in /dev/shm, which a child whose own files are there keeps")
	}
	unique := strconv.Itoa(os.Getpid()) + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	hosts := "/dev/shm/olivares-isolation-host-" + unique
	if err := os.WriteFile(hosts, []byte("olivares-isolation-host-shm"), 0o600); err != nil {
		t.Fatalf("a file in the host's /dev/shm: %v", err)
	}
	as := "/dev/shm/olivares-isolation-a-" + unique
	t.Cleanup(func() { _ = os.Remove(hosts); _ = os.Remove(as) })

	m, tenant, _, folder := terminalHarness(t)
	termA := startTestTerminal(t, m, tenant, folder.WorkspaceRef)
	if err := termA.send(context.Background(), "umask 077; echo a-$((40+2)) > "+as+"; echo read-back-$(cat "+as+")-end$((2*2))\r"); err != nil {
		t.Fatal(err)
	}
	readUntil(t, termA, "read-back-a-42-end4")
	if _, err := os.Stat(as); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the file A's terminal made in /dev/shm is in the host's /dev/shm (%v), where every child of the engine's user reads it", err)
	}

	probes := []isolationProbe{
		{Name: "a file in the host's /dev/shm", Kind: "read", Path: hosts},
	}
	s := newIsolationServer(t)
	expectReached(t, "an unconfined child of the engine", runProbes(t, LaunchSpec{Dir: s.b.folder, WaitDelay: 2 * time.Second}, probes), probes)
	probes = append(probes, isolationProbe{Name: "A's file in /dev/shm", Kind: "read", Path: as})
	own := []isolationProbe{{Name: "B's own /dev/shm (list)", Kind: "list", Path: "/dev/shm"}}
	all := append(append([]isolationProbe{}, probes...), own...)
	got := runProbes(t, s.sessionSpec(s.b), all)
	expectReached(t, "B's session", got, own)
	expectRefused(t, "B's session", got, probes)
	term := s.m.terminalSpec(&resolvedWorkspace{rootReal: s.b.folder}, t.TempDir())
	term.WaitDelay = 2 * time.Second
	got = runProbes(t, term, all)
	expectReached(t, "B's terminal", got, own)
	expectRefused(t, "B's terminal", got, probes)
}

// TestTerminalKeepsJobControlResizeAndItsOwnDevice: with a /dev/pts of its own a terminal
// keeps the device it was handed, under its name: job control, a resize, the name of its
// device, a program that opens /dev/tty, an interrupt. A program started there opens a
// pseudo-terminal of its own (script, as tmux does), and the terminal still names its device.
func TestTerminalKeepsJobControlResizeAndItsOwnDevice(t *testing.T) {
	m, tenant, _, folder := terminalHarness(t)
	term := startTestTerminal(t, m, tenant, folder.WorkspaceRef)
	number, err := unix.IoctlGetInt(int(term.master.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatalf("the number of the terminal's device: %v", err)
	}
	step := func(input, want string) {
		t.Helper()
		if err := term.send(context.Background(), input); err != nil {
			t.Fatal(err)
		}
		readUntil(t, term, want)
	}
	// Each answer holds a number the shell computes, so the echo of the typed line is not it.
	step("echo device-$(tty | tr / _)-end$((2*2))\r", fmt.Sprintf("device-_dev_pts_%d-end4", number))
	step("sh -c 'echo through-dev-tty-$((6*7)) > /dev/tty'\r", "through-dev-tty-42")
	if _, err := exec.LookPath("script"); err == nil {
		// One line: what is typed while script runs goes to its terminal, not to this shell.
		step("script -qc 'echo in-a-new-terminal-$((8*8))' /dev/null; echo still-$(tty | tr / _)-end$((3*3))\r", fmt.Sprintf("still-_dev_pts_%d-end9", number))
		if err := term.send(context.Background(), "echo seen-$((5*5))\r"); err != nil {
			t.Fatal(err)
		}
		if seen := readUntil(t, term, "seen-25"); !strings.Contains(seen, "in-a-new-terminal-64") {
			t.Fatalf("script did not run its command on a new pseudo-terminal: %q", seen)
		}
	}
	step("sleep 1234 & echo background-$((3*4))\r", "background-12")
	step("sleep 2345\r", "sleep 2345")
	time.Sleep(500 * time.Millisecond) // the foreground job is running
	step("\x1a", "Stopped")
	step("bg; echo resumed-$((5*5))\r", "resumed-25")
	step("sh -c 'trap \"echo resized-\\$((3*3))\" WINCH; echo armed-$((1+1)); while :; do sleep 0.1; done'\r", "armed-2")
	if err := term.resize(40, 120); err != nil {
		t.Fatal(err)
	}
	readUntil(t, term, "resized-9")
	step("\x03", "")
	step("echo interrupted-$?-end\r", "interrupted-130-end")
	step("stty size < /dev/tty | tr ' ' x; echo sized-$((7*7))\r", "40x120")
	step("kill %1 %2; sleep 0.2; jobs; echo done-$((6*6))\r", "done-36")
}

// lowDescriptorLimitEnv marks the process that
// TestATerminalNumberedAboveTheDescriptorLimitStartsWithoutAName starts for itself: a
// descriptor limit that was lowered is not raised again, so the test lowers it in a process
// of its own.
const lowDescriptorLimitEnv = "OLIVARES_TEST_LOW_DESCRIPTOR_LIMIT"

// TestATerminalNumberedAboveTheDescriptorLimitStartsWithoutAName (review of round 3,
// finding 3): to keep a terminal's name in a /dev/pts of its own, the process init opens
// pseudo-terminals of the new instance until it holds the one numbered like the host's
// device, so a terminal on /dev/pts/N costs it up to N+1 descriptors for a moment. Where its
// descriptor limit ends that first, the terminal still starts and works: the shell has a
// terminal, a program opens /dev/tty and reads the size there, and the device has no name in
// the shell's view.
func TestATerminalNumberedAboveTheDescriptorLimitStartsWithoutAName(t *testing.T) {
	requireIsolationHost(t)
	confine.RequireProcessView(t)
	const limit = 256
	if os.Getenv(lowDescriptorLimitEnv) == "" {
		// The host numbers a new pseudo-terminal with the lowest free number: while this
		// process holds more of them than the limit, the terminal's number is above it.
		var held []int
		t.Cleanup(func() {
			for _, fd := range held {
				_ = unix.Close(fd)
			}
		})
		for len(held) < limit+8 {
			fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
			if err != nil {
				t.Skipf("this host gave the test %d pseudo-terminals of the %d it needs: %v", len(held), limit+8, err)
			}
			held = append(held, fd)
		}
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(self, "-test.run=^TestATerminalNumberedAboveTheDescriptorLimitStartsWithoutAName$", "-test.count=1", "-test.v")
		cmd.Env = append(os.Environ(), lowDescriptorLimitEnv+"=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("with a limit of %d descriptors: %v\n%s", limit, err, out)
		}
		if strings.Contains(string(out), "--- SKIP") {
			// The child's own lines say why, without the store's boot log around them.
			t.Skipf("with a limit of %d descriptors the test did not run: %s", limit, strings.Join(childTestLines(string(out)), "; "))
		}
		return
	}
	// syscall.Setrlimit, so the children of this process keep the limit it sets.
	if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &syscall.Rlimit{Cur: limit, Max: limit}); err != nil {
		t.Fatalf("lower the descriptor limit to %d: %v", limit, err)
	}
	m, tenant, _, folder := terminalHarness(t)
	serverOfPeople(t, m, 2)
	// The host's devpts is shared: a device numbered below the limit that another process let
	// go of since the parent filled them would be the terminal's. Hold those first.
	for range 64 {
		fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
		if err != nil {
			break
		}
		if n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN); err != nil || n > limit {
			_ = unix.Close(fd)
			break
		}
		t.Cleanup(func() { _ = unix.Close(fd) })
	}
	term := startTestTerminal(t, m, tenant, folder.WorkspaceRef)
	number, err := unix.IoctlGetInt(int(term.master.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatalf("the number of the terminal's device: %v", err)
	}
	if number <= limit {
		t.Skipf("the host numbered the terminal %d, which is not above the limit of %d descriptors", number, limit)
	}
	answer := func(input, end string) string {
		t.Helper()
		if err := term.send(context.Background(), input); err != nil {
			t.Fatal(err)
		}
		return readUntil(t, term, end)
	}
	// Each answer ends with a number the shell computes, so the echo of the typed line is not it.
	if seen := answer("if [ -t 0 ]; then echo on-a-terminal-$((6*7)); else echo on-none-$((6*7)); fi\r", "-42"); !strings.Contains(seen, "on-a-terminal-42") {
		t.Fatalf("the shell of a terminal numbered %d has no terminal as its input: %q", number, seen)
	}
	if seen := answer("echo named-$(tty | grep -c '^/dev/')-end$((2*2))\r", "-end4"); !strings.Contains(seen, "named-0-end4") {
		t.Fatalf("tty names a device for a terminal numbered %d, above the %d descriptors its process init may hold: %q", number, limit, seen)
	}
	answer("sh -c 'echo through-dev-tty-$((7*7)) > /dev/tty'\r", "through-dev-tty-49")
	if err := term.resize(40, 120); err != nil {
		t.Fatal(err)
	}
	if seen := answer("stty size < /dev/tty | tr ' ' x; echo sized-$((8*8))\r", "sized-64"); !strings.Contains(seen, "40x120") {
		t.Fatalf("the terminal numbered %d does not report its new size: %q", number, seen)
	}
}

// childTestLines are the lines a test writes with t.Log, t.Skip or t.Fatal in out, the output
// of a test binary: indented and starting with the file and line that wrote them.
func childTestLines(out string) []string {
	var lines []string
	for _, line := range strings.Split(out, "\n") {
		if trimmed := strings.TrimSpace(line); line != trimmed && childTestLine.MatchString(trimmed) {
			lines = append(lines, trimmed)
		}
	}
	return lines
}

var childTestLine = regexp.MustCompile(`^[A-Za-z0-9_]+\.go:[0-9]+: `)

// TestToolOnAPTYKeepsItsControllingTerminalWhenConfined: a confined tool the engine starts on
// a pseudo-terminal opens /dev/tty and reads its size there.
func TestToolOnAPTYKeepsItsControllingTerminalWhenConfined(t *testing.T) {
	requireIsolationHost(t)
	folder := t.TempDir()
	proc, err := NewPTYRunner().Launch(context.Background(), LaunchSpec{
		Program: "/bin/sh", Args: []string{"-c", `if [ -t 0 ] && stty size < /dev/tty > /dev/null && echo x > /dev/tty; then echo controlling-terminal-ok; else echo no-controlling-terminal; fi`},
		Dir: folder, WaitDelay: time.Second, ConfinementRequired: true, Confinement: &confine.Policy{ReadWrite: []string{folder}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for f := range proc.Output() {
		out = append(out, string(f.Data))
	}
	if got := strings.Join(out, ""); !strings.Contains(got, "controlling-terminal-ok") {
		t.Fatalf("the confined tool saw %q, want its controlling terminal", got)
	}
}

// TestSessionOpensANewPseudoTerminal: a program in a confined child opens a pseudo-terminal of
// its own, as tmux, script and a tool's own terminal do: /dev/ptmx, then the new device under
// /dev/pts by its name. On a server of two or more people both are the child's own devpts
// instance; with a single person they are the host's.
func TestSessionOpensANewPseudoTerminal(t *testing.T) {
	requireIsolationHost(t)
	confine.RequireProcessView(t)
	s := newIsolationServer(t)
	probes := []isolationProbe{{Name: "a new pseudo-terminal", Kind: "pty"}}
	for _, people := range []int{2, 1} {
		serverOfPeople(t, nil, people)
		expectReached(t, fmt.Sprintf("a session on a server of %d", people), runProbes(t, s.sessionSpec(s.b), probes), probes)
		term := s.m.terminalSpec(&resolvedWorkspace{rootReal: s.b.folder}, t.TempDir())
		term.WaitDelay = 2 * time.Second
		expectReached(t, fmt.Sprintf("a terminal on a server of %d", people), runProbes(t, term, probes), probes)
	}
	script, err := exec.LookPath("script")
	if err != nil {
		t.Log("script(1) is not installed here: only the probe ran")
		return
	}
	serverOfPeople(t, nil, 2)
	spec := s.sessionSpec(s.b)
	spec.Program, spec.Args = "/bin/sh", []string{"-c", script + " -qc 'echo in-a-new-terminal-$((8*8))' /dev/null < /dev/null"}
	proc, err := NewProcRunner().Launch(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for f := range proc.Output() {
		out.Write(f.Data)
		out.WriteByte('\n')
	}
	if code, err := proc.Wait(); err != nil || code != 0 || !strings.Contains(out.String(), "in-a-new-terminal-64") {
		t.Errorf("script in a session = (%d, %v), want its command run on a new pseudo-terminal:\n%s", code, err, out.String())
	}
}

// TestAChildWithItsFolderInDevShmKeepsTheHostsAndSaysSo: a child whose own folder is inside
// /dev/shm would lose it under a /dev/shm of its own, so it keeps the host's, and its
// confinement reason says so in one sentence.
func TestAChildWithItsFolderInDevShmKeepsTheHostsAndSaysSo(t *testing.T) {
	requireIsolationHost(t)
	confine.RequireProcessView(t)
	folder, err := os.MkdirTemp("/dev/shm", "olivares-isolation-folder-")
	if err != nil {
		t.Skip("this host's /dev/shm takes no folder: " + err.Error())
	}
	t.Cleanup(func() { _ = os.RemoveAll(folder) })
	hosts := filepath.Join("/dev/shm", "olivares-isolation-host-"+filepath.Base(folder))
	if err := os.WriteFile(hosts, []byte("olivares-isolation-host-shm"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(hosts) })
	serverOfPeople(t, nil, 2)
	look := func(dir string) (string, confine.State) {
		t.Helper()
		proc, err := NewProcRunner().Launch(context.Background(), LaunchSpec{
			Program: "/bin/sh", Args: []string{"-c", "echo x > made-in-its-folder && if [ -e " + hosts + " ]; then echo the-hosts; else echo its-own; fi"},
			Dir: dir, WaitDelay: time.Second, ConfinementRequired: true, Confinement: &confine.Policy{ReadWrite: []string{dir}},
		})
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		for f := range proc.Output() {
			out.Write(f.Data)
		}
		if code, err := proc.Wait(); err != nil || code != 0 {
			t.Fatalf("the child in %s = (%d, %v), want (0, <nil>): %s", dir, code, err, out.String())
		}
		state, _ := confinementOf(proc)
		return strings.TrimSpace(out.String()), state
	}
	got, state := look(folder)
	if got != "the-hosts" {
		t.Errorf("a child whose folder is inside /dev/shm sees %s /dev/shm, want the host's: its own would hide its folder", got)
	}
	if !strings.Contains(state.Reason, "shares this server's /dev/shm") {
		t.Errorf("a child whose folder is inside /dev/shm: confinement %q, want it to say that it shares this server's /dev/shm", state)
	}
	if self, _ := os.Executable(); strings.HasPrefix(self, "/dev/shm/") || strings.HasPrefix(os.TempDir(), "/dev/shm") {
		return // this test run lives in /dev/shm itself: every child of it keeps the host's
	}
	got, state = look(t.TempDir())
	if got != "its-own" || strings.Contains(state.Reason, "/dev/shm") {
		t.Errorf("a child whose folder is elsewhere sees %s /dev/shm, confinement %q; want its own and no word of /dev/shm", got, state)
	}
}
