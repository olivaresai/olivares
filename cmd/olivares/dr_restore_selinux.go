// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

// selinuxEnforcePath is the file the kernel has while SELinux is on, enforcing or permissive.
var selinuxEnforcePath = "/sys/fs/selinux/enforce"

// restoreSELinuxLabels gives paths and what they hold the labels the host's policy gives them, as
// restorecon -R does, leaving out a managed Ollama's model storage, which keeps its container runtime's
// labels (as the olivares-selinux package's relabel does). It reports whether SELinux is on; without
// it there is nothing to give. A host with SELinux and no restorecon is refused: the files would keep
// the type of the folder root wrote them in. Tests replace it.
var restoreSELinuxLabels = func(dataDir string, paths []string) (bool, error) {
	if _, err := os.Stat(selinuxEnforcePath); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	restorecon, err := exec.LookPath("restorecon")
	if err != nil {
		return true, fmt.Errorf("SELinux is on and restorecon is not installed (policycoreutils): %w", err)
	}
	args := []string{"-R"}
	if ollama := filepath.Join(dataDir, "ollama"); func() bool { _, err := os.Lstat(ollama); return err == nil }() {
		args = append(args, "-e", ollama)
	}
	// #nosec G204 -- restorecon is the policy's own tool; the paths are the restore's data directory and destinations, one argument each, without a shell.
	if out, err := exec.Command(restorecon, append(args, paths...)...).CombinedOutput(); err != nil {
		return true, fmt.Errorf("%s: %w: %s", strings.Join(append([]string{"restorecon"}, append(args, paths...)...), " "), err, strings.TrimSpace(string(out)))
	}
	return true, nil
}

// relabelRestored gives what a restore wrote, in the data directory and in the folders it restored
// outside it, the host policy's SELinux labels. Root writes them in its own domain, so each would keep
// the type of the folder it was written in: a restored tool in tools/ the data directory's type, which
// the engine may not execute, instead of the installed tools' type. It runs on every way out, a failed
// restore's too, and joins what it could not do to the restore's own result.
func relabelRestored(cmd *cobra.Command, dataDir string, outside []string, result error) error {
	paths := append([]string{dataDir}, outside...)
	on, err := restoreSELinuxLabels(dataDir, paths)
	if err != nil {
		err = fmt.Errorf("give what the restore wrote the SELinux labels of this host's policy: %w; until it has them the engine may be refused its own files: run restorecon -R %s", err, strings.Join(paths, " "))
		if result != nil {
			return errors.Join(result, err)
		}
		return err
	}
	if on && result == nil {
		drNote(cmd, "SELinux: what the restore wrote has the labels of this host's policy (restorecon -R "+strings.Join(paths, " ")+")")
	}
	return result
}
