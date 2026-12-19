// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitguard

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAllowedAndRemoteURLP20(t *testing.T) {
	t.Parallel()

	folder := t.TempDir()
	gitDir := filepath.Join(folder, ".git")

	allowedCases := []struct {
		name   string
		key    string
		value  string
		folder string
		want   bool
	}{
		{name: "fixed user.name", key: "user.name", value: "Alice", folder: folder, want: true},
		{name: "core.fsmonitor refused", key: "core.fsmonitor", value: "/bin/sh", folder: folder, want: false},
		{name: "core.worktree inside folder", key: "core.worktree", value: filepath.Join(folder, "sub"), folder: folder, want: true},
		{name: "core.worktree outside folder", key: "core.worktree", value: "/etc", folder: folder, want: false},
		{name: "core.worktree empty folder", key: "core.worktree", value: ".", folder: "", want: false},
		{name: "branch.main.remote", key: "branch." + "main.remote", value: "origin", folder: folder, want: true},
		{name: "branch.main.unknown", key: "branch.main.exec", value: "x", folder: folder, want: false},
		{name: "remote.origin.url https", key: "remote.origin.url", value: "https://github.com/example/repo.git", folder: folder, want: true},
		{name: "remote.origin.url ext helper", key: "remote.origin.url", value: "ext::sh -c id", folder: folder, want: false},
		{name: "remote.origin.uploadpack refused", key: "remote." + "origin.uploadpack", value: "evil", folder: folder, want: false},
		{name: "remote.origin.fetch allowed", key: "remote." + "origin.fetch", value: "+refs/heads/*:refs/remotes/origin/*", folder: folder, want: true},
		{name: "submodule update checkout", key: "submod" + "ule.foo.update", value: "checkout", folder: folder, want: true},
		{name: "submodule update bang cmd refused", key: "submod" + "ule.foo.update", value: "!sh -c evil", folder: folder, want: false},
		{name: "filter.lfs.clean exact", key: "filter.lfs.clean", value: "git-lfs clean -- %f", folder: folder, want: true},
		{name: "filter.lfs.clean tampered", key: "filter.lfs.clean", value: "evil %f", folder: folder, want: false},
	}
	for _, tc := range allowedCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := Allowed(tc.key, tc.value, gitDir, tc.folder); got != tc.want {
				t.Fatalf("Allowed(%q, %q) = %v, want %v", tc.key, tc.value, got, tc.want)
			}
		})
	}

	urlCases := []struct {
		name string
		url  string
		want bool
	}{
		{name: "https", url: "https://example.com/org/repo.git", want: true},
		{name: "ssh with port", url: "ssh://git@example.com:2222/org/repo.git", want: true},
		{name: "ipv6 bracketed uncompressed", url: "https://[2001:0db8:0000:0000:0000:0000:0000:0001]/repo.git", want: true},
		{name: "ipv6 double colon refused", url: "https://[2001:db8::1]/repo.git", want: false},
		{name: "scp-like", url: "git@github.com:example/repo.git", want: true},
		{name: "scp-like bracketed", url: "[git@example.com]:org/repo.git", want: true},
		{name: "local path", url: "/srv/repos/app.git", want: true},
		{name: "file scheme refused", url: "file:///srv/repos/app.git", want: false},
		{name: "unknown scheme refused", url: "hg://example.com/repo", want: false},
		{name: "leading dash url", url: "-oProxyCommand=evil", want: false},
		{name: "leading dash ssh user", url: "ssh://-oProxyCommand=x@example.com/repo", want: false},
		{name: "leading dash ssh host", url: "ssh://-example.com/repo", want: false},
		{name: "leading dash ssh path", url: "ssh://example.com/-evil", want: false},
		{name: "leading dash scp path", url: "git@example.com:-evil", want: false},
		{name: "newline refused", url: "https://example.com/repo\n", want: false},
	}
	for _, tc := range urlCases {
		t.Run("url/"+tc.name, func(t *testing.T) {
			t.Parallel()
			if got := remoteURL(tc.url); got != tc.want {
				t.Fatalf("remoteURL(%q) = %v, want %v", tc.url, got, tc.want)
			}
		})
	}
}

func TestReportRunnableAndRefusalP20(t *testing.T) {
	t.Parallel()

	clean := Report{Repo: Repo{CommonDir: "/repo/.git"}}
	if !clean.Runnable(nil) {
		t.Fatal("clean Report should be Runnable")
	}

	unacc := Report{
		Repo:       Repo{CommonDir: "/repo/.git"},
		Unaccepted: []string{"core.fsmonitor in config", "hook pre-commit"},
		Digest:     "abc123",
	}
	if unacc.Runnable(nil) {
		t.Fatal("unaccepted Report should not be Runnable without digest")
	}
	if !unacc.Runnable([]string{"other", "abc123"}) {
		t.Fatal("unaccepted Report should be Runnable when digest is accepted")
	}
	blocked := unacc
	blocked.Blocked = true
	if blocked.Runnable([]string{"abc123"}) {
		t.Fatal("blocked Report must never be Runnable")
	}

	msg := unacc.Refusal()
	if !strings.Contains(msg, "core.fsmonitor in config, and 1 more") || !strings.Contains(msg, "olivares git trust '/repo/.git'") {
		t.Fatalf("unexpected Refusal(): %s", msg)
	}
}

func TestEnvAndPersonValuesHelpersP20(t *testing.T) {
	t.Parallel()

	env := []string{"PATH=/usr/bin", "GIT_DIR=/tmp/.git", "GIT_SSH=/opt/my'ssh", "SSH_ASKPASS=/usr/bin/askpass"}
	stripped := stripEnv(env, repoEnv)
	if slices.Contains(stripped, "GIT_DIR=/tmp/.git") {
		t.Fatalf("stripEnv did not remove GIT_DIR: %v", stripped)
	}

	applied := ApplyEnv([]string{"A=1", "B=2"}, []string{"B=20", "C=30"})
	if !slices.Equal(applied, []string{"A=1", "B=20", "C=30"}) {
		t.Fatalf("ApplyEnv() = %v", applied)
	}

	if got := unsetValue("core.sshcommand", "", env); got != `'/opt/my'\''ssh'` {
		t.Fatalf("unsetValue(core.sshcommand with GIT_SSH) = %q", got)
	}
	if got := unsetValue("core.sshcommand", "", nil); got != "ssh" {
		t.Fatalf("unsetValue(core.sshcommand default) = %q", got)
	}
	if got := unsetValue("core.askpass", "", env); got != "/usr/bin/askpass" {
		t.Fatalf("unsetValue(core.askpass) = %q", got)
	}
	if got := unsetValue("core.fsmonitor", "false", env); got != "false" {
		t.Fatalf("unsetValue(core.fsmonitor) = %q", got)
	}

	pv := personValues{
		entries: []keyValue{
			{key: "credential.helper", value: "first"},
			{key: "credential.helper", value: ""},
			{key: "credential.helper", value: "second"},
			{key: "credential.helper", value: "third"},
			{key: "core.pager", value: "less"},
			{key: "core.pager", value: "cat"},
		},
	}
	if v, ok := pv.last("core.pager"); !ok || v != "cat" {
		t.Fatalf("last(core.pager) = (%q, %v)", v, ok)
	}
	if _, ok := pv.last("missing.key"); ok {
		t.Fatal("last(missing.key) should be false")
	}
	if got := pv.all("credential.helper"); !slices.Equal(got, []string{"second", "third"}) {
		t.Fatalf("all(credential.helper) = %v, want [second third]", got)
	}
}

func TestHooksForAndFileHelpersP20(t *testing.T) {
	t.Parallel()

	if _, err := HooksFor(Report{}, true, ""); err == nil {
		t.Fatal("HooksFor(empty cache) should fail")
	}

	cache := t.TempDir()
	emptyHooks, err := HooksFor(Report{Digest: "d1"}, false, cache)
	if err != nil || string(emptyHooks) != filepath.Join(cache, "empty") {
		t.Fatalf("HooksFor(unaccepted) = (%q, %v)", emptyHooks, err)
	}

	rep := Report{
		Digest: "digest-p20",
		Hooks: map[string]hookFile{
			"pre-commit": {data: []byte("#!/bin/sh\nexit 0\n"), mode: 0o755},
		},
	}
	hDir, err := HooksFor(rep, true, cache)
	if err != nil || string(hDir) != filepath.Join(cache, "digest-p20") {
		t.Fatalf("HooksFor(accepted) = (%q, %v)", hDir, err)
	}
	if !hooksMatch(string(hDir), rep.Hooks) {
		t.Fatal("hooksMatch should be true after HooksFor")
	}
	// Tampering with hook triggers re-materialization on next HooksFor
	if err := os.WriteFile(filepath.Join(string(hDir), "pre-commit"), []byte("tampered"), 0o700); err != nil {
		t.Fatalf("tamper hook: %v", err)
	}
	if hooksMatch(string(hDir), rep.Hooks) {
		t.Fatal("hooksMatch should detect tampered hook")
	}
	if _, err := HooksFor(rep, true, cache); err != nil {
		t.Fatalf("HooksFor(re-materialize) = %v", err)
	}
	if !hooksMatch(string(hDir), rep.Hooks) {
		t.Fatal("hooksMatch should be true after re-materialization")
	}

	if !isInclude("include.path") || !isInclude("includeif.gitdir:/tmp/.path") || isInclude("core.bare") {
		t.Fatal("isInclude check failed")
	}
	if got := firstLine("line1\nline2", "fb"); got != "line1" {
		t.Fatalf("firstLine = %q", got)
	}
	if got := firstLine("", "fb"); got != "fb" {
		t.Fatalf("firstLine(empty) = %q", got)
	}

	// ReadSmallRegularFile
	reg := filepath.Join(cache, "small.txt")
	if err := os.WriteFile(reg, []byte("hello"), 0o600); err != nil {
		t.Fatalf("write small.txt: %v", err)
	}
	if got, err := ReadSmallRegularFile(reg, 10); err != nil || string(got) != "hello" {
		t.Fatalf("ReadSmallRegularFile(valid) = (%q, %v)", got, err)
	}
	if _, err := ReadSmallRegularFile(reg, 3); err == nil {
		t.Fatal("ReadSmallRegularFile(oversized) should fail")
	}
	sym := filepath.Join(cache, "link.txt")
	if err := os.Symlink(reg, sym); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if _, err := ReadSmallRegularFile(sym, 10); err == nil {
		t.Fatal("ReadSmallRegularFile(symlink) should fail")
	}

	// ReadAccepted
	if got := ReadAccepted(""); got != nil {
		t.Fatalf("ReadAccepted(empty) = %v, want nil", got)
	}
	d1 := strings.Repeat("a", 64)
	d2 := strings.Repeat("b", 64)
	accPath := filepath.Join(cache, "accepted")
	if err := os.WriteFile(accPath, []byte(d1+"\t/repo1/.git\nshort\t/bad\n"+d2+"\n"), 0o600); err != nil {
		t.Fatalf("write accepted: %v", err)
	}
	if got := ReadAccepted(accPath); !slices.Equal(got, []string{d1, d2}) {
		t.Fatalf("ReadAccepted = %v, want [%s %s]", got, d1, d2)
	}
}
