// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"slices"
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

// A folder that an administrator moved to another disk behind a link has the labels of the place it is in: the host's
// rules are asked about that path, and the commands to run are for it. A place in the data directory needs no rule.
func TestARestoreAsksForTheLabelsOfAFolderBehindALinkByItsRealPath(t *testing.T) {
	const link, disk = "/srv/olivares-test-link", "/srv/olivares-test-disk"
	dataDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	behind := func(place string) []dr.TreeTarget {
		target := folderTarget(link)
		target.Real = place
		return []dr.TreeTarget{target}
	}
	standSELinuxHost(t, 994, disk)
	if err := planRestoreOutside(dataDir, behind(disk), nil); err != nil {
		t.Errorf("the folder has the rule for its real path, and the restore is refused: %v", err)
	}
	standSELinuxHost(t, 994, link)
	if err := planRestoreOutside(dataDir, behind(disk), nil); err == nil || !strings.Contains(err.Error(), sessions.FolderLabelRuleCommand(disk)) || strings.Contains(err.Error(), link) {
		t.Errorf("a rule for the path of the link labels nothing: %v; want the command for %s", err, disk)
	}
	unwritable := &dr.UnwritableFoldersError{Folders: []dr.UnwritableFolder{{Tree: "folder-made", Dest: link, At: "/srv"}}}
	if err := planRestoreOutside(dataDir, behind(disk), unwritable); err == nil || !strings.Contains(err.Error(), sessions.FolderLabelCommand(disk)) {
		t.Errorf("a folder that root makes first: %v; want the whole command for %s", err, disk)
	}
	standSELinuxHost(t, 0)
	if err := planRestoreOutside(dataDir, behind("/usr"), nil); err == nil || !strings.Contains(err.Error(), "/usr: it holds the files of other programs") {
		t.Errorf("a link to a system folder: %v; want it refused", err)
	}

	standSELinuxHost(t, 994)
	dataLink := filepath.Join(t.TempDir(), "data")
	if err := os.Symlink(dataDir, dataLink); err != nil {
		t.Fatal(err)
	}
	for _, named := range []string{dataDir, dataLink} {
		if err := planRestoreOutside(named, behind(filepath.Join(dataDir, "workspaces", "w1")), nil); err != nil {
			t.Errorf("a folder behind a link into the data directory %s: %v; want no rule asked for", named, err)
		}
	}
}

func TestRestoredAtSymlinkInsideDataDirPointingOutside(t *testing.T) {
	dataDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outsideDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := folderTarget(filepath.Join(dataDir, "workspaces", "linked"))
	target.Real = filepath.Join(outsideDir, "workspace")
	at, outside := restoredAt(target, dataDir)
	if at != target.Real || !outside {
		t.Errorf("restoredAt(link inside dataDir -> %s) = (%q, %v), want (%q, true)", target.Real, at, outside, target.Real)
	}
	inside := folderTarget(filepath.Join(outsideDir, "link-in"))
	inside.Real = filepath.Join(dataDir, "workspaces", "inside")
	at, outside = restoredAt(inside, dataDir)
	if at != inside.Real || outside {
		t.Errorf("restoredAt(link outside dataDir -> %s) = (%q, %v), want (%q, false)", inside.Real, at, outside, inside.Real)
	}
}

// The data directory's own trees may lie on another disk behind a link: accounts/ with the sign-ins, tools/. A restore
// run by root gives the workspaces' type to registered folders only, since every session may read and write what has it.
func TestARestoreLabelsOnlyRegisteredFoldersForTheSessions(t *testing.T) {
	dataDir, disk := t.TempDir(), t.TempDir()
	behindALink := func(kind, name string, restored bool) dr.TreeTarget {
		place := filepath.Join(disk, name)
		if restored {
			if err := os.Mkdir(place, 0o750); err != nil {
				t.Fatal(err)
			}
		}
		return dr.TreeTarget{Tree: dr.Tree{Kind: kind, Name: name}, Dest: filepath.Join(dataDir, name), Real: place}
	}
	targets := []dr.TreeTarget{
		behindALink(dr.TreeKindData, "accounts", true),
		behindALink(dr.TreeKindData, "tools", true),
		behindALink(dr.TreeKindFolder, "docs", true),
		behindALink(dr.TreeKindFolder, "not-restored", false),
	}
	if got, want := restoredFoldersOutside(targets, dataDir), []string{filepath.Join(disk, "docs")}; !slices.Equal(got, want) {
		t.Errorf("the places that take the workspaces' type = %q, want %q", got, want)
	}
}

// A restore into a data directory that is not there yet, under a link to another disk: a folder inside it is inside it,
// and an account that is not root is asked for no rule.
func TestRestoredAtInADataDirectoryThatIsNotThereYet(t *testing.T) {
	disk, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "data")
	if err := os.Symlink(disk, link); err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(link, "olivares", "new")
	target := folderTarget(filepath.Join(dataDir, "workspaces", "w1"))
	target.Real = filepath.Join(disk, "olivares", "new", "workspaces", "w1")
	if at, outside := restoredAt(target, dataDir); at != target.Real || outside {
		t.Errorf("restoredAt = (%q, %v), want (%q, false)", at, outside, target.Real)
	}
	standSELinuxHost(t, 994)
	if err := planRestoreOutside(dataDir, []dr.TreeTarget{target}, nil); err != nil {
		t.Errorf("a folder inside the data directory asks for a rule: %v", err)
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
