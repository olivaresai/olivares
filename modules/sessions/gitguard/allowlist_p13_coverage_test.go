// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitguard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReportRunnableAndRefusalP13(t *testing.T) {
	t.Parallel()

	clean := Report{
		Repo:   Repo{CommonDir: "/srv/repo/.git"},
		Digest: "abc123",
	}
	if !clean.Runnable(nil) {
		t.Fatalf("clean report with no unaccepted items should be runnable")
	}

	unaccepted := Report{
		Repo:       Repo{CommonDir: "/srv/repo/.git"},
		Unaccepted: []string{"core.sshcommand (config)"},
		Digest:     "digest-1",
	}
	if unaccepted.Runnable(nil) {
		t.Fatalf("unaccepted report without matching digest must not be runnable")
	}
	if unaccepted.Runnable([]string{"other-digest"}) {
		t.Fatalf("unaccepted report with wrong digest must not be runnable")
	}
	if !unaccepted.Runnable([]string{"other-digest", "digest-1"}) {
		t.Fatalf("unaccepted report with matching digest should be runnable")
	}

	blocked := Report{
		Repo:       Repo{CommonDir: "/srv/repo/.git"},
		Unaccepted: []string{"include.path (config)"},
		Digest:     "digest-1",
		Blocked:    true,
	}
	if blocked.Runnable([]string{"digest-1"}) {
		t.Fatalf("blocked report must not be runnable even when digest is accepted")
	}

	// Refusal message formatting for 0, 1, and multiple reasons.
	refEmpty := (Report{Repo: Repo{CommonDir: "/srv/empty/.git"}}).Refusal()
	if !strings.Contains(refEmpty, "it cannot be read") || !strings.Contains(refEmpty, "olivares git trust '/srv/empty/.git'") {
		t.Fatalf("unexpected empty refusal: %s", refEmpty)
	}

	refMulti := (Report{
		Repo:       Repo{CommonDir: "/srv/multi/.git"},
		Unaccepted: []string{"core.fsmonitor (config)", "hook pre-commit"},
	}).Refusal()
	if !strings.Contains(refMulti, "core.fsmonitor (config), and 1 more") {
		t.Fatalf("multi-reason refusal missing summary count: %s", refMulti)
	}
	if !strings.Contains(refMulti, "\thook pre-commit\n") {
		t.Fatalf("multi-reason refusal missing bullet line: %s", refMulti)
	}
}

func TestAllowedConfigKeysP13(t *testing.T) {
	t.Parallel()

	folder := t.TempDir()
	gitDir := filepath.Join(folder, ".git")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	cases := []struct {
		name   string
		key    string
		val    string
		gitDir string
		folder string
		want   bool
	}{
		{"fixed_user_name", "user.name", "Alice", gitDir, folder, true},
		{"fixed_bare", "core.bare", "false", gitDir, folder, true},
		{"fixed_gpg_format", "gpg.format", "ssh", gitDir, folder, true},
		{"dangerous_sshcommand", "core.sshcommand", "sh -c evil", gitDir, folder, false},
		{"dangerous_fsmonitor", "core.fsmonitor", "./hook.sh", gitDir, folder, false},
		{"dangerous_alias", "alias.co", "!id", gitDir, folder, false},
		{"dangerous_hooks_path", "core.hookspath", "/tmp/hooks", gitDir, folder, false},
		{"branch_remote", "branch.main.remote", "origin", gitDir, folder, true},
		{"branch_merge", "branch.main.merge", "refs/heads/main", gitDir, folder, true},
		{"branch_unknown", "branch.main.exec", "sh", gitDir, folder, false},
		{"remote_https_url", "remote.origin.url", "https://github.com/org/repo.git", gitDir, folder, true},
		{"remote_ext_url_denied", "remote.origin.url", "ext::sh -c id", gitDir, folder, false},
		{"remote_fetch_flag", "remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*", gitDir, folder, true},
		{"remote_uploadpack_denied", "remote.origin.uploadpack", "/tmp/evil", gitDir, folder, false},
		{"submodule_url_ok", "submodule.sub.url", "git@github.com:org/sub.git", gitDir, folder, true},
		{"submodule_update_checkout", "submodule.sub.update", "checkout", gitDir, folder, true},
		{"submodule_update_cmd_denied", "submodule.sub.update", "!sh -c evil", gitDir, folder, false},
		{"submodule_active", "submodule.sub.active", "true", gitDir, folder, true},
		{"lfs_clean_exact", "filter.lfs.clean", "git-lfs clean -- %f", gitDir, folder, true},
		{"lfs_clean_tampered", "filter.lfs.clean", "git-lfs clean -- %f; id", gitDir, folder, false},
		{"lfs_required_true", "filter.lfs.required", "true", gitDir, folder, true},
		{"lfs_required_false", "filter.lfs.required", "false", gitDir, folder, false},
		{"worktree_inside", "core.worktree", "..", gitDir, folder, true},
		{"worktree_outside", "core.worktree", "../../outside", gitDir, folder, false},
		{"worktree_no_folder", "core.worktree", "..", gitDir, "", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Allowed(tc.key, tc.val, tc.gitDir, tc.folder); got != tc.want {
				t.Errorf("Allowed(%q, %q) = %v, want %v", tc.key, tc.val, got, tc.want)
			}
		})
	}
}

func TestRemoteURLAndIsSchemeP13(t *testing.T) {
	t.Parallel()

	urlCases := []struct {
		u    string
		want bool
	}{
		{"https://github.com/example/repo.git", true},
		{"http://git.example.com/repo.git", true},
		{"ssh://git@github.com/org/repo.git", true},
		{"git://git.example.com/repo.git", true},
		{"git+ssh://git@example.com/repo.git", true},
		{"ssh+git://git@example.com/repo.git", true},
		{"https://[2001:0db8:0000:0000:0000:0000:0000:0001]/repo.git", true},
		{"git@github.com:org/repo.git", true},
		{"https://[::1]/repo.git", false},
		{"[::1]:/srv/repo.git", false},
		{"/srv/local/repo.git", true},
		{"../relative/repo.git", true},
		// Denied cases.
		{"", false},
		{"-oProxyCommand=evil", false},
		{"ext::sh -c id", false},
		{"file:///etc/passwd", false},
		{"ftp://example.com/repo.git", false},
		{"ssh://-oProxyCommand=x@host/repo", false},
		{"ssh://-host/repo", false},
		{"ssh://host/-repo", false},
		{"ssh://host//-repo", false},
		{"https:///no-authority", false},
		{"https://[]/empty-ipv6", false},
		{"-user@host:repo.git", false},
		{"host:-repo.git", false},
		{"[unclosed:repo.git", false},
		{"https://example.com/repo\nnewline", false},
		{"https://example.com/repo\x00nul", false},
	}
	for _, tc := range urlCases {
		if got := remoteURL(tc.u); got != tc.want {
			t.Errorf("remoteURL(%q) = %v, want %v", tc.u, got, tc.want)
		}
	}

	schemeCases := []struct {
		s    string
		want bool
	}{
		{"https", true},
		{"git+ssh", true},
		{"a.b-c1", true},
		{"", false},
		{"ht_tp", false},
		{"http/1", false},
	}
	for _, tc := range schemeCases {
		if got := isScheme(tc.s); got != tc.want {
			t.Errorf("isScheme(%q) = %v, want %v", tc.s, got, tc.want)
		}
	}
}

func TestInsideFolderP13(t *testing.T) {
	t.Parallel()

	folder := t.TempDir()
	sub := filepath.Join(folder, "sub")
	gitDir := filepath.Join(sub, ".git")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	if insideFolder("", gitDir, folder) {
		t.Fatalf("empty value must be rejected")
	}
	if insideFolder(sub, gitDir, "") {
		t.Fatalf("empty folder must be rejected")
	}
	if !insideFolder(folder, gitDir, folder) {
		t.Fatalf("folder itself should be inside folder")
	}
	if !insideFolder("..", gitDir, folder) {
		t.Fatalf("relative parent inside folder should be allowed")
	}
	if insideFolder(filepath.Dir(folder), gitDir, folder) {
		t.Fatalf("parent of folder must be rejected")
	}
}
