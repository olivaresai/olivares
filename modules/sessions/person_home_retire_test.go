// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
	"github.com/olivaresai/olivares/modules/sessions/accounthome"
)

func TestPersonHomeRetireHelperValidatesTargetPaths(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, bad := range []string{
		"",
		".",
		"..",
		accounthome.PersonsDir,
		accounthome.PersonsDir + "/tenant-1",
		accounthome.PersonsDir + "/../escape",
		accounthome.PersonsDir + "/.hidden/user",
		accounthome.PersonsDir + "/tenant-1/user/extra",
		accounthome.PersonsDir + "/tenant-1/user-1/" + accounthome.ProfileHomesDir,
		accounthome.PersonsDir + "/tenant-1/.launcher-abc/" + accounthome.ProfileHomesDir,
		accounthome.PersonsDir + "/tenant-1/.session-abc/home",
		accounthome.PersonsDir + "/tenant-1/.session-/" + accounthome.ProfileHomesDir,
		accounthome.PersonsDir + "/.hidden/.session-abc/" + accounthome.ProfileHomesDir,
		accounthome.PersonsDir + "/tenant-1/.session-abc/" + accounthome.ProfileHomesDir + "/ppf_1",
		accounthome.GitTrustRootDir,
		accounthome.GitTrustRootDir + "/tenant-1",
		accounthome.GitTrustRootDir + "/../escape",
		accounthome.GitTrustRootDir + "/.hidden/user",
		accounthome.GitTrustRootDir + "/tenant-1/.hidden",
		accounthome.GitTrustRootDir + "/tenant-1/.session-abc",
		accounthome.GitTrustRootDir + "/tenant-1/user-1/" + accounthome.GitTrustDir,
		accounthome.GitTrustRootDir + "/tenant-1/.session-abc/" + accounthome.ProfileHomesDir,
		"other/tenant-1/user",
		"/abs/path",
	} {
		if validPersonRetireDir(bad) {
			t.Errorf("validPersonRetireDir(%q) = true; want false", bad)
		}
		payload, _ := json.Marshal(personHomeRetireRequest{AccountsRoot: root, Dirs: []string{bad}})
		var stderr bytes.Buffer
		if code := RunPersonHomeRetireHelper(bytes.NewReader(payload), &stderr); code == 0 {
			t.Errorf("RunPersonHomeRetireHelper(%q) exited 0; want non-zero", bad)
		}
	}
	for _, good := range []string{
		accounthome.PersonsDir + "/tenant-1/user-1",
		accounthome.PersonsDir + "/tenant-1/.session-abc",
		accounthome.PersonsDir + "/tenant-1/.session-abc/" + accounthome.ProfileHomesDir,
		accounthome.GitTrustRootDir + "/tenant-1/user-1",
	} {
		if !validPersonRetireDir(good) {
			t.Errorf("validPersonRetireDir(%q) = false; want true", good)
		}
	}
}

func TestRemovePersonHomesDelegatesToDRTreeDomainHelper(t *testing.T) {
	root := t.TempDir()
	tenant := model.TenantID("t-retire")
	user := model.ID("u-olga")
	person := accounthome.Person{Tenant: tenant.String(), User: user.String()}
	ownHome, err := person.HomeRelative()
	if err != nil {
		t.Fatal(err)
	}
	ownDir := filepath.Join(root, filepath.FromSlash(ownHome))
	if err := os.MkdirAll(ownDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ownDir, "secret.txt"), []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	launchersRel, err := person.LaunchersRelative()
	if err != nil {
		t.Fatal(err)
	}
	launchersDir := filepath.Join(root, filepath.FromSlash(launchersRel))
	if err := os.MkdirAll(launchersDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(launchersDir, "opencode"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	gitTrustRel, err := person.GitTrustRelative()
	if err != nil {
		t.Fatal(err)
	}
	gitTrustDir := filepath.Join(root, filepath.FromSlash(gitTrustRel))
	if err := os.MkdirAll(gitTrustDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitTrustDir, gitTrustFile), []byte("digest\t/repo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	otherPerson := accounthome.Person{Tenant: tenant.String(), User: "u-emma"}
	otherHome, _ := otherPerson.HomeRelative()
	otherDir := filepath.Join(root, filepath.FromSlash(otherHome))
	if err := os.MkdirAll(otherDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(otherDir, "keep.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	otherGitTrustRel, _ := otherPerson.GitTrustRelative()
	otherGitTrustDir := filepath.Join(root, filepath.FromSlash(otherGitTrustRel))
	if err := os.MkdirAll(otherGitTrustDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(otherGitTrustDir, gitTrustFile), []byte("keep-digest\t/other\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	prevStart := startPersonHomeRetire
	t.Cleanup(func() { startPersonHomeRetire = prevStart })
	var sawHelperArg bool
	var sawDomain string
	var sawEnv []string
	startPersonHomeRetire = func(cmd *exec.Cmd) error {
		if len(cmd.Args) == 2 && cmd.Args[1] == PersonHomeRetireHelperArg {
			sawHelperArg = true
		}
		sawEnv = append([]string(nil), cmd.Env...)
		sawDomain = coreconfine.DRTreeDomain
		return coreconfine.StartInDomain(cmd, coreconfine.DRTreeDomain)
	}

	m := &Module{accountsRoot: root}
	if err := m.removePersonHomes(tenant, user, []string{"run-1"}); err != nil {
		t.Fatalf("removePersonHomes: %v", err)
	}
	if !sawHelperArg || sawDomain != coreconfine.DRTreeDomain {
		t.Fatalf("helper invocation = (arg=%v domain=%q); want (true, %q)", sawHelperArg, sawDomain, coreconfine.DRTreeDomain)
	}
	if len(sawEnv) != 1 || sawEnv[0] != "HOME=/nonexistent" {
		t.Fatalf("helper env = %q; want [HOME=/nonexistent]", sawEnv)
	}
	if _, err := os.Stat(filepath.Dir(ownDir)); !os.IsNotExist(err) {
		t.Fatalf("removed person directory still exists: err=%v", err)
	}
	if _, err := os.Stat(filepath.Dir(gitTrustDir)); !os.IsNotExist(err) {
		t.Fatalf("removed person git-trust directory still exists: err=%v", err)
	}
	if data, err := os.ReadFile(filepath.Join(otherDir, "keep.txt")); err != nil || string(data) != "keep" {
		t.Fatalf("other person's home was disturbed: data=%q err=%v", string(data), err)
	}
	if data, err := os.ReadFile(filepath.Join(otherGitTrustDir, gitTrustFile)); err != nil || string(data) != "keep-digest\t/other\n" {
		t.Fatalf("other person's git-trust was disturbed: data=%q err=%v", string(data), err)
	}
}

func TestPersonHomeRetireHelperPropagatesErrors(t *testing.T) {
	t.Parallel()
	var stderr bytes.Buffer
	if code := RunPersonHomeRetireHelper(strings.NewReader("not-json"), &stderr); code == 0 || !strings.Contains(stderr.String(), "decode") {
		t.Fatalf("code=%d stderr=%q; want non-zero with decode error", code, stderr.String())
	}
}
