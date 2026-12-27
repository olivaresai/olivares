// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package executor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"time"
)

// cmdRunner runs an external command in a working directory with an EXPLICIT
// environment (no inherited ambient secrets) and returns its stdout, exit code, and
// a non-nil error ONLY when the command could not be executed or did not finish
// (binary missing, limit reached, context canceled, killed by a signal). A non-zero
// exit (including OpenTofu's -detailed-exitcode value 2 for "diff present") is
// reported via exitCode with a nil error, so the caller can branch on the code. It is
// an interface so tests inject a deterministic fake without a real tofu/git binary.
type cmdRunner interface {
	run(ctx context.Context, dir string, env []string, name string, args ...string) (stdout []byte, exitCode int, err error)
}

// outputWait bounds the wait for a command that has ended while a process it left behind
// still holds its output.
const outputWait = 5 * time.Second

// execRunner is the production cmdRunner over os/exec.
type execRunner struct {
	// timeout bounds a single invocation (0 => no extra timeout beyond ctx).
	timeout time.Duration
}

// run executes name+args in dir with env, capturing stdout. stderr is discarded: nothing
// reads it, and a git that is stopped on a connection that hangs leaves its transport
// holding it. A non-zero exit returns the code with a nil error.
func (r *execRunner) run(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, int, error) {
	if r.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, name, args...) // #nosec G204 -- name/args are internal executor inputs, not request data
	cmd.Dir = dir
	cmd.Env = env
	cmd.WaitDelay = outputWait
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil, errors.Is(err, exec.ErrWaitDelay):
		// ErrWaitDelay: the command itself ended well.
		return stdout.Bytes(), 0, nil
	case errors.As(err, &ee) && ee.ExitCode() >= 0:
		// The command ran and exited non-zero (e.g. tofu -detailed-exitcode == 2).
		return stdout.Bytes(), ee.ExitCode(), nil
	case ctx.Err() != nil:
		return stdout.Bytes(), -1, fmt.Errorf("executor: %s did not complete: %w", name, scrubTransportErr(ctx.Err()))
	case ee != nil:
		return stdout.Bytes(), -1, fmt.Errorf("executor: %s did not complete: %w", name, ee)
	default:
		return stdout.Bytes(), -1, fmt.Errorf("executor: cannot execute %s (not found or not permitted)", name)
	}
}

// commandFailed names a step that failed and why: the command's own exit code, or what
// kept the command from running or finishing.
func commandFailed(step string, code int, err error) error {
	if err != nil {
		return fmt.Errorf("executor: %s failed: %w", step, err)
	}
	return fmt.Errorf("executor: %s failed (exit %d)", step, code)
}
