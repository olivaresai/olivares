// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sandboxrt

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// hangs is a runsc of which one subcommand never answers. The real runner stops it.
type hangs struct {
	execRunner
	verb string
}

func (h hangs) run(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, []byte, int, error) {
	switch {
	case hasArg(args, h.verb):
		return h.execRunner.run(ctx, dir, env, "/bin/sh", "-c", "exec sleep 60")
	case hasArg(args, "state"):
		return nil, nil, 1, nil // the instance is absent
	}
	return nil, nil, 0, nil
}

// An instance is destroyed only when runsc deleted it, and that is verified only when
// runsc answered that it is absent. A runsc that its limit stopped answered nothing.
func TestGVisorDestroyNeedsAnAnswerFromRunsc(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		hangs               string
		destroyed, verified bool
	}{
		{"nothing", true, true},
		{"delete", false, true},
		{"state", true, false},
	} {
		t.Run(tc.hangs+" hangs", func(t *testing.T) {
			t.Parallel()
			runner := hangs{execRunner{timeout: 100 * time.Millisecond}, tc.hangs}
			destroyed, verified := newGVisorBackendWith(GVisorConfig{}, runner).destroy("i-1")
			if destroyed != tc.destroyed || verified != tc.verified {
				t.Fatalf("destroyed=%v verified=%v, want %v and %v", destroyed, verified, tc.destroyed, tc.verified)
			}
		})
	}
}

// A process that the command leaves behind can hold its output. The runner answers with
// the command's own result and does not wait for that process.
func TestExecRunnerDoesNotWaitForALeftoverProcess(t *testing.T) {
	t.Parallel()
	start := time.Now()
	out, _, code, err := execRunner{}.run(context.Background(), "", nil, "/bin/sh", "-c", "sleep 60 & echo $!")
	waited := time.Since(start)
	if err != nil || code != 0 {
		t.Errorf("code=%d err=%v, want the command's own success", code, err)
	}
	pid, perr := strconv.Atoi(strings.TrimSpace(string(out)))
	if perr != nil {
		t.Fatalf("stdout=%q, want the id of the process left behind", out)
	}
	if waited >= time.Minute {
		t.Fatalf("the runner waited %s for the process left behind", waited)
	}
	if p, ferr := os.FindProcess(pid); ferr == nil {
		_ = p.Kill()
	}
}
