// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/runtime"
)

// The claims prune runs on the scheduler on its own, on the active writer only, and a
// failure waits for the next tick without failing it. What a prune removes is held by
// core/auth's TestExpiredClaimsLeaveStorageWithNoSignInAndNoView.
func TestTheSSOClaimsPruneRunsOnTheActiveWriterOnly(t *testing.T) {
	var buf bytes.Buffer
	calls, active := 0, false
	var fail error
	l := &ssoClaimsPruneLoop{
		prune:  func(context.Context) (int, error) { calls++; return 2, fail },
		active: func() bool { return active },
		log:    slog.New(slog.NewTextHandler(&buf, nil)),
	}
	if err := l.runOnce(context.Background()); err != nil || calls != 0 {
		t.Fatalf("standby tick = %v, %d prunes; want none", err, calls)
	}
	active = true
	if err := l.runOnce(context.Background()); err != nil || calls != 1 {
		t.Fatalf("active tick = %v, %d prunes; want one", err, calls)
	}
	if !strings.Contains(buf.String(), "entries=2") {
		t.Fatalf("log = %q; want the count of entries removed", buf.String())
	}
	fail = errors.New("store unavailable")
	if err := l.runOnce(context.Background()); err != nil || calls != 2 {
		t.Fatalf("failing tick = %v, %d prunes; want the error logged, not returned", err, calls)
	}
	if !strings.Contains(buf.String(), "level=WARN") {
		t.Fatalf("log = %q; want a warning for the failed prune", buf.String())
	}

	rt := runtime.New(runtime.Options{Logger: slog.New(slog.NewTextHandler(&buf, nil))})
	if err := l.register(rt); err != nil {
		t.Fatalf("register: %v", err)
	}
	if names := rt.JobNames(); !slices.Contains(names, ssoClaimsPruneJobName) {
		t.Fatalf("scheduled jobs = %v; want %s among them", names, ssoClaimsPruneJobName)
	}
	if newSSOClaimsPruneLoop(nil, nil, l.log) != nil {
		t.Fatal("an engine without a federation service scheduled a prune")
	}
}

// The claims of the last sign-ins are removed past 24 hours by a job of the runtime's own
// periodic scheduler, on the active writer only, often enough that nothing is stored much
// longer than a day. A failed pass is logged and the next tick tries again.
func TestTheClaimsPruneJobRunsOnTheActiveWriterOnly(t *testing.T) {
	ctx := context.Background()
	calls, active, fail := 0, false, false
	job := &ssoClaimsPruneLoop{
		prune: func(context.Context) (int, error) {
			calls++
			if fail {
				return 0, errors.New("fixture: the settings document cannot be read")
			}
			return 0, nil
		},
		active: func() bool { return active },
		log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	if err := job.runOnce(ctx); err != nil || calls != 0 {
		t.Fatalf("a standby pruned (%d calls, %v)", calls, err)
	}
	active = true
	if err := job.runOnce(ctx); err != nil || calls != 1 {
		t.Fatalf("the active writer did not prune once (%d calls, %v)", calls, err)
	}
	fail = true
	if err := job.runOnce(ctx); err != nil || calls != 2 {
		t.Fatalf("a failed pass stopped the job (%d calls, %v)", calls, err)
	}
	if ssoClaimsPruneInterval <= 0 || ssoClaimsPruneInterval > 5*time.Minute {
		t.Fatalf("the job runs every %s; claims would be stored more than 24 h and 5 min", ssoClaimsPruneInterval)
	}
}
