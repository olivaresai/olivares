// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// engineLoop is work the engine runs beside its runtime for its whole life, and that reads or
// writes the store: the retirement pump, the host metrics sampler, the HA leader-label publisher,
// the naming of legacy provider profiles. Close cancels it and waits for it before it closes the
// store, so it never reports a clean close while one of them still holds a connection.
type engineLoop struct {
	name   string
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	// mu orders an Add against stop: work that arrives after stop (a promotion while the engine
	// stops) is not added, so no Add races the Wait; its context is canceled and it ends at once.
	mu      sync.Mutex
	stopped bool
}

// add counts one more piece of work, unless the loop has stopped.
func (l *engineLoop) add() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stopped {
		return false
	}
	l.wg.Add(1)
	return true
}

// newEngineLoop returns a loop named for the errors Close reports, on a context the engine owns.
func newEngineLoop(name string) *engineLoop {
	ctx, cancel := context.WithCancel(context.Background())
	return &engineLoop{name: name, ctx: ctx, cancel: cancel}
}

// Go runs run on the loop's context; stop waits for it to return.
func (l *engineLoop) Go(run func(ctx context.Context)) {
	if !l.add() {
		return
	}
	go func() {
		defer l.wg.Done()
		run(l.ctx)
	}()
}

// track makes stop wait for work started elsewhere on the loop's context, until done closes.
func (l *engineLoop) track(done <-chan struct{}) {
	if !l.add() {
		return
	}
	go func() {
		defer l.wg.Done()
		<-done
	}()
}

// stop cancels the loop and waits for its work until ctx ends; a nil loop was never started.
func (l *engineLoop) stop(ctx context.Context) error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	l.stopped = true
	l.mu.Unlock()
	l.cancel()
	finished := make(chan struct{})
	go func() {
		l.wg.Wait()
		close(finished)
	}()
	return waitStopped(ctx, l.name, finished)
}

// waitStopped waits for finished until ctx ends. Past the bound it stops waiting and names what
// is still running, as the runtime names a module that did not stop.
func waitStopped(ctx context.Context, name string, finished <-chan struct{}) error {
	select {
	case <-finished:
		return nil
	case <-ctx.Done():
		select {
		case <-finished:
			return nil
		default:
			return fmt.Errorf("engine: %s did not stop within the stop bound: %w", name, ctx.Err())
		}
	}
}

// closeStep is one release of the engine's Close: its name, for the error, and the close.
type closeStep struct {
	name  string
	close func() error
}

// closeWithin runs steps side by side and waits for them until bound has passed. A step that
// has not returned by then is named in the error and left to finish on its own goroutine: Close
// goes on and never hangs on it, as the runtime goes on past a module that does not stop. A
// step's own error is returned too, with its name.
func closeWithin(bound time.Duration, steps ...closeStep) error {
	type result struct {
		i   int
		err error
	}
	// Buffered for every step, so one that returns after the bound never blocks.
	results := make(chan result, len(steps))
	for i, step := range steps {
		go func() { results <- result{i, step.close()} }()
	}
	timer := time.NewTimer(bound)
	defer timer.Stop()
	closed := make([]bool, len(steps))
	var errs []error
	for pending := len(steps); pending > 0; pending-- {
		select {
		case r := <-results:
			closed[r.i] = true
			if r.err != nil {
				errs = append(errs, fmt.Errorf("engine: closing %s: %w", steps[r.i].name, r.err))
			}
		case <-timer.C:
			for i, step := range steps {
				if !closed[i] {
					errs = append(errs, fmt.Errorf("engine: %s did not close within %s; Close went on without it", step.name, bound))
				}
			}
			return errors.Join(errs...)
		}
	}
	return errors.Join(errs...)
}

// boundOr is d when it is set, else def: a bound a test injected, or the shipped one.
func boundOr(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}
