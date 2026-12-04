// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux && amd64

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The packaged unit (packaging/systemd/olivares.service) puts one system call filter on the
// engine, and so on everything the engine starts: a person's shell and every program they
// run in it. This test reads the unit's SystemCallFilter= and SystemCallErrorNumber= lines,
// puts the same rules on a process of its own with the kernel's seccomp, and has that
// process be the engine: it opens a person's terminal, which must take a command, run an
// ordinary tool that asks for something the unit refuses, and exit 0.
//
// What it models is the part of the filter that names refused calls: the two groups the
// unit takes out of its allow list, less the calls it admits by name, and what happens to
// a caller of a refused call (ended, or told EPERM). The allow list itself
// (@system-service) is systemd's own table and is not modeled: scripts/install-route-journey.sh
// holds the whole unit on real systems. A filter line this test cannot read fails it, so
// the unit cannot change its rules without this test following.

const packagedUnitPath = "../../packaging/systemd/olivares.service"

// packagedUnitRulesEnv hands the rules to the process that stands in for the engine.
const packagedUnitRulesEnv = "OLIVARES_TEST_PACKAGED_UNIT_RULES"

// packagedUnitRules is what the unit does with the calls it refuses.
type packagedUnitRules struct {
	// Refused are the calls the unit takes out of its allow list and does not admit again.
	Refused []string
	// Errno is what a refused call answers (SystemCallErrorNumber=); 0 ends the caller.
	Errno int
}

func (r packagedUnitRules) String() string {
	if r.Errno == 0 {
		return fmt.Sprintf("%d refused calls, each ending its caller with SIGSYS", len(r.Refused))
	}
	return fmt.Sprintf("%d refused calls, each answering errno %d", len(r.Refused), r.Errno)
}

// unitCallGroups are systemd's @privileged and @resources as systemd 255 and 257 expand
// them on x86-64 (`systemctl show olivares -p SystemCallFilter` on Debian 13, Ubuntu 24.04
// and AlmaLinux 10 allows none of these but the two the unit admits by name).
var unitCallGroups = map[string][]string{
	"@privileged": {
		"chown", "fchown", "fchownat", "lchown", // @chown
		"adjtimex", "clock_adjtime", "clock_settime", "settimeofday", // @clock
		"delete_module", "finit_module", "init_module", // @module
		"ioperm", "iopl", // @raw-io
		"kexec_file_load", "kexec_load", "reboot", // @reboot
		"swapoff", "swapon", // @swap
		"_sysctl", "acct", "bpf", "capset", "chroot", "fanotify_init", "fanotify_mark", "nfsservctl",
		"open_by_handle_at", "pivot_root", "quotactl", "quotactl_fd", "setdomainname", "setfsuid",
		"setgroups", "sethostname", "setresuid", "setreuid", "setuid", "vhangup",
	},
	"@resources": {
		"ioprio_set", "mbind", "migrate_pages", "move_pages", "sched_setaffinity", "sched_setattr",
		"sched_setparam", "sched_setscheduler", "set_mempolicy", "set_mempolicy_home_node", "setpriority", "setrlimit",
	},
}

var unitCallNumbers = map[string]uintptr{
	"chown": unix.SYS_CHOWN, "fchown": unix.SYS_FCHOWN, "fchownat": unix.SYS_FCHOWNAT, "lchown": unix.SYS_LCHOWN,
	"adjtimex": unix.SYS_ADJTIMEX, "clock_adjtime": unix.SYS_CLOCK_ADJTIME, "clock_settime": unix.SYS_CLOCK_SETTIME, "settimeofday": unix.SYS_SETTIMEOFDAY,
	"delete_module": unix.SYS_DELETE_MODULE, "finit_module": unix.SYS_FINIT_MODULE, "init_module": unix.SYS_INIT_MODULE,
	"ioperm": unix.SYS_IOPERM, "iopl": unix.SYS_IOPL,
	"kexec_file_load": unix.SYS_KEXEC_FILE_LOAD, "kexec_load": unix.SYS_KEXEC_LOAD, "reboot": unix.SYS_REBOOT,
	"swapoff": unix.SYS_SWAPOFF, "swapon": unix.SYS_SWAPON,
	"_sysctl": unix.SYS__SYSCTL, "acct": unix.SYS_ACCT, "bpf": unix.SYS_BPF, "capset": unix.SYS_CAPSET, "chroot": unix.SYS_CHROOT,
	"fanotify_init": unix.SYS_FANOTIFY_INIT, "fanotify_mark": unix.SYS_FANOTIFY_MARK, "nfsservctl": unix.SYS_NFSSERVCTL,
	"open_by_handle_at": unix.SYS_OPEN_BY_HANDLE_AT, "pivot_root": unix.SYS_PIVOT_ROOT, "quotactl": unix.SYS_QUOTACTL, "quotactl_fd": unix.SYS_QUOTACTL_FD,
	"setdomainname": unix.SYS_SETDOMAINNAME, "setfsuid": unix.SYS_SETFSUID, "setgroups": unix.SYS_SETGROUPS, "sethostname": unix.SYS_SETHOSTNAME,
	"setresuid": unix.SYS_SETRESUID, "setreuid": unix.SYS_SETREUID, "setuid": unix.SYS_SETUID, "vhangup": unix.SYS_VHANGUP,
	"ioprio_set": unix.SYS_IOPRIO_SET, "mbind": unix.SYS_MBIND, "migrate_pages": unix.SYS_MIGRATE_PAGES, "move_pages": unix.SYS_MOVE_PAGES,
	"sched_setaffinity": unix.SYS_SCHED_SETAFFINITY, "sched_setattr": unix.SYS_SCHED_SETATTR, "sched_setparam": unix.SYS_SCHED_SETPARAM,
	"sched_setscheduler": unix.SYS_SCHED_SETSCHEDULER, "set_mempolicy": unix.SYS_SET_MEMPOLICY, "set_mempolicy_home_node": unix.SYS_SET_MEMPOLICY_HOME_NODE,
	"setpriority": unix.SYS_SETPRIORITY, "setrlimit": unix.SYS_SETRLIMIT,
}

// personsOwnCalls are the calls the container's profile (deploy/seccomp/olivares-sessions.json)
// admits without a capability and a person's ordinary tools make on their own identity, files
// and processes: chown and chgrp to an owner or group they already have, taskset, ionice, a
// program that sets the identity it already holds or its own limits. With an empty
// CapabilityBoundingSet= and NoNewPrivileges=true none of them changes an owner, an identity,
// a hard limit or a real-time class: the kernel refuses each of those without a capability.
var personsOwnCalls = []string{
	"chown", "fchown", "fchownat", "lchown",
	"setuid", "setreuid", "setresuid", "setfsuid", "setgroups",
	"setrlimit", "sched_setaffinity", "ioprio_set", "setpriority",
}

// unitAllowList is the unit's first filter line. Its calls are systemd's to expand; this test
// only checks the line is still the one it was written against.
const unitAllowList = "@system-service landlock_create_ruleset landlock_add_rule landlock_restrict_self"

// readPackagedUnitRules reads the unit's filter the way systemd applies it: in order, a
// ~ line takes calls out of the allow list and a later plain line puts a call back.
func readPackagedUnitRules(unit string) (packagedUnitRules, error) {
	var rules packagedUnitRules
	refused := map[string]bool{}
	first := true
	for _, line := range strings.Split(unit, "\n") {
		if value, ok := strings.CutPrefix(line, "SystemCallErrorNumber="); ok {
			switch value {
			case "EPERM":
				rules.Errno = int(unix.EPERM)
			default:
				return rules, fmt.Errorf("SystemCallErrorNumber=%s: this test knows EPERM only", value)
			}
			continue
		}
		value, ok := strings.CutPrefix(line, "SystemCallFilter=")
		if !ok {
			continue
		}
		switch {
		case first:
			if value != unitAllowList {
				return rules, fmt.Errorf("the unit's allow list is %q, this test was written against %q", value, unitAllowList)
			}
			first = false
		case strings.HasPrefix(value, "~"):
			for _, name := range strings.Fields(value[1:]) {
				calls, known := unitCallGroups[name]
				if _, single := unitCallNumbers[name]; single {
					calls, known = []string{name}, true
				}
				if !known {
					return rules, fmt.Errorf("the unit refuses %s, which this test does not know: add its calls to unitCallGroups", name)
				}
				for _, call := range calls {
					refused[call] = true
				}
			}
		default:
			for _, name := range strings.Fields(value) {
				if strings.HasPrefix(name, "@") || strings.Contains(name, ":") {
					return rules, fmt.Errorf("the unit admits %s, a form this test does not read", name)
				}
				delete(refused, name) // a call outside the refused groups (mount) was never in the set
			}
		}
	}
	if first {
		return rules, fmt.Errorf("the unit has no SystemCallFilter= line")
	}
	for call := range refused {
		rules.Refused = append(rules.Refused, call)
	}
	slices.Sort(rules.Refused)
	return rules, nil
}

// apply puts the rules on this process and everything it starts, as the unit does for the
// engine: a seccomp filter on every thread, which a child inherits and cannot take off.
func (r packagedUnitRules) apply() error {
	action := uint32(unix.SECCOMP_RET_KILL_PROCESS)
	if r.Errno != 0 {
		action = unix.SECCOMP_RET_ERRNO | uint32(r.Errno)
	}
	stmt := func(code uint16, k uint32) unix.SockFilter { return unix.SockFilter{Code: code, K: k} }
	jeq := func(k uint32, jt, jf uint8) unix.SockFilter {
		return unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jt: jt, Jf: jf, K: k}
	}
	// struct seccomp_data: the call's number at offset 0, the architecture at offset 4.
	prog := []unix.SockFilter{
		stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, 4),
		jeq(unix.AUDIT_ARCH_X86_64, 1, 0),
		stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_ALLOW), // another ABI: its numbers are not these
		stmt(unix.BPF_LD|unix.BPF_W|unix.BPF_ABS, 0),
	}
	for _, call := range r.Refused {
		prog = append(prog, jeq(uint32(unitCallNumbers[call]), 0, 1), stmt(unix.BPF_RET|unix.BPF_K, action))
	}
	prog = append(prog, stmt(unix.BPF_RET|unix.BPF_K, unix.SECCOMP_RET_ALLOW))
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil { // the unit: NoNewPrivileges=true
		return fmt.Errorf("no_new_privs: %w", err)
	}
	fprog := unix.SockFprog{Len: uint16(len(prog)), Filter: &prog[0]}
	if _, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC, uintptr(unsafe.Pointer(&fprog))); errno != 0 {
		return fmt.Errorf("seccomp: %w", errno)
	}
	status, err := os.ReadFile("/proc/self/status")
	if err != nil || !strings.Contains(string(status), "\nSeccomp:\t2\n") {
		return fmt.Errorf("the filter is not on this process (%v)", err)
	}
	return nil
}

func TestThePackagedUnitLetsAPersonsTerminalStart(t *testing.T) {
	if raw := os.Getenv(packagedUnitRulesEnv); raw != "" {
		aPersonsTerminalUnderTheUnitsRules(t, raw)
		return
	}
	unit, err := os.ReadFile(packagedUnitPath)
	if err != nil {
		t.Fatal(err)
	}
	rules, err := readPackagedUnitRules(string(unit))
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range personsOwnCalls {
		if slices.Contains(rules.Refused, call) {
			t.Errorf("the unit refuses %s, which the container's profile admits and which needs no capability", call)
		}
	}
	if !slices.Contains(rules.Refused, "chroot") {
		t.Fatalf("the unit's refused calls are %v: this test expects chroot among them, to show a refused call answers and does not end its caller", rules.Refused)
	}
	raw, err := json.Marshal(rules)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), testHangBound)
	defer cancel()
	// The rules cannot be taken off a process again, so the engine of this test is a process of its own.
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestThePackagedUnitLetsAPersonsTerminalStart$", "-test.v", "-test.count=1")
	cmd.Env = append(os.Environ(), packagedUnitRulesEnv+"="+string(raw))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("under the packaged unit's system call rules (%s) a person's terminal did not do its work: %v\n%s", rules, err, out)
	}
	if !strings.Contains(string(out), "--- PASS: TestThePackagedUnitLetsAPersonsTerminalStart") {
		t.Fatalf("the terminal under the unit's rules did not run:\n%s", out)
	}
}

// aPersonsTerminalUnderTheUnitsRules is the engine's side: this process takes the unit's
// rules and opens a person's terminal.
func aPersonsTerminalUnderTheUnitsRules(t *testing.T, raw string) {
	var rules packagedUnitRules
	if err := json.Unmarshal([]byte(raw), &rules); err != nil {
		t.Fatal(err)
	}
	m, tenant, _, folder := terminalHarness(t)
	if err := rules.apply(); err != nil {
		t.Fatal(err)
	}
	theCallsOfAPersonsOwnToolsWork(t)
	term := startTestTerminal(t, m, tenant, folder.WorkspaceRef)
	// The shell starts and computes; sed -i keeps the file's owner (fchown), and chown and
	// chgrp give the file the owner and group it already has: each exits 0.
	if err := term.send(context.Background(), "printf 'a\\n' > unit.txt; sed -i s/a/b/ unit.txt && chown \"$(id -u)\" unit.txt && chgrp \"$(id -g)\" unit.txt; echo \"olv-$((6*7))-$?-$(cat unit.txt)\"\r"); err != nil {
		t.Fatalf("the terminal took no input: %v", err)
	}
	if seen := readUntil(t, term, "olv-42-"); !strings.Contains(seen, "olv-42-0-b") {
		t.Fatalf("the shell printed %q, want olv-42-0-b: sed -i, chown and chgrp to the file's own owner and group exited 0", seen[max(0, len(seen)-200):])
	}
	if err := term.send(context.Background(), "exit\r"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-term.done():
	case <-time.After(testHangBound):
		t.Fatal("the shell did not exit")
	}
	term.mu.Lock()
	code := term.exitCode
	term.mu.Unlock()
	if code != 0 {
		t.Fatalf("the shell exited %d, want 0", code)
	}
}

// theCallsOfAPersonsOwnToolsWork makes, under the unit's rules, the calls of the commands
// measured in (chown and chgrp to oneself, python's os.chown and os.setuid of its own
// identity, taskset, ionice) on this process's own file, identity and limits; each must
// succeed. A call the unit still refuses answers EPERM and leaves its caller running.
func theCallsOfAPersonsOwnToolsWork(t *testing.T) {
	path := filepath.Join(t.TempDir(), "own.txt")
	if err := os.WriteFile(path, []byte("own\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	name, err := unix.BytePtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	p, uid, gid := uintptr(unsafe.Pointer(name)), uintptr(os.Getuid()), uintptr(os.Getgid())
	unchanged := uintptr(^uint32(0)) // -1: keep this id
	fdcwd := unix.AT_FDCWD
	var limit unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NOFILE, &limit); err != nil {
		t.Fatal(err)
	}
	const ioprioWhoProcess, ioprioBestEffortLowest = 1, 2<<13 | 7
	raw := func(trap uintptr, a ...uintptr) error {
		var args [4]uintptr
		copy(args[:], a)
		if _, _, errno := unix.RawSyscall6(trap, args[0], args[1], args[2], args[3], 0, 0); errno != 0 {
			return errno
		}
		return nil
	}
	calls := []struct {
		name string
		call func() error
	}{
		{"chown", func() error { return raw(unix.SYS_CHOWN, p, uid, gid) }},
		{"lchown", func() error { return raw(unix.SYS_LCHOWN, p, uid, gid) }},
		{"fchownat", func() error { return raw(unix.SYS_FCHOWNAT, uintptr(fdcwd), p, uid, gid) }},
		{"fchown", func() error { return raw(unix.SYS_FCHOWN, f.Fd(), uid, gid) }},
		{"setuid", func() error { return raw(unix.SYS_SETUID, uintptr(os.Geteuid())) }},
		{"setreuid", func() error { return raw(unix.SYS_SETREUID, unchanged, unchanged) }},
		{"setresuid", func() error { return raw(unix.SYS_SETRESUID, unchanged, unchanged, unchanged) }},
		{"setfsuid", func() error { return raw(unix.SYS_SETFSUID, unchanged) }},
		{"setrlimit", func() error { return raw(unix.SYS_SETRLIMIT, unix.RLIMIT_NOFILE, uintptr(unsafe.Pointer(&limit))) }},
		{"sched_setaffinity", func() error {
			var set unix.CPUSet
			if err := unix.SchedGetaffinity(0, &set); err != nil {
				return err
			}
			return unix.SchedSetaffinity(0, &set)
		}},
		{"ioprio_set", func() error { return raw(unix.SYS_IOPRIO_SET, ioprioWhoProcess, 0, ioprioBestEffortLowest) }},
	}
	for _, c := range calls {
		if err := c.call(); err != nil {
			t.Errorf("%s on this process's own file, identity or limits: %v under the packaged unit's rules", c.name, err)
		}
	}
	if err := raw(unix.SYS_CHROOT, p); !errors.Is(err, unix.EPERM) {
		t.Errorf("chroot, which the unit refuses, answered %v, want EPERM", err)
	}
	runtime.KeepAlive(name)
	runtime.KeepAlive(&limit)
}
