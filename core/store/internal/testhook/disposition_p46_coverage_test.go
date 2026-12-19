// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package testhook

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

func TestDispositionWaitDefaultNilP46(t *testing.T) {
	restore := SetDispositionWait(nil)
	defer restore()

	if got := DispositionWait(); got != nil {
		t.Fatal("DispositionWait() returned non-nil func, want nil")
	}
}

func TestSetDispositionWaitInstallsAndRestoresP46(t *testing.T) {
	reset := SetDispositionWait(nil)
	defer reset()

	var observed model.TenantID
	restore := SetDispositionWait(func(id model.TenantID) {
		observed = id
	})

	hook := DispositionWait()
	if hook == nil {
		t.Fatal("DispositionWait() = nil, want installed hook")
	}
	want := model.TenantID("tenant-p46-install")
	hook(want)
	if observed != want {
		t.Fatalf("observed tenant = %q, want %q", observed, want)
	}

	restore()
	if got := DispositionWait(); got != nil {
		t.Fatal("DispositionWait() after restore returned non-nil func, want nil")
	}
}

func TestSetDispositionWaitNestedSwapsP46(t *testing.T) {
	reset := SetDispositionWait(nil)
	defer reset()

	var calls []string
	restoreOuter := SetDispositionWait(func(id model.TenantID) {
		calls = append(calls, "outer:"+string(id))
	})
	defer restoreOuter()

	restoreInner := SetDispositionWait(func(id model.TenantID) {
		calls = append(calls, "inner:"+string(id))
	})

	if hook := DispositionWait(); hook == nil {
		t.Fatal("expected inner hook to be active")
	} else {
		hook(model.TenantID("t1"))
	}

	restoreInner()

	if hook := DispositionWait(); hook == nil {
		t.Fatal("expected outer hook to be restored")
	} else {
		hook(model.TenantID("t2"))
	}

	restoreOuter()

	if got := DispositionWait(); got != nil {
		t.Fatal("expected nil after restoring outer hook, got non-nil func")
	}
	if len(calls) != 2 || calls[0] != "inner:t1" || calls[1] != "outer:t2" {
		t.Fatalf("calls = %v, want [inner:t1 outer:t2]", calls)
	}
}

func TestSetDispositionWaitNilClearsActiveHookP46(t *testing.T) {
	reset := SetDispositionWait(nil)
	defer reset()

	called := false
	restoreHook := SetDispositionWait(func(model.TenantID) {
		called = true
	})
	defer restoreHook()

	restoreNil := SetDispositionWait(nil)
	if got := DispositionWait(); got != nil {
		t.Fatal("DispositionWait() after clearing with nil returned non-nil func, want nil")
	}

	restoreNil()
	hook := DispositionWait()
	if hook == nil {
		t.Fatal("expected previous hook to be restored after nil swap")
	}
	hook(model.TenantID("t3"))
	if !called {
		t.Fatal("restored hook was not invoked")
	}
}

func TestSetDispositionWaitConcurrentAccessP46(t *testing.T) {
	reset := SetDispositionWait(nil)
	defer reset()

	var invoked atomic.Int64
	const workers = 8
	const iterations = 50

	var wg sync.WaitGroup
	wg.Add(workers * 2)

	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for j := 0; j < iterations; j++ {
				if fn := DispositionWait(); fn != nil {
					fn(model.TenantID("tenant-concurrent"))
				}
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < iterations; j++ {
				restore := SetDispositionWait(func(model.TenantID) {
					invoked.Add(1)
				})
				restore()
			}
		}()
	}

	wg.Wait()
	_ = invoked.Load()
}
