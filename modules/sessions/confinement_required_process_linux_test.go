// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// TestRequiredSessionConfinementFailsClosedBeforeExposingEngineProcess proves that a session
// launch configured for required confinement refuses to start (HTTP 502, zero child process
// executed) rather than running with degraded isolation that would expose the engine's
// /proc/<engine-pid> descriptors, command line, root/cwd links, environment, memory, or ptrace.
func TestRequiredSessionConfinementFailsClosedBeforeExposingEngineProcess(t *testing.T) {
	requireIsolationHost(t)
	confine.RequireProcessView(t)

	marker := make([]byte, 32)
	if _, err := rand.Read(marker); err != nil {
		t.Fatal(err)
	}
	copy(marker, "OLV-REQ-CONFINE-")
	addr := strconv.FormatUint(uint64(uintptr(unsafe.Pointer(&marker[0]))), 16)
	defer runtime.KeepAlive(marker)

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	enginePID := strconv.Itoa(os.Getpid())

	buildModuleSpec := func(t *testing.T, opts ...Option) (LaunchSpec, string, string) {
		t.Helper()
		root := t.TempDir()
		dataDir := filepath.Join(root, "data")
		folder := filepath.Join(root, "workspace")
		homeDir := filepath.Join(root, "home")
		cfgDir := filepath.Join(root, "config")
		for _, d := range []string{dataDir, folder, homeDir, cfgDir} {
			if err := os.MkdirAll(d, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		secretPath := filepath.Join(dataDir, "secret-store.key")
		if err := os.WriteFile(secretPath, []byte("engine-secret-key"), 0o600); err != nil {
			t.Fatal(err)
		}
		allOpts := append([]Option{WithConfinement([]string{dataDir, "/etc/olivares"}, true)}, opts...)
		m := New(allOpts...)
		m.ProtectServerFiles([]string{secretPath})
		spec := m.childSpec(CreateRunParams{
			PermissionMode: "default",
			Transport:      TransportStreamJSON,
			Isolation:      IsolationNative,
			WorkspaceDir:   folder,
			ProviderHome:   &ProviderHomeSnapshot{Driver: providerDriverClaude, UserHome: homeDir, ConfigHome: cfgDir},
		}, childDecision{})
		return spec, folder, secretPath
	}

	// Control: on a 1-person server without OLIVARES_SESSION_CONFINEMENT=required, a simulated host
	// that cannot establish a private PID/mount view falls back to singlePersonProcessView, where
	// Linux exposes the engine's descriptor numbers (/proc/<engine>/fd) and command line.
	t.Run("control_one_person_fallback_without_required_env_exposes_host_proc_names", func(t *testing.T) {
		t.Setenv(SessionConfinementEnv, "")
		serverOfPeople(t, nil, 1)
		saved := privateProcesses
		privateProcesses = func(*exec.Cmd) error {
			return fmt.Errorf("%w: simulated unshipped host without PID namespace", confine.ErrProcessViewUnavailable)
		}
		t.Cleanup(func() { privateProcesses = saved })

		spec, _, _ := buildModuleSpec(t)
		spec.Program = self
		spec.Args = []string{"fixture-engine-probe", enginePID, addr, strconv.Itoa(len(marker))}
		spec.WaitDelay = 2 * time.Second

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		proc, err := NewProcRunner().Launch(ctx, spec)
		if err != nil {
			t.Fatalf("control fallback launch failed unexpectedly: %v", err)
		}
		var out strings.Builder
		for f := range proc.Output() {
			out.Write(f.Data)
			out.WriteByte('\n')
		}
		_, _ = proc.Wait()
		state, _ := confinementOf(proc)
		if !strings.Contains(state.Reason, singlePersonProcessView) {
			t.Fatalf("control state = %q, want singlePersonProcessView reason", state)
		}
		if !strings.Contains(out.String(), "fd ok") || !strings.Contains(out.String(), "cmdline ok") {
			t.Fatalf("control without private process view did not observe host /proc fd and cmdline:\n%s", out.String())
		}
	})

	assertRefusedNeverStarted := func(t *testing.T, spec LaunchSpec, folder, wantSubstr string) {
		t.Helper()
		ranFile := filepath.Join(folder, "child-ran")
		spec.Program = "/bin/sh"
		spec.Args = []string{"-c", "echo leaked > " + ranFile + "; exec " + self + " fixture-engine-probe " + enginePID + " " + addr + " " + strconv.Itoa(len(marker))}
		spec.WaitDelay = 2 * time.Second

		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		proc, err := NewProcRunner().Launch(ctx, spec)
		if err == nil {
			var out strings.Builder
			for f := range proc.Output() {
				out.Write(f.Data)
				out.WriteByte('\n')
			}
			_, _ = proc.Wait()
			t.Fatalf("launch succeeded when confinement could not be established (output: %q), want 502 refusal", out.String())
		}
		var re *runErr
		if !errors.As(err, &re) || re.status != http.StatusBadGateway {
			t.Fatalf("launch error = %v, want 502 BadGateway", err)
		}
		if wantSubstr != "" && !strings.Contains(re.msg, wantSubstr) {
			t.Errorf("refusal message = %q, want substring %q", re.msg, wantSubstr)
		}
		if _, statErr := os.Stat(ranFile); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("refused session child still executed and touched %s: %v", ranFile, statErr)
		}
	}

	// Row 5a: OLIVARES_SESSION_CONFINEMENT=required refuses on a 1-person server when private
	// process isolation cannot be established, never falling back to host /proc.
	t.Run("required_env_refuses_one_person_when_process_view_unavailable", func(t *testing.T) {
		t.Setenv(SessionConfinementEnv, "required")
		serverOfPeople(t, nil, 1)
		saved := privateProcesses
		privateProcesses = func(*exec.Cmd) error {
			return fmt.Errorf("%w: mount a /proc of the namespace: operation not permitted", confine.ErrProcessViewUnavailable)
		}
		t.Cleanup(func() { privateProcesses = saved })

		spec, folder, _ := buildModuleSpec(t)
		assertRefusedNeverStarted(t, spec, folder, SessionConfinementEnv+"=required")
	})

	// Row 5b: WithRequiredProcessView(true) on Module refuses on a 1-person server when private
	// process isolation cannot be established.
	t.Run("module_required_process_view_refuses_one_person_when_unavailable", func(t *testing.T) {
		t.Setenv(SessionConfinementEnv, "")
		serverOfPeople(t, nil, 1)
		saved := privateProcesses
		privateProcesses = func(*exec.Cmd) error {
			return fmt.Errorf("%w: fork/exec /usr/bin/olivares: operation not permitted", confine.ErrProcessViewUnavailable)
		}
		t.Cleanup(func() { privateProcesses = saved })

		spec, folder, _ := buildModuleSpec(t, WithRequiredProcessView(true))
		assertRefusedNeverStarted(t, spec, folder, SessionConfinementEnv+"=required")
	})

	// Row 5c: Two or more people always refuse when private process isolation cannot be established.
	t.Run("multi_person_refuses_when_process_view_unavailable", func(t *testing.T) {
		t.Setenv(SessionConfinementEnv, "")
		serverOfPeople(t, nil, 2)
		saved := privateProcesses
		privateProcesses = func(*exec.Cmd) error {
			return fmt.Errorf("%w: mount a /proc of the namespace: operation not permitted", confine.ErrProcessViewUnavailable)
		}
		t.Cleanup(func() { privateProcesses = saved })

		spec, folder, _ := buildModuleSpec(t)
		assertRefusedNeverStarted(t, spec, folder, "private view of processes")
	})

	// Row 5d: Landlock unavailable on a Module session launch refuses with 502 and starts nothing.
	t.Run("module_launch_refuses_when_landlock_unavailable", func(t *testing.T) {
		t.Setenv(SessionConfinementEnv, "required")
		serverOfPeople(t, nil, 1)
		saved := confineCommand
		confineCommand = func(context.Context, confine.Policy, bool, *os.File, []confine.ReadFile, []*os.File, []string, []confine.ReadFile, string, string, ...string) (*exec.Cmd, confine.State, error) {
			return nil, confine.State{Mode: confine.ModeNone, Reason: "Landlock is disabled"}, errors.New("Landlock is disabled")
		}
		t.Cleanup(func() { confineCommand = saved })

		spec, folder, _ := buildModuleSpec(t)
		spec.ConfinementExecDomain = confine.TerminalDomain
		assertRefusedNeverStarted(t, spec, folder, "cannot confine sessions")
	})

	// Row 5e: Unconfined launch spec (nil policy) is refused when OLIVARES_SESSION_CONFINEMENT=required.
	t.Run("required_env_refuses_unwired_policy", func(t *testing.T) {
		t.Setenv(SessionConfinementEnv, "required")
		folder := t.TempDir()
		assertRefusedNeverStarted(t, LaunchSpec{Dir: folder}, folder, "no session confinement policy")
	})

	// Row 5f: Unknown OLIVARES_SESSION_CONFINEMENT value fails closed instead of degrading silently.
	t.Run("unknown_env_value_fails_closed", func(t *testing.T) {
		t.Setenv(SessionConfinementEnv, "permissive")
		spec, folder, _ := buildModuleSpec(t)
		assertRefusedNeverStarted(t, spec, folder, "invalid "+SessionConfinementEnv)
	})

	// Positive verification under OLIVARES_SESSION_CONFINEMENT=required on a real capable Linux host:
	// the Module-built session launches confined, inspects none of the engine's /proc entries or
	// ptrace, and /proc/1/cmdline inside the child's PID namespace leaks no protected server path.
	t.Run("required_env_launches_when_capable_and_blocks_all_engine_inspection", func(t *testing.T) {
		t.Setenv(SessionConfinementEnv, "required")
		serverOfPeople(t, nil, 1)

		spec, _, secretPath := buildModuleSpec(t)
		secretFile, err := os.Open(secretPath)
		if err != nil {
			t.Fatal(err)
		}
		defer secretFile.Close()

		spec.Program = self
		spec.Args = []string{"fixture-engine-probe", enginePID, addr, strconv.Itoa(len(marker))}
		spec.WaitDelay = 2 * time.Second

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		proc, err := NewProcRunner().Launch(ctx, spec)
		if err != nil {
			t.Fatalf("capable host refused required confinement launch: %v", err)
		}
		var out strings.Builder
		for f := range proc.Output() {
			out.Write(f.Data)
			out.WriteByte('\n')
		}
		if code, werr := proc.Wait(); code != 0 || werr != nil {
			t.Fatalf("probe exited %d, %v:\n%s", code, werr, out.String())
		}
		got := map[string]string{}
		for _, line := range strings.Split(out.String(), "\n") {
			if name, rest, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
				got[name] = rest
			}
		}
		if got["self-environ"] != "ok" {
			t.Fatalf("confined child could not read its own environment: %v", got)
		}
		for _, probe := range []string{"environ", "maps", "fd", "fd-0", "fdinfo", "fdinfo-0", "cmdline", "root", "cwd", "ptrace"} {
			if !keptFrom(got[probe]) {
				t.Errorf("required-confinement child reached engine %s = %q (hex %s), want refused or absent", probe, got[probe], hex.EncodeToString(marker[:8]))
			}
		}
		if !keptFrom(got["mem-open"]) && !(got["mem-open"] == "ok" && permissionRefused(got["mem-read"])) { //nolint:staticcheck // QF1001: the positive pair names the one accepted answer, opened and its read refused
			t.Errorf("required-confinement child reached engine mem: open=%q read=%q", got["mem-open"], got["mem-read"])
		}

		// Also verify /proc/1/cmdline inside the child's PID namespace holds only the process-init
		// stage and never exposes --protect paths (dataDir, secretPath, /etc/olivares).
		cmdCheck := spec
		cmdCheck.Program = "/bin/sh"
		cmdCheck.Args = []string{"-c", "tr '\\0' ' ' < /proc/1/cmdline; echo"}
		proc2, err := NewProcRunner().Launch(ctx, cmdCheck)
		if err != nil {
			t.Fatalf("launch /proc/1/cmdline check: %v", err)
		}
		var initCmdline strings.Builder
		for f := range proc2.Output() {
			initCmdline.Write(f.Data)
			initCmdline.WriteByte('\n')
		}
		if code, werr := proc2.Wait(); code != 0 || werr != nil {
			t.Fatalf("/proc/1/cmdline check exited %d, %v:\n%s", code, werr, initCmdline.String())
		}
		cmdlineStr := initCmdline.String()
		if !strings.Contains(cmdlineStr, processInitArg) {
			t.Fatalf("/proc/1/cmdline = %q, want %s", cmdlineStr, processInitArg)
		}
		for _, forbidden := range []string{"--protect", secretPath, "/etc/olivares", "--rw", "--ro"} {
			if strings.Contains(cmdlineStr, forbidden) {
				t.Errorf("/proc/1/cmdline inside confined session leaked %q: %q", forbidden, cmdlineStr)
			}
		}
	})
}
