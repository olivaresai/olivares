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

// commit puts a manifest in the clone and on the remote's branch, as an earlier version did.
func (r gitopsRepo) commit(rel, manifest string) {
	r.t.Helper()
	abs := filepath.Join(r.clone, rel)
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte(manifest), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.git("add", "--", rel)
	r.git("commit", "-q", "-m", "earlier")
	r.git("push", "-q", "origin", "HEAD:main")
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

// A rollback whose push fails leaves the clone as it was, so the next one reverts the change
// and not the revert.
func TestGitOpsRollbackAfterAFailedPush(t *testing.T) {
	ex, gb, first, repo := newGitopsRepo(t)
	second := first
	second.Image = "registry.example.com/bot:2"
	for _, d := range []Desired{first, second} {
		if _, err := ex.Apply(context.Background(), d); err != nil {
			t.Fatal(err)
		}
	}
	rel := gb.gitopsManifestPath(first)
	repo.git("config", "user.name", "t")
	repo.git("config", "user.email", "t@example.com")
	repo.away(func() {
		if res, err := gb.Rollback(context.Background(), Plan{}, mockCred()); err == nil {
			t.Fatalf("rollback answered %+v while nothing could be pushed", res)
		}
	})
	if _, err := gb.Rollback(context.Background(), Plan{}, mockCred()); err != nil {
		t.Fatal(err)
	}
	if got, want := repo.pushed(rel), gb.gitopsRenderManifest(first); got != want {
		t.Fatalf("after the rollback the remote has:\n%s\nwant:\n%s", got, want)
	}
}

// A deployment that was answered as failed stays out of what the next push of another sends,
// and its own next run still has everything to do.
func TestGitOpsAFailedDeploymentWaitsForItsOwnRun(t *testing.T) {
	ctx := context.Background()
	ex, gb, first, repo := newGitopsRepo(t)
	other := first
	other.SubjectRef = "other-bot"
	rel, otherRel := gb.gitopsManifestPath(first), gb.gitopsManifestPath(other)
	second := first
	second.Image = "registry.example.com/bot:2"
	for i, step := range []struct {
		name   string
		run    func(context.Context, Desired) (Result, error)
		d      Desired
		before string
		after  string
	}{
		{"first apply", ex.Apply, first, "", gb.gitopsRenderManifest(first)},
		{"update", ex.Apply, second, gb.gitopsRenderManifest(first), gb.gitopsRenderManifest(second)},
		{"retire", ex.Retire, second, gb.gitopsRenderManifest(second), ""},
	} {
		repo.away(func() {
			if res, err := step.run(ctx, step.d); err == nil {
				t.Fatalf("%s: answered %+v while nothing could be pushed", step.name, res)
			}
		})
		other.Replicas = i + 2
		if res, err := ex.Apply(ctx, other); err != nil || len(res.Applied) != 1 {
			t.Fatalf("%s: the other deployment: %+v, %v", step.name, res, err)
		}
		if got, want := repo.pushed(otherRel), gb.gitopsRenderManifest(other); got != want {
			t.Fatalf("%s: of the other deployment the remote has:\n%s\nwant:\n%s", step.name, got, want)
		}
		if got := repo.pushed(rel); got != step.before {
			t.Fatalf("%s: it failed, and the other deployment's push sent it:\n%s", step.name, got)
		}
		if res, err := step.run(ctx, step.d); err != nil || len(res.Applied) != 1 || repo.pushed(rel) != step.after {
			t.Fatalf("%s once more: %+v, %v; the remote has:\n%s", step.name, res, err, repo.pushed(rel))
		}
	}
}

// What a run that stopped part way had staged is not in the commit of another deployment.
func TestGitOpsCommitsOneDeploymentOnly(t *testing.T) {
	ex, gb, d, repo := newGitopsRepo(t)
	stopped := d
	stopped.SubjectRef = "stopped-bot"
	rel, abs := gb.gitopsManifestPath(stopped), gb.gitopsAbsPath(stopped)
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte(gb.gitopsRenderManifest(stopped)), 0o644); err != nil {
		t.Fatal(err)
	}
	repo.git("add", "--", rel)
	for _, run := range []func(context.Context, Desired) (Result, error){ex.Apply, ex.Retire} {
		if res, err := run(context.Background(), d); err != nil || len(res.Applied) != 1 || repo.pushed(rel) != "" {
			t.Fatalf("%+v, %v; the remote has:\n%s", res, err, repo.pushed(rel))
		}
	}
}

// A push can arrive and be answered as failed. What the remote has is not taken back: the next
// push would then be refused for ever.
func TestGitOpsKeepsWhatArrived(t *testing.T) {
	ctx := context.Background()
	ex, gb, first, repo := newGitopsRepo(t)
	other := first
	other.SubjectRef = "other-bot"
	if _, err := ex.Apply(ctx, other); err != nil {
		t.Fatal(err)
	}
	if _, err := ex.Apply(ctx, first); err != nil {
		t.Fatal(err)
	}
	repo.git("update-ref", "refs/remotes/origin/main", "HEAD~1") // as before the push of first
	other.Replicas = 5
	if _, err := ex.Apply(ctx, other); err != nil {
		t.Fatal(err)
	}
	for _, d := range []Desired{first, other} {
		if got, want := repo.pushed(gb.gitopsManifestPath(d)), gb.gitopsRenderManifest(d); got != want {
			t.Fatalf("the remote has:\n%s\nwant:\n%s", got, want)
		}
	}
}

// The commits of other people in the clone are theirs. One over a deployment that failed keeps
// the engine from taking that out, so nothing is pushed until somebody decides.
func TestGitOpsLeavesOtherPeoplesCommits(t *testing.T) {
	ctx := context.Background()
	ex, gb, failed, repo := newGitopsRepo(t)
	other := failed
	other.SubjectRef = "other-bot"
	note := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo.clone, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		repo.git("add", "--", name)
		repo.git("commit", "-q", "-m", name)
	}
	note("README")
	if _, err := ex.Apply(ctx, other); err != nil || repo.pushed("README") != "x" {
		t.Fatalf("a commit of the operator alone: %v; the remote has %q", err, repo.pushed("README"))
	}
	repo.away(func() {
		if _, err := ex.Apply(ctx, failed); err == nil {
			t.Fatal("applied while nothing could be pushed")
		}
	})
	note("NOTES")
	other.Replicas = 5
	before := repo.pushed(gb.gitopsManifestPath(other))
	if _, err := ex.Apply(ctx, other); err == nil || !strings.Contains(err.Error(), "under a commit of somebody else") {
		t.Fatalf("err = %v, want the commit that is in the way", err)
	}
	if got := repo.pushed(gb.gitopsManifestPath(other)); got != before || repo.pushed(gb.gitopsManifestPath(failed)) != "" || repo.pushed("NOTES") != "" {
		t.Fatalf("something was pushed; of the other deployment the remote has:\n%s", got)
	}
	repo.git("push", "-q", "origin", "HEAD:main")
	if _, err := ex.Apply(ctx, other); err != nil {
		t.Fatalf("after the branch was pushed by hand: %v", err)
	}
}

// Somebody else pushed in the meantime, and the operator puts the clone on top of that. The
// deployment that failed is still not the other's to send.
func TestGitOpsAFailedDeploymentAfterAPull(t *testing.T) {
	ctx := context.Background()
	ex, gb, failed, repo := newGitopsRepo(t)
	other := failed
	other.SubjectRef = "other-bot"
	if _, err := ex.Apply(ctx, other); err != nil {
		t.Fatal(err)
	}
	colleague := gitopsRepo{t: t, clone: t.TempDir(), remote: repo.remote}
	colleague.git("clone", "-q", "-b", "main", repo.remote, ".")
	colleague.commit("theirs.yaml", "theirs")
	other.Replicas = 5
	for _, d := range []Desired{failed, other, failed} {
		if _, err := ex.Apply(ctx, d); err == nil {
			t.Fatal("a push over somebody else's commit was answered as done")
		}
	}
	repo.git("pull", "-q", "--rebase", "--autostash", "origin", "main")
	if _, err := ex.Apply(ctx, other); err != nil {
		t.Fatal(err)
	}
	if got := repo.pushed(gb.gitopsManifestPath(failed)); got != "" {
		t.Fatalf("the deployment that failed was sent with the other's:\n%s", got)
	}
	if got, want := repo.pushed(gb.gitopsManifestPath(other)), gb.gitopsRenderManifest(other); got != want || repo.pushed("theirs.yaml") != "theirs" {
		t.Fatalf("the remote has:\n%s\nwant:\n%s", got, want)
	}
}
