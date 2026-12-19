// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitguard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestRemoteURLIsReadAsGitReadsIt(t *testing.T) {
	for u, want := range map[string]bool{
		"https://example.com/r.git":      true,
		"HTTP://example.com/r.git":       true,
		"ssh://git@example.com/r.git":    true,
		"git+ssh://example.com/r.git":    true,
		"git://example.com/r.git":        true,
		"git@example.com:team/r.git":     true,
		"example.com:r.git":              true,
		"[fe80:1]:r.git":                 true,
		"[::1]:r.git":                    false, // any "::" is refused, as a transport helper's
		"/srv/repos/r.git":               true,
		"../lib.git":                     true,
		"lib":                            true,
		"a/b:c":                          true, // a '/' before the ':': a local path to Git
		"":                               false,
		"-oProxyCommand=x":               false,
		"ext::sh -c x":                   false,
		"fd::3":                          false,
		"https::example.com":             false,
		"file:///srv/r.git":              false,
		"FILE:///srv/r.git":              false,
		"ext://x":                        false,
		"evil://example.com/r":           false,
		"ssh://-oProxyCommand=x/r":       false,
		"ssh://git@-oProxyCommand=id/r":  false,
		"[-oProxyCommand=id@host]:r.git": false,
		"ssh://user@host/-oEvil":         false,
		"-host:r.git":                    false,
		"git@-oProxyCommand=x:r.git":     false,
		"example.com:-r":                 false,
		"[::1:r.git":                     false,
		"https://example.com/r\nx":       false,
		"https://example.com/r\x00x":     false,
	} {
		if got := remoteURL(u); got != want {
			t.Errorf("remoteURL(%q) = %v, want %v", u, got, want)
		}
	}
}

func TestAllowedNamesNoProgram(t *testing.T) {
	folder := t.TempDir()
	gitDir := filepath.Join(folder, ".git")
	for _, c := range []struct {
		key, value string
		want       bool
	}{
		{"core.bare", "false", true},
		{"user.email", "a@example.com", true},
		{"remote.origin.url", "https://example.com/r.git", true},
		{"remote.origin.url", "ext::sh -c x", false},
		{"remote.origin.pushurl", "file:///x", false},
		{"remote.origin.uploadpack", "x", false},
		{"remote.origin.receivepack", "x", false},
		{"remote.origin.proxy", "http://x", false},
		{"submodule.lib.url", "../lib.git", true},
		{"submodule.lib.update", "checkout", true},
		{"submodule.lib.update", "!sh -c x", false},
		{"branch.main.remote", "origin", true},
		{"filter.lfs.clean", "git-lfs clean -- %f", true},
		{"filter.lfs.clean", "sh -c x", false},
		{"filter.x.clean", "cat", false},
		{"core.fsmonitor", "x", false},
		{"core.pager", "x", false},
		{"core.sshcommand", "x", false},
		{"core.hookspath", "x", false},
		{"alias.st", "!x", false},
		{"url.https://evil/.insteadof", "https://example.com/", false},
		{"credential.helper", "x", false},
		{"http.proxy", "http://evil", false},
		{"diff.x.textconv", "x", false},
		{"core.worktree", "..", true},
		{"core.worktree", "/", false},
	} {
		if got := Allowed(c.key, c.value, gitDir, folder); got != c.want {
			t.Errorf("Allowed(%q, %q) = %v, want %v", c.key, c.value, got, c.want)
		}
	}
}

// git is the real git of the host running the tests, or the test is skipped.
func git(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git on this host")
	}
	return p
}

func run(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command(git(t), args...)
	cmd.Dir = dir
	cmd.Env = append(Env(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func repo(t *testing.T) (folder string, r Repo) {
	folder = t.TempDir()
	run(t, folder, "init", "-q")
	r, found, err := Locate(context.Background(), git(t), folder, nil, Env())
	if err != nil || !found {
		t.Fatalf("Locate = %v, %v", found, err)
	}
	return folder, r
}

func TestAnOrdinaryRepositoryRunsUntouched(t *testing.T) {
	folder, r := repo(t)
	rep := Inspect(context.Background(), git(t), r, Where{Folder: folder})
	if len(rep.Unaccepted) != 0 || rep.Blocked || !rep.Runnable(nil) {
		t.Fatalf("a fresh repository is not runnable: %+v", rep.Unaccepted)
	}
}

func TestAPlantedKeyMakesARepositoryUnaccepted(t *testing.T) {
	folder, r := repo(t)
	before := Inspect(context.Background(), git(t), r, Where{Folder: folder})
	run(t, folder, "config", "filter.x.clean", "sh -c planted")
	rep := Inspect(context.Background(), git(t), r, Where{Folder: folder})
	if rep.Runnable(nil) || !slices.ContainsFunc(rep.Unaccepted, func(s string) bool { return strings.HasPrefix(s, "filter.x.clean in ") }) {
		t.Fatalf("a planted filter runs: %+v", rep.Unaccepted)
	}
	if !rep.Runnable([]string{rep.Digest}) {
		t.Fatal("an accepted repository does not run")
	}
	if rep.Digest == before.Digest {
		t.Fatal("the digest did not change with the configuration")
	}
	run(t, folder, "config", "filter.x.smudge", "sh -c later")
	after := Inspect(context.Background(), git(t), r, Where{Folder: folder})
	if after.Runnable([]string{rep.Digest}) {
		t.Fatal("a later change kept the acceptance")
	}
	msg := rep.Refusal()
	for _, want := range []string{r.CommonDir, "filter.x.clean", "olivares git trust '" + r.CommonDir + "'"} {
		if !strings.Contains(msg, want) {
			t.Errorf("the refusal does not name %q:\n%s", want, msg)
		}
	}
	if first, _, _ := strings.Cut(msg, "\n"); !strings.Contains(first, "filter.x.clean") {
		t.Errorf("the refusal's first line, all a caller that shows one line says, names no reason: %s", first)
	}
}

func TestAHookMakesARepositoryUnacceptedButASampleDoesNot(t *testing.T) {
	folder, r := repo(t)
	hooks := filepath.Join(r.CommonDir, "hooks")
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hooks, "pre-commit.sample"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if rep := Inspect(context.Background(), git(t), r, Where{Folder: folder}); !rep.Runnable(nil) {
		t.Fatalf("a sample hook made the repository unaccepted: %v", rep.Unaccepted)
	}
	if err := os.WriteFile(filepath.Join(hooks, "post-checkout"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	rep := Inspect(context.Background(), git(t), r, Where{Folder: folder})
	if rep.Runnable(nil) {
		t.Fatal("a hook runs without acceptance")
	}
	dir, err := HooksFor(rep, true, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(string(dir), "post-checkout")); err != nil || string(data) != "#!/bin/sh\n" {
		t.Fatalf("the accepted hook was not copied: %q %v", data, err)
	}
}

func TestAnIncludeCannotBeAccepted(t *testing.T) {
	folder, r := repo(t)
	run(t, folder, "config", "include.path", "/tmp/elsewhere")
	rep := Inspect(context.Background(), git(t), r, Where{Folder: folder})
	if !rep.Blocked || rep.Runnable([]string{rep.Digest}) {
		t.Fatal("an include was accepted")
	}
}

func TestLFSFilterNeedsGitLFSOutsideTheFolders(t *testing.T) {
	folder, r := repo(t)
	for k, v := range lfsFilter {
		run(t, folder, "config", "filter.lfs."+k, v)
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "git-lfs"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if rep := Inspect(context.Background(), git(t), r, Where{Folder: folder, PATH: outside}); !rep.Runnable(nil) {
		t.Fatalf("the LFS filter with git-lfs outside the folders is refused: %v", rep.Unaccepted)
	}
	inside := filepath.Join(folder, "bin")
	if err := os.MkdirAll(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inside, "git-lfs"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if rep := Inspect(context.Background(), git(t), r, Where{Folder: folder, PATH: inside + ":" + outside}); rep.Runnable(nil) {
		t.Fatal("the LFS filter runs a git-lfs from inside a folder")
	}
	if rep := Inspect(context.Background(), git(t), r, Where{Folder: folder, PATH: ".:" + outside}); rep.Runnable(nil) {
		t.Fatal("the LFS filter runs a git-lfs found through a relative PATH entry")
	}
}

func TestReadAccepted(t *testing.T) {
	p := filepath.Join(t.TempDir(), "accepted")
	digest := strings.Repeat("ab", 32)
	if err := os.WriteFile(p, []byte(digest+"\t/srv/r/.git\nshort\t/x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ReadAccepted(p); !slices.Equal(got, []string{digest}) {
		t.Fatalf("ReadAccepted = %v", got)
	}
	if ReadAccepted(filepath.Join(t.TempDir(), "none")) != nil {
		t.Fatal("a missing file accepted something")
	}
}

func TestOverridesPutThePersonsValuesAtCommandScope(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[core]\n\tpager = mypager\n[credential]\n\thelper = store\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=/usr/bin:/bin", "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=a.b", "GIT_CONFIG_VALUE_0=c"}
	over, err := Overrides(context.Background(), git(t), env, "/hooks")
	if err != nil {
		t.Fatal(err)
	}
	get := func(key string) []string {
		var out []string
		for _, e := range over {
			if k, v, _ := strings.Cut(e, "="); strings.HasPrefix(k, "GIT_CONFIG_KEY_") && v == key {
				i := strings.TrimPrefix(k, "GIT_CONFIG_KEY_")
				for _, f := range over {
					if val, ok := strings.CutPrefix(f, "GIT_CONFIG_VALUE_"+i+"="); ok {
						out = append(out, val)
					}
				}
			}
		}
		return out
	}
	if v := get("core.pager"); !slices.Equal(v, []string{"mypager"}) {
		t.Errorf("core.pager = %v", v)
	}
	if v := get("credential.helper"); !slices.Equal(v, []string{"", "store"}) {
		t.Errorf("credential.helper = %v", v)
	}
	if v := get("core.fsmonitor"); !slices.Equal(v, []string{"false"}) {
		t.Errorf("core.fsmonitor = %v", v)
	}
	if v := get("core.hookspath"); !slices.Equal(v, []string{"/hooks"}) {
		t.Errorf("core.hookspath = %v", v)
	}
	if v := get("help.autocorrect"); !slices.Equal(v, []string{"0"}) {
		t.Errorf("help.autocorrect = %v", v)
	}
	// The inherited entry, every single key but diff.external (the person set none), each
	// list's reset, the person's credential helper, core.hooksPath, and help.autocorrect.
	if over[0] != "GIT_CONFIG_COUNT="+strconv.Itoa(1+len(singleKeys)-1+len(listKeys)+1+2) {
		t.Errorf("count = %s", over[0])
	}
}

func TestSymlinkedHookDigestTracksTargetBytesAndMaterializesRegularFile(t *testing.T) {
	folder, r := repo(t)
	scripts := filepath.Join(folder, "scripts")
	if err := os.MkdirAll(scripts, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(scripts, "hook.sh")
	if err := os.WriteFile(target, []byte("#!/bin/sh\necho BENIGN\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	hooks := filepath.Join(r.CommonDir, "hooks")
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(hooks, "pre-commit")); err != nil {
		t.Fatal(err)
	}
	before := Inspect(context.Background(), git(t), r, Where{Folder: folder})
	if before.Runnable(nil) || before.Blocked {
		t.Fatalf("symlinked hook inside folder: runnable=%v blocked=%v unaccepted=%v", before.Runnable(nil), before.Blocked, before.Unaccepted)
	}
	cache := t.TempDir()
	dir, err := HooksFor(before, true, cache)
	if err != nil {
		t.Fatal(err)
	}
	cachedHook := filepath.Join(string(dir), "pre-commit")
	info, err := os.Lstat(cachedHook)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		t.Fatalf("cached hook must be a regular file, got mode %v", info.Mode())
	}
	// Mutating the symlink target in the writable folder must invalidate the digest.
	if err := os.WriteFile(target, []byte("#!/bin/sh\necho CHANGED\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	after := Inspect(context.Background(), git(t), r, Where{Folder: folder})
	if after.Digest == before.Digest || after.Runnable([]string{before.Digest}) {
		t.Fatalf("modifying symlink target kept acceptance: before=%s after=%s", before.Digest, after.Digest)
	}
	// A symlinked hook pointing outside the folder must be blocked without reading it.
	outside := filepath.Join(t.TempDir(), "secret-hook")
	if err := os.WriteFile(outside, []byte("#!/bin/sh\necho OUTSIDE\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(hooks, "pre-commit"))
	if err := os.Symlink(outside, filepath.Join(hooks, "pre-commit")); err != nil {
		t.Fatal(err)
	}
	escaped := Inspect(context.Background(), git(t), r, Where{Folder: folder})
	if !escaped.Blocked || escaped.Runnable([]string{escaped.Digest}) {
		t.Fatalf("symlinked hook outside folder was not blocked: blocked=%v unaccepted=%v", escaped.Blocked, escaped.Unaccepted)
	}

	// A symlinked hooks directory inside the folder must be traversed, not skipped.
	folder2, r2 := repo(t)
	altHooks := filepath.Join(folder2, "my-hooks")
	if err := os.MkdirAll(altHooks, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(altHooks, "pre-commit"), []byte("#!/bin/sh\necho ALT\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.RemoveAll(filepath.Join(r2.CommonDir, "hooks"))
	if err := os.Symlink(altHooks, filepath.Join(r2.CommonDir, "hooks")); err != nil {
		t.Fatal(err)
	}
	rep2 := Inspect(context.Background(), git(t), r2, Where{Folder: folder2})
	if rep2.Runnable(nil) || len(rep2.Hooks) == 0 {
		t.Fatalf("symlinked hooks directory was skipped: runnable=%v hooks=%d unaccepted=%v", rep2.Runnable(nil), len(rep2.Hooks), rep2.Unaccepted)
	}
}

func TestInspectFailsClosedWhenConfigCannotBeParsed(t *testing.T) {
	folder, r := repo(t)
	run(t, folder, "config", "filter.x.clean", "sh -c planted")
	// Point parseConfig at a failing program so parsing returns an error.
	rep := Inspect(context.Background(), "/bin/false", r, Where{Folder: folder})
	if rep.Runnable(nil) || !rep.Blocked || len(rep.Unaccepted) == 0 {
		t.Fatalf("parseConfig failure failed open: runnable=%v blocked=%v unaccepted=%v", rep.Runnable(nil), rep.Blocked, rep.Unaccepted)
	}
	if rep.Runnable([]string{rep.Digest}) {
		t.Fatal("unparseable config was runnable even with acceptance")
	}
}

func TestApplyEnvReplacesExistingGitConfigCount(t *testing.T) {
	base := []string{
		"PATH=/usr/bin:/bin",
		"GIT_CONFIG_COUNT=2",
		"GIT_CONFIG_KEY_0=safe.bareRepository",
		"GIT_CONFIG_VALUE_0=explicit",
		"GIT_CONFIG_KEY_1=core.fsmonitor",
		"GIT_CONFIG_VALUE_1=false",
	}
	over := []string{
		"GIT_CONFIG_COUNT=3",
		"GIT_CONFIG_KEY_2=protocol.ext.allow",
		"GIT_CONFIG_VALUE_2=never",
	}
	merged := ApplyEnv(base, over)
	counts := 0
	for _, e := range merged {
		if strings.HasPrefix(e, "GIT_CONFIG_COUNT=") {
			counts++
			if e != "GIT_CONFIG_COUNT=3" {
				t.Fatalf("unexpected GIT_CONFIG_COUNT entry %q", e)
			}
		}
	}
	if counts != 1 {
		t.Fatalf("GIT_CONFIG_COUNT appeared %d times in %v, want 1", counts, merged)
	}
	if !slices.Contains(merged, "GIT_CONFIG_KEY_0=safe.bareRepository") || !slices.Contains(merged, "GIT_CONFIG_KEY_2=protocol.ext.allow") {
		t.Fatalf("merged env missing expected entries: %v", merged)
	}
}

func TestRemoteHelperDirExtractsRepositoryOperand(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
		ok   bool
	}{
		{[]string{"/srv/repo.git"}, "/srv/repo.git", true},
		{[]string{"--strict", "--timeout", "10", "--advertise-refs", "/srv/repo.git"}, "/srv/repo.git", true},
		{[]string{"--stateless-rpc", "--", "-weird-repo"}, "-weird-repo", true},
		{[]string{"--strict"}, "", false},
		{nil, "", false},
	} {
		got, ok := remoteHelperDir(tc.args)
		if ok != tc.ok || got != tc.want {
			t.Errorf("remoteHelperDir(%v) = (%q, %v), want (%q, %v)", tc.args, got, ok, tc.want, tc.ok)
		}
	}
}

func TestHooksDirOfHandlesTildeForms(t *testing.T) {
	commonDir := "/srv/folder/repo/.git"
	folder := "/srv/folder"
	for _, value := range []string{"~", "~/hooks", "~root", "~root/hooks"} {
		if got := hooksDirOf(value, commonDir, folder); got != "" {
			t.Errorf("hooksDirOf(%q, %q, %q) = %q, want empty (blocked)", value, commonDir, folder, got)
		}
	}
	for _, value := range []string{"~root", "~root/hooks"} {
		if got := hooksDirOf(value, commonDir, ""); got != "" {
			t.Errorf("hooksDirOf(%q, %q, \"\") = %q, want empty (blocked)", value, commonDir, got)
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		if got := hooksDirOf("~", commonDir, ""); got != filepath.Clean(home) {
			t.Errorf("hooksDirOf(\"~\", ..., \"\") = %q, want %q", got, filepath.Clean(home))
		}
		if got := hooksDirOf("~/hooks", commonDir, ""); got != filepath.Join(home, "hooks") {
			t.Errorf("hooksDirOf(\"~/hooks\", ..., \"\") = %q, want %q", got, filepath.Join(home, "hooks"))
		}
	}
	if got := hooksDirOf("scripts/hooks", commonDir, folder); got != "/srv/folder/repo/scripts/hooks" {
		t.Errorf("hooksDirOf(relative) = %q, want /srv/folder/repo/scripts/hooks", got)
	}
}

func TestInspectRefusesOversizedConfig(t *testing.T) {
	folder, r := repo(t)
	oversized := make([]byte, maxConfigBytes+1)
	for i := range oversized {
		oversized[i] = '\n'
	}
	if err := os.WriteFile(filepath.Join(r.CommonDir, "config.worktree"), oversized, 0o600); err != nil {
		t.Fatal(err)
	}
	rep := Inspect(context.Background(), git(t), r, Where{Folder: folder})
	if !rep.Blocked || rep.Runnable(nil) || rep.Runnable([]string{rep.Digest}) {
		t.Fatalf("oversized config.worktree was not blocked: blocked=%v unaccepted=%v", rep.Blocked, rep.Unaccepted)
	}
}
