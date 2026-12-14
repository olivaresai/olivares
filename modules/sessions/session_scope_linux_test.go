// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

const ceilingMemoryHogArg = "fixture-ceiling-memory-hog"

var ceilingMemoryHogSink [][]byte

func init() {
	if len(os.Args) > 1 && os.Args[1] == ceilingMemoryHogArg {
		os.Exit(runCeilingMemoryHog())
	}
}

// runCeilingMemoryHog prints its cgroup and commits anonymous memory in 1 MiB
// increments up to targetMiB so the kernel's cgroup memory ceiling kills it.
func runCeilingMemoryHog() int {
	targetMiB := 896
	if len(os.Args) > 2 {
		if n, err := strconv.Atoi(os.Args[2]); err == nil && n > 0 {
			targetMiB = n
		}
	}
	debug.SetGCPercent(-1)
	fmt.Printf("ready cgroup=%s\n", readProcCgroup())
	const chunkBytes = 1 << 20
	for i := 0; i < targetMiB; i++ {
		buf := make([]byte, chunkBytes)
		for p := 0; p < len(buf); p += 4096 {
			buf[p] = byte(i ^ (p >> 12))
		}
		ceilingMemoryHogSink = append(ceilingMemoryHogSink, buf)
	}
	fmt.Printf("survived_mib=%d\n", len(ceilingMemoryHogSink))
	return 0
}

func readProcCgroup() string {
	raw, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return "unknown"
	}
	return strings.ReplaceAll(strings.TrimSpace(string(raw)), "\n", "|")
}

// The scope runs the program unchanged: its environment gains and loses nothing,
// and the ceilings reach systemd-run in its own grammar. A host that cannot make
// the scope keeps the command as it was and says why.
func TestSessionScopeKeepsTheProgramsEnvironment(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	// A stand-in for systemd-run: it records its arguments, adds what a scope adds to
	// the environment, and runs the command after "--" the way --scope does.
	stub := "#!/bin/sh\nd=$(dirname \"$0\")\necho \"$*\" >> \"$d/calls\"\nenv >> \"$d/seen\"\n[ ! -s \"$d/fail\" ] || { cat \"$d/fail\" >&2; exit 1; }\n" +
		"while [ \"$1\" != -- ]; do shift; done; shift\nINVOCATION_ID=scope exec \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "systemd-run"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("XDG_RUNTIME_DIR", runtimeDirWithBus(t))
	show := `printf '%s|%s|%s' "${XDG_RUNTIME_DIR-unset}" "${INVOCATION_ID-unset}" "${LD_LIBRARY_PATH-unset}"`
	run := func(env ...string) (string, *exec.Cmd, string) {
		cmd := exec.Command("/bin/sh", "-c", show)
		cmd.Env = append([]string{"PATH=" + os.Getenv("PATH")}, env...)
		note := applySessionScope(cmd, "1G", "512", true)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("the wrapped program: %v\nargv %q\noutput %s", err, cmd.Args, out)
		}
		return string(out), cmd, note
	}

	if got, _, note := run(); got != "unset|unset|unset" || note != "" {
		t.Fatalf("a program without XDG_RUNTIME_DIR saw %q (note %q), want unset|unset|unset", got, note)
	}
	if got, _, _ := run("XDG_RUNTIME_DIR=/run/private", "LD_LIBRARY_PATH=/opt/lib"); got != "/run/private|unset|/opt/lib" {
		t.Fatalf("a program with its own XDG_RUNTIME_DIR and LD_LIBRARY_PATH saw %q", got)
	}
	// The stages before the session's confinement run without what steers them.
	if seen, err := os.ReadFile(filepath.Join(dir, "seen")); err != nil || strings.Contains(string(seen), "LD_LIBRARY_PATH") {
		t.Fatalf("systemd-run ran with the session's LD_LIBRARY_PATH: %q (%v)", seen, err)
	}
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--scope", "MemoryMax=1G", "MemorySwapMax=0", "TasksMax=512"} {
		if !strings.Contains(string(calls), want) {
			t.Fatalf("systemd-run was called with %q, want %q", calls, want)
		}
	}
	if user := os.Geteuid() != 0; user != strings.Contains(string(calls), "--user") {
		t.Fatalf("--user is for a person's engine, not root's: euid %d, calls %q", os.Geteuid(), calls)
	}

	if err := os.WriteFile(filepath.Join(dir, "fail"), []byte("Failed to connect to user scope bus\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, cmd, note := run()
	if cmd.Path != "/bin/sh" || got != "unset|unset|unset" || !strings.Contains(note, "Failed to connect to user scope bus") {
		t.Fatalf("a host that cannot make the scope: path %q, output %q, note %q", cmd.Path, got, note)
	}
}

// The chain that asks the user manager for a scope starts in the engine's own SELinux domain, the probe and the launch
// alike: under the Olivares policy a plain exec of systemd-run enters the engine's command domain, where its MCP stdio
// servers run and which may not reach the manager, and a domain change on the way to the guard would have the kernel
// check every descriptor the engine hands the session again (D3 of the 1.0.0-rc.6 real use: every session ran without
// its ceilings on SELinux hosts). systemd-run runs the scope's environment stage, the engine's own program, which runs
// the program with its environment and descriptors. A command without a scope starts plainly.
func TestSessionScopeChainKeepsTheEnginesDomainAndDescriptors(t *testing.T) {
	dir := t.TempDir()
	stub := "#!/bin/sh\nwhile [ \"$1\" != -- ]; do shift; done; shift\nINVOCATION_ID=scope exec \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "systemd-run"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("XDG_RUNTIME_DIR", runtimeDirWithBus(t))
	var named []string
	was := startInDomain
	startInDomain = func(cmd *exec.Cmd, domain string) error {
		named = append(named, domain)
		return was(cmd, domain)
	}
	t.Cleanup(func() { startInDomain = was })

	// The program reads a descriptor the engine handed it (fd 3) and prints its environment's scope markers.
	held, err := os.CreateTemp(t.TempDir(), "held")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := held.WriteString("held-descriptor"); err != nil {
		t.Fatal(err)
	}
	if _, err := held.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", "-c", `printf '%s|%s|' "${INVOCATION_ID-unset}" "${XDG_RUNTIME_DIR-unset}"; cat <&3`)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	cmd.ExtraFiles = []*os.File{held}
	reason, scoped := applySessionScopeState(cmd, "1G", "512", true)
	if reason != "" || !scoped {
		t.Fatalf("the scope did not apply: reason %q, scoped %v", reason, scoped)
	}
	if !reflect.DeepEqual(named, []string{confine.EngineDomain}) {
		t.Fatalf("the probe named %q, want only %q", named, confine.EngineDomain)
	}
	if !strings.HasSuffix(cmd.Path, "/systemd-run") || !slices.Contains(cmd.Args, scopeEnvArg) || slices.Contains(cmd.Args, "env") {
		t.Fatalf("the chain is not systemd-run then the environment stage: path %q, argv %q", cmd.Path, cmd.Args)
	}
	var out strings.Builder
	cmd.Stdout = &out
	if err := startSession(cmd, scoped); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("the scoped program: %v (argv %q)", err, cmd.Args)
	}
	if got := out.String(); got != "unset|unset|held-descriptor" {
		t.Fatalf("the program saw %q, want unset|unset|held-descriptor", got)
	}
	if !reflect.DeepEqual(named, []string{confine.EngineDomain, confine.EngineDomain}) {
		t.Fatalf("the launch named %q, want %q twice", named, confine.EngineDomain)
	}

	plain := exec.Command("/bin/true")
	if reason, scoped := applySessionScopeState(plain, "", "", true); reason != "" || scoped {
		t.Fatalf("a launch without ceilings: reason %q, scoped %v", reason, scoped)
	}
	if err := startSession(plain, false); err != nil {
		t.Fatal(err)
	}
	if err := plain.Wait(); err != nil {
		t.Fatal(err)
	}
	if len(named) != 2 {
		t.Fatalf("a command without a scope named a domain: %q", named)
	}
}

// The environment stage refuses what it cannot read, and runs nothing then.
func TestScopeEnvStageRefusesAMalformedChain(t *testing.T) {
	for _, args := range [][]string{
		{scopeEnvArg, "not-an-assignment", "--", "/bin/true"},
		{scopeEnvArg, "-u", "X"},
		{scopeEnvArg, "--", "relative/program"},
		{scopeEnvArg, "=value", "--", "/bin/true"},
	} {
		if code := runScopeEnv(args); code != 126 {
			t.Errorf("runScopeEnv(%q) = %d, want 126", args, code)
		}
	}
}

// A confined session must not reach the user manager that makes its scope: the
// manager's bus socket sits in the engine user's runtime directory, Landlock does
// not govern connect() to a pathname socket, and a unit started through it would
// run outside the session's confinement. The session sees an empty directory there.
func TestConfinedSessionInAScopeCannotSeeTheRuntimeDirectory(t *testing.T) {
	confine.RequireLandlock(t, 0)
	requireSessionMounts(t)
	bin := t.TempDir()
	stub := "#!/bin/sh\nwhile [ \"$1\" != -- ]; do shift; done; shift\nexec \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "systemd-run"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	runtimeDir := runtimeDirWithBus(t)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	folder, data := t.TempDir(), t.TempDir()
	m := New(WithConfinement([]string{data}, true))
	proc, err := NewProcRunner().Launch(t.Context(), LaunchSpec{
		Program: "/bin/sh", Args: []string{"-c", `if [ -e "$1/bus" ]; then echo bus=visible; else echo bus=hidden; fi`, "sh", runtimeDir},
		Dir:         folder,
		Confinement: m.sessionConfinement(folder, nil, PresetAsk), ConfinementRequired: true, WaitDelay: time.Second,
		MemoryMax: "1G", TasksMax: "512",
	})
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for frame := range proc.Output() {
		out.Write(frame.Data)
		out.WriteByte('\n')
	}
	if code, err := proc.Wait(); code != 0 || err != nil {
		t.Fatalf("the session: exit=%d err=%v\n%s", code, err, out.String())
	}
	if got := strings.TrimSpace(out.String()); got != "bus=hidden" {
		t.Fatalf("the session saw %q: its scope's bus socket is reachable from the confined session", got)
	}
}

// runtimeDirWithBus is a stand-in for the engine user's runtime directory with a user
// manager: a directory that holds a bus.
func runtimeDirWithBus(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bus"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// The user bus is the account's, not the launch's: a child that gets no scope (a
// person's terminal here; a setup command, an MCP server, a tool read and the Git
// runs are built the same way) must not reach it either. Withholding the scope does not
// take the bus away.
func TestConfinedTerminalCannotSeeTheUserBus(t *testing.T) {
	confine.RequireLandlock(t, 0)
	requireSessionMounts(t)
	runtimeDir := runtimeDirWithBus(t)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	folder, data := t.TempDir(), t.TempDir()
	m := New(WithConfinement([]string{data}, true))
	spec := m.terminalSpec(&resolvedWorkspace{rootReal: folder}, t.TempDir())
	spec.Program, spec.Args = "/bin/sh", []string{"-c", `if [ -e "$1/bus" ]; then echo bus=visible; else echo bus=hidden; fi`, "sh", runtimeDir}
	cmd, env, _, release, err := (&procRunner{}).command(t.Context(), &spec)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	cmd.Dir, cmd.Env = folder, sanitizedEnv(spec.EnvAllow, env)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the terminal's shell: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "bus=hidden" {
		t.Fatalf("the shell saw %q: the user bus is reachable from a confined terminal", got)
	}
}

// The D-Bus bus is not the user manager's only door: `systemd-run --user` without --wait
// and `systemctl --user` connect to <runtime dir>/systemd/private and need no bus. A host
// without the D-Bus user session (a minimal Debian image) has a user manager, after
// `loginctl enable-linger`, and no bus socket. The child must not see that socket either.
func TestConfinedTerminalCannotSeeTheUserManagersPrivateSocket(t *testing.T) {
	confine.RequireLandlock(t, 0)
	requireSessionMounts(t)
	runtimeDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(runtimeDir, "systemd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtimeDir, "systemd", "private"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	folder, data := t.TempDir(), t.TempDir()
	m := New(WithConfinement([]string{data}, true))
	spec := m.terminalSpec(&resolvedWorkspace{rootReal: folder}, t.TempDir())
	spec.Program, spec.Args = "/bin/sh", []string{"-c", `if [ -e "$1/systemd/private" ]; then echo private=visible; else echo private=hidden; fi`, "sh", runtimeDir}
	cmd, env, _, release, err := (&procRunner{}).command(t.Context(), &spec)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	cmd.Dir, cmd.Env = folder, sanitizedEnv(spec.EnvAllow, env)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the terminal's shell: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "private=hidden" {
		t.Fatalf("the shell saw %q: the user manager's private socket is reachable from a confined terminal", got)
	}
}

// A session that is not kept away from the user manager gets no scope: the command
// stays as it was, systemd-run is never called, and the reason says why.
func TestSessionScopeIsRefusedWhenTheRuntimeDirectoryIsNotHidden(t *testing.T) {
	dir := t.TempDir()
	stub := "#!/bin/sh\necho called >> \"$(dirname \"$0\")/calls\"\nexec true\n"
	if err := os.WriteFile(filepath.Join(dir, "systemd-run"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("XDG_RUNTIME_DIR", runtimeDirWithBus(t))
	cmd := exec.Command("/bin/true")
	before := append([]string{cmd.Path}, cmd.Args...)
	note := applySessionScope(cmd, "1G", "512", false)
	if !strings.Contains(note, "kept away from its user manager") || !reflect.DeepEqual(append([]string{cmd.Path}, cmd.Args...), before) {
		t.Fatalf("an unhidden runtime directory: note %q, command %q", note, cmd.Args)
	}
	if _, err := os.Stat(filepath.Join(dir, "calls")); err == nil {
		t.Fatal("systemd-run was called for a session that reaches the user manager")
	}
}

// When one confined session exceeds its memory ceiling, the kernel stops that
// session's scope alone while the engine and every other active session stay
// alive and unaffected. On main before this fix, systemd-run was invoked inside
// the session's private PID namespace and refused the scope, leaving sessions
// uncapped inside the engine's own cgroup where an OOM kill stopped the engine.
func TestSessionHittingMemoryCeilingStopsAloneWhileEngineAndSiblingSessionsStayAlive(t *testing.T) {
	confine.RequireLandlock(t, 0)
	requireSessionMounts(t)
	systemdRun, err := exec.LookPath("systemd-run")
	if err != nil {
		t.Skip("this host has no systemd-run")
	}
	runtimeDir := sessionRuntimeDir()
	if runtimeDir == "" {
		t.Skip("this host has no systemd user manager for the current user")
	}
	probeArgs := []string{}
	if os.Geteuid() != 0 {
		probeArgs = append(probeArgs, "--user")
	}
	probeArgs = append(probeArgs, "--scope", "--quiet", "-p", "MemoryMax=512M", "-p", "MemorySwapMax=0", "--", "/bin/true")
	probe := exec.CommandContext(t.Context(), systemdRun, probeArgs...)
	probe.Env = append(os.Environ(), "XDG_RUNTIME_DIR="+runtimeDir)
	if out, err := probe.CombinedOutput(); err != nil {
		t.Skipf("this host's systemd user manager cannot enforce a MemoryMax scope: %v (%s)", err, strings.TrimSpace(string(out)))
	}

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	engineCgroup := readProcCgroup()
	folder, data := t.TempDir(), t.TempDir()
	m := New(WithConfinement([]string{data}, true))
	runner := NewProcRunner()

	// Start a healthy sibling session first and confirm it runs in its own
	// scoped cgroup with ceilings applied. 512M leaves headroom for the test
	// binary's guard and init reexec stages under -race while remaining far
	// below the runaway session's 896 MiB allocation.
	siblingCtx, siblingCancel := context.WithCancel(context.Background())
	defer siblingCancel()
	sibling, err := runner.Launch(siblingCtx, LaunchSpec{
		Program:             "/bin/sh",
		Args:                []string{"-c", `printf 'ready cgroup=%s\n' "$(tr '\n' '|' </proc/self/cgroup)"; IFS= read -r line; printf 'pong=%s\n' "$line"`},
		Dir:                 folder,
		Confinement:         m.sessionConfinement(folder, nil, PresetAsk),
		ConfinementRequired: true,
		WaitDelay:           2 * time.Second,
		MemoryMax:           "512M",
		TasksMax:            "128",
	})
	if err != nil {
		t.Fatalf("launch healthy sibling session: %v", err)
	}
	t.Cleanup(func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer stopCancel()
		_ = sibling.Stop(stopCtx)
		siblingCancel()
		_, _ = sibling.Wait()
	})
	if state, ok := confinementOf(sibling); !ok || state.Mode != confine.ModeLandlock || strings.Contains(state.Reason, "without its memory and task ceilings") {
		t.Fatalf("healthy sibling session confinement = %+v (ok=%v): ceilings were not applied", state, ok)
	}

	siblingLines := make(chan string, 64)
	go func() {
		defer close(siblingLines)
		for frame := range sibling.Output() {
			if line := strings.TrimSpace(string(frame.Data)); line != "" {
				siblingLines <- line
			}
		}
	}()

	var siblingCgroup string
	var siblingOut []string
	waitSiblingReady := time.NewTimer(30 * time.Second)
	defer waitSiblingReady.Stop()
	for siblingCgroup == "" {
		select {
		case line, ok := <-siblingLines:
			if !ok {
				code, werr := sibling.Wait()
				t.Fatalf("healthy sibling exited before ready (code=%d err=%v, output=%q)", code, werr, siblingOut)
			}
			siblingOut = append(siblingOut, line)
			if cg, found := strings.CutPrefix(line, "ready cgroup="); found {
				siblingCgroup = strings.TrimRight(cg, "|")
			}
		case <-waitSiblingReady.C:
			t.Fatalf("timed out waiting for healthy sibling session to become ready (output=%q)", siblingOut)
		}
	}
	if siblingCgroup == "" || siblingCgroup == engineCgroup {
		t.Fatalf("healthy sibling cgroup = %q, engine cgroup = %q: sibling is not isolated in its own scope", siblingCgroup, engineCgroup)
	}

	// Launch a runaway session with the same 512 MiB ceiling that attempts to
	// commit 896 MiB of physical RAM. It must be stopped alone by its scope.
	runawayCtx, runawayCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer runawayCancel()
	runaway, err := runner.Launch(runawayCtx, LaunchSpec{
		Program:             self,
		Args:                []string{ceilingMemoryHogArg, "896"},
		Dir:                 folder,
		Confinement:         m.sessionConfinement(folder, nil, PresetAsk),
		ConfinementRequired: true,
		WaitDelay:           2 * time.Second,
		MemoryMax:           "512M",
		TasksMax:            "128",
	})
	if err != nil {
		t.Fatalf("launch runaway session: %v", err)
	}
	if state, ok := confinementOf(runaway); !ok || state.Mode != confine.ModeLandlock || strings.Contains(state.Reason, "without its memory and task ceilings") {
		t.Fatalf("runaway session confinement = %+v (ok=%v): ceilings were not applied", state, ok)
	}

	var runawayOut []string
	var runawayCgroup string
	var runawaySurvived bool
	drainDone := make(chan struct{})
	go func() {
		defer close(drainDone)
		for frame := range runaway.Output() {
			line := strings.TrimSpace(string(frame.Data))
			if line == "" {
				continue
			}
			runawayOut = append(runawayOut, line)
			if cg, found := strings.CutPrefix(line, "ready cgroup="); found {
				runawayCgroup = strings.TrimRight(cg, "|")
			}
			if strings.HasPrefix(line, "survived_mib=") {
				runawaySurvived = true
			}
		}
	}()

	runawayCode, runawayErr := runaway.Wait()
	<-drainDone
	if runawaySurvived {
		t.Fatalf("runaway session allocated past its 512M ceiling without being stopped (exit=%d err=%v, output=%q)", runawayCode, runawayErr, runawayOut)
	}
	if runawayCode == 0 && runawayErr == nil {
		t.Fatalf("runaway session exited 0 instead of being stopped by its memory ceiling (output=%q)", runawayOut)
	}
	if runawayCgroup == "" || runawayCgroup == engineCgroup || runawayCgroup == siblingCgroup {
		t.Fatalf("runaway cgroup = %q (engine=%q, sibling=%q, output=%q): runaway session did not run in its own isolated scope", runawayCgroup, engineCgroup, siblingCgroup, runawayOut)
	}

	// Prove the sibling session stayed alive across the runaway session's OOM.
	sendCtx, sendCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer sendCancel()
	if err := sibling.Send(sendCtx, []byte("still-alive")); err != nil {
		t.Fatalf("healthy sibling session could not receive input after runaway OOM: %v", err)
	}
	gotPong := false
	waitPong := time.NewTimer(15 * time.Second)
	defer waitPong.Stop()
waitLoop:
	for !gotPong {
		select {
		case line, ok := <-siblingLines:
			if !ok {
				break waitLoop
			}
			siblingOut = append(siblingOut, line)
			if line == "pong=still-alive" {
				gotPong = true
			}
		case <-waitPong.C:
			t.Fatalf("timed out waiting for healthy sibling session reply after runaway OOM (output=%q)", siblingOut)
		}
	}
	if !gotPong {
		t.Fatalf("healthy sibling session did not reply pong=still-alive after runaway OOM (output=%q)", siblingOut)
	}
	if code, err := sibling.Wait(); code != 0 || err != nil {
		t.Fatalf("healthy sibling session failed after runaway OOM: exit=%d err=%v (output=%q)", code, err, siblingOut)
	}

	// Prove the engine can still start and complete another confined session.
	aftermath, err := runner.Launch(t.Context(), LaunchSpec{
		Program:             "/bin/sh",
		Args:                []string{"-c", "echo engine-ok"},
		Dir:                 folder,
		Confinement:         m.sessionConfinement(folder, nil, PresetAsk),
		ConfinementRequired: true,
		WaitDelay:           2 * time.Second,
		MemoryMax:           "512M",
		TasksMax:            "128",
	})
	if err != nil {
		t.Fatalf("launch follow-up session after runaway OOM: %v", err)
	}
	var aftermathOut strings.Builder
	for frame := range aftermath.Output() {
		aftermathOut.Write(frame.Data)
	}
	if code, err := aftermath.Wait(); code != 0 || err != nil || strings.TrimSpace(aftermathOut.String()) != "engine-ok" {
		t.Fatalf("follow-up session after runaway OOM: exit=%d err=%v out=%q", code, err, aftermathOut.String())
	}
}

// systemd-run runs from the session's user namespace, where the kernel refuses it the engine's
// /proc/<pid>/exe (another user namespace may not read that link): it executes the scope's
// environment stage through a descriptor of the engine's own image it holds itself
// (confine.OwnImage), and the stage closes that descriptor before the program, which never holds
// it. Measured on a host with a user manager: given /proc/<engine pid>/exe, systemd-run answered
// «Failed to find executable …: Permission denied» and no session started.
func TestSessionScopeChainRunsTheEnginesImageFromTheSessionsUserNamespace(t *testing.T) {
	dir := t.TempDir()
	stub := "#!/bin/sh\nwhile [ \"$1\" != -- ]; do shift; done; shift\n[ -x \"$1\" ] || { echo \"stub: cannot execute $1\" >&2; exit 1; }\nINVOCATION_ID=scope exec \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "systemd-run"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("XDG_RUNTIME_DIR", runtimeDirWithBus(t))

	held, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	cmd := exec.Command("/bin/sh", "-c", `for fd in 4 5 6; do [ -e /proc/self/fd/$fd ] && printf 'holds %s -> %s|' $fd "$(readlink /proc/self/fd/$fd)"; done; [ -e /proc/self/fd/3 ] && printf 'held'`)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	cmd.ExtraFiles = []*os.File{held}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getuid(), HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: os.Getgid(), HostID: os.Getgid(), Size: 1}},
	}
	reason, scoped := applySessionScopeState(cmd, "1G", "512", true)
	if strings.Contains(reason, "user namespace") || strings.Contains(reason, "operation not permitted") {
		t.Skipf("this host gives no user namespace: %s", reason)
	}
	if reason != "" || !scoped {
		t.Fatalf("the scope did not apply: reason %q, scoped %v", reason, scoped)
	}
	image := cmd.ExtraFiles[len(cmd.ExtraFiles)-1]
	want := "/proc/self/fd/" + strconv.Itoa(2+len(cmd.ExtraFiles))
	if i := slices.Index(cmd.Args, "--"); i < 0 || i+1 >= len(cmd.Args) || cmd.Args[i+1] != want {
		t.Fatalf("systemd-run is not given the engine's image descriptor %s: %q", want, cmd.Args)
	}
	own, err := os.Stat("/proc/self/exe")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := image.Stat(); err != nil || !os.SameFile(got, own) {
		t.Fatalf("the descriptor handed to systemd-run is not the engine's own image (%v)", err)
	}
	var out, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := startSession(cmd, scoped); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("the scoped program from the session's user namespace: %v: %s", err, stderr.String())
	}
	if got := out.String(); got != "held" {
		t.Fatalf("the program saw %q, want only the descriptor the engine handed it (held)", got)
	}
}

// A stage reads the descriptor it was executed through from its argv0, and nothing else.
func TestTheImageDescriptorIsReadOnlyFromAProcSelfFdArgv0(t *testing.T) {
	for argv0, want := range map[string]int{"/proc/self/fd/7": 7, "/proc/self/fd/12": 12} {
		if fd, ok := confine.ImageDescriptor(argv0); !ok || fd != want {
			t.Errorf("ImageDescriptor(%q) = %d, %v, want %d", argv0, fd, ok, want)
		}
	}
	for _, argv0 := range []string{"/usr/bin/olivares", "/proc/self/exe", "/proc/self/fd/2", "/proc/self/fd/07", "/proc/self/fd/x", "/proc/1/fd/7"} {
		if fd, ok := confine.ImageDescriptor(argv0); ok {
			t.Errorf("ImageDescriptor(%q) = %d, want none", argv0, fd)
		}
	}
}
