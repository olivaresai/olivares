// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package testhook

import (
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

func TestDispositionWaitDefaultNilCoverage(t *testing.T) {
	restore := SetDispositionWait(nil)
	t.Cleanup(restore)

	if got := DispositionWait(); got != nil {
		t.Fatal("DispositionWait() returned non-nil func, want nil")
	}
}

func TestSetDispositionWaitSwapAndRestoreCoverage(t *testing.T) {
	reset := SetDispositionWait(nil)
	t.Cleanup(reset)

	tenantA := model.NewTenantID()
	tenantB := model.NewTenantID()

	var seenA []model.TenantID
	restoreA := SetDispositionWait(func(id model.TenantID) {
		seenA = append(seenA, id)
	})
	defer restoreA()

	hookA := DispositionWait()
	if hookA == nil {
		t.Fatal("DispositionWait() = nil after installing hookA")
	}
	hookA(tenantA)
	if len(seenA) != 1 || seenA[0] != tenantA {
		t.Fatalf("seenA = %v, want [%s]", seenA, tenantA)
	}

	var seenB []model.TenantID
	restoreB := SetDispositionWait(func(id model.TenantID) {
		seenB = append(seenB, id)
	})
	hookB := DispositionWait()
	if hookB == nil {
		t.Fatal("DispositionWait() = nil after swapping to hookB")
	}
	hookB(tenantB)
	if len(seenB) != 1 || seenB[0] != tenantB {
		t.Fatalf("seenB = %v, want [%s]", seenB, tenantB)
	}
	if len(seenA) != 1 {
		t.Fatalf("hookA was unexpectedly invoked while hookB was active: seenA=%v", seenA)
	}

	restoreB()
	restored := DispositionWait()
	if restored == nil {
		t.Fatal("DispositionWait() = nil after restoring hookA")
	}
	restored(tenantB)
	if len(seenA) != 2 || seenA[1] != tenantB {
		t.Fatalf("seenA after restoreB = %v, want [%s %s]", seenA, tenantA, tenantB)
	}

	restoreA()
	if got := DispositionWait(); got != nil {
		t.Fatal("DispositionWait() returned non-nil func after restoreA, want nil")
	}
}

func TestSetDispositionWaitNilClearsHookCoverage(t *testing.T) {
	reset := SetDispositionWait(nil)
	t.Cleanup(reset)

	called := false
	restoreHook := SetDispositionWait(func(model.TenantID) { called = true })
	defer restoreHook()

	restoreNil := SetDispositionWait(nil)
	if got := DispositionWait(); got != nil {
		t.Fatal("DispositionWait() returned non-nil func after SetDispositionWait(nil), want nil")
	}

	restoreNil()
	restored := DispositionWait()
	if restored == nil {
		t.Fatal("DispositionWait() = nil after restoring previous hook")
	}
	restored(model.NewTenantID())
	if !called {
		t.Fatal("restored hook was not invoked")
	}
}
