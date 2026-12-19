// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package ratelimit

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/metrics"
	"github.com/olivaresai/olivares/core/model"
)

type p19Clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *p19Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *p19Clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type p19FakeStore struct {
	mu    sync.Mutex
	calls int
	fn    func(ctx context.Context, reqs []StoreRequest) (bool, []StoreState, error)
}

func (s *p19FakeStore) Calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func (s *p19FakeStore) Take(ctx context.Context, reqs []StoreRequest) (bool, []StoreState, error) {
	s.mu.Lock()
	s.calls++
	fn := s.fn
	s.mu.Unlock()
	return fn(ctx, reqs)
}

func TestConfigDefaultsAndTiersP19(t *testing.T) {
	t.Parallel()

	def := DefaultConfig()
	if def.Mode != ModeEnforce || def.DefaultTier != TierDefault || len(def.Tiers) == 0 {
		t.Fatalf("unexpected DefaultConfig: %+v", def)
	}

	if ttl := IdleTTLFor(nil); ttl < 60*time.Second {
		t.Fatalf("IdleTTLFor(nil) = %v, want >= 60s", ttl)
	}
	highRatio := map[string]TierLimits{
		"slow": {Total: Limit{Rate: 1, Burst: 100}},
	}
	if ttl := IdleTTLFor(highRatio); ttl < 200*time.Second {
		t.Fatalf("IdleTTLFor(highRatio) = %v, want >= 200s", ttl)
	}

	// Custom tiers without TierDefault pick the lexicographically first tier deterministically.
	custom := New(Config{
		Tiers: map[string]TierLimits{
			"zeta":  {Total: Limit{Rate: 10, Burst: 10}},
			"alpha": {Total: Limit{Rate: 10, Burst: 10}},
		},
		DefaultTier: "missing",
		Resolver:    StaticTierResolver{model.TenantID("t-zeta"): "zeta", model.TenantID("t-bad"): "nonexistent"},
	}, nil)
	if custom.DefaultTier() != "alpha" {
		t.Fatalf("DefaultTier = %q, want alpha", custom.DefaultTier())
	}
	if got := custom.TierFor(model.TenantID("t-zeta")); got != "zeta" {
		t.Fatalf("TierFor(t-zeta) = %q, want zeta", got)
	}
	if got := custom.TierFor(model.TenantID("t-bad")); got != "alpha" {
		t.Fatalf("TierFor(t-bad) = %q, want alpha", got)
	}
	if got := custom.TierFor(model.TenantID("t-unlisted")); got != "alpha" {
		t.Fatalf("TierFor(t-unlisted) = %q, want alpha", got)
	}
}

func TestLimiterModesAndTokenMathP19(t *testing.T) {
	t.Parallel()

	t.Run("ModeOff admits without metering", func(t *testing.T) {
		t.Parallel()
		l := New(Config{Mode: ModeOff}, nil)
		dec := l.Allow(context.Background(), "tn:1", TierDefault, ClassWrite)
		if !dec.OK || dec.Limited || l.ActiveBuckets() != 0 {
			t.Fatalf("ModeOff Allow = %+v, active=%d", dec, l.ActiveBuckets())
		}
		decW := l.AllowWithin(context.Background(), "pn:1:u", TierDefault, "tn:1", TierOrganization, ClassRead)
		if !decW.OK || decW.Limited {
			t.Fatalf("ModeOff AllowWithin = %+v", decW)
		}
	})

	t.Run("ModeEnforce burst, denial, backward clock, refill, and sweep", func(t *testing.T) {
		t.Parallel()
		clk := &p19Clock{now: time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)}
		l := New(Config{
			Tiers: map[string]TierLimits{
				TierDefault: {
					PerClass: map[EndpointClass]Limit{
						ClassRead: {Rate: 1, Burst: 2},
						// Degenerate write limit should fall back to hardFloor (Rate=10, Burst=20).
						ClassWrite: {Rate: 0, Burst: 0},
					},
					Total: Limit{Rate: 2, Burst: 5},
				},
			},
			DefaultTier: TierDefault,
			Mode:        ModeEnforce,
			Now:         clk.Now,
			Shards:      1,
		}, nil)

		d1 := l.Allow(context.Background(), "tn:a", TierDefault, ClassRead)
		d2 := l.Allow(context.Background(), "tn:a", TierDefault, ClassRead)
		d3 := l.Allow(context.Background(), "tn:a", TierDefault, ClassRead)
		if !d1.OK || !d2.OK || d3.OK || !d3.Limited || d3.RetryAfter < 1 {
			t.Fatalf("unexpected sequence: d1=%+v d2=%+v d3=%+v", d1, d2, d3)
		}
		if l.ActiveBuckets() != 2 {
			t.Fatalf("ActiveBuckets = %d, want 2", l.ActiveBuckets())
		}

		// Backward clock step must not drop tokens negative or break later refill.
		clk.Advance(-5 * time.Second)
		if dBack := l.Allow(context.Background(), "tn:a", TierDefault, ClassRead); dBack.OK {
			t.Fatalf("expected denial on backward clock step: %+v", dBack)
		}

		// Advance 2 seconds: class read bucket refills to 2 tokens.
		clk.Advance(2 * time.Second)
		if dRefill := l.Allow(context.Background(), "tn:a", TierDefault, ClassRead); !dRefill.OK {
			t.Fatalf("expected admission after refill: %+v", dRefill)
		}

		// Degenerate write limit uses hardFloor (Burst=20), not unlimited or 0.
		dw := l.Allow(context.Background(), "tn:b", TierDefault, ClassWrite)
		if !dw.OK || dw.Limit != 5 { // Total burst (5) is tighter than hardFloor (20)
			t.Fatalf("unexpected degenerate write decision: %+v", dw)
		}

		// Advance past idleTTL (accounting for the backward step) and touch each previously used shard to sweep idle buckets.
		clk.Advance(l.idleTTL + 15*time.Second)
		sweepA := "tn:fresh-a"
		for n := 1; l.shardIndex(sweepA) != l.shardIndex("tn:a"); n++ {
			sweepA = "tn:fresh-a-" + strings.Repeat("a", n)
		}
		_ = l.Allow(context.Background(), sweepA, TierDefault, ClassRead)
		if l.shardIndex("tn:b") != l.shardIndex("tn:a") {
			sweepB := "tn:fresh-b"
			for n := 1; l.shardIndex(sweepB) != l.shardIndex("tn:b"); n++ {
				sweepB = "tn:fresh-b-" + strings.Repeat("b", n)
			}
			_ = l.Allow(context.Background(), sweepB, TierDefault, ClassRead)
			if l.ActiveBuckets() != 4 {
				t.Fatalf("expected old idle buckets swept leaving 4 fresh buckets across 2 shards, got %d", l.ActiveBuckets())
			}
		} else if l.ActiveBuckets() != 2 {
			t.Fatalf("expected old idle buckets swept leaving 2 fresh buckets, got %d", l.ActiveBuckets())
		}
	})

	t.Run("ModeReportOnly allows when limited and AllowWithin enforces ceiling", func(t *testing.T) {
		t.Parallel()
		clk := &p19Clock{now: time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)}
		reg := metrics.New("1.0.0", clk.Now())
		l := New(Config{
			Tiers: map[string]TierLimits{
				TierDefault: {
					PerClass: map[EndpointClass]Limit{ClassRead: {Rate: 1, Burst: 1}},
					Total:    Limit{Rate: 1, Burst: 1},
				},
				TierOrganization: {
					PerClass: map[EndpointClass]Limit{ClassRead: {Rate: 1, Burst: 1}},
					Total:    Limit{Rate: 1, Burst: 1},
				},
			},
			Mode: ModeReportOnly,
			Now:  clk.Now,
		}, reg)

		first := l.AllowWithin(context.Background(), "pn:t:u1", TierDefault, "tn:t", TierOrganization, ClassRead)
		second := l.AllowWithin(context.Background(), "pn:t:u2", TierDefault, "tn:t", TierOrganization, ClassRead)
		if !first.OK || first.Limited {
			t.Fatalf("first AllowWithin = %+v, want OK & not Limited", first)
		}
		if !second.OK || !second.Limited {
			t.Fatalf("second AllowWithin (ceiling hit in ReportOnly) = %+v, want OK & Limited", second)
		}

		var out bytes.Buffer
		if err := reg.WritePrometheus(&out); err != nil {
			t.Fatalf("WritePrometheus: %v", err)
		}
		text := out.String()
		if !strings.Contains(text, `olivares_http_ratelimit_decisions_total{class="read",decision="report_only"} 1`) {
			t.Fatalf("expected report_only counter = 1 in metrics:\n%s", text)
		}
	})
}

func TestSharedStoreAndCircuitBreakerP19(t *testing.T) {
	t.Parallel()

	clk := &p19Clock{now: time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)}
	reg := metrics.New("1.0.0", clk.Now())

	var warnCount int
	var storeErr error
	var badStateLen bool
	store := &p19FakeStore{
		fn: func(ctx context.Context, reqs []StoreRequest) (bool, []StoreState, error) {
			if storeErr != nil {
				return false, nil, storeErr
			}
			if badStateLen {
				return true, []StoreState{{Tokens: 1}}, nil
			}
			states := make([]StoreState, len(reqs))
			for i := range reqs {
				states[i] = StoreState{Tokens: reqs[i].Limit.Burst - 1}
			}
			return true, states, nil
		},
	}

	l := New(Config{
		Now:          clk.Now,
		Store:        store,
		StoreTimeout: 100 * time.Millisecond,
		LogWarn: func(string, error) {
			warnCount++
		},
	}, reg)

	// 1. Healthy store take.
	dec := l.Allow(context.Background(), "tn:1", TierDefault, ClassRead)
	if !dec.OK || dec.Limited {
		t.Fatalf("healthy store Allow = %+v", dec)
	}

	// 2. Canceled parent context must not trip breaker or log warning.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	storeErr = context.Canceled
	_ = l.Allow(cctx, "tn:1", TierDefault, ClassRead)
	if warnCount != 0 {
		t.Fatalf("canceled parent context logged warning: %d", warnCount)
	}

	// 3. Three consecutive store failures open the breaker; warn is throttled to 1 per 10s.
	storeErr = errors.New("db down")
	for range storeFailThreshold {
		_ = l.Allow(context.Background(), "tn:1", TierDefault, ClassRead)
	}
	if warnCount != 1 {
		t.Fatalf("warnCount = %d, want 1 (throttled)", warnCount)
	}

	var out bytes.Buffer
	_ = reg.WritePrometheus(&out)
	if !strings.Contains(out.String(), "olivares_http_ratelimit_store_up 0\n") {
		t.Fatalf("expected store_up 0 when breaker open:\n%s", out.String())
	}

	// 4. While open before cooldown, store is not called.
	callsBefore := store.Calls()
	_ = l.Allow(context.Background(), "tn:1", TierDefault, ClassRead)
	if store.Calls() != callsBefore {
		t.Fatalf("store called while breaker open: %d -> %d", callsBefore, store.Calls())
	}

	// 5. After cooldown, half-open probe succeeds and closes breaker.
	clk.Advance(storeCooldown + time.Second)
	storeErr = nil
	decProbe := l.Allow(context.Background(), "tn:1", TierDefault, ClassRead)
	if !decProbe.OK || store.Calls() != callsBefore+1 {
		t.Fatalf("half-open probe failed: dec=%+v calls=%d", decProbe, store.Calls())
	}
	out.Reset()
	_ = reg.WritePrometheus(&out)
	if !strings.Contains(out.String(), "olivares_http_ratelimit_store_up 1\n") {
		t.Fatalf("expected store_up 1 after recovery:\n%s", out.String())
	}

	// 6. Backend returning mismatched states length falls back safely.
	badStateLen = true
	if decBad := l.Allow(context.Background(), "tn:1", TierDefault, ClassRead); !decBad.OK {
		t.Fatalf("expected local fallback admission on bad state len: %+v", decBad)
	}
}
