// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"errors"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A passkey works only for the name it was made for. When the administrative step-up
// requires a passkey, a new console address that moves the relying party would leave the
// last system administrator, whose only step-up is a passkey, unable to meet it: the change
// is refused, and nothing is saved. It goes through once a system administrator holds a
// passkey proven at the new name, or once the policy lets an authenticator code in.
func TestAddressChangeKeepsAPasskeyStepUpForTheLastAdministrator(t *testing.T) {
	f := newTOTPFixture(t)
	const oldRP, newRP = "olivares.example.test", "console.example.test"
	addPasskey := func(user model.ID, id, rpID string) {
		t.Helper()
		if err := f.st.AuthMutate(f.ctx, func(as store.AuthScope) error {
			_, err := as.WebAuthnCredentials().Create(f.ctx, model.WebAuthnCredential{UserID: user, CredentialID: id, Credential: []byte(`{}`), RPID: rpID})
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	saved := func() string {
		t.Helper()
		x, err := f.a.ConsoleExposure(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		return x.PublicURL
	}
	addPasskey(f.admin.ID, "b2xk", oldRP)
	setStepUpPolicy(t, f.ctx, f.st, auth.StepUpPasskey)
	f.a.ReloadStepUp()
	res, err := f.loginAs(f.admin.Email)
	if err != nil {
		t.Fatal(err)
	}
	actor, err := f.a.Authenticate(f.ctx, res.Token)
	if err != nil {
		t.Fatal(err)
	}
	actor.AAL = auth.AAL3 // a fresh passkey step-up at the old name

	move := auth.RelyingPartyChange{From: oldRP, To: newRP}
	if err := f.a.SetConsolePublicURL(f.ctx, actor, "https://"+newRP, move); !errors.Is(err, auth.ErrAddressStrandsPasskeys) {
		t.Fatalf("the last administrator, passkey only, moves the relying party: %v; want ErrAddressStrandsPasskeys", err)
	}
	if got := saved(); got != "" {
		t.Fatalf("a refused change saved %q", got)
	}
	// An address the passkeys cannot follow at all (an IP is no relying party) is refused too.
	if err := f.a.SetConsolePublicURL(f.ctx, actor, "https://192.0.2.7:8443", auth.RelyingPartyChange{From: oldRP}); !errors.Is(err, auth.ErrAddressStrandsPasskeys) {
		t.Fatalf("moving to an address with no relying party: %v; want ErrAddressStrandsPasskeys", err)
	}
	// A passkey at the new name held by someone who is not a system administrator, or by an
	// inactive one, gives the administrators no way in.
	addPasskey(f.user.ID, "dXNlcg", newRP)
	retired := f.createUser("retired@totp.test", true)
	addPasskey(retired.ID, "cmV0aXJlZA", newRP)
	if err := f.st.AuthMutate(f.ctx, func(as store.AuthScope) error {
		u, err := as.Users().Get(f.ctx, retired.ID)
		if err != nil {
			return err
		}
		u.Status = model.StatusInactive
		_, err = as.Users().Update(f.ctx, u)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.a.SetConsolePublicURL(f.ctx, actor, "https://"+newRP, move); !errors.Is(err, auth.ErrAddressStrandsPasskeys) {
		t.Fatalf("only a member's and an inactive administrator's passkeys at the new name: %v; want ErrAddressStrandsPasskeys", err)
	}
	// The same name, a port change, or the explicit relying party in force: nothing moves.
	if err := f.a.SetConsolePublicURL(f.ctx, actor, "https://"+oldRP+":9443", auth.RelyingPartyChange{From: oldRP, To: oldRP}); err != nil {
		t.Fatalf("a change that keeps the relying party: %v", err)
	}
	// Under totp an authenticator code keeps a way in: the move goes through.
	setStepUpPolicy(t, f.ctx, f.st, auth.StepUpTOTP)
	f.a.ReloadStepUp()
	if err := f.a.SetConsolePublicURL(f.ctx, actor, "https://"+newRP, move); err != nil {
		t.Fatalf("moving the relying party under totp: %v", err)
	}
	if got := saved(); got != "https://"+newRP {
		t.Fatalf("saved %q, want the new address", got)
	}
	// Back under passkey, an active system administrator with a passkey proven at the new
	// name is the way in.
	setStepUpPolicy(t, f.ctx, f.st, auth.StepUpPasskey)
	f.a.ReloadStepUp()
	const thirdRP = "third.example.test"
	addPasskey(f.admin.ID, "dGhpcmQ", thirdRP)
	if err := f.a.SetConsolePublicURL(f.ctx, actor, "https://"+thirdRP, auth.RelyingPartyChange{From: newRP, To: thirdRP}); err != nil {
		t.Fatalf("the administrator holds a passkey at the new name: %v", err)
	}
}
