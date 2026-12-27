// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package confine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// SSHCoverSELinuxType is the runtime SELinux file type applied via /proc/thread-self/attr/fscreate
// to copied SSH client drop-ins written into coverWithCopies' read-only tmpfs cover over
// /etc/ssh/ssh_config.d. Using a dedicated type lets olivares_terminal_t and olivares_cmd_t read
// those drop-ins without gaining read access on generic tmpfs_t:file (/dev/shm, tmp.mount, memfd).
const SSHCoverSELinuxType = "olivares_ssh_cover_t"

// toolHomeSELinuxType is the type of a folder where a tool the engine runs keeps its own files. In one
// of the data directory's own type, which it would have otherwise, no tool may write.
const toolHomeSELinuxType = "olivares_tool_home_t"

var (
	selinuxThreadCurrentPath  = "/proc/thread-self/attr/current"
	selinuxThreadFSCreatePath = "/proc/thread-self/attr/fscreate"
)

// fscreateContext returns the SELinux object context to write to /proc/thread-self/attr/fscreate
// when current is the engine's domain under the Olivares policy: same user and MLS/MCS range,
// role object_r, and type fileType. Outside olivares_t (no SELinux, another policy, unconfined_t)
// it reports false so file creation proceeds unchanged.
func fscreateContext(current, fileType string) (string, bool) {
	if fileType == "" {
		return "", false
	}
	fields := strings.SplitN(strings.TrimRight(current, "\x00\n"), ":", 4)
	if len(fields) != 4 || fields[2] != engineDomain {
		return "", false
	}
	return fields[0] + ":object_r:" + fileType + ":" + fields[3], true
}

// MkdirToolHome makes the directory dir for a tool that keeps its own files there, as os.MkdirAll
// does. Under the Olivares policy dir gets the tools' type the moment it exists; the folders above it
// stay the engine's. The host's file contexts give dir the same type (contexts.tsv), but only a
// relabel applies those.
func MkdirToolHome(dir string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dir), mode); err != nil {
		return err
	}
	restore, err := setFileCreateLabel(toolHomeSELinuxType)
	if err != nil {
		return err
	}
	return errors.Join(os.MkdirAll(dir, mode), restore())
}

// setFileCreateLabel sets /proc/thread-self/attr/fscreate to fileType on the locked OS thread
// when running in olivares_t, and returns a cleanup function that clears fscreate and unlocks the
// thread. If resetting fscreate fails, the thread stays locked so Go retires it rather than letting
// subsequent creations on that thread inherit the label.
func setFileCreateLabel(fileType string) (func() error, error) {
	runtime.LockOSThread()
	current, err := os.ReadFile(selinuxThreadCurrentPath)
	if err != nil {
		runtime.UnlockOSThread()
		return func() error { return nil }, nil
	}
	next, ok := fscreateContext(string(current), fileType)
	if !ok {
		runtime.UnlockOSThread()
		return func() error { return nil }, nil
	}
	if err := os.WriteFile(selinuxThreadFSCreatePath, []byte(next), 0); err != nil {
		runtime.UnlockOSThread()
		return nil, fmt.Errorf("set SELinux fscreate %s: %w", fileType, err)
	}
	return func() error {
		if err := os.WriteFile(selinuxThreadFSCreatePath, nil, 0); err != nil {
			// Leave the OS thread locked so no later goroutine inherits fscreate.
			return fmt.Errorf("reset SELinux fscreate after %s: %w", fileType, err)
		}
		runtime.UnlockOSThread()
		return nil
	}, nil
}
