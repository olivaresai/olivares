// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestEngineLoopLifecycleCoverage(t *testing.T) {
	t.Run("nil loop stop returns nil", func(t *testing.T) {
		var l *engineLoop
		if err := l.stop(context.Background()); err != nil {
			t.Fatalf("(*engineLoop)(nil).stop() = %v, want nil", err)
		}
	})

	t.Run("Go cancels work and stop waits for exit", func(t *testing.T) {
		l := newEngineLoop("test-worker")
		started := make(chan struct{})
		exited := make(chan struct{})
		l.Go(func(ctx context.Context) {
			close(started)
			<-ctx.Done()
			close(exited)
		})
		<-started

		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := l.stop(ctx); err != nil {
			t.Fatalf("stop() = %v, want nil", err)
		}
		select {
		case <-exited:
		default:
			t.Fatal("stop() returned before goroutine exited")
		}
	})

	t.Run("track waits until done channel closes", func(t *testing.T) {
		l := newEngineLoop("tracked-worker")
		done := make(chan struct{})
		l.track(done)

		stopErr := make(chan error, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			stopErr <- l.stop(ctx)
		}()

		close(done)
		if err := <-stopErr; err != nil {
			t.Fatalf("stop() = %v, want nil", err)
		}
	})

	t.Run("Go and track after stop are no-ops", func(t *testing.T) {
		l := newEngineLoop("already-stopped")
		if err := l.stop(context.Background()); err != nil {
			t.Fatalf("stop() = %v, want nil", err)
		}
		var ran atomic.Bool
		l.Go(func(context.Context) {
			ran.Store(true)
		})
		neverClosed := make(chan struct{})
		l.track(neverClosed)

		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		if err := l.stop(ctx); err != nil {
			t.Fatalf("second stop() = %v, want nil", err)
		}
		if ran.Load() {
			t.Fatal("Go ran callback after loop was stopped")
		}
	})

	t.Run("stop returns timeout error naming loop when work hangs", func(t *testing.T) {
		l := newEngineLoop("hung-loop")
		release := make(chan struct{})
		defer close(release)
		l.track(release)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
		defer cancel()
		err := l.stop(ctx)
		if err == nil {
			t.Fatal("stop() = nil, want deadline error")
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("stop() error = %v, want context.DeadlineExceeded", err)
		}
		if !strings.Contains(err.Error(), "hung-loop") {
			t.Errorf("stop() error = %q, want loop name %q", err.Error(), "hung-loop")
		}
	})
}

func TestWaitStoppedCoverage(t *testing.T) {
	cases := []struct {
		name         string
		closeFirst   bool
		cancelCtx    bool
		wantErr      bool
		wantSubstr   string
		wantSentinel error
	}{
		{
			name:       "already finished with active context",
			closeFirst: true,
			cancelCtx:  false,
			wantErr:    false,
		},
		{
			name:       "already finished with canceled context prefers finished",
			closeFirst: true,
			cancelCtx:  true,
			wantErr:    false,
		},
		{
			name:         "canceled before finished returns named error",
			closeFirst:   false,
			cancelCtx:    true,
			wantErr:      true,
			wantSubstr:   "sampler",
			wantSentinel: context.Canceled,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			finished := make(chan struct{})
			if tc.closeFirst {
				close(finished)
			}
			ctx, cancel := context.WithCancel(context.Background())
			if tc.cancelCtx {
				cancel()
			} else {
				defer cancel()
			}
			err := waitStopped(ctx, "sampler", finished)
			if tc.wantErr {
				if err == nil {
					t.Fatal("waitStopped() = nil, want error")
				}
				if tc.wantSentinel != nil && !errors.Is(err, tc.wantSentinel) {
					t.Errorf("waitStopped() = %v, want sentinel %v", err, tc.wantSentinel)
				}
				if tc.wantSubstr != "" && !strings.Contains(err.Error(), tc.wantSubstr) {
					t.Errorf("waitStopped() = %q, want substring %q", err.Error(), tc.wantSubstr)
				}
				return
			}
			if err != nil {
				t.Fatalf("waitStopped() = %v, want nil", err)
			}
		})
	}
}

func TestCloseWithinCoverage(t *testing.T) {
	boom := errors.New("disk full")

	t.Run("no steps returns nil", func(t *testing.T) {
		if err := closeWithin(time.Second); err != nil {
			t.Fatalf("closeWithin() = %v, want nil", err)
		}
	})

	t.Run("all steps succeed", func(t *testing.T) {
		err := closeWithin(time.Second,
			closeStep{name: "alpha", close: func() error { return nil }},
			closeStep{name: "beta", close: func() error { return nil }},
		)
		if err != nil {
			t.Fatalf("closeWithin() = %v, want nil", err)
		}
	})

	t.Run("step error is wrapped with step name", func(t *testing.T) {
		err := closeWithin(time.Second,
			closeStep{name: "ok-step", close: func() error { return nil }},
			closeStep{name: "bad-step", close: func() error { return boom }},
		)
		if !errors.Is(err, boom) {
			t.Fatalf("closeWithin() = %v, want wrapped %v", err, boom)
		}
		if !strings.Contains(err.Error(), "bad-step") {
			t.Errorf("closeWithin() = %q, want step name %q", err.Error(), "bad-step")
		}
	})

	t.Run("timeout names only unfinished step", func(t *testing.T) {
		release := make(chan struct{})
		defer close(release)
		err := closeWithin(15*time.Millisecond,
			closeStep{name: "fast-step", close: func() error { return nil }},
			closeStep{name: "slow-step", close: func() error { <-release; return nil }},
		)
		if err == nil {
			t.Fatal("closeWithin() = nil, want timeout error")
		}
		if !strings.Contains(err.Error(), "slow-step") {
			t.Errorf("closeWithin() = %q, want slow-step named", err.Error())
		}
		if strings.Contains(err.Error(), "fast-step") {
			t.Errorf("closeWithin() = %q, did not expect fast-step named", err.Error())
		}
	})
}

func TestBoundOrCoverage(t *testing.T) {
	cases := []struct {
		name string
		d    time.Duration
		def  time.Duration
		want time.Duration
	}{
		{name: "positive overrides default", d: 250 * time.Millisecond, def: 5 * time.Second, want: 250 * time.Millisecond},
		{name: "zero falls back to default", d: 0, def: 5 * time.Second, want: 5 * time.Second},
		{name: "negative falls back to default", d: -time.Second, def: 3 * time.Second, want: 3 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := boundOr(tc.d, tc.def); got != tc.want {
				t.Errorf("boundOr(%v, %v) = %v, want %v", tc.d, tc.def, got, tc.want)
			}
		})
	}
}
