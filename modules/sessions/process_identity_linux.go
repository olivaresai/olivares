// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// bootIDPath names this boot of the kernel; it changes on every boot.
const bootIDPath = "/proc/sys/kernel/random/boot_id"

func currentBootID() (string, bool) {
	b, err := os.ReadFile(bootIDPath)
	if err != nil {
		return "", false
	}
	id := strings.TrimSpace(string(b))
	return id, id != "" && !strings.ContainsAny(id, " \t\n")
}

// procStart reads pid's start time in clock ticks after boot and whether it is a zombie
// (it exited and runs nothing). gone is true only when no process has that pid.
func procStart(pid int) (start uint64, zombie, gone bool, err error) {
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
		return 0, false, true, nil
	}
	if err != nil {
		return 0, false, false, err
	}
	// pid (comm) state ppid ...; comm may hold spaces and parentheses, and starttime is
	// the 20th field after it.
	i := strings.LastIndexByte(string(stat), ')')
	if i < 0 {
		return 0, false, false, fmt.Errorf("sessions: unreadable stat of process %d", pid)
	}
	fields := strings.Fields(string(stat[i+1:]))
	if len(fields) < 20 {
		return 0, false, false, fmt.Errorf("sessions: unreadable stat of process %d", pid)
	}
	start, err = strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return 0, false, false, fmt.Errorf("sessions: unreadable start time of process %d", pid)
	}
	return start, fields[0] == "Z", false, nil
}

// localProcessIdentity is the identity of this node's process pid, if it can be read.
func localProcessIdentity(env string, pid int) (processIdentity, bool) {
	boot, ok := currentBootID()
	if !ok {
		return processIdentity{}, false
	}
	start, _, gone, err := procStart(pid)
	if err != nil || gone || start == 0 {
		return processIdentity{}, false
	}
	return processIdentity{env: env, boot: boot, pid: pid, start: start}, true
}

// localProcessPresence establishes whether the process id names exists on this node. The
// caller checked id is this node's.
func localProcessPresence(id processIdentity) processPresence {
	boot, ok := currentBootID()
	if !ok {
		return processUnknown
	}
	if boot != id.boot {
		// The node booted since: no process of an earlier boot runs.
		return processGone
	}
	start, zombie, gone, err := procStart(id.pid)
	switch {
	case err != nil:
		return processUnknown
	case gone, start != id.start, zombie:
		return processGone
	}
	return processPresent
}

// endProcessTree kills the process id names and every process of its tree on this node (its
// descendants, and the members of its process group: procrunner starts each session as one,
// with the session guard as the subreaper of everything the session starts). It checks the
// identity first, so a reused pid is never signaled. It does not wait: the next reading
// establishes whether the process is gone.
func endProcessTree(id processIdentity) error {
	if localProcessPresence(id) != processPresent {
		return nil
	}
	tree, _, err := processTree("/proc", id.pid)
	if err != nil {
		return fmt.Errorf("sessions: list the processes of a run's lost process %d: %w", id.pid, err)
	}
	var errs []error
	for _, pid := range tree {
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			errs = append(errs, fmt.Errorf("sessions: end process %d of a run's lost process: %w", pid, err))
		}
	}
	return errors.Join(errs...)
}
