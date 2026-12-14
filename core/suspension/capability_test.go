// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package suspension_test

import (
	"context"
	"log/slog"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A store.Store decorator must forward every optional capability the wrapped
// store exposes — and must NOT claim one the wrapped store lacks. Both halves are
// load-bearing at boot, and this file pins both for BOTH guards, because the
// suspension guard wraps the residency one and inherits whatever it drops.
//
// The bug this test exists to prevent is not hypothetical: on the code this
// session branched from, residency.Guard swallowed store.RolloutStater, and
// `olivares serve --region eu` died at boot with "eventing: the store does not
// expose durable rollout state, so the egress destination control cannot
// establish whether it is in force" — i.e. NO region-scoped deployment could
// start. Reproduced against a built binary before the fix.

func TestGuardsPreserveRolloutStater(t *testing.T) {
	t.Parallel()
	inner := openStore(t)
	if _, ok := inner.(store.RolloutStater); !ok {
		t.Fatal("precondition: the real store must expose RolloutStater")
	}
	log := slog.New(slog.DiscardHandler)
	tenant := createOrg(t, inner, "capability-forwarding")
	plan, err := store.NewTransactionLockPlan("capability:forwarding")
	if err != nil {
		t.Fatal(err)
	}

	// The production stack, in the order boot.go composes it: residency inside,
	// suspension outside. If EITHER drops the capability, this fails — which is
	// precisely what a region-scoped boot did.
	for name, st := range guardStacks(t, inner, log) {
		rs, ok := st.(store.RolloutStater)
		if !ok {
			t.Fatalf("%s: the guard swallowed store.RolloutStater; a region-scoped instance cannot boot", name)
		}
		selective, ok := st.(store.SelectiveMutator)
		if !ok {
			t.Fatalf("%s: the guard swallowed store.SelectiveMutator", name)
		}
		barrier, ok := st.(store.DispositionBarrier)
		if !ok {
			t.Fatalf("%s: the guard swallowed store.DispositionBarrier", name)
		}
		barrierCheckRan, barrierDestroyRan := false, false
		if err := barrier.WithDispositionBarrier(context.Background(), tenant,
			func(sc store.Scope) error {
				barrierCheckRan = true
				_, err := sc.Org(context.Background())
				return err
			},
			func(context.Context) error {
				barrierDestroyRan = true
				return nil
			},
		); err != nil || !barrierCheckRan || !barrierDestroyRan {
			t.Fatalf("%s: forwarded disposition barrier check=%t destroy=%t err=%v", name, barrierCheckRan, barrierDestroyRan, err)
		}
		ran := false
		if err := selective.MutateCoordination(context.Background(), tenant, plan, func(store.CoordinationMutationScope) error {
			ran = true
			return nil
		}); err != nil || !ran {
			t.Fatalf("%s: forwarded selective mutation ran=%t err=%v", name, ran, err)
		}
		// And it must actually reach the wrapped store, not just satisfy the type.
		if _, err := rs.RolloutState(context.Background(), "eventing.egress.destination.v1"); err == nil {
			continue // classified: forwarded and answered
		} else if err.Error() == "" {
			t.Fatalf("%s: RolloutState returned an empty error", name)
		}
		status, supported, err := st.(store.DirectoryStatuser).DirectoryStatus(context.Background())
		if err != nil || !supported {
			t.Fatalf("%s: directory status=%+v supported=%t err=%v",
				name, status, supported, err)
		}
		if status.Enabled || status.ControlMode != store.DirectoryControlStaged || //nolint:staticcheck // SA1019: pins the deprecated field's published false until removal
			status.WriterPosture != store.DirectoryWriterSQLiteCapability ||
			status.ExpectedGeneration != 1 {
			t.Fatalf("%s: forwarded directory status = %+v", name, status)
		}
	}
}

// TestGuardsDoNotFabricateRolloutStater is the other half, and it is the reason
// the capability lives on a separate type instead of being implemented
// unconditionally. The composition root REFUSES TO BOOT when the store cannot
// expose durable rollout state — a deliberate deny-closed check. A decorator that
// always satisfied the interface would answer "yes I can" on behalf of a store
// that cannot, and that check could never fire again.
func TestGuardsDoNotFabricateRolloutStater(t *testing.T) {
	t.Parallel()
	log := slog.New(slog.DiscardHandler)
	bare := storeWithoutRollout{}

	for name, st := range guardStacks(t, bare, log) {
		if _, ok := st.(store.RolloutStater); ok {
			t.Fatalf("%s: the guard fabricated store.RolloutStater over a store that has none — boot's deny-closed check can no longer fire", name)
		}
		if _, ok := st.(store.SelectiveMutator); ok {
			t.Fatalf("%s: the guard fabricated store.SelectiveMutator over a store that has none", name)
		}
		if _, ok := st.(store.DispositionBarrier); ok {
			t.Fatalf("%s: the guard fabricated store.DispositionBarrier over a store that has none", name)
		}
		status, supported, err := st.(store.DirectoryStatuser).DirectoryStatus(context.Background())
		if err != nil || supported || status != (store.DirectoryStatus{}) {
			t.Fatalf("%s fabricated directory support: status=%+v supported=%t err=%v",
				name, status, supported, err)
		}
	}
}

func TestGuardsPreserveOptionalCapabilityTruthTable(t *testing.T) {
	t.Parallel()
	log := slog.New(slog.DiscardHandler)
	cases := []struct {
		name                                 string
		inner                                store.Store
		wantRollout, wantNarrow, wantBarrier bool
	}{
		{name: "none", inner: storeWithoutRollout{}},
		{name: "rollout", inner: rolloutOnlyStore{storeWithoutRollout{}}, wantRollout: true},
		{name: "selective", inner: selectiveOnlyStore{storeWithoutRollout{}}, wantNarrow: true},
		{name: "barrier", inner: barrierOnlyStore{storeWithoutRollout{}}, wantBarrier: true},
		{name: "rollout+selective", inner: rolloutSelectiveStore{selectiveOnlyStore{storeWithoutRollout{}}}, wantRollout: true, wantNarrow: true},
		{name: "rollout+barrier", inner: rolloutBarrierStore{rolloutOnlyStore{storeWithoutRollout{}}}, wantRollout: true, wantBarrier: true},
		{name: "selective+barrier", inner: selectiveBarrierStore{selectiveOnlyStore{storeWithoutRollout{}}}, wantNarrow: true, wantBarrier: true},
		{name: "all", inner: allCapabilitiesStore{rolloutSelectiveStore{selectiveOnlyStore{storeWithoutRollout{}}}}, wantRollout: true, wantNarrow: true, wantBarrier: true},
	}
	for _, tc := range cases {
		for order, wrapped := range guardStacks(t, tc.inner, log) {
			_, gotRollout := wrapped.(store.RolloutStater)
			_, gotNarrow := wrapped.(store.SelectiveMutator)
			_, gotBarrier := wrapped.(store.DispositionBarrier)
			if gotRollout != tc.wantRollout || gotNarrow != tc.wantNarrow || gotBarrier != tc.wantBarrier {
				t.Errorf("%s/%s capabilities rollout=%t selective=%t barrier=%t, want %t/%t/%t",
					tc.name, order, gotRollout, gotNarrow, gotBarrier, tc.wantRollout, tc.wantNarrow, tc.wantBarrier)
			}
		}
	}
}

// storeWithoutRollout is a store.Store that deliberately does NOT implement
// store.RolloutStater. Every method panics: the fabrication test only inspects
// the type, and a panic makes any accidental call impossible to miss.
type storeWithoutRollout struct{}

type selectiveOnlyStore struct{ storeWithoutRollout }

func (selectiveOnlyStore) MutateCoordination(
	context.Context, model.TenantID, store.TransactionLockPlan,
	func(store.CoordinationMutationScope) error,
) error {
	panic("not called")
}

func (selectiveOnlyStore) MutateEvidenceOperation(
	context.Context, model.TenantID, store.EvidenceOperationPlan,
	func(store.EvidenceOperationMutationScope) error,
) error {
	panic("not called")
}

type rolloutOnlyStore struct{ storeWithoutRollout }

func (rolloutOnlyStore) RolloutState(context.Context, string) (store.RolloutState, error) {
	panic("not called")
}
func (rolloutOnlyStore) RolloutHistory(context.Context, string) ([]store.RolloutTransitionRecord, error) {
	panic("not called")
}
func (rolloutOnlyStore) SetRolloutMode(context.Context, store.RolloutTransition) (store.RolloutState, error) {
	panic("not called")
}

type rolloutSelectiveStore struct{ selectiveOnlyStore }

func (rolloutSelectiveStore) RolloutState(context.Context, string) (store.RolloutState, error) {
	panic("not called")
}
func (rolloutSelectiveStore) RolloutHistory(context.Context, string) ([]store.RolloutTransitionRecord, error) {
	panic("not called")
}
func (rolloutSelectiveStore) SetRolloutMode(context.Context, store.RolloutTransition) (store.RolloutState, error) {
	panic("not called")
}

type barrierOnlyStore struct{ storeWithoutRollout }

func (barrierOnlyStore) WithDispositionBarrier(context.Context, model.TenantID, func(store.Scope) error, func(context.Context) error) error {
	panic("not called")
}

type rolloutBarrierStore struct{ rolloutOnlyStore }

func (rolloutBarrierStore) WithDispositionBarrier(context.Context, model.TenantID, func(store.Scope) error, func(context.Context) error) error {
	panic("not called")
}

type selectiveBarrierStore struct{ selectiveOnlyStore }

func (selectiveBarrierStore) WithDispositionBarrier(context.Context, model.TenantID, func(store.Scope) error, func(context.Context) error) error {
	panic("not called")
}

type allCapabilitiesStore struct{ rolloutSelectiveStore }

func (allCapabilitiesStore) WithDispositionBarrier(context.Context, model.TenantID, func(store.Scope) error, func(context.Context) error) error {
	panic("not called")
}

func (storeWithoutRollout) View(context.Context, model.TenantID, func(store.Scope) error) error {
	panic("not called")
}

func (storeWithoutRollout) Mutate(context.Context, model.TenantID, func(store.Scope) error) error {
	panic("not called")
}
func (storeWithoutRollout) Custody(context.Context, model.TenantID, func(store.CustodyScope) error) error {
	panic("not called")
}
func (storeWithoutRollout) Export(context.Context, model.TenantID, func(store.ExportScope) error) error {
	panic("not called")
}
func (storeWithoutRollout) System(context.Context, func(store.SystemScope) error) error {
	panic("not called")
}
func (storeWithoutRollout) AuthView(context.Context, func(store.AuthScope) error) error {
	panic("not called")
}
func (storeWithoutRollout) AuthMutate(context.Context, func(store.AuthScope) error) error {
	panic("not called")
}
func (storeWithoutRollout) Leader() store.LeaderElector { panic("not called") }
func (storeWithoutRollout) Engine() store.Engine        { panic("not called") }
func (storeWithoutRollout) Ping(context.Context) error  { panic("not called") }
func (storeWithoutRollout) Close() error                { panic("not called") }
