// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// fakeRestProbe makes the check of the read-only mounts run script (sh -c) instead of the engine,
// in a process that has made no check yet.
func fakeRestProbe(t *testing.T, script func(n int64) string) *atomic.Int64 {
	t.Helper()
	var calls atomic.Int64
	saved := restProbeHelper
	restHost.Lock()
	dir, given, refused, last := restHost.dir, restHost.given, restHost.refused, restHost.last
	restHost.dir, restHost.given, restHost.refused, restHost.last = "", false, nil, nil
	restHost.Unlock()
	restProbeHelper = func(ctx context.Context, _ string) (*exec.Cmd, error) {
		return exec.CommandContext(ctx, "/bin/sh", "-c", script(calls.Add(1))), nil
	}
	t.Cleanup(func() {
		restProbeHelper = saved
		restHost.Lock()
		restHost.dir, restHost.given, restHost.refused, restHost.last = dir, given, refused, last
		restHost.Unlock()
	})
	return &calls
}

func wrapTrue(t *testing.T) (*exec.Cmd, State, error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "/bin/true")
	state, err := Wrap(cmd, Policy{ReadOnly: []string{"/usr"}})
	return cmd, state, err
}

var mountRefused = fmt.Sprintf("echo make the mount namespace private: permission denied; exit %d", mountRefusedExit)

// A host that gives a child its namespaces and refuses the mount call in them started sessions before
// the read-only mounts: it goes on starting them, confined by Landlock, and each says what it lacks.
// The engine asks once, when it starts.
func TestAHostThatRefusesTheMountCallStartsChildrenThatSaySo(t *testing.T) {
	requireLandlock(t)
	calls := fakeRestProbe(t, func(int64) string { return mountRefused })
	if err := CheckRestReadOnly(t.TempDir()); err == nil || err.Error() != "make the mount namespace private: permission denied" {
		t.Fatalf("CheckRestReadOnly = %v, want the refused call and the kernel's answer", err)
	}
	if given, err := RestReadOnlyAnswer(); given || err == nil {
		t.Fatalf("RestReadOnlyAnswer = %v, %v after the check was refused", given, err)
	}
	for range 2 {
		cmd, state, err := wrapTrue(t)
		if err != nil {
			t.Fatalf("a launch on that host = %v, want it started", err)
		}
		if !strings.Contains(state.Reason, "make the mount namespace private: permission denied") || !strings.Contains(state.Reason, "Landlock alone") {
			t.Errorf("the child's confinement says %q, want the refused mounts and what is left", state.Reason)
		}
		if !IsWrapped(cmd) || slices.Contains(cmd.Args, mountsArg) {
			t.Errorf("command %q, want the confinement helper with no mount layer", cmd.Args)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("the host was asked %d times, want once", n)
	}
}

// serve --data-dir may name a directory relative to where it was run: the refusal is final there too.
func TestTheCheckOfARelativeDataDirectoryIsFinal(t *testing.T) {
	requireLandlock(t)
	calls := fakeRestProbe(t, func(int64) string { return mountRefused })
	root := realPath(t.TempDir())
	t.Chdir(root)
	if err := os.Mkdir("data", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := CheckRestReadOnly("./data"); err == nil {
		t.Fatal("the check succeeded")
	}
	if restHost.dir != filepath.Join(root, "data") {
		t.Errorf("the check was made on %q", restHost.dir)
	}
	if _, state, err := wrapTrue(t); err != nil || !strings.Contains(state.Reason, "Landlock alone") || calls.Load() != 1 {
		t.Errorf("the next launch = %v (%q) after %d checks, want it started without the mounts", err, state.Reason, calls.Load())
	}
}

// A mount that cannot be opened is left writable only when no way leads to it or it holds nothing
// that is to be kept read-only.
func TestAMountThatCannotBeOpenedAndHoldsAReadOnlyPathStopsTheLaunch(t *testing.T) {
	unopened := "/" + strings.Repeat("n", 300) // ENAMETOOLONG
	hidden := filepath.Join(t.TempDir(), "gone")
	for _, c := range []struct {
		name, point string
		readOnly    []string
		stops       bool
	}{
		{"holds a read-only path", unopened, []string{unopened + "/data"}, true},
		{"is one itself", unopened, []string{unopened}, true},
		{"holds none", unopened, []string{"/data"}, false},
		{"hidden under another", hidden, []string{hidden + "/data"}, false},
	} {
		err := RestReadOnly{ReadOnly: c.readOnly}.makeReadOnly(mountEntry{point: c.point})
		if (err != nil) != c.stops || err != nil && !errors.Is(err, unix.ENAMETOOLONG) {
			t.Errorf("%s: %v, want it to stop the launch: %v", c.name, err, c.stops)
		}
	}
}

// Any other failure says nothing about the mount call: that launch is refused, whatever its text,
// and the next one asks again.
func TestAnyOtherFailureRefusesTheLaunchAndTheNextOneTriesAgain(t *testing.T) {
	requireLandlock(t)
	for name, script := range map[string]string{
		"another step, with the same words": "echo make the mount namespace private: permission denied; exit 126",
		"too many namespaces":               "echo fork/exec: no space left on device; exit 1",
		"killed":                            "kill -9 $$",
	} {
		t.Run(name, func(t *testing.T) {
			calls := fakeRestProbe(t, func(n int64) string {
				if n <= 2 {
					return script
				}
				return "exit 0"
			})
			if err := CheckRestReadOnly(t.TempDir()); err == nil {
				t.Fatal("the check succeeded")
			}
			if given, err := RestReadOnlyAnswer(); given || err != nil {
				t.Fatalf("RestReadOnlyAnswer = %v, %v, want no answer yet", given, err)
			}
			var host *HostLimitError
			if cmd, _, err := wrapTrue(t); !errors.As(err, &host) || cmd.Path != "/bin/true" {
				t.Fatalf("Wrap = %v (%s), want the launch refused and the command unchanged", err, cmd.Path)
			}
			// The host gives the mounts now, and that is final.
			for range 2 {
				if cmd, state, err := wrapTrue(t); err != nil || state.Reason != "" || !slices.Contains(cmd.Args, mountsArg) {
					t.Fatalf("the next launch = %+v, %v (%q), want the read-only mounts", state, err, cmd.Args)
				}
			}
			if given, err := RestReadOnlyAnswer(); !given || err != nil {
				t.Errorf("RestReadOnlyAnswer = %v, %v after a launch got the mounts, want them given", given, err)
			}
			if n := calls.Load(); n != 3 {
				t.Errorf("the host was asked %d times, want three", n)
			}
		})
	}
}

// Only the engine's own check, on a directory no child may write, decides that a host refuses the
// mounts.
func TestAProcessThatMadeNoCheckDoesNotStartWithoutTheMounts(t *testing.T) {
	requireLandlock(t)
	fakeRestProbe(t, func(int64) string { return mountRefused })
	if _, _, err := wrapTrue(t); err == nil {
		t.Fatal("a child started without the mounts in a process that made no check")
	}
	if given, err := RestReadOnlyAnswer(); given || err != nil {
		t.Fatalf("RestReadOnlyAnswer = %v, %v, want none", given, err)
	}
}

// The helper's exit code tells the refused mount call from everything else.
func TestTheProbeTellsARefusedMountCallByItsExitCode(t *testing.T) {
	self, err := SelfImage()
	if err != nil {
		t.Fatal(err)
	}
	exit := func(dir string) int {
		t.Helper()
		out, err := exec.CommandContext(t.Context(), self, HelperArg, mountsRestProbeArg, dir).CombinedOutput()
		var status *exec.ExitError
		if !errors.As(err, &status) {
			t.Fatalf("probe of %s: %v: %s", dir, err, out)
		}
		return status.ExitCode()
	}
	if unix.Geteuid() == 0 {
		t.Skip("root is not refused a mount")
	}
	// Outside a user namespace of its own the kernel answers mount(2) with EPERM.
	if got := exit(t.TempDir()); got != mountRefusedExit {
		t.Errorf("a refused mount call exits %d, want %d", got, mountRefusedExit)
	}
	if MountsUnavailable() == nil {
		if err := runProbe(t.TempDir()+"/missing", restProbeHelper); err == nil || errors.As(err, new(*mountRefusal)) {
			t.Errorf("a probe on a directory that is not there = %v, want a failure that is no refusal", err)
		}
		if err := runProbe(realPath(t.TempDir()), restProbeHelper); err != nil {
			t.Errorf("the probe on a host that gives the mounts = %v", err)
		}
	}
}

// The check at the start makes the mounts a launch makes, all of them: SELinux lets a container remount
// one file system and not another, so an answer from the data directory alone said yes on a host where
// every launch then failed. A mount the host refuses to remount is made read-only by mount_setattr;
// one it refuses by both calls is the host's refusal, named. A message queue's mount and a network
// mount that does not answer are left as they are.
func TestTheCheckAtTheStartMakesEveryMountOfALaunch(t *testing.T) {
	const child = "OLIVARES_TEST_REST_MOUNTS"
	root := os.Getenv(child)
	if root == "" {
		if err := MountsUnavailable(); err != nil {
			RequireConfined(t, err)
		}
		root = realPath(t.TempDir())
		for _, name := range []string{"data", "refused", "mqueue"} {
			if err := os.Mkdir(filepath.Join(root, name), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		for _, c := range []string{"setattr", "both", "unanswering"} {
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), self, "-test.run=^"+t.Name()+"$", "-test.v")
			cmd.Env = append(os.Environ(), child+"="+root, child+"_CASE="+c)
			enterMountNamespace(cmd)
			cmd.SysProcAttr.Cloneflags |= unix.CLONE_NEWIPC
			if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "--- PASS") {
				t.Errorf("%s: %v\n%s", c, err, out)
			}
		}
		return
	}
	data, refused, queue := root+"/data", root+"/refused", root+"/mqueue"
	if err := privateNamespace(); err != nil {
		t.Fatal(err)
	}
	if err := bindItself(refused, nil); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mount("mqueue", queue, "mqueue", unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, ""); err != nil {
		t.Fatal(err)
	}
	was, setattr := remountMount, mountSetattr
	tried := 0
	remountMount = func(fd int, flags uintptr) error {
		switch at, _ := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", fd)); at {
		case refused, queue:
			tried++
			return unix.EACCES
		}
		return was(fd, flags)
	}
	var unanswering []string
	kept := false
	switch os.Getenv(child + "_CASE") {
	case "both":
		mountSetattr = func(int, string, uint, *unix.MountAttr) error { return unix.EPERM }
		err := tryRest(data, nil)
		var call *mountError
		if !errors.As(err, &call) || !errors.Is(err, unix.EACCES) || !strings.Contains(err.Error(), refused) {
			t.Fatalf("a mount refused by both calls = %v, want the host's refusal of %s", err, refused)
		}
		return
	case "unanswering":
		mountSetattr = func(int, string, uint, *unix.MountAttr) error { return unix.EPERM }
		unanswering, kept = []string{refused}, true
	case "setattr":
		mountSetattr = setattr
	}
	if err := tryRest(data, unanswering); err != nil {
		t.Fatalf("the check = %v, want the mounts given", err)
	}
	if want := map[bool]int{false: 1, true: 0}[kept]; tried != want {
		t.Errorf("%d refused remounts were tried, want %d", tried, want)
	}
	table, err := mountTable()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range table {
		if m.point == refused && m.readOnly() == kept || m.point == data && !m.readOnly() || m.point == queue && m.readOnly() {
			t.Errorf("%s is read-only: %v", m.point, m.readOnly())
		}
	}
}

// A network mount that does not answer is left as it is, and the child says so. One that holds a path
// the child must find read-only is waited for longer, and without an answer the child does not start.
func TestANetworkMountThatDoesNotAnswer(t *testing.T) {
	requireLandlock(t)
	fakeRestProbe(t, func(int64) string { return "exit 0" })
	short, long, points, ask := networkMountWait, heldMountWait, writableNetworkMounts, askMount
	networkMountWait, heldMountWait = 20*time.Millisecond, 600*time.Millisecond
	release := make(chan struct{})
	t.Cleanup(func() {
		close(release)
		networkMountWait, heldMountWait, writableNetworkMounts, askMount = short, long, points, ask
	})
	root := realPath(t.TempDir())
	silent, slow, data := root+"/silent", root+"/slow", root+"/data"
	mounts := []string{silent, slow}
	writableNetworkMounts = func() []string { return mounts }
	answer := func(point string) {
		if point == slow {
			time.Sleep(200 * time.Millisecond)
			return
		}
		<-release
	}
	askMount = func(point string) { answer(point) }
	launch := func(p Policy) (State, error) {
		return Wrap(exec.CommandContext(t.Context(), "/bin/true"), p)
	}
	state, err := launch(Policy{ReadOnly: []string{"/usr"}, Protect: []string{data}})
	if err != nil || !strings.Contains(state.Reason, silent) || !strings.Contains(state.Reason, "did not answer") {
		t.Fatalf("beside a silent mount = %+v, %v, want the child started and told", state, err)
	}
	if state, err = launch(Policy{ReadOnly: []string{"/usr"}, Protect: []string{slow + "/data"}}); err != nil || strings.Contains(state.Reason, slow) {
		t.Fatalf("a slow mount that holds a protected path = %+v, %v, want it waited for", state, err)
	}
	var host *HostLimitError
	if _, err = launch(Policy{ReadOnly: []string{"/usr"}, Protect: []string{silent + "/data"}}); !errors.As(err, &host) || !strings.Contains(err.Error(), silent) {
		t.Fatalf("a silent mount that holds a protected path = %v, want the child refused", err)
	}
}

// Where the host refuses the namespaces themselves, nothing starts without them, and the refusal names
// what a container is missing: the seccomp profile answers EPERM and AppArmor EACCES, and each has its own
// file in the image and its own option.
func TestARefusedNamespaceNamesTheProfileThatRefusedIt(t *testing.T) {
	requireLandlock(t)
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.0.0.1") // the engine runs in a container
	const (
		seccomp  = "--security-opt seccomp=olivares-sessions.json"
		apparmor = "--security-opt apparmor=olivares-sessions"
	)
	for _, c := range []struct {
		name  string
		errno unix.Errno
		names []string
		wrong string
	}{
		{"seccomp", unix.EPERM, []string{"operation not permitted", "/usr/share/olivares/olivares-sessions.json", seccomp, "INSTALL.md"}, apparmor},
		{"AppArmor", unix.EACCES, []string{"permission denied", "/usr/share/olivares/olivares-sessions.conf", apparmor, "INSTALL.md"}, seccomp},
	} {
		t.Run(c.name, func(t *testing.T) {
			fakeRestProbe(t, func(int64) string { return "" })
			restProbeHelper = func(ctx context.Context, _ string) (*exec.Cmd, error) {
				cmd := exec.CommandContext(ctx, "/proc/self/exe")
				cmd.Err = &os.PathError{Op: "fork/exec", Path: "/proc/self/exe", Err: c.errno} // what Start answers
				return cmd, nil
			}
			err := CheckRestReadOnly(t.TempDir())
			if _, refused := RestReadOnlyAnswer(); err == nil || refused != nil {
				t.Fatalf("CheckRestReadOnly = %v, refused %v, want a failure that is not the mount call's", err, refused)
			}
			var host *HostLimitError
			cmd, _, err := wrapTrue(t)
			if !errors.As(err, &host) || cmd.Path != "/bin/true" {
				t.Fatalf("Wrap = %v (%s), want the launch refused and the command unchanged", err, cmd.Path)
			}
			for _, want := range c.names {
				if !strings.Contains(host.Msg, want) {
					t.Errorf("the refusal does not name %q: %s", want, host.Msg)
				}
			}
			if strings.Contains(host.Msg, c.wrong) {
				t.Errorf("the refusal asks for %q, which refused nothing: %s", c.wrong, host.Msg)
			}
		})
	}
}
