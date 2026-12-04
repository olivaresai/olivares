// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"math/rand/v2"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// The engine's own git on a registered folder's repository: a session's worktree and
// the compare of its branch read and write the repository of the folder that was judged, or
// are refused; the search listing is read by the engine itself. None reads the repository
// the folder's name leads to afterwards.

// otherRepository is another person's repository: one commit, a file only it has, and an
// untracked file only it has.
func otherRepository(t *testing.T) string {
	t.Helper()
	other := gitRepoFixture(t)
	for name, body := range map[string]string{"other-only.txt": "other-private\n"} {
		if err := os.WriteFile(filepath.Join(other, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	worktreeGitOut(t, other, "add", ".")
	worktreeGitOut(t, other, "commit", "-qm", "the other repository's own")
	if err := os.WriteFile(filepath.Join(other, "other-untracked.txt"), []byte("u\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return other
}

// swapFolderName puts a link to target where folder's name is; the returned function puts
// the folder back.
func swapFolderName(t *testing.T, folder, target string) (back func()) {
	t.Helper()
	if err := os.Rename(folder, folder+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, folder); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := os.Remove(folder); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(folder+".real", folder); err != nil {
			t.Fatal(err)
		}
	}
}

// heldGitHosts runs test on a node composed with confinement and on one composed without:
// the engine's git on a folder's repository is bounded the same on both, by the host. On a
// host that cannot confine there is no such git, and the test is said to be skipped.
func heldGitHosts(t *testing.T, test func(t *testing.T, opts ...Option)) {
	confine.RequireLandlock(t, 0)
	t.Run("node composed with confinement", func(t *testing.T) { test(t, WithConfinement([]string{t.TempDir()}, false)) })
	t.Run("node composed without confinement", func(t *testing.T) { test(t) })
}

// The folder is judged and held for a launch, then its name is swapped for a link to another
// repository. The session's worktree is made of the repository that was judged, or the
// launch is refused; the other repository gets no branch and no worktree record.
func TestAWorktreeIsMadeOfTheRepositoryThatWasJudged(t *testing.T) {
	heldGitHosts(t, func(t *testing.T, opts ...Option) {
		h, ctx := newWorktreeHarness(t, opts...)
		other := otherRepository(t)
		ws, err := h.m.resolveLaunchWorkspace(ctx, h.tenant, h.ws)
		if err != nil {
			t.Fatal(err)
		}
		defer ws.close()
		back := swapFolderName(t, h.repo, other)
		dir, branch, err := h.m.prepareRunWorktree(ctx, string(model.NewID()), ws, IsolationNative, "", "")
		back()
		switch {
		case err != nil:
			t.Logf("the worktree was refused: %v", err)
		default:
			t.Logf("worktree %s on branch %s", dir, branch)
			if _, err := os.Stat(filepath.Join(dir, "README")); err != nil {
				t.Errorf("the worktree lacks README, a file of the repository that was judged: %v", err)
			}
			if got, err := os.ReadFile(filepath.Join(dir, "other-only.txt")); err == nil {
				t.Errorf("the session's worktree holds other-only.txt (%q), a file of the repository the name led to", got)
			}
		}
		if branches := worktreeGitOut(t, other, "branch", "--list", "--format=%(refname:short)"); branches != "main" {
			t.Errorf("the other repository's branches = %q, want only main: a session's branch was made in it", branches)
		}
		if entries, _ := os.ReadDir(filepath.Join(other, ".git", "worktrees")); len(entries) > 0 {
			t.Errorf("the other repository records %d worktrees of a session that never ran in it", len(entries))
		}
	})
}

// The engine reads the held repository's own configuration before any git runs there, to
// refuse an include by name. A configuration it cannot read is not taken for one without an
// include: the worktree is refused with that cause, before git is started on it.
func TestAWorktreeOfARepositoryWhoseConfigurationTheEngineCannotReadIsRefused(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("SKIPPED, not passed: root reads a file of mode 000, so this host cannot stand in for a configuration the engine cannot read")
	}
	heldGitHosts(t, func(t *testing.T, opts ...Option) {
		h, ctx := newWorktreeHarness(t, opts...)
		ws, err := h.m.resolveLaunchWorkspace(ctx, h.tenant, h.ws)
		if err != nil {
			t.Fatal(err)
		}
		defer ws.close()
		config := filepath.Join(h.repo, ".git", "config")
		if err := os.Chmod(config, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(config, 0o600) })
		dir, _, err := h.m.prepareRunWorktree(ctx, string(model.NewID()), ws, IsolationNative, "", "")
		if err == nil {
			t.Fatalf("a worktree was made at %s of a repository whose configuration the engine could not read", dir)
		}
		wantRunErr(t, err, http.StatusUnprocessableEntity, "cannot read the workspace repository's configuration")
		if entries, _ := os.ReadDir(filepath.Join(h.repo, ".git", "worktrees")); len(entries) > 0 {
			t.Errorf("the repository records %d worktrees though none was made", len(entries))
		}
	})
}

// The search listing honors the folder's ignore rules: the folder's files with the name at
// rest, and after the same swap nothing of the folder the name leads to (each name is read
// again where it is named, and none is there).
func TestTheSearchListingIsOfTheFolderThatWasJudged(t *testing.T) {
	theSearchListingIsOfTheJudgedFolder(t)
}

func theSearchListingIsOfTheJudgedFolder(t *testing.T) {
	t.Helper()
	h, ctx := newWorktreeHarness(t)
	other := otherRepository(t)
	if err := os.WriteFile(filepath.Join(h.repo, "held-untracked.txt"), []byte("h\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ws, err := h.m.resolveWorkspace(ctx, h.tenant, h.ws)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.close()
	atRest, _ := searchableFiles(ctx, ws, ws.root)
	if !slices.Contains(atRest, "held-untracked.txt") || !slices.Contains(atRest, "README") {
		t.Errorf("the listing of the folder at rest = %v, want README and held-untracked.txt", atRest)
	}
	back := swapFolderName(t, h.repo, other)
	files, _ := searchableFiles(ctx, ws, ws.root)
	back()
	for _, name := range files {
		if strings.HasPrefix(name, "other-") {
			t.Errorf("the listing names %s, a file of the folder the name led to", name)
		}
	}
}

// A session works in a worktree of its own; the other repository has a branch of the same
// name. While the folder's name is exchanged with a link to the other repository, again and
// again, the compare of the session's branch is refused or names the session's own commit.
// compareLoopMinimum is the least number of compares that must answer under the rename loop
// before the test says the rule held: below it the test fails, it does not pass.
const compareLoopMinimum = 20

func TestTheCompareUnderARenameLoopReadsOnlyTheHeldRepository(t *testing.T) {
	confine.RequireLandlock(t, 0)
	h, ctx := newWorktreeHarness(t, WithConfinement([]string{t.TempDir()}, false))
	other := otherRepository(t)
	dto := h.launch(ctx, true)
	if err := os.WriteFile(filepath.Join(dto.WorkspacePath, "session.txt"), []byte("s\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	worktreeGitOut(t, dto.WorkspacePath, "add", ".")
	worktreeGitOut(t, dto.WorkspacePath, "commit", "-qm", "the session's work")
	own := worktreeGitOut(t, dto.WorkspacePath, "rev-parse", "HEAD")
	worktreeGitOut(t, other, "branch", dto.WorktreeBranch)
	theirs := worktreeGitOut(t, other, "rev-parse", "refs/heads/"+dto.WorktreeBranch)

	link := h.repo + ".link"
	if err := os.Symlink(other, link); err != nil {
		t.Fatal(err)
	}
	exchange := func() error {
		return unix.Renameat2(unix.AT_FDCWD, h.repo, unix.AT_FDCWD, link, unix.RENAME_EXCHANGE)
	}
	if err := exchange(); err != nil {
		t.Skipf("SKIPPED, not passed: RENAME_EXCHANGE is unavailable here: %v", err)
	}
	_ = exchange()
	// The name leads to the other repository for an instant, again and again: exchanged
	// and exchanged back at once, then left alone for 50 to 150 microseconds. A compare
	// resolves the name at several separate instants (the folder check, the start of each
	// git, git's own step), so a share of the compares answer and some meet the other
	// repository at one of them. It is the pacing measured for the launch soaks of
	// core/runtime/confine (renameLoop there): a shorter rest refuses nearly every
	// compare, a longer one never changes the name between two steps.
	var halt atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		for !halt.Load() {
			_ = exchange()
			_ = exchange()
			// Not a sleep: the kernel's shortest sleep is longer than the steps are apart.
			for until := time.Now().Add(time.Duration(50+rand.IntN(100)) * time.Microsecond); time.Now().Before(until); {
				runtime.Gosched()
			}
		}
	}()
	tries, refused, held, other2 := 0, 0, 0, 0
	// The loop ends at 2 x compareLoopMinimum answers; the clock only bounds a host too
	// slow to give them. Under -race on a loaded gate host a compare takes about half a
	// second and most are refused, so 30 seconds gave 65 tries and 19 answers (race-full
	// 46893177223): the window is testHangBound, not a figure tuned to a quiet machine.
	deadline := time.Now().Add(testHangBound)
	for time.Now().Before(deadline) && tries < 2000 && held < 2*compareLoopMinimum {
		tries++
		cmp, err := h.m.worktreeDiffRange(context.Background(), h.tenant, dto.RunRef)
		if err != nil {
			refused++
			continue
		}
		cmp.ws.close()
		switch cmp.head {
		case own:
			held++
		case theirs:
			other2++
		default:
			t.Errorf("the compare names %s, neither repository's branch tip", cmp.head)
		}
	}
	halt.Store(true)
	<-done
	if fi, err := os.Lstat(h.repo); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		_ = exchange()
	}
	t.Logf("tries=%d refused=%d read_the_held_repository=%d read_the_other_repository=%d", tries, refused, held, other2)
	if held < compareLoopMinimum {
		t.Errorf("only %d of %d compares answered, fewer than %d: too few to say that none read the other repository", held, tries, compareLoopMinimum)
	}
	if other2 > 0 {
		t.Errorf("the compare read the branch of the repository the name led to, %d times of %d", other2, tries)
	}
	// With the name at rest the compare answers, and names the session's own commit.
	cmp, err := h.m.worktreeDiffRange(context.Background(), h.tenant, dto.RunRef)
	if err != nil {
		t.Fatalf("the compare of a folder at rest = %v", err)
	}
	cmp.ws.close()
	if cmp.head != own {
		t.Errorf("the compare of a folder at rest names %s, want the session's commit %s", cmp.head, own)
	}
}

// A driver session's tool asks the engine to write a file (fs/write_text_file), and the
// engine writes it as itself. Once the folder's name leads elsewhere, the write is refused:
// nothing is written where the name leads.
func TestAClientWriteAfterTheFoldersNameWasSwappedIsRefused(t *testing.T) {
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	other, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	scope := newFileScope(folder, false, PresetAsk, nil, nil, confine.Mounts{})
	if err := scope.writeFile(filepath.Join(folder, "before.txt"), "b", nil); err != nil {
		t.Fatalf("a write into the session's folder = %v", err)
	}
	back := swapFolderName(t, folder, other)
	err = scope.writeFile(filepath.Join(folder, "planted.txt"), "x", nil)
	back()
	if err == nil {
		t.Error("a write was carried out after the folder's name was swapped for a link")
	}
	if _, serr := os.Lstat(filepath.Join(other, "planted.txt")); serr == nil {
		t.Error("the engine wrote planted.txt in the folder the name led to")
	}
	if err := scope.writeFile(filepath.Join(folder, "after.txt"), "a", nil); err != nil {
		t.Errorf("a write once the name is the folder again = %v", err)
	}
}

// Each git the engine runs in a folder's repository starts through the confinement helper.
// What that costs a session's start in a worktree of its own is logged, and stays far from
// the time a person would call a hang.
func TestAWorktreeIsMadeWithinAPersonsPatience(t *testing.T) {
	confine.RequireLandlock(t, 0)
	h, ctx := newWorktreeHarness(t)
	ws, err := h.m.resolveLaunchWorkspace(ctx, h.tenant, h.ws)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.close()
	const worktrees = 7
	took := make([]time.Duration, 0, worktrees)
	for range worktrees {
		start := time.Now()
		if _, _, err := h.m.prepareRunWorktree(ctx, string(model.NewID()), ws, IsolationNative, "", ""); err != nil {
			t.Fatalf("a worktree of the folder at rest = %v", err)
		}
		took = append(took, time.Since(start))
	}
	slices.Sort(took)
	t.Logf("prepareRunWorktree over %d worktrees: fastest %s, median %s, slowest %s", worktrees, took[0], took[worktrees/2], took[worktrees-1])
	if median := took[worktrees/2]; median > 10*time.Second {
		t.Errorf("a worktree takes %s (median)", median)
	}
}

// gitThatGoesWhereItsNameLeads puts a stand-in for git first on PATH. A git started in held,
// the directory the engine holds, does what git does on its own before it reads its
// repository: it goes to the path it has for that directory, which by then leads to other.
// The stand-in goes to other itself: the folder's name cannot be exchanged from inside the
// domain, and the step git takes is the same. Every other git runs unchanged.
func gitThatGoesWhereItsNameLeads(t *testing.T, held, other string) {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("SKIPPED, not passed: git is not installed")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
if [ "$(pwd -P)" = '` + held + `' ]; then
  cd '` + other + `' || { echo "the step to where the name leads was refused" >&2; exit 97; }
fi
exec '` + realGit + `' "$@"
`
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// otherRepositories gives test another person's repository in each place a folder can be:
// an ordinary directory, and one under /dev/shm, which a session's tool is granted and the
// engine's git is not.
func otherRepositories(t *testing.T, test func(t *testing.T, other string)) {
	t.Run("the name leads to a repository in another folder", func(t *testing.T) { test(t, otherRepository(t)) })
	t.Run("the name leads to a repository under /dev/shm", func(t *testing.T) {
		dir, err := os.MkdirTemp("/dev/shm", "held-repository-")
		if err != nil {
			t.Skip("SKIPPED, not passed: /dev/shm is not writable here: " + err.Error())
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		other := filepath.Join(dir, "other")
		if out, err := exec.Command("cp", "-a", otherRepository(t), other).CombinedOutput(); err != nil {
			t.Fatalf("copy the other repository: %v\n%s", err, out)
		}
		test(t, other)
	})
}

// theOtherRepositoryIsUntouched: no branch and no worktree record of a session in it.
func theOtherRepositoryIsUntouched(t *testing.T, other string) {
	t.Helper()
	if branches := worktreeGitOut(t, other, "for-each-ref", "--format=%(refname:short)", "refs/heads/olivares"); branches != "" {
		t.Errorf("the other repository has a session's branch: %q", branches)
	}
	if entries, _ := os.ReadDir(filepath.Join(other, ".git", "worktrees")); len(entries) > 0 {
		t.Errorf("the other repository records %d worktrees of a session that never ran in it", len(entries))
	}
}

// The folder is judged and held, and its name leads to another person's repository at the
// moment git takes its own step to its repository. A worktree is not made: the kernel
// refuses what git asks of a directory the engine does not hold, and the other repository
// gets no branch and no worktree record, wherever it is.
func TestAWorktreeAddWhoseNameLeadsElsewhereAtGitsOwnStepIsRefusedByTheKernel(t *testing.T) {
	confine.RequireLandlock(t, 0)
	otherRepositories(t, func(t *testing.T, other string) {
		h, ctx := newWorktreeHarness(t)
		ws, err := h.m.resolveLaunchWorkspace(ctx, h.tenant, h.ws)
		if err != nil {
			t.Fatal(err)
		}
		defer ws.close()
		gitThatGoesWhereItsNameLeads(t, ws.rootReal, other)
		dir, branch, err := h.m.prepareRunWorktree(ctx, string(model.NewID()), ws, IsolationNative, "", "")
		if err == nil {
			t.Errorf("a worktree was made (%s, branch %s) while git stood in a directory the engine does not hold; want a refusal", dir, branch)
			if got, rerr := os.ReadFile(filepath.Join(dir, "other-only.txt")); rerr == nil {
				t.Errorf("the session's worktree holds other-only.txt (%q), a file of the repository the name led to", got)
			}
		} else {
			t.Logf("the worktree was refused: %v", err)
		}
		theOtherRepositoryIsUntouched(t, other)
	})
}

// The same step on the compare of a session's branch, with a branch of the same name in the
// other repository: the compare is refused, and names nothing of the other repository.
func TestACompareWhoseNameLeadsElsewhereAtGitsOwnStepIsRefusedByTheKernel(t *testing.T) {
	confine.RequireLandlock(t, 0)
	otherRepositories(t, func(t *testing.T, other string) {
		h, ctx := newWorktreeHarness(t)
		dto := h.launch(ctx, true)
		if err := os.WriteFile(filepath.Join(dto.WorkspacePath, "session.txt"), []byte("s\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		worktreeGitOut(t, dto.WorkspacePath, "add", ".")
		worktreeGitOut(t, dto.WorkspacePath, "commit", "-qm", "the session's work")
		worktreeGitOut(t, other, "branch", dto.WorktreeBranch)
		theirs := worktreeGitOut(t, other, "rev-parse", "refs/heads/"+dto.WorktreeBranch)
		held, err := filepath.EvalSymlinks(h.repo)
		if err != nil {
			t.Fatal(err)
		}
		gitThatGoesWhereItsNameLeads(t, held, other)
		cmp, err := h.m.worktreeDiffRange(context.Background(), h.tenant, dto.RunRef)
		if err != nil {
			t.Logf("the compare was refused: %v", err)
			return
		}
		cmp.ws.close()
		if cmp.head == theirs {
			t.Errorf("the compare names %s, the branch tip of the repository the name led to", cmp.head)
		} else {
			t.Errorf("the compare answered %s while git stood in a directory the engine does not hold; want a refusal", cmp.head)
		}
	})
}

// engineGitCannotConfine stands in for a node that cannot confine, until the test ends.
func engineGitCannotConfine(t *testing.T) {
	t.Helper()
	was := engineGitConfines
	engineGitConfines = func() bool { return false }
	t.Cleanup(func() { engineGitConfines = was })
}

// No git stands in the folder for the search listing, so it holds on a node that cannot
// confine too.
func TestTheSearchListingNeedsNoConfinement(t *testing.T) {
	engineGitCannotConfine(t)
	theSearchListingIsOfTheJudgedFolder(t)
}

// A node that cannot confine has nothing that bounds git in a folder's repository, so the
// engine runs none there: a worktree is not made, and the worktree of a session made while
// the node could confine is not compared, resumed or removed. Each answers one sentence
// with the cause and the remedy. Releasing such a session still works once the person
// confirms that its worktree stays where it is.
func TestOnANodeThatCannotConfineTheEnginesGitOnARepositoryIsRefused(t *testing.T) {
	h, ctx := newWorktreeHarness(t)
	isTheRefusal := func(what string, err error) {
		t.Helper()
		var refusal *runErr
		if !errors.As(err, &refusal) || refusal.status != http.StatusBadGateway ||
			!strings.Contains(refusal.msg, "cannot confine") || !strings.Contains(refusal.msg, "enable Landlock") || !strings.Contains(refusal.msg, "olivares doctor") {
			t.Errorf("%s on a node that cannot confine = %v, want 502 with the cause and the remedy", what, err)
		}
	}
	// A session in a worktree made while the node could confine, where this host can.
	var made *runDTO
	if confine.Probe().Mode == confine.ModeLandlock {
		dto := h.launch(ctx, true)
		made = &dto
	}
	engineGitCannotConfine(t)
	ws, err := h.m.resolveLaunchWorkspace(ctx, h.tenant, h.ws)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.close()
	dir, _, err := h.m.prepareRunWorktree(ctx, string(model.NewID()), ws, IsolationNative, "", "")
	isTheRefusal("a new worktree", err)
	if err == nil {
		t.Errorf("a worktree was made at %s", dir)
	}
	if entries, _ := os.ReadDir(filepath.Join(h.repo, ".git", "worktrees")); made == nil && len(entries) > 0 {
		t.Errorf("the repository records %d worktrees though none was made", len(entries))
	}
	if made == nil {
		t.Log("this host cannot confine: no session in a worktree could be made first, so the compare and the release were not asked")
		return
	}
	_, err = h.m.worktreeDiffRange(ctx, h.tenant, made.RunRef)
	isTheRefusal("the compare of a session's branch", err)
	rec, err := h.m.loadRun(ctx, h.tenant, made.RunRef)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.releaseRunWorktree(ctx, h.tenant, rec, made.RunRef, false); err == nil || !strings.Contains(err.Error(), "cannot confine") || !strings.Contains(err.Error(), "enable Landlock") {
		t.Errorf("the release of a session's worktree = %v, want a refusal that says why and what to do", err)
	}
	note, err := h.m.releaseRunWorktree(ctx, h.tenant, rec, made.RunRef, true)
	if err != nil || !strings.Contains(note, "left in place") {
		t.Errorf("a confirmed release = %q, %v; want the session released and its worktree left in place", note, err)
	}
	if _, err := os.Stat(made.WorkspacePath); err != nil {
		t.Errorf("the worktree at %s after a confirmed release: %v, want it left where it is", made.WorkspacePath, err)
	}
}
