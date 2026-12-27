// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// The scope is asked for from the engine's own view of processes. Asked from inside the
// session's private one, systemd 257 (Debian 13, AlmaLinux 10) refused to place it and every
// session ran without its memory and task ceilings: the stand-in records the PID namespace
// systemd-run runs in, which must be the engine's while the session's own differs.
func TestSessionScopeIsAskedForOutsideTheSessionsViewOfProcesses(t *testing.T) {
	confine.RequireLandlock(t, 0)
	requireSessionMounts(t)
	confine.RequireProcessView(t)
	bin := t.TempDir()
	stub := "#!/bin/sh\nreadlink /proc/self/ns/pid >> \"$(dirname \"$0\")/pidns\"\nwhile [ \"$1\" != -- ]; do shift; done; shift\nexec \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "systemd-run"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("XDG_RUNTIME_DIR", runtimeDirWithBus(t))
	folder, data := t.TempDir(), t.TempDir()
	m := New(WithConfinement([]string{data}, true))
	proc, err := NewProcRunner().Launch(t.Context(), LaunchSpec{
		Program: "/bin/sh", Args: []string{"-c", "readlink /proc/self/ns/pid"},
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
	}
	if code, err := proc.Wait(); code != 0 || err != nil {
		t.Fatalf("the session: exit=%d err=%v\n%s", code, err, out.String())
	}
	engine, err := os.Readlink("/proc/self/ns/pid")
	if err != nil {
		t.Fatal(err)
	}
	session := strings.TrimSpace(out.String())
	if session == engine {
		t.Fatalf("the session ran in the engine's PID namespace %s: this host gives a private view of processes and the session was not given one", engine)
	}
	asked, err := os.ReadFile(filepath.Join(bin, "pidns"))
	if err != nil {
		t.Fatalf("systemd-run was never asked for the scope: %v", err)
	}
	// Two calls: the probe, then the session's own.
	calls := strings.Fields(string(asked))
	if len(calls) != 2 {
		t.Fatalf("systemd-run ran %d times (%q), want the probe and the session", len(calls), calls)
	}
	for _, got := range calls {
		if got != engine {
			t.Fatalf("systemd-run ran in PID namespace %s, the session's own is %s and the engine's %s: the scope is asked for from inside the session's view", got, session, engine)
		}
	}
}

// The engine asks once when it starts and records the answer, with the step that gives the
// ceilings, where the console and doctor read it.
func TestCeilingsCheckIsRecordedForTheConsoleAndDoctor(t *testing.T) {
	lastCeilings.Store(nil)
	t.Cleanup(func() { lastCeilings.Store(nil); ceilingsDir.Store(nil) })
	bin := t.TempDir()
	stub := "#!/bin/sh\nd=$(dirname \"$0\")\n[ ! -s \"$d/fail\" ] || { cat \"$d/fail\" >&2; exit 1; }\nwhile [ \"$1\" != -- ]; do shift; done; shift\nexec \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "systemd-run"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("XDG_RUNTIME_DIR", runtimeDirWithBus(t))
	m := New(WithSessionLimits(SessionLimits{MemoryMax: "50%", TasksMax: "16384"}))
	if got := m.Ceilings(); got.State != CeilingsUnknown {
		t.Fatalf("before any check the console reads %+v", got)
	}
	data := t.TempDir()
	read := func() SessionCeilings {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(data, SessionCeilingsFile))
		if err != nil {
			t.Fatalf("no record for doctor: %v", err)
		}
		c, err := ReadSessionCeilings(raw)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if got := m.CheckCeilings(data); got.State != CeilingsApplied || read().State != CeilingsApplied {
		t.Fatalf("a host whose user manager makes the scope: %+v, recorded %+v", got, read())
	}
	if err := os.WriteFile(filepath.Join(bin, "fail"), []byte("Failed to connect to user scope bus via local transport: No data available\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := m.CheckCeilings(data)
	rec := read()
	if got.State != CeilingsMissing || rec.State != CeilingsMissing || !strings.Contains(rec.Reason, "No data available") || rec.Remedy == "" || rec.Server != engineNode() {
		t.Fatalf("a host whose user manager refuses the scope: %+v, recorded %+v", got, rec)
	}
	if m.Ceilings().State != CeilingsMissing {
		t.Fatalf("the console reads %+v", m.Ceilings())
	}
}

// A launch that asks for no ceiling, a person's terminal or a setup command, says nothing
// about the node: the console keeps what the sessions found.
func TestLaunchWithoutCeilingsRecordsNothing(t *testing.T) {
	lastCeilings.Store(nil)
	t.Cleanup(func() { lastCeilings.Store(nil) })
	observeCeilings(CeilingsApplied, "")
	cmd := exec.Command("/bin/true")
	if note := applySessionScope(cmd, "", "", true); note != "" || cmd.Path != "/bin/true" {
		t.Fatalf("a launch with no ceiling: note %q, path %q", note, cmd.Path)
	}
	if got := New().Ceilings(); got.State != CeilingsApplied {
		t.Fatalf("a terminal turned the node's ceilings into %+v", got)
	}
}

// With no ceiling configured the start check says so: off, with nothing to do.
func TestCeilingsCheckWithNoCeilingConfiguredIsOff(t *testing.T) {
	lastCeilings.Store(nil)
	t.Cleanup(func() { lastCeilings.Store(nil); ceilingsDir.Store(nil) })
	if got := New().CheckCeilings(t.TempDir()); got.State != CeilingsOff || got.Remedy != "" {
		t.Fatalf("no ceiling configured: %+v", got)
	}
}

// A host with no systemd-run gives a session no scope, so no ceilings of its own. Only an engine
// shown to run in a container shares that container's limits; anywhere else the session runs
// without any, and the run's reason and the remedy say so for that host. (A host whose user manager
// makes the scope is applied: TestCeilingsCheckIsRecordedForTheConsoleAndDoctor.)
func TestCeilingsWithoutSystemdAreSharedOnlyInAContainer(t *testing.T) {
	envBin, err := exec.LookPath("env")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.Symlink(envBin, filepath.Join(bin, "env")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	root := hostRoot
	t.Cleanup(func() { hostRoot = root; lastCeilings.Store(nil) })
	for _, c := range []struct {
		name, state string
		host        func(dir string)
		reason      []string
		note        string
		remedy      string
	}{
		{"an OpenRC host", CeilingsMissing, func(dir string) { mkdirAll(t, filepath.Join(dir, "run", "openrc")) },
			[]string{"OpenRC"}, "the session runs without its memory and task ceilings", "rc_cgroup_settings"},
		{"a host with no init this engine knows", CeilingsMissing, func(string) {},
			[]string{"no systemd-run"}, "the session runs without its memory and task ceilings", "run the engine on a host with systemd"},
		{"Docker", CeilingsShared, func(dir string) { writeHostFile(t, filepath.Join(dir, ".dockerenv"), "") },
			[]string{"in a container", "/.dockerenv"}, "the session has no memory and task ceilings of its own", "--pids-limit"},
		{"Podman", CeilingsShared, func(dir string) { writeHostFile(t, filepath.Join(dir, "run", ".containerenv"), "") },
			[]string{"/run/.containerenv"}, "the session has no memory and task ceilings of its own", "resources.limits"},
		{"systemd-nspawn or LXC", CeilingsShared, func(dir string) {
			writeHostFile(t, filepath.Join(dir, "proc", "1", "environ"), "PATH=/usr/bin\x00container=lxc\x00")
		}, []string{"container=lxc in PID 1's environment"}, "of its own", "docker run --memory"},
	} {
		hostRoot = t.TempDir()
		c.host(hostRoot)
		lastCeilings.Store(nil)
		note := applySessionScope(exec.Command("/bin/true"), "1G", "512", true)
		got := New().Ceilings()
		if got.State != c.state || !strings.Contains(note, c.note) || !strings.Contains(got.Remedy, c.remedy) {
			t.Errorf("%s: state %q, run reason %q, remedy %q", c.name, got.State, note, got.Remedy)
		}
		for _, w := range c.reason {
			if !strings.Contains(got.Reason, w) || !strings.Contains(note, w) {
				t.Errorf("%s: the reason %q (run: %q) does not say %q", c.name, got.Reason, note, w)
			}
		}
	}
	// The kubelet's variable in the engine's own environment: a pod.
	hostRoot = t.TempDir()
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.0.0.1")
	if note := applySessionScope(exec.Command("/bin/true"), "1G", "512", true); New().Ceilings().State != CeilingsShared || !strings.Contains(note, "KUBERNETES_SERVICE_HOST") {
		t.Errorf("a Kubernetes pod: %+v, run reason %q", New().Ceilings(), note)
	}
}

// A container image (such as AlmaLinux 10) can ship systemd-run on PATH even though systemd is not
// PID 1 (/run/systemd/system does not exist). Without a running systemd, the engine must report
// CeilingsShared for a container rather than failing doctor with an inapplicable enable-linger fix,
// while still reporting CeilingsMissing when systemd IS booted and the user manager is absent.
func TestContainerWithSystemdRunBinaryReportsCeilingsShared(t *testing.T) {
	envBin, err := exec.LookPath("env")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.Symlink(envBin, filepath.Join(bin, "env")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "systemd-run"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	root := hostRoot
	origRuntimeDir := runtimeDirLookup
	runtimeDirLookup = func() string { return "" }
	t.Cleanup(func() { hostRoot = root; runtimeDirLookup = origRuntimeDir; lastCeilings.Store(nil) })

	// 1. Docker container with systemd-run installed and no /run/systemd/system -> CeilingsShared.
	hostRoot = t.TempDir()
	writeHostFile(t, filepath.Join(hostRoot, ".dockerenv"), "")
	lastCeilings.Store(nil)
	note := applySessionScope(exec.Command("/bin/true"), "1G", "512", true)
	got := New().Ceilings()
	if got.State != CeilingsShared || !strings.Contains(got.Reason, "/.dockerenv") ||
		!strings.Contains(got.Remedy, "--pids-limit") || strings.Contains(got.Remedy, "enable-linger") ||
		!strings.Contains(note, "of its own") {
		t.Fatalf("Docker container with systemd-run: state=%q reason=%q remedy=%q note=%q", got.State, got.Reason, got.Remedy, note)
	}

	// 2. Podman container with systemd-run installed and no /run/systemd/system -> CeilingsShared.
	hostRoot = t.TempDir()
	writeHostFile(t, filepath.Join(hostRoot, "run", ".containerenv"), "")
	lastCeilings.Store(nil)
	applySessionScope(exec.Command("/bin/true"), "1G", "512", true)
	if got := New().Ceilings(); got.State != CeilingsShared || !strings.Contains(got.Reason, "/run/.containerenv") {
		t.Fatalf("Podman container with systemd-run: %+v", got)
	}

	// 3. Real systemd host (/run/systemd/system exists) without user manager -> CeilingsMissing + enable-linger.
	hostRoot = t.TempDir()
	mkdirAll(t, filepath.Join(hostRoot, "run", "systemd", "system"))
	lastCeilings.Store(nil)
	applySessionScope(exec.Command("/bin/true"), "1G", "512", true)
	if got := New().Ceilings(); got.State != CeilingsMissing || !strings.Contains(got.Reason, "no user manager") ||
		!strings.Contains(got.Remedy, "enable-linger") {
		t.Fatalf("booted systemd host without user manager: %+v", got)
	}

	// 4. Non-container host with systemd-run installed but systemd not running -> CeilingsMissing (not enable-linger).
	hostRoot = t.TempDir()
	lastCeilings.Store(nil)
	applySessionScope(exec.Command("/bin/true"), "1G", "512", true)
	if got := New().Ceilings(); got.State != CeilingsMissing || !strings.Contains(got.Reason, "systemd is not running") ||
		!strings.Contains(got.Remedy, "host with systemd") {
		t.Fatalf("non-container host with systemd-run but no booted systemd: %+v", got)
	}
}

// Launches that record at once never leave doctor a torn record: each write has a temporary file of
// its own and is renamed into place, and none is left behind.
func TestCeilingsRecordIsNeverTorn(t *testing.T) {
	dir := t.TempDir()
	ceilingsDir.Store(&dir)
	t.Cleanup(func() { ceilingsDir.Store(nil); lastCeilings.Store(nil) })
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 200; i++ {
			state, reason := CeilingsApplied, ""
			if i%2 == 1 {
				state, reason = CeilingsMissing, strings.Repeat("a long reason ", 40)
			}
			observeCeilings(state, reason)
		}
	}()
	writers := make(chan struct{})
	go func() {
		defer close(writers)
		for i := 0; i < 200; i++ {
			observeCeilings(CeilingsMissing, strings.Repeat("another reason ", 30))
		}
	}()
	for reading := true; reading; {
		select {
		case <-done:
			reading = false
		default:
		}
		raw, err := os.ReadFile(filepath.Join(dir, SessionCeilingsFile))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ReadSessionCeilings(raw); err != nil {
			t.Fatalf("a torn record: %v\n%s", err, raw)
		}
	}
	<-writers
	left, err := filepath.Glob(filepath.Join(dir, SessionCeilingsFile+".*.tmp"))
	if err != nil || len(left) != 0 {
		t.Fatalf("temporary records left behind: %v %v", left, err)
	}
}

func mkdirAll(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

func writeHostFile(t *testing.T, path, body string) {
	t.Helper()
	mkdirAll(t, filepath.Dir(path))
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}
