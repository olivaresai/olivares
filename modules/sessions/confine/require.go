// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package confine

import (
	"fmt"
	"os"
)

// RequireConfinementEnv is the one switch behind every test that needs Landlock or a private view of processes.
// Unset, such a test skips on a host that cannot confine; set to 1, the same test fails there. A skip is a pass, so a
// runner that lost Landlock would otherwise turn the whole confinement battery green having run none of it.
const RequireConfinementEnv = "OLIVARES_TEST_REQUIRE_CONFINEMENT"

// TestingT is the part of *testing.T the helper uses. The package must not import "testing": that would put the
// test framework (and its flags) into the engine binary.
type TestingT interface {
	Helper()
	Skipf(format string, args ...any)
	Fatalf(format string, args ...any)
}

// RequireLandlock skips t, or fails it when OLIVARES_TEST_REQUIRE_CONFINEMENT=1, unless this host enforces Landlock
// at ABI minABI or later (0: any ABI; 3: truncate-protected). It is the only place a test decides that.
func RequireLandlock(t TestingT, minABI int) {
	t.Helper()
	requireHost(t, Probe(), minABI)
}

func requireHost(t TestingT, s State, minABI int) {
	t.Helper()
	if s.Mode == ModeLandlock && s.ABI >= minABI {
		return
	}
	need := "Landlock"
	if minABI > 0 {
		need = fmt.Sprintf("Landlock ABI %d or later", minABI)
	}
	if os.Getenv(RequireConfinementEnv) == "1" {
		t.Fatalf("this test needs %s and %s=1 makes a host without it a failure: %s", need, RequireConfinementEnv, s)
		return
	}
	t.Skipf("this host cannot run it, it needs %s: %s", need, s)
}

// RequireProcessView skips t, or fails it when OLIVARES_TEST_REQUIRE_CONFINEMENT=1, unless this host gives a confined
// child a private view of processes (ProcessViewUnavailable). It is the only place a test decides that.
func RequireProcessView(t TestingT) {
	t.Helper()
	requireView(t, ProcessViewUnavailable())
}

func requireView(t TestingT, unavailable error) {
	t.Helper()
	if unavailable == nil {
		return
	}
	if os.Getenv(RequireConfinementEnv) == "1" {
		t.Fatalf("this test needs a private view of processes and %s=1 makes a host without it a failure: %v", RequireConfinementEnv, unavailable)
		return
	}
	t.Skipf("this host gives a confined child no private view of processes: %v", unavailable)
}

// RequireConfined skips t, or fails it when OLIVARES_TEST_REQUIRE_CONFINEMENT=1, when a confinement the test needs
// was not given: why is the refusal the host or the product gave (user and mount namespaces refused, a terminal
// started with no confinement). nil is given, and the test goes on. Under the variable the host was proved able to
// confine, so a confinement that is still missing is a failure, never a silent skip.
func RequireConfined(t TestingT, why error) {
	t.Helper()
	if why == nil {
		return
	}
	if os.Getenv(RequireConfinementEnv) == "1" {
		t.Fatalf("this test needs a confinement it was not given, and %s=1 makes that a failure: %v", RequireConfinementEnv, why)
		return
	}
	t.Skipf("this host cannot run it, it was given no confinement: %v", why)
}
