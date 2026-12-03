// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// sessionGitLoopRounds rounds of sessionGitLoopRace tags each are asked while the folder's
// root is exchanged: 300 chances for the race, bounded by count and never by the clock, so a
// loaded host takes longer and says the same. A loaded build host refused all but one or two of
// 500 such tags in three minutes, which is the rule holding, and a wall-clock deadline then
// failed the test for having too few successes.
const (
	sessionGitLoopRounds = 10
	sessionGitLoopRace   = 30
)

// Session Git in the registered folder builds its confinement from the folder's Git layout
// (, run_git.go). The layout is read where the folder was judged, never by its name
// again: the name of the folder's root is exchanged with a link to another repository's
// linked worktree, again and again, while the session's Git makes tags. A tag may fail; none
// lands in the other repository.
func TestSessionGitUnderARenameLoopWritesOnlyTheJudgedRepository(t *testing.T) {
	confine.RequireLandlock(t, 0)
	h, ctx := newWorktreeHarness(t, WithConfinement([]string{t.TempDir()}, false))
	ws, err := h.m.resolveLaunchWorkspace(ctx, h.tenant, h.ws)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.close()
	other := gitRepoFixture(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	otherWorktree := filepath.Join(base, "other-linked")
	worktreeGitOut(t, other, "worktree", "add", "-q", "-b", "linked", otherWorktree)
	link := h.repo + ".link"
	if err := os.Symlink(otherWorktree, link); err != nil {
		t.Fatal(err)
	}
	if err := unix.Renameat2(unix.AT_FDCWD, h.repo, unix.AT_FDCWD, link, unix.RENAME_EXCHANGE); err != nil {
		t.Skipf("SKIPPED, not passed: RENAME_EXCHANGE is unavailable here: %v", err)
	}
	_ = unix.Renameat2(unix.AT_FDCWD, h.repo, unix.AT_FDCWD, link, unix.RENAME_EXCHANGE)
	g := sessionGit{module: h.m, dir: ws.rootReal, preset: PresetNone, workspace: ws, tenant: h.tenant}

	// restore puts the folder's root back under its own name after a round of exchanges.
	restore := func() {
		if fi, err := os.Lstat(h.repo); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			if err := unix.Renameat2(unix.AT_FDCWD, h.repo, unix.AT_FDCWD, link, unix.RENAME_EXCHANGE); err != nil {
				t.Fatalf("restore the folder's root: %v", err)
			}
		}
	}
	// Each round races sessionGitLoopRace tags against the exchanges, then stops them, puts
	// the root back and asks one tag with nothing moving: that one must land in the session's
	// own repository, so a test whose session Git could not tag at all fails rather than
	// counting refusals as the rule holding.
	raced, refused := 0, 0
	for round := range sessionGitLoopRounds {
		var halt atomic.Bool
		done := make(chan struct{})
		go func() {
			defer close(done)
			for !halt.Load() {
				_ = unix.Renameat2(unix.AT_FDCWD, h.repo, unix.AT_FDCWD, link, unix.RENAME_EXCHANGE)
				time.Sleep(time.Duration(50+rand.IntN(2000)) * time.Microsecond)
			}
		}()
		for i := range sessionGitLoopRace {
			name := "planted-" + strconv.Itoa(round*sessionGitLoopRace+i)
			if _, err := g.exec(context.Background(), []string{"tag", name}, "", nil); err != nil {
				refused++
			} else {
				raced++
			}
		}
		halt.Store(true)
		<-done
		restore()
		if _, err := g.exec(context.Background(), []string{"tag", "quiet-" + strconv.Itoa(round)}, "", nil); err != nil {
			t.Fatalf("round %d: with the root back under its name, the session's Git could not tag: %v", round, err)
		}
	}
	tags := func(repo string) []string {
		out, err := exec.Command("git", "-C", repo, "tag", "-l", "planted-*").Output()
		if err != nil {
			t.Fatalf("list the tags of %s: %v", repo, err)
		}
		return strings.Fields(string(out))
	}
	own, theirs := tags(h.repo), tags(other)
	t.Logf("tags raced=%d refused=%d; in the session's repository %d, in the other %d", raced+refused, refused, len(own), len(theirs))
	if len(theirs) > 0 {
		t.Errorf("under a rename loop the session's Git wrote %d tag(s) into the repository the link leads to: %v", len(theirs), theirs)
	}
	if len(own) != raced {
		t.Errorf("%d raced tags landed, and the session's own repository holds %d", raced, len(own))
	}
}
