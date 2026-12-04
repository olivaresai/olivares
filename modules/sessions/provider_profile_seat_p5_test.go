// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// TestRefusesToShareVendorOwnLoginSubscription verifies EDITIONS.md 1.5 P5:
// a vendor's own sign-in is never shared. Explicit shared own-login creation is
// refused, unowned own-login accounts remain one-person seats rather than shared
// homes, and multi-assigned profiles cannot be switched to provider_account_home.
func TestRefusesToShareVendorOwnLoginSubscription(t *testing.T) {
	fr := &fakeRunner{}
	m := New(
		WithSessionWorkspaceRoot(t.TempDir()),
		WithRunner(fr),
		WithCredentialSource(staticCred()),
		WithProviderSecretVault(newFakeVault()),
	)
	m.UseExecutionEnvironmentRef(testEnvRef)
	m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, true, nil }
	acctHomeRoot(t, m)
	m.UseProfileHomesRoot(filepath.Join(t.TempDir(), "profile-homes"))
	h := newHarness(t, m)
	ctx := context.Background()
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "larkspur-seat-rule")
	hdr := tenantHdr(tenant)
	olivia := h.userToken(admin, tenant, "olivia.hayes@larkspur.example", auth.RoleEditor)
	noah := h.userToken(admin, tenant, "noah.bennett@larkspur.example", auth.RoleEditor)
	m.ActiveUserCount = func(context.Context, int) (int, bool, error) { return 2, true, nil }

	// Explicit request to share a vendor own-login account must fail with 409.
	explicitShared := h.doJSON("POST", "/v1/m/sessions/provider-accounts", admin, map[string]any{
		"driver": "claude",
		"name":   "shared-claude",
		"shared": true,
	}, hdr)
	if explicitShared.code != http.StatusConflict {
		t.Fatalf("POST /provider-accounts shared own-login = %d %s, want 409", explicitShared.code, explicitShared.raw)
	}

	// Creating an unowned own-login account creates a one-person subscription seat, never a shared provider.
	seatResp := h.doJSON("POST", "/v1/m/sessions/provider-accounts", admin, map[string]any{
		"driver": "claude",
		"name":   "seat-one",
	}, hdr)
	if seatResp.code != http.StatusCreated {
		t.Fatalf("POST /provider-accounts seat = %d %s, want 201", seatResp.code, seatResp.raw)
	}
	seatRef := seatResp.body["account_ref"].(string)
	prof, err := m.GetProfile(ctx, tenant, seatRef)
	if err != nil {
		t.Fatalf("GetProfile(%s): %v", seatRef, err)
	}
	if prof.SharedProvider {
		t.Fatalf("own-login account %s stored SharedProvider=true; vendor own-login is never shared", seatRef)
	}
	if err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		seat, _, serr := ProfileSeatWithin(ctx, sc, seatRef)
		if serr != nil {
			return serr
		}
		if !seat {
			t.Errorf("ProfileSeatWithin(%s) = false, want true for every AuthSourceAccountHome profile", seatRef)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Without a single-person seat assignment, nobody on a multi-person server launches on it.
	folder := registerTestWorkspace(t, m, tenant, t.TempDir())
	for who, tok := range map[string]string{"admin": admin, "olivia": olivia, "noah": noah} {
		got := h.doJSON("POST", "/v1/m/sessions/runs", tok, map[string]any{
			"provider_profile_ref": seatRef,
			"workspace_ref":        folder,
			"transport":            "stream-json",
			"isolation":            "native",
		}, hdr)
		if got.code != http.StatusForbidden {
			t.Errorf("%s launch on unassigned subscription seat = %d %s, want 403", who, got.code, got.raw)
		}
	}

	// A multi-assigned key-backed profile cannot be patched into provider_account_home.
	orgKey := h.doJSON("POST", "/v1/m/sessions/providers", admin, map[string]any{
		"kind":         "anthropic",
		"display_name": "Larkspur Anthropic",
		"api_key":      "sk-ant-fixture-0123456789",
		"organization": true,
	}, hdr)
	if orgKey.code != http.StatusCreated {
		t.Fatalf("create org key = %d %s", orgKey.code, orgKey.raw)
	}
	orgKeyRef := orgKey.body["provider_ref"].(string)
	if sh := h.doJSON("PATCH", "/v1/m/sessions/providers/"+orgKeyRef, admin, map[string]any{"shared": true}, hdr); sh.code != http.StatusOK {
		t.Fatalf("share org key = %d %s", sh.code, sh.raw)
	}
	keyProfile := h.doJSON("POST", "/v1/m/sessions/provider-profiles", admin, map[string]any{
		"driver":              "claude",
		"auth_source":         AuthSourceManagedInjection,
		"provider_record_ref": orgKeyRef,
		"display_name":        "Key profile",
	}, hdr)
	if keyProfile.code != http.StatusCreated {
		t.Fatalf("create key profile = %d %s", keyProfile.code, keyProfile.raw)
	}
	keyProfileRef := keyProfile.body["profile_ref"].(string)
	m.rt.SeatAssignments = func(_ context.Context, _ store.Scope, ref, _ string, _ bool) ([]SeatSubject, error) {
		if ref == keyProfileRef {
			return []SeatSubject{{ScopeTree: "user_group", ScopeRef: "grp-engineering"}}, nil
		}
		return nil, nil
	}
	flip := h.doJSON("PATCH", "/v1/m/sessions/provider-profiles/"+keyProfileRef, admin, map[string]any{
		"auth_source":         AuthSourceAccountHome,
		"provider_record_ref": "",
	}, hdr)
	if flip.code != http.StatusConflict {
		t.Fatalf("PATCH multi-assigned profile to provider_account_home = %d %s, want 409", flip.code, flip.raw)
	}
}

// TestSharedKeyRouteAndLocalModelAccountsIsolatePerPersonHomes verifies that P5 shared
// providers cover organization keys, cloud routes, and local models, and that sessions
// on a shared key-backed ProviderAccount run in each person's own private 0700 HOME.
func TestSharedKeyRouteAndLocalModelAccountsIsolatePerPersonHomes(t *testing.T) {
	fr := &fakeRunner{}
	m := New(
		WithSessionWorkspaceRoot(t.TempDir()),
		WithRunner(fr),
		WithCredentialSource(staticCred()),
		WithProviderSecretVault(newFakeVault()),
	)
	m.UseExecutionEnvironmentRef(testEnvRef)
	acctHomeRoot(t, m)
	m.UseProfileHomesRoot(filepath.Join(t.TempDir(), "profile-homes"))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "larkspur-p5-homes")
	hdr := tenantHdr(tenant)
	olivia := h.userToken(admin, tenant, "olivia.hayes@larkspur.example", auth.RoleEditor)
	noah := h.userToken(admin, tenant, "noah.bennett@larkspur.example", auth.RoleEditor)
	m.ActiveUserCount = func(context.Context, int) (int, bool, error) { return 2, true, nil }

	// All 3 P5 shared provider shapes: org key, cloud route, local model.
	for _, tc := range []map[string]any{
		{"kind": "anthropic", "display_name": "Larkspur Anthropic", "api_key": "sk-ant-fixture-0123456789", "organization": true},
		{"kind": "openai_compatible", "display_name": "Larkspur Cloud Route", "base_url": "https://gateway.larkspur.example/v1", "api_key": "sk-route-fixture-0123456789", "organization": true},
		{"kind": "ollama", "display_name": "Larkspur Local Ollama", "base_url": "http://127.0.0.1:11434", "organization": true},
	} {
		created := h.doJSON("POST", "/v1/m/sessions/providers", admin, tc, hdr)
		if created.code != http.StatusCreated {
			t.Fatalf("create %v = %d %s, want 201", tc["display_name"], created.code, created.raw)
		}
		if created.body["own"] == true {
			t.Fatalf("%v own = %v, want false/omitted", tc["display_name"], created.body["own"])
		}
		ref := created.body["provider_ref"].(string)
		shared := h.doJSON("PATCH", "/v1/m/sessions/providers/"+ref, admin, map[string]any{"shared": true}, hdr)
		if shared.code != http.StatusOK || shared.body["shared"] != true {
			t.Fatalf("share %v = %d %s", tc["display_name"], shared.code, shared.raw)
		}
	}

	// Create a shared key-backed ProviderAccount via POST /provider-accounts.
	orgKey := h.doJSON("POST", "/v1/m/sessions/providers", admin, map[string]any{
		"kind":         "anthropic",
		"display_name": "Larkspur Claude Key",
		"api_key":      "sk-ant-team-0123456789",
		"organization": true,
	}, hdr)
	if orgKey.code != http.StatusCreated {
		t.Fatalf("create team key = %d %s", orgKey.code, orgKey.raw)
	}
	keyRef := orgKey.body["provider_ref"].(string)
	if sh := h.doJSON("PATCH", "/v1/m/sessions/providers/"+keyRef, admin, map[string]any{"shared": true}, hdr); sh.code != http.StatusOK {
		t.Fatalf("share team key = %d %s", sh.code, sh.raw)
	}
	acct := h.doJSON("POST", "/v1/m/sessions/provider-accounts", admin, map[string]any{
		"driver":              "claude",
		"name":                "team-claude",
		"provider_record_ref": keyRef,
		"shared":              true,
	}, hdr)
	if acct.code != http.StatusCreated {
		t.Fatalf("create shared key-backed account = %d %s, want 201", acct.code, acct.raw)
	}
	if acct.body["auth_source"] != AuthSourceManagedInjection {
		t.Fatalf("shared key-backed account auth_source = %v, want %q", acct.body["auth_source"], AuthSourceManagedInjection)
	}
	acctRef := acct.body["account_ref"].(string)

	// Personal key cannot back a shared account.
	ownKey := h.doJSON("POST", "/v1/m/sessions/providers", olivia, map[string]any{
		"kind":         "anthropic",
		"display_name": "Olivia personal key",
		"api_key":      "sk-ant-own-0123456789",
	}, hdr)
	if ownKey.code != http.StatusCreated {
		t.Fatalf("create Olivia key = %d %s", ownKey.code, ownKey.raw)
	}
	refusedOwn := h.doJSON("POST", "/v1/m/sessions/provider-accounts", admin, map[string]any{
		"driver":              "claude",
		"name":                "bad-personal-share",
		"provider_record_ref": ownKey.body["provider_ref"].(string),
		"shared":              true,
	}, hdr)
	if refusedOwn.code != http.StatusNotFound && refusedOwn.code != http.StatusConflict {
		t.Fatalf("sharing personal key on /provider-accounts = %d %s, want 404 or 409", refusedOwn.code, refusedOwn.raw)
	}

	// Olivia and Noah both launch on team-claude and receive distinct 0700 private homes.
	folder := registerTestWorkspace(t, m, tenant, t.TempDir())
	envOf := func(spec LaunchSpec, key string) string {
		for _, kv := range spec.Env {
			if kv.Name == key {
				return kv.Value
			}
		}
		return ""
	}
	runOlivia := h.doJSON("POST", "/v1/m/sessions/runs", olivia, map[string]any{
		"provider_profile_ref": acctRef, "workspace_ref": folder, "transport": "stream-json", "isolation": "native",
	}, hdr)
	if runOlivia.code != http.StatusCreated {
		t.Fatalf("Olivia launch on shared key account = %d %s, want 201", runOlivia.code, runOlivia.raw)
	}
	oliviaHome := envOf(fr.lastSpec(), "HOME")

	runNoah := h.doJSON("POST", "/v1/m/sessions/runs", noah, map[string]any{
		"provider_profile_ref": acctRef, "workspace_ref": folder, "transport": "stream-json", "isolation": "native",
	}, hdr)
	if runNoah.code != http.StatusCreated {
		t.Fatalf("Noah launch on shared key account = %d %s, want 201", runNoah.code, runNoah.raw)
	}
	noahHome := envOf(fr.lastSpec(), "HOME")

	if oliviaHome == "" || noahHome == "" || oliviaHome == noahHome {
		t.Fatalf("shared key account gave non-private homes: olivia=%q noah=%q", oliviaHome, noahHome)
	}
	for _, dir := range []string{oliviaHome, noahHome} {
		st, err := os.Stat(dir)
		if err != nil || st.Mode().Perm() != 0o700 {
			t.Fatalf("home %s mode = %v (%v), want 0700", dir, st.Mode().Perm(), err)
		}
	}
}

// TestUpgradeMovesSharedOwnLoginAccountsToPrivateHomeOrNeedsSeats verifies Requirement 3:
// existing shared own-login accounts with an owner move to their owner's private home under
// accountsRoot (0700, dedicated, never shared), while unowned shared own-login accounts move
// to "needs seats" with a recorded sessions.provider_profile.seat_assignments_retired notice.
func TestUpgradeMovesSharedOwnLoginAccountsToPrivateHomeOrNeedsSeats(t *testing.T) {
	fr := &fakeRunner{}
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(fr), WithCredentialSource(staticCred()))
	m.UseExecutionEnvironmentRef(testEnvRef)
	m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, true, nil }
	accountsRoot := acctHomeRoot(t, m)
	h := newHarness(t, m)
	ctx := context.Background()
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "larkspur-upgrade-p5")
	hdr := tenantHdr(tenant)
	olivia := h.userToken(admin, tenant, "olivia.hayes@larkspur.example", auth.RoleEditor)
	noah := h.userToken(admin, tenant, "noah.bennett@larkspur.example", auth.RoleEditor)
	m.ActiveUserCount = func(context.Context, int) (int, bool, error) { return 2, true, nil }
	m.rt.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) { return []model.TenantID{tenant}, nil }
	m.rt.SeatAssignments = func(context.Context, store.Scope, string, string, bool) ([]SeatSubject, error) { return nil, nil }

	oliviaMine := h.doJSON("POST", "/v1/m/sessions/provider-accounts/mine", olivia, map[string]any{"driver": "opencode"}, hdr)
	oliviaID := model.ID(oliviaMine.body["owner_id"].(string))
	noahMine := h.doJSON("POST", "/v1/m/sessions/provider-accounts/mine", noah, map[string]any{"driver": "opencode"}, hdr)
	noahID := model.ID(noahMine.body["owner_id"].(string))

	// Seed 1: owned own-login account whose home lived in an old shared directory outside accountsRoot, marked shared_provider=true.
	legacySharedDir := t.TempDir()
	legacyConfig := filepath.Join(legacySharedDir, ".claude")
	if err := os.MkdirAll(legacyConfig, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyConfig, ".credentials.json"), []byte(`{"loggedIn":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ownedRef := "ppf_" + model.NewID().String()
	unownedRef := "ppf_" + model.NewID().String()
	unownedHome := t.TempDir()
	unownedConfig := filepath.Join(unownedHome, ".claude")
	if err := os.MkdirAll(unownedConfig, 0o700); err != nil {
		t.Fatal(err)
	}

	mutate := func(fn func(store.Scope) error) error { return m.Data.Mutate(ctx, tenant, fn) }
	if err := auth.FencedWrite(ctx, m.standingFor(ctx), tenant, []model.ID{oliviaID, noahID}, auth.FenceDirectory, mutate, func(sc store.Scope, _ bool) error {
		profiles, err := sc.Ext(providerProfileKind)
		if err != nil {
			return err
		}
		if _, err := profiles.Create(ctx, model.Record{
			colPPRef: ownedRef, colPPDriver: "claude", colPPEnvRef: testEnvRef,
			colPPConfigHome: legacyConfig, colPPUserHome: legacySharedDir, colPPDisplayName: "",
			colPPState: ProfileActive, colPPHomeSlot: activeHomeSlot(testEnvRef, "claude", legacyConfig),
			colPPAccountName: "olivia-legacy-shared", colPPHomeMode: AccountHomeManaged,
			colPPHomeGeneration: int64(0), colPPIsolationLevel: AccountIsolationShared, colPPAuthSource: AuthSourceAccountHome,
			colPPOwnerRef: oliviaID.String(), colPPSharedProvider: true,
		}); err != nil {
			return err
		}
		if _, err := profiles.Create(ctx, model.Record{
			colPPRef: unownedRef, colPPDriver: "claude", colPPEnvRef: testEnvRef,
			colPPConfigHome: unownedConfig, colPPUserHome: unownedHome, colPPDisplayName: "",
			colPPState: ProfileActive, colPPHomeSlot: activeHomeSlot(testEnvRef, "claude", unownedConfig),
			colPPAccountName: "team-legacy-shared", colPPHomeMode: AccountHomeManaged,
			colPPHomeGeneration: int64(0), colPPIsolationLevel: AccountIsolationShared, colPPAuthSource: AuthSourceAccountHome,
			colPPSharedProvider: true,
		}); err != nil {
			return err
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Run upgrade sweep via retireSharedSeats (called by Start).
	m.retireSharedSeats(ctx)

	// Verify 1: owned account moved to private 0700 home under accountsRoot, shared_provider=false, dedicated isolation.
	ownedAfter, err := m.GetProfile(ctx, tenant, ownedRef)
	if err != nil {
		t.Fatal(err)
	}
	if ownedAfter.SharedProvider {
		t.Errorf("upgraded owned account still has SharedProvider=true")
	}
	wantPrefix := filepath.Join(accountsRoot, tenant.String(), testEnvRef, ownedRef)
	if !strings.HasPrefix(ownedAfter.UserHome, wantPrefix) || !strings.HasPrefix(ownedAfter.ConfigHome, wantPrefix) {
		t.Errorf("upgraded owned account homes = (%q, %q), want inside private custody %q", ownedAfter.ConfigHome, ownedAfter.UserHome, wantPrefix)
	}
	if st, err := os.Stat(ownedAfter.UserHome); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("upgraded owned UserHome mode = %v (%v), want 0700", st, err)
	}
	if _, err := os.Stat(filepath.Join(ownedAfter.ConfigHome, ".credentials.json")); err != nil {
		t.Errorf("upgraded owned account lost credential file during move to private home: %v", err)
	}

	// Verify 2: unowned Engineer shared own-login account cleared SharedProvider, marked seat_needed_by ("needs seats"), and audited.
	unownedAfter, err := m.GetProfile(ctx, tenant, unownedRef)
	if err != nil {
		t.Fatal(err)
	}
	if unownedAfter.SharedProvider {
		t.Errorf("upgraded unowned shared own-login account still has SharedProvider=true")
	}
	if len(unownedAfter.SeatNeededBy) == 0 {
		t.Errorf("upgraded unowned shared own-login account has empty SeatNeededBy, want needs-seats notice")
	}
	audits := acctAuditsOf(t, m, tenant, auditSeatAssignmentsRetired)
	var targets []string
	for _, ev := range audits {
		if ref, _ := ev.meta["profile_ref"].(string); ref != "" {
			targets = append(targets, ref)
		}
	}
	if !slices.Contains(targets, unownedRef) {
		t.Errorf("audit %s targets = %v, want %s recorded", auditSeatAssignmentsRetired, targets, unownedRef)
	}

	// Neither Olivia nor Noah can launch on the retired unowned shared subscription seat.
	folder := registerTestWorkspace(t, m, tenant, t.TempDir())
	for who, tok := range map[string]string{"olivia": olivia, "noah": noah} {
		got := h.doJSON("POST", "/v1/m/sessions/runs", tok, map[string]any{
			"provider_profile_ref": unownedRef, "workspace_ref": folder, "transport": "stream-json", "isolation": "native",
		}, hdr)
		if got.code != http.StatusForbidden {
			t.Errorf("%s launch on upgraded unowned shared login = %d %s, want 403", who, got.code, got.raw)
		}
	}
}
