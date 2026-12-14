// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package testhook holds the atomic test hook slot shared between core/store and
// core/store/storetest so production binaries never import testing.
package testhook

import (
	"sync/atomic"

	"github.com/olivaresai/olivares/core/model"
)

// dispositionWait is nil outside tests.
var dispositionWait atomic.Pointer[func(model.TenantID)]

// DispositionWait returns the installed disposition wait hook, or nil.
func DispositionWait() func(model.TenantID) {
	if hook := dispositionWait.Load(); hook != nil {
		return *hook
	}
	return nil
}

// SetDispositionWait swaps the disposition wait hook and returns a restore function.
// Only core/store/storetest calls this.
func SetDispositionWait(fn func(model.TenantID)) (restore func()) {
	var next *func(model.TenantID)
	if fn != nil {
		next = &fn
	}
	previous := dispositionWait.Swap(next)
	return func() { dispositionWait.Store(previous) }
}
