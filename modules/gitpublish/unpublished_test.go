// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package gitpublish

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	gp "github.com/olivaresai/olivares/connectors/gitpublish"
	"github.com/olivaresai/olivares/core/sensitivity"
)

// catalogScan is the production scan: real Git objects and the product's own catalog.
func catalogScan(x *gp.Executor) SecretScanner {
	return func(ctx context.Context, repo, commit string, published []string) ([]FoundSecret, error) {
		var found []FoundSecret
		err := x.AddedLines(ctx, repo, commit, published, func(commit, path, text string) {
			for _, hit := range sensitivity.ClassifyWrittenFile(path, text) {
				if hit.Class == sensitivity.SecretCredential {
					found = append(found, FoundSecret{Path: path, Commit: commit})
					break
				}
			}
		})
		return found, err
	}
}

// agentClone is a plain-git target with the production scan and an agent's clone of its
// repository, whose commits reach the server repository as a session's do.
type agentClone struct {
	plainFixture
	t      *testing.T
	work   string
	server string
}

func newAgentClone(t *testing.T) agentClone {
	t.Helper()
	a := agentClone{plainFixture: plainGitModule(t, "main", "main"), t: t, work: filepath.Join(t.TempDir(), "agent")}
	a.server = a.m.opts.Custody.(plainCustody).local
	a.m.UseSecretScanner(catalogScan(a.m.opts.Git.(*gp.Executor)))
	a.git(filepath.Dir(a.work), "clone", "-q", a.remote, a.work)
	return a
}

func (a agentClone) git(dir string, args ...string) string {
	a.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.test", "GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.test")
	out, err := cmd.CombinedOutput()
	if err != nil {
		a.t.Fatalf("git %s: %v\n%s", args[0], err, out)
	}
	return strings.TrimSpace(string(out))
}

// commit commits config/app.env with text, or without the file when text is "".
func (a agentClone) commit(text string) string {
	a.t.Helper()
	file := filepath.Join(a.work, "config", "app.env")
	if err := os.RemoveAll(file); err != nil {
		a.t.Fatal(err)
	}
	if text != "" {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			a.t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			a.t.Fatal(err)
		}
	}
	a.git(a.work, "add", "-A")
	a.git(a.work, "commit", "-q", "--allow-empty", "-m", "configuration")
	return a.git(a.work, "rev-parse", "HEAD")
}

func (a agentClone) push(op, branch, old, commit string) (Receipt, error) {
	a.t.Helper()
	if err := a.m.opts.Git.Fetch(a.t.Context(), a.server, a.work, commit); err != nil {
		a.t.Fatal(err)
	}
	return a.m.Push(a.t.Context(), a.c, PushInput{Target: a.tg.ID, OperationID: op, Ref: "refs/heads/olivares/" + branch, ExpectedOld: old,
		Commit: commit, Tree: a.git(a.work, "rev-parse", commit+"^{tree}")})
}

// atRemote is the commit a branch of the receiving repository names, "" for none.
func (a agentClone) atRemote(branch string) string {
	a.t.Helper()
	return a.git(a.remote, "for-each-ref", "--format=%(objectname)", "refs/heads/olivares/"+branch)
}

func sampleKey() string { return "AK" + "IA" + "QX7RZT2MLKPV4WNB" }

// A push sends the history, so a credential that one commit adds and the next removes would
// leave with it, and anyone who reads the branch could take it out of the history.
func TestPushRefusesACredentialInAnEarlierCommit(t *testing.T) {
	a := newAgentClone(t)
	start := a.git(a.work, "rev-parse", "HEAD")
	leak := a.commit("key = " + sampleKey() + "\n")
	last := a.commit("")

	_, err := a.push("op-1", "feature", "", last)
	var refused *Error
	if !errors.As(err, &refused) || refused.Code != "secret_detected" || refused.Path != "config/app.env" || refused.Commit != leak {
		t.Fatalf("push = %+v %v, want it refused for config/app.env of commit %s", refused, err, leak)
	}
	if got := a.atRemote("feature"); got != "" {
		t.Fatalf("the refused push reached the remote: %s", got)
	}
	// Amending the last commit would not help, so the answer names the one to rewrite.
	answer := httptest.NewRecorder()
	writeErr(answer, err)
	for _, want := range []string{`"commit":"` + leak + `"`, "config/app.env of commit " + leak[:12], "git rebase -i " + leak[:12] + "~1", "git rebase -i --root"} {
		if !strings.Contains(answer.Body.String(), want) {
			t.Errorf("answer %s, want %q", answer.Body.String(), want)
		}
	}
	if body := answer.Body.String(); strings.Contains(body, "--amend") || strings.Contains(body, sampleKey()) {
		t.Errorf("answer %s", body)
	}

	// The same work with that commit rewritten goes out.
	a.git(a.work, "reset", "-q", "--hard", start)
	clean := a.commit("key = ${APP_KEY}\n")
	if r, err := a.push("op-2", "feature", "", clean); err != nil || r.Intent.State != StateApplied || a.atRemote("feature") != clean {
		t.Fatalf("push of the rewritten commit = %s %v", r.Intent.State, err)
	}
}

// What the remote has is not sent again: a credential that is there already refuses nothing.
func TestPushLeavesOutWhatTheRemoteHas(t *testing.T) {
	t.Run("the branch's own commits", func(t *testing.T) {
		a := newAgentClone(t)
		leak := a.commit("key = " + sampleKey() + "\n")
		a.git(a.work, "push", "-q", "origin", leak+":refs/heads/olivares/feature")
		last := a.commit("")
		if r, err := a.push("op-2", "feature", leak, last); err != nil || r.Intent.State != StateApplied {
			t.Fatalf("the next push = %s %v", r.Intent.State, err)
		}
		// A new branch from it carries no more than its own commits either.
		more := a.commit("key = ${APP_KEY}\n")
		if r, err := a.push("op-3", "second", "", more); err != nil || r.Intent.State != StateApplied {
			t.Fatalf("a branch on top = %s %v", r.Intent.State, err)
		}
	})
	t.Run("the main branch, merged into the work", func(t *testing.T) {
		a := newAgentClone(t)
		start := a.git(a.work, "rev-parse", "HEAD")
		published := a.commit("key = " + sampleKey() + "\n")
		a.git(a.work, "push", "-q", "origin", published+":refs/heads/main")
		a.git(a.work, "checkout", "-q", "-B", "feature", start)
		if err := os.WriteFile(filepath.Join(a.work, "b.txt"), []byte("work\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		a.git(a.work, "add", "-A")
		a.git(a.work, "commit", "-q", "-m", "work")
		a.git(a.work, "merge", "-q", "--no-edit", published)
		merge := a.git(a.work, "rev-parse", "HEAD")
		if r, err := a.push("op-1", "feature", "", merge); err != nil || r.Intent.State != StateApplied {
			t.Fatalf("push of the merge = %s %v", r.Intent.State, err)
		}
	})
	// The remote's main went on to a commit this server never got, so it cannot tell that the
	// remote has the one with the credential. The answer says so, and an updated branch goes out.
	t.Run("the main branch, which went on", func(t *testing.T) {
		a := newAgentClone(t)
		published := a.commit("key = " + sampleKey() + "\n")
		main := a.commit("key = ${APP_KEY}\n")
		a.git(a.work, "push", "-q", "origin", main+":refs/heads/main")
		a.git(a.work, "checkout", "-q", "-B", "feature", published)
		if err := os.WriteFile(filepath.Join(a.work, "b.txt"), []byte("work\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		a.git(a.work, "add", "-A")
		a.git(a.work, "commit", "-q", "-m", "work")
		_, err := a.push("op-1", "feature", "", a.git(a.work, "rev-parse", "HEAD"))
		var refused *Error
		if !errors.As(err, &refused) || refused.Code != "secret_detected" || refused.Commit != published {
			t.Fatalf("push behind main = %+v %v", refused, err)
		}
		if !strings.Contains(refused.message, "If the remote has that commit already, leave it as it is") || strings.Contains(refused.message, "does not have") {
			t.Errorf("the refusal says %q", refused.message)
		}
		a.git(a.work, "merge", "-q", "--no-edit", main)
		if r, err := a.push("op-2", "feature", "", a.git(a.work, "rev-parse", "HEAD")); err != nil || r.Intent.State != StateApplied {
			t.Fatalf("push of the updated branch = %s %v", r.Intent.State, err)
		}
	})
}
