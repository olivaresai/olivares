// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !release

package auth

import "flag"

// SetTestHashParams replaces the process-wide argon2id parameters used by
// HashPassword. It panics unless the running program is a `go test` binary, so a
// self-built binary without -tags release still refuses to lower the cost; only
// tests call it (TestSetTestHashParamsHasNoNonTestReference scans for any other
// caller in this workspace). It is not built with -tags release, which every
// published artifact carries: there hashparams_release.go replaces it, and a
// release binary keeps the production cost. VerifyPassword keeps using the
// parameters stored in each encoded hash, so production hashes still verify at
// production cost.
func SetTestHashParams(memKiB, timeCost uint32, threads uint8) {
	// The testing package registers -test.v before any test or TestMain runs; no
	// olivares command defines a flag of that name. No testing import is needed.
	if flag.Lookup("test.v") == nil {
		panic("auth.SetTestHashParams is test-only")
	}
	if memKiB == 0 || timeCost == 0 || threads == 0 {
		panic("auth.SetTestHashParams: argon2id parameters must be non-zero")
	}
	argonMu.Lock()
	argonMemKiB = memKiB
	argonTime = timeCost
	argonThreads = threads
	argonMu.Unlock()
	resetDummyHash()
}
