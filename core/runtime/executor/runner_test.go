// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package executor

import (
	"context"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A command that its limit stopped did not exit by itself, and the caller is told so.
func TestExecRunnerReportsItsLimit(t *testing.T) {
	t.Parallel()
	r := &execRunner{timeout: 100 * time.Millisecond}
	_, code, err := r.run(context.Background(), "", nil, "/bin/sh", "-c", "exec sleep 60")
	if code != -1 || err == nil || !strings.Contains(err.Error(), "did not complete: timeout") {
		t.Fatalf("code=%d err=%v, want -1 and the timeout", code, err)
	}
}

// A process that the command leaves behind can hold its output. The runner answers with
// the command's own result and does not wait for that process.
func TestExecRunnerDoesNotWaitForALeftoverProcess(t *testing.T) {
	t.Parallel()
	const life = time.Minute
	for _, want := range []int{0, 2} {
		t.Run("exit "+strconv.Itoa(want), func(t *testing.T) {
			t.Parallel()
			start := time.Now()
			out, code, err := (&execRunner{}).run(context.Background(), "", nil, "/bin/sh", "-c",
				"sleep 60 & echo $!; exit "+strconv.Itoa(want))
			waited := time.Since(start)
			if err != nil || code != want {
				t.Errorf("code=%d err=%v, want the command's own code %d", code, err, want)
			}
			pid, perr := strconv.Atoi(strings.TrimSpace(string(out)))
			if perr != nil {
				t.Fatalf("stdout=%q, want the id of the process left behind", out)
			}
			if waited >= life {
				t.Fatalf("the runner waited %s for the process left behind", waited)
			}
			if p, ferr := os.FindProcess(pid); ferr == nil {
				_ = p.Kill()
			}
		})
	}
}

// The real git leaves its HTTP transport running when it is stopped on a server that
// accepts the connection and never answers. The apply must end all the same, and say why.
func TestGitOpsPushEndsOnAServerThatNeverAnswers(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // the person's own Git settings stay out
	srv, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Close() }()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	hangUp := make(chan struct{})
	go func() {
		conn, aerr := srv.Accept()
		stop() // the push is under way
		if aerr == nil {
			<-hangUp
			_ = conn.Close()
		}
	}()

	gb, d, dir := gitopsNewBackend(t, &gitopsFakeRunner{})
	gb.runner = &execRunner{}
	for _, args := range [][]string{
		{"init", "-q"},
		{"remote", "add", "origin", "http://" + srv.Addr().String() + "/deploy.git"},
	} {
		if out, gerr := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); gerr != nil {
			t.Fatalf("git %v: %v: %s", args, gerr, out)
		}
	}
	p, err := gb.Plan(ctx, d, mockCred())
	if err != nil {
		t.Fatal(err)
	}
	defer p.Cleanup()
	done := make(chan error, 1)
	go func() {
		_, aerr := gb.Apply(ctx, p, mockCred())
		done <- aerr
	}()
	select {
	case err = <-done:
		close(hangUp)
	case <-time.After(time.Minute):
		close(hangUp)
		<-done
		t.Fatal("the apply waited for a push that had been stopped")
	}
	if err == nil || err.Error() != "executor: gitops push failed: executor: git did not complete: canceled" {
		t.Fatalf("apply err = %v, want the push and why it ended", err)
	}
}

// An apply that the command itself refused names its exit code and nothing else.
func TestTofuApplyFailureNamesTheExitCode(t *testing.T) {
	tb, _ := newTofuFor(t, tofuWorkspace(t, "s3"), &fakeRunner{applyExit: 1})
	own := tofuClaim{workspace: "s3", owner: "org-a", tenant: "org-a"}
	_, err := tb.Apply(context.Background(), Plan{Handle: "tfplan", payload: own}, mockCred())
	if err == nil || err.Error() != "executor: tofu apply failed (exit 1)" {
		t.Fatalf("apply err = %v", err)
	}
}
