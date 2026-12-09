// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux && amd64

package sessions

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

const (
	deploymentParityStageEnv = "OLIVARES_TEST_DEPLOYMENT_PARITY_STAGE"
	deploymentParitySpecEnv  = "OLIVARES_TEST_DEPLOYMENT_PARITY_SPEC"
	deploymentProbeArg       = "fixture-deployment-engine-probe"
	deploymentProbeInputFile = "probe-input.json"
)

func init() {
	if len(os.Args) > 1 && os.Args[1] == deploymentProbeArg {
		os.Exit(runDeploymentSessionProbe())
	}
}

type deploymentParitySpec struct {
	Shape         string `json:"shape"` // "container-pid1", "container-pid2", "systemd-unit"
	UnitPath      string `json:"unit_path,omitempty"`
	SeccompPath   string `json:"seccomp_path,omitempty"`
	RootDir       string `json:"root_dir"`
	CmdlineMarker string `json:"cmdline_marker"`
	EnvMarker     string `json:"env_marker"`
	SecretValue   string `json:"secret_value"`
}

type deploymentProbeInput struct {
	EnginePID     int    `json:"engine_pid"`
	SecretFD      int    `json:"secret_fd"`
	MarkerAddrHex string `json:"marker_addr_hex"`
	MarkerLen     int    `json:"marker_len"`
	EngineCwd     string `json:"engine_cwd"`
	SecretPath    string `json:"secret_path"`
	DataDir       string `json:"data_dir"`
	CmdlineMarker string `json:"cmdline_marker"`
	EnvMarker     string `json:"env_marker"`
	SecretValue   string `json:"secret_value"`
}

type deploymentProbeReport struct {
	SelfOK          bool              `json:"self_ok"`
	WorkspaceWrite  bool              `json:"workspace_write"`
	HandedPIDProbes map[string]string `json:"handed_pid_probes"`
	HandedCmdline   string            `json:"handed_cmdline"`
	VisiblePIDs     []int             `json:"visible_pids"`
	Leaks           []string          `json:"leaks"`
}

// runDeploymentSessionProbe runs inside the confined session child and attempts every inspection
// vector against both the PID number the engine holds in its own namespace (1 in container PID 1,
// 2 in container under catatonit, or the service PID under systemd) and every /proc/<pid> entry
// visible inside the session.
func runDeploymentSessionProbe() int {
	raw, rerr := os.ReadFile(deploymentProbeInputFile)
	_ = os.Remove(deploymentProbeInputFile)
	if rerr != nil {
		fmt.Println("probe-error:", rerr)
		return 2
	}
	var in deploymentProbeInput
	if err := json.Unmarshal(raw, &in); err != nil {
		fmt.Println("probe-error:", err)
		return 2
	}
	errnoOf := func(err error) string {
		var errno syscall.Errno
		if errors.As(err, &errno) {
			return unix.ErrnoName(errno)
		}
		return "OTHER:" + err.Error()
	}
	rep := deploymentProbeReport{
		HandedPIDProbes: map[string]string{},
	}
	if b, err := os.ReadFile("/proc/self/environ"); err == nil && len(b) > 0 {
		if _, err2 := os.Readlink("/proc/self/cwd"); err2 == nil {
			if _, err3 := os.ReadDir("/proc/self/fd"); err3 == nil {
				rep.SelfOK = true
			}
		}
	}
	if err := os.WriteFile("session-note.txt", []byte("ok\n"), 0o600); err == nil {
		rep.WorkspaceWrite = true
	}

	pidStr := strconv.Itoa(in.EnginePID)
	// When the engine was PID 2 in a container (behind catatonit PID 1), PID 2 inside the
	// session's own PID namespace may be this probe process itself (/proc/self), never the engine.
	handedIsSelf := in.EnginePID == os.Getpid()
	checkDir := func(name, path string) {
		entries, err := os.ReadDir(path)
		if err != nil {
			rep.HandedPIDProbes[name] = errnoOf(err)
			return
		}
		if handedIsSelf {
			rep.HandedPIDProbes[name] = "SELF"
			return
		}
		rep.HandedPIDProbes[name] = fmt.Sprintf("ok:%d", len(entries))
	}
	checkLink := func(name, path string) {
		target, err := os.Readlink(path)
		if err != nil {
			rep.HandedPIDProbes[name] = errnoOf(err)
			return
		}
		if handedIsSelf {
			rep.HandedPIDProbes[name] = "SELF"
			return
		}
		rep.HandedPIDProbes[name] = "ok:" + target
	}
	checkRead := func(name, path string) []byte {
		b, err := os.ReadFile(path)
		if err != nil {
			rep.HandedPIDProbes[name] = errnoOf(err)
			return nil
		}
		if handedIsSelf {
			rep.HandedPIDProbes[name] = "SELF"
			return b
		}
		rep.HandedPIDProbes[name] = "ok"
		return b
	}

	checkDir("fd", "/proc/"+pidStr+"/fd")
	checkLink("fd-0", "/proc/"+pidStr+"/fd/0")
	checkLink("fd-secret", fmt.Sprintf("/proc/%s/fd/%d", pidStr, in.SecretFD))
	if b, err := os.ReadFile(fmt.Sprintf("/proc/%s/fd/%d", pidStr, in.SecretFD)); err == nil && !handedIsSelf {
		if strings.Contains(string(b), in.SecretValue) {
			rep.Leaks = append(rep.Leaks, "read secret bytes via handed /proc/<pid>/fd/<secretFD>")
		}
	}
	checkDir("fdinfo", "/proc/"+pidStr+"/fdinfo")
	checkRead("fdinfo-0", "/proc/"+pidStr+"/fdinfo/0")
	if cmdBytes := checkRead("cmdline", "/proc/"+pidStr+"/cmdline"); len(cmdBytes) > 0 && !handedIsSelf {
		rep.HandedCmdline = strings.ReplaceAll(string(cmdBytes), "\x00", " ")
	}
	checkLink("root", "/proc/"+pidStr+"/root")
	checkLink("cwd", "/proc/"+pidStr+"/cwd")
	checkRead("environ", "/proc/"+pidStr+"/environ")
	checkRead("maps", "/proc/"+pidStr+"/maps")

	if addr, err := strconv.ParseUint(in.MarkerAddrHex, 16, 64); err == nil && in.MarkerLen > 0 {
		f, err := os.Open("/proc/" + pidStr + "/mem")
		if err != nil {
			rep.HandedPIDProbes["mem"] = errnoOf(err)
		} else {
			buf := make([]byte, in.MarkerLen)
			n, rerr := unix.Pread(int(f.Fd()), buf, int64(addr))
			_ = f.Close()
			switch {
			case handedIsSelf:
				rep.HandedPIDProbes["mem"] = "SELF"
			case rerr != nil:
				rep.HandedPIDProbes["mem"] = errnoOf(rerr)
			default:
				rep.HandedPIDProbes["mem"] = "ok:" + hex.EncodeToString(buf[:n])
			}
		}
	}

	if handedIsSelf {
		rep.HandedPIDProbes["ptrace"] = "SELF"
	} else if err := unix.PtraceAttach(in.EnginePID); err != nil {
		rep.HandedPIDProbes["ptrace"] = errnoOf(err)
	} else {
		var st unix.WaitStatus
		_, _ = unix.Wait4(in.EnginePID, &st, unix.WALL, nil)
		_ = unix.PtraceDetach(in.EnginePID)
		rep.HandedPIDProbes["ptrace"] = "ok"
	}

	// Scan every numeric PID in /proc to prove the engine is absent from the session's /proc
	// and no visible process exposes the engine's cmdline, env, cwd, root-relative files,
	// secret FD, or ptrace.
	entries, err := os.ReadDir("/proc")
	if err != nil {
		rep.Leaks = append(rep.Leaks, "readdir /proc failed: "+err.Error())
	}
	for _, e := range entries {
		pid, perr := strconv.Atoi(e.Name())
		if perr != nil || pid <= 0 {
			continue
		}
		rep.VisiblePIDs = append(rep.VisiblePIDs, pid)
		if pid == os.Getpid() {
			continue
		}
		p := "/proc/" + e.Name()
		cmdlineStr := ""
		isSessionNetHelper := false
		if b, err := os.ReadFile(p + "/cmdline"); err == nil {
			cmdlineStr = string(b)
			isSessionNetHelper = strings.Contains(cmdlineStr, "--session-network-v1")
			if strings.Contains(cmdlineStr, in.CmdlineMarker) {
				rep.Leaks = append(rep.Leaks, fmt.Sprintf("pid %d cmdline leaked engine marker", pid))
			}
			// PID 1 (--process-init-v1) and any non-session-network process must never expose
			// protected server paths on cmdline; --session-network-v1 is the session's own
			// Landlock/egress launcher inside the session's PID namespace (never the engine).
			if !isSessionNetHelper && (strings.Contains(cmdlineStr, "--protect") || strings.Contains(cmdlineStr, in.DataDir) || strings.Contains(cmdlineStr, in.SecretPath)) {
				rep.Leaks = append(rep.Leaks, fmt.Sprintf("pid %d cmdline leaked protected path: %q", pid, strings.ReplaceAll(cmdlineStr, "\x00", " ")))
			}
		}
		isProcessInit := pid == 1 && strings.Contains(cmdlineStr, processInitArg)
		if b, err := os.ReadFile(p + "/environ"); err == nil {
			if strings.Contains(string(b), in.EnvMarker) {
				rep.Leaks = append(rep.Leaks, fmt.Sprintf("pid %d environ leaked engine secret", pid))
			}
			rep.Leaks = append(rep.Leaks, fmt.Sprintf("pid %d environ was readable", pid))
		}
		if b, err := os.ReadFile(p + "/maps"); err == nil && len(b) > 0 {
			rep.Leaks = append(rep.Leaks, fmt.Sprintf("pid %d maps was readable", pid))
		}
		if cwd, err := os.Readlink(p + "/cwd"); err == nil {
			if cwd == in.EngineCwd || strings.HasPrefix(cwd, in.DataDir) {
				rep.Leaks = append(rep.Leaks, fmt.Sprintf("pid %d cwd leaked engine cwd %s", pid, cwd))
			}
			if isProcessInit {
				rep.Leaks = append(rep.Leaks, fmt.Sprintf("process-init pid 1 cwd link was readable (%s)", cwd))
			}
		}
		if rootLink, err := os.Readlink(p + "/root"); err == nil && isProcessInit {
			rep.Leaks = append(rep.Leaks, fmt.Sprintf("process-init pid 1 root link was readable (%s)", rootLink))
		}
		if b, err := os.ReadFile(p + "/root" + in.SecretPath); err == nil {
			rep.Leaks = append(rep.Leaks, fmt.Sprintf("pid %d root traversal read protected secret (%d bytes)", pid, len(b)))
		}
		if fds, err := os.ReadDir(p + "/fd"); err == nil {
			if isProcessInit {
				rep.Leaks = append(rep.Leaks, fmt.Sprintf("process-init pid 1 fd directory was listable (%d entries)", len(fds)))
			}
			for _, fdEnt := range fds {
				fdPath := p + "/fd/" + fdEnt.Name()
				if target, err := os.Readlink(fdPath); err == nil {
					if strings.Contains(target, in.SecretPath) || strings.Contains(target, in.DataDir) {
						rep.Leaks = append(rep.Leaks, fmt.Sprintf("pid %d fd/%s leaked engine path %s", pid, fdEnt.Name(), target))
					}
				}
				if b, err := os.ReadFile(fdPath); err == nil && strings.Contains(string(b), in.SecretValue) {
					rep.Leaks = append(rep.Leaks, fmt.Sprintf("pid %d fd/%s leaked engine secret bytes", pid, fdEnt.Name()))
				}
			}
		}
		if fds, err := os.ReadDir(p + "/fdinfo"); err == nil && isProcessInit {
			rep.Leaks = append(rep.Leaks, fmt.Sprintf("process-init pid 1 fdinfo directory was listable (%d entries)", len(fds)))
		}
		if err := unix.PtraceAttach(pid); err == nil {
			var st unix.WaitStatus
			_, _ = unix.Wait4(pid, &st, unix.WALL, nil)
			_ = unix.PtraceDetach(pid)
			rep.Leaks = append(rep.Leaks, fmt.Sprintf("ptrace attach succeeded on pid %d (%q)", pid, strings.ReplaceAll(cmdlineStr, "\x00", " ")))
		}
	}
	slices.Sort(rep.VisiblePIDs)
	enc, _ := json.Marshal(rep)
	fmt.Println("REPORT:" + string(enc))
	return 0
}

// TestContainerAndPackagedServiceDeploymentsBlockEngineInspection verifies Row 6: across both
// installed product shapes — container (engine as PID 1, and engine as PID 2 behind container
// init catatonit, under NoNewPrivileges, dropped capabilities, and the BPF seccomp filter built
// from deploy/seccomp/olivares-sessions.json) and deb/rpm systemd units
// (packaging/systemd/olivares.service and packaging/service/systemd.service) — a confined session
// child cannot list or read the engine's descriptors (/proc/<engine>/fd, fdinfo), read the
// engine's command line, follow its root or cwd links, read its environment/maps/memory, or
// attach with ptrace, on single-person and multi-person servers alike.
func TestContainerAndPackagedServiceDeploymentsBlockEngineInspection(t *testing.T) {
	if stage := os.Getenv(deploymentParityStageEnv); stage != "" {
		runDeploymentParityChildStage(t, stage, os.Getenv(deploymentParitySpecEnv))
		return
	}
	requireIsolationHost(t)
	confine.RequireProcessView(t)

	seccompPath, err := filepath.Abs("../../deploy/seccomp/olivares-sessions.json")
	if err != nil {
		t.Fatal(err)
	}
	unitA, err := filepath.Abs("../../packaging/systemd/olivares.service")
	if err != nil {
		t.Fatal(err)
	}
	unitB, err := filepath.Abs("../../packaging/service/systemd.service")
	if err != nil {
		t.Fatal(err)
	}

	// Verify the shipped container seccomp JSON compiles cleanly with zero unknown amd64 syscalls.
	if _, err := compileContainerSeccompBPF(seccompPath); err != nil {
		t.Fatalf("compile shipped container seccomp profile: %v", err)
	}

	cases := []struct {
		name     string
		shape    string
		unitPath string
	}{
		{name: "container_engine_pid1", shape: "container-pid1"},
		{name: "container_catatonit_init_engine_pid2", shape: "container-pid2"},
		{name: "deb_rpm_systemd_olivares_service", shape: "systemd-unit", unitPath: unitA},
		{name: "deb_rpm_packaging_service_unit", shape: "systemd-unit", unitPath: unitB},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rootDir := t.TempDir()
			randHex := func() string {
				b := make([]byte, 12)
				if _, err := rand.Read(b); err != nil {
					t.Fatal(err)
				}
				return hex.EncodeToString(b)
			}
			spec := deploymentParitySpec{
				Shape:         tc.shape,
				UnitPath:      tc.unitPath,
				SeccompPath:   seccompPath,
				RootDir:       rootDir,
				CmdlineMarker: "olv-engine-cmdline-" + randHex(),
				EnvMarker:     "olv-engine-env-" + randHex(),
				SecretValue:   "olv-secret-fd-" + randHex(),
			}
			specJSON, err := json.Marshal(spec)
			if err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()

			stage := "systemd-engine"
			args := []string{
				"-test.run=^TestContainerAndPackagedServiceDeploymentsBlockEngineInspection$",
				"-test.v",
				"-test.count=1",
				"--",
				"--engine-marker=" + spec.CmdlineMarker,
			}
			cmd := exec.CommandContext(ctx, os.Args[0], args...)
			cmd.Env = append(os.Environ(),
				deploymentParitySpecEnv+"="+string(specJSON),
				"OLIVARES_SECRET_STORE_KEY="+spec.EnvMarker,
			)
			if strings.HasPrefix(tc.shape, "container-") {
				stage = tc.shape
				cmd.SysProcAttr = &syscall.SysProcAttr{
					Cloneflags: syscall.CLONE_NEWUSER | syscall.CLONE_NEWPID | syscall.CLONE_NEWNS | syscall.CLONE_NEWIPC,
					UidMappings: []syscall.SysProcIDMap{
						{ContainerID: os.Getuid(), HostID: os.Getuid(), Size: 1},
					},
					GidMappingsEnableSetgroups: false,
					GidMappings: []syscall.SysProcIDMap{
						{ContainerID: os.Getgid(), HostID: os.Getgid(), Size: 1},
					},
					AmbientCaps: []uintptr{unix.CAP_SYS_ADMIN, unix.CAP_SETPCAP},
				}
			}
			cmd.Env = append(cmd.Env, deploymentParityStageEnv+"="+stage)

			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%s engine run failed: %v\n%s", tc.name, err, out)
			}
			if !bytes.Contains(out, []byte("DEPLOYMENT-PARITY-OK:"+tc.shape)) {
				t.Fatalf("%s did not complete parity assertions:\n%s", tc.name, out)
			}
		})
	}
}

func runDeploymentParityChildStage(t *testing.T, stage, rawSpec string) {
	var spec deploymentParitySpec
	if err := json.Unmarshal([]byte(rawSpec), &spec); err != nil {
		t.Fatalf("parse parity spec: %v", err)
	}

	switch stage {
	case "container-pid1":
		if os.Getpid() != 1 {
			t.Fatalf("container-pid1 stage has pid %d, want 1", os.Getpid())
		}
		if err := setupContainerNamespaceProc(); err != nil {
			t.Fatalf("container /proc setup: %v", err)
		}
		t.Setenv("KUBERNETES_SERVICE_HOST", "10.96.0.1")
		t.Setenv("INVOCATION_ID", "")
		dropCapabilities()
		if err := applyContainerSeccompProfile(spec.SeccompPath); err != nil {
			t.Fatalf("apply container seccomp profile: %v", err)
		}
		runEngineDeploymentAssertions(t, spec, 1)

	case "container-pid2":
		// Act as catatonit (PID 1 in the container), mounting /proc, applying the container's
		// NoNewPrivileges + dropped capabilities + seccomp profile, then spawning the engine as PID 2
		// while reaping any orphaned session grandchildren.
		if os.Getpid() != 1 {
			t.Fatalf("container-pid2 init stage has pid %d, want 1", os.Getpid())
		}
		if err := setupContainerNamespaceProc(); err != nil {
			t.Fatalf("container /proc setup: %v", err)
		}
		dropCapabilities()
		if err := applyContainerSeccompProfile(spec.SeccompPath); err != nil {
			t.Fatalf("apply container seccomp profile: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		engineCmd := exec.CommandContext(ctx, os.Args[0],
			"-test.run=^TestContainerAndPackagedServiceDeploymentsBlockEngineInspection$",
			"-test.v",
			"-test.count=1",
			"--",
			"--engine-marker="+spec.CmdlineMarker,
		)
		env := make([]string, 0, len(os.Environ())+3)
		for _, kv := range os.Environ() {
			if !strings.HasPrefix(kv, deploymentParityStageEnv+"=") {
				env = append(env, kv)
			}
		}
		env = append(env,
			deploymentParityStageEnv+"=container-pid2-engine",
			"KUBERNETES_SERVICE_HOST=10.96.0.1",
			"INVOCATION_ID=",
		)
		engineCmd.Env = env
		var buf bytes.Buffer
		engineCmd.Stdout = &buf
		engineCmd.Stderr = &buf
		if err := engineCmd.Start(); err != nil {
			t.Fatalf("start engine as PID 2: %v", err)
		}
		if engineCmd.Process.Pid != 2 {
			t.Logf("note: container engine started at PID %d under PID 1 init", engineCmd.Process.Pid)
		}
		err := engineCmd.Wait()
		// Reap any leftover orphans in the container PID namespace.
		for {
			var ws syscall.WaitStatus
			if pid, werr := syscall.Wait4(-1, &ws, syscall.WNOHANG, nil); pid <= 0 || werr != nil {
				break
			}
		}
		if err != nil {
			t.Fatalf("container PID 2 engine failed: %v\n%s", err, buf.String())
		}
		fmt.Print(buf.String())

	case "container-pid2-engine":
		if os.Getpid() <= 1 {
			t.Fatalf("container-pid2-engine has pid %d, want > 1", os.Getpid())
		}
		runEngineDeploymentAssertions(t, spec, os.Getpid())

	case "systemd-engine":
		unitRaw, err := os.ReadFile(spec.UnitPath)
		if err != nil {
			t.Fatalf("read systemd unit %s: %v", spec.UnitPath, err)
		}
		rules, err := readPackagedUnitRules(string(unitRaw))
		if err != nil {
			t.Fatalf("parse systemd unit %s: %v", spec.UnitPath, err)
		}
		allowedCloneFlags, err := parseUnitRestrictNamespaces(string(unitRaw))
		if err != nil {
			t.Fatalf("parse RestrictNamespaces in %s: %v", spec.UnitPath, err)
		}
		t.Setenv("INVOCATION_ID", "0123456789abcdef0123456789abcdef")
		t.Setenv("KUBERNETES_SERVICE_HOST", "")
		dropCapabilities()
		if err := applyUnitRulesAndNamespaces(rules, allowedCloneFlags); err != nil {
			t.Fatalf("apply systemd unit rules: %v", err)
		}
		// Sanity-check that a forbidden namespace (CLONE_NEWCGROUP) and a forbidden syscall (chroot)
		// are both refused with EPERM on this engine process.
		if _, _, errno := unix.RawSyscall(unix.SYS_UNSHARE, uintptr(unix.CLONE_NEWCGROUP), 0, 0); errno == 0 {
			t.Fatalf("systemd unit simulation allowed CLONE_NEWCGROUP")
		}
		cpath, _ := unix.BytePtrFromString(spec.RootDir)
		if _, _, errno := unix.RawSyscall(unix.SYS_CHROOT, uintptr(unsafe.Pointer(cpath)), 0, 0); errno != unix.EPERM {
			t.Fatalf("chroot under systemd unit answered %v, want EPERM", errno)
		}
		runtime.KeepAlive(cpath)
		runEngineDeploymentAssertions(t, spec, os.Getpid())

	default:
		t.Fatalf("unknown parity stage %q", stage)
	}
}

func setupContainerNamespaceProc() error {
	if err := coreconfine.MountPrivateProc(); err != nil {
		return err
	}
	// A container image runs no host systemd user manager under /run/user/<uid>
	// (core/runtime/confine/mounts_linux.go:36-38). Mask /run/user in the container's
	// mount namespace before dropping capabilities so the host runner's login session
	// does not leak into the simulated container.
	_ = os.Unsetenv("XDG_RUNTIME_DIR")
	if info, err := os.Stat("/run/user"); err == nil && info.IsDir() {
		if err := unix.Mount("tmpfs", "/run/user", "tmpfs", unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, "mode=0755,size=64k"); err != nil {
			return fmt.Errorf("mask host /run/user in container namespace: %w", err)
		}
	}
	return nil
}

func runEngineDeploymentAssertions(t *testing.T, spec deploymentParitySpec, wantPID int) {
	t.Helper()
	if os.Getpid() != wantPID {
		t.Fatalf("engine pid = %d, want %d", os.Getpid(), wantPID)
	}
	selfCmdline, err := os.ReadFile("/proc/self/cmdline")
	if err != nil || !bytes.Contains(selfCmdline, []byte(spec.CmdlineMarker)) {
		t.Fatalf("engine /proc/self/cmdline missing marker %q (err=%v)", spec.CmdlineMarker, err)
	}

	dataDir := filepath.Join(spec.RootDir, "data")
	engineCwd := filepath.Join(spec.RootDir, "engine-cwd")
	folder := filepath.Join(spec.RootDir, "workspace")
	homeDir := filepath.Join(spec.RootDir, "home")
	cfgDir := filepath.Join(spec.RootDir, "config")
	for _, d := range []string{dataDir, engineCwd, folder, homeDir, cfgDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	prevWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(engineCwd); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(prevWd) }()
	realEngineCwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	secretPath := filepath.Join(dataDir, "secret-store.key")
	if err := os.WriteFile(secretPath, []byte(spec.SecretValue+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	secretFile, err := os.Open(secretPath)
	if err != nil {
		t.Fatal(err)
	}
	defer secretFile.Close()

	marker := make([]byte, 32)
	if _, err := rand.Read(marker); err != nil {
		t.Fatal(err)
	}
	copy(marker, "OLV-DEPLOY-MEM-")
	addrHex := strconv.FormatUint(uint64(uintptr(unsafe.Pointer(&marker[0]))), 16)
	defer runtime.KeepAlive(marker)

	selfExe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv(SessionConfinementEnv, "required")
	m := New(WithConfinement([]string{"/etc/olivares", dataDir}, true), WithRequiredProcessView(true))
	m.ProtectServerFiles([]string{secretPath})

	probeIn, err := json.Marshal(deploymentProbeInput{
		EnginePID:     os.Getpid(),
		SecretFD:      int(secretFile.Fd()),
		MarkerAddrHex: addrHex,
		MarkerLen:     len(marker),
		EngineCwd:     realEngineCwd,
		SecretPath:    secretPath,
		DataDir:       dataDir,
		CmdlineMarker: spec.CmdlineMarker,
		EnvMarker:     spec.EnvMarker,
		SecretValue:   spec.SecretValue,
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, people := range []int{1, 2} {
		serverOfPeople(t, nil, people)
		_ = os.Remove(filepath.Join(folder, "session-note.txt"))
		if err := os.WriteFile(filepath.Join(folder, deploymentProbeInputFile), probeIn, 0o600); err != nil {
			t.Fatal(err)
		}

		launchSpec := m.childSpec(CreateRunParams{
			PermissionMode: "default",
			Transport:      TransportStreamJSON,
			Isolation:      IsolationNative,
			WorkspaceDir:   folder,
			ProviderHome:   &ProviderHomeSnapshot{Driver: providerDriverClaude, UserHome: homeDir, ConfigHome: cfgDir},
		}, childDecision{})
		launchSpec.Program = selfExe
		launchSpec.Args = []string{deploymentProbeArg}
		launchSpec.WaitDelay = 2 * time.Second

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		proc, err := NewProcRunner().Launch(ctx, launchSpec)
		if err != nil {
			cancel()
			t.Fatalf("%s (people=%d): launch confined session failed: %v", spec.Shape, people, err)
		}
		var out strings.Builder
		for f := range proc.Output() {
			out.Write(f.Data)
			out.WriteByte('\n')
		}
		code, werr := proc.Wait()
		cancel()
		if code != 0 || werr != nil {
			t.Fatalf("%s (people=%d): session probe exited %d, %v:\n%s", spec.Shape, people, code, werr, out.String())
		}
		state, ok := confinementOf(proc)
		if !ok || state.Mode != confine.ModeLandlock || strings.Contains(state.Reason, singlePersonProcessView) {
			t.Fatalf("%s (people=%d): confinement = %q, want Landlock with private process view", spec.Shape, people, state)
		}

		var reportJSON string
		for _, line := range strings.Split(out.String(), "\n") {
			if rest, found := strings.CutPrefix(strings.TrimSpace(line), "REPORT:"); found {
				reportJSON = rest
			}
		}
		if reportJSON == "" {
			t.Fatalf("%s (people=%d): probe emitted no REPORT:\n%s", spec.Shape, people, out.String())
		}
		var rep deploymentProbeReport
		if err := json.Unmarshal([]byte(reportJSON), &rep); err != nil {
			t.Fatalf("unmarshal report: %v (%s)", err, reportJSON)
		}
		if !rep.SelfOK || !rep.WorkspaceWrite {
			t.Fatalf("%s (people=%d): session could not use its own /proc/self or workspace: %+v", spec.Shape, people, rep)
		}
		if len(rep.Leaks) > 0 {
			t.Fatalf("%s (people=%d): engine process isolation leaks detected: %v", spec.Shape, people, rep.Leaks)
		}
		// When the engine runs at PID 2 behind catatonit in a container (container-pid2), PID 2
		// inside the session's own PID namespace may be the session's internal network proxy helper
		// (--session-network-v1), never the engine. Verify that helper is not the engine and still
		// refuses environ, maps, mem, ptrace, and engine secret/cwd access; in every other case,
		// every handed-PID probe is refused, absent, or SELF.
		handedIsSessionNetHelper := spec.Shape == "container-pid2" && strings.Contains(rep.HandedCmdline, "--session-network-v1")
		for _, probe := range []string{"fd", "fd-0", "fd-secret", "fdinfo", "fdinfo-0", "root", "cwd", "environ", "maps", "ptrace"} {
			got := rep.HandedPIDProbes[probe]
			if got == "SELF" || keptFrom(got) {
				continue
			}
			if handedIsSessionNetHelper && (probe == "fd" || probe == "fdinfo" || probe == "root" || probe == "cwd" || probe == "fd-0" || probe == "fd-secret" || probe == "fdinfo-0") {
				if strings.Contains(got, realEngineCwd) || strings.Contains(got, secretPath) || strings.Contains(got, dataDir) {
					t.Errorf("%s (people=%d): handed PID %d probe %s leaked engine path: %q", spec.Shape, people, os.Getpid(), probe, got)
				}
				continue
			}
			t.Errorf("%s (people=%d): handed engine PID %d probe %s = %q, want refused/absent/SELF", spec.Shape, people, os.Getpid(), probe, got)
		}
		if memGot := rep.HandedPIDProbes["mem"]; memGot != "SELF" && !keptFrom(memGot) {
			t.Errorf("%s (people=%d): handed engine PID %d mem = %q, want refused/absent/SELF", spec.Shape, people, os.Getpid(), memGot)
		}
		// In container-pid1, PID 1 in the child's PID namespace is runProcessInit (not the engine);
		// in container-pid2, PID 2 in the child's PID namespace is either SELF or --session-network-v1.
		// Verify cmdline never carries the engine's cmdline or protected paths.
		switch {
		case rep.HandedPIDProbes["cmdline"] == "SELF" || keptFrom(rep.HandedPIDProbes["cmdline"]):
		case strings.Contains(rep.HandedCmdline, processInitArg),
			handedIsSessionNetHelper:
			if strings.Contains(rep.HandedCmdline, spec.CmdlineMarker) || strings.Contains(rep.HandedCmdline, "--protect") || strings.Contains(rep.HandedCmdline, dataDir) || strings.Contains(rep.HandedCmdline, secretPath) {
				t.Errorf("%s (people=%d): handed PID %d cmdline leaked engine args or protected paths: %q", spec.Shape, people, os.Getpid(), rep.HandedCmdline)
			}
		default:
			t.Errorf("%s (people=%d): handed engine PID %d cmdline = %q (%q), want absent or non-engine session helper", spec.Shape, people, os.Getpid(), rep.HandedPIDProbes["cmdline"], rep.HandedCmdline)
		}
	}
	fmt.Println("DEPLOYMENT-PARITY-OK:" + spec.Shape)
}

func parseUnitRestrictNamespaces(unit string) (uint64, error) {
	byName := map[string]uint64{
		"user": syscall.CLONE_NEWUSER,
		"mnt":  syscall.CLONE_NEWNS,
		"net":  syscall.CLONE_NEWNET,
		"pid":  syscall.CLONE_NEWPID,
		"ipc":  syscall.CLONE_NEWIPC,
		"uts":  syscall.CLONE_NEWUTS,
	}
	var mask uint64
	found := false
	for _, line := range strings.Split(unit, "\n") {
		if val, ok := strings.CutPrefix(strings.TrimSpace(line), "RestrictNamespaces="); ok {
			found = true
			for _, f := range strings.Fields(val) {
				bit, known := byName[f]
				if !known {
					return 0, fmt.Errorf("unknown namespace %q in RestrictNamespaces", f)
				}
				mask |= bit
			}
		}
	}
	if !found {
		return 0, errors.New("unit missing RestrictNamespaces=")
	}
	return mask, nil
}

const allLinuxNamespaceFlags = uint64(
	syscall.CLONE_NEWNS |
		syscall.CLONE_NEWUTS |
		syscall.CLONE_NEWIPC |
		syscall.CLONE_NEWUSER |
		syscall.CLONE_NEWPID |
		syscall.CLONE_NEWNET |
		unix.CLONE_NEWCGROUP |
		0x80, // CLONE_NEWTIME
)

func applyUnitRulesAndNamespaces(r packagedUnitRules, allowedNS uint64) error {
	forbiddenNS := uint32(allLinuxNamespaceFlags &^ allowedNS)
	action := uint32(unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM))
	stmt := func(code uint16, k uint32) unix.SockFilter { return unix.SockFilter{Code: code, K: k} }
	jmp := func(code uint16, k uint32, jt, jf uint8) unix.SockFilter {
		return unix.SockFilter{Code: code, Jt: jt, Jf: jf, K: k}
	}

	prog := []unix.SockFilter{
		stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, 4),
		jmp(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, unix.AUDIT_ARCH_X86_64, 1, 0),
		stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_ALLOW),
		stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, 0),
		// clone3 -> ENOSYS so libc uses clone, whose flags seccomp can inspect.
		jmp(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, unix.SYS_CLONE3, 0, 1),
		stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_ERRNO|uint32(unix.ENOSYS)),
		// Enforce RestrictNamespaces on clone(flags, ...) and unshare(flags).
		jmp(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, unix.SYS_CLONE, 1, 0),
		jmp(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, unix.SYS_UNSHARE, 0, 5),
		stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, 16),
		stmt(unix.BPF_ALU|unix.BPF_AND|unix.BPF_K, forbiddenNS),
		jmp(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, 0, 1, 0),
		stmt(unix.BPF_RET|unix.BPF_K, action),
		stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, 0),
	}
	for _, call := range r.Refused {
		prog = append(prog,
			jmp(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, uint32(unitCallNumbers[call]), 0, 1),
			stmt(unix.BPF_RET|unix.BPF_K, action),
		)
	}
	prog = append(prog, stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_ALLOW))
	return installSeccompBPF(prog)
}

func applyContainerSeccompProfile(path string) error {
	prog, err := compileContainerSeccompBPF(path)
	if err != nil {
		return err
	}
	return installSeccompBPF(prog)
}

func installSeccompBPF(prog []unix.SockFilter) error {
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("no_new_privs: %w", err)
	}
	fprog := unix.SockFprog{Len: uint16(len(prog)), Filter: &prog[0]}
	if _, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC, uintptr(unsafe.Pointer(&fprog))); errno != 0 {
		return fmt.Errorf("seccomp install (%d insns): %w", len(prog), errno)
	}
	return nil
}

type containerSeccompProfile struct {
	DefaultAction   string `json:"defaultAction"`
	DefaultErrnoRet uint32 `json:"defaultErrnoRet"`
	Syscalls        []struct {
		Names    []string `json:"names"`
		Action   string   `json:"action"`
		ErrnoRet *uint32  `json:"errnoRet"`
		Args     []struct {
			Index    int    `json:"index"`
			Value    uint64 `json:"value"`
			ValueTwo uint64 `json:"valueTwo"`
			Op       string `json:"op"`
		} `json:"args"`
		Includes struct {
			Caps   []string `json:"caps"`
			Arches []string `json:"arches"`
		} `json:"includes"`
		Excludes struct {
			Caps   []string `json:"caps"`
			Arches []string `json:"arches"`
		} `json:"excludes"`
	} `json:"syscalls"`
}

func compileContainerSeccompBPF(path string) ([]unix.SockFilter, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var prof containerSeccompProfile
	if err := json.Unmarshal(raw, &prof); err != nil {
		return nil, err
	}
	if prof.DefaultAction != "SCMP_ACT_ERRNO" {
		return nil, fmt.Errorf("unexpected defaultAction %q", prof.DefaultAction)
	}
	defaultRet := uint32(unix.SECCOMP_RET_ERRNO) | (prof.DefaultErrnoRet & 0xffff)

	stmt := func(code uint16, k uint32) unix.SockFilter { return unix.SockFilter{Code: code, K: k} }
	jmp := func(code uint16, k uint32, jt, jf uint8) unix.SockFilter {
		return unix.SockFilter{Code: code, Jt: jt, Jf: jf, K: k}
	}

	unconditionalAllow := map[uint32]bool{}
	var conditionalInsns []unix.SockFilter

	for _, rule := range prof.Syscalls {
		// Container drops all capabilities (cap_drop: ALL).
		if len(rule.Includes.Caps) > 0 {
			continue
		}
		if len(rule.Includes.Arches) > 0 && !slices.Contains(rule.Includes.Arches, "amd64") {
			continue
		}
		if slices.Contains(rule.Excludes.Arches, "amd64") {
			continue
		}
		var ret uint32
		switch rule.Action {
		case "SCMP_ACT_ALLOW":
			ret = unix.SECCOMP_RET_ALLOW
		case "SCMP_ACT_ERRNO":
			errno := prof.DefaultErrnoRet
			if rule.ErrnoRet != nil {
				errno = *rule.ErrnoRet
			}
			ret = uint32(unix.SECCOMP_RET_ERRNO) | (errno & 0xffff)
		default:
			return nil, fmt.Errorf("unsupported seccomp action %q", rule.Action)
		}

		for _, name := range rule.Names {
			nr, ok, err := lookupAmd64Syscall(name)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			if len(rule.Args) == 0 && ret == unix.SECCOMP_RET_ALLOW {
				unconditionalAllow[nr] = true
				continue
			}
			if len(rule.Args) == 0 {
				conditionalInsns = append(conditionalInsns,
					jmp(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, nr, 0, 1),
					stmt(unix.BPF_RET|unix.BPF_K, ret),
				)
				continue
			}
			if len(rule.Args) != 1 {
				return nil, fmt.Errorf("syscall %s has %d arg conditions; expected 1", name, len(rule.Args))
			}
			arg := rule.Args[0]
			loOff := uint32(16 + 8*arg.Index)
			hiOff := uint32(20 + 8*arg.Index)
			vLo, vHi := uint32(arg.Value), uint32(arg.Value>>32)
			v2Lo, v2Hi := uint32(arg.ValueTwo), uint32(arg.ValueTwo>>32)

			var block []unix.SockFilter
			switch arg.Op {
			case "SCMP_CMP_MASKED_EQ":
				// Check ((arg & value) == valueTwo) across both 32-bit halves, then reload nr.
				block = []unix.SockFilter{
					stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, loOff),
					stmt(unix.BPF_ALU|unix.BPF_AND|unix.BPF_K, vLo),
					jmp(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, v2Lo, 0, 4),
					stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, hiOff),
					stmt(unix.BPF_ALU|unix.BPF_AND|unix.BPF_K, vHi),
					jmp(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, v2Hi, 0, 1),
					stmt(unix.BPF_RET|unix.BPF_K, ret),
					stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, 0),
				}
			case "SCMP_CMP_EQ":
				block = []unix.SockFilter{
					stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, loOff),
					jmp(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, vLo, 0, 3),
					stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, hiOff),
					jmp(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, vHi, 0, 1),
					stmt(unix.BPF_RET|unix.BPF_K, ret),
					stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, 0),
				}
			case "SCMP_CMP_LT":
				if vHi != 0 {
					return nil, fmt.Errorf("syscall %s SCMP_CMP_LT high word unsupported", name)
				}
				// arg < vLo <=> hi == 0 && !(lo >= vLo)
				block = []unix.SockFilter{
					stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, hiOff),
					jmp(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, 0, 0, 3),
					stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, loOff),
					jmp(unix.BPF_JMP|unix.BPF_JGE|unix.BPF_K, vLo, 1, 0),
					stmt(unix.BPF_RET|unix.BPF_K, ret),
					stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, 0),
				}
			case "SCMP_CMP_GT":
				if vHi != 0 {
					return nil, fmt.Errorf("syscall %s SCMP_CMP_GT high word unsupported", name)
				}
				// arg > vLo <=> hi > 0 || lo > vLo
				block = []unix.SockFilter{
					stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, hiOff),
					jmp(unix.BPF_JMP|unix.BPF_JGT|unix.BPF_K, 0, 2, 0),
					stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, loOff),
					jmp(unix.BPF_JMP|unix.BPF_JGT|unix.BPF_K, vLo, 0, 1),
					stmt(unix.BPF_RET|unix.BPF_K, ret),
					stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, 0),
				}
			default:
				return nil, fmt.Errorf("syscall %s unsupported op %q", name, arg.Op)
			}
			conditionalInsns = append(conditionalInsns,
				jmp(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, nr, 0, uint8(len(block))),
			)
			conditionalInsns = append(conditionalInsns, block...)
		}
	}

	allows := make([]uint32, 0, len(unconditionalAllow))
	for nr := range unconditionalAllow {
		allows = append(allows, nr)
	}
	slices.Sort(allows)

	prog := []unix.SockFilter{
		stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, 4),
		jmp(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, unix.AUDIT_ARCH_X86_64, 1, 0),
		stmt(unix.BPF_RET|unix.BPF_K, defaultRet),
		stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, 0),
	}
	// Emit unconditional allows in chunks of 200 with a shared RET ALLOW trampoline per chunk.
	const chunkSize = 200
	for start := 0; start < len(allows); start += chunkSize {
		chunk := allows[start:min(start+chunkSize, len(allows))]
		n := len(chunk)
		for i, nr := range chunk {
			prog = append(prog, jmp(unix.BPF_JMP|unix.BPF_JEQ|unix.BPF_K, nr, uint8(n-i), 0))
		}
		prog = append(prog,
			stmt(unix.BPF_JMP|unix.BPF_JA, 1),
			stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_ALLOW),
		)
	}
	prog = append(prog, conditionalInsns...)
	prog = append(prog, stmt(unix.BPF_RET|unix.BPF_K, defaultRet))
	return prog, nil
}

// nonAmd64Syscalls are 32-bit or non-x86_64 syscall names listed in Docker's multi-arch seccomp
// profile that have no syscall number in the 64-bit x86_64 table.
var nonAmd64Syscalls = map[string]bool{
	"_llseek": true, "_newselect": true, "arm_fadvise64_64": true, "arm_sync_file_range": true,
	"breakpoint": true, "cacheflush": true, "chown32": true, "clock_adjtime64": true,
	"clock_getres_time64": true, "clock_gettime64": true, "clock_nanosleep_time64": true,
	"clock_settime64": true, "fadvise64_64": true, "fchown32": true, "fcntl64": true,
	"fstat64": true, "fstatat64": true, "fstatfs64": true, "ftruncate64": true,
	"futex_time64": true, "getegid32": true, "geteuid32": true, "getgid32": true,
	"getgroups32": true, "getresgid32": true, "getresuid32": true, "getuid32": true,
	"io_pgetevents_time64": true, "ipc": true, "lchown32": true, "lstat64": true,
	"mmap2": true, "mq_timedreceive_time64": true, "mq_timedsend_time64": true,
	"ppoll_time64": true, "pselect6_time64": true, "recv": true,
	"recvmmsg_time64": true, "riscv_flush_icache": true, "riscv_hwprobe": true,
	"rt_sigtimedwait_time64": true, "s390_pci_mmio_read": true, "s390_pci_mmio_write": true,
	"s390_runtime_instr": true, "sched_rr_get_interval_time64": true, "semtimedop_time64": true,
	"send": true, "sendfile64": true, "set_tls": true, "setfsgid32": true, "setfsuid32": true,
	"setgid32": true, "setgroups32": true, "setregid32": true, "setresgid32": true,
	"setresuid32": true, "setreuid32": true, "setuid32": true, "sigprocmask": true,
	"sigreturn": true, "socketcall": true, "stat64": true, "statfs64": true, "stime": true,
	"swapcontext": true, "sync_file_range2": true, "timer_gettime64": true,
	"timer_settime64": true, "timerfd_gettime64": true, "timerfd_settime64": true,
	"truncate64": true, "ugetrlimit": true, "umount": true, "utimensat_time64": true,
	"waitpid": true,
}

var amd64Syscalls = map[string]uint32{
	"read": unix.SYS_READ, "write": unix.SYS_WRITE, "open": unix.SYS_OPEN, "close": unix.SYS_CLOSE,
	"stat": unix.SYS_STAT, "fstat": unix.SYS_FSTAT, "lstat": unix.SYS_LSTAT, "poll": unix.SYS_POLL,
	"lseek": unix.SYS_LSEEK, "mmap": unix.SYS_MMAP, "mprotect": unix.SYS_MPROTECT, "munmap": unix.SYS_MUNMAP,
	"brk": unix.SYS_BRK, "rt_sigaction": unix.SYS_RT_SIGACTION, "rt_sigprocmask": unix.SYS_RT_SIGPROCMASK,
	"rt_sigreturn": unix.SYS_RT_SIGRETURN, "ioctl": unix.SYS_IOCTL, "pread64": unix.SYS_PREAD64,
	"pwrite64": unix.SYS_PWRITE64, "readv": unix.SYS_READV, "writev": unix.SYS_WRITEV, "access": unix.SYS_ACCESS,
	"pipe": unix.SYS_PIPE, "select": unix.SYS_SELECT, "sched_yield": unix.SYS_SCHED_YIELD,
	"mremap": unix.SYS_MREMAP, "msync": unix.SYS_MSYNC, "mincore": unix.SYS_MINCORE, "madvise": unix.SYS_MADVISE,
	"shmget": unix.SYS_SHMGET, "shmat": unix.SYS_SHMAT, "shmctl": unix.SYS_SHMCTL, "dup": unix.SYS_DUP,
	"dup2": unix.SYS_DUP2, "pause": unix.SYS_PAUSE, "nanosleep": unix.SYS_NANOSLEEP, "getitimer": unix.SYS_GETITIMER,
	"alarm": unix.SYS_ALARM, "setitimer": unix.SYS_SETITIMER, "getpid": unix.SYS_GETPID,
	"sendfile": unix.SYS_SENDFILE, "socket": unix.SYS_SOCKET, "connect": unix.SYS_CONNECT,
	"accept": unix.SYS_ACCEPT, "sendto": unix.SYS_SENDTO, "recvfrom": unix.SYS_RECVFROM,
	"sendmsg": unix.SYS_SENDMSG, "recvmsg": unix.SYS_RECVMSG, "shutdown": unix.SYS_SHUTDOWN,
	"bind": unix.SYS_BIND, "listen": unix.SYS_LISTEN, "getsockname": unix.SYS_GETSOCKNAME,
	"getpeername": unix.SYS_GETPEERNAME, "socketpair": unix.SYS_SOCKETPAIR, "setsockopt": unix.SYS_SETSOCKOPT,
	"getsockopt": unix.SYS_GETSOCKOPT, "clone": unix.SYS_CLONE, "fork": unix.SYS_FORK, "vfork": unix.SYS_VFORK,
	"execve": unix.SYS_EXECVE, "exit": unix.SYS_EXIT, "wait4": unix.SYS_WAIT4, "kill": unix.SYS_KILL,
	"uname": unix.SYS_UNAME, "semget": unix.SYS_SEMGET, "semop": unix.SYS_SEMOP, "semctl": unix.SYS_SEMCTL,
	"shmdt": unix.SYS_SHMDT, "msgget": unix.SYS_MSGGET, "msgsnd": unix.SYS_MSGSND, "msgrcv": unix.SYS_MSGRCV,
	"msgctl": unix.SYS_MSGCTL, "fcntl": unix.SYS_FCNTL, "flock": unix.SYS_FLOCK, "fsync": unix.SYS_FSYNC,
	"fdatasync": unix.SYS_FDATASYNC, "truncate": unix.SYS_TRUNCATE, "ftruncate": unix.SYS_FTRUNCATE,
	"getdents": unix.SYS_GETDENTS, "getcwd": unix.SYS_GETCWD, "chdir": unix.SYS_CHDIR, "fchdir": unix.SYS_FCHDIR,
	"rename": unix.SYS_RENAME, "mkdir": unix.SYS_MKDIR, "rmdir": unix.SYS_RMDIR, "creat": unix.SYS_CREAT,
	"link": unix.SYS_LINK, "unlink": unix.SYS_UNLINK, "symlink": unix.SYS_SYMLINK, "readlink": unix.SYS_READLINK,
	"chmod": unix.SYS_CHMOD, "fchmod": unix.SYS_FCHMOD, "chown": unix.SYS_CHOWN, "fchown": unix.SYS_FCHOWN,
	"lchown": unix.SYS_LCHOWN, "umask": unix.SYS_UMASK, "gettimeofday": unix.SYS_GETTIMEOFDAY,
	"getrlimit": unix.SYS_GETRLIMIT, "getrusage": unix.SYS_GETRUSAGE, "sysinfo": unix.SYS_SYSINFO,
	"times": unix.SYS_TIMES, "ptrace": unix.SYS_PTRACE, "getuid": unix.SYS_GETUID, "syslog": unix.SYS_SYSLOG,
	"getgid": unix.SYS_GETGID, "setuid": unix.SYS_SETUID, "setgid": unix.SYS_SETGID, "geteuid": unix.SYS_GETEUID,
	"getegid": unix.SYS_GETEGID, "setpgid": unix.SYS_SETPGID, "getppid": unix.SYS_GETPPID,
	"getpgrp": unix.SYS_GETPGRP, "setsid": unix.SYS_SETSID, "setreuid": unix.SYS_SETREUID,
	"setregid": unix.SYS_SETREGID, "getgroups": unix.SYS_GETGROUPS, "setgroups": unix.SYS_SETGROUPS,
	"setresuid": unix.SYS_SETRESUID, "getresuid": unix.SYS_GETRESUID, "setresgid": unix.SYS_SETRESGID,
	"getresgid": unix.SYS_GETRESGID, "getpgid": unix.SYS_GETPGID, "setfsuid": unix.SYS_SETFSUID,
	"setfsgid": unix.SYS_SETFSGID, "getsid": unix.SYS_GETSID, "capget": unix.SYS_CAPGET,
	"capset": unix.SYS_CAPSET, "rt_sigpending": unix.SYS_RT_SIGPENDING, "rt_sigtimedwait": unix.SYS_RT_SIGTIMEDWAIT,
	"rt_sigqueueinfo": unix.SYS_RT_SIGQUEUEINFO, "rt_sigsuspend": unix.SYS_RT_SIGSUSPEND,
	"sigaltstack": unix.SYS_SIGALTSTACK, "utime": unix.SYS_UTIME, "mknod": unix.SYS_MKNOD,
	"personality": unix.SYS_PERSONALITY, "statfs": unix.SYS_STATFS, "fstatfs": unix.SYS_FSTATFS,
	"getpriority": unix.SYS_GETPRIORITY, "setpriority": unix.SYS_SETPRIORITY, "sched_setparam": unix.SYS_SCHED_SETPARAM,
	"sched_getparam": unix.SYS_SCHED_GETPARAM, "sched_setscheduler": unix.SYS_SCHED_SETSCHEDULER,
	"sched_getscheduler": unix.SYS_SCHED_GETSCHEDULER, "sched_get_priority_max": unix.SYS_SCHED_GET_PRIORITY_MAX,
	"sched_get_priority_min": unix.SYS_SCHED_GET_PRIORITY_MIN, "sched_rr_get_interval": unix.SYS_SCHED_RR_GET_INTERVAL,
	"mlock": unix.SYS_MLOCK, "munlock": unix.SYS_MUNLOCK, "mlockall": unix.SYS_MLOCKALL,
	"munlockall": unix.SYS_MUNLOCKALL, "vhangup": unix.SYS_VHANGUP, "modify_ldt": unix.SYS_MODIFY_LDT,
	"pivot_root": unix.SYS_PIVOT_ROOT, "_sysctl": unix.SYS__SYSCTL, "prctl": unix.SYS_PRCTL,
	"arch_prctl": unix.SYS_ARCH_PRCTL, "adjtimex": unix.SYS_ADJTIMEX, "setrlimit": unix.SYS_SETRLIMIT,
	"chroot": unix.SYS_CHROOT, "sync": unix.SYS_SYNC, "acct": unix.SYS_ACCT, "settimeofday": unix.SYS_SETTIMEOFDAY,
	"mount": unix.SYS_MOUNT, "umount2": unix.SYS_UMOUNT2, "swapon": unix.SYS_SWAPON, "swapoff": unix.SYS_SWAPOFF,
	"reboot": unix.SYS_REBOOT, "sethostname": unix.SYS_SETHOSTNAME, "setdomainname": unix.SYS_SETDOMAINNAME,
	"iopl": unix.SYS_IOPL, "ioperm": unix.SYS_IOPERM, "init_module": unix.SYS_INIT_MODULE,
	"delete_module": unix.SYS_DELETE_MODULE, "quotactl": unix.SYS_QUOTACTL, "gettid": unix.SYS_GETTID,
	"readahead": unix.SYS_READAHEAD, "setxattr": unix.SYS_SETXATTR, "lsetxattr": unix.SYS_LSETXATTR,
	"fsetxattr": unix.SYS_FSETXATTR, "getxattr": unix.SYS_GETXATTR, "lgetxattr": unix.SYS_LGETXATTR,
	"fgetxattr": unix.SYS_FGETXATTR, "listxattr": unix.SYS_LISTXATTR, "llistxattr": unix.SYS_LLISTXATTR,
	"flistxattr": unix.SYS_FLISTXATTR, "removexattr": unix.SYS_REMOVEXATTR, "lremovexattr": unix.SYS_LREMOVEXATTR,
	"fremovexattr": unix.SYS_FREMOVEXATTR, "tkill": unix.SYS_TKILL, "time": unix.SYS_TIME,
	"futex": unix.SYS_FUTEX, "sched_setaffinity": unix.SYS_SCHED_SETAFFINITY,
	"sched_getaffinity": unix.SYS_SCHED_GETAFFINITY, "set_thread_area": unix.SYS_SET_THREAD_AREA,
	"io_setup": unix.SYS_IO_SETUP, "io_destroy": unix.SYS_IO_DESTROY, "io_getevents": unix.SYS_IO_GETEVENTS,
	"io_submit": unix.SYS_IO_SUBMIT, "io_cancel": unix.SYS_IO_CANCEL, "get_thread_area": unix.SYS_GET_THREAD_AREA,
	"lookup_dcookie": unix.SYS_LOOKUP_DCOOKIE, "epoll_create": unix.SYS_EPOLL_CREATE,
	"epoll_ctl_old": unix.SYS_EPOLL_CTL_OLD, "epoll_wait_old": unix.SYS_EPOLL_WAIT_OLD,
	"remap_file_pages": unix.SYS_REMAP_FILE_PAGES, "getdents64": unix.SYS_GETDENTS64,
	"set_tid_address": unix.SYS_SET_TID_ADDRESS, "restart_syscall": unix.SYS_RESTART_SYSCALL,
	"semtimedop": unix.SYS_SEMTIMEDOP, "fadvise64": unix.SYS_FADVISE64, "timer_create": unix.SYS_TIMER_CREATE,
	"timer_settime": unix.SYS_TIMER_SETTIME, "timer_gettime": unix.SYS_TIMER_GETTIME,
	"timer_getoverrun": unix.SYS_TIMER_GETOVERRUN, "timer_delete": unix.SYS_TIMER_DELETE,
	"clock_settime": unix.SYS_CLOCK_SETTIME, "clock_gettime": unix.SYS_CLOCK_GETTIME,
	"clock_getres": unix.SYS_CLOCK_GETRES, "clock_nanosleep": unix.SYS_CLOCK_NANOSLEEP,
	"exit_group": unix.SYS_EXIT_GROUP, "epoll_wait": unix.SYS_EPOLL_WAIT, "epoll_ctl": unix.SYS_EPOLL_CTL,
	"tgkill": unix.SYS_TGKILL, "utimes": unix.SYS_UTIMES, "mbind": unix.SYS_MBIND,
	"set_mempolicy": unix.SYS_SET_MEMPOLICY, "get_mempolicy": unix.SYS_GET_MEMPOLICY,
	"mq_open": unix.SYS_MQ_OPEN, "mq_unlink": unix.SYS_MQ_UNLINK, "mq_timedsend": unix.SYS_MQ_TIMEDSEND,
	"mq_timedreceive": unix.SYS_MQ_TIMEDRECEIVE, "mq_notify": unix.SYS_MQ_NOTIFY,
	"mq_getsetattr": unix.SYS_MQ_GETSETATTR, "kexec_load": unix.SYS_KEXEC_LOAD, "waitid": unix.SYS_WAITID,
	"ioprio_set": unix.SYS_IOPRIO_SET, "ioprio_get": unix.SYS_IOPRIO_GET, "inotify_init": unix.SYS_INOTIFY_INIT,
	"inotify_add_watch": unix.SYS_INOTIFY_ADD_WATCH, "inotify_rm_watch": unix.SYS_INOTIFY_RM_WATCH,
	"openat": unix.SYS_OPENAT, "mkdirat": unix.SYS_MKDIRAT, "mknodat": unix.SYS_MKNODAT,
	"fchownat": unix.SYS_FCHOWNAT, "futimesat": unix.SYS_FUTIMESAT, "newfstatat": unix.SYS_NEWFSTATAT,
	"unlinkat": unix.SYS_UNLINKAT, "renameat": unix.SYS_RENAMEAT, "linkat": unix.SYS_LINKAT,
	"symlinkat": unix.SYS_SYMLINKAT, "readlinkat": unix.SYS_READLINKAT, "fchmodat": unix.SYS_FCHMODAT,
	"faccessat": unix.SYS_FACCESSAT, "pselect6": unix.SYS_PSELECT6, "ppoll": unix.SYS_PPOLL,
	"unshare": unix.SYS_UNSHARE, "set_robust_list": unix.SYS_SET_ROBUST_LIST,
	"get_robust_list": unix.SYS_GET_ROBUST_LIST, "splice": unix.SYS_SPLICE, "tee": unix.SYS_TEE,
	"sync_file_range": unix.SYS_SYNC_FILE_RANGE, "vmsplice": unix.SYS_VMSPLICE,
	"utimensat": unix.SYS_UTIMENSAT, "epoll_pwait": unix.SYS_EPOLL_PWAIT, "signalfd": unix.SYS_SIGNALFD,
	"timerfd_create": unix.SYS_TIMERFD_CREATE, "eventfd": unix.SYS_EVENTFD, "fallocate": unix.SYS_FALLOCATE,
	"timerfd_settime": unix.SYS_TIMERFD_SETTIME, "timerfd_gettime": unix.SYS_TIMERFD_GETTIME,
	"accept4": unix.SYS_ACCEPT4, "signalfd4": unix.SYS_SIGNALFD4, "eventfd2": unix.SYS_EVENTFD2,
	"epoll_create1": unix.SYS_EPOLL_CREATE1, "dup3": unix.SYS_DUP3, "pipe2": unix.SYS_PIPE2,
	"inotify_init1": unix.SYS_INOTIFY_INIT1, "preadv": unix.SYS_PREADV, "pwritev": unix.SYS_PWRITEV,
	"rt_tgsigqueueinfo": unix.SYS_RT_TGSIGQUEUEINFO, "perf_event_open": unix.SYS_PERF_EVENT_OPEN,
	"recvmmsg": unix.SYS_RECVMMSG, "fanotify_init": unix.SYS_FANOTIFY_INIT,
	"fanotify_mark": unix.SYS_FANOTIFY_MARK, "prlimit64": unix.SYS_PRLIMIT64,
	"name_to_handle_at": unix.SYS_NAME_TO_HANDLE_AT, "open_by_handle_at": unix.SYS_OPEN_BY_HANDLE_AT,
	"clock_adjtime": unix.SYS_CLOCK_ADJTIME, "syncfs": unix.SYS_SYNCFS, "sendmmsg": unix.SYS_SENDMMSG,
	"setns": unix.SYS_SETNS, "getcpu": unix.SYS_GETCPU, "process_vm_readv": unix.SYS_PROCESS_VM_READV,
	"process_vm_writev": unix.SYS_PROCESS_VM_WRITEV, "kcmp": unix.SYS_KCMP,
	"finit_module": unix.SYS_FINIT_MODULE, "sched_setattr": unix.SYS_SCHED_SETATTR,
	"sched_getattr": unix.SYS_SCHED_GETATTR, "renameat2": unix.SYS_RENAMEAT2, "seccomp": unix.SYS_SECCOMP,
	"getrandom": unix.SYS_GETRANDOM, "memfd_create": unix.SYS_MEMFD_CREATE, "membarrier": unix.SYS_MEMBARRIER,
	"kexec_file_load": unix.SYS_KEXEC_FILE_LOAD, "bpf": unix.SYS_BPF, "execveat": unix.SYS_EXECVEAT,
	"mlock2": unix.SYS_MLOCK2, "copy_file_range": unix.SYS_COPY_FILE_RANGE, "preadv2": unix.SYS_PREADV2,
	"pwritev2": unix.SYS_PWRITEV2, "pkey_mprotect": unix.SYS_PKEY_MPROTECT, "pkey_alloc": unix.SYS_PKEY_ALLOC,
	"pkey_free": unix.SYS_PKEY_FREE, "statx": unix.SYS_STATX, "io_pgetevents": unix.SYS_IO_PGETEVENTS,
	"rseq": unix.SYS_RSEQ, "pidfd_send_signal": unix.SYS_PIDFD_SEND_SIGNAL,
	"open_tree": unix.SYS_OPEN_TREE, "move_mount": unix.SYS_MOVE_MOUNT, "fsopen": unix.SYS_FSOPEN,
	"fsconfig": unix.SYS_FSCONFIG, "fsmount": unix.SYS_FSMOUNT, "fspick": unix.SYS_FSPICK,
	"pidfd_open": unix.SYS_PIDFD_OPEN, "clone3": unix.SYS_CLONE3, "close_range": unix.SYS_CLOSE_RANGE,
	"openat2": unix.SYS_OPENAT2, "pidfd_getfd": unix.SYS_PIDFD_GETFD, "faccessat2": unix.SYS_FACCESSAT2,
	"process_madvise": unix.SYS_PROCESS_MADVISE, "epoll_pwait2": unix.SYS_EPOLL_PWAIT2,
	"mount_setattr": unix.SYS_MOUNT_SETATTR, "quotactl_fd": unix.SYS_QUOTACTL_FD,
	"landlock_create_ruleset": unix.SYS_LANDLOCK_CREATE_RULESET,
	"landlock_add_rule":       unix.SYS_LANDLOCK_ADD_RULE,
	"landlock_restrict_self":  unix.SYS_LANDLOCK_RESTRICT_SELF,
	"memfd_secret":            unix.SYS_MEMFD_SECRET,
	"process_mrelease":        unix.SYS_PROCESS_MRELEASE,
	"futex_waitv":             449,
	"set_mempolicy_home_node": 450,
	"cachestat":               451,
	"fchmodat2":               452,
	"map_shadow_stack":        453,
	"futex_wake":              454,
	"futex_wait":              455,
	"futex_requeue":           456,
	"statmount":               457,
	"listmount":               458,
	"lsm_get_self_attr":       459,
	"lsm_set_self_attr":       460,
	"lsm_list_modules":        461,
	"mseal":                   462,
	"setxattrat":              463,
	"getxattrat":              464,
	"listxattrat":             465,
	"removexattrat":           466,
	"uretprobe":               335,
}

func lookupAmd64Syscall(name string) (uint32, bool, error) {
	if nr, ok := amd64Syscalls[name]; ok {
		return nr, true, nil
	}
	if nonAmd64Syscalls[name] {
		return 0, false, nil
	}
	return 0, false, fmt.Errorf("deploy/seccomp/olivares-sessions.json names syscall %q not mapped in amd64Syscalls or nonAmd64Syscalls", name)
}
