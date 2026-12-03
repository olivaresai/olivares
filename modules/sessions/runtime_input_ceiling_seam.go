// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"flag"
	"slices"
	"time"
)

// SetTestCheckedRuntimeInputCeiling widens the ceiling so a test on a loaded
// runner can tolerate a stall inside the checked-delivery section, and returns
// an idempotent restore that removes only this override. Restores may run in
// any order. It panics unless the running program is a `go test` binary and
// never accepts less than 250ms; production config and the environment cannot
// reach it. It does not extend the authority proofs or the work lease: the
// deadline must still fit every one of them. A test that widens this
// process-wide ceiling must not call t.Parallel.
//
// It stays exported from a non-test file because test helpers of other
// modules call it from their own non-test helper packages.
func SetTestCheckedRuntimeInputCeiling(d time.Duration) (restore func()) {
	if !isTestBinary() {
		panic("sessions.SetTestCheckedRuntimeInputCeiling is test-only")
	}
	if d < maxCheckedRuntimeInputLease {
		panic("sessions.SetTestCheckedRuntimeInputCeiling: the ceiling can only be widened")
	}
	override := &d
	testCheckedRuntimeInputCeilings.Lock()
	testCheckedRuntimeInputCeilings.stack = append(testCheckedRuntimeInputCeilings.stack, override)
	testCheckedRuntimeInputCeilings.Unlock()
	return func() {
		testCheckedRuntimeInputCeilings.Lock()
		defer testCheckedRuntimeInputCeilings.Unlock()
		testCheckedRuntimeInputCeilings.stack = slices.DeleteFunc(testCheckedRuntimeInputCeilings.stack, func(p *time.Duration) bool { return p == override })
	}
}

// isTestBinary reports whether the running program is a `go test` binary,
// without importing the testing package: the testing package registers its
// -test.v flag before any test or TestMain runs, and no olivares command
// defines a flag of that name.
func isTestBinary() bool { return flag.Lookup("test.v") != nil }
