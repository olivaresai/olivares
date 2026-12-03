// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A launch whose request was already canceled starts nothing: no process, no confinement
// stage, and the request's own cancellation as the answer. Before, the runner built the
// whole confined start of a request that had ended, and a setup canceled by its request
// paid that start before it could say so.
func TestALaunchOfACancelledRequestStartsNothing(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "started")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	proc, err := NewProcRunner().Launch(ctx, LaunchSpec{
		Program: writeOwnedChild(t, "touch "+marker+"\nsleep 30\n"), Dir: dir, WaitDelay: time.Second, Env: raceGuardEnv,
	})
	if proc != nil {
		stopCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
		_ = proc.Stop(stopCtx)
		stop()
		t.Fatal("a canceled request's launch returned a process")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Launch = %v, want the request's cancellation", err)
	}
	time.Sleep(200 * time.Millisecond)
	if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("the child ran for a canceled request (marker: %v)", statErr)
	}
}
