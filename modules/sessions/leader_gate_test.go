// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/olivaresai/olivares/core/store"
)

// A start waits for a gate that opens by itself, and not longer than its request can: then it is
// refused with the words that say why, and with when to ask again. A gate that another server's
// leadership closed refuses at once.
func TestAStartWaitsOnlyForAGateThatOpensByItself(t *testing.T) {
	busy := takingOver("this server has just taken over; try again in a few seconds")
	for _, tc := range []struct {
		name  string
		why   error
		soon  bool
		opens time.Duration // 0: it does not open
		want  error
		after time.Duration
	}{
		{"open", nil, false, 0, nil, 0},
		{"opens in time", busy, true, 3 * time.Second, nil, 3 * time.Second},
		{"opens too late", busy, true, time.Minute, busy, leaderGateWait},
		{"another server leads", store.ErrNotLeader, false, 3 * time.Second, store.ErrNotLeader, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var g leaderGate
				g.set(tc.why, tc.soon)
				if tc.opens > 0 {
					time.AfterFunc(tc.opens, func() { g.set(nil, false) })
				}
				begun := time.Now()
				_, left, err := g.enter(t.Context(), "tenant|run")
				defer left()
				if took := time.Since(begun); !errors.Is(err, tc.want) || took != tc.after {
					t.Fatalf("enter = %v after %v, want %v after %v", err, took, tc.want, tc.after)
				}
				if starting := g.starting(); (starting == 1) != (err == nil) {
					t.Fatalf("%d starts counted after enter = %v", starting, err)
				}
			})
		})
	}
	if seconds, passes := RetryAfter(fmt.Errorf("start: %w", busy)); !passes || seconds != int(leaderGateWait/time.Second) {
		t.Fatalf("RetryAfter = %d, %v; want the gate's own wait", seconds, passes)
	}
	if _, passes := RetryAfter(store.ErrNotLeader); passes {
		t.Fatal("a server that does not lead says that it will soon")
	}
	var answer *runErr
	if !errors.As(launchRefusal("session launch", busy), &answer) || answer.status != http.StatusServiceUnavailable || answer.msg != busy.Error() {
		t.Fatalf("the launch's answer = %+v, want 503 with the gate's words", answer)
	}
	if err := launchRefusal("session launch", fmt.Errorf("start: %w", store.ErrNotLeader)); err != store.ErrNotLeader { //nolint:errorlint // the very sentinel: the API maps it to not_leader
		t.Fatalf("the launch's answer = %v, want the store's own", err)
	}
}

// A start whose request ends while it waits for the gate does not go on when it opens.
func TestAStartWhoseRequestEndsLeavesTheGate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var g leaderGate
		busy := takingOver("busy")
		g.set(busy, true)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		_, left, err := g.enter(ctx, "tenant|run")
		left()
		if !errors.Is(err, busy) || g.starting() != 0 {
			t.Fatalf("enter = %v with %d starts counted, want the gate's refusal and none", err, g.starting())
		}
	})
}

// The starts that have entered are ended together when another server takes over, except those
// whose process the registry already knows, which are ended there.
func TestTheGateEndsTheStartsWhoseProcessNobodyKnowsYet(t *testing.T) {
	var g leaderGate
	making, leftMaking, err := g.enter(t.Context(), "tenant|making")
	if err != nil {
		t.Fatal(err)
	}
	made, leftMade, err := g.enter(t.Context(), "tenant|made")
	if err != nil {
		t.Fatal(err)
	}
	g.launched("tenant|made")
	g.cancelStarts()
	if making.Err() == nil || made.Err() != nil || g.starting() != 1 {
		t.Fatalf("making ended: %v, made ended: %v, %d still counted; want the first ended, the second not, and one", making.Err(), made.Err(), g.starting())
	}
	leftMaking()
	leftMade()
	leftMade()
	if g.starting() != 0 || made.Err() == nil {
		t.Fatalf("%d starts counted after both left, and the context of the second: %v", g.starting(), made.Err())
	}
}
