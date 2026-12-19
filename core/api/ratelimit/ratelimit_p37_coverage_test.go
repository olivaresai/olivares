// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package ratelimit

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/metrics"
	"github.com/olivaresai/olivares/core/model"
)

type p37FakeStore struct {
	fn func(ctx context.Context, reqs []StoreRequest) (bool, []StoreState, error)
}

func (s *p37FakeStore) Take(ctx context.Context, reqs []StoreRequest) (bool, []StoreState, error) {
	return s.fn(ctx, reqs)
}

func TestNewDefaultsRepairAndIdleTTLForP37(t *testing.T) {
	// Empty config repairs to DefaultTiers, TierDefault, ModeEnforce.
	l := New(Config{}, nil)
	if l.DefaultTier() != TierDefault {
		t.Fatalf("DefaultTier() = %q, want %q", l.DefaultTier(), TierDefault)
	}

	// Custom tiers without TierDefault pick deterministic sorted first tier.
	custom := map[string]TierLimits{
		"zeta": {
			PerClass: map[EndpointClass]Limit{ClassRead: {Rate: 0, Burst: 0}}, // degenerate -> hardFloor
			Total:    Limit{Rate: -5, Burst: 0},                               // degenerate -> hardFloor
		},
		"alpha": {
			PerClass: map[EndpointClass]Limit{ClassRead: {Rate: 1, Burst: 100}},
			Total:    Limit{Rate: 2, Burst: 100},
		},
	}
	l2 := New(Config{
		Tiers:       custom,
		DefaultTier: "nonexistent",
		Resolver:    StaticTierResolver{model.TenantID("t1"): "zeta", model.TenantID("t2"): "missing"},
	}, nil)
	if l2.DefaultTier() != "alpha" {
		t.Fatalf("repaired DefaultTier() = %q, want %q", l2.DefaultTier(), "alpha")
	}
	if got := l2.TierFor(model.TenantID("t1")); got != "zeta" {
		t.Errorf("TierFor(t1) = %q, want zeta", got)
	}
	if got := l2.TierFor(model.TenantID("t2")); got != "alpha" {
		t.Errorf("TierFor(t2) = %q, want alpha", got)
	}

	// Degenerate limits normalize to hardFloor (Rate=10, Burst=20).
	cls, tot := l2.limitsFor("zeta", ClassRead)
	if cls != hardFloor || tot != hardFloor {
		t.Errorf("degenerate limits = (%+v, %+v), want hardFloor %+v", cls, tot, hardFloor)
	}

	// IdleTTLFor: empty uses defaults (>= 60s), high burst/rate ratio scales > 2x ratio.
	if ttl := IdleTTLFor(nil); ttl < 60*time.Second {
		t.Errorf("IdleTTLFor(nil) = %v, want >= 60s", ttl)
	}
	if ttl := IdleTTLFor(custom); ttl < 200*time.Second {
		t.Errorf("IdleTTLFor(custom) = %v, want >= 200s for burst/rate=100", ttl)
	}
}

func TestAllowModesAndAllowWithinCeilingP37(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	tiers := map[string]TierLimits{
		"person": {
			PerClass: map[EndpointClass]Limit{ClassWrite: {Rate: 1, Burst: 2}},
			Total:    Limit{Rate: 1, Burst: 5},
		},
		"org": {
			PerClass: map[EndpointClass]Limit{ClassWrite: {Rate: 1, Burst: 3}},
			Total:    Limit{Rate: 1, Burst: 3},
		},
	}

	// ModeOff admits without creating buckets.
	off := New(Config{Tiers: tiers, DefaultTier: "person", Mode: ModeOff, Now: func() time.Time { return now }}, nil)
	if d := off.Allow(context.Background(), "u1", "person", ClassWrite); !d.OK || d.Limited {
		t.Fatalf("ModeOff Allow = %+v", d)
	}
	if d := off.AllowWithin(context.Background(), "u1", "person", "org1", "org", ClassWrite); !d.OK || d.Limited {
		t.Fatalf("ModeOff AllowWithin = %+v", d)
	}
	if off.ActiveBuckets() != 0 {
		t.Errorf("ModeOff ActiveBuckets() = %d, want 0", off.ActiveBuckets())
	}

	// ModeEnforce with AllowWithin: person1 takes 2, person2 takes 1 (org ceiling=3 exhausted),
	// next request from person2 is denied by org ceiling and leaves person2's bucket intact.
	enf := New(Config{Tiers: tiers, DefaultTier: "person", Mode: ModeEnforce, Now: func() time.Time { return now }}, metrics.New("test", time.Now()))
	for i := 0; i < 2; i++ {
		if d := enf.AllowWithin(context.Background(), "p1", "person", "org1", "org", ClassWrite); !d.OK {
			t.Fatalf("p1 req %d denied: %+v", i, d)
		}
	}
	if d := enf.AllowWithin(context.Background(), "p2", "person", "org1", "org", ClassWrite); !d.OK {
		t.Fatalf("p2 req 1 denied: %+v", d)
	}
	denied := enf.AllowWithin(context.Background(), "p2", "person", "org1", "org", ClassWrite)
	if denied.OK || !denied.Limited || denied.RetryAfter < 1 {
		t.Fatalf("p2 req 2 = %+v, want denied with RetryAfter>=1", denied)
	}

	// ModeReportOnly admits even when bucket is exhausted, setting Limited=true.
	ro := New(Config{Tiers: tiers, DefaultTier: "person", Mode: ModeReportOnly, Now: func() time.Time { return now }}, metrics.New("test", time.Now()))
	_ = ro.Allow(context.Background(), "p1", "person", ClassWrite)
	_ = ro.Allow(context.Background(), "p1", "person", ClassWrite)
	rep := ro.Allow(context.Background(), "p1", "person", ClassWrite)
	if !rep.OK || !rep.Limited {
		t.Fatalf("ModeReportOnly exhausted = %+v, want OK=true Limited=true", rep)
	}
}

func TestBackwardClockAndIdleSweepP37(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	tiers := map[string]TierLimits{
		TierDefault: {
			PerClass: map[EndpointClass]Limit{ClassRead: {Rate: 1, Burst: 2}},
			Total:    Limit{Rate: 1, Burst: 2},
		},
	}
	l := New(Config{
		Tiers:       tiers,
		DefaultTier: TierDefault,
		Shards:      1,
		Now:         func() time.Time { return now },
	}, nil)

	// Take 1 token -> 1 remaining.
	d1 := l.Allow(context.Background(), "t1", TierDefault, ClassRead)
	if !d1.OK || d1.Remaining != 1 {
		t.Fatalf("first Allow = %+v, want OK Remaining=1", d1)
	}
	if l.ActiveBuckets() != 2 {
		t.Fatalf("ActiveBuckets() = %d, want 2", l.ActiveBuckets())
	}

	// Step wall clock backward (NTP skew): must NOT lose the remaining token.
	now = now.Add(-10 * time.Second)
	d2 := l.Allow(context.Background(), "t1", TierDefault, ClassRead)
	if !d2.OK || d2.Remaining != 0 {
		t.Fatalf("after backward clock Allow = %+v, want OK Remaining=0", d2)
	}

	// Advance past idleTTL (accounting for the backward step) and touch another identity on the same shard to trigger sweep.
	now = now.Add(l.idleTTL + 15*time.Second)
	sameShard := "t2"
	for n := 1; l.shardIndex(sameShard) != l.shardIndex("t1"); n++ {
		sameShard = "t2-" + strings.Repeat("x", n)
	}
	_ = l.Allow(context.Background(), sameShard, TierDefault, ClassRead)
	if l.ActiveBuckets() != 2 {
		t.Errorf("after sweep ActiveBuckets() = %d, want 2 (only %s)", l.ActiveBuckets(), sameShard)
	}

	var buf bytes.Buffer
	l.writeActiveBuckets(&buf)
	if !strings.Contains(buf.String(), "olivares_http_ratelimit_active_buckets 2") {
		t.Errorf("writeActiveBuckets output = %q", buf.String())
	}
}

func TestStoreCircuitBreakerAndRecoveryP37(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	var calls atomic.Int64
	var fail atomic.Bool
	fail.Store(true)
	var warns atomic.Int64

	st := &p37FakeStore{
		fn: func(_ context.Context, reqs []StoreRequest) (bool, []StoreState, error) {
			calls.Add(1)
			if fail.Load() {
				return false, nil, errors.New("db unavailable")
			}
			states := make([]StoreState, len(reqs))
			for i := range states {
				states[i] = StoreState{Tokens: 9}
			}
			return true, states, nil
		},
	}

	l := New(Config{
		Store:        st,
		StoreTimeout: 50 * time.Millisecond,
		Now:          func() time.Time { return now },
		LogWarn:      func(string, error) { warns.Add(1) },
	}, metrics.New("test", time.Now()))

	// 3 consecutive failures open the circuit breaker; LogWarn throttled to 1 within 10s.
	for i := 0; i < storeFailThreshold; i++ {
		d := l.Allow(context.Background(), "t1", TierDefault, ClassRead)
		if !d.OK {
			t.Fatalf("fallback req %d denied unexpectedly: %+v", i, d)
		}
	}
	if calls.Load() != storeFailThreshold {
		t.Fatalf("store calls = %d, want %d", calls.Load(), storeFailThreshold)
	}
	if warns.Load() != 1 {
		t.Errorf("warns = %d, want 1 (throttled)", warns.Load())
	}

	// Breaker is now open: writeStoreUp reports 0 and next call skips the store.
	var upBuf bytes.Buffer
	l.writeStoreUp(&upBuf)
	if !strings.Contains(upBuf.String(), "olivares_http_ratelimit_store_up 0") {
		t.Errorf("writeStoreUp when open = %q", upBuf.String())
	}
	_ = l.Allow(context.Background(), "t1", TierDefault, ClassRead)
	if calls.Load() != storeFailThreshold {
		t.Errorf("store was called while breaker open: calls=%d", calls.Load())
	}

	// Advance past cooldown and heal the store: single half-open probe succeeds and closes breaker.
	fail.Store(false)
	now = now.Add(storeCooldown + time.Second)
	d := l.Allow(context.Background(), "t1", TierDefault, ClassRead)
	if !d.OK || d.Remaining != 9 {
		t.Fatalf("recovery probe Decision = %+v, want OK Remaining=9", d)
	}
	upBuf.Reset()
	l.writeStoreUp(&upBuf)
	if !strings.Contains(upBuf.String(), "olivares_http_ratelimit_store_up 1") {
		t.Errorf("writeStoreUp after recovery = %q", upBuf.String())
	}
}

func TestStoreParentCancelAndStateMismatchP37(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	var warns atomic.Int64

	// Parent-canceled context must NOT trip breaker or log warning.
	cancelStore := &p37FakeStore{
		fn: func(ctx context.Context, _ []StoreRequest) (bool, []StoreState, error) {
			return false, nil, ctx.Err()
		},
	}
	l := New(Config{
		Store:   cancelStore,
		Now:     func() time.Time { return now },
		LogWarn: func(string, error) { warns.Add(1) },
	}, nil)

	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	for i := 0; i < storeFailThreshold+2; i++ {
		_ = l.Allow(cctx, "t1", TierDefault, ClassRead)
	}
	if l.storeOpenUntil.Load() != 0 {
		t.Errorf("parent-canceled ctx opened breaker: openUntil=%d", l.storeOpenUntil.Load())
	}
	if warns.Load() != 0 {
		t.Errorf("parent-canceled ctx emitted %d warnings, want 0", warns.Load())
	}

	// State length mismatch counts as failure and falls back locally.
	badStateStore := &p37FakeStore{
		fn: func(_ context.Context, _ []StoreRequest) (bool, []StoreState, error) {
			return true, []StoreState{{Tokens: 5}}, nil // expects 2 states for 2 reqs
		},
	}
	l2 := New(Config{Store: badStateStore, Now: func() time.Time { return now }}, nil)
	d := l2.Allow(context.Background(), "t1", TierDefault, ClassRead)
	if !d.OK {
		t.Fatalf("fallback on state mismatch denied: %+v", d)
	}
	if l2.storeFails.Load() != 1 {
		t.Errorf("state mismatch storeFails = %d, want 1", l2.storeFails.Load())
	}
}
