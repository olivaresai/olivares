// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// TestRemovingAPersonStopsTheirRunningSessions (, owner decision): the removal's
// retirement step stops the removed person's running session itself, through the owner
// sweep's own stop: gracefully, recorded as stopped with «Access ended for …» in the ledger,
// and without waiting for it. While its process is not collected the run holds the
// retirement, so the record cannot read retired while it runs; once it is, the next pass no
// longer lists it. The session's folder stays on disk for an administrator to hand off, and a
// colleague's session keeps running. The owner sweep is not what stops it here: its owner
// passes are off in this harness.
func TestRemovingAPersonStopsTheirRunningSessions(t *testing.T) {
	fr := &fakeRunner{}
	m, st, tenant, _ := newRuntimeHarness(t, WithRunner(fr), WithCredentialSource(staticCred()))
	ctx := t.Context()
	req, colleague := accountRetirementRequest(t, st, tenant)
	start := func(person model.ID) (runDTO, *fakeProc) {
		t.Helper()
		dto, err := createProfiledTestRun(t, m, ctx, tenant, CreateRunParams{Transport: TransportStreamJSON, Isolation: IsolationNative, Actor: "user:" + person.String(), ActorKind: "user"})
		if err != nil {
			t.Fatal(err)
		}
		// The person who launched it, as a signed-in launch records it.
		accountRetirementSet(t, st, tenant, runKind, colRunRef, dto.RunRef, colRunLauncherUserID, person.String())
		return dto, fr.lastProc()
	}
	theirs, theirProc := start(req.User)
	other, otherProc := start(colleague)
	view, err := m.getRun(ctx, tenant, theirs.RunRef)
	if err != nil || view.WorkspacePath == "" {
		t.Fatalf("the removed person's session has no folder: %+v, %v", view, err)
	}
	folder := view.WorkspacePath
	rowID := func(ref string) string {
		t.Helper()
		rec, err := m.loadRun(ctx, tenant, ref)
		if err != nil {
			t.Fatal(err)
		}
		return string(runKind) + ":" + rec.String(model.ColID)
	}
	theirRow, otherRow := rowID(theirs.RunRef), rowID(other.RunRef)
	// The owner check the composition binds, as a removed person's runs answer it.
	m.SessionAccessCheck = func(_ context.Context, _ model.TenantID, runRef string) (auth.SessionScope, string, error) {
		if runRef == theirs.RunRef {
			return auth.SessionScope{}, "Ivan", fmt.Errorf("removed from the organization: %w", auth.ErrSessionAccessEnded)
		}
		return auth.SessionScope{}, "", nil
	}

	got, err := m.RetirementStep().RetireUser(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if lr, ok := m.rt.getLive(tenant, theirs.RunRef); ok {
		lr.mu.Lock()
		requested, reason := lr.stopRequested, lr.stopReason
		lr.mu.Unlock()
		if !requested || reason != "Access ended for Ivan" {
			t.Errorf("when the step returns the session's stop = %t %q, want requested with «Access ended for Ivan»", requested, reason)
		}
	}
	if !slices.Contains(got.Blocking, theirRow) {
		t.Errorf("the removed person's running session does not hold the retirement: %+v", got)
	}
	if slices.Contains(got.Blocking, otherRow) {
		t.Errorf("a colleague's session holds this removal: %+v", got)
	}
	waitFor(t, "the removed person's session process stopped", func() bool {
		select {
		case <-theirProc.stopped:
			return true
		default:
			return false
		}
	})
	waitFor(t, "the removed person's session recorded as stopped", func() bool {
		view, err := m.getRun(ctx, tenant, theirs.RunRef)
		return err == nil && view.ProcessState == "stopped" && view.Reason == "Access ended for Ivan"
	})
	if !slices.ContainsFunc(listRunEvents(t, st, tenant, theirs.RunRef), func(ev runEventDTO) bool { return ev.Event == "stopped" }) {
		t.Error("the ledger has no stopped event for the removed person's session")
	}
	if info, err := os.Stat(folder); err != nil || !info.IsDir() {
		t.Errorf("the removed person's session folder %s went with the stop: %v", folder, err)
	}
	select {
	case <-otherProc.stopped:
		t.Error("a colleague's session was stopped by this removal")
	default:
	}
	if view, err := m.getRun(ctx, tenant, other.RunRef); err != nil || view.ProcessState != "running" {
		t.Errorf("a colleague's session = %+v, %v; want running", view, err)
	}

	// Its process collected, the next pass no longer lists the session.
	waitFor(t, "a later pass that no longer lists the stopped session", func() bool {
		again, err := m.RetirementStep().RetireUser(ctx, req)
		return err == nil && !slices.Contains(again.Blocking, theirRow)
	})
}
