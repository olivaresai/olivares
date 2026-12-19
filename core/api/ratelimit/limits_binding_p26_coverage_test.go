// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package ratelimit

import (
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

func TestStaticTierResolverTierP26(t *testing.T) {
	tidPro := model.TenantID("tn_pro")
	tidMissing := model.TenantID("tn_missing")
	r := StaticTierResolver{
		tidPro: TierPro,
	}
	if got := r.Tier(tidPro); got != TierPro {
		t.Errorf("Tier(tn_pro) = %q, want %q", got, TierPro)
	}
	if got := r.Tier(tidMissing); got != "" {
		t.Errorf("Tier(tn_missing) = %q, want empty", got)
	}
	var nilResolver StaticTierResolver
	if got := nilResolver.Tier(tidPro); got != "" {
		t.Errorf("nilResolver.Tier = %q, want empty", got)
	}
}

func TestDeriveIdleTTLP26(t *testing.T) {
	// Default tiers have burst/rate = 2s, so 2x+1s = 5s -> clamped to 60s floor.
	if got := deriveIdleTTL(DefaultTiers()); got != 60*time.Second {
		t.Errorf("deriveIdleTTL(DefaultTiers) = %v, want 60s", got)
	}

	// A tier with burst/rate = 50s -> 2*50s + 1s = 101s.
	custom := map[string]TierLimits{
		"slow": {
			PerClass: map[EndpointClass]Limit{
				ClassRead: {Rate: 1, Burst: 50},
			},
			Total: Limit{Rate: 2, Burst: 10},
		},
	}
	if got := deriveIdleTTL(custom); got != 101*time.Second {
		t.Errorf("deriveIdleTTL(custom) = %v, want 101s", got)
	}

	// Zero-rate entries are ignored; floor still applies.
	degenerate := map[string]TierLimits{
		"zero": {
			Total: Limit{Rate: 0, Burst: 1000},
		},
	}
	if got := deriveIdleTTL(degenerate); got != 60*time.Second {
		t.Errorf("deriveIdleTTL(degenerate) = %v, want 60s", got)
	}
}

func TestNormalizeAndLimitsForP26(t *testing.T) {
	l := New(Config{
		Tiers: map[string]TierLimits{
			TierDefault: {
				PerClass: map[EndpointClass]Limit{
					ClassRead:  {Rate: 30, Burst: 60},
					ClassWrite: {Rate: 0, Burst: 10}, // invalid rate -> hardFloor
				},
				Total: Limit{Rate: 50, Burst: 0.5}, // invalid burst < 1 -> hardFloor
			},
		},
		DefaultTier: TierDefault,
	}, nil)

	if got := l.normalize(Limit{Rate: 5, Burst: 1}); got != (Limit{Rate: 5, Burst: 1}) {
		t.Errorf("normalize(valid) = %+v, want {5 1}", got)
	}
	if got := l.normalize(Limit{Rate: 0, Burst: 10}); got != hardFloor {
		t.Errorf("normalize(zero rate) = %+v, want hardFloor %+v", got, hardFloor)
	}
	if got := l.normalize(Limit{Rate: 10, Burst: 0.9}); got != hardFloor {
		t.Errorf("normalize(burst<1) = %+v, want hardFloor %+v", got, hardFloor)
	}

	clsRead, totRead := l.limitsFor(TierDefault, ClassRead)
	if clsRead != (Limit{Rate: 30, Burst: 60}) || totRead != hardFloor {
		t.Errorf("limitsFor(default, read) = (%+v, %+v), want ({30 60}, hardFloor)", clsRead, totRead)
	}

	clsWrite, totWrite := l.limitsFor("unknown_tier", ClassWrite)
	if clsWrite != hardFloor || totWrite != hardFloor {
		t.Errorf("limitsFor(unknown, write) = (%+v, %+v), want (hardFloor, hardFloor)", clsWrite, totWrite)
	}
}

func TestReqsForP26(t *testing.T) {
	l := New(DefaultConfig(), nil)
	reqs := l.reqsFor("tn:alpha", TierPro, ClassWrite)
	if len(reqs) != 2 {
		t.Fatalf("reqsFor len = %d, want 2", len(reqs))
	}
	if reqs[0].key != "tn:alpha|write" || reqs[0].lim != (Limit{Rate: 80, Burst: 160}) {
		t.Errorf("reqs[0] = %+v, want key tn:alpha|write lim {80 160}", reqs[0])
	}
	if reqs[1].key != "tn:alpha|*" || reqs[1].lim != (Limit{Rate: 250, Burst: 500}) {
		t.Errorf("reqs[1] = %+v, want key tn:alpha|* lim {250 500}", reqs[1])
	}
}

func TestBindingDecisionP26(t *testing.T) {
	// Empty states returns minimal Decision with OK=allowed.
	empty := bindingDecision(nil, true)
	if !empty.OK || empty.Limit != 0 || empty.Remaining != 0 || empty.RetryAfter != 0 {
		t.Errorf("bindingDecision(nil, true) = %+v, want {OK:true}", empty)
	}

	// Allowed: picks the tighter bucket (fewer tokens left).
	statesAllowed := []bstate{
		{b: &bucket{tokens: 15.8}, lim: Limit{Rate: 10, Burst: 20}},
		{b: &bucket{tokens: 3.7}, lim: Limit{Rate: 2, Burst: 10}},
	}
	dec := bindingDecision(statesAllowed, true)
	if !dec.OK || dec.Limit != 10 || dec.Remaining != 3 || dec.RetryAfter != 0 || dec.Reset != 4 {
		t.Errorf("bindingDecision(allowed) = %+v, want {OK:true Limit:10 Remaining:3 RetryAfter:0 Reset:4}", dec)
	}

	// Denied: picks the bucket with fewest tokens and computes RetryAfter >= 1.
	statesDenied := []bstate{
		{b: &bucket{tokens: 5.0}, lim: Limit{Rate: 10, Burst: 20}},
		{b: &bucket{tokens: 0.2}, lim: Limit{Rate: 0.4, Burst: 5}},
	}
	den := bindingDecision(statesDenied, false)
	if den.OK || den.Limit != 5 || den.Remaining != 0 || den.RetryAfter != 2 || den.Reset != 12 {
		t.Errorf("bindingDecision(denied) = %+v, want {OK:false Limit:5 Remaining:0 RetryAfter:2 Reset:12}", den)
	}
}
