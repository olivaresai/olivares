// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// pinnableClock is the system clock until a test pins it to one instant.
type pinnableClock struct{ pinned atomic.Int64 }

func (c *pinnableClock) Now() model.Timestamp {
	if at := c.pinned.Load(); at != 0 {
		return model.NewTimestamp(time.Unix(0, at))
	}
	return model.NewTimestamp(time.Now())
}

// A delayed snapshot keeps only files last changed well before the message
// (checkpointRacyWindow). A file the tool changed just before the message can be kept only
// if it was read while the message waited, so a message's snapshot reads those first: a turn
// whose tool changed one file just before the message is complete when that file's read
// fits before the message goes on, though the snapshot ends after it.
//
// Nothing here waits for a duration. The snapshot reaches the read of the old file; there the
// test pins the module's clock one second after the recent file's change and fires the
// deadline itself (checkpointTimer), so the message goes on at that moment: the recent file
// is inside the window, the old one well before it. The old file is then read after the
// message went on, and judged.
func TestADelayedSnapshotReadsWhatChangedJustBeforeTheMessageFirst(t *testing.T) {
	clock := &pinnableClock{}
	n := newCheckpointNodeComposed(t, true, WithClock(clock))
	deadline := make(chan *fakeTimer, 1)
	n.m.rt.checkpointTimer = func(d time.Duration, f func()) runTimer {
		timer := &fakeTimer{d: d, fire: f}
		deadline <- timer
		return timer
	}
	var wentOn atomic.Bool
	pinned := make(chan error, 1)
	gate := make(chan struct{})
	var opened sync.Once
	open := func() { opened.Do(func() { close(gate) }) }
	t.Cleanup(open)
	n.m.rt.checkpointStep = func(stage, name string) {
		if stage != "file" || name != "a-old.txt" || !wentOn.CompareAndSwap(false, true) {
			return
		}
		info, err := os.Lstat(filepath.Join(n.b, "z-recent.txt"))
		if err != nil {
			pinned <- err
		} else if changed, ok := stampChangeTime(fileChangeStamp(info)); !ok {
			pinned <- errors.New("z-recent.txt has no change time")
		} else {
			clock.pinned.Store(changed.Add(time.Second).UnixNano())
			pinned <- nil
		}
		(<-deadline).trigger() // the message goes on now, at the pinned moment
		<-gate
	}
	n.warmed()
	n.write("a-old.txt", "old\n")
	n.aged()
	n.write("z-recent.txt", "recent\n") // just before the message: inside the window
	if !n.say("go") {
		t.Fatal("the session did not take the message")
	}
	if !wentOn.Load() {
		t.Fatal("the message did not go on before the snapshot read a-old.txt")
	}
	if err := <-pinned; err != nil {
		t.Fatal(err)
	}
	clock.pinned.Store(0)
	open()
	if state := n.delayedThenEnded(1); state != "complete" {
		t.Errorf("turn 1, whose z-recent.txt changed a second before the message and fit in the wait, is %q, want complete", state)
	}
}
