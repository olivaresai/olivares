// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package runtime

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/eventbus"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk/event"
	"github.com/olivaresai/olivares/sdk/model"
)

type stubCollectionSink struct {
	err     error
	emitted []model.Observation
}

func (s *stubCollectionSink) Emit(_ context.Context, obs model.Observation) error {
	s.emitted = append(s.emitted, obs)
	return s.err
}

type stubInventoryRecorder struct {
	startErr  error
	finishErr error
	finishes  []event.InventoryFinish
}

func (r *stubInventoryRecorder) BeginRun(context.Context, event.InventoryRun) error { return nil }
func (r *stubInventoryRecorder) StartCollection(context.Context, event.InventoryRun, model.InventoryCollectionStart) error {
	return r.startErr
}
func (r *stubInventoryRecorder) AdmitMember(context.Context, event.InventoryRun, string, event.InventoryMember) error {
	return nil
}
func (r *stubInventoryRecorder) FinishRun(_ context.Context, _ event.InventoryRun, fin event.InventoryFinish) error {
	r.finishes = append(r.finishes, fin)
	return r.finishErr
}

func testQuietRuntime() *Runtime {
	return &Runtime{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func TestDeliveryClassForModuleCoverage(t *testing.T) {
	t.Parallel()
	if got := deliveryClassForModule("unknown-module-name"); got != eventbus.ClassEnforcement {
		t.Errorf("deliveryClassForModule(unknown) = %v, want %v", got, eventbus.ClassEnforcement)
	}
}

func TestCollectionPassPersistenceFailureCoverage(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"commit unknown", store.ErrCommitOutcomeUnknown, "commit_outcome_unknown"},
		{"canceled", context.Canceled, "persistence_canceled"},
		{"deadline", context.DeadlineExceeded, "persistence_canceled"},
		{"unavailable", store.ErrStoreUnavailable, "persistence_unavailable"},
		{"generic", errors.New("boom"), "persistence_error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := &collectionPass{runtime: testQuietRuntime()}
			p.persistenceFailure(tc.err)
			if p.invalid != tc.want {
				t.Errorf("invalid = %q, want %q", p.invalid, tc.want)
			}
		})
	}
}

func TestCollectionPassEmitCompatibilityAndValidationCoverage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	rt := testQuietRuntime()

	// Closed pass refuses all emissions.
	closed := &collectionPass{runtime: rt, next: &stubCollectionSink{}, closed: true}
	if err := closed.Emit(ctx, model.EdgeObservation{}); !errors.Is(err, errCollectionProtocol) {
		t.Errorf("closed Emit = %v, want errCollectionProtocol", err)
	}

	// Nil pointer observations are rejected with protocol_error.
	for _, obs := range []model.Observation{
		(*model.InventoryCollectionStart)(nil),
		(*model.InventoryCollectionMember)(nil),
		(*model.InventoryCollectionReport)(nil),
	} {
		p := &collectionPass{runtime: rt, next: &stubCollectionSink{}}
		if err := p.Emit(ctx, obs); !errors.Is(err, errCollectionProtocol) || p.invalid != "protocol_error" {
			t.Errorf("nil observation Emit = (%v, invalid=%q), want errCollectionProtocol/protocol_error", err, p.invalid)
		}
	}

	// Compatibility mode (recorder == nil): Start/Report are no-ops, Member forwards Edge.
	sink := &stubCollectionSink{}
	compat := &collectionPass{runtime: rt, next: sink}
	if err := compat.Emit(ctx, model.InventoryCollectionStart{}); err != nil {
		t.Fatalf("compat Start: %v", err)
	}
	if !compat.warned {
		t.Error("compat Start should set warned=true")
	}
	if err := compat.Emit(ctx, model.InventoryCollectionReport{}); err != nil {
		t.Fatalf("compat Report: %v", err)
	}
	edge := model.EdgeObservation{OriginKind: "agent", OriginRef: "a1"}
	if err := compat.Emit(ctx, model.InventoryCollectionMember{Edge: edge}); err != nil {
		t.Fatalf("compat Member: %v", err)
	}
	if len(sink.emitted) != 1 {
		t.Fatalf("compat Member emitted %d observations, want 1", len(sink.emitted))
	}
	// finish with nil recorder is a clean no-op.
	compat.finish(ctx, nil)
	if !compat.closed {
		t.Error("finish should mark pass closed")
	}

	// Ordinary emit error records sink_error.
	errSink := &stubCollectionSink{err: errors.New("sink down")}
	pErr := &collectionPass{runtime: rt, next: errSink}
	if err := pErr.Emit(ctx, edge); err == nil || pErr.invalid != "sink_error" {
		t.Errorf("ordinary sink error = (%v, invalid=%q), want error/sink_error", err, pErr.invalid)
	}
}

func TestCollectionPassRecorderAndFinishCoverage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	rt := testQuietRuntime()
	now := time.Now().UTC()
	validScope := model.InventoryScope{
		Contract:  model.AzureInventoryContract,
		Family:    "azure.resource",
		Selectors: []string{"sub-1"},
	}

	// Valid Start + valid Complete Report + Finish preserves complete state.
	rec := &stubInventoryRecorder{}
	sink := &stubCollectionSink{}
	p := &collectionPass{runtime: rt, next: sink, recorder: rec}
	start := model.InventoryCollectionStart{Scope: validScope, ObservedAt: now}
	if err := p.Emit(ctx, &start); err != nil {
		t.Fatalf("valid Start: %v", err)
	}
	// Duplicate Start rejected.
	if err := p.Emit(ctx, start); !errors.Is(err, errCollectionProtocol) {
		t.Errorf("duplicate Start = %v, want errCollectionProtocol", err)
	}
	// Reset invalid to test valid report + finish path cleanly.
	p.invalid = ""
	rep := model.InventoryCollectionReport{
		State:          "complete",
		Reason:         "exhausted",
		RequestedScope: validScope.Fingerprint(),
		FulfilledScope: validScope.Fingerprint(),
		Count:          0,
		ObservedUntil:  now.Add(time.Second),
	}
	if err := p.Emit(ctx, &rep); err != nil {
		t.Fatalf("valid Report: %v", err)
	}
	p.finish(ctx, nil)
	if len(rec.finishes) != 1 || rec.finishes[0].Report.State != "complete" || rec.finishes[0].Report.Reason != "exhausted" {
		t.Fatalf("unexpected finish: %+v", rec.finishes)
	}

	// Missing report + gatherErr + canceled context downgrades to partial/canceled.
	rec2 := &stubInventoryRecorder{}
	p2 := &collectionPass{runtime: rt, next: &stubCollectionSink{}, recorder: rec2}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	p2.finish(cctx, errors.New("gather failed"))
	if len(rec2.finishes) != 1 || rec2.finishes[0].Report.State != "partial" || rec2.finishes[0].Report.Reason != "canceled" {
		t.Fatalf("canceled finish = %+v, want partial/canceled", rec2.finishes)
	}

	// Out-of-scope member falls back to ordinary emit and sets protocol_error.
	rec3 := &stubInventoryRecorder{}
	sink3 := &stubCollectionSink{}
	p3 := &collectionPass{runtime: rt, next: sink3, recorder: rec3}
	if err := p3.Emit(ctx, model.InventoryCollectionStart{Scope: validScope, ObservedAt: now}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := p3.Emit(ctx, model.InventoryCollectionMember{Edge: model.EdgeObservation{OriginRef: "other"}}); err != nil {
		t.Fatalf("out-of-scope Member should still emit ordinary edge: %v", err)
	}
	if p3.invalid != "protocol_error" || len(sink3.emitted) != 1 {
		t.Errorf("out-of-scope Member state: invalid=%q emitted=%d", p3.invalid, len(sink3.emitted))
	}

	// StartCollection persistence error fails with errCollectionProtocol.
	rec4 := &stubInventoryRecorder{startErr: store.ErrStoreUnavailable}
	p4 := &collectionPass{runtime: rt, next: &stubCollectionSink{}, recorder: rec4}
	if err := p4.Emit(ctx, model.InventoryCollectionStart{Scope: validScope, ObservedAt: now}); !errors.Is(err, errCollectionProtocol) || p4.invalid != "persistence_unavailable" {
		t.Errorf("StartCollection error = (%v, invalid=%q)", err, p4.invalid)
	}
}
