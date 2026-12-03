// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"testing"
)

// : the account's read names the provider the account runs on. Bound to a registered
// provider it is that record's kind and name, as registered (never the tool's vendor's name);
// bound to none it is the service the tool signs in at, with no name; the console says it.
func TestAnAccountReadNamesTheProviderItRunsOn(t *testing.T) {
	m, _, tenant, _ := newRuntimeHarness(t, WithCredentialSource(&countingCredentialSource{}), WithProviderSecretVault(newFakeVault()))
	m.UseExecutionEnvironmentRef(testEnvRef)
	ctx := context.Background()
	rec := mustCreateRecord(t, m, tenant, anthropicInput("Z.ai GLM coding plan"))
	configHome, userHome, otherConfig, otherUser := twoHomes(t)
	bound := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: providerDriverClaude, ConfigHome: configHome, UserHome: userHome,
		DisplayName: "bound", AuthSource: AuthSourceManagedInjection, ProviderRecordRef: rec.Ref})
	own := mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: providerDriverClaude, ConfigHome: otherConfig, UserHome: otherUser,
		DisplayName: "own"})

	if got := m.profileDTO(ctx, bound); got.ProviderKind != rec.Kind || got.ProviderName != "Z.ai GLM coding plan" {
		t.Fatalf("bound account says provider %q %q; want the registered record's %q %q", got.ProviderKind, got.ProviderName, rec.Kind, "Z.ai GLM coding plan")
	}
	if got := m.profileDTO(ctx, own); got.ProviderKind != "anthropic" || got.ProviderName != "" {
		t.Fatalf("own-login Claude account says provider %q %q; want kind anthropic and no name", got.ProviderKind, got.ProviderName)
	}
	// A record this read cannot find says nothing rather than a guess.
	gone := bound
	gone.ProviderRecordRef = "prv_doesnotexist"
	if got := m.profileDTO(ctx, gone); got.ProviderKind != "" || got.ProviderName != "" {
		t.Fatalf("a missing record says provider %q %q; want nothing", got.ProviderKind, got.ProviderName)
	}
	// The named-account read says the same.
	acct := m.accountDTO(ctx, ProviderAccount{ProviderProfile: bound})
	if acct.ProviderKind != rec.Kind || acct.ProviderName != "Z.ai GLM coding plan" {
		t.Fatalf("named account read says %q %q; want the registered record's", acct.ProviderKind, acct.ProviderName)
	}
}
