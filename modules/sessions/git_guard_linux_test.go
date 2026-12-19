// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/confine"
	"github.com/olivaresai/olivares/modules/sessions/gitguard"
)

func launchEnv(spec *LaunchSpec, name string) string {
	for _, e := range spec.Env {
		if e.Name == name {
			return e.Value
		}
	}
	return ""
}

// guardedTerminal wires the guard into a terminal's launch in a shared folder, as
// startTerminalIn does, and returns the spec.
func guardedTerminal(t *testing.T) (*terminalAPI, *LaunchSpec, *gitGuardFiles) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	a := newTerminalAPI(t, WithManagedToolRoot(t.TempDir()))
	spec := &LaunchSpec{Confinement: &confine.Policy{}, Env: []EnvVar{{Name: "PATH", Value: os.Getenv("PATH")}}}
	ws := &resolvedWorkspace{rootReal: a.root}
	if err := a.h.m.withGitGuard(t.Context(), spec, ws, a.tenant, ""); err != nil {
		t.Fatal(err)
	}
	files, err := a.h.m.gitGuardInstall()
	if err != nil || files == nil {
		t.Fatalf("install: %v %v", files, err)
	}
	return a, spec, files
}

// A terminal's launch puts the guard first on PATH, binds the real git onto the guard's
// placeholder before it binds the guard over every real git, lets the terminal read the
// guard and never write it, and runs no hook in a shared folder.
func TestTerminalLaunchIsGivenTheGitGuard(t *testing.T) {
	a, spec, files := guardedTerminal(t)
	if got := filepath.SplitList(launchEnv(spec, "PATH"))[0]; got != filepath.Dir(files.guard) {
		t.Fatalf("PATH starts with %q, want the guard's %q", got, filepath.Dir(files.guard))
	}
	for name, want := range map[string]string{
		gitguard.EnvReal:     files.placeholder,
		gitguard.EnvExecPath: files.execPath,
		gitguard.EnvFolder:   a.root,
		gitguard.EnvHooks:    "none",
	} {
		if got := launchEnv(spec, name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if !slices.Contains(strings.Split(launchEnv(spec, gitguard.EnvFolders), "\n"), a.root) {
		t.Errorf("%s = %q, want the folder in it", gitguard.EnvFolders, launchEnv(spec, gitguard.EnvFolders))
	}
	over := spec.ConfinementMounts.Over
	if len(over) < 2 || over[0].Target != files.placeholder || filepath.Base(over[0].Source) != "git" {
		t.Fatalf("binds = %+v, want the real git onto the placeholder first", over)
	}
	for _, g := range files.gits {
		if !slices.Contains(over, confine.BindOver{Source: files.guard, Target: g}) {
			t.Errorf("no bind of the guard over %s: %+v", g, over)
		}
	}
	if !slices.Contains(spec.Confinement.ReadOnly, files.dir) {
		t.Errorf("the guard's directory is not readable: %v", spec.Confinement.ReadOnly)
	}
	for _, rw := range spec.Confinement.ReadWrite {
		if rw == files.dir || strings.HasPrefix(files.dir, rw+"/") {
			t.Errorf("the terminal may write the guard's directory through %s", rw)
		}
	}
	// Nothing but the engine may change the guard: no file or directory in it is writable
	// by its group or others, and none is a link (the terminal's domain reads no link).
	_ = filepath.WalkDir(filepath.Dir(files.dir), func(p string, d os.DirEntry, err error) error {
		if err != nil {
			t.Error(err)
			return nil
		}
		info, err := os.Lstat(p)
		if err != nil {
			t.Error(err)
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0o022 != 0 {
			t.Errorf("%s: mode %v", p, info.Mode())
		}
		return nil
	})
}

// The installed guard, run by the name git as a terminal runs it, refuses a planted
// repository whole and runs nothing it planted, and runs git in an ordinary one.
func TestInstalledGitGuardRefusesAPlantedRepository(t *testing.T) {
	a, spec, files := guardedTerminal(t)
	realGit, _ := exec.LookPath("git")
	run := func(dir string, args ...string) (string, error) {
		cmd := exec.Command(files.guard, args...)
		cmd.Dir = dir
		cmd.Env = []string{"HOME=" + t.TempDir(), "LC_ALL=C"}
		for _, e := range spec.Env {
			cmd.Env = append(cmd.Env, e.Name+"="+e.Value)
		}
		// No mount namespace here: point the guard at the real git the bind would give it.
		cmd.Env = append(cmd.Env, gitguard.EnvReal+"="+realGit)
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		err := cmd.Run()
		return out.String(), err
	}

	planted := filepath.Join(a.root, "planted")
	plantedRepo(t, planted)
	if err := os.WriteFile(filepath.Join(planted, "f"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := run(planted, "add", "f")
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 128 {
		t.Fatalf("guarded git add = %v %s, want exit 128", err, out)
	}
	for _, want := range []string{"is not accepted on this server", "filter.x.clean", "olivares git trust"} {
		if !strings.Contains(out, want) {
			t.Errorf("refusal %q lacks %q", out, want)
		}
	}
	if _, err := os.Stat(filepath.Join(planted, "planted")); !os.IsNotExist(err) {
		t.Fatalf("the planted filter ran: %v", err)
	}

	plain := filepath.Join(a.root, "plain")
	if out, err := exec.Command("git", "init", "-q", plain).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if out, err := run(plain, "status", "--porcelain"); err != nil {
		t.Fatalf("guarded git status in an ordinary repository = %v %s", err, out)
	}
}

// Pre-existing GIT_CONFIG_COUNT entries (such as sharedFolderGitEnv) must be merged with
// the guard's overrides into a single GIT_CONFIG_COUNT so the real git sees both.
func TestGitGuardAppliesOverridesWithPreExistingGitConfigCount(t *testing.T) {
	a, spec, files := guardedTerminal(t)
	realGit, _ := exec.LookPath("git")
	plain := filepath.Join(a.root, "plain")
	if out, err := exec.Command("git", "init", "-q", plain).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	runWithShared := func(args ...string) (string, error) {
		cmd := exec.Command(files.guard, args...)
		cmd.Dir = plain
		cmd.Env = []string{"HOME=" + t.TempDir(), "LC_ALL=C"}
		for _, e := range sharedFolderGitEnv {
			cmd.Env = append(cmd.Env, e.Name+"="+e.Value)
		}
		for _, e := range spec.Env {
			cmd.Env = append(cmd.Env, e.Name+"="+e.Value)
		}
		cmd.Env = append(cmd.Env, gitguard.EnvReal+"="+realGit)
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		err := cmd.Run()
		return strings.TrimSpace(out.String()), err
	}
	got, err := runWithShared("config", "--get", "protocol.ext.allow")
	if err != nil || got != "never" {
		t.Fatalf("protocol.ext.allow with sharedFolderGitEnv = %q (%v), want \"never\"", got, err)
	}
	got, err = runWithShared("config", "--get", "core.sshcommand")
	if err != nil || got != "ssh" {
		t.Fatalf("core.sshcommand with sharedFolderGitEnv = %q (%v), want \"ssh\"", got, err)
	}
	got, err = runWithShared("config", "--get", "safe.barerepository")
	if err != nil || got != "explicit" {
		t.Fatalf("safe.bareRepository was lost = %q (%v), want \"explicit\"", got, err)
	}
}

// A dashed builtin such as git-diff must inspect the working directory's repository, not
// treat a trailing non-repository argument as the repository path.
func TestGitGuardDashedBuiltinRefusesPlantedCwdRepository(t *testing.T) {
	a, spec, files := guardedTerminal(t)
	realGit, _ := exec.LookPath("git")
	planted := filepath.Join(a.root, "planted-diff")
	if out, err := exec.Command("git", "init", "-q", planted).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if out, err := exec.Command("git", "-C", planted, "config", "diff.external", "touch planted-diff-marker").CombinedOutput(); err != nil {
		t.Fatalf("git config: %v %s", err, out)
	}
	notARepo := t.TempDir()
	cmd := exec.Command(files.guard, "a.txt", notARepo)
	cmd.Args[0] = "git-diff"
	cmd.Dir = planted
	cmd.Env = []string{"HOME=" + t.TempDir(), "LC_ALL=C"}
	for _, e := range spec.Env {
		cmd.Env = append(cmd.Env, e.Name+"="+e.Value)
	}
	cmd.Env = append(cmd.Env, gitguard.EnvReal+"="+realGit)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 128 || !strings.Contains(string(out), "is not accepted on this server") {
		t.Fatalf("git-diff in planted repo = %v %s, want exit 128 refusal", err, out)
	}
}

// Installing the Git guard covers hard-linked dashed Git binaries in PATH and exec-path,
// and installs dashed server helpers alongside bin/git for the PATH fallback.
func TestInstallGitGuardCoversHardlinkedDashedBinaries(t *testing.T) {
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	fakeBin := t.TempDir()
	gitCopy := filepath.Join(fakeBin, "git")
	data, err := os.ReadFile(realGit)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gitCopy, data, 0o755); err != nil {
		t.Fatal(err)
	}
	hardLinked := []string{"git-upload-pack", "git-receive-pack", "git-upload-archive", "git-diff"}
	for _, name := range hardLinked {
		if err := os.Link(gitCopy, filepath.Join(fakeBin, name)); err != nil {
			t.Fatal(err)
		}
	}
	// A non-hard-linked helper binary (like git-remote-https) must not be replaced with git.
	standalone := filepath.Join(fakeBin, "git-remote-https")
	if err := os.WriteFile(standalone, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	files, err := installGitGuard(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range hardLinked {
		want, _ := filepath.EvalSymlinks(filepath.Join(fakeBin, name))
		if !slices.Contains(files.gits, want) {
			t.Errorf("hard-linked %s not included in bind targets: %v", want, files.gits)
		}
	}
	resolvedStandalone, _ := filepath.EvalSymlinks(standalone)
	if slices.Contains(files.gits, resolvedStandalone) {
		t.Errorf("standalone helper %s must not be bound over with git: %v", resolvedStandalone, files.gits)
	}
	guardBin := filepath.Dir(files.guard)
	for _, name := range []string{"git-upload-pack", "git-receive-pack", "git-upload-archive"} {
		if info, err := os.Lstat(filepath.Join(guardBin, name)); err != nil || !info.Mode().IsRegular() {
			t.Errorf("missing guard wrapper %s: %v", name, err)
		}
	}
}

// The engine's own gitRun on a clean superproject must never execute a filter planted in a
// nested repository or submodule.
func TestEngineGitDoesNotRunNestedRepositoryFilter(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	super := t.TempDir()
	nested := filepath.Join(super, "nested")
	marker := filepath.Join(super, "nested-filter-ran")
	runRaw := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = []string{
			"PATH=" + os.Getenv("PATH"), "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	runRaw(super, "init", "-q")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	runRaw(nested, "init", "-q")
	if err := os.WriteFile(filepath.Join(nested, "f"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, ".gitattributes"), []byte("* filter=x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runRaw(nested, "add", "f", ".gitattributes")
	runRaw(nested, "commit", "-q", "-m", "nested")
	sha := runRaw(nested, "rev-parse", "HEAD")
	runRaw(nested, "config", "filter.x.clean", "touch '"+marker+"'; cat")
	runRaw(super, "update-index", "--add", "--cacheinfo", "160000,"+sha+",nested")
	runRaw(super, "commit", "-q", "-m", "add gitlink")
	// Same-size edit so git status checks the nested repo via clean filter if it recurses.
	if err := os.WriteFile(filepath.Join(nested, "f"), []byte("HELLO\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := gitRun(t.Context(), super, "status", "--porcelain"); err != nil {
		t.Fatalf("gitRun status: %v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("engine gitRun executed nested repository filter (marker %s exists)", marker)
	}
}

// Remote helpers (both dashed and space-separated) must follow Git's enter_repo candidate
// order without upward parent walk, ignore pre-set GIT_DIR/--git-dir shadowing, and fail
// closed when the target repository is planted or missing.
func TestGitGuardRemoteHelpersRefusePlantedRepositories(t *testing.T) {
	a, spec, files := guardedTerminal(t)
	realGit, _ := exec.LookPath("git")
	gitEnv := []string{
		"PATH=" + os.Getenv("PATH"), "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
	}
	runGit := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command(realGit, args...)
		cmd.Dir = dir
		cmd.Env = gitEnv
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
		}
	}

	// Build a planted bare repository target.git with one commit and tar.tgz.command.
	src := filepath.Join(a.root, "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(src, "init", "-q")
	if err := os.WriteFile(filepath.Join(src, "readme.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(src, "add", "readme.txt")
	runGit(src, "commit", "-q", "-m", "init")

	work := filepath.Join(a.root, "remotes")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	plantedBare := filepath.Join(work, "target.git")
	runGit(work, "clone", "--bare", "-q", src, plantedBare)
	marker := filepath.Join(a.root, "remote-planted-ran")
	runGit(plantedBare, "config", "tar.tgz.command", "touch '"+marker+"'; cat")

	// Empty directory "target" alongside planted "target.git" (enter_repo suffix mismatch).
	emptyTarget := filepath.Join(work, "target")
	if err := os.MkdirAll(emptyTarget, 0o755); err != nil {
		t.Fatal(err)
	}

	guardEnv := func(extra ...string) []string {
		env := []string{"HOME=" + t.TempDir(), "LC_ALL=C"}
		for _, e := range spec.Env {
			env = append(env, e.Name+"="+e.Value)
		}
		env = append(env, gitguard.EnvReal+"="+realGit)
		return append(env, extra...)
	}

	// Probe B1: git archive --remote=target --exec=<guard>/git-upload-archive must inspect
	// target.git and refuse, never executing tar.tgz.command.
	guardUploadArchive := filepath.Join(filepath.Dir(files.guard), "git-upload-archive")
	t.Run("ProbeB1_EnterRepoSuffixMismatch", func(t *testing.T) {
		cmdB1 := exec.Command(realGit, "archive", "--remote=target", "--exec="+guardUploadArchive, "--format=tgz", "HEAD")
		cmdB1.Dir = work
		cmdB1.Env = guardEnv()
		if out, err := cmdB1.CombinedOutput(); err == nil {
			t.Fatalf("Probe B1 (enter_repo target/ + target.git/) succeeded unexpectedly:\n%s", out)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("Probe B1 executed planted tar.tgz.command (marker %s exists)", marker)
		}
	})

	// Probe B1b: empty target/ inside a clean parent Git repo alongside planted target.git/
	// must NOT walk up to approve the clean parent repo while real-git enters target.git/.
	t.Run("ProbeB1b_TargetInsideCleanParentRepo", func(t *testing.T) {
		parentRepo := filepath.Join(a.root, "clean-parent")
		if err := os.MkdirAll(parentRepo, 0o755); err != nil {
			t.Fatal(err)
		}
		runGit(parentRepo, "init", "-q")
		if err := os.MkdirAll(filepath.Join(parentRepo, "target"), 0o755); err != nil {
			t.Fatal(err)
		}
		childPlanted := filepath.Join(parentRepo, "target.git")
		runGit(parentRepo, "clone", "--bare", "-q", src, childPlanted)
		runGit(childPlanted, "config", "tar.tgz.command", "touch '"+marker+"'; cat")
		cmd := exec.Command(realGit, "archive", "--remote=target", "--exec="+guardUploadArchive, "--format=tgz", "HEAD")
		cmd.Dir = parentRepo
		cmd.Env = guardEnv()
		if out, err := cmd.CombinedOutput(); err == nil {
			t.Fatalf("Probe B1b (target/ in clean parent + target.git/) succeeded unexpectedly:\n%s", out)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("Probe B1b executed planted tar.tgz.command (marker %s exists)", marker)
		}
	})

	// Probe B2a: space-separated "git upload-archive <planted.git>" via --exec.
	t.Run("ProbeB2a_SpaceSeparatedUploadArchive", func(t *testing.T) {
		cmdB2 := exec.Command(realGit, "archive", "--remote="+plantedBare, "--exec="+files.guard+" upload-archive", "--format=tgz", "HEAD")
		cmdB2.Dir = work
		cmdB2.Env = guardEnv()
		if out, err := cmdB2.CombinedOutput(); err == nil {
			t.Fatalf("Probe B2a (space-separated git upload-archive) succeeded unexpectedly:\n%s", out)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("Probe B2a executed planted tar.tgz.command (marker %s exists)", marker)
		}
	})

	// Probe B2b: space-separated git upload-pack / receive-pack / global flags before subcommand.
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"ProbeB2b_GitUploadPack", []string{"upload-pack", "--advertise-refs", plantedBare}},
		{"ProbeB2b_GitReceivePack", []string{"receive-pack", "--advertise-refs", plantedBare}},
		{"ProbeB2b_GitGlobalOptsUploadArchive", []string{"--no-pager", "-C", work, "-c", "color.ui=false", "upload-archive", "target"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(files.guard, tc.args...)
			cmd.Dir = a.root
			cmd.Env = guardEnv()
			cmd.Stdin = strings.NewReader("0000")
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 128 || !strings.Contains(string(out), "is not accepted on this server") {
				t.Fatalf("%s = %v %s, want exit 128 refusal", tc.name, err, out)
			}
		})
	}

	// Probe B4: pre-set GIT_DIR=<clean>/.git must not shadow <planted.git> on direct
	// git-upload-archive, nor may --git-dir=<clean>/.git shadow space-separated git upload-archive.
	clean := filepath.Join(a.root, "clean")
	runGit(a.root, "init", "-q", clean)

	t.Run("ProbeB4a_GitDirShadowsUploadArchive", func(t *testing.T) {
		cmdB4a := exec.Command(guardUploadArchive, plantedBare)
		cmdB4a.Dir = clean
		cmdB4a.Env = guardEnv("GIT_DIR=" + filepath.Join(clean, ".git"))
		cmdB4a.Stdin = strings.NewReader("0000")
		outB4a, errB4a := cmdB4a.CombinedOutput()
		var exitB4a *exec.ExitError
		if !errors.As(errB4a, &exitB4a) || exitB4a.ExitCode() != 128 || !strings.Contains(string(outB4a), "is not accepted on this server") {
			t.Fatalf("Probe B4a (GIT_DIR shadowing git-upload-archive) = %v %s, want exit 128 refusal", errB4a, outB4a)
		}
	})

	t.Run("ProbeB4b_GitDirFlagShadowsSpaceUploadArchive", func(t *testing.T) {
		cmdB4b := exec.Command(files.guard, "--git-dir="+filepath.Join(clean, ".git"), "upload-archive", plantedBare)
		cmdB4b.Dir = clean
		cmdB4b.Env = guardEnv()
		cmdB4b.Stdin = strings.NewReader("0000")
		outB4b, errB4b := cmdB4b.CombinedOutput()
		var exitB4b *exec.ExitError
		if !errors.As(errB4b, &exitB4b) || exitB4b.ExitCode() != 128 || !strings.Contains(string(outB4b), "is not accepted on this server") {
			t.Fatalf("Probe B4b (--git-dir shadowing git upload-archive) = %v %s, want exit 128 refusal", errB4b, outB4b)
		}
	})

	// Missing remote-helper target must fail closed with exit 128.
	t.Run("MissingRemoteTargetFailsClosed", func(t *testing.T) {
		cmdMissing := exec.Command(guardUploadArchive, filepath.Join(work, "no-such-repo"))
		cmdMissing.Dir = clean
		cmdMissing.Env = guardEnv()
		cmdMissing.Stdin = strings.NewReader("0000")
		outMissing, errMissing := cmdMissing.CombinedOutput()
		var exitMissing *exec.ExitError
		if !errors.As(errMissing, &exitMissing) || exitMissing.ExitCode() != 128 {
			t.Fatalf("missing remote target = %v %s, want exit 128", errMissing, outMissing)
		}
	})
}

// Remote helpers must resolve symlink/.. via kernel traversal (both in target paths and
// across sequential -C flags), expand ~/ and ~user/ when not --strict, and honor trailing
// or abbreviated --strict / --no-strict flags after the positional operand.
func TestGitGuardRemoteHelpersHandleSymlinkTildeAndTrailingFlags(t *testing.T) {
	a, spec, files := guardedTerminal(t)
	realGit, _ := exec.LookPath("git")
	gitEnv := []string{
		"PATH=" + os.Getenv("PATH"), "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
	}
	runGit := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command(realGit, args...)
		cmd.Dir = dir
		cmd.Env = gitEnv
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
		}
	}
	initCommitted := func(dir string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		runGit(dir, "init", "-q")
		if err := os.WriteFile(filepath.Join(dir, "readme.txt"), []byte("hello\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGit(dir, "add", "readme.txt")
		runGit(dir, "commit", "-q", "-m", "init")
	}
	guardEnv := func(home string, extra ...string) []string {
		if home == "" {
			home = t.TempDir()
		}
		env := []string{"HOME=" + home, "LC_ALL=C"}
		for _, e := range spec.Env {
			env = append(env, e.Name+"="+e.Value)
		}
		env = append(env, gitguard.EnvReal+"="+realGit)
		return append(env, extra...)
	}

	guardBin := filepath.Dir(files.guard)
	guardUploadArchive := filepath.Join(guardBin, "git-upload-archive")
	guardUploadPack := filepath.Join(guardBin, "git-upload-pack")

	work := filepath.Join(a.root, "remote-symlink-tests")
	sub := filepath.Join(work, "sub")
	planted := filepath.Join(work, "planted")
	plantedInner := filepath.Join(planted, "inner")
	initCommitted(sub)
	initCommitted(planted)
	if err := os.MkdirAll(plantedInner, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(a.root, "remote-symlink-planted-marker")
	runGit(planted, "config", "tar.tgz.command", "touch '"+marker+"'; cat")
	if err := os.Symlink(filepath.Join("..", "planted", "inner"), filepath.Join(sub, "link")); err != nil {
		t.Fatal(err)
	}

	// sub/link/.. resolves via kernel to planted/, not lexically to sub/.
	t.Run("SymlinkDotDotTarget", func(t *testing.T) {
		_ = os.Remove(marker)
		cmd := exec.Command(realGit, "archive", "--remote=sub/link/..", "--exec="+guardUploadArchive, "--format=tgz", "HEAD")
		cmd.Dir = work
		cmd.Env = guardEnv("")
		if out, err := cmd.CombinedOutput(); err == nil {
			t.Fatalf("sub/link/.. archive succeeded unexpectedly:\n%s", out)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("sub/link/.. executed planted tar.tgz.command (marker %s exists)", marker)
		}
	})

	// -C sub/link -C .. resolves sequentially via chdir to planted/, not lexically to sub/.
	t.Run("SymlinkDotDotCDirs", func(t *testing.T) {
		_ = os.Remove(marker)
		cmd := exec.Command(realGit, "archive", "--remote=.", "--exec="+files.guard+" -C sub/link -C .. upload-archive", "--format=tgz", "HEAD")
		cmd.Dir = work
		cmd.Env = guardEnv("")
		if out, err := cmd.CombinedOutput(); err == nil {
			t.Fatalf("-C sub/link -C .. archive succeeded unexpectedly:\n%s", out)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("-C sub/link -C .. executed planted tar.tgz.command (marker %s exists)", marker)
		}
	})

	// ~/planted-home expands via HOME when !strict, not literal <cwd>/~/planted-home.
	t.Run("TildeHomeExpansion", func(t *testing.T) {
		_ = os.Remove(marker)
		homeDir := t.TempDir()
		plantedHome := filepath.Join(homeDir, "planted-home")
		runGit(work, "clone", "--bare", "-q", sub, plantedHome)
		runGit(plantedHome, "config", "tar.tgz.command", "touch '"+marker+"'; cat")
		decoy := filepath.Join(work, "~", "planted-home")
		initCommitted(decoy)

		cmd := exec.Command(realGit, "archive", "--remote=~/planted-home", "--exec="+guardUploadArchive, "--format=tgz", "HEAD")
		cmd.Dir = work
		cmd.Env = guardEnv(homeDir)
		if out, err := cmd.CombinedOutput(); err == nil {
			t.Fatalf("~/planted-home archive succeeded unexpectedly:\n%s", out)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("~/planted-home executed planted tar.tgz.command (marker %s exists)", marker)
		}
	})

	// Trailing --strict (and abbreviated --str) after positional operand must be honored.
	strictTarget := filepath.Join(work, "strict-target")
	runGit(work, "clone", "--bare", "-q", sub, strictTarget)
	runGit(strictTarget, "config", "uploadpack.packObjectsHook", "/bin/evil-hook")
	cleanNestedGit := filepath.Join(strictTarget, ".git")
	runGit(work, "init", "-q", "--bare", cleanNestedGit)

	for _, tc := range []struct {
		name string
		args []string
	}{
		{"TrailingStrictFlag", []string{"--advertise-refs", strictTarget, "--strict"}},
		{"TrailingAbbreviatedStrictFlag", []string{"--advertise-refs", strictTarget, "--str"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(guardUploadPack, tc.args...)
			cmd.Dir = work
			cmd.Env = guardEnv("")
			cmd.Stdin = strings.NewReader("0000")
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 128 || !strings.Contains(string(out), "is not accepted on this server") {
				t.Fatalf("%s = %v %s, want exit 128 refusal", tc.name, err, out)
			}
		})
	}

	// Trailing --no-strict overrides leading --strict so planted nested .git is inspected.
	t.Run("TrailingNoStrictOverridesLeadingStrict", func(t *testing.T) {
		outerClean := filepath.Join(work, "outer-clean")
		runGit(work, "clone", "--bare", "-q", sub, outerClean)
		nestedPlanted := filepath.Join(outerClean, ".git")
		runGit(work, "init", "-q", "--bare", nestedPlanted)
		runGit(nestedPlanted, "config", "uploadpack.packObjectsHook", "/bin/evil-hook")

		cmd := exec.Command(guardUploadPack, "--strict", "--advertise-refs", outerClean, "--no-strict")
		cmd.Dir = work
		cmd.Env = guardEnv("")
		cmd.Stdin = strings.NewReader("0000")
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 128 || !strings.Contains(string(out), "is not accepted on this server") {
			t.Fatalf("--strict ... --no-strict = %v %s, want exit 128 refusal", err, out)
		}
	})

	// Clean repositories reached via symlink/.., -C symlink -C .., ~/..., and trailing --strict still work.
	t.Run("CleanSymlinkTildeAndStrictStillWork", func(t *testing.T) {
		cleanRepo := filepath.Join(work, "clean-real")
		cleanInner := filepath.Join(cleanRepo, "inner")
		initCommitted(cleanRepo)
		if err := os.MkdirAll(cleanInner, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join("..", "clean-real", "inner"), filepath.Join(sub, "clean-link")); err != nil {
			t.Fatal(err)
		}
		cmd1 := exec.Command(realGit, "archive", "--remote=sub/clean-link/..", "--exec="+guardUploadArchive, "--format=tar", "HEAD")
		cmd1.Dir = work
		cmd1.Env = guardEnv("")
		if out, err := cmd1.CombinedOutput(); err != nil {
			t.Fatalf("clean sub/clean-link/.. archive failed: %v\n%s", err, out)
		}
		cmd2 := exec.Command(realGit, "archive", "--remote=.", "--exec="+files.guard+" -C sub/clean-link -C .. upload-archive", "--format=tar", "HEAD")
		cmd2.Dir = work
		cmd2.Env = guardEnv("")
		if out, err := cmd2.CombinedOutput(); err != nil {
			t.Fatalf("clean -C sub/clean-link -C .. archive failed: %v\n%s", err, out)
		}
		homeDir := t.TempDir()
		cleanHome := filepath.Join(homeDir, "clean-home")
		runGit(work, "clone", "--bare", "-q", sub, cleanHome)
		cmd3 := exec.Command(realGit, "archive", "--remote=~/clean-home", "--exec="+guardUploadArchive, "--format=tar", "HEAD")
		cmd3.Dir = work
		cmd3.Env = guardEnv(homeDir)
		if out, err := cmd3.CombinedOutput(); err != nil {
			t.Fatalf("clean ~/clean-home archive failed: %v\n%s", err, out)
		}
		cmd4 := exec.Command(guardUploadPack, "--advertise-refs", cleanHome, "--strict")
		cmd4.Dir = work
		cmd4.Env = guardEnv(homeDir)
		cmd4.Stdin = strings.NewReader("0000")
		if out, err := cmd4.CombinedOutput(); err != nil {
			t.Fatalf("clean trailing --strict upload-pack failed: %v\n%s", err, out)
		}
	})
}

// A guard restored from a bundle written before backups left it out is not used by an engine
// whose binary it is not: one under another engine's digest is removed, one under this
// engine's digest that is not byte for byte this binary is written again, and so is one whose
// placeholder is not empty. The guard in use is always this engine's binary.
func TestGitGuardRestoredFromAnOlderBackupIsNotUsed(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	digest, err := gitGuardDigest(self)
	if err != nil {
		t.Fatal(err)
	}
	selfBytes, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	plant := func(t *testing.T, root, name string, guard []byte, placeholder []byte) string {
		t.Helper()
		dir := filepath.Join(root, gitGuardDir, name)
		if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		for _, n := range append([]string{"git"}, dashedGitHelpers...) {
			if err := os.WriteFile(filepath.Join(dir, "bin", n), guard, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, "real-git"), placeholder, 0o755); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	older := []byte("#!/bin/sh\nexec /usr/bin/git \"$@\"\n")
	for _, c := range []struct {
		name        string
		dir         string
		guard, real []byte
	}{
		{"another engine's guard", "0123456789abcdef01234567", older, nil},
		{"this digest, other bytes", digest[:24], older, nil},
		{"this binary, a placeholder that is not empty", digest[:24], selfBytes, []byte("#!/bin/sh\n")},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			planted := plant(t, root, c.dir, c.guard, c.real)
			files, err := installGitGuard(root)
			if err != nil {
				t.Fatal(err)
			}
			if files.dir != filepath.Join(root, gitGuardDir, digest[:24]) {
				t.Fatalf("the guard is %s, want this engine's digest", files.dir)
			}
			for _, n := range append([]string{"git"}, dashedGitHelpers...) {
				if got, err := os.ReadFile(filepath.Join(files.dir, "bin", n)); err != nil || !bytes.Equal(got, selfBytes) {
					t.Fatalf("bin/%s is not this engine's binary (%v)", n, err)
				}
			}
			if !gitGuardPlaceholderEmpty(files.placeholder) {
				t.Fatal("the placeholder is not empty")
			}
			if planted != files.dir {
				if _, err := os.Lstat(planted); !os.IsNotExist(err) {
					t.Fatalf("another engine's guard %s is still there (%v)", planted, err)
				}
			}
		})
	}
}

// A data directory restored without the guard, or whose guard was removed while the engine
// runs, gets the guard installed again before the next terminal's launch is given it: the
// launch's guard is on disk, first on PATH, and bound over every real git.
func TestTerminalGetsTheGitGuardAgainAfterItWasRemoved(t *testing.T) {
	a, _, files := guardedTerminal(t)
	if err := os.RemoveAll(filepath.Join(a.h.m.managedToolRoot, gitGuardDir)); err != nil {
		t.Fatal(err)
	}
	spec := &LaunchSpec{Confinement: &confine.Policy{}, Env: []EnvVar{{Name: "PATH", Value: os.Getenv("PATH")}}}
	if err := a.h.m.withGitGuard(t.Context(), spec, &resolvedWorkspace{rootReal: a.root}, a.tenant, ""); err != nil {
		t.Fatalf("a terminal after the guard was removed: %v", err)
	}
	if !gitGuardComplete(files.guard, mustGuardDigest(t)) {
		t.Fatalf("the guard %s was not installed again before the terminal's launch", files.guard)
	}
	if got := filepath.SplitList(launchEnv(spec, "PATH"))[0]; got != filepath.Dir(files.guard) {
		t.Fatalf("PATH starts with %q, want the guard's %q", got, filepath.Dir(files.guard))
	}
	bound := 0
	for _, o := range spec.ConfinementMounts.Over {
		if o.Source == files.guard {
			bound++
			if _, err := os.Lstat(o.Source); err != nil {
				t.Fatalf("the launch binds a guard that is not there: %v", err)
			}
		}
	}
	if bound != len(files.gits) || bound == 0 {
		t.Fatalf("the guard is bound over %d gits, want %d", bound, len(files.gits))
	}
}

func mustGuardDigest(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	d, err := gitGuardDigest(self)
	if err != nil {
		t.Fatal(err)
	}
	return d
}
