// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type failingFrameWriter struct {
	httptest.ResponseRecorder
	err error
}

func (w *failingFrameWriter) Write([]byte) (int, error) {
	return 0, w.err
}

func (w *failingFrameWriter) WriteString(string) (int, error) {
	return 0, w.err
}

func TestContextPrincipalActorAndRequestID_Coverage(t *testing.T) {
	base := context.Background()

	if _, ok := principalFrom(base); ok {
		t.Fatal("expected no principal on empty context")
	}
	if _, ok := principalFrom(withPrincipal(base, auth.Principal{})); ok {
		t.Fatal("expected zero principal (empty Kind) to report absent")
	}

	p := auth.ScopedPrincipal(model.NewID(), "alice", model.NewTenantID(), auth.RoleEditor)
	ctx := withPrincipal(base, p)
	gotP, ok := principalFrom(ctx)
	if !ok || gotP.CredID != p.CredID {
		t.Fatalf("principalFrom() = (%+v, %v), want cred %q", gotP, ok, p.CredID)
	}

	if actorHolderFrom(base) != nil {
		t.Fatal("expected nil actorHolder on empty context")
	}
	ctx, holder := withActorHolder(ctx)
	if holder.actor != "anonymous" || actorHolderFrom(ctx) != holder {
		t.Fatalf("unexpected actorHolder: %+v", holder)
	}
	holder.actor = "user:alice"
	if actorHolderFrom(ctx).actor != "user:alice" {
		t.Fatalf("actor mutation not visible through context")
	}

	if requestID(base) != "" {
		t.Fatalf("requestID(empty) = %q, want empty", requestID(base))
	}
	ctx = withRequestID(ctx, "req-999")
	if got := requestID(ctx); got != "req-999" {
		t.Fatalf("requestID() = %q, want req-999", got)
	}
}

func TestModuleRequestBoundaryAndDetach_Coverage(t *testing.T) {
	t1 := model.NewTenantID()
	t2 := model.NewTenantID()
	ws := model.NewID()
	userID := model.NewID()
	credID := model.NewID()

	// Unconfined principal returns context unchanged.
	unconfined := auth.ScopedPrincipal(credID, "free", t1, auth.RoleAdmin)
	base := withRequestID(context.Background(), "req-detach")
	if got := withModuleRequestBoundary(base, t1, unconfined); got != base {
		t.Fatal("unconfined principal should return context unchanged")
	}

	// Confined human user records workspace and owner.
	confinedUser := auth.ConfinedScopedPrincipal(credID, "dept-user", t1, auth.RoleEditor, ws)
	confinedUser.Kind = auth.KindUser
	confinedUser.UserID = userID

	ctx := withModuleRequestBoundary(base, t1, confinedUser)
	b, ok := moduleBoundaryFrom(ctx, t1)
	if !ok {
		t.Fatal("expected module boundary for t1")
	}
	if b.workspace != ws || b.owner != userID || b.who.User != userID {
		t.Fatalf("unexpected boundary: %+v", b)
	}

	// Different tenant must not match the boundary.
	if _, ok := moduleBoundaryFrom(ctx, t2); ok {
		t.Fatal("boundary for t1 must not apply to t2")
	}

	// Confined token principal does not set human owner.
	confinedTok := auth.ConfinedScopedPrincipal(credID, "dept-tok", t1, auth.RoleEditor, ws)
	tokCtx := withModuleRequestBoundary(base, t1, confinedTok)
	tb, ok := moduleBoundaryFrom(tokCtx, t1)
	if !ok || !tb.owner.IsZero() {
		t.Fatalf("expected zero owner for token boundary, got %+v (ok=%v)", tb, ok)
	}

	// DetachRequestContext strips principal, actor, and boundary while preserving request id.
	var nilCtx context.Context
	if DetachRequestContext(nilCtx) != nil {
		t.Fatal("DetachRequestContext(nil) must return nil")
	}
	fullCtx, _ := withActorHolder(withPrincipal(ctx, confinedUser))
	detached := DetachRequestContext(fullCtx)
	if _, ok := principalFrom(detached); ok {
		t.Fatal("principal should be stripped after DetachRequestContext")
	}
	if actorHolderFrom(detached) != nil {
		t.Fatal("actorHolder should be stripped after DetachRequestContext")
	}
	if _, ok := moduleBoundaryFrom(detached, t1); ok {
		t.Fatal("module boundary should be stripped after DetachRequestContext")
	}
	if got := requestID(detached); got != "req-detach" {
		t.Fatalf("requestID after detach = %q, want req-detach", got)
	}
}

func TestWithAdmittedRowAndLaunchRecords_Coverage(t *testing.T) {
	base := context.Background()
	id1 := model.NewID()
	id2 := model.NewID()
	ws := model.NewID()

	kindAgent := model.Kind("core.agent")
	kindSession := model.Kind("core.session")

	// Zero id is a no-op.
	if got := WithAdmittedRow(base, kindAgent, ""); got != base {
		t.Fatal("zero id should return context unchanged")
	}

	// Appending admitted rows does not mutate the parent context's map.
	ctx1 := WithAdmittedRow(base, kindAgent, id1)
	ctx2 := WithAdmittedRow(ctx1, kindAgent, id2)

	launch := store.LaunchRecords{
		Rows:      map[model.Kind][]model.ID{kindSession: {id1}},
		Workspace: ws,
	}
	ctx2 = WithLaunchRecords(ctx2, launch)

	boundary := moduleRequestBoundary{tenant: model.NewTenantID(), workspace: ws}
	r1 := boundary.confinedReads(ctx1)
	if len(r1.Admitted[kindAgent]) != 1 || r1.Admitted[kindAgent][0] != id1 {
		t.Fatalf("ctx1 admitted = %+v, want [%s]", r1.Admitted, id1)
	}
	r2 := boundary.confinedReads(ctx2)
	if len(r2.Admitted[kindAgent]) != 2 || r2.Admitted[kindAgent][1] != id2 {
		t.Fatalf("ctx2 admitted = %+v, want [%s, %s]", r2.Admitted, id1, id2)
	}
	if r2.Launch.Workspace != ws || len(r2.Launch.Rows[kindSession]) != 1 {
		t.Fatalf("ctx2 launch records = %+v", r2.Launch)
	}
}

func TestWriteFrame_Coverage(t *testing.T) {
	t.Run("writes and flushes frame", func(t *testing.T) {
		rec := httptest.NewRecorder()
		rc := http.NewResponseController(rec)
		if err := writeFrame(rc, rec, "data: hello\n\n"); err != nil {
			t.Fatalf("writeFrame error: %v", err)
		}
		if rec.Body.String() != "data: hello\n\n" {
			t.Fatalf("body = %q, want %q", rec.Body.String(), "data: hello\n\n")
		}
		if !rec.Flushed {
			t.Fatal("expected ResponseWriter to be flushed")
		}
	})

	t.Run("propagates write error", func(t *testing.T) {
		boom := errors.New("broken pipe")
		fw := &failingFrameWriter{ResponseRecorder: *httptest.NewRecorder(), err: boom}
		rc := http.NewResponseController(fw)
		if err := writeFrame(rc, fw, "data: x\n\n"); !errors.Is(err, boom) {
			t.Fatalf("err = %v, want %v", err, boom)
		}
	})
}

func TestStreamRecorderTypesAndAgentPlacementErrors_Coverage(t *testing.T) {
	if !(StreamReservationID("")).IsZero() {
		t.Fatal("empty StreamReservationID should be zero")
	}
	if (StreamReservationID("res-1")).IsZero() {
		t.Fatal("non-empty StreamReservationID should not be zero")
	}

	dirCases := []struct {
		dir  StreamDirection
		want string
	}{
		{StreamDirectionUnspecified, "unspecified"},
		{StreamDirectionInput, "input"},
		{StreamDirectionOutput, "output"},
		{StreamDirection(99), "unspecified"},
	}
	for _, tc := range dirCases {
		if got := tc.dir.String(); got != tc.want {
			t.Errorf("StreamDirection(%d).String() = %q, want %q", tc.dir, got, tc.want)
		}
	}

	// Agent placement error wrappers.
	if !errors.Is(errAgentPlacement, errForbidden) {
		t.Fatal("errAgentPlacement must unwrap to errForbidden")
	}
	if !strings.Contains(agentPlacementRefusal{}.ClientMessage(), string(agentPlacementPermission)) {
		t.Fatalf("agentPlacementRefusal message does not name %q", agentPlacementPermission)
	}
	moved := agentMovedMeanwhile{}
	if !errors.Is(moved, store.ErrConflict) {
		t.Fatal("agentMovedMeanwhile must unwrap to store.ErrConflict")
	}
	if moved.ClientMessage() != moved.Error() || moved.Error() == "" {
		t.Fatalf("unexpected agentMovedMeanwhile wording: %q", moved.Error())
	}
}
