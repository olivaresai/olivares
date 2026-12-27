// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sandboxrt

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// cmdRunner runs an external command (runsc / firecracker / jailer) in a working
// directory with an EXPLICIT environment (no inherited ambient secrets) and
// returns its stdout, stderr, exit code, and a non-nil error ONLY when the command
// could not be executed or did not finish (binary missing, limit reached, context
// canceled, killed by a signal). A non-zero exit is reported via exitCode with a
// nil error so the caller can branch on the code.
//
// It is an interface so the backends are TESTABLE without the real isolation
// binaries: a test injects a deterministic fake (mirroring executor's cmdRunner
// pattern), exercising the full spec-build → run → destroy → verify orchestration
// while the real runsc/firecracker spawn stays an operator-provisioned,
// preflight-gated production path.
type cmdRunner interface {
	run(ctx context.Context, dir string, env []string, name string, args ...string) (stdout, stderr []byte, exitCode int, err error)
	// look reports whether a binary is resolvable on PATH (for Preflight). It
	// returns the resolved path or an error when the binary is absent.
	look(name string) (string, error)
}

// outputWait bounds the wait for a command that has ended while a process it left behind
// still holds its output.
const outputWait = 5 * time.Second

// execRunner is the production cmdRunner over os/exec.
type execRunner struct {
	// timeout bounds a single invocation (0 ⇒ no extra timeout beyond ctx).
	timeout time.Duration
}

// run executes name+args in dir with env, capturing stdout and stderr. A non-zero exit
// returns the code with a nil error; a command that could not be executed or did not
// finish returns -1 + error.
func (r execRunner) run(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, []byte, int, error) {
	if r.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, name, args...) // #nosec G204 -- name/args are internal executor inputs, not request data; per-plugin runtime confinement is layered on top
	cmd.Dir = dir
	cmd.Env = env
	cmd.WaitDelay = outputWait
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil, errors.Is(err, exec.ErrWaitDelay):
		// ErrWaitDelay: the command itself ended well.
		return stdout.Bytes(), stderr.Bytes(), 0, nil
	case errors.As(err, &ee) && ee.ExitCode() >= 0:
		return stdout.Bytes(), stderr.Bytes(), ee.ExitCode(), nil
	case ctx.Err() != nil:
		return stdout.Bytes(), stderr.Bytes(), -1, fmt.Errorf("sandboxrt: %s did not complete: %w", name, ctx.Err())
	case ee != nil:
		return stdout.Bytes(), stderr.Bytes(), -1, fmt.Errorf("sandboxrt: %s did not complete: %w", name, ee)
	default:
		return stdout.Bytes(), stderr.Bytes(), -1, fmt.Errorf("sandboxrt: cannot execute %s (not found or not permitted)", name)
	}
}

// lastLine is the last line of what a program wrote.
func lastLine(out []byte) []byte {
	out = bytes.TrimSpace(out)
	return out[bytes.LastIndexByte(out, '\n')+1:]
}

// said is what a program that failed said last, for the run's error: ": " and that line, cut
// short, or "" when it wrote nothing.
func said(stderr []byte) string {
	line := lastLine(stderr)
	if len(line) == 0 {
		return ""
	}
	return ": " + strings.ToValidUTF8(string(line[:min(len(line), 300)]), "")
}

// look resolves a binary on PATH.
func (execRunner) look(name string) (string, error) { return exec.LookPath(name) }
