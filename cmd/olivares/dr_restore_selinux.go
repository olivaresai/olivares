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
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/modules/sessions"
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

// selinuxContextPath is the kernel's context check: a write of a context it does not know fails.
var selinuxContextPath = "/sys/fs/selinux/context"

// labelRestoredFolders gives each folder the restore wrote outside the data directory a local
// file-context rule of the workspaces' type, before restorecon applies it. Such a folder has the type
// the host's policy gives its path (var_t under /srv), which the engine may not use: on the host the
// backup was taken on, an administrator had labeled it, and that rule is the host's, not in the
// bundle. It reports whether it labeled; without SELinux, or with a policy that has no workspaces'
// type, there is nothing to label. A host with SELinux and no semanage is refused with the command to
// run. Tests replace it.
var labelRestoredFolders = func(folders []string) (bool, error) {
	if len(folders) == 0 {
		return false, nil
	}
	if _, err := os.Stat(selinuxEnforcePath); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if !selinuxKnowsType(sessions.FolderSELinuxType) {
		return false, nil
	}
	// A folder the host's rules already give the workspaces' type needs no rule: restorecon gives it
	// the type. An account other than root cannot add one; its restore was planned so that none is
	// needed (planRestoreOutside).
	var unruled []string
	for _, folder := range folders {
		if typ, err := folderDefaultSELinuxType(folder); err != nil || typ != sessions.FolderSELinuxType {
			unruled = append(unruled, folder)
		}
	}
	if len(unruled) == 0 {
		return false, nil
	}
	semanage, err := exec.LookPath("semanage")
	if err != nil {
		return false, fmt.Errorf("SELinux is on and semanage is not installed (policycoreutils-python-utils): %w", err)
	}
	var errs []error
	for _, folder := range unruled {
		rule := regexp.QuoteMeta(folder) + "(/.*)?"
		// Force LC_ALL=C so semanage's "already defined" diagnostic is never localized.
		// #nosec G204 -- semanage is the policy's own tool; the rule is one argument, without a shell.
		addCmd := exec.Command(semanage, "fcontext", "-a", "-t", sessions.FolderSELinuxType, rule)
		addCmd.Env = append(os.Environ(), "LC_ALL=C")
		out, err := addCmd.CombinedOutput()
		if err != nil && strings.Contains(string(out), "already defined") {
			// The host already has a rule for that path (the folder was restored here before):
			// it gets the workspaces' type.
			// #nosec G204 -- as above.
			modCmd := exec.Command(semanage, "fcontext", "-m", "-t", sessions.FolderSELinuxType, rule)
			modCmd.Env = append(os.Environ(), "LC_ALL=C")
			out, err = modCmd.CombinedOutput()
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("semanage fcontext -t %s %s: %w: %s", sessions.FolderSELinuxType, rule, err, strings.TrimSpace(string(out))))
		}
	}
	return true, errors.Join(errs...)
}

// selinuxKnowsType reports whether the loaded policy defines typ, as the kernel judges a context.
func selinuxKnowsType(typ string) bool {
	f, err := os.OpenFile(selinuxContextPath, os.O_RDWR, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	_, err = f.Write([]byte("system_u:object_r:" + typ + ":s0\x00"))
	return err == nil
}

// relabelRestored gives what a restore wrote, in the data directory and in the folders it restored
// outside it, the host policy's SELinux labels. Root writes them in its own domain, so each would keep
// the type of the folder it was written in: a restored tool in tools/ the data directory's type, which
// the engine may not execute, instead of the installed tools' type. It runs on every way out, a failed
// restore's too, and joins what it could not do to the restore's own result.
func relabelRestored(cmd *cobra.Command, dataDir string, outside []string, result error) error {
	var errs []error
	labeled, err := labelRestoredFolders(outside)
	if err != nil {
		commands := make([]string, len(outside))
		for i, folder := range outside {
			commands[i] = sessions.FolderLabelCommand(folder)
		}
		errs = append(errs, fmt.Errorf("label the folders the restore wrote outside the data directory for the engine: %w; until they have the type %s the engine and its sessions are refused them: run %s",
			err, sessions.FolderSELinuxType, strings.Join(commands, " && ")))
	}
	paths := append([]string{dataDir}, outside...)
	on, err := restoreSELinuxLabels(dataDir, paths)
	if err != nil {
		errs = append(errs, fmt.Errorf("give what the restore wrote the SELinux labels of this host's policy: %w; until it has them the engine may be refused its own files: run restorecon -R %s", err, strings.Join(paths, " ")))
	}
	if len(errs) > 0 {
		return errors.Join(append([]error{result}, errs...)...)
	}
	if on && result == nil {
		if labeled {
			drNote(cmd, "SELinux: the folders restored outside the data directory have the workspaces' type ("+sessions.FolderSELinuxType+", semanage fcontext): "+strings.Join(outside, " "))
		}
		drNote(cmd, "SELinux: what the restore wrote has the labels of this host's policy (restorecon -R "+strings.Join(paths, " ")+")")
	}
	return result
}
