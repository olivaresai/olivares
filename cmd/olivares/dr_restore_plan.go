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
	"os/user"
	"path/filepath"
	"strings"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/hostcmd"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

// A restore either completes or changes nothing. Run as the service account, `olivares dr restore`
// replaced the store and its keys and then stopped (exit 1) because it could not make a registered
// folder outside the data directory (measured on Community 1.0.1, Debian 13 and AlmaLinux 10:
// «the store is restored but its files are not: … mkdir /srv/repo: permission denied»). On an SELinux
// host it could not label such a folder either: a file-context rule is root's to add. planRestoreOutside
// settles both before the restore writes anything, and when something is missing it stops with the
// commands to run first, one per line, for this server's paths and this account.

// planRestoreOutside checks what the restore needs outside the data directory: that this account can
// make and write each registered folder (PlanTreeRestore found the ones it cannot: unwritable), and,
// on an SELinux host the restore cannot label by itself (not root, or a hostcmd.SystemFolder), that each folder outside the data
// directory already has a file-context rule of the workspaces' type, which the restore's own relabel
// then applies. It returns nil when the restore can do all of it.
func planRestoreOutside(dataDir string, targets []dr.TreeTarget, unwritable *dr.UnwritableFoldersError) error {
	account, group := restoreAccount()
	asRoot := processEUID() == 0
	var lines, blocked, keep []string
	made := map[string]bool{}
	if unwritable != nil {
		for _, f := range unwritable.Folders {
			// A command root runs makes a folder only where the cause is a permission this account
			// lacks. Root lacks none, and no command makes a folder on a read-only filesystem: the
			// folder, what blocks it and why are named instead.
			if asRoot || (f.Cause != nil && !errors.Is(f.Cause, fs.ErrPermission)) {
				blocked = append(blocked, fmt.Sprintf("%s (%s): %s cannot be written: %v", treeFolderName(f.Tree), f.Dest, f.At, f.Cause))
				continue
			}
			lines = append(lines, fmt.Sprintf("sudo install -d -o %s -g %s %s", account, group, shellWord(f.Dest)))
			made[f.Dest] = true
		}
	}
	for _, target := range targets {
		if made[target.Dest] {
			at, _ := restoredAt(target, dataDir)
			made[at] = true
		}
	}
	labels, err := restoreFolderLabelsNeeded(dataDir, targets)
	if err != nil {
		return exitcode.New(exitcode.Conflict, fmt.Errorf("nothing was restored: %w", err))
	}
	for _, dest := range labels {
		if hostcmd.SystemFolder(dest) {
			keep = append(keep, dest+": it holds the files of other programs")
			continue
		}
		if taken := folderTakenType(dest); taken != "" && !made[dest] {
			keep = append(keep, fmt.Sprintf("%s: its SELinux type is %s, which belongs to another service or to the system", dest, taken))
			continue
		}
		if made[dest] || pathExists(dest) {
			lines = append(lines, sessions.FolderLabelCommand(dest))
		} else {
			// The restore makes the folder and gives what it writes the rule's type (relabelRestored).
			lines = append(lines, sessions.FolderLabelRuleCommand(dest))
		}
	}
	if len(lines) == 0 && len(blocked) == 0 && len(keep) == 0 {
		return nil
	}
	var b strings.Builder
	if len(blocked) > 0 {
		fmt.Fprintf(&b, "nothing was restored: run as %s, this restore cannot write these folders:\n", account)
		for _, line := range blocked {
			b.WriteString("  " + line + "\n")
		}
		b.WriteString("make each writable where it is (a read-only filesystem mounted read-write), or restore the folders under a directory that can be written: olivares dr restore … --files-root <directory>")
		if len(keep) > 0 || len(lines) > 0 {
			b.WriteString("\n")
		}
	}
	if len(keep) > 0 {
		b.WriteString("nothing was restored: SELinux keeps the engine out of these folders, and their labels are not to change:\n")
		for _, line := range keep {
			b.WriteString("  " + line + "\n")
		}
		b.WriteString("restore the folders under another directory: olivares dr restore … --files-root <directory>")
		if len(lines) > 0 {
			b.WriteString("\n")
		}
	}
	if len(lines) > 0 {
		fmt.Fprintf(&b, "nothing was restored: outside the data directory this restore, run as %s, needs what only root can give it. Run first, as root:\n", account)
		for _, line := range lines {
			b.WriteString("  " + line + "\n")
		}
		b.WriteString("then run this restore again. Or run the restore as root, as «Back up and restore» says")
		if len(made) > 0 {
			fmt.Fprintf(&b, ", or restore the folders under a directory %s can write: olivares dr restore … --files-root <directory>", account)
		}
	}
	return exitcode.New(exitcode.Conflict, errors.New(b.String()))
}

// treeFolderName is how a refusal names a registered folder's tree: «folder docs».
func treeFolderName(id string) string {
	return "folder " + strings.TrimPrefix(id, dr.TreeKindFolder+"-")
}

// planRestoreWrites settles, before anything is written, the two things on the filesystems a
// restore writes to that would stop it half way or put its files where nobody finds them: a path
// under a mount point the system declares with nothing mounted there, and a filesystem without room
// for what lands on it. Each refusal is exit 5 and leaves everything as it found it. --force lifts
// the mount check: the restore writes onto the disk underneath, and warn says so once per path.
func planRestoreWrites(sf drFlags, m *dr.Manifest, targets []dr.TreeTarget, inPlace, force bool, warn func(string)) error {
	storeFile := ""
	if store.Engine(sf.engineKind) == store.EngineSQLite && m.Store.Method != dr.MethodPITR {
		storeFile = sf.dsn
		if storeFile == "" {
			storeFile = filepath.Join(sf.dataDir, "olivares.db")
		}
	}
	dests := []dr.RestoreDestination{{What: "the data directory", Path: sf.dataDir}}
	if storeFile != "" && !dataowner.Inside(storeFile, sf.dataDir) {
		dests = append(dests, dr.RestoreDestination{What: "the store", Path: storeFile})
	}
	for _, tg := range targets {
		if tg.Tree.Kind == dr.TreeKindFolder {
			dests = append(dests, dr.RestoreDestination{What: treeFolderName(tg.Tree.ID), Path: tg.Dest, Folder: true})
		}
	}
	var missing *dr.MissingMountError
	if err := dr.CheckRestoreMounts(dests); errors.As(err, &missing) && force {
		for _, line := range missing.Warnings() {
			warn(line)
		}
	} else if err != nil {
		return exitcode.New(exitcode.Conflict, err)
	}

	needs := dr.TreeRoomNeeds(targets, inPlace)
	if storeFile != "" {
		// A store the restore replaces is moved aside (*.pre-restore-*), not removed: it keeps its
		// room, so the restored one needs all of its own.
		needs = append(needs, dr.RoomNeed{What: "the store", Path: filepath.Dir(storeFile),
			Files: []dr.TreeFile{{Path: filepath.Base(storeFile), SizeBytes: m.Store.SizeBytes}}})
	}
	needs = append(needs, dr.RoomNeed{What: "the keys and records beside the store", Path: sf.dataDir,
		Bytes: dr.RestoreHeadroomBytes, Entries: dr.RestoreHeadroomEntries})
	err := dr.CheckRestoreRoom(needs)
	var short *dr.NoRoomError
	if !errors.As(err, &short) {
		return err
	}
	msg := short.Error() + "\nfree that much space there, then run this restore again"
	for _, s := range short.Short {
		if strings.Contains(strings.Join(s.What, ","), "folder ") {
			msg += "; or restore the folders under a directory on a filesystem with room: olivares dr restore … --files-root <directory>"
			break
		}
	}
	return exitcode.New(exitcode.Conflict, errors.New(msg))
}

// restoreFolderLabelsNeeded lists the folders outside dataDir, by restoredAt, that need a file-context rule of the
// workspaces' type before this restore, which cannot add one itself: on an SELinux host whose policy
// has that type, run by an account that is not root. A restore run as root adds the rule (relabelRestored),
// but not to a hostcmd.SystemFolder, where it would label the files of every program.
func restoreFolderLabelsNeeded(dataDir string, targets []dr.TreeTarget) ([]string, error) {
	if !restoreSELinuxOn() || !restoreKnowsFolderType() {
		return nil, nil
	}
	var need []string
	for _, target := range targets {
		at, outside := restoredAt(target, dataDir)
		if target.Tree.Kind != dr.TreeKindFolder || !outside {
			continue
		}
		if processEUID() == 0 && !hostcmd.SystemFolder(at) {
			continue
		}
		typ, err := folderDefaultSELinuxType(at)
		if err != nil {
			return nil, err
		}
		if typ != sessions.FolderSELinuxType {
			need = append(need, at)
		}
	}
	return need, nil
}

// restoreSELinuxOn reports whether SELinux is on, enforcing or permissive. A variable so a test can
// stand for an SELinux host.
var restoreSELinuxOn = func() bool {
	_, err := os.Stat(selinuxEnforcePath)
	return err == nil
}

// restoreKnowsFolderType reports whether the loaded policy has the workspaces' type (the product's
// policy is installed). A variable so a test can stand for one.
var restoreKnowsFolderType = func() bool { return selinuxKnowsType(sessions.FolderSELinuxType) }

// folderTakenType is the SELinux type of an existing folder of another service, which no command here relabels. Tests
// replace it.
var folderTakenType = sessions.FolderTakenType

// folderDefaultSELinuxType is the type this host's file-context rules give path (whether or not it
// exists), as matchpathcon reads them. A variable so a test can stand for a host's rules.
var folderDefaultSELinuxType = func(path string) (string, error) {
	matchpathcon, err := selinuxTool("matchpathcon")
	if err != nil {
		return "", fmt.Errorf("SELinux is on and matchpathcon is not installed, so the restore cannot tell how the folders it writes outside the data directory will be labeled: run sudo dnf install libselinux-utils, then this restore again")
	}
	// #nosec G204 -- matchpathcon is the policy's own tool; the path is one argument, without a shell.
	out, err := exec.Command(matchpathcon, "-n", path).Output()
	if err != nil {
		return "", fmt.Errorf("matchpathcon -n %s: %w", path, err)
	}
	fields := strings.Split(strings.TrimSpace(string(out)), ":")
	if len(fields) < 3 {
		return "", fmt.Errorf("matchpathcon -n %s: unexpected answer %q", path, strings.TrimSpace(string(out)))
	}
	return fields[2], nil
}

// restoreAccount is the account this restore runs as, and its group, by name.
func restoreAccount() (account, group string) {
	account, group = "<account>", "<group>"
	u, err := user.Current()
	if err != nil {
		return account, group
	}
	account, group = u.Username, u.Gid
	if g, err := user.LookupGroupId(u.Gid); err == nil {
		group = g.Name
	}
	return account, group
}

func pathExists(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, fs.ErrNotExist)
}
