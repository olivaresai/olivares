// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/hostcmd"
	"github.com/olivaresai/olivares/modules/sessions"
)

// selinuxEnforcePath is the file the kernel has while SELinux is on, enforcing or permissive.
var selinuxEnforcePath = "/sys/fs/selinux/enforce"

// selinuxTool is the path of one of the policy's own tools, pinned to root-owned system directories.
// Tests replace it.
var selinuxTool = dr.SELinuxTool

// restoreSELinuxLabels gives paths and what they hold the labels the host's policy gives them, the ones
// restorecon -R gives, through held descriptors without following links (dr.RelabelTree), leaving out a
// managed Ollama's model storage (which keeps its container runtime's labels, as the olivares-selinux
// package's relabel does) and any pre-existing entry with another hard link (nlink > 1). It reports
// whether SELinux is on; without it there is nothing to give. Tests replace it.
var restoreSELinuxLabels = func(dataDir string, paths []string) (on bool, left dr.LabelsLeft, err error) {
	if _, err := os.Stat(selinuxEnforcePath); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, left, nil
		}
		return false, left, err
	}
	var errs []error
	for _, p := range paths {
		var skips []string
		way := p
		if dataDir != "" && p == dataDir {
			// dataDir may sit behind an administrator's symlink; letting RelabelTree resolve it via
			// treeWay follows only root/self-owned links while refusing untrusted links.
			way = ""
			skips = []string{"ollama"}
		}
		one, rerr := dr.RelabelTree(p, way, skips...)
		left.Join(one)
		errs = append(errs, rerr)
	}
	return true, left, errors.Join(errs...)
}

// noteLabels says what a relabel gave, what ("the restored folder has") in paths, and which entries it
// left because they have another name.
func noteLabels(cmd *cobra.Command, what string, paths []string, left dr.LabelsLeft) {
	where := strings.Join(paths, " ")
	if left.Count == 0 {
		drNote(cmd, "SELinux: "+what+" the labels of this host's policy, as restorecon -R gives them: "+where)
		return
	}
	drNote(cmd, "SELinux: "+what+" the labels of this host's policy, but for the entries named below: "+where)
	names := make([]string, len(left.Paths))
	for i, p := range left.Paths {
		names[i] = fmt.Sprintf("%q", p)
	}
	if more := left.Count - len(names); more > 0 {
		names = append(names, fmt.Sprintf("and %d more (to list every entry there with another hard link: %s)", more, otherNamesCommand(paths)))
	}
	drNote(cmd, fmt.Sprintf("SELinux: not labeled (%d), because each has another hard link and a label is the same under every name: %s. They were there before this restore and keep the label they had, so the engine may be refused them. Find their other names with find <mount point> -xdev -samefile <path>, and run restorecon <path> where the policy's label suits all of them", left.Count, strings.Join(names, ", ")))
}

// otherNamesCommand lists the entries in paths that have another hard link. -H is for a path that is an
// administrator's link: the restore goes through it, and find looks only at the link without it.
func otherNamesCommand(paths []string) string {
	return "find -H " + hostcmd.Words(paths...) + " ! -type d -links +1"
}

// relabelCommand is the restorecon a person runs when the relabel of paths failed, with what it does that
// the restore does not.
func relabelCommand(paths []string) string {
	return "run restorecon -R " + hostcmd.Words(paths...) + " (it also labels each entry that has another hard link, under all its names; to list those first: " + otherNamesCommand(paths) + ")"
}

// restoredAt is the path the host's SELinux policy goes by for what a restore writes at target: its destination
// without the links on the way to it, as the plan followed them (dr.TreeTarget.Real). A rule for the path of a
// link labels nothing, and restorecon goes by the real path. outside reports a place outside the data directory:
// one inside it takes no rule, also when a link leads there, while a link inside the data directory whose target
// lies outside it still needs one.
func restoredAt(target dr.TreeTarget, dataDir string) (at string, outside bool) {
	at = cmp.Or(target.Real, target.Dest)
	data := resolvedPath(dataDir)
	if target.Real != "" {
		return at, !dataowner.Inside(at, data)
	}
	return at, !dataowner.Inside(target.Dest, dataDir) && !dataowner.Inside(at, data)
}

// resolvedPath is path without the links on the way to it, also where its end is not there yet: a restore may be
// into a new data directory.
func resolvedPath(path string) string {
	if way, err := filepath.EvalSymlinks(path); err == nil {
		return way
	}
	above := filepath.Dir(path)
	if above == path {
		return path
	}
	return filepath.Join(resolvedPath(above), filepath.Base(path))
}

// restoredFoldersOutside lists the registered folders a restore wrote outside the data directory, by restoredAt: the
// ones that take the workspaces' type. A tree of the data directory's own that a link keeps on another disk
// (accounts/, tools/) is not one of them: every session may read and write what has that type. Such a tree keeps
// the labels its place gives it.
func restoredFoldersOutside(targets []dr.TreeTarget, dataDir string) []string {
	var folders []string
	for _, target := range targets {
		at, outside := restoredAt(target, dataDir)
		if target.Tree.Kind != dr.TreeKindFolder || !outside {
			continue
		}
		if _, err := os.Stat(at); err == nil {
			folders = append(folders, at)
		}
	}
	return folders
}

// selinuxContextPath is the kernel's context check: a write of a context it does not know fails.
var selinuxContextPath = "/sys/fs/selinux/context"

// labelRestoredFolders gives each folder the restore wrote outside the data directory a local
// file-context rule of the workspaces' type, before restorecon applies it. Such a folder has the type
// the host's policy gives its path (var_t under /srv), which the engine may not use: on the host the
// backup was taken on, an administrator had labeled it, and that rule is the host's, not in the
// bundle. It reports whether it labeled; without SELinux, or with a policy that has no workspaces'
// type, there is nothing to label. A host with SELinux and no semanage is refused with the command to
// run. folders are by restoredAt. Tests replace it.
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
	semanage, err := selinuxTool("semanage")
	if err != nil {
		return false, fmt.Errorf("SELinux is on and semanage is not installed (policycoreutils-python-utils): %w", err)
	}
	var errs []error
	for _, folder := range unruled {
		rule := hostcmd.FileContextRule(folder)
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
	on, left, err := restoreSELinuxLabels(dataDir, paths)
	if err != nil {
		errs = append(errs, fmt.Errorf("give what the restore wrote the SELinux labels of this host's policy: %w; until it has them the engine may be refused its own files: %s", err, relabelCommand(paths)))
	}
	if len(errs) > 0 {
		return errors.Join(append([]error{result}, errs...)...)
	}
	if on && result == nil {
		if labeled {
			drNote(cmd, "SELinux: the folders restored outside the data directory have the workspaces' type ("+sessions.FolderSELinuxType+", semanage fcontext): "+strings.Join(outside, " "))
		}
		noteLabels(cmd, "what the restore wrote has", paths, left)
	}
	return result
}
