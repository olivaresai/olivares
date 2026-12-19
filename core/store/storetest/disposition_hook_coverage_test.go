// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package storetest

import (
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store/internal/testhook"
)

func TestSetDispositionWaitTestHookInstallsAndRestoresCoverage(t *testing.T) {
	reset := SetDispositionWaitTestHook(nil)
	t.Cleanup(reset)

	tenant := model.NewTenantID()
	var got []model.TenantID

	restoreFirst := SetDispositionWaitTestHook(func(id model.TenantID) {
		got = append(got, id)
	})
	defer restoreFirst()

	installed := testhook.DispositionWait()
	if installed == nil {
		t.Fatal("testhook.DispositionWait() = nil after SetDispositionWaitTestHook")
	}
	installed(tenant)
	if len(got) != 1 || got[0] != tenant {
		t.Fatalf("hook recorded %v, want [%s]", got, tenant)
	}

	secondCalled := false
	restoreSecond := SetDispositionWaitTestHook(func(model.TenantID) {
		secondCalled = true
	})
	testhook.DispositionWait()(tenant)
	if !secondCalled {
		t.Fatal("second hook was not invoked")
	}

	restoreSecond()
	testhook.DispositionWait()(tenant)
	if len(got) != 2 {
		t.Fatalf("first hook count after restoring second = %d, want 2", len(got))
	}

	restoreFirst()
	if h := testhook.DispositionWait(); h != nil {
		t.Fatal("testhook.DispositionWait() returned non-nil func after restoring first, want nil")
	}
}

func TestSetDispositionWaitTestHookNilClearsCoverage(t *testing.T) {
	reset := SetDispositionWaitTestHook(nil)
	t.Cleanup(reset)

	invoked := false
	restoreHook := SetDispositionWaitTestHook(func(model.TenantID) { invoked = true })
	defer restoreHook()

	restoreNil := SetDispositionWaitTestHook(nil)
	if h := testhook.DispositionWait(); h != nil {
		t.Fatal("testhook.DispositionWait() returned non-nil func after nil hook, want nil")
	}

	restoreNil()
	h := testhook.DispositionWait()
	if h == nil {
		t.Fatal("testhook.DispositionWait() = nil after restoring prior hook")
	}
	h(model.NewTenantID())
	if !invoked {
		t.Fatal("prior hook was not invoked after restore")
	}
}
