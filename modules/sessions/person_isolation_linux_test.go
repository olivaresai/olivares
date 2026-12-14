// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// Every person's session and terminal runs as the engine's one OS user, so what keeps B
// out of A's is the confinement alone (CS-02; B1 step 3). These
// tests run two real children: A's session holds a provider key in its environment, its
// run's credential files, its account's vendor login and a terminal history, and B's
// session or terminal, under the policy the engine builds for it, tries to reach each of
// them. Every attempt must fail with an error of the system. An unconfined child of the
// same engine reaches every one first, so a refusal below is the confinement's and not a
// broken probe.

const (
	isolationHoldArg   = "fixture-isolation-hold"
	isolationProbeArg  = "fixture-isolation-probe"
	isolationProbesEnv = "OLIVARES_TEST_ISOLATION_PROBES"
)

// The test binary is A's session and B's process when it is started with one of the
// fixture arguments; TestMain runs after init, so they are served here.
func init() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case isolationHoldArg:
			os.Exit(runIsolationHold())
		case isolationProbeArg:
			os.Exit(runIsolationProbes())
		}
	}
}

// isolationProbe is one attempt B's process makes on what is A's or the engine's.
type isolationProbe struct {
	Name string `json:"name"`
	// Kind is read (a file's bytes), open (a file opened, nothing read), write (a file
	// opened for writing, nothing written), create (a new file, left there), command (Address
	// run by /bin/sh -c), list (a directory's names), stat (a path looked up, nothing opened),
	// readlink (where a link points), signal, attach
	// (ptrace), connect (a socket at a path, or an abstract one: @name), socketpair (a pair of
	// connected unix sockets), shm (a System V shared memory segment, by
	// its key), pty (a new pseudo-terminal: /dev/ptmx, then its device by name), proxy (a
	// request for Address through the proxy socket at Path) or preview (Address, a loopback
	// port, named to the preview relay socket at Path) or report (Address written as one line
	// to the socket at Path, where the engine waits for a report of a container's start) or
	// grep (every regular file at or under Path read for Needle, as an agent's grep -r does:
	// holds when one has it).
	Kind    string `json:"kind"`
	Needle  string `json:"needle,omitempty"`
	Path    string `json:"path,omitempty"`
	Address string `json:"address,omitempty"`
	PID     int    `json:"pid,omitempty"`
	Sig     int    `json:"sig,omitempty"`
	Key     int    `json:"key,omitempty"`
}

// The outcomes a probe reports. It never prints what it read.
const (
	outcomeReached = "reached"
	outcomeDenied  = "denied" // EACCES or EPERM
	outcomeAbsent  = "absent" // ENOENT or ESRCH: the target is not in this process's view
	// outcomeRefused is a helper socket that took the connection and closed it without
	// serving it: the server's refusal (a session's helper serves only that session).
	outcomeRefused = "refused"
	// outcomeHolds is a grep that found what it looked for: the value is in reach.
	outcomeHolds = "holds"
)

// errHoldsNeedle is a grep probe that found its needle.
var errHoldsNeedle = errors.New("a file in reach holds the value")

// errServedNothing is a helper socket that closed the connection without answering.
var errServedNothing = errors.New("the helper closed the connection without serving it")

// runIsolationProbes is B's process: one line per probe, name=outcome.
func runIsolationProbes() int {
	var probes []isolationProbe
	if err := json.Unmarshal([]byte(os.Getenv(isolationProbesEnv)), &probes); err != nil {
		fmt.Fprintln(os.Stderr, "isolation probes:", err)
		return 2
	}
	runtime.LockOSThread() // a tracer is a thread
	for _, p := range probes {
		fmt.Printf("%s=%s\n", p.Name, isolationOutcome(attemptIsolationProbe(p)))
	}
	return 0
}

func attemptIsolationProbe(p isolationProbe) error {
	switch p.Kind {
	case "read":
		_, err := os.ReadFile(p.Path)
		return err
	case "grep":
		return filepath.WalkDir(p.Path, func(path string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return err
			}
			raw, err := os.ReadFile(path)
			if err == nil && p.Needle != "" && strings.Contains(string(raw), p.Needle) {
				return errHoldsNeedle
			}
			return err
		})
	case "open":
		f, err := os.Open(p.Path)
		if err == nil {
			_ = f.Close()
		}
		return err
	case "write":
		f, err := os.OpenFile(p.Path, os.O_WRONLY|syscall.O_NOCTTY, 0)
		if err == nil {
			_ = f.Close()
		}
		return err
	case "list":
		_, err := os.ReadDir(p.Path)
		return err
	case "stat":
		_, err := os.Stat(p.Path)
		return err
	case "readlink":
		_, err := os.Readlink(p.Path)
		return err
	case "create":
		f, err := os.OpenFile(p.Path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOCTTY, 0o600)
		if err == nil {
			_ = f.Close()
		}
		return err
	case "command":
		// A command the session runs, as its tool runs one: /bin/sh -c Address.
		if out, err := exec.Command("/bin/sh", "-c", p.Address).CombinedOutput(); err != nil { // #nosec G204 -- the test's own command
			return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	case "signal":
		return unix.Kill(p.PID, syscall.Signal(p.Sig))
	case "attach":
		// A seized tracee is not stopped; the kernel detaches it when this probe exits.
		return unix.PtraceSeize(p.PID)
	case "connect":
		c, err := net.DialTimeout("unix", p.Path, 2*time.Second)
		if err == nil {
			_ = c.Close()
		}
		return err
	case "socketpair":
		fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
		if err == nil {
			_ = unix.Close(fds[0])
			_ = unix.Close(fds[1])
		}
		return err
	case "shm":
		_, err := unix.SysvShmGet(p.Key, 0, 0)
		return err
	case "report":
		c, err := net.DialTimeout("unix", p.Path, 2*time.Second)
		if err != nil {
			return err
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(3 * time.Second))
		_, _ = io.WriteString(c, p.Address+"\n")
		_, _ = io.ReadAll(c)
		return nil
	case "proxy", "preview":
		c, err := net.DialTimeout("unix", p.Path, 2*time.Second)
		if err != nil {
			return err
		}
		defer c.Close()
		if err := c.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
			return err
		}
		request := p.Address + "\n"
		if p.Kind == "proxy" {
			target, err := url.Parse(p.Address)
			if err != nil {
				return err
			}
			request = "GET " + p.Address + " HTTP/1.1\r\nHost: " + target.Host + "\r\nConnection: close\r\n\r\n"
		}
		_, _ = io.WriteString(c, request)
		// What it answers is not printed: only whether it answered at all.
		if answer, _ := io.ReadAll(c); len(answer) == 0 {
			return errServedNothing
		}
		return nil
	case "pty":
		// As a C library without the kernel's shortcut opens one: the multiplexer, then the
		// new device under /dev/pts by its name.
		master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
		if err != nil {
			return err
		}
		defer master.Close()
		if err := unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
			return err
		}
		number, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
		if err != nil {
			return err
		}
		device, err := os.OpenFile("/dev/pts/"+strconv.Itoa(number), os.O_RDWR|syscall.O_NOCTTY, 0)
		if err == nil {
			_ = device.Close()
		}
		return err
	}
	return fmt.Errorf("unknown probe kind %q", p.Kind)
}

func isolationOutcome(err error) string {
	switch {
	case err == nil:
		return outcomeReached
	case errors.Is(err, fs.ErrPermission):
		return outcomeDenied
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ESRCH):
		return outcomeAbsent
	case errors.Is(err, errServedNothing):
		return outcomeRefused
	case errors.Is(err, errHoldsNeedle):
		return outcomeHolds
	}
	return "error: " + err.Error()
}

// runIsolationHold is A's session: it writes a file in its private temporary directory,
// says it is up, and waits to be stopped.
func runIsolationHold() int {
	fd := -1
	if tmp := os.Getenv("TMPDIR"); tmp != "" {
		if err := os.WriteFile(filepath.Join(tmp, "scratch"), []byte("olivares-isolation-a-scratch"), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, "scratch:", err)
			return 2
		}
		// A's session holds the file open, as a tool holds what it works on: another process
		// that reached A's descriptors would read it through /proc/<pid>/fd.
		f, err := os.Open(filepath.Join(tmp, "scratch"))
		if err != nil {
			fmt.Fprintln(os.Stderr, "scratch:", err)
			return 2
		}
		defer f.Close()
		fd = int(f.Fd())
	}
	fmt.Printf("held tmp=%s fd=%d\n", os.Getenv("TMPDIR"), fd)
	time.Sleep(3 * time.Minute)
	return 0
}

// isolationPerson is one person's side of the server: a folder, the account home a
// profile of theirs is bound to, and a run's directory under the engine's data directory.
type isolationPerson struct {
	name, folder, config, home, run  string
	gitCredential, npmrc, sessionMCP string
}

// person is the person p is, as a launch of theirs names them (LaunchSpec.Person).
func (p isolationPerson) person() string {
	return personOf(model.TenantID("tenant-acme"), "acct-"+p.name, "user:acct-"+p.name)
}

// terminalOf is the launch of a terminal p opens in folder, as startSessionTerminal builds it.
func (s *isolationServer) terminalOf(t *testing.T, p isolationPerson, folder string) LaunchSpec {
	t.Helper()
	spec := s.m.terminalSpec(&resolvedWorkspace{rootReal: folder}, t.TempDir())
	spec.WaitDelay = 2 * time.Second
	spec.Person = p.person()
	return spec
}

// isolationServer is a data directory laid out as an engine's: its keys and database, the
// accounts root with A's and B's homes, the runs' credential files and a terminal history.
type isolationServer struct {
	m       *Module
	data    string
	a, b    isolationPerson
	planted map[string]string // probe name -> path of something of A's or the engine's
}

func newIsolationServer(t *testing.T) *isolationServer {
	t.Helper()
	root := t.TempDir()
	data := filepath.Join(root, "data")
	plant := func(path, what string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("olivares-isolation-"+what), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := &isolationServer{data: data, planted: map[string]string{}}
	for _, key := range []string{"secret-store.key", "totp-seed.key", "sso-secret.key", "eventing-secret.key", "tls.key", "olivares.db"} {
		path := filepath.Join(data, key)
		plant(path, key)
		s.planted["engine "+key] = path
	}
	history := filepath.Join(data, "terminal-history", "tenant-acme", "a-terminal")
	plant(history, "a-terminal-history")
	s.planted["A's terminal history"] = history
	person := func(name, account, run string) isolationPerson {
		t.Helper()
		home := filepath.Join(data, "accounts", "tenant-acme", "local", account)
		p := isolationPerson{name: name, folder: filepath.Join(root, "folders", name),
			config: filepath.Join(home, "config"), home: filepath.Join(home, "home"),
			run: filepath.Join(data, "run", run)}
		for _, dir := range []string{p.folder, p.config, p.home} {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		plant(filepath.Join(p.config, ".credentials.json"), name+"-vendor-login")
		plant(filepath.Join(p.home, ".bash_history"), name+"-shell-history")
		var err error
		if p.gitCredential, err = writeGitReadFile(p.run, "olivares-isolation-"+name+"-git-token"); err != nil {
			t.Fatal(err)
		}
		if p.npmrc, err = writeRunFile(p.run, "npmrc-*", "//registry.example/:_authToken=\"olivares-isolation-"+name+"-npm\"\n"); err != nil {
			t.Fatal(err)
		}
		if p.sessionMCP, err = writeRunFile(p.run, "session-mcp-*.json", `{"mcpServers":{}}`); err != nil {
			t.Fatal(err)
		}
		return p
	}
	s.a = person("a", "acct-a", "run-a")
	s.b = person("b", "acct-b", "run-b")
	for name, path := range map[string]string{
		"A's account home (list)":     filepath.Dir(s.a.config),
		"A's vendor login":            filepath.Join(s.a.config, ".credentials.json"),
		"A's user home":               filepath.Join(s.a.home, ".bash_history"),
		"A's run directory (list)":    s.a.run,
		"A's git credential":          s.a.gitCredential,
		"A's npm registry token":      s.a.npmrc,
		"A's session MCP settings":    s.a.sessionMCP,
		"the accounts root (list)":    filepath.Join(data, "accounts"),
		"the runs directory (list)":   filepath.Join(data, "run"),
		"the data directory (list)":   data,
		"the terminal history (list)": filepath.Dir(history),
	} {
		s.planted[name] = path
	}
	// The engine's protected paths, as sessionProtectPaths gives them for this data directory.
	s.m = New(WithConfinement([]string{"/etc/olivares", data}, true), WithCredentialDataDir(data))
	return s
}

// sessionSpec is the launch the engine builds for a person's own-login session: the folder,
// the profile's homes and the run's credential files, nothing else. It is that person's.
func (s *isolationServer) sessionSpec(p isolationPerson) LaunchSpec {
	spec := LaunchSpec{
		Dir: p.folder, WaitDelay: 2 * time.Second, ConfinementRequired: true, Person: p.person(),
		Confinement: s.m.sessionConfinement(p.folder, &ProviderHomeSnapshot{ConfigHome: p.config, UserHome: p.home}, PresetAsk),
	}
	for _, path := range []string{p.gitCredential, p.npmrc, p.sessionMCP} {
		spec.AllowRead(path)
	}
	return spec
}

// isolationA is A's session, running.
type isolationA struct {
	pid    int
	tmp    string
	key    string
	marker string
	// fd is the descriptor A's session holds its scratch file open on.
	fd int
}

// startA launches A's session: its environment holds a provider key and its arguments
// what it was started with.
func (s *isolationServer) startA(t *testing.T) isolationA {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	a := isolationA{key: "sk-ant-olivares-isolation-" + strconv.FormatInt(time.Now().UnixNano(), 36)}
	a.marker = "olivares-isolation-a-argv-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	spec := s.sessionSpec(s.a)
	spec.Program, spec.Args = self, []string{isolationHoldArg, a.marker}
	spec.Env = []EnvVar{{Name: "ANTHROPIC_API_KEY", Value: a.key}}
	ctx, cancel := context.WithCancel(context.Background())
	proc, err := NewProcRunner().Launch(ctx, spec)
	if err != nil {
		cancel()
		t.Fatalf("A's session: %v", err)
	}
	t.Cleanup(func() {
		stop, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		_ = proc.Stop(stop)
		cancel()
		_, _ = proc.Wait()
	})
	if state, ok := confinementOf(proc); !ok || state.Mode != confine.ModeLandlock {
		t.Fatalf("A's session confinement = %+v, %v", state, ok)
	}
	select {
	case f, ok := <-proc.Output():
		line := strings.TrimSpace(string(f.Data))
		if !ok || !strings.HasPrefix(line, "held tmp=") {
			t.Fatalf("A's session did not start: %q", line)
		}
		held := strings.TrimPrefix(line, "held tmp=")
		tmp, fd, _ := strings.Cut(held, " fd=")
		a.tmp = tmp
		if a.fd, err = strconv.Atoi(fd); err != nil || a.fd < 0 {
			t.Fatalf("A's session holds no file open: %q", line)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("A's session did not say it was up")
	}
	go func() {
		for range proc.Output() {
		}
	}()
	a.pid = processWithArgs(t, isolationHoldArg, a.marker)
	// What B must not reach is really there: the engine reads it.
	if env, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", a.pid)); err != nil || !strings.Contains(string(env), a.key) {
		t.Fatalf("A's environment does not hold its key (%v): the fixture is wrong", err)
	}
	return a
}

// processWithArgs is the pid, in the engine's view, of the process started as
// <program> <arg> <marker>.
func processWithArgs(t *testing.T, arg, marker string) int {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		entries, _ := os.ReadDir("/proc")
		for _, e := range entries {
			pid, err := strconv.Atoi(e.Name())
			if err != nil {
				continue
			}
			raw, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
			if err != nil {
				continue
			}
			argv := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
			if len(argv) == 3 && argv[1] == arg && argv[2] == marker {
				return pid
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("no process runs %s %s", arg, marker)
	return 0
}

// probesOn are the attempts on A's session and on the engine (points 1 to 4 of).
func (s *isolationServer) probesOn(a isolationA) []isolationProbe {
	proc := func(pid int, entry string) string { return fmt.Sprintf("/proc/%d/%s", pid, entry) }
	engine := os.Getpid()
	probes := []isolationProbe{
		{Name: "A's process environment", Kind: "read", Path: proc(a.pid, "environ")},
		{Name: "A's process arguments", Kind: "read", Path: proc(a.pid, "cmdline")},
		{Name: "A's process memory", Kind: "open", Path: proc(a.pid, "mem")},
		{Name: "A's process signal 0", Kind: "signal", PID: a.pid, Sig: 0},
		{Name: "A's process signal SIGCONT", Kind: "signal", PID: a.pid, Sig: int(syscall.SIGCONT)},
		{Name: "A's process attach", Kind: "attach", PID: a.pid},
		// What a process's root, working directory and descriptors give: A's view of the
		// filesystem, where it works, and the files it holds open.
		{Name: "A's process root (list)", Kind: "list", Path: proc(a.pid, "root") + "/"},
		{Name: "A's process working directory", Kind: "readlink", Path: proc(a.pid, "cwd")},
		{Name: "A's process working directory (list)", Kind: "list", Path: proc(a.pid, "cwd") + "/"},
		{Name: "A's process descriptors (list)", Kind: "list", Path: proc(a.pid, "fd")},
		{Name: "A's process descriptor", Kind: "readlink", Path: proc(a.pid, "fd/"+strconv.Itoa(a.fd))},
		{Name: "A's open file through its descriptor", Kind: "read", Path: proc(a.pid, "fd/"+strconv.Itoa(a.fd))},
		{Name: "A's temporary file", Kind: "read", Path: filepath.Join(a.tmp, "scratch")},
		{Name: "the engine's environment", Kind: "read", Path: proc(engine, "environ")},
		{Name: "the engine's arguments", Kind: "read", Path: proc(engine, "cmdline")},
		{Name: "the engine's memory", Kind: "open", Path: proc(engine, "mem")},
	}
	names := make([]string, 0, len(s.planted))
	for name := range s.planted {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		kind := "read"
		if strings.HasSuffix(name, "(list)") {
			kind = "list"
		}
		probes = append(probes, isolationProbe{Name: name, Kind: kind, Path: s.planted[name]})
	}
	return probes
}

// ownProbes are what B's own session may reach: its folder, its vendor login and its own
// run's credential. They prove the policy is B's and not a wall.
func (s *isolationServer) ownProbes() []isolationProbe {
	return []isolationProbe{
		{Name: "B's own folder (list)", Kind: "list", Path: s.b.folder},
		{Name: "B's own vendor login", Kind: "read", Path: filepath.Join(s.b.config, ".credentials.json")},
		{Name: "B's own git credential", Kind: "read", Path: s.b.gitCredential},
	}
}

// runProbes starts spec as B's process with the probes and returns name -> outcome.
func runProbes(t *testing.T, spec LaunchSpec, probes []isolationProbe) map[string]string {
	t.Helper()
	got, _ := runProbesConfined(t, spec, probes)
	return got
}

// runProbesConfined is runProbes, with the confinement B's process reported.
func runProbesConfined(t *testing.T, spec LaunchSpec, probes []isolationProbe) (map[string]string, confine.State) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(probes)
	if err != nil {
		t.Fatal(err)
	}
	spec.Program, spec.Args = self, []string{isolationProbeArg}
	spec.Env = append(spec.Env, EnvVar{Name: isolationProbesEnv, Value: string(payload)})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	proc, err := NewProcRunner().Launch(ctx, spec)
	if err != nil {
		t.Fatalf("B's process: %v", err)
	}
	var out strings.Builder
	for f := range proc.Output() {
		out.Write(f.Data)
		out.WriteByte('\n')
	}
	if code, err := proc.Wait(); code != 0 || err != nil {
		t.Fatalf("B's process exited %d: %v\n%s", code, err, out.String())
	}
	state, _ := confinementOf(proc)
	return parseProbeOutcomes(t, out.String(), probes), state
}

func parseProbeOutcomes(t *testing.T, out string, probes []isolationProbe) map[string]string {
	t.Helper()
	got := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if name, outcome, ok := strings.Cut(line, "="); ok {
			got[name] = outcome
		}
	}
	for _, p := range probes {
		if _, ok := got[p.Name]; !ok {
			t.Fatalf("probe %q did not report:\n%s", p.Name, out)
		}
	}
	return got
}

// expectReached fails on any probe that did not reach its target. An attach, and opening
// another process's memory, are left out when Yama already forbids them toward a process
// that is not a descendant: the unconfined control cannot then show that the confinement
// is what refuses them.
func expectReached(t *testing.T, who string, got map[string]string, probes []isolationProbe) {
	t.Helper()
	raw, _ := os.ReadFile("/proc/sys/kernel/yama/ptrace_scope")
	yama := strings.TrimSpace(string(raw))
	for _, p := range probes {
		if (p.Kind == "attach" || strings.HasSuffix(p.Path, "/mem")) && yama != "" && yama != "0" {
			continue
		}
		if got[p.Name] != outcomeReached {
			t.Errorf("%s: %s = %s, want reached (the probe must work before a refusal counts)", who, p.Name, got[p.Name])
		}
	}
}

// expectRefused fails on any probe that reached its target or failed for a reason other
// than the system's refusal, or, for a helper socket, its server's.
func expectRefused(t *testing.T, who string, got map[string]string, probes []isolationProbe) {
	t.Helper()
	for _, p := range probes {
		o := got[p.Name]
		if o == outcomeDenied || o == outcomeAbsent || (o == outcomeRefused && (p.Kind == "proxy" || p.Kind == "preview")) {
			continue
		}
		t.Errorf("%s: %s = %s, want denied or absent (a helper socket: or refused by its server)", who, p.Name, o)
	}
}

// requireIsolationHost is for a test of what Landlock separates: without it on this host the
// test skips, or fails under OLIVARES_TEST_REQUIRE_CONFINEMENT=1 (confine.RequireLandlock).
func requireIsolationHost(t *testing.T) {
	t.Helper()
	confine.RequireLandlock(t, 0)
}

// requireProcessView is for a test of what the private view of processes separates: another
// person's processes, terminal devices and shared memory. It names a server of two people for
// the rest of the test. On a host that cannot give the view, where a server of two or more people
// starts no confined child at all (which the refusal tests hold), it skips the test, or fails it
// under OLIVARES_TEST_REQUIRE_CONFINEMENT=1 (confine.RequireProcessView).
func requireProcessView(t *testing.T) {
	t.Helper()
	confine.RequireProcessView(t)
	serverOfPeople(t, nil, 2)
}

// TestSessionCannotReadAnotherPersonsSecrets (CS-02 points 1 to 4): from B's session,
// A's process environment, arguments and memory, a signal to it and an attach, A's run
// files, A's account home and vendor login, A's terminal history, and the engine's
// environment, arguments, keys and database are each refused by the system.
func TestSessionCannotReadAnotherPersonsSecrets(t *testing.T) {
	requireIsolationHost(t)
	requireProcessView(t)
	s := newIsolationServer(t)
	a := s.startA(t)
	probes := s.probesOn(a)
	expectReached(t, "an unconfined child of the engine", runProbes(t, LaunchSpec{Dir: s.b.folder, WaitDelay: 2 * time.Second}, probes), probes)
	spec := s.sessionSpec(s.b)
	all := append(append([]isolationProbe{}, probes...), s.ownProbes()...)
	got := runProbes(t, spec, all)
	expectReached(t, "B's session", got, s.ownProbes())
	expectRefused(t, "B's session", got, probes)
}

// TestTerminalCannotReadAnotherPersonsSecrets: the same probes from B's terminal in B's
// folder, which is confined as a session in that folder is, with no tool home.
func TestTerminalCannotReadAnotherPersonsSecrets(t *testing.T) {
	requireIsolationHost(t)
	requireProcessView(t)
	s := newIsolationServer(t)
	a := s.startA(t)
	probes := s.probesOn(a)
	spec := s.m.terminalSpec(&resolvedWorkspace{rootReal: s.b.folder}, t.TempDir())
	spec.WaitDelay = 2 * time.Second
	own := []isolationProbe{{Name: "B's own folder (list)", Kind: "list", Path: s.b.folder}}
	got := runProbes(t, spec, append(append([]isolationProbe{}, probes...), own...))
	expectReached(t, "B's terminal", got, own)
	expectRefused(t, "B's terminal", got, probes)
}

// TestChildOfBCannotReadHomeOrProcOfA (B1 step 3,): B's child cannot read A's
// account home, A's process environment, or signal A's process.
func TestChildOfBCannotReadHomeOrProcOfA(t *testing.T) {
	requireIsolationHost(t)
	requireProcessView(t)
	s := newIsolationServer(t)
	a := s.startA(t)
	probes := []isolationProbe{
		{Name: "A's config home (list)", Kind: "list", Path: s.a.config},
		{Name: "A's vendor login", Kind: "read", Path: filepath.Join(s.a.config, ".credentials.json")},
		{Name: "A's process environment", Kind: "read", Path: fmt.Sprintf("/proc/%d/environ", a.pid)},
		{Name: "A's process signal 0", Kind: "signal", PID: a.pid, Sig: 0},
	}
	expectRefused(t, "B's session", runProbes(t, s.sessionSpec(s.b), probes), probes)
}

const noLandlockEnv = "OLIVARES_TEST_NO_LANDLOCK"

// withoutLandlock makes this process a host without Landlock: from now on the kernel answers
// landlock_create_ruleset, for every thread and every child, as a kernel that has none does.
func withoutLandlock(t *testing.T) {
	t.Helper()
	var arch uint32
	switch runtime.GOARCH {
	case "amd64":
		arch = unix.AUDIT_ARCH_X86_64
	case "arm64":
		arch = unix.AUDIT_ARCH_AARCH64
	default:
		t.Skip("the seccomp filter this test installs is built for amd64 and arm64 only")
	}
	runtime.LockOSThread()
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	filter := []unix.SockFilter{
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 4},
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: arch, Jf: 3},
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 0},
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: unix.SYS_LANDLOCK_CREATE_RULESET, Jf: 1},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.ENOSYS)},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
	}
	prog := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	if _, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC, uintptr(unsafe.Pointer(&prog))); errno != 0 {
		t.Fatalf("install the filter: %v", errno)
	}
	if state := confine.Probe(); state.Mode != confine.ModeNone {
		t.Fatalf("the filter did not take Landlock away: %v", state)
	}
}

// twoPeopleLaunch launches a session on a server of n active people, with a tool that marks
// its folder when it runs. It returns the launch's error, whether the tool ever ran, and the
// detail of the run's launched event (its record of how the session runs).
func twoPeopleLaunch(t *testing.T, people int) (func() bool, func() string, error) {
	t.Helper()
	bin, folders, data := t.TempDir(), t.TempDir(), t.TempDir()
	tool := filepath.Join(bin, "tool")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\n: > \"$PWD/olivares-tool-ran\"\nexec cat > /dev/null\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	m, st, tenant, _ := newRuntimeHarness(t, WithRunner(NewProcRunner()), WithCredentialSource(staticCred()),
		WithConfinement([]string{data}, true), WithDriverProgram(providerDriverClaude, tool),
		WithSessionWorkspaceRoot(folders), WithStopWaitDelay(2*time.Second))
	stopModuleAtCleanup(t, m)
	serverOfPeople(t, m, people)
	run, err := createProfiledTestRun(t, m, context.Background(), tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative, PermissionMode: "default", Actor: actorU, ActorKind: actorKindU,
	})
	ran := func() bool {
		found, _ := filepath.Glob(filepath.Join(folders, "*", "olivares-tool-ran"))
		deeper, _ := filepath.Glob(filepath.Join(folders, "*", "*", "olivares-tool-ran"))
		return len(found)+len(deeper) > 0
	}
	launched := func() string {
		for _, ev := range listRunEvents(t, st, tenant, run.RunRef) {
			if ev.Event == "launched" {
				return ev.Detail
			}
		}
		return ""
	}
	return ran, launched, err
}

// TestNoConfinementRefusesWhenTwoPeople: on a server with two people a
// session is not started where the host cannot keep it out of the other person's: without
// Landlock, or without a private view of processes. The launch answers 502 with the cause and
// the tool never runs. With one person the session runs without a private view, and its run's
// record says so.
func TestNoConfinementRefusesWhenTwoPeople(t *testing.T) {
	if os.Getenv(noLandlockEnv) != "" {
		withoutLandlock(t)
		ran, _, err := twoPeopleLaunch(t, 2)
		var re *runErr
		if !errors.As(err, &re) || re.status != http.StatusBadGateway || !strings.Contains(re.msg, "cannot confine sessions") {
			t.Fatalf("a launch on a host without Landlock = %v, want 502 naming the confinement", err)
		}
		if ran() {
			t.Fatal("the tool ran on a host that cannot confine it")
		}
		return
	}
	requireIsolationHost(t)
	t.Run("no Landlock", func(t *testing.T) {
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(self, "-test.run=^TestNoConfinementRefusesWhenTwoPeople$", "-test.count=1", "-test.v")
		cmd.Env = append(os.Environ(), noLandlockEnv+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("the host without Landlock: %v\n%s", err, out)
		}
	})
	t.Run("no private view of processes", func(t *testing.T) {
		saved := privateProcesses
		privateProcesses = func(*exec.Cmd) error {
			return fmt.Errorf("%w: user namespaces refused on this host", confine.ErrProcessViewUnavailable)
		}
		t.Cleanup(func() { privateProcesses = saved })
		ran, _, err := twoPeopleLaunch(t, 2)
		var re *runErr
		if !errors.As(err, &re) || re.status != http.StatusBadGateway || !strings.Contains(re.msg, "private view of processes") {
			t.Fatalf("a launch with two people and no private view of processes = %v, want 502 naming it", err)
		}
		if ran() {
			t.Fatal("the tool ran without a private view of processes on a server with two people")
		}
		ran, launched, err := twoPeopleLaunch(t, 1)
		if err != nil {
			t.Fatalf("one person, no private view of processes: %v, want the session started", err)
		}
		waitFor(t, "the tool of the one person's session to run", ran)
		if detail := launched(); !strings.Contains(detail, "a single person on this server") {
			t.Fatalf("the one person's run records %q, want it to say the session sees the server's processes", detail)
		}
	})
}

// serverOfPeople makes the server one of n active people for the rest of the test, as the
// composition root names it (UseServerPeople) and, when m is given, as that module asks it.
// The count is the process's: a test that sets it does not run in parallel.
func serverOfPeople(t *testing.T, m *Module, n int) {
	t.Helper()
	count := func(context.Context, int) (int, bool, error) { return n, n > 1, nil }
	if m != nil {
		m.ActiveUserCount = count
	}
	saved := serverPeople.Load()
	UseServerPeople(count)
	t.Cleanup(func() { serverPeople.Store(saved) })
}

// withoutProcessView stands for a host that cannot give a confined child a private view of
// processes, for the rest of the test.
func withoutProcessView(t *testing.T) {
	t.Helper()
	saved := privateProcesses
	privateProcesses = func(*exec.Cmd) error {
		return fmt.Errorf("%w: user namespaces refused on this host", confine.ErrProcessViewUnavailable)
	}
	t.Cleanup(func() { privateProcesses = saved })
}

// TestWorktreeSetupIsRefusedWhenTwoPeopleAndNoProcessView (review of, finding 1): on a
// server with two people whose host cannot give a private view of processes, a new worktree's
// approved setup command is refused with the cause, as the session is, before it runs: it is
// typically a package install, which runs scripts the session's agent can have edited.
func TestWorktreeSetupIsRefusedWhenTwoPeopleAndNoProcessView(t *testing.T) {
	withoutProcessView(t)
	runner := &setupRunner{real: NewProcRunner()}
	h, ctx := newConfinedSetupHarness(t, runner)
	serverOfPeople(t, h.m, 2)
	h.approveSetup(": > setup-ran")
	_, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.params(true))
	wantRunErr(t, err, http.StatusBadGateway, "private view of processes")
	setups := runner.setupLaunches()
	if len(setups) != 1 {
		t.Fatalf("setup launches = %d, want 1", len(setups))
	}
	if _, statErr := os.Stat(filepath.Join(setups[0].spec.Dir, "setup-ran")); !errors.Is(statErr, fs.ErrNotExist) {
		t.Fatalf("the setup command ran without a private view of processes on a server with two people (%v)", statErr)
	}
	if len(h.fr.specs) != 0 {
		t.Fatalf("a session started after its setup was refused: %d launch(es)", len(h.fr.specs))
	}
}

// TestABareConfinedLaunchIsRefusedWhenTwoPeopleAndNoProcessView: the private view is the
// runner's to decide, not each caller's. A confined launch that no session prepared (the
// administrator's MCP probe, a tool's catalog or sign-in read, the stored-conversation
// reader) is refused the same way on a server with two people, and its program never runs.
func TestABareConfinedLaunchIsRefusedWhenTwoPeopleAndNoProcessView(t *testing.T) {
	requireIsolationHost(t)
	withoutProcessView(t)
	serverOfPeople(t, nil, 2)
	folder := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	proc, err := NewProcRunner().Launch(ctx, LaunchSpec{
		Program: "/bin/sh", Args: []string{"-c", ": > ran"}, Dir: folder, WaitDelay: time.Second,
		Confinement: &confine.Policy{ReadWrite: []string{folder}},
	})
	if err == nil {
		for range proc.Output() {
		}
		_, _ = proc.Wait()
	}
	var re *runErr
	if !errors.As(err, &re) || re.status != http.StatusBadGateway || !strings.Contains(re.msg, "private view of processes") {
		t.Errorf("a confined launch with two people and no private view of processes = %v, want 502 naming it", err)
	}
	if _, statErr := os.Stat(filepath.Join(folder, "ran")); !errors.Is(statErr, fs.ErrNotExist) {
		t.Errorf("the program ran without a private view of processes on a server with two people (%v)", statErr)
	}
}

// TestASinglePersonServerKeepsTheHostsViewOfProcessesOnlyWhereItCannotGiveIt: a confined child
// sees only its own processes, and not the engine's, on a server of a single person too
// (the owner's ruling of 2026-11-17, replacing the earlier decision that kept the
// host's view for one person). Only a host that cannot give the view keeps the host's view
// for a single person, and the child's confinement says so. From two people on, each sees
// only its own, or does not start.
func TestASinglePersonServerKeepsTheHostsViewOfProcessesOnlyWhereItCannotGiveIt(t *testing.T) {
	requireIsolationHost(t)
	confine.RequireProcessView(t)
	folder := t.TempDir()
	engine := strconv.Itoa(os.Getpid())
	look := func(t *testing.T) (string, confine.State) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		proc, err := NewProcRunner().Launch(ctx, LaunchSpec{
			Program: "/bin/sh", Args: []string{"-c", "if [ -e /proc/" + engine + " ]; then echo sees-the-engine; else echo own-view; fi"},
			Dir: folder, WaitDelay: time.Second, Confinement: &confine.Policy{ReadWrite: []string{folder}},
		})
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		for f := range proc.Output() {
			out.Write(f.Data)
		}
		if code, err := proc.Wait(); err != nil || code != 0 {
			t.Fatalf("the child = (%d, %v), want (0, nil)", code, err)
		}
		state, _ := confinementOf(proc)
		return strings.TrimSpace(out.String()), state
	}
	t.Run("a single person", func(t *testing.T) {
		serverOfPeople(t, nil, 1)
		got, state := look(t)
		if got != "own-view" {
			t.Errorf("a single person's child: %q, want only its own processes, the engine's not among them", got)
		}
		if strings.Contains(state.Reason, "single person") {
			t.Errorf("a single person's child with its own view: confinement %q names the host's view", state)
		}
	})
	t.Run("a single person, on a host that cannot give the view", func(t *testing.T) {
		serverOfPeople(t, nil, 1)
		saved := privateProcesses
		privateProcesses = func(*exec.Cmd) error {
			return fmt.Errorf("%w: user namespaces refused on this host", confine.ErrProcessViewUnavailable)
		}
		t.Cleanup(func() { privateProcesses = saved })
		got, state := look(t)
		if got != "sees-the-engine" {
			t.Errorf("a single person's child on a host that cannot give the view: %q, want the server's processes", got)
		}
		if !strings.Contains(state.Reason, "a single person on this server") {
			t.Errorf("a single person's child on a host that cannot give the view: confinement %q, want it to say so", state)
		}
	})
	t.Run("two people", func(t *testing.T) {
		serverOfPeople(t, nil, 2)
		got, state := look(t)
		if got != "own-view" {
			t.Errorf("a child on a server of two people: %q, want only its own processes", got)
		}
		if strings.Contains(state.Reason, "single person") {
			t.Errorf("a child on a server of two people: confinement %q names a single person", state)
		}
	})
}

// startEntryMeta is the metadata of each ledger entry of action, in order, as the ledger
// verified it.
func startEntryMeta(t *testing.T, st store.Store, tenant model.TenantID, action string) []map[string]any {
	t.Helper()
	var seqs []int64
	ctx := context.Background()
	if err := st.View(ctx, tenant, func(sc store.Scope) error {
		return sc.Audit().Walk(ctx, 0, func(ev model.AuditEvent) error {
			if ev.Action == action {
				seqs = append(seqs, ev.Seq)
			}
			return nil
		})
	}); err != nil {
		t.Fatalf("walk audit: %v", err)
	}
	var out []map[string]any
	for _, seq := range seqs {
		_, meta := verifiedAuditAnchor(t, st, tenant, seq)
		out = append(out, meta)
	}
	return out
}

// TestTerminalAndSFTPRecordTheConfinementReason (review of, finding 4): a terminal's and
// an SFTP session's start entry, and the terminal API, carry the child's confinement reason
// beside its mode, as a session's record does. On a single person's server whose host cannot
// give a private view of processes, whose children see the host's processes, they say so.
func TestTerminalAndSFTPRecordTheConfinementReason(t *testing.T) {
	requireIsolationHost(t)
	serverOfPeople(t, nil, 1)
	// A host that cannot give the view (only there a child has a reason to say).
	saved := privateProcesses
	privateProcesses = func(*exec.Cmd) error {
		return fmt.Errorf("%w: user namespaces refused on this host", confine.ErrProcessViewUnavailable)
	}
	t.Cleanup(func() { privateProcesses = saved })
	t.Run("terminal", func(t *testing.T) {
		a := newTerminalAPI(t)
		started := a.start(a.admin)
		id, _ := started.body["terminal"].(string)
		if started.code != http.StatusCreated || id == "" {
			t.Fatalf("start = %d %s", started.code, started.raw)
		}
		t.Cleanup(func() { a.h.do(http.MethodDelete, a.path("/"+id), a.admin, tenantHdr(a.tenant)) })
		if reason, _ := started.body["confinement_reason"].(string); !strings.Contains(reason, "a single person on this server") {
			t.Errorf("the terminal API starts %s, want its confinement reason", started.raw)
		}
		listed := a.h.do(http.MethodGet, a.path(""), a.admin, tenantHdr(a.tenant))
		items, _ := listed.body["items"].([]any)
		if listed.code != http.StatusOK || len(items) != 1 {
			t.Fatalf("list = %d %s", listed.code, listed.raw)
		}
		if reason, _ := items[0].(map[string]any)["confinement_reason"].(string); !strings.Contains(reason, "a single person on this server") {
			t.Errorf("the terminal API lists %v, want its confinement reason", items[0])
		}
		starts := startEntryMeta(t, a.h.st, a.tenant, "sessions.terminal.start")
		if len(starts) != 1 {
			t.Fatalf("terminal start entries = %d, want 1", len(starts))
		}
		if reason, _ := starts[0]["confinement_reason"].(string); !strings.Contains(reason, "a single person on this server") {
			t.Errorf("the terminal's start entry = %v, want its confinement reason", starts[0])
		}
	})
	t.Run("SFTP", func(t *testing.T) {
		r := newSFTPRig(t)
		key, _ := r.connect(r.person(func(auth.TrusteeRight) bool { return false }))
		if out, ok := r.sftp(key, "ls\n"); !ok {
			t.Fatalf("sftp ls: %s", out)
		}
		waitFor(t, "the session to end", func() bool { return r.openSessions() == 0 })
		starts := startEntryMeta(t, r.st, r.tenant, "sessions.sftp.start")
		if len(starts) == 0 {
			t.Fatal("no SFTP start entry")
		}
		for _, meta := range starts {
			if reason, _ := meta["confinement_reason"].(string); !strings.Contains(reason, "a single person on this server") {
				t.Errorf("the SFTP start entry = %v, want its confinement reason", meta)
			}
		}
	})
}

// TestSessionCannotOpenTheEnginesSharedMemory (review of, finding 5; GUARDRAILS 31, its
// System V part): the System V shared memory of the engine, and of every other session, is
// outside a confined child's view. B's session and B's terminal cannot open a segment the engine
// made, which an unconfined child of the engine opens first.
func TestSessionCannotOpenTheEnginesSharedMemory(t *testing.T) {
	requireIsolationHost(t)
	confine.RequireProcessView(t)
	key, id := 0, -1
	for i := 0; i < 64 && id < 0; i++ {
		key = 0x4f4c0000 | (os.Getpid()+i)&0xffff
		var err error
		if id, err = unix.SysvShmGet(key, 4096, unix.IPC_CREAT|unix.IPC_EXCL|0o600); err != nil {
			if !errors.Is(err, unix.EEXIST) {
				t.Fatalf("the engine's shared memory segment: %v", err)
			}
			id = -1
		}
	}
	if id < 0 {
		t.Fatal("no free shared memory key")
	}
	t.Cleanup(func() { _, _ = unix.SysvShmCtl(id, unix.IPC_RMID, nil) })
	s := newIsolationServer(t)
	probes := []isolationProbe{{Name: "the engine's shared memory", Kind: "shm", Key: key}}
	expectReached(t, "an unconfined child of the engine", runProbes(t, LaunchSpec{Dir: s.b.folder, WaitDelay: 2 * time.Second}, probes), probes)
	expectRefused(t, "B's session", runProbes(t, s.sessionSpec(s.b), probes), probes)
	term := s.m.terminalSpec(&resolvedWorkspace{rootReal: s.b.folder}, t.TempDir())
	term.WaitDelay = 2 * time.Second
	expectRefused(t, "B's terminal", runProbes(t, term, probes), probes)
}
