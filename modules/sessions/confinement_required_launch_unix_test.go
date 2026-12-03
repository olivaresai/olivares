// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestALaunchThatMustBeConfinedAndCannotBeIsNeverStarted: the runner refuses a launch that
// requires confinement and carries no confinement policy (502, with what to enable), and the
// program never runs: the file it would have written does not exist. The same launch without
// the requirement runs, so the refusal is the requirement's (row 5 of the engine-process issue).
func TestALaunchThatMustBeConfinedAndCannotBeIsNeverStarted(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "ran")
	spec := LaunchSpec{Program: "/bin/sh", Args: []string{"-c", "echo ran > " + marker}, Dir: dir, WaitDelay: time.Second, ConfinementRequired: true}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	proc, err := NewProcRunner().Launch(ctx, spec)
	var refused *runErr
	if err == nil || !errors.As(err, &refused) || refused.status != http.StatusBadGateway {
		if proc != nil {
			_, _ = proc.Wait()
		}
		t.Fatalf("a required-confinement launch with no policy = %v, want 502 refused", err)
	}
	if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("the refused program ran: %v", statErr)
	}

	spec.ConfinementRequired = false
	proc, err = NewProcRunner().Launch(ctx, spec)
	if err != nil {
		t.Fatalf("the same launch without the requirement: %v", err)
	}
	for range proc.Output() {
	}
	if code, werr := proc.Wait(); code != 0 || werr != nil {
		t.Fatalf("the control exited %d, %v", code, werr)
	}
	if _, statErr := os.Stat(marker); statErr != nil {
		t.Fatalf("the control did not run: %v", statErr)
	}
}
