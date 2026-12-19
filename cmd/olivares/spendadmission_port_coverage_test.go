// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	coreadmission "github.com/olivaresai/olivares/core/admission"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/eventbus"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/sdk/event"
)

type stubFinopsModule struct{}

func (stubFinopsModule) APINamespace() string           { return "finops" }
func (stubFinopsModule) APIRoutes(api.RouteRegistrar)   {}
func (stubFinopsModule) Permissions() []auth.Permission { return nil }
func (stubFinopsModule) CheckBudget(context.Context, model.TenantID, coreadmission.SpendDims) (coreadmission.BudgetCheck, error) {
	return coreadmission.BudgetCheck{}, nil
}
func (stubFinopsModule) CheckSpendLimit(context.Context, model.TenantID, string, []string) (coreadmission.SpendLimitCheck, error) {
	return coreadmission.SpendLimitCheck{}, nil
}
func (stubFinopsModule) Reserve(context.Context, model.TenantID, coreadmission.AdmissionRequest) (coreadmission.Reservation, error) {
	return coreadmission.Reservation{}, nil
}
func (stubFinopsModule) Commit(context.Context, model.TenantID, string, int64) error { return nil }
func (stubFinopsModule) Release(context.Context, model.TenantID, string) error       { return nil }
func (stubFinopsModule) SessionBudgets(context.Context, model.TenantID, []coreadmission.SessionBudgetSubject) (map[string]coreadmission.SessionBudget, error) {
	return nil, nil
}

type stubPersonSpendFinopsModule struct {
	stubFinopsModule
	ingest event.Handler
}

func (m stubPersonSpendFinopsModule) CostSamplesWhileOff() event.Handler { return m.ingest }

type stubSpendLedgerSub struct{}

func (stubSpendLedgerSub) Unsubscribe() {}

type stubSpendLedgerBus struct {
	subscribeErr error
	gotTypes     []event.Type
	gotHandler   event.Handler
	subCalls     int
}

func (b *stubSpendLedgerBus) Publish(context.Context, event.Event) error { return nil }
func (b *stubSpendLedgerBus) Subscribe(types []event.Type, h event.Handler) (eventbus.Subscription, error) {
	b.subCalls++
	b.gotTypes = append([]event.Type(nil), types...)
	b.gotHandler = h
	if b.subscribeErr != nil {
		return nil, b.subscribeErr
	}
	return stubSpendLedgerSub{}, nil
}
func (b *stubSpendLedgerBus) Close() error { return nil }

func TestFinopsWiringModulesAndCheckerCoverage(t *testing.T) {
	cases := []struct {
		name        string
		wiring      finopsWiring
		wantModules int
		wantChecker bool
	}{
		{
			name:        "nil module yields nil modules and nil checker",
			wiring:      finopsWiring{},
			wantModules: 0,
			wantChecker: false,
		},
		{
			name:        "wired module yields one module and non-nil checker",
			wiring:      finopsWiring{module: stubFinopsModule{}},
			wantModules: 1,
			wantChecker: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mods := tc.wiring.modules()
			if len(mods) != tc.wantModules {
				t.Errorf("modules() len = %d, want %d", len(mods), tc.wantModules)
			}
			chk := tc.wiring.checker()
			if (chk != nil) != tc.wantChecker {
				t.Errorf("checker() != nil is %v, want %v", chk != nil, tc.wantChecker)
			}
		})
	}
}

func TestSubscribePersonSpendLedgerCoverage(t *testing.T) {
	t.Run("no-op cases do not subscribe", func(t *testing.T) {
		cases := []struct {
			name string
			bus  eventbus.Bus
			fin  finopsModule
		}{
			{name: "nil fin and nil bus", bus: nil, fin: nil},
			{name: "nil fin with bus", bus: &stubSpendLedgerBus{}, fin: nil},
			{name: "fin without personSpendLedger", bus: &stubSpendLedgerBus{}, fin: stubFinopsModule{}},
			{name: "ledger fin with nil bus", bus: nil, fin: stubPersonSpendFinopsModule{ingest: func(context.Context, event.Event) error { return nil }}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if err := subscribePersonSpendLedger(tc.bus, tc.fin); err != nil {
					t.Fatalf("subscribePersonSpendLedger() = %v, want nil", err)
				}
				if sb, ok := tc.bus.(*stubSpendLedgerBus); ok && sb.subCalls != 0 {
					t.Errorf("Subscribe called %d times, want 0", sb.subCalls)
				}
			})
		}
	})

	t.Run("subscribe error is wrapped", func(t *testing.T) {
		subErr := errors.New("bus closed")
		bus := &stubSpendLedgerBus{subscribeErr: subErr}
		fin := stubPersonSpendFinopsModule{ingest: func(context.Context, event.Event) error { return nil }}

		err := subscribePersonSpendLedger(bus, fin)
		if !errors.Is(err, subErr) {
			t.Fatalf("subscribePersonSpendLedger() = %v, want wrapped %v", err, subErr)
		}
		if !strings.Contains(err.Error(), "spend ledger") {
			t.Errorf("error = %q, want context about spend ledger", err.Error())
		}
	})

	t.Run("handler respects personLimitsEdition gate", func(t *testing.T) {
		prevGate := thisEdition.routeGate
		defer func() { thisEdition.routeGate = prevGate }()

		var calls int
		ingestErr := errors.New("ingest failure")
		var retErr error
		bus := &stubSpendLedgerBus{}
		fin := stubPersonSpendFinopsModule{
			ingest: func(context.Context, event.Event) error {
				calls++
				return retErr
			},
		}

		if err := subscribePersonSpendLedger(bus, fin); err != nil {
			t.Fatalf("subscribePersonSpendLedger() = %v, want nil", err)
		}
		if len(bus.gotTypes) != 1 || bus.gotTypes[0] != event.TypeCostSampled {
			t.Fatalf("subscribed types = %v, want [%s]", bus.gotTypes, event.TypeCostSampled)
		}
		if bus.gotHandler == nil {
			t.Fatal("expected non-nil handler")
		}

		// When routeGate denies the edition, the handler skips ingest and returns nil.
		thisEdition.routeGate = func(string, string) error { return errors.New("edition required") }
		if err := bus.gotHandler(context.Background(), event.Event{Type: event.TypeCostSampled}); err != nil {
			t.Fatalf("handler with denied edition = %v, want nil", err)
		}
		if calls != 0 {
			t.Errorf("ingest called %d times under denied edition, want 0", calls)
		}

		// When routeGate allows the edition, the handler forwards to ingest and propagates errors.
		thisEdition.routeGate = nil
		retErr = nil
		if err := bus.gotHandler(context.Background(), event.Event{Type: event.TypeCostSampled}); err != nil {
			t.Fatalf("handler with allowed edition = %v, want nil", err)
		}
		if calls != 1 {
			t.Errorf("ingest called %d times, want 1", calls)
		}

		retErr = ingestErr
		if err := bus.gotHandler(context.Background(), event.Event{Type: event.TypeCostSampled}); !errors.Is(err, ingestErr) {
			t.Errorf("handler error = %v, want %v", err, ingestErr)
		}
	})
}
