// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"strings"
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

	if got := m.profileDTO(ctx, bound); got.ProviderKind != rec.Kind || got.ProviderName != "Z.ai GLM coding plan" || got.ProviderState != ProviderRecordActive {
		t.Fatalf("bound account says provider %q %q %q; want the registered record's %q %q %q", got.ProviderKind, got.ProviderName, got.ProviderState,
			rec.Kind, "Z.ai GLM coding plan", ProviderRecordActive)
	}
	if got := m.profileDTO(ctx, own); got.ProviderKind != "anthropic" || got.ProviderName != "" || got.ProviderState != "" {
		t.Fatalf("own-login Claude account says provider %q %q %q; want kind anthropic, no name and no state", got.ProviderKind, got.ProviderName, got.ProviderState)
	}
	// A record this read cannot find says nothing rather than a guess.
	gone := bound
	gone.ProviderRecordRef = "prv_doesnotexist"
	if got := m.profileDTO(ctx, gone); got.ProviderKind != "" || got.ProviderName != "" || got.ProviderState != "" {
		t.Fatalf("a missing record says provider %q %q %q; want nothing", got.ProviderKind, got.ProviderName, got.ProviderState)
	}
	// The named-account read says the same.
	acct := m.accountDTO(ctx, ProviderAccount{ProviderProfile: bound})
	if acct.ProviderKind != rec.Kind || acct.ProviderName != "Z.ai GLM coding plan" || acct.ProviderState != ProviderRecordActive {
		t.Fatalf("named account read says %q %q %q; want the registered record's", acct.ProviderKind, acct.ProviderName, acct.ProviderState)
	}
	// A revoked record gives its state alone: what it was is not said any more.
	if _, err := m.RevokeProviderRecord(ctx, testActor(), tenant, rec.Ref); err != nil {
		t.Fatal(err)
	}
	if got := m.profileDTO(ctx, bound); got.ProviderKind != "" || got.ProviderName != "" || got.ProviderState != ProviderRecordRevoked {
		t.Fatalf("a revoked record says provider %q %q %q; want its state alone", got.ProviderKind, got.ProviderName, got.ProviderState)
	}
}

// An administrator switches off or revokes a key everyone may use. The profile and the account on
// it stay active, and a start on either is refused; the lists a person picks from say the state of
// the key beside them, so the console offers neither.
func TestTheListsSayWhenTheKeyBehindAProfileCannotBeStartedOn(t *testing.T) {
	f := newEditionProviderFixture(t, "key-not-active")
	f.setEngineer()
	key, profile := createOrgKeyAndProfile(t, f, "Open org key", "claude", "anthropic")
	made := f.h.doJSON("POST", "/v1/m/sessions/provider-accounts", f.owner, map[string]any{
		"driver": "claude", "name": "team", "provider_record_ref": key, "shared": true,
	}, f.hdr)
	if made.code != http.StatusCreated {
		t.Fatalf("make the account on the open key = %d %s", made.code, made.raw)
	}
	account := made.body["account_ref"].(string)

	// row is the entry with that reference in a list Luka reads.
	row := func(path, field, ref string) map[string]any {
		t.Helper()
		got := f.h.do("GET", path, f.luka, f.hdr)
		if got.code != http.StatusOK {
			t.Fatalf("GET %s = %d %s, want 200", path, got.code, got.raw)
		}
		items, _ := got.body["items"].([]any)
		for _, it := range items {
			if entry, _ := it.(map[string]any); entry[field] == ref {
				return entry
			}
		}
		t.Fatalf("GET %s does not list %s: %s", path, ref, got.raw)
		return nil
	}
	says := func(when, state string) {
		t.Helper()
		for _, entry := range []map[string]any{
			row("/v1/m/sessions/provider-profiles", "profile_ref", profile),
			row("/v1/m/sessions/provider-accounts", "account_ref", account),
		} {
			if entry["state"] != ProfileActive || entry["provider_state"] != state {
				t.Errorf("%s, Luka's list says %v; want it active, on a key that is %s", when, entry, state)
			}
		}
	}
	starts := func(when string, want int, naming string) {
		t.Helper()
		for _, ref := range []string{profile, account} {
			if run := f.launch(f.luka, ref); run.code != want || !strings.Contains(run.raw, naming) {
				t.Errorf("%s, Luka's start on %s = %d %s; want %d naming %q", when, ref, run.code, run.raw, want, naming)
			}
		}
	}
	turn := func(state string) {
		t.Helper()
		if got := f.h.doJSON("PATCH", "/v1/m/sessions/providers/"+key, f.owner, map[string]any{"state": state}, f.hdr); got.code != http.StatusOK {
			t.Fatalf("set the key %s = %d %s", state, got.code, got.raw)
		}
	}

	says("while the key is active", ProviderRecordActive)
	starts("while the key is active", http.StatusCreated, "")
	turn(ProviderRecordDisabled)
	says("after the key was switched off", ProviderRecordDisabled)
	starts("after the key was switched off", http.StatusConflict, "disabled")
	turn(ProviderRecordActive)
	says("after the key was switched on again", ProviderRecordActive)
	if got := f.h.doJSON("POST", "/v1/m/sessions/providers/"+key+"/revoke", f.owner, map[string]any{}, f.hdr); got.code != http.StatusOK {
		t.Fatalf("revoke the key = %d %s", got.code, got.raw)
	}
	says("after the key was revoked", ProviderRecordRevoked)
	starts("after the key was revoked", http.StatusConflict, "revoked")
}

// An account's read says whether its home holds its tool's own login, so a page of other
// people's accounts can tell a signed-in one from a signed-out one. Nothing is said for an
// account that has no login of its own, nor where this node cannot look.
func TestAnAccountReadSaysWhetherItHoldsALogin(t *testing.T) {
	m, _, tenant, _ := newRuntimeHarness(t, WithCredentialSource(&countingCredentialSource{}), WithProviderSecretVault(newFakeVault()))
	m.UseExecutionEnvironmentRef(testEnvRef)
	ctx := context.Background()
	configHome, userHome, otherConfig, otherUser := twoHomes(t)
	own := ProviderAccount{ProviderProfile: mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: providerDriverClaude,
		ConfigHome: configHome, UserHome: userHome, DisplayName: "own", AuthSource: AuthSourceAccountHome})}
	if got := m.accountDTO(ctx, own).LoginPresent; got != nil {
		t.Fatalf("with nothing to look with, login_present = %v; want it absent", *got)
	}
	present, known := true, true
	m.AccountLogin = func(driver, home, config string) (bool, bool) {
		if driver != providerDriverClaude || home != userHome || config != configHome {
			t.Errorf("looked at %s %s %s; want the account's own homes", driver, home, config)
		}
		return present, known
	}
	for _, present = range []bool{true, false} {
		if got := m.accountDTO(ctx, own).LoginPresent; got == nil || *got != present {
			t.Fatalf("login_present = %v; want %v", got, present)
		}
	}
	known = false
	if got := m.accountDTO(ctx, own).LoginPresent; got != nil {
		t.Fatalf("a login the files do not tell: login_present = %v; want it absent", *got)
	}

	m.AccountLogin = func(string, string, string) (bool, bool) {
		t.Error("looked for a login the account cannot have, or in a home this node does not hold")
		return true, true
	}
	rec := mustCreateRecord(t, m, tenant, anthropicInput("Organization key"))
	onKey := ProviderAccount{ProviderProfile: mustCreateProfile(t, m, tenant, CreateProfileInput{Driver: providerDriverClaude,
		ConfigHome: otherConfig, UserHome: otherUser, DisplayName: "key", AuthSource: AuthSourceManagedInjection, ProviderRecordRef: rec.Ref})}
	off, elsewhere := own, own
	off.State, elsewhere.EnvironmentRef = ProfileDisabled, "env_elsewhere"
	for name, account := range map[string]ProviderAccount{"on a key": onKey, "turned off": off, "on another node": elsewhere} {
		if got := m.accountDTO(ctx, account).LoginPresent; got != nil {
			t.Errorf("an account %s: login_present = %v; want it absent", name, *got)
		}
	}
}
