// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package executor

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// gitopsRepo is a real clone and the repository it pushes to.
type gitopsRepo struct {
	t             *testing.T
	clone, remote string
}

// newGitopsRepo clones an empty repository and returns an executor that deploys through
// the clone with the real git.
func newGitopsRepo(t *testing.T) (*Executor, *GitOpsBackend, Desired, gitopsRepo) {
	t.Helper()
	t.Setenv("HOME", t.TempDir()) // the person's own Git settings stay out
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	gb, d, dir := gitopsNewBackend(t, &gitopsFakeRunner{})
	gb.runner = &execRunner{timeout: time.Minute}
	r := gitopsRepo{t: t, clone: dir, remote: filepath.Join(t.TempDir(), "deploy.git")}
	r.git("init", "-q", "--bare", r.remote)
	r.git("clone", "-q", r.remote, dir)
	return New(WithBackend(gb), WithCredentialSource(mockCredSource(time.Hour))), gb, d, r
}

func (r gitopsRepo) git(args ...string) {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	cmd.Dir = r.clone
	if out, err := cmd.CombinedOutput(); err != nil {
		r.t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

// away runs fn while the remote cannot be reached.
func (r gitopsRepo) away(fn func()) {
	r.t.Helper()
	if err := os.Rename(r.remote, r.remote+".away"); err != nil {
		r.t.Fatal(err)
	}
	fn()
	if err := os.Rename(r.remote+".away", r.remote); err != nil {
		r.t.Fatal(err)
	}
}

// pushed is the manifest on the remote's branch, empty when the branch does not have it.
func (r gitopsRepo) pushed(rel string) string {
	out, err := exec.Command("git", "-C", r.remote, "show", "main:"+rel).Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// A push that failed leaves the change committed in the clone, which then looks finished.
// The next run must fail or push it, never answer that there is nothing to do.
func TestGitOpsFailedPushIsNotNoChange(t *testing.T) {
	ex, gb, first, repo := newGitopsRepo(t)
	rel := gb.gitopsManifestPath(first)
	second := first
	second.Image = "registry.example.com/bot:2"
	for _, step := range []struct {
		name   string
		run    func(context.Context, Desired) (Result, error)
		d      Desired
		pushed string
		done   string
	}{
		{"first apply", ex.Apply, first, gb.gitopsRenderManifest(first), "already in desired state"},
		{"update", ex.Apply, second, gb.gitopsRenderManifest(second), "already in desired state"},
		{"retire", ex.Retire, second, "", "nothing to retire (already absent)"},
	} {
		before := repo.pushed(rel)
		repo.away(func() {
			for try := 1; try <= 2; try++ {
				if res, err := step.run(context.Background(), step.d); err == nil {
					t.Fatalf("%s, try %d: answered %+v while nothing could be pushed", step.name, try, res)
				}
			}
		})
		if got := repo.pushed(rel); got != before {
			t.Fatalf("%s: the remote changed while it was away:\n%s", step.name, got)
		}
		res, err := step.run(context.Background(), step.d)
		if err != nil || len(res.Applied) != 1 {
			t.Fatalf("%s with the remote back: %+v, %v; want the one change", step.name, res, err)
		}
		if got := repo.pushed(rel); got != step.pushed {
			t.Fatalf("%s: the remote has:\n%s\nwant:\n%s", step.name, got, step.pushed)
		}
		res, err = step.run(context.Background(), step.d)
		if err != nil || res.Detail != step.done || len(res.Applied) != 0 {
			t.Fatalf("%s once more: %+v, %v; want %q", step.name, res, err, step.done)
		}
	}
}

// A server that stopped part way leaves the change written, staged or committed. The next
// run finishes it from there.
func TestGitOpsFinishesWhatAStoppedRunLeft(t *testing.T) {
	for _, left := range []string{"written", "staged", "committed"} {
		t.Run(left, func(t *testing.T) {
			ex, gb, d, repo := newGitopsRepo(t)
			rel, abs, manifest := gb.gitopsManifestPath(d), gb.gitopsAbsPath(d), gb.gitopsRenderManifest(d)
			leave := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
				if left != "written" {
					repo.git("add", "-A", "--", rel)
				}
				if left == "committed" {
					repo.git("commit", "-q", "-m", "left")
				}
			}
			if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
				t.Fatal(err)
			}
			leave(os.WriteFile(abs, []byte(manifest), 0o644))
			if res, err := ex.Apply(context.Background(), d); err != nil || len(res.Applied) != 1 || repo.pushed(rel) != manifest {
				t.Fatalf("apply: %+v, %v; the remote has %q", res, err, repo.pushed(rel))
			}
			leave(os.Remove(abs))
			if res, err := ex.Retire(context.Background(), d); err != nil || len(res.Applied) != 1 || repo.pushed(rel) != "" {
				t.Fatalf("retire: %+v, %v; the remote has %q", res, err, repo.pushed(rel))
			}
		})
	}
}

// With the remote given as a URL or a path, git keeps no record of what it pushed. The
// change is then pushed again, which changes nothing on a remote that has it.
func TestGitOpsWithoutATrackingBranch(t *testing.T) {
	ex, gb, d, repo := newGitopsRepo(t)
	gb.cfg.Remote = repo.remote
	rel, manifest := gb.gitopsManifestPath(d), gb.gitopsRenderManifest(d)
	if res, err := ex.Retire(context.Background(), d); err != nil || res.Detail != "nothing to retire (already absent)" {
		t.Fatalf("retire of what was never deployed: %+v, %v", res, err)
	}
	for _, step := range []struct {
		name   string
		run    func(context.Context, Desired) (Result, error)
		pushed string
	}{
		{"apply", ex.Apply, manifest},
		{"retire", ex.Retire, ""},
	} {
		for try := 1; try <= 2; try++ {
			if res, err := step.run(context.Background(), d); err != nil || len(res.Applied) != 1 || repo.pushed(rel) != step.pushed {
				t.Fatalf("%s, try %d: %+v, %v; the remote has %q", step.name, try, res, err, repo.pushed(rel))
			}
		}
		repo.away(func() {
			if res, err := step.run(context.Background(), d); err == nil {
				t.Fatalf("%s: answered %+v while nothing could be pushed", step.name, res)
			}
		})
	}
}

// When git cannot say what is left to push, the answer is an error and not "no changes".
func TestGitOpsPlanNeedsAnAnswerFromGit(t *testing.T) {
	gb, d, _ := gitopsNewBackend(t, &gitopsFakeRunner{statusExit: 128})
	_, err := gb.DestroyPlan(context.Background(), d, mockCred())
	if err == nil || !strings.Contains(err.Error(), "gitops status failed (exit 128)") {
		t.Fatalf("plan err = %v, want the command that failed", err)
	}
}
