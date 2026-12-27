// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/modules/sessions"
)

// standSELinuxHost makes this test an SELinux host with the product's policy, whose file-context
// rules give the folders in typed the workspaces' type and every other path var_t, run as euid.
func standSELinuxHost(t *testing.T, euid int, typed ...string) {
	t.Helper()
	prevOn, prevKnows, prevType, prevEUID := restoreSELinuxOn, restoreKnowsFolderType, folderDefaultSELinuxType, processEUID
	t.Cleanup(func() {
		restoreSELinuxOn, restoreKnowsFolderType, folderDefaultSELinuxType, processEUID = prevOn, prevKnows, prevType, prevEUID
	})
	restoreSELinuxOn = func() bool { return true }
	restoreKnowsFolderType = func() bool { return true }
	processEUID = func() int { return euid }
	folderDefaultSELinuxType = func(path string) (string, error) {
		for _, folder := range typed {
			if path == folder {
				return sessions.FolderSELinuxType, nil
			}
		}
		return "var_t", nil
	}
}

func folderTarget(dest string) dr.TreeTarget {
	return dr.TreeTarget{Tree: dr.Tree{Kind: dr.TreeKindFolder, Name: filepath.Base(dest)}, Dest: dest}
}

// On AlmaLinux a restored folder outside the data directory keeps the host's type (var_t under /srv)
// and the engine is refused it (olivaresai/olivares). A restore run as root adds the file-context rule
// itself; an account that is not root cannot, so its restore names the rule before it writes
// anything: the whole line for a folder that exists or that a line above makes, the rule alone for
// one the restore makes (its own relabel then gives it the type). A folder with a rule already, and
// a folder inside the data directory, need nothing.
func TestARestoreNotRunAsRootNamesTheLabelsItCannotGive(t *testing.T) {
	dataDir := t.TempDir()
	base := t.TempDir()
	exists := filepath.Join(base, "exists")
	if err := os.Mkdir(exists, 0o755); err != nil {
		t.Fatal(err)
	}
	made := filepath.Join(base, "made-by-root")
	byRestore := filepath.Join(base, "made-by-the-restore")
	ruled := filepath.Join(base, "ruled")
	inside := filepath.Join(dataDir, "workspaces", "w1")
	targets := []dr.TreeTarget{folderTarget(exists), folderTarget(made), folderTarget(byRestore), folderTarget(ruled), folderTarget(inside),
		{Tree: dr.Tree{Kind: dr.TreeKindData, Name: "files"}, Dest: filepath.Join(dataDir, "files")}}
	unwritable := &dr.UnwritableFoldersError{Folders: []dr.UnwritableFolder{{Tree: "folder-made", Dest: made, At: base}}}

	standSELinuxHost(t, 994, ruled)
	err := planRestoreOutside(dataDir, targets, unwritable)
	if err == nil || exitcode.From(err) != exitcode.Conflict {
		t.Fatalf("err = %v, want exit %d", err, exitcode.Conflict)
	}
	lines := strings.Split(err.Error(), "\n")
	want := []string{
		"  sudo install -d -o ",
		"  " + sessions.FolderLabelCommand(exists),
		"  " + sessions.FolderLabelCommand(made),
		"  " + sessions.FolderLabelRuleCommand(byRestore),
	}
	if len(lines) != len(want)+2 {
		t.Fatalf("want a first line, %d commands and a last line:\n%s", len(want), err)
	}
	for i, w := range want {
		if !strings.HasPrefix(lines[i+1], w) {
			t.Fatalf("line %d = %q, want %q", i+1, lines[i+1], w)
		}
	}
	if strings.Contains(err.Error(), ruled+"(") || strings.Contains(err.Error(), inside) {
		t.Fatalf("named a folder that needs nothing:\n%s", err)
	}

	// A restore run as root gives the labels itself: only what it cannot make is named.
	standSELinuxHost(t, 0)
	if err := planRestoreOutside(dataDir, targets, nil); err != nil {
		t.Fatalf("root's restore on an SELinux host was refused: %v", err)
	}
	// Without SELinux nothing is labeled.
	standSELinuxHost(t, 994)
	restoreSELinuxOn = func() bool { return false }
	if err := planRestoreOutside(dataDir, targets, nil); err != nil {
		t.Fatalf("a restore without SELinux was refused: %v", err)
	}
	// Every rule in place: the restore goes ahead.
	standSELinuxHost(t, 994, exists, made, byRestore, ruled)
	if err := planRestoreOutside(dataDir, targets, nil); err != nil {
		t.Fatalf("a restore with every rule in place was refused: %v", err)
	}
}

// /srv holds the folders of every program: a restore names it with the way out, gives no command that labels it and, run
// as root, does not label it either. A host whose rules already give it the workspaces' type is as it was.
func TestARestoreDoesNotLabelASystemFolder(t *testing.T) {
	for _, euid := range []int{0, 994} {
		standSELinuxHost(t, euid)
		err := planRestoreOutside(t.TempDir(), []dr.TreeTarget{folderTarget("/srv")}, nil)
		if exitcode.From(err) != exitcode.Conflict {
			t.Fatalf("euid %d: err = %v, want exit %d", euid, err, exitcode.Conflict)
		}
		if msg := err.Error(); !strings.Contains(msg, "/srv: it holds the files of other programs") || !strings.Contains(msg, "--files-root <directory>") ||
			strings.Contains(msg, "semanage") || strings.Contains(msg, "make each writable") {
			t.Errorf("euid %d: the refusal:\n%s", euid, msg)
		}
		standSELinuxHost(t, euid, "/srv")
		if err := planRestoreOutside(t.TempDir(), []dr.TreeTarget{folderTarget("/srv")}, nil); err != nil {
			t.Errorf("euid %d: /srv with the workspaces' rule: %v", euid, err)
		}
	}
	// A folder inside it is as before: root's restore goes ahead and labels it, another account's names the command.
	const team = "/srv/olivares-test-team"
	standSELinuxHost(t, 0)
	if err := planRestoreOutside(t.TempDir(), []dr.TreeTarget{folderTarget(team)}, nil); err != nil {
		t.Errorf("root's restore into %s was refused: %v", team, err)
	}
	standSELinuxHost(t, 994)
	if err := planRestoreOutside(t.TempDir(), []dr.TreeTarget{folderTarget(team)}, nil); err == nil || !strings.Contains(err.Error(), sessions.FolderLabelRuleCommand(team)) {
		t.Errorf("the refusal of %s to an account that is not root = %v, want the command that labels it", team, err)
	}
}

// The command that labels a folder takes it, and all it holds, from the service whose type it has. So the restore names
// such a folder with its type and the way out, and no command for it.
func TestARestoreGivesNoCommandForAnotherServicesFolder(t *testing.T) {
	standSELinuxHost(t, 994)
	site, repo := t.TempDir(), t.TempDir()
	old := folderTakenType
	folderTakenType = func(path string) string {
		if path == site {
			return "httpd_sys_content_t"
		}
		return ""
	}
	t.Cleanup(func() { folderTakenType = old })
	err := planRestoreOutside(t.TempDir(), []dr.TreeTarget{folderTarget(site), folderTarget(repo)}, nil)
	if exitcode.From(err) != exitcode.Conflict {
		t.Fatalf("err = %v, want exit %d", err, exitcode.Conflict)
	}
	msg := err.Error()
	for _, want := range []string{site + ": its SELinux type is httpd_sys_content_t", "--files-root <directory>", sessions.FolderLabelCommand(repo)} {
		if !strings.Contains(msg, want) {
			t.Errorf("the refusal lacks %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, sessions.FolderLabelCommand(site)) {
		t.Errorf("the refusal takes the folder from the web server:\n%s", msg)
	}
}

// Run as root, a restore whose folder cannot be written names the folder, the path that blocks it and
// the cause, and no command: root lacks no permission a command could give it, and no command makes a
// folder on a read-only filesystem. An account that is not root still gets the command that makes a
// folder it lacks the permission for, and the cause where no command helps.
func TestARestoreRefusalNamesTheCauseWhereNoCommandCanHelp(t *testing.T) {
	standSELinuxHost(t, 0)
	restoreSELinuxOn = func() bool { return false }
	dataDir := t.TempDir()
	unwritable := &dr.UnwritableFoldersError{Folders: []dr.UnwritableFolder{
		{Tree: "folder-docs", Dest: "/srv/ro/docs", At: "/srv/ro", Cause: syscall.EROFS},
		{Tree: "folder-repo", Dest: "/srv/repo", At: "/srv", Cause: syscall.EACCES},
	}}
	targets := []dr.TreeTarget{folderTarget("/srv/ro/docs"), folderTarget("/srv/repo")}
	err := planRestoreOutside(dataDir, targets, unwritable)
	if exitcode.From(err) != exitcode.Conflict {
		t.Fatalf("root's refusal: %v", err)
	}
	msg := err.Error()
	for _, want := range []string{
		"folder docs (/srv/ro/docs): /srv/ro cannot be written: " + syscall.EROFS.Error(),
		"folder repo (/srv/repo): /srv cannot be written: " + syscall.EACCES.Error(),
		"--files-root <directory>",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("root's refusal lacks %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "install -d") || strings.Contains(msg, "only root can give") {
		t.Fatalf("root's refusal prints a command that cannot work:\n%s", msg)
	}

	processEUID = func() int { return 1000 }
	msg = planRestoreOutside(dataDir, targets, unwritable).Error()
	if !strings.Contains(msg, "folder docs (/srv/ro/docs): /srv/ro cannot be written: "+syscall.EROFS.Error()) ||
		strings.Count(msg, "install -d") != 1 || !strings.Contains(msg, " /srv/repo\n") {
		t.Fatalf("an account's refusal:\n%s", msg)
	}
}
