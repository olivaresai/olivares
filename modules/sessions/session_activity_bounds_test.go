// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestActivityAuditCacheWindowAndExpiryEviction(t *testing.T) {
	t.Parallel()
	cache := newActivityAuditCache(16, 15*time.Minute)
	base := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

	if cache.withinWindow("k1", base) {
		t.Fatal("empty cache reported key within window")
	}
	cache.record("k1", base)
	if !cache.withinWindow("k1", base.Add(14*time.Minute+59*time.Second)) {
		t.Fatal("fresh key must be suppressed within the audit window")
	}
	if cache.len() != 1 {
		t.Fatalf("cache len = %d, want 1", cache.len())
	}

	// Reading after the window expires returns false and evicts the stale entry.
	if cache.withinWindow("k1", base.Add(15*time.Minute)) {
		t.Fatal("expired key must not be suppressed")
	}
	if cache.len() != 0 {
		t.Fatalf("cache len after expired lookup = %d, want 0", cache.len())
	}
}

func TestActivityAuditCachePrunesExpiredEntriesOnRecord(t *testing.T) {
	t.Parallel()
	cache := newActivityAuditCache(128, 15*time.Minute)
	base := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

	for i := 0; i < 50; i++ {
		cache.record(fmt.Sprintf("old-%d", i), base.Add(time.Duration(i)*time.Second))
	}
	if cache.len() != 50 {
		t.Fatalf("cache len = %d, want 50", cache.len())
	}

	// Recording one fresh entry after the window elapses prunes all expired entries.
	later := base.Add(20 * time.Minute)
	cache.record("fresh", later)
	if cache.len() != 1 {
		t.Fatalf("cache len after pruning expired entries = %d, want 1", cache.len())
	}
	if !cache.withinWindow("fresh", later.Add(time.Minute)) {
		t.Fatal("fresh entry should remain active")
	}
}

func TestActivityAuditCacheEnforcesUpperBoundEvictingOldest(t *testing.T) {
	t.Parallel()
	const capLimit = 4
	cache := newActivityAuditCache(capLimit, 15*time.Minute)
	base := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

	for i := 0; i < 10; i++ {
		cache.record(fmt.Sprintf("k-%d", i), base.Add(time.Duration(i)*time.Second))
		if got := cache.len(); got > capLimit {
			t.Fatalf("step %d: cache len = %d, exceeds bound %d", i, got, capLimit)
		}
	}
	if got := cache.len(); got != capLimit {
		t.Fatalf("final cache len = %d, want %d", got, capLimit)
	}
	now := base.Add(10 * time.Second)
	for i := 0; i < 6; i++ {
		if cache.withinWindow(fmt.Sprintf("k-%d", i), now) {
			t.Errorf("oldest entry k-%d should have been evicted", i)
		}
	}
	for i := 6; i < 10; i++ {
		if !cache.withinWindow(fmt.Sprintf("k-%d", i), now) {
			t.Errorf("recent entry k-%d should still be retained", i)
		}
	}

	// Refreshing k-6 moves it ahead of k-7 so k-7 is evicted next.
	cache.record("k-6", base.Add(11*time.Second))
	cache.record("k-10", base.Add(12*time.Second))
	if cache.len() != capLimit {
		t.Fatalf("cache len after refresh + insert = %d, want %d", cache.len(), capLimit)
	}
	checkAt := base.Add(13 * time.Second)
	if !cache.withinWindow("k-6", checkAt) {
		t.Error("refreshed entry k-6 must be retained")
	}
	if cache.withinWindow("k-7", checkAt) {
		t.Error("oldest unrefreshed entry k-7 should have been evicted")
	}
}

func TestActivityAuditCacheConcurrentAccessBounded(t *testing.T) {
	t.Parallel()
	const capLimit = 64
	cache := newActivityAuditCache(capLimit, 15*time.Minute)
	base := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

	const workers = 12
	const iters = 200
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				now := base.Add(time.Duration(i) * time.Second)
				key := fmt.Sprintf("tenant\x00run-%d-%d\x00user-%d", worker, i, worker%4)
				_ = cache.withinWindow(key, now)
				cache.record(key, now)
				if got := cache.len(); got > capLimit {
					t.Errorf("cache len %d exceeded cap %d", got, capLimit)
				}
			}
		}(w)
	}
	wg.Wait()

	if got := cache.len(); got > capLimit {
		t.Fatalf("final cache len = %d, exceeds cap %d", got, capLimit)
	}
}

func TestModuleActivityAuditStoreConcurrentInit(t *testing.T) {
	t.Parallel()
	m := &Module{rt: &runtimeState{}}

	const workers = 16
	stores := make([]*activityAuditCache, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			s := m.activityAuditStore()
			stores[idx] = s
			s.record(fmt.Sprintf("session-%d", idx), time.Now())
		}(i)
	}
	wg.Wait()

	first := stores[0]
	if first == nil {
		t.Fatal("activityAuditStore returned nil")
	}
	if first.maxEntries != activityAuditMaxEntries || first.window != activityAuditWindow {
		t.Fatalf("store config = (%d, %v), want (%d, %v)", first.maxEntries, first.window, activityAuditMaxEntries, activityAuditWindow)
	}
	for i := 1; i < workers; i++ {
		if stores[i] != first {
			t.Fatalf("worker %d received distinct cache instance", i)
		}
	}
}
