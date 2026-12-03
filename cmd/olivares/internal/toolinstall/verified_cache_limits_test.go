// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package toolinstall

import (
	"os"
	"sync"
	"testing"
	"time"
)

// A kept verdict holds while the release's identity is unchanged, and the identity holds
// only while a later write is sure to stamp another change time. Three cases break that,
// and each one fails closed: the release is checked in full again.
//   - A write(2) that stalls mid-copy is stamped at its start, so bytes can land after the
//     check with the change time the key holds; nothing can see that, so a verdict is kept
//     for a bounded time only.
//   - A wall clock stepped back after a verdict was kept can stamp a later write with a
//     change time the key holds; a step back is seen against the monotonic clock.
//   - A filesystem whose change times the local kernel does not stamp (FUSE, 9p, a network
//     filesystem, vfat, where user space sets them) never has a verdict kept.
// The cache's clock is a test's own here (steppedClock), so no test waits for an hour.

// steppedClock is a wall clock and a monotonic reading that a test moves.
type steppedClock struct {
	mu   sync.Mutex
	wall time.Time
	mono time.Duration
}

func (c *steppedClock) now() (time.Time, time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.wall, c.mono
}

// pass moves the wall clock by wall and the monotonic clock by mono.
func (c *steppedClock) pass(wall, mono time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.wall, c.mono = c.wall.Add(wall), c.mono+mono
}

// keptArchive installs the release-archive fixture behind a cache on a steppedClock, and
// returns once a read has kept its verdict (a second read hashes nothing).
func keptArchive(t *testing.T) (*Engine, RequestV2, *steppedClock) {
	t.Helper()
	engine, req, plan, _ := cachedArchiveInstall(t)
	clock := &steppedClock{wall: time.Now().Round(0)}
	engine.verified.clock = clock.now
	settle(t, plan.Selection.Destination.ReleaseDir)
	if n := hashesDuring(t, func() { archiveState(t, engine, req.DestRoot) }); n == 0 {
		t.Fatal("the first read did not check the release")
	}
	if n := hashesDuring(t, func() { archiveState(t, engine, req.DestRoot) }); n != 0 {
		t.Fatalf("the second read of an unchanged release hashed %d files, want a kept verdict", n)
	}
	return engine, req, clock
}

// readChecksInFull reports whether a read of the release hashed it, and fails unless the
// release still reads installed.
func readChecksInFull(t *testing.T, engine *Engine, req RequestV2) bool {
	t.Helper()
	var in Installed
	n := hashesDuring(t, func() { in = archiveState(t, engine, req.DestRoot) })
	if in.State != StateInstalled {
		t.Fatalf("the release reads %+v, want installed", in)
	}
	return n > 0
}

// A verdict kept an hour ago is checked in full again: a write whose bytes landed after
// the check under the change time the key holds lives only that long.
func TestAKeptVerdictIsCheckedAgainOnceItIsOld(t *testing.T) {
	engine, req, clock := keptArchive(t)
	clock.pass(time.Hour, time.Hour)
	if !readChecksInFull(t, engine, req) {
		t.Fatal("a verdict kept an hour ago was read without a full check")
	}
	if readChecksInFull(t, engine, req) {
		t.Fatal("the verdict the full check made was not kept again")
	}
}

// A wall clock stepped back after a verdict was kept drops it; one stepped forward does
// not, since a later write is then stamped later still.
func TestAKeptVerdictIsCheckedAgainWhenTheClockStepsBack(t *testing.T) {
	t.Run("stepped back", func(t *testing.T) {
		engine, req, clock := keptArchive(t)
		clock.pass(-time.Hour, time.Second)
		if !readChecksInFull(t, engine, req) {
			t.Fatal("a verdict kept before the wall clock stepped back an hour was read without a full check")
		}
	})
	t.Run("stepped forward", func(t *testing.T) {
		engine, req, clock := keptArchive(t)
		clock.pass(time.Minute, time.Second)
		if readChecksInFull(t, engine, req) {
			t.Fatal("a verdict kept before the wall clock stepped forward was checked in full again")
		}
	})
}

// A release on a filesystem whose change times the local kernel does not stamp is checked
// in full at every read: its identity cannot show a later write.
func TestAReleaseOnAFilesystemWithForeignChangeTimesIsNeverKept(t *testing.T) {
	engine, req, plan, _ := cachedArchiveInstall(t)
	engine.verified.localFS = func(*os.Root, string) bool { return false }
	settle(t, plan.Selection.Destination.ReleaseDir)
	for i := range 3 {
		if !readChecksInFull(t, engine, req) {
			t.Fatalf("read %d of a release whose change times are not the local kernel's was not checked in full", i)
		}
	}
}
