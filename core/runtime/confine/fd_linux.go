// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"errors"
	"math"
	"os"
	"slices"
	"strconv"

	"golang.org/x/sys/unix"
)

// CloseExtraFDsOnExec applies a default-deny close-on-exec policy to every open file
// descriptor >= 3 immediately before execve/execveat, preserving only descriptors
// explicitly listed in preserveAcrossExec. Helper-internal descriptors (such as the
// readiness handshake pipe, an execveat binary descriptor, or the Go runtime's epoll
// descriptor) are NOT listed in preserveAcrossExec: marking them FD_CLOEXEC keeps them
// open if exec fails while guaranteeing the kernel closes them atomically during exec,
// before SELinux inspects inherited descriptors or the target process begins running.
func CloseExtraFDsOnExec(preserveAcrossExec ...int) error {
	keep := normalizeKeepFDs(preserveAcrossExec)
	if err := closeRangeCLOEXEC(keep); err == nil {
		return nil
	} else if !errors.Is(err, unix.ENOSYS) && !errors.Is(err, unix.EINVAL) {
		return err
	}
	return markExtraFDsCloseOnExecFallback(keep)
}

func normalizeKeepFDs(fds []int) []int {
	if len(fds) == 0 {
		return nil
	}
	out := make([]int, 0, len(fds))
	for _, fd := range fds {
		if fd >= 3 {
			out = append(out, fd)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func closeRangeCLOEXEC(keep []int) error {
	if len(keep) == 0 {
		return unix.CloseRange(3, math.MaxUint32, unix.CLOSE_RANGE_CLOEXEC)
	}
	var lo uint = 3
	for _, fd := range keep {
		target := uint(fd)
		if target > lo {
			if err := unix.CloseRange(lo, target-1, unix.CLOSE_RANGE_CLOEXEC); err != nil {
				return err
			}
		}
		if target == math.MaxUint32 {
			return nil
		}
		lo = target + 1
	}
	return unix.CloseRange(lo, math.MaxUint32, unix.CLOSE_RANGE_CLOEXEC)
}

func markExtraFDsCloseOnExecFallback(keep []int) error {
	entries, err := os.ReadDir("/proc/self/fd")
	if err == nil {
		for _, entry := range entries {
			fd, convErr := strconv.Atoi(entry.Name())
			if convErr != nil || fd < 3 || slices.Contains(keep, fd) {
				continue
			}
			unix.CloseOnExec(fd)
		}
		return nil
	}
	const maxFallbackFD = 65536
	limit := 1024
	var rl unix.Rlimit
	if unix.Getrlimit(unix.RLIMIT_NOFILE, &rl) == nil && rl.Cur > 3 {
		if rl.Cur > maxFallbackFD {
			limit = maxFallbackFD
		} else {
			limit = int(rl.Cur)
		}
	}
	for fd := 3; fd < limit; fd++ {
		if slices.Contains(keep, fd) {
			continue
		}
		unix.CloseOnExec(fd)
	}
	return nil
}
