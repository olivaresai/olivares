// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package storetest provides test-only hooks for core/store. No production package imports it.
package storetest

import (
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store/internal/testhook"
)

// SetDispositionWaitTestHook is for tests: while it is set, a Mutate that finds its tenant's
// disposition lock held by another transaction or barrier calls fn with the tenant once it is
// in the tenant's line on this node, with no transaction open. Placing or releasing a legal
// hold does so on both engines. A test that holds a destruction inside the barrier learns from
// it, without a timer, that a hold placed meanwhile is waiting. It returns the function that
// restores the previous hook. Only a test binary sets it; anywhere else it panics.
func SetDispositionWaitTestHook(fn func(model.TenantID)) (restore func()) {
	if !testing.Testing() {
		panic("storetest: SetDispositionWaitTestHook is for test binaries only")
	}
	return testhook.SetDispositionWait(fn)
}
