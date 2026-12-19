// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/toolinstall"
)

func TestReleaseChannelSelectionP50(t *testing.T) {
	if got := releaseChannel("grok"); got != toolinstall.ChannelStable {
		t.Fatalf("releaseChannel(\"grok\") = %q, want %q", got, toolinstall.ChannelStable)
	}
	for _, driver := range []string{"claude", "codex", "gemini", "opencode", ""} {
		if got := releaseChannel(driver); got != toolinstall.ChannelLatest {
			t.Errorf("releaseChannel(%q) = %q, want %q", driver, got, toolinstall.ChannelLatest)
		}
	}
}

func TestNewestReleasesReturnsIsolatedCopyP50(t *testing.T) {
	m := &Module{}
	empty := m.newestReleases()
	if len(empty) != 0 {
		t.Fatalf("expected empty map for nil cache, got %v", empty)
	}

	checkedAt := time.Date(2026, 8, 1, 9, 30, 0, 0, time.UTC)
	m.newest = map[string]newestRelease{
		"codex": {Version: "1.2.3", CheckedAt: checkedAt},
		"grok":  {Version: "0.9.0", CheckedAt: checkedAt, Error: "rate limited"},
	}

	snap := m.newestReleases()
	if len(snap) != 2 || snap["codex"].Version != "1.2.3" || snap["grok"].Error != "rate limited" {
		t.Fatalf("unexpected newestReleases snapshot: %+v", snap)
	}

	// Mutating the returned copy must not affect the module's internal cache.
	snap["codex"] = newestRelease{Version: "9.9.9"}
	delete(snap, "grok")
	snap["injected"] = newestRelease{Version: "0.0.1"}

	again := m.newestReleases()
	if len(again) != 2 || again["codex"].Version != "1.2.3" || again["grok"].Version != "0.9.0" {
		t.Fatalf("internal cache was mutated through snapshot: %+v", again)
	}
}

func TestSameFileIdentityChecksP50(t *testing.T) {
	dir := t.TempDir()
	pathA := filepath.Join(dir, "tool-a")
	pathB := filepath.Join(dir, "tool-b")
	if err := os.WriteFile(pathA, []byte("v1"), 0o600); err != nil {
		t.Fatalf("WriteFile A: %v", err)
	}
	if err := os.WriteFile(pathB, []byte("v1"), 0o600); err != nil {
		t.Fatalf("WriteFile B: %v", err)
	}

	infoA1, err := os.Stat(pathA)
	if err != nil {
		t.Fatalf("Stat A1: %v", err)
	}
	infoA2, err := os.Stat(pathA)
	if err != nil {
		t.Fatalf("Stat A2: %v", err)
	}
	infoB, err := os.Stat(pathB)
	if err != nil {
		t.Fatalf("Stat B: %v", err)
	}

	if sameFile(nil, infoA1) || sameFile(infoA1, nil) || sameFile(nil, nil) {
		t.Fatal("sameFile must return false when either FileInfo is nil")
	}
	if !sameFile(infoA1, infoA2) {
		t.Fatal("sameFile returned false for identical file stats")
	}
	if sameFile(infoA1, infoB) {
		t.Fatal("sameFile returned true for two distinct files")
	}

	if err := os.WriteFile(pathA, []byte("v1-updated-longer"), 0o600); err != nil {
		t.Fatalf("rewrite A: %v", err)
	}
	infoA3, err := os.Stat(pathA)
	if err != nil {
		t.Fatalf("Stat A3: %v", err)
	}
	if sameFile(infoA1, infoA3) {
		t.Fatal("sameFile returned true after file size changed")
	}
}

func TestTrackAndUntrackGroupConcurrentP50(t *testing.T) {
	m := &Module{}
	// Untracking from a nil map must be a safe no-op.
	m.untrackGroup(99999)

	const workers = 12
	var wg sync.WaitGroup
	for i := 1; i <= workers; i++ {
		pgid := 50000 + i
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			m.trackGroup(id, "ollama")
			if id%2 == 0 {
				m.untrackGroup(id)
			}
		}(pgid)
	}
	wg.Wait()

	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.groups) != workers/2 {
		t.Fatalf("len(m.groups) = %d, want %d", len(m.groups), workers/2)
	}
	for i := 1; i <= workers; i++ {
		pgid := 50000 + i
		_, present := m.groups[pgid]
		want := i%2 != 0
		if present != want {
			t.Errorf("pgid %d present=%v, want %v", pgid, present, want)
		}
	}
}

func TestCloseWithinCompletesBeforeDeadlineAndRespectsCancelP50(t *testing.T) {
	ctx1, cancel1 := context.WithCancel(context.Background())
	m1 := &Module{ctx: ctx1, cancel: cancel1}
	if err := m1.CloseWithin(context.Background()); err != nil {
		t.Fatalf("CloseWithin on idle module returned error: %v", err)
	}

	ctx2, cancel2 := context.WithCancel(context.Background())
	m2 := &Module{ctx: ctx2, cancel: cancel2}
	release := make(chan struct{})
	m2.wg.Add(1)
	go func() {
		defer m2.wg.Done()
		<-release
	}()
	defer close(release)

	expiredCtx, expiredCancel := context.WithCancel(context.Background())
	expiredCancel()
	err := m2.CloseWithin(expiredCtx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("CloseWithin with canceled ctx = %v, want context.Canceled", err)
	}
}
