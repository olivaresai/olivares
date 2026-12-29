// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
)

// A password proof is the session's own, starts with the password and not with the sign-in,
// and ends with its window. The code the session used stays among its methods.
func TestPasswordProvenIsTheSessionsOwnAndEndsWithItsWindow(t *testing.T) {
	f := newTOTPFixture(t)
	clock := &totpRearmClock{at: time.Now()}
	f.a = auth.NewAuthenticator(f.st, clock).WithTOTPSeedSealer(f.sealer)
	signIn := func() auth.Principal {
		t.Helper()
		res, err := f.loginAs(f.user.Email)
		if err != nil {
			t.Fatal(err)
		}
		p, err := f.a.Authenticate(f.ctx, res.Token)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	mine, other := signIn(), signIn()
	if f.a.PasswordProven(mine) {
		t.Fatal("a sign-in counted as a password proof")
	}
	if err := f.a.ConfirmPassword(f.ctx, mine, "not the password", "127.0.0.1", nil); err == nil || f.a.PasswordProven(mine) {
		t.Fatalf("a wrong password proved the password (err=%v)", err)
	}
	if err := f.a.ConfirmPassword(f.ctx, mine, "correct horse battery staple", "127.0.0.1", nil); err != nil {
		t.Fatal(err)
	}
	if !f.a.PasswordProven(mine) || f.a.PasswordProven(other) {
		t.Fatalf("after the password: this session %v, another of the same person %v; want true, false",
			f.a.PasswordProven(mine), f.a.PasswordProven(other))
	}
	token := mine
	token.Kind = auth.KindToken
	if f.a.PasswordProven(token) || f.a.PasswordProven(auth.Principal{}) {
		t.Fatal("a principal that is no person's session passed as one")
	}
	clock.at = clock.at.Add(auth.PasswordProofTTL)
	if f.a.PasswordProven(mine) {
		t.Fatal("the proof outlived its window")
	}
}
