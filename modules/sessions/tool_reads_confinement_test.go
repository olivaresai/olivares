// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"testing"
)

// A read the engine makes with a vendor tool (its model catalog, its sign-in status, the
// conversation a session stored) runs that tool's own binary in a person's account home. On a
// host that cannot confine it (Landlock absent), it would run with the engine's own file
// access: the database and the key that seals every secret. Each of these launches requires
// confinement when the engine does (the product composes WithConfinement(protect, true)), as a
// session does, so procRunner refuses it there with the same 502 naming
// Landlock and olivares doctor (TestEveryLaunchAHostWithoutLandlockRefusesAnswers502,
// TestNoConfinementRefusesWhenTwoPeople) instead of starting it unconfined.

// requiredAsBoot composes the engine as the product's boot does (cmd/olivares sessionruntime.go):
// every native child must be confined.
func requiredAsBoot(t *testing.T) Option {
	t.Helper()
	return WithConfinement([]string{t.TempDir()}, true)
}

func requireConfinedLaunches(t *testing.T, what string, specs []LaunchSpec) {
	t.Helper()
	if len(specs) == 0 {
		t.Fatalf("%s launched nothing", what)
	}
	for _, spec := range specs {
		if spec.Confinement == nil || !spec.ConfinementRequired {
			t.Errorf("%s launched %v with confinement %v, required=%v: a host that cannot confine would run it unconfined",
				what, spec.Args, spec.Confinement != nil, spec.ConfinementRequired)
		}
	}
}

func TestClaudeCatalogAndSignInStatusReadsRequireConfinement(t *testing.T) {
	peer := &catalogToolPeer{t: t, signed: true}
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(peer), requiredAsBoot(t))
	m.UseExecutionEnvironmentRef(testEnvRef)
	profile := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: "claude", UserHome: t.TempDir(), ConfigHome: t.TempDir(), AuthSource: AuthSourceAccountHome})
	if _, err := m.ProfileModelCatalog(t.Context(), tenant, profile.Ref, true); err != nil {
		t.Fatalf("catalog: %v", err)
	}
	requireConfinedLaunches(t, "the Claude Code catalog and sign-in status reads", peer.specs)
}

func TestOpenCodeCatalogReadRequiresConfinement(t *testing.T) {
	peer := &catalogToolPeer{t: t, signed: true, openCodeOutput: "opencode/glm-5.3-flash-free\n"}
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(peer), WithProviderDriver(NewOpenCodeDriver()), requiredAsBoot(t))
	m.UseExecutionEnvironmentRef(testEnvRef)
	profile := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: "opencode", UserHome: t.TempDir(), ConfigHome: t.TempDir(), AuthSource: AuthSourceAccountHome})
	if _, err := m.ProfileModelCatalog(t.Context(), tenant, profile.Ref, true); err != nil {
		t.Fatalf("catalog: %v", err)
	}
	requireConfinedLaunches(t, "the OpenCode catalog read", peer.specs)
}

func TestTheStoredConversationReaderRequiresConfinement(t *testing.T) {
	f, runner := openCodeExportFixture(t, 0, requiredAsBoot(t))
	f.stop(t)
	f.m.rt.dropLive(f.tenant, f.runRef) // what an engine restart leaves of the run
	attachHistory(t, f)
	requireConfinedLaunches(t, "the stored-conversation reader", runner.specs)
}
