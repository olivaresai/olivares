// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"context"
	"errors"
	"sort"
	"sync"
	"testing"
	"time"
)

// newestResolver stands in for the vendors' release channels: it records each driver it
// was asked about and answers from a table.
type newestResolver struct {
	mu         sync.Mutex
	asked      []string
	answers    map[string]string
	failures   map[string]error
	noDeadline bool // some call carried no deadline
	calls      chan string
}

func (r *newestResolver) resolve(ctx context.Context, driver string) (string, error) {
	r.mu.Lock()
	r.asked = append(r.asked, driver)
	_, ok := ctx.Deadline()
	r.noDeadline = r.noDeadline || !ok
	answer, failure := r.answers[driver], r.failures[driver]
	r.mu.Unlock()
	if r.calls != nil {
		select {
		case r.calls <- driver:
		default:
		}
	}
	return answer, failure
}

func (r *newestResolver) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.asked)
}

func newestOf(t *testing.T, body map[string]any, driver string) map[string]any {
	t.Helper()
	all, ok := body["newest_releases"].(map[string]any)
	if !ok {
		t.Fatalf("inventory has no newest_releases: %v", body)
	}
	row, _ := all[driver].(map[string]any)
	return row
}

// Reading the inventory never reaches a release channel: it answers from the cache the
// background refresh fills, and an empty cache is an empty map, not a check.
func TestInventoryNewestReleaseIsReadFromTheCacheOnly(t *testing.T) {
	r := &newestResolver{answers: map[string]string{"claude": "9.9.9", "codex": "0.200.0"}}
	var m *Module
	call, _ := newSignInServer(t, func(mod *Module, _ string) {
		m = mod
		mod.resolveNewest = r.resolve
	})
	status, body := call("GET", "/v1/m/agenttools/inventory", nil)
	if status != 200 {
		t.Fatalf("inventory status %d: %v", status, body)
	}
	if row := newestOf(t, body, "claude"); row != nil {
		t.Fatalf("cold cache answered %v; want no entry until the refresh ran", row)
	}
	if r.count() != 0 {
		t.Fatalf("the inventory read asked a release channel %d times", r.count())
	}

	m.refreshNewest(t.Context())
	asked := r.count()
	if asked == 0 {
		t.Fatal("the refresh asked no release channel")
	}
	status, body = call("GET", "/v1/m/agenttools/inventory", nil)
	if status != 200 {
		t.Fatalf("inventory status %d: %v", status, body)
	}
	row := newestOf(t, body, "claude")
	if row["version"] != "9.9.9" || row["checked_at"] == nil || row["error"] != nil {
		t.Fatalf("claude newest = %v; want version 9.9.9 with checked_at and no error", row)
	}
	if row := newestOf(t, body, "codex"); row["version"] != "0.200.0" {
		t.Fatalf("codex newest = %v", row)
	}
	if r.count() != asked {
		t.Fatalf("the second inventory read asked a release channel (%d calls, want %d)", r.count(), asked)
	}
	if r.noDeadline {
		t.Fatal("a release check ran without a deadline")
	}
}

// Only tools installed on this node are checked: the session launch resolver finds them,
// or the managed inventory holds them. A tool without an installer is never asked.
func TestNewestReleaseRefreshChecksOnlyInstalledTools(t *testing.T) {
	r := &newestResolver{answers: map[string]string{}}
	var m *Module
	newSignInServer(t, func(mod *Module, bin string) {
		m = mod
		mod.resolveNewest = r.resolve
		// claude and codex have stubs in bin; the rest resolve to nothing.
		mod.SetProgramResolver(func(driver string) string {
			if driver == "claude" || driver == "codex" {
				return bin + "/" + driver
			}
			return ""
		})
	})
	m.refreshNewest(t.Context())
	got := append([]string(nil), r.asked...)
	sort.Strings(got)
	if len(got) != 2 || got[0] != "claude" || got[1] != "codex" {
		t.Fatalf("checked %v; want exactly [claude codex]", got)
	}
}

// A failed check keeps the last good answer and says why the new one failed, so a
// network error never hides an update the engine already knew about.
func TestNewestReleaseFailedRefreshKeepsLastVersion(t *testing.T) {
	r := &newestResolver{answers: map[string]string{"claude": "9.9.9"}}
	var m *Module
	call, _ := newSignInServer(t, func(mod *Module, _ string) {
		m = mod
		mod.resolveNewest = r.resolve
	})
	m.refreshNewest(t.Context())
	r.mu.Lock()
	r.failures = map[string]error{"claude": errors.New("release channel unreachable")}
	r.mu.Unlock()
	m.refreshNewest(t.Context())
	_, body := call("GET", "/v1/m/agenttools/inventory", nil)
	row := newestOf(t, body, "claude")
	if row["version"] != "9.9.9" || row["error"] != "release channel unreachable" {
		t.Fatalf("claude newest after a failed check = %v; want the last version and the error", row)
	}
}

// The background refresh runs at once and then on its interval, and stops with the module.
func TestNewestReleaseBackgroundRefreshRunsOnItsInterval(t *testing.T) {
	r := &newestResolver{answers: map[string]string{"claude": "9.9.9"}, calls: make(chan string, 64)}
	var m *Module
	newSignInServer(t, func(mod *Module, _ string) {
		m = mod
		mod.resolveNewest = r.resolve
		mod.SetProgramResolver(func(driver string) string {
			if driver == "claude" {
				return "/bin/sh"
			}
			return ""
		})
	})
	m.StartNewestReleaseRefresh(10 * time.Millisecond)
	for i := range 2 {
		select {
		case <-r.calls:
		case <-time.After(30 * time.Second):
			t.Fatalf("refresh %d never ran", i+1)
		}
	}
	m.Close()
	after := r.count()
	time.Sleep(50 * time.Millisecond)
	if r.count() != after {
		t.Fatalf("the refresh kept running after Close (%d calls, then %d)", after, r.count())
	}
}
