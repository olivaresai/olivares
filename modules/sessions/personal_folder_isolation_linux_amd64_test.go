// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux && amd64

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

const personalSeccompChildEnv = "OLIVARES_TEST_PERSONAL_SECCOMP_PATH"

// TestMountHelperIsolateAndCopiesPassShippedContainerSeccomp installs the exact BPF filter
// compiled from deploy/seccomp/olivares-sessions.json on a child process and verifies that:
//  1. the mount probe succeeds under the shipped container seccomp profile,
//  2. isolateDir (both with Keep set and empty) and coverWithCopies succeed under the profile
//     using per-mount bind remounts rather than denied plain filesystem remounts, and
//  3. a confined folder-terminal launch in a personal folder starts and isolates sibling folders.
func TestMountHelperIsolateAndCopiesPassShippedContainerSeccomp(t *testing.T) {
	if seccompPath := os.Getenv(personalSeccompChildEnv); seccompPath != "" {
		runPersonalIsolationUnderShippedSeccomp(t, seccompPath)
		return
	}
	requireIsolationHost(t)
	confine.RequireLandlock(t, 0)

	seccompPath, err := filepath.Abs("../../deploy/seccomp/olivares-sessions.json")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), testHangBound)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMountHelperIsolateAndCopiesPassShippedContainerSeccomp$", "-test.v", "-test.count=1")
	env := make([]string, 0, len(os.Environ())+1)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "XDG_RUNTIME_DIR=") {
			continue
		}
		env = append(env, kv)
	}
	cmd.Env = append(env, personalSeccompChildEnv+"="+seccompPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("mount helper failed under shipped deploy/seccomp/olivares-sessions.json: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "--- PASS: TestMountHelperIsolateAndCopiesPassShippedContainerSeccomp") {
		t.Fatalf("seccomp child test did not pass:\n%s", out)
	}
}

func runPersonalIsolationUnderShippedSeccomp(t *testing.T, seccompPath string) {
	t.Helper()
	if err := applyContainerSeccompProfile(seccompPath); err != nil {
		t.Fatalf("apply shipped seccomp profile %s: %v", seccompPath, err)
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "personal-files")
	alice := filepath.Join(root, "tenant-a", "alice")
	bob := filepath.Join(root, "tenant-a", "bob")
	shared := filepath.Join(base, "shared")
	copied := filepath.Join(base, "ssh-copies")
	for _, dir := range []string{alice, bob, shared, copied} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(alice, "secret.txt"), []byte("alice"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bob, "mine.txt"), []byte("bob"), 0o600); err != nil {
		t.Fatal(err)
	}

	runUnderHelper := func(dir string, m confine.Mounts, script string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		pol := confine.Policy{ReadWrite: []string{dir}, ReadOnly: []string{"/usr", "/bin", "/lib", "/lib64", "/etc", copied}}
		cmd, state, err := confine.Command(ctx, pol, "/bin/sh", "-c", script)
		if err != nil || state.Mode != confine.ModeLandlock {
			t.Fatalf("confine.Command: mode=%v err=%v", state.Mode, err)
		}
		cmd.Dir = dir
		cmd.Env = []string{"PATH=/usr/bin:/bin"}
		if err := confine.WrapMounts(cmd, m); err != nil {
			t.Fatalf("WrapMounts under shipped seccomp failed: %v", err)
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("confined helper failed under shipped seccomp: %v\n%s", err, out)
		}
		return string(out)
	}

	// 1. Isolate with Keep (personal folder): root remounts ro, kept folder stays rw, sibling disappears.
	outIso := runUnderHelper(bob, confine.Mounts{
		Isolate: []coreconfine.DirIsolate{{Root: root, Keep: bob}},
	}, `
set -eu
if cd "`+alice+`" 2>/dev/null; then echo "alice_cd=reached"; else echo "alice_cd=blocked"; fi
if [ -e "`+alice+`" ]; then echo "alice_exists=yes"; else echo "alice_exists=no"; fi
echo "mine=$(cat mine.txt)"
echo ok > wrote.txt && echo "bob_write=ok"
if mkdir "`+filepath.Join(root, "tenant-a", "forged")+`" 2>/dev/null; then echo "root_mkdir=ok"; else echo "root_mkdir=blocked"; fi
echo "root_ro=$(awk -v p="`+root+`" '$5 == p { split($6, a, ","); print a[1] }' /proc/self/mountinfo | tail -n1)"
echo "bob_rw=$(awk -v p="`+bob+`" '$5 == p { split($6, a, ","); print a[1] }' /proc/self/mountinfo | tail -n1)"
`)
	for _, want := range []string{"alice_cd=blocked", "alice_exists=no", "mine=bob", "bob_write=ok", "root_mkdir=blocked", "root_ro=ro", "bob_rw=rw"} {
		if !strings.Contains(outIso, want) {
			t.Fatalf("isolate under shipped seccomp missing %q:\n%s", want, outIso)
		}
	}

	// 2. Isolate with empty Keep (shared folder): entire personal root is hidden.
	outShared := runUnderHelper(shared, confine.Mounts{
		Isolate: []coreconfine.DirIsolate{{Root: root}},
	}, `
set -eu
if [ -e "`+alice+`" ] || [ -e "`+bob+`" ]; then echo "hidden=no"; else echo "hidden=yes"; fi
`)
	if !strings.Contains(outShared, "hidden=yes") {
		t.Fatalf("shared folder isolate under shipped seccomp:\n%s", outShared)
	}

	// 3. coverWithCopies: tmpfs populated and remounted read-only per mount under shipped seccomp.
	outCopies := runUnderHelper(shared, confine.Mounts{
		Copies: []coreconfine.DirCopy{{
			Path:  copied,
			Files: []coreconfine.FileCopy{{Name: "10-test.conf", Content: []byte("copied-under-seccomp\n")}},
		}},
	}, `
set -eu
echo "copy_val=$(cat "`+filepath.Join(copied, "10-test.conf")+`")"
if (echo extra > "`+filepath.Join(copied, "extra.conf")+`") 2>/dev/null; then echo "copy_write=writable"; else echo "copy_write=blocked"; fi
echo "copy_ro=$(awk -v p="`+copied+`" '$5 == p { split($6, a, ","); print a[1] }' /proc/self/mountinfo | tail -n1)"
`)
	for _, want := range []string{"copy_val=copied-under-seccomp", "copy_write=blocked", "copy_ro=ro"} {
		if !strings.Contains(outCopies, want) {
			t.Fatalf("coverWithCopies under shipped seccomp missing %q:\n%s", want, outCopies)
		}
	}

	// 4. End-to-end folderChildSpec launch in Bob's personal folder under the shipped seccomp profile.
	dataDir := filepath.Join(base, "data")
	secRoot := filepath.Join(base, "seccomp-personal-files")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	m, _, tenant, _ := newRuntimeHarness(t, WithConfinement([]string{dataDir}, true))
	if err := m.UsePersonalFilesRoot(secRoot); err != nil {
		t.Fatal(err)
	}
	aliceID, bobID := model.NewID(), model.NewID()
	if _, err := m.ensurePersonalFolder(context.Background(), tenant, auth.Principal{Kind: auth.KindUser, UserID: aliceID}); err != nil {
		t.Fatal(err)
	}
	bobRef, err := m.ensurePersonalFolder(context.Background(), tenant, auth.Principal{Kind: auth.KindUser, UserID: bobID})
	if err != nil {
		t.Fatal(err)
	}
	secAlice := filepath.Join(personalTenantDir(secRoot, tenant), aliceID.String())
	bobWS, err := m.resolveLaunchWorkspace(context.Background(), tenant, bobRef)
	if err != nil {
		t.Fatal(err)
	}
	defer bobWS.close()
	serverOfPeople(t, nil, 2)

	spec := m.folderChildSpec(bobWS, false)
	spec.Program = "/bin/sh"
	spec.Args = []string{"-c", `if cd "` + secAlice + `" 2>/dev/null; then echo "TERM_REACHED"; else echo "TERM_BLOCKED"; fi; echo ok > term.txt && echo "TERM_WROTE"`}
	spec.Env = []EnvVar{{Name: "PATH", Value: "/usr/bin:/bin"}}
	spec.WaitDelay = 5 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	proc, err := NewProcRunner().Launch(ctx, spec)
	if err != nil {
		t.Fatalf("folderChildSpec launch in personal folder under shipped seccomp failed: %v", err)
	}
	var termOut strings.Builder
	for f := range proc.Output() {
		termOut.Write(f.Data)
		termOut.WriteByte('\n')
	}
	code, waitErr := proc.Wait()
	if waitErr != nil || code != 0 || !strings.Contains(termOut.String(), "TERM_BLOCKED") || !strings.Contains(termOut.String(), "TERM_WROTE") {
		t.Fatalf("personal folder child under shipped seccomp: code=%d err=%v out=%q", code, waitErr, termOut.String())
	}
}

// TestWorktreeSessionOnPersonalRepositoryStartsRunsGitAndResumes proves that a session with
// worktree: true on a person's own personal repository starts, runs git status and commits
// inside its worktree while keeping Git hooks/config read-only and every other person's
// personal folder invisible, and resumes cleanly when the worktree session already existed
// before personal-folder isolation was added.
func TestWorktreeSessionOnPersonalRepositoryStartsRunsGitAndResumes(t *testing.T) {
	confine.RequireLandlock(t, 0)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is unavailable: " + err.Error())
	}

	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	personalRoot := filepath.Join(base, "personal-files")
	wtRoot := filepath.Join(base, "session-worktrees")
	dataDir := filepath.Join(base, "data")
	for _, dir := range []string{personalRoot, wtRoot, dataDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	m, _, tenant, _ := newRuntimeHarness(t, WithConfinement([]string{dataDir}, false))
	if err := m.UsePersonalFilesRoot(personalRoot); err != nil {
		t.Fatal(err)
	}
	if err := m.UseSessionWorktrees(wtRoot, ""); err != nil {
		t.Fatal(err)
	}
	serverOfPeople(t, nil, 2)

	ctx := context.Background()
	aliceID, bobID := model.NewID(), model.NewID()
	if _, err := m.ensurePersonalFolder(ctx, tenant, auth.Principal{Kind: auth.KindUser, UserID: aliceID}); err != nil {
		t.Fatal(err)
	}
	bobRef, err := m.ensurePersonalFolder(ctx, tenant, auth.Principal{Kind: auth.KindUser, UserID: bobID})
	if err != nil {
		t.Fatal(err)
	}
	tenantDir := personalTenantDir(personalRoot, tenant)
	aliceDir := filepath.Join(tenantDir, aliceID.String())
	bobDir := filepath.Join(tenantDir, bobID.String())
	if err := os.WriteFile(filepath.Join(aliceDir, "secret.txt"), []byte("alice-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	worktreeGitOut(t, bobDir, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(bobDir, "README.md"), []byte("bob repo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	worktreeGitOut(t, bobDir, "add", ".")
	worktreeGitOut(t, bobDir, "commit", "-qm", "initial")

	bobWS, err := m.resolveLaunchWorkspace(ctx, tenant, bobRef)
	if err != nil {
		t.Fatal(err)
	}
	defer bobWS.close()

	runRef := string(model.NewID())
	wtDir, branch, err := m.prepareRunWorktree(ctx, runRef, bobWS, IsolationNative, "", "")
	if err != nil {
		t.Fatalf("prepareRunWorktree on personal repository: %v", err)
	}

	runWorktreeLaunch := func(t *testing.T, dir string, script string) string {
		t.Helper()
		spec := m.childSpec(CreateRunParams{
			Isolation:      IsolationNative,
			WorkspaceRef:   bobRef,
			WorkspaceDir:   dir,
			WorktreeBranch: branch,
			ProviderHome:   &ProviderHomeSnapshot{Driver: providerDriverClaude},
		}, childDecision{ws: bobWS})
		spec.Program = "/bin/sh"
		spec.Args = []string{"-c", script}
		spec.Env = []EnvVar{{Name: "PATH", Value: os.Getenv("PATH")}}
		spec.NetworkPolicy = nil
		spec.WaitDelay = 5 * time.Second

		lctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		proc, err := NewProcRunner().Launch(lctx, spec)
		if err != nil {
			t.Fatalf("Launch worktree session on personal repo: %v", err)
		}
		var out strings.Builder
		for f := range proc.Output() {
			out.Write(f.Data)
			out.WriteByte('\n')
		}
		code, waitErr := proc.Wait()
		if waitErr != nil || code != 0 {
			t.Fatalf("worktree session exited code=%d err=%v:\n%s", code, waitErr, out.String())
		}
		state, _ := confinementOf(proc)
		if strings.Contains(state.Reason, "stay writable") || strings.Contains(state.Reason, "other personal folders remain reachable") {
			t.Skip("SKIPPED, not passed: host lacks mount namespaces: " + state.Reason)
		}
		return out.String()
	}

	bobGit := filepath.Join(bobDir, ".git")
	// 1. Newly created worktree session on Bob's personal repository.
	createOut := runWorktreeLaunch(t, wtDir, `
set -eu
echo "STATUS=$(git status --porcelain=v1 -b | head -n1)"
echo "worktree-note" > note.txt
git -c user.name=Bob -c user.email=bob@example.invalid -c commit.gpgsign=false add note.txt
git -c user.name=Bob -c user.email=bob@example.invalid -c commit.gpgsign=false commit -qm "worktree commit"
if (echo x > "`+bobGit+`/hooks/evil") 2>/dev/null; then echo "HOOK=writable"; else echo "HOOK=blocked"; fi
if (echo "# x" >> "`+bobGit+`/config") 2>/dev/null; then echo "CONFIG=writable"; else echo "CONFIG=blocked"; fi
if cd "`+aliceDir+`" 2>/dev/null; then echo "ALICE_CD=reached"; else echo "ALICE_CD=blocked"; fi
if [ -e "`+aliceDir+`" ]; then echo "ALICE_EXISTS=yes"; else echo "ALICE_EXISTS=no"; fi
`)
	for _, want := range []string{"STATUS=## " + branch, "HOOK=blocked", "CONFIG=blocked", "ALICE_CD=blocked", "ALICE_EXISTS=no"} {
		if !strings.Contains(createOut, want) {
			t.Fatalf("created worktree session missing %q:\n%s", want, createOut)
		}
	}

	// 2. Resume of a pre-existing worktree session (same stored row layout created on 1.0.0),
	// both with the worktree directory still on disk and after the directory is removed and recreated.
	storedRow := model.Record{
		colWorkspaceRef:      bobRef,
		colRunWorktreeBranch: branch,
		colRunWorkspacePath:  wtDir,
		colIsolation:         string(IsolationNative),
	}
	for _, mode := range []string{"existing-worktree", "recreated-worktree"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "recreated-worktree" {
				if err := os.RemoveAll(wtDir); err != nil {
					t.Fatal(err)
				}
			}
			resumedDir, err := m.ensureRunWorktree(ctx, storedRow, runRef, bobWS)
			if err != nil {
				t.Fatalf("ensureRunWorktree (%s): %v", mode, err)
			}
			resumeOut := runWorktreeLaunch(t, resumedDir, `
set -eu
echo "STATUS=$(git status --porcelain=v1 -b | head -n1)"
echo "LAST=$(git log -1 --pretty=%s)"
if (echo x > "`+bobGit+`/hooks/evil") 2>/dev/null; then echo "HOOK=writable"; else echo "HOOK=blocked"; fi
if (echo "# x" >> "`+bobGit+`/config") 2>/dev/null; then echo "CONFIG=writable"; else echo "CONFIG=blocked"; fi
if cd "`+aliceDir+`" 2>/dev/null; then echo "ALICE_CD=reached"; else echo "ALICE_CD=blocked"; fi
if [ -e "`+aliceDir+`" ]; then echo "ALICE_EXISTS=yes"; else echo "ALICE_EXISTS=no"; fi
`)
			for _, want := range []string{"STATUS=## " + branch, "LAST=worktree commit", "HOOK=blocked", "CONFIG=blocked", "ALICE_CD=blocked", "ALICE_EXISTS=no"} {
				if !strings.Contains(resumeOut, want) {
					t.Fatalf("resumed worktree session (%s) missing %q:\n%s", mode, want, resumeOut)
				}
			}
		})
	}

	// 3. Confined session Git command on the personal-repository worktree also succeeds.
	gitOut, err := (sessionGit{module: m, dir: wtDir, workspace: bobWS, tenant: tenant}).exec(ctx, []string{"status", "--porcelain=v1", "-b"}, "", nil)
	if err != nil {
		t.Fatalf("sessionGit.exec on personal-repo worktree: %v", err)
	}
	if !strings.Contains(gitOut, "## "+branch) {
		t.Fatalf("sessionGit.exec status = %q, want branch %q", gitOut, branch)
	}
}

// TestPersonalFolderIsolationRequiredModeRefusesWhenMountsUnavailable verifies that when mount
// namespaces are unavailable for personal-folder isolation:
//   - OLIVARES_SESSION_CONFINEMENT=required refuses even on a 1-person server (502, child never starts);
//   - a required-confinement launch (such as a terminal) on a multi-person server refuses (502);
//   - auto mode on a 1-person server preserves single-person fallback and records the reason.
func TestPersonalFolderIsolationRequiredModeRefusesWhenMountsUnavailable(t *testing.T) {
	confine.RequireLandlock(t, 0)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	personalRoot := filepath.Join(base, "personal-files")
	dataDir := filepath.Join(base, "data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	m, _, tenant, _ := newRuntimeHarness(t, WithConfinement([]string{dataDir}, true))
	if err := m.UsePersonalFilesRoot(personalRoot); err != nil {
		t.Fatal(err)
	}
	bobID := model.NewID()
	bobRef, err := m.ensurePersonalFolder(context.Background(), tenant, auth.Principal{Kind: auth.KindUser, UserID: bobID})
	if err != nil {
		t.Fatal(err)
	}
	bobDir := filepath.Join(personalTenantDir(personalRoot, tenant), bobID.String())
	bobWS, err := m.resolveLaunchWorkspace(context.Background(), tenant, bobRef)
	if err != nil {
		t.Fatal(err)
	}
	defer bobWS.close()

	savedWrap := wrapMounts
	wrapMounts = func(cmd *exec.Cmd, mounts confine.Mounts) error {
		if len(mounts.Isolate) > 0 {
			return fmt.Errorf("%w: simulated mount denial", confine.ErrMountsUnavailable)
		}
		return savedWrap(cmd, mounts)
	}
	t.Cleanup(func() { wrapMounts = savedWrap })

	buildSpec := func(markerFile string) LaunchSpec {
		spec := m.folderChildSpec(bobWS, false)
		spec.Program = "/bin/sh"
		spec.Args = []string{"-c", "echo ran > " + markerFile}
		spec.Env = []EnvVar{{Name: "PATH", Value: "/usr/bin:/bin"}}
		return spec
	}

	t.Run("required_env_refuses_even_one_person", func(t *testing.T) {
		t.Setenv(SessionConfinementEnv, "required")
		serverOfPeople(t, nil, 1)
		marker := filepath.Join(bobDir, "ran-req")
		spec := buildSpec(marker)
		_, _, _, _, err := NewProcRunner().(*procRunner).command(context.Background(), &spec)
		var re *runErr
		if !errors.As(err, &re) || re.status != http.StatusBadGateway || !strings.Contains(re.msg, "isolate personal folders") {
			t.Fatalf("command err = %v, want 502 personal folder isolation refusal", err)
		}
		if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("refused child ran and created %s", marker)
		}
	})

	t.Run("multi_person_required_confinement_refuses", func(t *testing.T) {
		t.Setenv(SessionConfinementEnv, "")
		serverOfPeople(t, nil, 2)
		marker := filepath.Join(bobDir, "ran-multi")
		spec := buildSpec(marker)
		_, _, _, _, err := NewProcRunner().(*procRunner).command(context.Background(), &spec)
		var re *runErr
		if !errors.As(err, &re) || re.status != http.StatusBadGateway || !strings.Contains(re.msg, "isolate personal folders") {
			t.Fatalf("command err = %v, want 502 personal folder isolation refusal", err)
		}
		if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("refused child ran and created %s", marker)
		}
	})

	t.Run("one_person_auto_records_reason", func(t *testing.T) {
		t.Setenv(SessionConfinementEnv, "")
		serverOfPeople(t, nil, 1)
		marker := filepath.Join(bobDir, "ran-auto")
		spec := buildSpec(marker)
		_, _, state, release, err := NewProcRunner().(*procRunner).command(context.Background(), &spec)
		if err != nil {
			t.Fatalf("1-person auto fallback failed unexpectedly: %v", err)
		}
		defer release()
		if !strings.Contains(state.Reason, "other personal folders remain reachable by path") {
			t.Fatalf("state.Reason = %q, want personal folder limitation reason", state.Reason)
		}
	})
}
