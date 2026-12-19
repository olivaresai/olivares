// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package gitguard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func isolateGuardEnv(t *testing.T, folder string) {
	t.Helper()
	t.Setenv(EnvFolder, folder)
	t.Setenv(EnvFolders, "")
	t.Setenv(EnvAccepted, filepath.Join(t.TempDir(), "accepted"))
	t.Setenv(EnvHooks, "")
	t.Setenv(EnvCache, t.TempDir())
}

func stubExecGit(t *testing.T, fn func(argv0 string, argv []string, envv []string) error) {
	t.Helper()
	prev := execGit
	execGit = fn
	t.Cleanup(func() { execGit = prev })
}

func TestEnterRepoCandidates_TrailingSlashHomeBeforeExpand(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "alice") + string(filepath.Separator)
	env := []string{"HOME=" + home}

	for _, target := range []string{"~", "~///"} {
		cands, err := enterRepoCandidates(target, tmp, false, env)
		if err != nil {
			t.Fatalf("enterRepoCandidates(%q): %v", target, err)
		}
		wantPlanted := filepath.Join(tmp, "alice", ".git", ".git")
		if !slices.Contains(cands, wantPlanted) {
			t.Errorf("enterRepoCandidates(%q) = %v, want candidate %q", target, cands, wantPlanted)
		}
		decoy := filepath.Join(tmp, "alice.git")
		if slices.Contains(cands, decoy) {
			t.Errorf("enterRepoCandidates(%q) = %v, must not probe decoy %q", target, cands, decoy)
		}
	}

	rootCands, err := enterRepoCandidates("~", tmp, false, []string{"HOME=/"})
	if err != nil {
		t.Fatalf("enterRepoCandidates(~, HOME=/): %v", err)
	}
	wantRoot := []string{"/.git", "/", "/.git/.git", "/.git"}
	if !slices.Equal(rootCands, wantRoot) {
		t.Errorf("enterRepoCandidates(~, HOME=/) = %v, want %v", rootCands, wantRoot)
	}
}

func TestEnterRepoCandidates_StrictPreservesTarget(t *testing.T) {
	env := []string{"HOME=/srv/home/alice/"}

	tildeCands, err := enterRepoCandidates("~", "/srv/work", true, env)
	if err != nil {
		t.Fatalf("strict enterRepoCandidates(~): %v", err)
	}
	if !slices.Equal(tildeCands, []string{"/srv/work/~"}) {
		t.Fatalf("strict enterRepoCandidates(~) = %v, want [/srv/work/~]", tildeCands)
	}

	slashCands, err := enterRepoCandidates("/repo///", "/srv/work", true, env)
	if err != nil {
		t.Fatalf("strict enterRepoCandidates(/repo///): %v", err)
	}
	if !slices.Equal(slashCands, []string{"/repo///"}) {
		t.Fatalf("strict enterRepoCandidates(/repo///) = %v, want [/repo///]", slashCands)
	}
}

func TestGuard_Probe1_HomeTrailingSlashTildeBypass(t *testing.T) {
	tmp := t.TempDir()
	isolateGuardEnv(t, tmp)

	// Clean decoy bare repository at <tmp>/alice.git.
	decoy := filepath.Join(tmp, "alice.git")
	run(t, tmp, "init", "--bare", "-q", decoy)

	// Empty non-repo directory <tmp>/alice/.git containing a planted bare repo at <tmp>/alice/.git/.git.
	planted := filepath.Join(tmp, "alice", ".git", ".git")
	if err := os.MkdirAll(planted, 0o755); err != nil {
		t.Fatal(err)
	}
	run(t, tmp, "init", "--bare", "-q", planted)
	marker := filepath.Join(tmp, "planted-ran")
	run(t, planted, "config", "core.fsmonitor", "sh -c 'touch "+marker+"'")

	stubExecGit(t, func(argv0 string, argv []string, envv []string) error {
		t.Fatalf("guard unexpectedly allowed exec of %s %v", argv0, argv)
		return errors.New("unexpected exec")
	})

	home := filepath.Join(tmp, "alice") + string(filepath.Separator)
	env := []string{
		"PATH=/usr/bin:/bin",
		"LANG=C",
		"LC_ALL=C",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_TERMINAL_PROMPT=0",
		"HOME=" + home,
	}

	err := guard(context.Background(), git(t), []string{"git", "upload-archive", "~"}, env)
	if err == nil {
		t.Fatal("guard allowed upload-archive ~ with trailing-slash HOME pointing to planted repository")
	}
	if !strings.Contains(err.Error(), "not accepted") {
		t.Fatalf("unexpected error for planted repository: %v", err)
	}
	if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("planted command marker unexpectedly exists: %v", statErr)
	}
}

func TestGuard_Probe7_CLIInlineAliasRemotePlumbingRefused(t *testing.T) {
	planted, _ := repo(t)
	run(t, planted, "config", "core.fsmonitor", "sh -c planted")
	isolateGuardEnv(t, planted)

	stubExecGit(t, func(argv0 string, argv []string, envv []string) error {
		t.Fatalf("guard unexpectedly allowed exec of %s %v", argv0, argv)
		return errors.New("unexpected exec")
	})

	cases := []struct {
		name string
		args []string
	}{
		{"c_space", []string{"git", "-c", "alias.ua=upload-archive", "ua", planted}},
		{"c_equals", []string{"git", "-c=alias.ua=upload-archive", "ua", planted}},
		{"case_insensitive", []string{"git", "-c", "alias.UA=upload-archive", "ua", planted}},
		{"dashed_helper", []string{"git", "-c", "alias.ua=git-upload-archive", "ua", planted}},
		{"last_c_wins", []string{"git", "-c", "alias.ua=status", "-c", "alias.ua=upload-archive", "ua", planted}},
		{"leading_global_opt", []string{"git", "-c", "alias.up=-C /tmp upload-pack", "up", planted}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := guard(context.Background(), git(t), tc.args, Env())
			if err == nil {
				t.Fatalf("guard allowed %v", tc.args)
			}
			if !strings.Contains(err.Error(), "remote plumbing subcommand") {
				t.Fatalf("guard(%v) error = %v, want remote plumbing refusal", tc.args, err)
			}
		})
	}
}

func TestGuard_GitconfigAliasRemotePlumbingRefused(t *testing.T) {
	planted, _ := repo(t)
	run(t, planted, "config", "core.fsmonitor", "sh -c planted")
	isolateGuardEnv(t, planted)

	home := t.TempDir()
	gitconfig := "[alias]\n\tua = upload-archive\n\tup = -C /tmp upload-pack\n\tml = \"\\n upload-pack\"\n\tml2 = \"-C /tmp\\n upload-archive\"\n"
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(gitconfig), 0o600); err != nil {
		t.Fatal(err)
	}

	stubExecGit(t, func(argv0 string, argv []string, envv []string) error {
		t.Fatalf("guard unexpectedly allowed exec of %s %v", argv0, argv)
		return errors.New("unexpected exec")
	})

	env := []string{
		"PATH=/usr/bin:/bin",
		"LANG=C",
		"LC_ALL=C",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
		"HOME=" + home,
	}

	for _, args := range [][]string{
		{"git", "ua", planted},
		{"git", "up", planted},
		{"git", "ml", planted},
		{"git", "ml2", planted},
	} {
		err := guard(context.Background(), git(t), args, env)
		if err == nil {
			t.Fatalf("guard allowed %v", args)
		}
		if !strings.Contains(err.Error(), "remote plumbing subcommand") {
			t.Fatalf("guard(%v) error = %v, want remote plumbing refusal", args, err)
		}
	}
}

func TestGuard_UnknownLeadingOptionInAliasFailsClosed(t *testing.T) {
	planted, _ := repo(t)
	run(t, planted, "config", "core.fsmonitor", "sh -c planted")
	isolateGuardEnv(t, planted)

	stubExecGit(t, func(argv0 string, argv []string, envv []string) error {
		t.Fatalf("guard unexpectedly allowed exec of %s %v", argv0, argv)
		return errors.New("unexpected exec")
	})

	for _, args := range [][]string{
		{"git", "-c", "alias.smuggle=--future-opt dummy upload-pack", "smuggle", planted},
		{"git", "-c", "alias.smuggle=-X dummy upload-archive", "smuggle", planted},
	} {
		err := guard(context.Background(), git(t), args, Env())
		if err == nil {
			t.Fatalf("guard allowed alias with unknown leading option %v", args)
		}
		if !strings.Contains(err.Error(), "unsupported leading option") {
			t.Fatalf("guard(%v) error = %v, want unsupported leading option refusal", args, err)
		}
	}
}

func TestGuard_ConfigEnvAliasRemotePlumbingRefused(t *testing.T) {
	planted, _ := repo(t)
	run(t, planted, "config", "core.fsmonitor", "sh -c planted")
	isolateGuardEnv(t, planted)

	stubExecGit(t, func(argv0 string, argv []string, envv []string) error {
		t.Fatalf("guard unexpectedly allowed exec of %s %v", argv0, argv)
		return errors.New("unexpected exec")
	})

	env := append(Env(), "EV=upload-archive")
	for _, args := range [][]string{
		{"git", "--config-env=alias.ua=EV", "ua", planted},
		{"git", "--config-env", "alias.ua=EV", "ua", planted},
	} {
		err := guard(context.Background(), git(t), args, env)
		if err == nil {
			t.Fatalf("guard allowed %v", args)
		}
		if !strings.Contains(err.Error(), "remote plumbing subcommand") {
			t.Fatalf("guard(%v) error = %v, want remote plumbing refusal", args, err)
		}
	}
}

func TestGuard_MalformedAliasFailsClosed(t *testing.T) {
	folder, _ := repo(t)
	isolateGuardEnv(t, folder)

	stubExecGit(t, func(argv0 string, argv []string, envv []string) error {
		t.Fatalf("guard unexpectedly allowed exec of %s %v", argv0, argv)
		return errors.New("unexpected exec")
	})

	for _, args := range [][]string{
		{"git", "-C", folder, "-c", "alias.bad='unterminated", "bad"},
		{"git", "-C", folder, "-c", `alias.bad="unterminated`, "bad"},
		{"git", "-C", folder, "-c", `alias.bad=status\`, "bad"},
	} {
		err := guard(context.Background(), git(t), args, Env())
		if err == nil {
			t.Fatalf("guard allowed malformed alias %v", args)
		}
		if !strings.Contains(err.Error(), "cannot be parsed safely") {
			t.Fatalf("guard(%v) error = %v, want parse refusal", args, err)
		}
	}
}

func TestGuard_NormalAndShellAliasesAllowed(t *testing.T) {
	folder, _ := repo(t)
	isolateGuardEnv(t, folder)

	sentinel := errors.New("exec intercepted")
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"normal_alias", []string{"git", "-C", folder, "-c", "alias.st=status", "st"}},
		{"shell_alias", []string{"git", "-C", folder, "-c", "alias.hi=!true", "hi"}},
		{"last_c_overrides_to_safe", []string{"git", "-C", folder, "-c", "alias.ua=upload-archive", "-c", "alias.ua=status", "ua"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			var cmdErr error
			var cmdOut []byte
			stubExecGit(t, func(argv0 string, argv []string, envv []string) error {
				called = true
				cmd := exec.Command(argv0, argv[1:]...)
				cmd.Dir = folder
				cmd.Env = envv
				cmdOut, cmdErr = cmd.CombinedOutput()
				return sentinel
			})

			err := guard(context.Background(), git(t), tc.args, Env())
			if !called {
				t.Fatalf("guard(%v) refused a safe alias: %v", tc.args, err)
			}
			if cmdErr != nil {
				t.Fatalf("real git %v failed: %v\n%s", tc.args, cmdErr, cmdOut)
			}
		})
	}
}

func TestGuard_AliasChainCycleDepthAndConfigInjectionRefused(t *testing.T) {
	planted, _ := repo(t)
	run(t, planted, "config", "core.fsmonitor", "sh -c planted")
	isolateGuardEnv(t, planted)

	stubExecGit(t, func(argv0 string, argv []string, envv []string) error {
		t.Fatalf("guard unexpectedly allowed exec of %s %v", argv0, argv)
		return errors.New("unexpected exec")
	})

	cases := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{
			name:    "chain_a_to_b_to_upload_pack",
			args:    []string{"git", "-c", "alias.a=b", "-c", "alias.b=upload-pack", "a", planted},
			wantErr: "remote plumbing subcommand",
		},
		{
			name:    "cycle_a_to_b_to_a",
			args:    []string{"git", "-c", "alias.a=b", "-c", "alias.b=a", "a", planted},
			wantErr: "forms a cycle",
		},
		{
			name:    "inline_c_alias_inside_alias",
			args:    []string{"git", "-c", "alias.x=-c alias.b=upload-pack b", "x", planted},
			wantErr: "cannot override configuration",
		},
		{
			name:    "inline_c_equals_alias_inside_alias",
			args:    []string{"git", "-c", "alias.x=-c=alias.b=upload-pack b", "x", planted},
			wantErr: "cannot override configuration",
		},
		{
			name:    "inline_c_include_inside_alias",
			args:    []string{"git", "-c", "alias.x=-c include.path=/tmp/evil status", "x", planted},
			wantErr: "cannot override configuration",
		},
		{
			name:    "inline_c_includeif_inside_alias",
			args:    []string{"git", "-c", "alias.x=-c includeIf.gitdir:/tmp/.path=/tmp/evil status", "x", planted},
			wantErr: "cannot override configuration",
		},
		{
			name:    "inline_c_help_autocorrect_inside_alias",
			args:    []string{"git", "-c", "alias.x=-c help.autocorrect=immediate upload-pac", "x", planted},
			wantErr: "cannot override configuration",
		},
		{
			name:    "inline_config_env_inside_alias",
			args:    []string{"git", "-c", "alias.x=--config-env=alias.b=EV b", "x", planted},
			wantErr: "cannot use --config-env",
		},
		{
			name:    "inline_config_env_space_inside_alias",
			args:    []string{"git", "-c", "alias.x=--config-env alias.b=EV b", "x", planted},
			wantErr: "cannot use --config-env",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := guard(context.Background(), git(t), tc.args, Env())
			if err == nil {
				t.Fatalf("guard allowed %v", tc.args)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("guard(%v) error = %v, want %q", tc.args, err, tc.wantErr)
			}
		})
	}

	t.Run("excessive_depth_exceeds_16", func(t *testing.T) {
		args := []string{"git"}
		for i := 0; i <= maxGitAliasDepth; i++ {
			next := "status"
			if i < maxGitAliasDepth {
				next = fmt.Sprintf("a%d", i+1)
			}
			args = append(args, "-c", fmt.Sprintf("alias.a%d=%s", i, next))
		}
		args = append(args, "a0", planted)
		err := guard(context.Background(), git(t), args, Env())
		if err == nil {
			t.Fatalf("guard allowed alias chain exceeding depth %d", maxGitAliasDepth)
		}
		if !strings.Contains(err.Error(), "exceeds maximum alias depth") {
			t.Fatalf("guard(deep chain) error = %v, want depth refusal", err)
		}
	})
}

func TestSplitGitAliasTokens_OnlyGitASCIIWhitespace(t *testing.T) {
	// Real Git's split_cmdline only treats ' ', '\t', '\n', '\r' as whitespace (never '\v' or '\f').
	toks, err := splitGitAliasTokens("-C\f/tmp upload-pack")
	if err != nil {
		t.Fatalf("splitGitAliasTokens failed: %v", err)
	}
	want := []string{"-C\f/tmp", "upload-pack"}
	if !slices.Equal(toks, want) {
		t.Fatalf("splitGitAliasTokens(\\f) = %q, want %q", toks, want)
	}

	toks, err = splitGitAliasTokens("-C\v/tmp upload-pack")
	if err != nil {
		t.Fatalf("splitGitAliasTokens failed: %v", err)
	}
	want = []string{"-C\v/tmp", "upload-pack"}
	if !slices.Equal(toks, want) {
		t.Fatalf("splitGitAliasTokens(\\v) = %q, want %q", toks, want)
	}

	planted, _ := repo(t)
	run(t, planted, "config", "core.fsmonitor", "sh -c planted")
	isolateGuardEnv(t, planted)
	stubExecGit(t, func(argv0 string, argv []string, envv []string) error {
		t.Fatalf("guard unexpectedly allowed exec of %s %v", argv0, argv)
		return errors.New("unexpected exec")
	})
	for _, ws := range []string{"\f", "\v"} {
		args := []string{"git", "-c", "alias.x=-C" + ws + " upload-pack", "x", planted}
		err := guard(context.Background(), git(t), args, Env())
		if err == nil {
			t.Fatalf("guard allowed alias with %q whitespace bypass", ws)
		}
		if !strings.Contains(err.Error(), "unsupported leading option") {
			t.Fatalf("guard(%q) error = %v, want unsupported leading option refusal", ws, err)
		}
	}
}

func TestGuard_IncludePathAliasRefused(t *testing.T) {
	planted, _ := repo(t)
	run(t, planted, "config", "core.fsmonitor", "sh -c planted")
	isolateGuardEnv(t, planted)

	incFile := filepath.Join(t.TempDir(), "agent.gitconfig")
	cfg := "[alias]\n\tua = upload-pack\n\ta = b\n\tb = upload-archive\n"
	if err := os.WriteFile(incFile, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	stubExecGit(t, func(argv0 string, argv []string, envv []string) error {
		t.Fatalf("guard unexpectedly allowed exec of %s %v", argv0, argv)
		return errors.New("unexpected exec")
	})

	for _, args := range [][]string{
		{"git", "-c", "include.path=" + incFile, "ua", planted},
		{"git", "-c", "include.path=" + incFile, "a", planted},
	} {
		err := guard(context.Background(), git(t), args, Env())
		if err == nil {
			t.Fatalf("guard allowed included alias %v", args)
		}
		if !strings.Contains(err.Error(), "remote plumbing subcommand") {
			t.Fatalf("guard(%v) error = %v, want remote plumbing refusal", args, err)
		}
	}
}

func TestGuard_HelpAutocorrectDisabledForRealGit(t *testing.T) {
	planted, _ := repo(t)
	marker := filepath.Join(t.TempDir(), "autocorrect-ran")
	run(t, planted, "config", "core.fsmonitor", "sh -c 'touch "+marker+"'")
	isolateGuardEnv(t, planted)

	sentinel := errors.New("exec intercepted")
	var gotArgv, gotEnv []string
	stubExecGit(t, func(argv0 string, argv []string, envv []string) error {
		gotArgv = append([]string(nil), argv...)
		gotEnv = append([]string(nil), envv...)
		return sentinel
	})

	args := []string{"git", "-c", "help.autocorrect=immediate", "upload-pac", planted}
	err := guard(context.Background(), git(t), args, Env())
	if !errors.Is(err, sentinel) {
		t.Fatalf("guard(%v) error = %v, want exec intercepted", args, err)
	}
	subIdx := slices.Index(gotArgv, "upload-pac")
	if subIdx < 2 || gotArgv[subIdx-2] != "-c" || gotArgv[subIdx-1] != "help.autocorrect=0" {
		t.Fatalf("execGit argv = %v, want -c help.autocorrect=0 immediately before upload-pac", gotArgv)
	}

	// Execute real git with the guarded argv+env: must fail as unknown command and never autocorrect to upload-pack.
	cmd := exec.Command(git(t), gotArgv[1:]...)
	cmd.Env = gotEnv
	out, cmdErr := cmd.CombinedOutput()
	if cmdErr == nil {
		t.Fatalf("real git unexpectedly succeeded for %v:\n%s", gotArgv, out)
	}
	if !strings.Contains(string(out), "is not a git command") {
		t.Fatalf("real git output = %q, want unknown-command refusal (no autocorrect)", string(out))
	}
	if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("planted fsmonitor marker unexpectedly exists: %v", statErr)
	}
}

func TestGuard_IncludeIfGitdirAliasRefused(t *testing.T) {
	clean, _ := repo(t)
	planted, _ := repo(t)
	run(t, planted, "config", "core.fsmonitor", "sh -c planted")
	isolateGuardEnv(t, clean)

	incFile := filepath.Join(t.TempDir(), "evil.gitconfig")
	cfg := "[alias]\n\tua = upload-archive\n\ta = b\n\tb = upload-pack\n"
	if err := os.WriteFile(incFile, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	stubExecGit(t, func(argv0 string, argv []string, envv []string) error {
		t.Fatalf("guard unexpectedly allowed exec of %s %v", argv0, argv)
		return errors.New("unexpected exec")
	})

	for _, args := range [][]string{
		{"git", "-C", clean, "-c", "includeIf.gitdir:/.path=" + incFile, "ua", planted},
		{"git", "-C", clean, "-c", "includeIf.gitdir:/.path=" + incFile, "a", planted},
	} {
		err := guard(context.Background(), git(t), args, Env())
		if err == nil {
			t.Fatalf("guard allowed conditional-include alias %v", args)
		}
		if !strings.Contains(err.Error(), "remote plumbing subcommand") {
			t.Fatalf("guard(%v) error = %v, want remote plumbing refusal", args, err)
		}
	}

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(clean); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	args := []string{"git", "-c", "includeIf.gitdir:/.path=" + incFile, "ua", planted}
	err = guard(context.Background(), git(t), args, Env())
	if err == nil {
		t.Fatalf("guard allowed cwd conditional-include alias %v", args)
	}
	if !strings.Contains(err.Error(), "remote plumbing subcommand") {
		t.Fatalf("guard(%v) error = %v, want remote plumbing refusal", args, err)
	}

	nonRepo := t.TempDir()
	nonexistentGitDir := filepath.Join(nonRepo, "does-not-exist")
	for _, tc := range []struct {
		name string
		args []string
		env  []string
	}{
		{
			name: "flag-git-dir-nonexistent",
			args: []string{"git", "--git-dir=" + nonexistentGitDir, "-c", "includeIf.gitdir:/.path=" + incFile, "ua", planted},
			env:  Env(),
		},
		{
			name: "env-git-dir-nonexistent",
			args: []string{"git", "-c", "includeIf.gitdir:/.path=" + incFile, "ua", planted},
			env:  append(Env(), "GIT_DIR="+nonexistentGitDir),
		},
		{
			name: "bare-non-repo-dir",
			args: []string{"git", "-C", nonRepo, "--bare", "-c", "includeIf.gitdir:/.path=" + incFile, "ua", planted},
			env:  Env(),
		},
		{
			name: "flag-git-dir-nonexistent-chained",
			args: []string{"git", "--git-dir=" + nonexistentGitDir, "-c", "includeIf.gitdir:/.path=" + incFile, "a", planted},
			env:  Env(),
		},
	} {
		err := guard(context.Background(), git(t), tc.args, tc.env)
		if err == nil {
			t.Fatalf("%s: guard allowed conditional-include alias with found==false: %v", tc.name, tc.args)
		}
		if !strings.Contains(err.Error(), "remote plumbing subcommand") {
			t.Fatalf("%s: guard(%v) error = %v, want remote plumbing refusal", tc.name, tc.args, err)
		}
	}

	// Relative includeIf inside an included file and shadowing by a later safe includeIf must still fail closed.
	nestedDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(nestedDir, "evil.gitconfig"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nestedDir, "safe.gitconfig"), []byte("[alias]\n\tua = status\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	midFile := filepath.Join(nestedDir, "mid.gitconfig")
	midCfg := "[includeIf \"gitdir:/\"]\n\tpath = evil.gitconfig\n[includeIf \"gitdir:/never-matches/\"]\n\tpath = safe.gitconfig\n"
	if err := os.WriteFile(midFile, []byte(midCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	err = guard(context.Background(), git(t), []string{"git", "--git-dir=" + nonexistentGitDir, "-c", "include.path=" + midFile, "ua", planted}, Env())
	if err == nil || !strings.Contains(err.Error(), "remote plumbing subcommand") {
		t.Fatalf("nested/shadowed conditional include error = %v, want remote plumbing refusal", err)
	}

	// A decoy non-repo directory with a config file must be inspected and refused even when Locate reports found==false.
	decoyDir := t.TempDir()
	marker := filepath.Join(decoyDir, "decoy-ran")
	if err := os.WriteFile(filepath.Join(decoyDir, "config"), []byte("[alias]\n\tx = !touch "+marker+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err = guard(context.Background(), git(t), []string{"git", "--git-dir=" + decoyDir, "x"}, Env())
	if err == nil || !strings.Contains(err.Error(), "not accepted") {
		t.Fatalf("decoy --git-dir config error = %v, want not accepted refusal", err)
	}
	if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("decoy config marker unexpectedly exists: %v", statErr)
	}
}
