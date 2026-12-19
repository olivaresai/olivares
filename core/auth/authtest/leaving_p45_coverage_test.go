// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package authtest

import (
	"context"
	"errors"
	"sync"
	"testing"
)

type p45CtxKey struct{}

func TestLeavingCancelsAfterLimitReadsP45(t *testing.T) {
	t.Parallel()

	l := NewLeaving(context.Background(), 3)
	defer l.Close()

	if l.Left() {
		t.Fatal("fresh Leaving must not be marked left")
	}
	if l.Reads() != 0 {
		t.Fatalf("initial Reads = %d, want 0", l.Reads())
	}

	// First 3 reads stay within limit.
	for i := int64(1); i <= 3; i++ {
		if err := l.Err(); err != nil {
			t.Fatalf("read %d: unexpected Err = %v", i, err)
		}
		if l.Left() {
			t.Fatalf("read %d: Left() = true, want false", i)
		}
		if got := l.Reads(); got != i {
			t.Fatalf("read %d: Reads() = %d, want %d", i, got, i)
		}
	}

	// 4th read crosses limit and cancels.
	if err := l.Err(); !errors.Is(err, context.Canceled) {
		t.Fatalf("read 4: Err() = %v, want context.Canceled", err)
	}
	if !l.Left() {
		t.Fatal("after crossing limit: Left() = false, want true")
	}
	if got := l.Reads(); got != 4 {
		t.Fatalf("after crossing limit: Reads() = %d, want 4", got)
	}

	// Zero-limit Leaving cancels on the very first Done() read.
	zero := NewLeaving(context.Background(), 0)
	defer zero.Close()
	select {
	case <-zero.Done():
	default:
		t.Fatal("zero-limit Leaving Done() channel was not closed on first read")
	}
	if !zero.Left() {
		t.Fatal("zero-limit Leaving Left() = false after Done(), want true")
	}
	if got := zero.Reads(); got != 1 {
		t.Fatalf("zero-limit Leaving Reads() = %d, want 1", got)
	}
}

func TestStayingDoesNotCancelUnderNormalReadsP45(t *testing.T) {
	t.Parallel()

	s := Staying(context.Background())
	for i := 0; i < 25; i++ {
		if err := s.Err(); err != nil {
			t.Fatalf("Staying Err() at iteration %d = %v, want nil", i, err)
		}
		select {
		case <-s.Done():
			t.Fatalf("Staying Done() closed unexpectedly at iteration %d", i)
		default:
		}
	}

	if got := s.Reads(); got != 50 {
		t.Fatalf("Staying Reads() = %d, want 50", got)
	}
	if s.Left() {
		t.Fatal("Staying Left() = true before Close, want false")
	}

	s.Close()
	if !s.Left() {
		t.Fatal("Staying Left() = false after Close, want true")
	}
}

func TestLeavingPropagatesParentCancelAndValuesP45(t *testing.T) {
	t.Parallel()

	parent, cancelParent := context.WithCancel(context.WithValue(context.Background(), p45CtxKey{}, "trace-45"))
	l := NewLeaving(parent, 10)
	defer l.Close()

	if got, ok := l.Value(p45CtxKey{}).(string); !ok || got != "trace-45" {
		t.Fatalf("Value() = %q (ok=%v), want %q", got, ok, "trace-45")
	}

	cancelParent()
	if !l.Left() {
		t.Fatal("Left() = false after parent cancel, want true")
	}
	if got := l.Reads(); got != 0 {
		t.Fatalf("parent cancel should not increment Reads(), got %d", got)
	}

	// Closing a Leaving does not cancel its parent.
	parent2 := context.Background()
	l2 := NewLeaving(parent2, 10)
	l2.Close()
	if !l2.Left() {
		t.Fatal("l2.Left() = false after Close, want true")
	}
	if err := parent2.Err(); err != nil {
		t.Fatalf("parent2.Err() = %v after child Close, want nil", err)
	}
}

func TestLeavingPropagatesToDerivedContextsP45(t *testing.T) {
	t.Parallel()

	// context.WithCancel calls parent.Done() twice during propagation setup.
	l := NewLeaving(context.Background(), 3)
	defer l.Close()

	derived, cancelDerived := context.WithCancel(l)
	defer cancelDerived()

	if err := l.Err(); err != nil {
		t.Fatalf("first read Err() = %v, want nil", err)
	}
	if err := derived.Err(); err != nil {
		t.Fatalf("derived Err() before limit = %v, want nil", err)
	}

	// Second read on l crosses limit and cancels derived context.
	_ = l.Done()
	select {
	case <-derived.Done():
	default:
		t.Fatal("derived context was not canceled when Leaving crossed its limit")
	}
	if !errors.Is(derived.Err(), context.Canceled) {
		t.Fatalf("derived.Err() = %v, want context.Canceled", derived.Err())
	}
}

func TestLeavingConcurrentReadsAtomicP45(t *testing.T) {
	t.Parallel()

	const (
		goroutines = 8
		perWorker  = 25
	)
	l := NewLeaving(context.Background(), 20)
	defer l.Close()

	var wg sync.WaitGroup
	wg.Add(goroutines)
	for g := 0; g < goroutines; g++ {
		go func() {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				if i%2 == 0 {
					_ = l.Err()
				} else {
					_ = l.Done()
				}
			}
		}()
	}
	wg.Wait()

	want := int64(goroutines * perWorker)
	if got := l.Reads(); got != want {
		t.Fatalf("concurrent Reads() = %d, want %d", got, want)
	}
	if !l.Left() {
		t.Fatal("concurrent Leaving Left() = false after exceeding limit, want true")
	}
}
