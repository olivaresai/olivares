// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package runtime

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestWithinBoundP27(t *testing.T) {
	if err := withinBound(context.Background(), func() error { return nil }); err != nil {
		t.Fatalf("withinBound(nil) = %v, want nil", err)
	}

	sentinel := errors.New("stop failed")
	if err := withinBound(context.Background(), func() error { return sentinel }); !errors.Is(err, sentinel) {
		t.Fatalf("withinBound(err) = %v, want %v", err, sentinel)
	}

	panicErr := withinBound(context.Background(), func() error { panic("boom") })
	if panicErr == nil || !strings.Contains(panicErr.Error(), "panic: boom") {
		t.Fatalf("withinBound(panic) = %v, want panic error", panicErr)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	release := make(chan struct{})
	defer close(release)
	boundErr := withinBound(ctx, func() error {
		<-release
		return nil
	})
	if !errors.Is(boundErr, errStopBound) || !errors.Is(boundErr, context.Canceled) {
		t.Fatalf("withinBound(canceled) = %v, want errStopBound wrapping context.Canceled", boundErr)
	}
}

func TestRuntimeStatusHelpersP27(t *testing.T) {
	r := &Runtime{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	var st Status
	var err error

	r.setRunning(&st, &err)
	if st != StatusRunning || err != nil {
		t.Fatalf("after setRunning: st=%q err=%v", st, err)
	}

	pollErr := errors.New("transient poll error")
	r.recordErr(&err, pollErr)
	if st != StatusRunning || !errors.Is(err, pollErr) {
		t.Fatalf("after recordErr: st=%q err=%v", st, err)
	}

	r.markStoppedUnlessFailed(&st, &err)
	if st != StatusStopped || err != nil {
		t.Fatalf("after markStoppedUnlessFailed(running): st=%q err=%v", st, err)
	}

	r.fail(&st, &err, "source", "src-a", "open", errors.New("dial refused"))
	if st != StatusFailed || err == nil || !strings.Contains(err.Error(), "open: dial refused") {
		t.Fatalf("after fail: st=%q err=%v", st, err)
	}

	// Failed state is preserved by markStoppedUnlessFailed.
	r.markStoppedUnlessFailed(&st, &err)
	if st != StatusFailed || err == nil {
		t.Fatalf("markStoppedUnlessFailed overwrote failed state: st=%q err=%v", st, err)
	}

	r.setStopped(&st, &err)
	if st != StatusStopped || err != nil {
		t.Fatalf("after setStopped: st=%q err=%v", st, err)
	}
}

func TestSnapshotFindingP27(t *testing.T) {
	// Non-finding payload passes through with ok=false.
	if _, ok, err := snapshotFinding("not-a-finding"); ok || err != nil {
		t.Fatalf("snapshotFinding(string) = ok=%v err=%v, want false, nil", ok, err)
	}

	// Nil *FindingReport returns an error.
	var nilPtr *model.FindingReport
	if _, ok, err := snapshotFinding(nilPtr); !ok || err == nil {
		t.Fatalf("snapshotFinding(nil *FindingReport) = ok=%v err=%v, want true, non-nil", ok, err)
	}

	// Pointer snapshot deep-copies slices so post-snapshot caller mutation does not leak.
	orig := &model.FindingReport{
		Kind:     "guardrail.block",
		OWASPLLM: []string{"LLM01"},
		OWASPASI: []string{"ASI01"},
		ATLAS:    []string{"AML.T0001"},
	}
	snap, ok, err := snapshotFinding(orig)
	if !ok || err != nil {
		t.Fatalf("snapshotFinding(ptr) = ok=%v err=%v", ok, err)
	}
	orig.OWASPLLM[0] = "MUTATED"
	orig.OWASPASI[0] = "MUTATED"
	orig.ATLAS[0] = "MUTATED"
	if snap.OWASPLLM[0] != "LLM01" || snap.OWASPASI[0] != "ASI01" || snap.ATLAS[0] != "AML.T0001" {
		t.Fatalf("snapshotFinding leaked mutation: %+v", snap)
	}

	// Value snapshot works identically.
	valSnap, ok, err := snapshotFinding(model.FindingReport{Kind: "policy.hit", ATLAS: []string{"AML.T0002"}})
	if !ok || err != nil || valSnap.Kind != "policy.hit" || len(valSnap.ATLAS) != 1 {
		t.Fatalf("snapshotFinding(value) = %+v, ok=%v, err=%v", valSnap, ok, err)
	}
}

func TestCloneInventoryLabelsP27(t *testing.T) {
	if got := cloneInventoryLabels(nil); got != nil {
		t.Fatalf("cloneInventoryLabels(nil) = %v, want nil", got)
	}
	src := map[string]string{"env": "prod", "region": "eu-west-1"}
	cp := cloneInventoryLabels(src)
	if len(cp) != 2 || cp["env"] != "prod" || cp["region"] != "eu-west-1" {
		t.Fatalf("cloneInventoryLabels mismatch: %v", cp)
	}
	src["env"] = "staging"
	if cp["env"] != "prod" {
		t.Fatalf("cloneInventoryLabels shares backing map: %v", cp)
	}
}

func TestSourcesShareP27(t *testing.T) {
	noDeadline, cancel1 := sourcesShare(context.Background())
	defer cancel1()
	if _, ok := noDeadline.Deadline(); ok {
		t.Fatalf("sourcesShare(no deadline) unexpectedly set a deadline")
	}

	parent, cancelParent := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancelParent()
	parentDeadline, _ := parent.Deadline()
	child, cancel2 := sourcesShare(parent)
	defer cancel2()
	childDeadline, ok := child.Deadline()
	if !ok {
		t.Fatalf("sourcesShare(with deadline) missing deadline")
	}
	if !childDeadline.Before(parentDeadline) {
		t.Fatalf("child deadline %v not before parent deadline %v", childDeadline, parentDeadline)
	}
}
