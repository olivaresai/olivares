// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Every opening of a secret granted to a person names who it is for: the launch's check of
// the value and each request the session proxy adds it to open it for the person whose
// grant it is, in that session, through that grant. The record of use (core/auth) reads it
// from there; without it the use would be the engine's own, with no person and no session.
// Any other secret the launch opens for that session (the provider's key of a keyed
// profile) names the same person and session, with no grant.
func TestGrantedSecretIsOpenedForItsPersonSessionAndGrant(t *testing.T) {
	ctx := context.Background()
	h := newDoorHarness(t, ":memory:")
	vault := &useVault{fakeVault: h.vault}
	h.m.rt.ProviderVault = vault

	dto, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(h.ivan))
	if err != nil {
		t.Fatalf("a launch by the person the secret was granted to: %v", err)
	}
	want := auth.SecretUse{Kind: auth.SecretUseSession, Person: h.ivan.UserID, Session: dto.RunRef, Grant: facturas.ID}
	granted, others := vault.openingsOf("env/facturas")
	atLaunch := len(granted)
	if atLaunch == 0 {
		t.Fatal("the launch opened no value of the granted secret")
	}
	forSession := auth.SecretUse{Kind: auth.SecretUseSession, Person: h.ivan.UserID, Session: dto.RunRef}
	for i, got := range others {
		if got != forSession {
			t.Errorf("opening %d of another secret at the launch names %+v, want %+v", i+1, got, forSession)
		}
	}
	door := doorOf(h.fr.lastSpec())
	if door == nil {
		t.Fatal("the session proxy holds no entry for the granted secret")
	}
	if _, refusal := door.Use(ctx); refusal != "" {
		t.Fatalf("a request the proxy adds the secret to was refused: %q", refusal)
	}
	granted, _ = vault.openingsOf("env/facturas")
	if len(granted) != atLaunch+1 {
		t.Fatalf("the secret was opened %d times after a launch that opened it %d and one request, want one more", len(granted), atLaunch)
	}
	for i, got := range granted {
		if got != want {
			t.Errorf("opening %d of the granted secret names %+v, want %+v", i+1, got, want)
		}
	}
}

// A launch made with a person's token opens the secret granted to that person for them: the
// launch's actor is the token, and the person is the account it belongs to, whose grant the
// launch asked. The record names that person, as a launch's attached secrets do
// (launchSecretUse), and never reads as nobody's.
func TestGrantedSecretOpenedForATokenLaunchNamesItsPerson(t *testing.T) {
	ctx := context.Background()
	h := newDoorHarness(t, ":memory:")
	vault := &useVault{fakeVault: h.vault}
	h.m.rt.ProviderVault = vault
	token := auth.Principal{Kind: auth.KindToken, UserID: h.ivan.UserID, CredID: model.NewID()}

	dto, err := createProfiledTestRun(t, h.m, ctx, h.tenant, h.launchAs(token))
	if err != nil {
		t.Fatalf("a launch by a token of the person the secret was granted to: %v", err)
	}
	granted, others := vault.openingsOf("env/facturas")
	if len(granted) == 0 {
		t.Fatal("the launch opened no value of the granted secret")
	}
	want := auth.SecretUse{Kind: auth.SecretUseSession, Person: h.ivan.UserID, Session: dto.RunRef, Grant: facturas.ID}
	for i, got := range granted {
		if got != want {
			t.Errorf("opening %d of the granted secret names %+v, want %+v", i+1, got, want)
		}
	}
	// The provider's key opened for the same launch names the token's person too.
	forSession := auth.SecretUse{Kind: auth.SecretUseSession, Person: h.ivan.UserID, Session: dto.RunRef}
	for i, got := range others {
		if got != forSession {
			t.Errorf("opening %d of another secret at the token's launch names %+v, want %+v", i+1, got, forSession)
		}
	}
}

// recordingGrantVault opens a session secret from the organization's sealed store with its
// record of use on (Olivares AI Engineer and Business), as the composition root's vault
// adapter does (cmd/olivares providerSecretVault.Open), and keeps whom each opening was
// for. Every other name, the provider's key, is the harness's.
type recordingGrantVault struct { //nolint:unused // used by modules/sessions/department_session_secret_door_use_test.go (//go:build enterprise)
	ProviderSecretVault
	secrets *auth.SecretStore
	mu      sync.Mutex
	uses    []auth.SecretUse
}

func (v *recordingGrantVault) Open(ctx context.Context, tenant model.TenantID, name string) ([]byte, error) { //nolint:unused // used by modules/sessions/department_session_secret_door_use_test.go (//go:build enterprise)
	if !sessionSecretName(name) {
		return v.ProviderSecretVault.Open(ctx, tenant, name)
	}
	use := auth.SecretUseFrom(ctx, auth.SecretUseEngine)
	v.mu.Lock()
	v.uses = append(v.uses, use)
	v.mu.Unlock()
	return v.secrets.ResolveFor(ctx, tenant, name, use)
}

// taken is whom each opening of a session secret since the last call was for.
func (v *recordingGrantVault) taken() []auth.SecretUse { //nolint:unused // used by modules/sessions/department_session_secret_door_use_test.go (//go:build enterprise)
	v.mu.Lock()
	defer v.mu.Unlock()
	uses := v.uses
	v.uses = nil
	return uses
}

// tenantSecretUses is the meta of every secret.use entry in the organization's own record.
func tenantSecretUses(t *testing.T, st store.Store, tenant model.TenantID) []map[string]any { //nolint:unused // used by modules/sessions/department_session_secret_door_use_test.go (//go:build enterprise)
	t.Helper()
	var out []map[string]any
	if err := st.View(t.Context(), tenant, func(sc store.Scope) error {
		return sc.Audit().(store.CanonicalWalker).WalkCanonical(t.Context(), 0, func(e model.AuditEvent, meta string, _ []byte) error {
			if e.Action != "secret.use" {
				return nil
			}
			var m map[string]any
			if err := json.Unmarshal([]byte(meta), &m); err != nil {
				return err
			}
			m["actor"] = e.Actor
			out = append(out, m)
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	return out
}
