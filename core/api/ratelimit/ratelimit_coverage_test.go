// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package ratelimit

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/metrics"
	"github.com/olivaresai/olivares/core/model"
)

func TestDefaultConfigAndTiersInvariants(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Mode != ModeEnforce {
		t.Errorf("DefaultConfig().Mode = %q, want %q", cfg.Mode, ModeEnforce)
	}
	if cfg.DefaultTier != TierDefault {
		t.Errorf("DefaultConfig().DefaultTier = %q, want %q", cfg.DefaultTier, TierDefault)
	}
	wantTiers := []string{TierDefault, TierPro, TierEnterprise, TierSystem, TierOrganization}
	for _, name := range wantTiers {
		tl, ok := cfg.Tiers[name]
		if !ok {
			t.Errorf("DefaultTiers missing %q", name)
			continue
		}
		if !tl.Total.valid() {
			t.Errorf("tier %q Total limit invalid: %+v", name, tl.Total)
		}
		for _, c := range classes {
			if !tl.PerClass[c].valid() {
				t.Errorf("tier %q class %q limit invalid: %+v", name, c, tl.PerClass[c])
			}
		}
	}
}

func TestNewRepairsUnknownDefaultTierDeterministically(t *testing.T) {
	t.Run("repairs to TierDefault when present", func(t *testing.T) {
		l := New(Config{
			Tiers: map[string]TierLimits{
				TierDefault: {
					PerClass: map[EndpointClass]Limit{ClassRead: {Rate: 10, Burst: 10}},
					Total:    Limit{Rate: 10, Burst: 10},
				},
				"custom": {
					PerClass: map[EndpointClass]Limit{ClassRead: {Rate: 5, Burst: 5}},
					Total:    Limit{Rate: 5, Burst: 5},
				},
			},
			DefaultTier: "nonexistent",
		}, nil)
		if got := l.DefaultTier(); got != TierDefault {
			t.Errorf("DefaultTier() = %q, want %q", got, TierDefault)
		}
	})

	t.Run("repairs to lexicographically first tier when TierDefault absent", func(t *testing.T) {
		l := New(Config{
			Tiers: map[string]TierLimits{
				"zeta": {
					PerClass: map[EndpointClass]Limit{ClassRead: {Rate: 10, Burst: 10}},
					Total:    Limit{Rate: 10, Burst: 10},
				},
				"alpha": {
					PerClass: map[EndpointClass]Limit{ClassRead: {Rate: 5, Burst: 5}},
					Total:    Limit{Rate: 5, Burst: 5},
				},
			},
			DefaultTier: "missing",
		}, nil)
		if got := l.DefaultTier(); got != "alpha" {
			t.Errorf("DefaultTier() = %q, want %q", got, "alpha")
		}
	})

	t.Run("anyTierName on empty map returns empty string", func(t *testing.T) {
		if got := anyTierName(nil); got != "" {
			t.Errorf("anyTierName(nil) = %q, want empty", got)
		}
	})
}

func TestIdleTTLForDerivation(t *testing.T) {
	t.Run("empty tiers uses built-in floor of 60s", func(t *testing.T) {
		got := IdleTTLFor(nil)
		if got < 60*time.Second {
			t.Errorf("IdleTTLFor(nil) = %v, want >= 60s", got)
		}
	})

	t.Run("high burst/rate ratio dominates floor", func(t *testing.T) {
		tiers := map[string]TierLimits{
			"slow": {
				PerClass: map[EndpointClass]Limit{
					ClassRead: {Rate: 1, Burst: 100}, // ratio = 100s => 2x + 1s = 201s
				},
				Total: Limit{Rate: 1, Burst: 100},
			},
		}
		got := IdleTTLFor(tiers)
		want := 201 * time.Second
		if got != want {
			t.Errorf("IdleTTLFor(slow) = %v, want %v", got, want)
		}
	})
}

func TestAllowWithinEnforcesPersonAndCeilingAtomically(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	tiers := map[string]TierLimits{
		"person": {
			PerClass: map[EndpointClass]Limit{
				ClassRead:  {Rate: 1, Burst: 3},
				ClassWrite: {Rate: 1, Burst: 3},
			},
			Total: Limit{Rate: 1, Burst: 3},
		},
		"org": {
			PerClass: map[EndpointClass]Limit{
				ClassRead:  {Rate: 1, Burst: 4},
				ClassWrite: {Rate: 1, Burst: 4},
			},
			Total: Limit{Rate: 1, Burst: 4},
		},
	}

	t.Run("ceiling denies second person without consuming their bucket", func(t *testing.T) {
		l := New(Config{
			Tiers:       tiers,
			DefaultTier: "person",
			Mode:        ModeEnforce,
			Now:         func() time.Time { return now },
		}, nil)
		ctx := context.Background()

		// Person A consumes 3 tokens from org ceiling (4 -> 1).
		for i := 0; i < 3; i++ {
			if d := l.AllowWithin(ctx, "pn:t1:a", "person", "tn:t1", "org", ClassRead); !d.OK {
				t.Fatalf("person A req %d denied: %+v", i, d)
			}
		}
		// Person B takes the last org token (1 -> 0).
		if d := l.AllowWithin(ctx, "pn:t1:b", "person", "tn:t1", "org", ClassRead); !d.OK {
			t.Fatalf("person B req 0 denied: %+v", d)
		}
		// Person B's second request hits the org ceiling (0 left), even though person B has 2 left.
		denied := l.AllowWithin(ctx, "pn:t1:b", "person", "tn:t1", "org", ClassRead)
		if denied.OK || !denied.Limited {
			t.Fatalf("person B over ceiling = %+v, want denied", denied)
		}
		if denied.Limit != 4 || denied.Remaining != 0 || denied.RetryAfter < 1 {
			t.Errorf("binding ceiling decision = %+v, want Limit=4 Remaining=0 RetryAfter>=1", denied)
		}
	})

	t.Run("ModeOff bypasses AllowWithin", func(t *testing.T) {
		l := New(Config{
			Tiers:       tiers,
			DefaultTier: "person",
			Mode:        ModeOff,
			Now:         func() time.Time { return now },
		}, nil)
		d := l.AllowWithin(context.Background(), "pn:t1:a", "person", "tn:t1", "org", ClassWrite)
		if !d.OK || d.Limited {
			t.Errorf("ModeOff AllowWithin = %+v, want OK=true Limited=false", d)
		}
		if l.ActiveBuckets() != 0 {
			t.Errorf("ModeOff created %d buckets, want 0", l.ActiveBuckets())
		}
	})

	t.Run("ModeReportOnly allows over ceiling and flags Limited", func(t *testing.T) {
		l := New(Config{
			Tiers:       tiers,
			DefaultTier: "person",
			Mode:        ModeReportOnly,
			Now:         func() time.Time { return now },
		}, nil)
		ctx := context.Background()
		for i := 0; i < 3; i++ {
			_ = l.AllowWithin(ctx, "pn:t1:a", "person", "tn:t1", "org", ClassRead)
		}
		d := l.AllowWithin(ctx, "pn:t1:a", "person", "tn:t1", "org", ClassRead)
		if !d.OK || !d.Limited {
			t.Errorf("ModeReportOnly over person limit = %+v, want OK=true Limited=true", d)
		}
	})
}

func TestBindingFromAndSecondsUntilEdgeCases(t *testing.T) {
	t.Run("empty slices return allowed flag only", func(t *testing.T) {
		d := bindingFrom(nil, nil, true)
		if !d.OK || d.Limit != 0 || d.Remaining != 0 || d.RetryAfter != 0 {
			t.Errorf("bindingFrom(nil, nil, true) = %+v, want only OK=true", d)
		}
	})

	t.Run("secondsUntil boundary cases", func(t *testing.T) {
		cases := []struct {
			name    string
			deficit float64
			rate    float64
			want    int
		}{
			{name: "zero deficit", deficit: 0, rate: 10, want: 0},
			{name: "negative deficit", deficit: -2, rate: 10, want: 0},
			{name: "non-positive rate fallback", deficit: 1, rate: 0, want: 1},
			{name: "fractional rounds up", deficit: 0.1, rate: 10, want: 1},
			{name: "exact integer", deficit: 10, rate: 5, want: 2},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := secondsUntil(tc.deficit, tc.rate); got != tc.want {
					t.Errorf("secondsUntil(%v, %v) = %d, want %d", tc.deficit, tc.rate, got, tc.want)
				}
			})
		}
	})
}

type coverageStubStore struct {
	take func(ctx context.Context, reqs []StoreRequest) (bool, []StoreState, error)
}

func (s coverageStubStore) Take(ctx context.Context, reqs []StoreRequest) (bool, []StoreState, error) {
	return s.take(ctx, reqs)
}

func TestStoreStateMismatchAndPrometheusGaugesAndLogRate(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

	t.Run("logRate throttles within 10s window", func(t *testing.T) {
		var lr logRate
		if !lr.allow(now) {
			t.Fatal("first allow should succeed")
		}
		if lr.allow(now.Add(9 * time.Second)) {
			t.Error("allow at +9s should be throttled")
		}
		if !lr.allow(now.Add(10 * time.Second)) {
			t.Error("allow at +10s should succeed")
		}
	})

	t.Run("mismatched store state length falls back and consecutive errors open breaker", func(t *testing.T) {
		reg := metrics.New("test", time.Now())
		var warns int
		var failWithErr bool
		st := coverageStubStore{
			take: func(_ context.Context, _ []StoreRequest) (bool, []StoreState, error) {
				if failWithErr {
					return false, nil, errors.New("store down")
				}
				// Return wrong length (1 instead of 2) to exercise backend-bug fallback.
				return true, []StoreState{{Tokens: 5}}, nil
			},
		}
		l := New(Config{
			Now:   func() time.Time { return now },
			Store: st,
			LogWarn: func(_ string, _ error) {
				warns++
			},
		}, reg)

		var upBefore bytes.Buffer
		l.writeStoreUp(&upBefore)
		if !strings.Contains(upBefore.String(), "olivares_http_ratelimit_store_up 1\n") {
			t.Errorf("store_up before failures = %q, want 1", upBefore.String())
		}

		// Mismatched response triggers per-node fallback and records a failure.
		if d := l.Allow(context.Background(), "tn:t1", TierDefault, ClassRead); !d.OK {
			t.Fatalf("mismatch fallback allow denied: %+v", d)
		}
		if l.storeFails.Load() != 1 {
			t.Errorf("storeFails after mismatch = %d, want 1", l.storeFails.Load())
		}

		// Three consecutive store errors trip the breaker (storeFailThreshold == 3).
		failWithErr = true
		for i := 0; i < storeFailThreshold; i++ {
			d := l.Allow(context.Background(), "tn:t1", TierDefault, ClassRead)
			if !d.OK {
				t.Fatalf("fallback allow %d denied: %+v", i, d)
			}
		}

		var upAfter bytes.Buffer
		l.writeStoreUp(&upAfter)
		if !strings.Contains(upAfter.String(), "olivares_http_ratelimit_store_up 0\n") {
			t.Errorf("store_up after breaker open = %q, want 0", upAfter.String())
		}

		var activeBuf bytes.Buffer
		l.writeActiveBuckets(&activeBuf)
		if !strings.Contains(activeBuf.String(), "olivares_http_ratelimit_active_buckets 2\n") {
			t.Errorf("active_buckets = %q, want 2", activeBuf.String())
		}
		_ = warns
	})

	t.Run("store error invokes LogWarn throttled once per 10s", func(t *testing.T) {
		var warns int
		st := coverageStubStore{
			take: func(_ context.Context, _ []StoreRequest) (bool, []StoreState, error) {
				return false, nil, errors.New("backend down")
			},
		}
		l := New(Config{
			Now:   func() time.Time { return now },
			Store: st,
			LogWarn: func(_ string, _ error) {
				warns++
			},
		}, nil)
		_ = l.Allow(context.Background(), "tn:t1", TierDefault, ClassRead)
		_ = l.Allow(context.Background(), "tn:t1", TierDefault, ClassRead)
		if warns != 1 {
			t.Errorf("warns = %d, want 1 (throttled within 10s)", warns)
		}
	})

	t.Run("StaticTierResolver falls back on unknown tier", func(t *testing.T) {
		l := New(Config{
			Resolver: StaticTierResolver{
				model.TenantID("t-pro"):     TierPro,
				model.TenantID("t-unknown"): "no-such-tier",
			},
		}, nil)
		if got := l.TierFor(model.TenantID("t-pro")); got != TierPro {
			t.Errorf("TierFor(t-pro) = %q, want %q", got, TierPro)
		}
		if got := l.TierFor(model.TenantID("t-unknown")); got != TierDefault {
			t.Errorf("TierFor(t-unknown) = %q, want %q", got, TierDefault)
		}
		if got := l.TierFor(model.TenantID("t-absent")); got != TierDefault {
			t.Errorf("TierFor(t-absent) = %q, want %q", got, TierDefault)
		}
	})
}
