// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/modules/sessions"
)

// Community 1.0.0 on AlmaLinux 10.2, enforcing: a folder registered at /srv/larkspur/platform-api,
// labeled on the first server by its administrator, was restored on a second one with its files and the type its
// path has there (var_t): every person got 424 and nothing named the cause. The restore gives such a folder the
// workspaces' type before restorecon, says so, and when it cannot, fails naming the command.
func TestDRRestoreLabelsTheFoldersItWroteOutsideTheDataDirectory(t *testing.T) {
	prevLabel, prevRelabel := labelRestoredFolders, restoreSELinuxLabels
	t.Cleanup(func() { labelRestoredFolders, restoreSELinuxLabels = prevLabel, prevRelabel })
	var order []string
	labelRestoredFolders = func(folders []string) (bool, error) {
		order = append(order, "label "+strings.Join(folders, " "))
		return true, nil
	}
	restoreSELinuxLabels = func(_ string, paths []string) (bool, dr.LabelsLeft, error) {
		order = append(order, "restorecon "+strings.Join(paths, " "))
		return true, dr.LabelsLeft{}, nil
	}
	data, folder := "/var/lib/olivares", "/srv/larkspur/platform-api"
	var stderr bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetErr(&stderr)
	if err := relabelRestored(cmd, data, []string{folder}, nil); err != nil {
		t.Fatal(err)
	}
	if want := []string{"label " + folder, "restorecon " + data + " " + folder}; strings.Join(order, "|") != strings.Join(want, "|") {
		t.Fatalf("calls %q, want %q: the rule must be there before restorecon applies it", order, want)
	}
	if !strings.Contains(stderr.String(), "have the workspaces' type (olivares_workspace_t") || !strings.Contains(stderr.String(), folder) {
		t.Errorf("the restore does not say it labeled the folder:\n%s", stderr.String())
	}

	labelRestoredFolders = func([]string) (bool, error) { return false, errors.New("semanage failed") }
	err := relabelRestored(cmd, data, []string{folder}, nil)
	if err == nil || !strings.Contains(err.Error(), "semanage failed") || !strings.Contains(err.Error(), sessions.FolderLabelCommand(folder)) {
		t.Fatalf("a failed label: %v; want the restore to fail naming the command", err)
	}
	restore := errors.New("the restore's own failure")
	if err := relabelRestored(cmd, data, []string{folder}, restore); !errors.Is(err, restore) || !strings.Contains(err.Error(), "semanage failed") {
		t.Fatalf("a failed restore and a failed label: %v; want both", err)
	}
}

// labelRestoredFolders adds the rule with semanage, modifies one the host already has for that path, says
// nothing without SELinux or without the product's policy, and names semanage when it is missing.
func TestLabelRestoredFoldersAddsOrModifiesTheHostsRule(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script stands for semanage")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	script := "#!/bin/sh\necho \"LC_ALL=${LC_ALL:-} $*\" >> " + log + "\n" +
		"case \"$*\" in *'-a -t olivares_workspace_t /srv/again(/.*)?'*) echo 'ValueError: File context for /srv/again(/.*)? already defined' >&2; exit 1;; esac\n"
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "semanage"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	enforce, context := filepath.Join(dir, "enforce"), filepath.Join(dir, "context")
	for _, f := range []string{enforce, context} {
		if err := os.WriteFile(f, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	prevEnforce, prevContext, prevTool := selinuxEnforcePath, selinuxContextPath, selinuxTool
	t.Cleanup(func() { selinuxEnforcePath, selinuxContextPath, selinuxTool = prevEnforce, prevContext, prevTool })
	selinuxEnforcePath, selinuxContextPath = enforce, context
	selinuxTool = func(name string) (string, error) {
		p := filepath.Join(bin, name)
		if _, err := os.Stat(p); err != nil {
			return "", &fs.PathError{Op: "find", Path: name, Err: fs.ErrNotExist}
		}
		return p, nil
	}

	labeled, err := labelRestoredFolders([]string{"/srv/larkspur/platform-api", "/srv/again"})
	if err != nil || !labeled {
		t.Fatalf("label = %v, %v", labeled, err)
	}
	calls, _ := os.ReadFile(log)
	want := "LC_ALL=C fcontext -a -t olivares_workspace_t /srv/larkspur/platform-api(/.*)?\n" +
		"LC_ALL=C fcontext -a -t olivares_workspace_t /srv/again(/.*)?\n" +
		"LC_ALL=C fcontext -m -t olivares_workspace_t /srv/again(/.*)?\n"
	if string(calls) != want {
		t.Fatalf("semanage calls:\n%s\nwant:\n%s", calls, want)
	}

	if labeled, err := labelRestoredFolders(nil); labeled || err != nil {
		t.Errorf("nothing restored outside: %v, %v; want nothing done", labeled, err)
	}
	selinuxContextPath = filepath.Join(dir, "absent")
	if labeled, err := labelRestoredFolders([]string{"/srv/x"}); labeled || err != nil {
		t.Errorf("a policy without the workspaces' type: %v, %v; want nothing done", labeled, err)
	}
	selinuxContextPath = context
	selinuxEnforcePath = filepath.Join(dir, "absent")
	if labeled, err := labelRestoredFolders([]string{"/srv/x"}); labeled || err != nil {
		t.Errorf("without SELinux: %v, %v; want nothing done", labeled, err)
	}
	selinuxEnforcePath = enforce
	selinuxTool = func(name string) (string, error) {
		return "", &fs.PathError{Op: "find", Path: name, Err: fs.ErrNotExist}
	}
	if _, err := labelRestoredFolders([]string{"/srv/x"}); err == nil || !strings.Contains(err.Error(), "semanage is not installed") {
		t.Errorf("without semanage: %v; want it named", err)
	}
	if _, err := folderDefaultSELinuxType("/srv/x"); err == nil || !strings.Contains(err.Error(), "matchpathcon is not installed") {
		t.Errorf("without matchpathcon: %v; want it named", err)
	}
}
