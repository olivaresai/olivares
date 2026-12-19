// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type stubAccessPumpLeader struct {
	store.LeaderElector
	active bool
}

func (l stubAccessPumpLeader) Active() bool { return l.active }

type stubAccessPumpStore struct {
	store.Store
	leader store.LeaderElector
}

func (s stubAccessPumpStore) Leader() store.LeaderElector { return s.leader }

func TestNewAccessPumpDefaultsCoverage(t *testing.T) {
	st := stubAccessPumpStore{leader: stubAccessPumpLeader{active: true}}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sweep := func(context.Context, model.TenantID) error { return nil }

	p := newAccessPump(st, nil, sweep, log)
	if p == nil {
		t.Fatal("newAccessPump() = nil, want non-nil")
	}
	if p.interval != 30*time.Second {
		t.Errorf("interval = %v, want 30s", p.interval)
	}
	if p.tenants == nil {
		t.Error("expected non-nil tenants enumerator")
	}
	if p.sweepBindings == nil {
		t.Error("expected non-nil sweepBindings")
	}
}

func TestAccessPumpRunOnceCoverage(t *testing.T) {
	discardLog := slog.New(slog.NewTextHandler(io.Discard, nil))

	cases := []struct {
		name         string
		active       bool
		cancelCtx    bool
		tenants      []model.TenantID
		tenantsErr   error
		failTenant   model.TenantID
		wantErr      error
		wantSwept    []model.TenantID
		wantEnumCall bool
	}{
		{
			name:         "standby node skips enumeration and sweep",
			active:       false,
			tenants:      []model.TenantID{"t-1"},
			wantErr:      nil,
			wantSwept:    nil,
			wantEnumCall: false,
		},
		{
			name:         "tenant enumeration error skips tick cleanly",
			active:       true,
			tenantsErr:   errors.New("db temporarily unavailable"),
			wantErr:      nil,
			wantSwept:    nil,
			wantEnumCall: true,
		},
		{
			name:         "canceled context stops before sweeping",
			active:       true,
			cancelCtx:    true,
			tenants:      []model.TenantID{"t-1", "t-2"},
			wantErr:      context.Canceled,
			wantSwept:    nil,
			wantEnumCall: true,
		},
		{
			name:         "active leader sweeps all tenants and continues past per-tenant error",
			active:       true,
			tenants:      []model.TenantID{"t-1", "t-2", "t-3"},
			failTenant:   model.TenantID("t-2"),
			wantErr:      nil,
			wantSwept:    []model.TenantID{"t-1", "t-2", "t-3"},
			wantEnumCall: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var enumCalled bool
			var swept []model.TenantID

			p := &accessPump{
				st:  stubAccessPumpStore{leader: stubAccessPumpLeader{active: tc.active}},
				log: discardLog,
				tenants: func(context.Context) ([]model.TenantID, error) {
					enumCalled = true
					return tc.tenants, tc.tenantsErr
				},
				sweepBindings: func(_ context.Context, tenant model.TenantID) error {
					swept = append(swept, tenant)
					if tc.failTenant != "" && tenant == tc.failTenant {
						return errors.New("sweep failed")
					}
					return nil
				},
			}

			ctx, cancel := context.WithCancel(context.Background())
			if tc.cancelCtx {
				cancel()
			} else {
				defer cancel()
			}

			err := p.runOnce(ctx)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("runOnce() = %v, want %v", err, tc.wantErr)
			}
			if enumCalled != tc.wantEnumCall {
				t.Errorf("tenants enumerator called = %v, want %v", enumCalled, tc.wantEnumCall)
			}
			if !reflect.DeepEqual(swept, tc.wantSwept) {
				t.Errorf("swept tenants = %v, want %v", swept, tc.wantSwept)
			}
		})
	}
}
