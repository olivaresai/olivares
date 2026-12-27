// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// hostStopping reports whether this host is going down, as its system manager says it: from the
// moment a reboot or a power off is queued, before any unit is stopped. False when there is no
// systemd to ask or it does not answer.
func hostStopping(ctx context.Context) bool {
	systemctl, err := exec.LookPath("systemctl")
	if err != nil || !systemdBooted() {
		return false
	}
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, systemctl, "is-system-running") // #nosec G204 -- a fixed tool found on PATH, no shell
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	cmd.Stdout = &out
	if err := startInDomain(cmd, confine.EngineDomain); err != nil {
		return false
	}
	_ = cmd.Wait() // it exits 1 for every state but running
	return strings.TrimSpace(out.String()) == "stopping"
}

// scopeProbeTimeout bounds the one-shot scope that checks the ceilings are accepted.
const scopeProbeTimeout = 10 * time.Second

// steeringEnv are the variables that change how the first stages of the scope chain
// (env, systemd-run) run or whom they talk to. They run with the session's
// environment before the session's confinement applies, so those variables are
// given to the program by the last env stage and kept from the first ones.
var steeringEnv = []string{"LD_", "DBUS_SESSION_BUS_ADDRESS=", "SYSTEMD_"}

// sessionRuntimeDir is the runtime directory systemd-run finds the engine user's user
// manager through: the one XDG_RUNTIME_DIR names, else the user's own. "" when the
// engine's user has no user manager (no bus there).
func sessionRuntimeDir() string {
	if dirs := confine.UserBusDirs(); len(dirs) > 0 {
		return dirs[0]
	}
	return ""
}

// runtimeDirLookup resolves the engine user's runtime directory; tests stand in for it so a host's
// own /run/user/<uid>/bus does not hide an absent user manager.
var runtimeDirLookup = sessionRuntimeDir

// sessionScope makes cmd start inside a transient systemd scope that carries the
// ceilings: when a session takes more memory than MemoryMax (swap included) the kernel
// kills it alone, and past TasksMax it cannot fork, while the engine, the console and
// every other session keep running. systemd-run execs the program in place, so the
// process the engine started is still the session and Stop still reaches it.
//
// hidden says the session's mount namespace takes the user manager's bus away from it
// (every confined command is built to take it away, whatever limits it has).
// The scope needs that bus and the session must not have it, so a session that cannot
// be kept away from it gets no scope; that does not close the bus to it, which only
// the hiding does.
//
// It returns the state of the ceilings for this launch and, when they are missing, why. The
// state is off when no ceiling was asked for, and shared when the host has no systemd (a
// container: the operator's container limits apply there); the command is then left as it
// was. On a host that has systemd but cannot make the scope for the engine's user, or cannot
// keep the session away from its user manager, it is left as it was too, and the state is
// missing with the reason: an honest limit, not a refusal. A user manager is what lets the
// engine's user make a scope: `loginctl enable-linger <user>` for a service account.
//
// systemd-run finds that manager's bus through XDG_RUNTIME_DIR, which a session's
// environment does not carry. systemd-run gets its own value, and the scope's environment
// stage (runScopeEnv, the engine's own program in place of env) gives the program back the
// one it had (or none), so the program's environment is unchanged. Under the Olivares
// SELinux policy the whole chain keeps the engine's domain (startSession).
func sessionScope(cmd *exec.Cmd, memoryMax, tasksMax string, hidden bool) (state, reason string) {
	if memoryMax == "" && tasksMax == "" {
		return CeilingsOff, ""
	}
	systemdRun, err := exec.LookPath("systemd-run")
	if err != nil {
		return withoutSystemd(false)
	}
	runtimeDir := runtimeDirLookup()
	if runtimeDir == "" && !systemdBooted() {
		return withoutSystemd(true)
	}
	envBin, err := exec.LookPath("env")
	if err != nil {
		return CeilingsMissing, "this host has no env, which gives systemd-run its environment"
	}
	missing := func(why string) (string, string) { return CeilingsMissing, why }
	switch {
	case runtimeDir == "":
		return missing("the engine's user has no user manager (no runtime directory)")
	case !hidden:
		return missing("the session cannot be kept away from its user manager (it needs Landlock and a mount namespace of its own)")
	case !filepath.IsAbs(cmd.Path) || strings.Contains(cmd.Path, "="):
		return missing("its program path cannot be given to env")
	}
	// systemd-run executes the stage itself, from the session's user namespace: through a
	// descriptor of the engine's own image it gets among its files (confine.OwnImage), and the
	// stage then starts the guard from its own image (confine.SelfImage).
	image, err := confine.OwnImage()
	if err != nil {
		return missing("the engine's program cannot be opened for the scope's environment stage: " + err.Error())
	}
	scope := []string{systemdRun}
	if os.Geteuid() != 0 {
		scope = append(scope, "--user")
	}
	scope = append(scope, "--scope", "--quiet")
	if memoryMax != "" {
		// Without swap a runaway session is killed at the ceiling instead of slowing the host.
		scope = append(scope, "-p", "MemoryMax="+memoryMax, "-p", "MemorySwapMax=0")
	}
	if tasksMax != "" {
		scope = append(scope, "-p", "TasksMax="+tasksMax)
	}

	// One scope that does nothing, with the same ceilings: systemd itself says whether
	// this user can make a scope and whether it takes these values.
	ctx, cancel := context.WithTimeout(context.Background(), scopeProbeTimeout)
	defer cancel()
	probe := exec.CommandContext(ctx, scope[0], append(scope[1:], "--", envBin, "true")...) // #nosec G204 -- fixed tools found on PATH, ceilings are systemd property values, no shell
	probe.Env = []string{"PATH=" + os.Getenv("PATH"), "XDG_RUNTIME_DIR=" + runtimeDir}
	if ns := scopeNamespaces(cmd); ns != 0 {
		// systemd-run runs where the command's first process runs: in its user and mount
		// namespaces (the guard keeps a private view of processes below itself, so the scope
		// is asked for from the engine's). The probe asks from the same place.
		probe.SysProcAttr = &syscall.SysProcAttr{
			Cloneflags:                 ns | syscall.CLONE_NEWUSER,
			UidMappings:                []syscall.SysProcIDMap{{ContainerID: os.Getuid(), HostID: os.Getuid(), Size: 1}},
			GidMappings:                []syscall.SysProcIDMap{{ContainerID: os.Getgid(), HostID: os.Getgid(), Size: 1}},
			GidMappingsEnableSetgroups: false,
		}
	}
	var stderr bytes.Buffer
	probe.Stderr = &stderr
	// systemd-run runs in the engine's own domain, as the launch's does (startSession): under the Olivares policy the
	// engine's command domain, which a plain exec of it would enter, may not reach the user manager.
	err = startInDomain(probe, confine.EngineDomain)
	if err == nil {
		err = probe.Wait()
	}
	if err != nil {
		reason, _, _ := strings.Cut(strings.TrimSpace(stderr.String()), "\n")
		if reason == "" {
			reason = err.Error()
		}
		return missing(reason)
	}

	// systemd-run gets the environment without what steers it, and the runtime directory it
	// finds the manager through; the program gets all of it back from the environment stage,
	// minus what a scope adds, with the XDG_RUNTIME_DIR it had or none. The stage takes its
	// removals before its assignments, as env does.
	restore := []string{"-u", "INVOCATION_ID", "-u", "XDG_RUNTIME_DIR"}
	var first, assigned []string
	for _, kv := range cmd.Environ() {
		switch {
		case strings.HasPrefix(kv, "XDG_RUNTIME_DIR="):
			restore = []string{"-u", "INVOCATION_ID"}
			assigned = append(assigned, kv)
		case isSteeringEnv(kv):
			assigned = append(assigned, kv)
		default:
			first = append(first, kv)
		}
	}
	restore = append(restore, assigned...)
	cmd.Env = append(first, "XDG_RUNTIME_DIR="+runtimeDir)
	cmd.ExtraFiles = append(cmd.ExtraFiles, image)
	self := "/proc/self/fd/" + strconv.Itoa(2+len(cmd.ExtraFiles))
	argv := append(scope, "--", self, confine.HelperArg, scopeEnvArg)
	argv = append(argv, restore...)
	argv = append(argv, "--", cmd.Path)
	if len(cmd.Args) > 1 {
		argv = append(argv, cmd.Args[1:]...)
	}
	cmd.Path, cmd.Args = systemdRun, argv
	return CeilingsApplied, ""
}

// hostRoot is where the host's files are read; tests stand in for it.
var hostRoot = "/"

// systemdBooted reports whether systemd is running as PID 1 on this host (/run/systemd/system
// exists). A container image can ship the systemd-run binary without booting systemd as its init.
func systemdBooted() bool {
	fi, err := os.Stat(filepath.Join(hostRoot, "run", "systemd", "system"))
	return err == nil && fi.IsDir()
}

// withoutSystemd is what a host without a running systemd gives a session: no scope of its own, so
// no ceilings of its own. The sessions share the limits of a container only where the engine is
// shown to run in one (containerSignal); anywhere else they run without any, and the reason says
// what the host's init offers instead.
func withoutSystemd(hasSystemdRun bool) (state, reason string) {
	if signal := containerSignal(); signal != "" {
		return CeilingsShared, "the engine runs in a container (" + signal + "), with no systemd to give a session a scope of its own: every session shares the container's limits"
	}
	if fi, err := os.Stat(filepath.Join(hostRoot, "run", "openrc")); err == nil && fi.IsDir() {
		return CeilingsMissing, "this host runs OpenRC, not systemd: no systemd scope gives a session its own ceilings"
	}
	if hasSystemdRun {
		return CeilingsMissing, "systemd is not running on this host (no /run/systemd/system): no systemd scope gives a session its own ceilings"
	}
	return CeilingsMissing, "this host has no systemd-run: no systemd scope gives a session its own ceilings"
}

// containerSignal names what shows that the engine runs in a container, or "" when nothing does:
// Docker's /.dockerenv, Podman's /run/.containerenv, the KUBERNETES_SERVICE_HOST the kubelet sets in
// every pod, or the container= that systemd-nspawn, LXC and Podman set for PID 1 (read where this
// account may read it).
func containerSignal() string {
	for _, f := range []string{".dockerenv", filepath.Join("run", ".containerenv")} {
		if _, err := os.Stat(filepath.Join(hostRoot, f)); err == nil {
			return "/" + f
		}
	}
	if os.Getenv("KUBERNETES_SERVICE_HOST") != "" {
		return "KUBERNETES_SERVICE_HOST in the engine's environment"
	}
	if raw, err := os.ReadFile(filepath.Join(hostRoot, "proc", "1", "environ")); err == nil {
		for _, kv := range bytes.Split(raw, []byte{0}) {
			if v, ok := bytes.CutPrefix(kv, []byte("container=")); ok && len(v) > 0 {
				return "container=" + string(v) + " in PID 1's environment"
			}
		}
	}
	return ""
}

// scopeNamespaces are the namespaces cmd's first process is started in that the probe repeats.
func scopeNamespaces(cmd *exec.Cmd) uintptr {
	if cmd.SysProcAttr == nil {
		return 0
	}
	return cmd.SysProcAttr.Cloneflags & (syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS | syscall.CLONE_NEWPID)
}

func isSteeringEnv(kv string) bool {
	for _, prefix := range steeringEnv {
		if strings.HasPrefix(kv, prefix) {
			return true
		}
	}
	return false
}

// scopeEnvArg selects the scope's environment stage among the private reexec stages
// (runScopeEnv).
const scopeEnvArg = "--scope-env-v1"

// parseScopeEnvArgs reads the scope's environment stage's arguments: its flag, "-u NAME" for each
// variable it removes and "NAME=VALUE" for each it sets, "--", then the program's absolute path
// and its arguments (argv).
func parseScopeEnvArgs(args []string) (env []scopeEnvChange, argv []string, err error) {
	args = args[1:]
	for len(args) > 0 && args[0] != "--" {
		switch name, value, assign := strings.Cut(args[0], "="); {
		case args[0] == "-u" && len(args) > 1:
			env = append(env, scopeEnvChange{unset: true, name: args[1]})
			args = args[2:]
		case assign && name != "":
			env = append(env, scopeEnvChange{name: name, value: value})
			args = args[1:]
		default:
			return nil, nil, fmt.Errorf(": unexpected argument %q", args[0])
		}
	}
	if len(args) < 2 || !filepath.IsAbs(args[1]) {
		return nil, nil, errors.New("names no program to run")
	}
	return env, args[1:], nil
}

// scopeEnvChange is one change the scope's environment stage makes, in the order it is given.
type scopeEnvChange struct {
	unset       bool
	name, value string
}

// handlesScopeEnv reports whether args select the scope's environment stage.
func handlesScopeEnv(args []string) bool { return len(args) > 0 && args[0] == scopeEnvArg }

// runScopeEnv is the stage systemd-run runs in the session's scope, in place of env: args are
// its flag, then "-u NAME" for each variable it removes and "NAME=VALUE" for each it sets,
// "--", the program's path and its arguments. It gives itself that environment and execs the
// program with it, keeping its descriptors; it is the engine's own program, so under the
// Olivares SELinux policy the chain keeps the engine's domain up to the guard. A return means
// the program did not run.
func runScopeEnv(args []string) int {
	// The descriptor systemd-run executed this stage through (sessionScope) goes no further.
	if fd, ok := confine.ImageDescriptor(os.Args[0]); ok {
		syscall.CloseOnExec(fd)
	}
	env, argv, err := parseScopeEnvArgs(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "olivares: the session scope's environment stage", err)
		return 126
	}
	for _, v := range env {
		if v.unset {
			_ = os.Unsetenv(v.name)
		} else {
			_ = os.Setenv(v.name, v.value)
		}
	}
	args = append([]string{""}, argv...)
	err = syscall.Exec(args[1], args[1:], os.Environ()) // #nosec G204 -- the guard the engine built the chain for
	fmt.Fprintf(os.Stderr, "olivares: the session scope's environment stage could not run %s: %v\n", args[1], err)
	return 126
}
