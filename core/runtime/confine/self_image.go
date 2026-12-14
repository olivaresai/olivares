// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"errors"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

// selfImagePath is the kernel's link to the image of the process that opens it.
var selfImagePath = "/proc/self/exe"

// SelfImage is the program a stage of this binary starts another stage of it from: its own
// image. The kernel resolves /proc/self/exe in the process that executes it, and a child the
// engine forks has the engine's image until it executes, so the next stage runs the very
// binary the engine runs, even after an update replaced the file at the engine's path while it
// ran. (os.Executable names that path, where a package update has put a newer binary whose
// helper may not take what this one sends.) A stage started this way finds the same image
// again for the stage after it. Where /proc is not mounted, it is the file at the path, as
// before.
func SelfImage() (string, error) {
	if runtime.GOOS == "linux" {
		if _, err := os.Stat(selfImagePath); err == nil {
			return selfImagePath, nil
		}
	}
	return os.Executable()
}

// OwnImage is a descriptor of this process's own image, opened once and kept for the life of the
// process (close-on-exec here). Another program this process starts (systemd-run, which executes
// the scope's first stage itself, from the session's user namespace) gets it among its files and
// executes /proc/self/fd/<its number>: its own descriptor, which it may open where the kernel
// refuses it this process's /proc/<pid>/exe (another user namespace may not read that link without
// CAP_SYS_PTRACE over this one). It is the very image, the file at the path or not.
func OwnImage() (*os.File, error) { return ownImage() }

var ownImage = sync.OnceValues(func() (*os.File, error) {
	if runtime.GOOS != "linux" {
		return nil, errors.New("no image descriptor on " + runtime.GOOS)
	}
	return os.Open(selfImagePath)
})

// ImageDescriptor is the descriptor number a program started from /proc/self/fd/<n> was executed
// through (argv0 says it, as OwnImage's user gives it), and false for any other argv0.
func ImageDescriptor(argv0 string) (int, bool) {
	n, ok := strings.CutPrefix(argv0, "/proc/self/fd/")
	if !ok {
		return 0, false
	}
	fd, err := strconv.Atoi(n)
	return fd, err == nil && fd > 2 && strconv.Itoa(fd) == n
}

// EngineReplaced is what a refusal says when the engine runs another binary than the one at its
// path because an update replaced that file while it ran, with the remedy. A helper's refusal
// carries it (ReleaseMismatch) and the engine names it in its own words (EngineReplacedRemedy).
const EngineReplaced = "the engine that started this helper runs the binary an update replaced, not the one now at its path"

// EngineReplacedRemedy is the remedy of a launch refused because the engine and the binary at
// its path differ.
const EngineReplacedRemedy = "the engine still runs the binary an update replaced: the service restarts by itself at the end of the update, or restart it now: sudo systemctl restart olivares"

// ReleaseMismatch is EngineReplaced when the process that started this one runs the file that
// was at this binary's path before an update replaced it (its /proc link names this binary's path,
// marked deleted, and is another file), and "" otherwise or when it cannot tell. A helper adds
// it to its refusal: an engine of an earlier release then names the true cause in the reason it
// quotes, rather than only the host settings its own words suggest.
func ReleaseMismatch() string {
	if runtime.GOOS != "linux" {
		return ""
	}
	parentLink := "/proc/" + strconv.Itoa(os.Getppid()) + "/exe"
	own, err1 := os.Readlink(selfImagePath)
	theirs, err2 := os.Readlink(parentLink)
	if err1 != nil || err2 != nil || theirs != own+" (deleted)" {
		return ""
	}
	a, err1 := os.Stat(selfImagePath)
	b, err2 := os.Stat(parentLink)
	if err1 != nil || err2 != nil || os.SameFile(a, b) {
		return ""
	}
	return EngineReplaced + "; " + EngineReplacedRemedy
}

// ImageReplaced reports whether the file at this process's path is no longer the image it runs:
// an update replaced it while it ran.
func ImageReplaced() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	path, err := os.Executable()
	if err != nil {
		return false
	}
	own, err1 := os.Stat(selfImagePath)
	onDisk, err2 := os.Stat(path)
	return err1 == nil && err2 == nil && !os.SameFile(own, onDisk)
}
