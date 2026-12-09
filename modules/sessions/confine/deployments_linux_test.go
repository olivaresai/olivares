// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// On a server of two or more people a confined child is started only with a private view of
// processes, and refused where the host cannot give one. So every deployment the product
// ships must let that view be built: these tests read the shipped unit and the shipped seccomp
// profile and fail when one of them stops allowing what the launch chain asks of the kernel.
// A later tightening then fails here, not on a customer's second account.

// viewNamespaces are the namespace types the launch chain clones, by the name systemd gives
// each in RestrictNamespaces=: the user and mount namespaces of every confined child
// (core/runtime/confine, enterMountNamespace), the network namespace of a session's network
// boundary (egress.Wrap), and the PID and IPC namespaces of the private view (the session
// guard's process init).
var viewNamespaces = map[string]uintptr{
	"user": syscall.CLONE_NEWUSER, "mnt": syscall.CLONE_NEWNS, "net": syscall.CLONE_NEWNET,
	"pid": syscall.CLONE_NEWPID, "ipc": syscall.CLONE_NEWIPC,
}

func repoFile(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// routeNamespaces are the namespace types the session's route to the network asks of the unit
// beyond viewNamespaces: pasta, which the engine runs under the unit, puts its own daemon in new
// mount, IPC, UTS and PID namespaces and refuses to start when one is denied (measured on
// Ubuntu 24.04 and AlmaLinux 10: "unshare: Operation not permitted").
var routeNamespaces = map[string]uintptr{"uts": syscall.CLONE_NEWUTS}

// TestThePackagedUnitAllowsTheNamespacesOfAConfinedChild: RestrictNamespaces= of the unit the
// packages and the appliance install names every namespace type the launch chain clones and
// the session's route needs, and no other.
func TestThePackagedUnitAllowsTheNamespacesOfAConfinedChild(t *testing.T) {
	for _, unit := range []string{"packaging/service/systemd.service", "packaging/systemd/olivares.service"} {
		var allowed []string
		for _, line := range strings.Split(string(repoFile(t, unit)), "\n") {
			if value, ok := strings.CutPrefix(strings.TrimSpace(line), "RestrictNamespaces="); ok {
				allowed = strings.Fields(value)
			}
		}
		for name := range viewNamespaces {
			if !slices.Contains(allowed, name) {
				t.Errorf("%s: RestrictNamespaces=%s does not allow the %q namespace, which a confined child is started in; with two or more people every session is refused", unit, strings.Join(allowed, " "), name)
			}
		}
		for name := range routeNamespaces {
			if !slices.Contains(allowed, name) {
				t.Errorf("%s: RestrictNamespaces=%s does not allow the %q namespace, which pasta needs; a session gets no route to the network", unit, strings.Join(allowed, " "), name)
			}
		}
		for _, name := range allowed {
			_, view := viewNamespaces[name]
			_, route := routeNamespaces[name]
			if !view && !route {
				t.Errorf("%s: RestrictNamespaces allows the %q namespace, which neither a confined child nor the session's route asks for", unit, name)
			}
		}
	}
}

// TestThePackagedUnitGivesTheSessionRouteWhatItNeeds: a session's route to the network (git
// over SSH, any TCP or UDP) is pasta or slirp4netns, which the engine starts under the unit.
// Measured on the 1.0.0 packages (Ubuntu 24.04 and 26.04, Debian 13, AlmaLinux 10): with
// PrivateDevices= alone /dev/net/tun is missing from the engine's /dev and the session has no
// route; bound in without DeviceAllow=, open() of it fails with EPERM; pasta then refuses to
// start without pivot_root and umount2. The unit keeps PrivateDevices= and chroot refused, and
// gives the device read and write only, never mknod.
func TestThePackagedUnitGivesTheSessionRouteWhatItNeeds(t *testing.T) {
	for _, unit := range []string{"packaging/service/systemd.service", "packaging/systemd/olivares.service"} {
		set := map[string][]string{}
		for _, line := range strings.Split(string(repoFile(t, unit)), "\n") {
			if name, value, ok := strings.Cut(strings.TrimSpace(line), "="); ok && !strings.HasPrefix(name, "#") {
				set[name] = append(set[name], value)
			}
		}
		if !slices.Equal(set["PrivateDevices"], []string{"true"}) {
			t.Errorf("%s: PrivateDevices=%v, want true: only /dev/net/tun is added to the engine's /dev", unit, set["PrivateDevices"])
		}
		if !slices.Equal(set["BindPaths"], []string{"-/dev/net/tun"}) {
			t.Errorf("%s: BindPaths=%v, want -/dev/net/tun alone (optional: a host without the device still starts)", unit, set["BindPaths"])
		}
		if !slices.Equal(set["DeviceAllow"], []string{"/dev/net/tun rw"}) {
			t.Errorf("%s: DeviceAllow=%v, want /dev/net/tun rw alone (no mknod, no other device)", unit, set["DeviceAllow"])
		}
		if _, ok := set["DevicePolicy"]; ok {
			t.Errorf("%s: DevicePolicy=%v: PrivateDevices= already makes the policy closed", unit, set["DevicePolicy"])
		}
		admitted := map[string]bool{}
		for _, value := range set["SystemCallFilter"] {
			if strings.HasPrefix(value, "~") {
				for _, name := range strings.Fields(strings.TrimPrefix(value, "~")) {
					admitted[name] = false
				}
				continue
			}
			for _, name := range strings.Fields(value) {
				admitted[name] = true
			}
		}
		for _, name := range []string{"pivot_root", "umount2"} {
			if !admitted[name] {
				t.Errorf("%s: SystemCallFilter= does not admit %s by name after the refused groups; pasta refuses to start without it", unit, name)
			}
		}
		if admitted["chroot"] {
			t.Errorf("%s: SystemCallFilter= admits chroot, which no session route asks for", unit)
		}
	}
}

// procCoveringLines are the unit directives that put mounts over entries of /proc. Measured
// on a system unit with the unit's other lines (systemd 257 on AlmaLinux 10, systemd 255 on
// Ubuntu 24.04): with either of them alone the kernel refuses the mount of a /proc in the
// child's own namespaces (EPERM), because an entry of the /proc it starts from is covered.
var procCoveringLines = []string{"ProtectKernelTunables", "ProtectKernelLogs"}

// keptReadOnly are the kernel filesystems ProtectKernelTunables= made read-only outside /proc
// (measured as root in the unit: a new directory in each is refused with EROFS).
var keptReadOnly = []string{"/sys/fs/bpf", "/sys/kernel/debug", "/sys/kernel/tracing"}

// TestThePackagedUnitLeavesItsProcUncovered: the packaged unit sets none of the directives
// that cover entries of /proc, so the first process of a session's private view can mount the
// session's own; and it keeps read-only what ProtectKernelTunables= made read-only elsewhere.
func TestThePackagedUnitLeavesItsProcUncovered(t *testing.T) {
	for _, unit := range []string{"packaging/service/systemd.service", "packaging/systemd/olivares.service"} {
		set := map[string][]string{}
		for _, line := range strings.Split(string(repoFile(t, unit)), "\n") {
			if name, value, ok := strings.Cut(strings.TrimSpace(line), "="); ok && !strings.HasPrefix(name, "#") {
				set[name] = append(set[name], value)
			}
		}
		for _, name := range procCoveringLines {
			for _, value := range set[name] {
				if value != "false" && value != "no" {
					t.Errorf("%s: %s=%s covers entries of /proc: the kernel then refuses a session a /proc of its own, and with two or more people every session is refused", unit, name, value)
				}
			}
		}
		var readOnly []string
		for _, path := range strings.Fields(strings.Join(set["ReadOnlyPaths"], " ")) {
			readOnly = append(readOnly, strings.TrimPrefix(path, "-"))
		}
		for _, path := range keptReadOnly {
			if !slices.Contains(readOnly, path) {
				t.Errorf("%s: ReadOnlyPaths= does not name %s, which ProtectKernelTunables= kept read-only before it left the unit", unit, path)
			}
		}
		for _, path := range readOnly {
			if path == "/proc" || strings.HasPrefix(path, "/proc/") {
				t.Errorf("%s: ReadOnlyPaths= names %s: a mount over an entry of /proc makes the kernel refuse a session its own /proc", unit, path)
			}
		}
	}
}

// seccompRule is one rule of a Docker seccomp profile.
type seccompRule struct {
	Names  []string `json:"names"`
	Action string   `json:"action"`
	Args   []struct {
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
}

// allowedBy reports whether the profile allows the call for a process that holds no
// capability, on amd64 and arm64: the engine's container drops them all. It reads rules whose
// conditions are each on another argument, as the clone rule's one is.
func allowedBy(t *testing.T, rules []seccompRule, name string, args map[int]uint64) bool {
	t.Helper()
	for _, r := range rules {
		if !slices.Contains(r.Names, name) || r.Action != "SCMP_ACT_ALLOW" || len(r.Includes.Caps) > 0 || len(r.Includes.Arches) > 0 {
			continue // a rule for a process with a capability, or for another architecture
		}
		matches := true
		for _, a := range r.Args {
			if a.Op != "SCMP_CMP_MASKED_EQ" {
				t.Fatalf("%s: a rule compares with %s, which this test does not read", name, a.Op)
			}
			matches = matches && args[a.Index]&a.Value == a.ValueTwo
		}
		if matches {
			return true
		}
	}
	return false
}

// TestTheShippedSeccompProfileAllowsTheNamespacesOfAConfinedChild: the profile the image
// ships, and Compose and the documented docker run select, allows the clone of a confined
// child with each of its namespaces, and still refuses the namespaces no confined child asks
// for. (Its mount rules were measured, not read: under runc the mounts of the view pass them.)
func TestTheShippedSeccompProfileAllowsTheNamespacesOfAConfinedChild(t *testing.T) {
	var profile struct {
		Syscalls []seccompRule `json:"syscalls"`
	}
	if err := json.Unmarshal(repoFile(t, "deploy/seccomp/olivares-sessions.json"), &profile); err != nil {
		t.Fatal(err)
	}
	var every uint64
	for name, flag := range viewNamespaces {
		every |= uint64(flag)
		if !allowedBy(t, profile.Syscalls, "clone", map[int]uint64{0: uint64(flag) | uint64(syscall.SIGCHLD)}) {
			t.Errorf("the profile refuses a clone into a new %s namespace, which a confined child is started in", name)
		}
	}
	if !allowedBy(t, profile.Syscalls, "clone", map[int]uint64{0: every | uint64(syscall.SIGCHLD)}) {
		t.Errorf("the profile refuses the clone of a confined child with all its namespaces (flags %#x)", every)
	}
	for name, flag := range map[string]uint64{"UTS": syscall.CLONE_NEWUTS, "cgroup": unix.CLONE_NEWCGROUP} {
		if allowedBy(t, profile.Syscalls, "clone", map[int]uint64{0: flag}) {
			t.Errorf("the profile allows a clone into a new %s namespace, which no confined child asks for", name)
		}
	}
}

// TestTheShippedContainerFilesKeepNonRootAndSessionConfinementProfiles ensures both Dockerfiles
// and the shipped Compose file run the engine non-root, carry the seccomp and AppArmor session
// profiles, drop capabilities, enable no-new-privileges, and leave /proc uncovered for session
// PID namespaces.
func TestTheShippedContainerFilesKeepNonRootAndSessionConfinementProfiles(t *testing.T) {
	for _, df := range []string{"Dockerfile", "packaging/container/Dockerfile.release"} {
		body := string(repoFile(t, df))
		for _, want := range []string{
			"USER 65532:65532",
			"deploy/seccomp/olivares-sessions.json",
			"deploy/apparmor/olivares-sessions.conf",
			"/usr/libexec/catatonit/catatonit",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("%s does not contain %q", df, want)
			}
		}
	}
	compose := string(repoFile(t, "deploy/compose/docker-compose.yml"))
	for _, want := range []string{
		`user: "65532:65532"`,
		"no-new-privileges:true",
		"seccomp=../seccomp/olivares-sessions.json",
		"systempaths=unconfined",
		"- ALL",
	} {
		if !strings.Contains(compose, want) {
			t.Errorf("deploy/compose/docker-compose.yml does not contain %q", want)
		}
	}
}

// TestTheShippedSeccompProfileAllowsTheSessionNetworkRouter: the Compose container mounts
// /dev/net/tun and runs pasta (or slirp4netns where AppArmor refuses pasta's pivot_root) as
// UID 65532 with all capabilities dropped. The profile must allow setns into the session
// helper's user and network namespaces and pasta's self-sandboxing calls (unshare, mount,
// pivot_root, umount2 MNT_DETACH), while keeping cgroup/time namespaces and forced unmounts
// denied.
func TestTheShippedSeccompProfileAllowsTheSessionNetworkRouter(t *testing.T) {
	var profile struct {
		Syscalls []seccompRule `json:"syscalls"`
	}
	if err := json.Unmarshal(repoFile(t, "deploy/seccomp/olivares-sessions.json"), &profile); err != nil {
		t.Fatal(err)
	}
	for name, ns := range map[string]uint64{
		"open descriptor (0)": 0,
		"user":                syscall.CLONE_NEWUSER,
		"net":                 syscall.CLONE_NEWNET,
		"mnt":                 syscall.CLONE_NEWNS,
	} {
		if !allowedBy(t, profile.Syscalls, "setns", map[int]uint64{1: ns}) {
			t.Errorf("the profile refuses setns(%s), which pasta and slirp4netns need to enter the session's namespace", name)
		}
	}
	for name, ns := range map[string]uint64{
		"pid":    syscall.CLONE_NEWPID,
		"ipc":    syscall.CLONE_NEWIPC,
		"uts":    syscall.CLONE_NEWUTS,
		"cgroup": unix.CLONE_NEWCGROUP,
		"time":   unix.CLONE_NEWTIME,
	} {
		if allowedBy(t, profile.Syscalls, "setns", map[int]uint64{1: ns}) {
			t.Errorf("the profile allows setns(%s), which no session network router asks for", name)
		}
	}
	pastaUnshare := uint64(syscall.CLONE_NEWNS | syscall.CLONE_NEWUTS | syscall.CLONE_NEWIPC | syscall.CLONE_NEWPID)
	if !allowedBy(t, profile.Syscalls, "unshare", map[int]uint64{0: pastaUnshare}) {
		t.Errorf("the profile refuses unshare(%#x), which pasta calls to isolate its daemon", pastaUnshare)
	}
	for name, flag := range map[string]uint64{"cgroup": unix.CLONE_NEWCGROUP, "time": unix.CLONE_NEWTIME, "files": syscall.CLONE_FILES} {
		if allowedBy(t, profile.Syscalls, "unshare", map[int]uint64{0: flag}) {
			t.Errorf("the profile allows unshare(%s), which no session network router asks for", name)
		}
	}
	if !allowedBy(t, profile.Syscalls, "pivot_root", nil) {
		t.Error("the profile refuses pivot_root, which pasta calls to jail its daemon in an empty tmpfs")
	}
	if !allowedBy(t, profile.Syscalls, "umount2", map[int]uint64{1: uint64(syscall.MNT_DETACH | unix.UMOUNT_NOFOLLOW)}) {
		t.Error("the profile refuses umount2(MNT_DETACH|UMOUNT_NOFOLLOW), which pasta calls after pivot_root")
	}
	for name, flag := range map[string]uint64{"plain (0)": 0, "MNT_FORCE": syscall.MNT_FORCE, "MNT_EXPIRE": syscall.MNT_EXPIRE} {
		if allowedBy(t, profile.Syscalls, "umount2", map[int]uint64{1: flag}) {
			t.Errorf("the profile allows umount2(%s), which stays denied", name)
		}
	}
	for name, flags := range map[string]uint64{
		"pasta unbindable tree":  uint64(syscall.MS_REC | syscall.MS_UNBINDABLE),
		"pasta empty ro tmpfs":   uint64(syscall.MS_RDONLY | syscall.MS_NOSUID | syscall.MS_NODEV | syscall.MS_NOEXEC),
		"session /proc view":     uint64(syscall.MS_NOSUID | syscall.MS_NODEV | syscall.MS_NOEXEC),
		"helper private tree":    uint64(syscall.MS_REC | syscall.MS_PRIVATE),
		"helper ro bind remount": uint64(syscall.MS_BIND | syscall.MS_REMOUNT | syscall.MS_RDONLY | syscall.MS_NOSUID | syscall.MS_NODEV),
	} {
		if !allowedBy(t, profile.Syscalls, "mount", map[int]uint64{3: flags}) {
			t.Errorf("the profile refuses mount(%s, %#x)", name, flags)
		}
	}
	for name, flags := range map[string]uint64{
		"ro without nosuid": uint64(syscall.MS_RDONLY | syscall.MS_NODEV | syscall.MS_NOEXEC),
		"suid-honoring":     0,
		"remount":           uint64(syscall.MS_REMOUNT | syscall.MS_RDONLY | syscall.MS_NOSUID),
		"move":              uint64(syscall.MS_MOVE | syscall.MS_NOSUID),
	} {
		if allowedBy(t, profile.Syscalls, "mount", map[int]uint64{3: flags}) {
			t.Errorf("the profile allows mount(%s, %#x), which must stay denied", name, flags)
		}
	}
}
