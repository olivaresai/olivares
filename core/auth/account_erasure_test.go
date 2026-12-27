// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// eraseFrom erases the account from tenant as the tenant's erasure request does: it reads the
// account, then erases it (cmd/olivares erasurewiring.go EraseAccount).
func eraseFrom(t *testing.T, a *Authenticator, st store.Store, user model.ID, tenant model.TenantID) AccountErasure {
	t.Helper()
	ctx := context.Background()
	var out AccountErasure
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		seen, err := as.Users().Get(ctx, user)
		if err != nil {
			return err
		}
		out, err = a.EraseFromTenant(ctx, as, seen, tenant)
		return err
	}); err != nil {
		t.Fatalf("erase: %v", err)
	}
	return out
}

func accountOf(t *testing.T, st store.Store, user model.ID) model.User {
	t.Helper()
	ctx := context.Background()
	var u model.User
	if err := st.AuthView(ctx, func(as store.AuthScope) (err error) {
		u, err = as.Users().Get(ctx, user)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return u
}

func removalOf(t *testing.T, st store.Store, user model.ID, tenant model.TenantID) model.TenantExclusion {
	t.Helper()
	ctx := context.Background()
	var rec model.TenantExclusion
	if err := st.AuthView(ctx, func(as store.AuthScope) error {
		found := false
		var err error
		if rec, found, err = retirementRecord(ctx, as, user, tenant); err == nil && !found {
			err = errors.New("no removal on record")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return rec
}

// authRowsText is every row of the auth partition that an account can leave something in, as
// lower-case text.
func authRowsText(t *testing.T, st store.Store) string {
	t.Helper()
	ctx := context.Background()
	var text strings.Builder
	add := func(rows any, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(rows)
		if err != nil {
			t.Fatal(err)
		}
		text.Write(raw)
		text.WriteByte('\n')
	}
	if err := st.AuthView(ctx, func(as store.AuthScope) error {
		every := model.Query{}
		add(drainList(ctx, as.Users().List, every))
		add(drainList(ctx, as.Memberships().List, every))
		add(drainList(ctx, as.Sessions().List, every))
		add(drainList(ctx, as.Tokens().List, every))
		add(drainList(ctx, as.Invites().List, every))
		add(drainList(ctx, as.WebAuthnCredentials().List, every))
		add(drainList(ctx, as.TOTPCredentials().List, every))
		add(drainList(ctx, as.TOTPRecoveryCodes().List, every))
		add(drainList(ctx, as.TenantExclusions().List, every))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return strings.ToLower(text.String())
}

// authLedgerText is what the deployment's own ledger says of who did what, as lower-case text. No
// erasure rewrites it, so nothing may have written a person's name or address there.
func authLedgerText(t *testing.T, st store.Store) string {
	t.Helper()
	ctx := context.Background()
	var text strings.Builder
	if err := st.AuthView(ctx, func(as store.AuthScope) error {
		walker, ok := as.Audit().(store.CanonicalWalker)
		if !ok {
			return errors.New("audit lacks canonical metadata")
		}
		return walker.WalkCanonical(ctx, 1, func(ev model.AuditEvent, meta string, _ []byte) error {
			text.WriteString(ev.Actor + " " + ev.Action + " " + meta + "\n")
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	return strings.ToLower(text.String())
}

// TestEraseFromTenantLeavesNothingOfThePerson: when no other organization holds the account, a
// tenant's erasure takes the person out of every row the auth partition keeps of it. The account's
// id stays, because the ledger names it; it signs in no one and joins nothing, and the same address
// makes a new account.
func TestEraseFromTenantLeavesNothingOfThePerson(t *testing.T) {
	forEachConsentEngine(t, func(t *testing.T, st store.Store) {
		ctx := context.Background()
		a := NewAuthenticator(st, nil)
		super := consentSuperadmin(t, ctx, a)
		tenant := consentTenant(t, st, "erase-all")
		const password = "blue-notebook-123"
		created, err := a.CreateUser(ctx, super, NewUser{Email: "maria@vega.example", DisplayName: "Maria Vega", Password: password, Tenant: tenant, Role: RoleEditor})
		if err != nil {
			t.Fatal(err)
		}
		user := created.ID
		signedIn, _, err := a.Login(ctx, "maria@vega.example", password, "203.0.113.7")
		if err != nil {
			t.Fatal(err)
		}
		cred, err := NewCredential(PrefixSession)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
			now := model.SystemClock{}.Now()
			u, err := as.Users().Get(ctx, user)
			if err != nil {
				return err
			}
			u.ExternalID, u.SsoSubject = "directory-maria", "https://idp.vega.example\x1fmaria"
			u.EmployeeNumber, u.Department, u.Manager = "E-1207", "Harbor desk", "directory-tomas"
			if _, err := as.Users().Update(ctx, u); err != nil {
				return err
			}
			if _, err := as.Sessions().Create(ctx, model.AuthSession{
				UserID: user, Selector: cred.Selector, SecretHash: cred.SecretHash, ExpiresAt: now, AAL: AAL1,
				CreatedIP: "203.0.113.7", DeviceName: "Maria's phone", IdPSession: "https://idp.vega.example\x1fmaria-sid",
			}); err != nil {
				return err
			}
			for _, tok := range []model.APIToken{
				{Name: "maria's laptop", UserID: user, Selector: "erase-own", SecretHash: []byte{1}, BoundTenantID: tenant, Role: RoleEditor},
				{Name: "maria's old laptop", UserID: user, Selector: "erase-old", SecretHash: []byte{2}, BoundTenantID: tenant, Role: RoleEditor, Revoked: true},
				{Name: "release pipeline", UserID: user, Selector: "erase-system", SecretHash: []byte{3}, IsSuperadmin: true},
			} {
				if _, err := as.Tokens().Create(ctx, tok); err != nil {
					return err
				}
			}
			if _, err := as.Invites().Create(ctx, model.UserInvite{
				Email: "maria@vega.example", TargetTenantID: tenant, Role: RoleEditor, Selector: "erase-invite", SecretHash: []byte{4},
				ExpiresAt: now, AcceptedAt: &now, CreatedBy: super.Actor(),
			}); err != nil {
				return err
			}
			if _, err := as.WebAuthnCredentials().Create(ctx, model.WebAuthnCredential{UserID: user, Name: "Maria's key", CredentialID: "passkey-1", Credential: []byte(`{}`)}); err != nil {
				return err
			}
			if _, err := as.TOTPCredentials().Create(ctx, model.TOTPCredential{AccountID: user, SeedSealed: "sealed", Algorithm: "SHA1", Digits: 6, Period: 30, ConfirmedAt: &now}); err != nil {
				return err
			}
			_, err = as.TOTPRecoveryCodes().Create(ctx, model.TOTPRecoveryCode{AccountID: user, CodeHash: []byte("code")})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		words := []string{"maria", "vega.example", "203.0.113.7", "e-1207", "harbor desk", "directory-tomas", "passkey-1"}
		before := authRowsText(t, st)
		for _, word := range words {
			if !strings.Contains(before, word) {
				t.Fatalf("the fixture holds no %q before the erasure: this test would prove nothing about it", word)
			}
		}

		got := eraseFrom(t, a, st, user, tenant)
		if !got.Anonymized || got.AlreadyErased || !got.Directory || got.SystemTokens != 1 {
			t.Errorf("erasure = %+v, want the account anonymized, its directory named and one system token left", got)
		}
		after := authRowsText(t, st)
		for _, word := range words {
			if strings.Contains(after, word) {
				t.Errorf("the auth partition still says %q after the erasure:\n%s", word, after)
			}
		}
		for _, name := range []string{"maria", "vega.example"} {
			if ledger := authLedgerText(t, st); strings.Contains(ledger, name) {
				t.Errorf("the deployment's ledger names the erased person (%q):\n%s", name, ledger)
			}
		}
		u := accountOf(t, st, user)
		if !AccountErased(u) || u.ID != user || u.Status != model.StatusInactive || u.DisplayName != erasedName || u.PasswordHash != "" ||
			u.CredentialCustody != created.CredentialCustody || u.CustodyTenantID != created.CustodyTenantID {
			t.Errorf("the erased account = %+v, want its id and custody, inactive, and nothing of the person", u)
		}
		if err := st.AuthView(ctx, func(as store.AuthScope) error {
			tokens, err := drainList(ctx, as.Tokens().List, byEq("user_id", user.String(), 0))
			for _, tok := range tokens {
				if tok.Revoked == tok.IsSuperadmin {
					t.Errorf("token %q (system %t) revoked = %t; want the person's own revoked and the deployment's left", tok.Name, tok.IsSuperadmin, tok.Revoked)
				}
			}
			if len(tokens) != 3 {
				t.Errorf("tokens after the erasure = %d, want the 3 rows kept", len(tokens))
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}

		if _, err := a.Authenticate(ctx, signedIn); err == nil {
			t.Error("the erased account's session still authenticates")
		}
		for _, address := range []string{"maria@vega.example", erasedEmail(user)} {
			if _, _, err := a.Login(ctx, address, password, "203.0.113.8"); err == nil {
				t.Errorf("a sign-in as %s succeeds after the erasure", address)
			}
		}
		standing, err := a.Standing(ctx, tenant, []model.ID{user})
		if err != nil || !errors.Is(standing[user].Refusal(), ErrSubjectErased) {
			t.Errorf("standing of the erased account = %+v (%v), want %v", standing[user], err, ErrSubjectErased)
		}
		if _, err := a.GrantMembership(ctx, super, user, tenant, RoleViewer, ""); !errors.Is(err, ErrSubjectErased) {
			t.Errorf("a membership for the erased account = %v, want %v", err, ErrSubjectErased)
		}
		if again := eraseFrom(t, a, st, user, tenant); !again.AlreadyErased || again.Anonymized {
			t.Errorf("a second erasure = %+v, want it already erased", again)
		}
		if now := accountOf(t, st, user); now.Version != u.Version {
			t.Errorf("a refused membership and a second erasure moved the erased account from version %d to %d", u.Version, now.Version)
		}
		back, err := a.CreateUser(ctx, super, NewUser{Email: "maria@vega.example", Password: password, Tenant: tenant, Role: RoleViewer})
		if err != nil || back.ID == user {
			t.Errorf("the person coming back = %s (%v), want a new account", back.ID, err)
		}
	})
}

// TestEraseFromTenantAsksWhoElseHoldsTheAccount: a tenant's erasure anonymizes an account only when
// no other organization holds it. Whatever the answer, the tenant's own part goes.
func TestEraseFromTenantAsksWhoElseHoldsTheAccount(t *testing.T) {
	forEachConsentEngine(t, func(t *testing.T, st store.Store) {
		ctx := context.Background()
		a := NewAuthenticator(st, nil)
		here, there := consentTenant(t, st, "erase-here"), consentTenant(t, st, "erase-there")
		mine := model.User{CredentialCustody: model.CustodyTenant, CustodyTenantID: here}
		theirs := model.User{CredentialCustody: model.CustodyTenant, CustodyTenantID: there}
		removed := func(tenant model.TenantID, by string, state model.RetirementState) []model.TenantExclusion {
			return []model.TenantExclusion{{TargetTenantID: tenant, Kind: model.ExclusionOffboard, CreatedBy: by, RetirementGeneration: 1, RetirementState: state}}
		}
		const admin, erasure = "user:administrator", "local:erasure:server"
		for _, tc := range []struct {
			name    string
			user    model.User
			members []model.TenantID
			removed []model.TenantExclusion
			want    bool
		}{
			{"a member of unknown origin", model.User{}, []model.TenantID{here}, nil, true},
			{"a member the deployment created", model.User{CredentialCustody: model.CustodyDeployment}, []model.TenantID{here}, nil, true},
			{"a member this organization created", mine, []model.TenantID{here}, nil, true},
			{"someone this organization created and is no member any more", mine, nil, nil, true},
			{"someone this organization removed before", model.User{CredentialCustody: model.CustodyDeployment}, nil, removed(here, admin, model.RetirementRetired), true},
			{"a member of another organization too", model.User{}, []model.TenantID{here, there}, nil, false},
			{"a member only of another organization", model.User{}, []model.TenantID{there}, nil, false},
			{"a member another organization created", theirs, []model.TenantID{here}, nil, false},
			{"a member another organization created and is removing", theirs, []model.TenantID{here}, removed(there, admin, model.RetirementRetiring), false},
			{"a member another organization created, removed and admitted again", theirs, []model.TenantID{here}, removed(there, admin, model.RetirementLifted), false},
			{"a member another organization created and has removed", theirs, []model.TenantID{here}, removed(there, admin, model.RetirementRetired), true},
			{"a member another organization created and erased", theirs, []model.TenantID{here}, removed(there, erasure, model.RetirementRetiring), true},
			{"another organization's removal still looks for the person", model.User{}, []model.TenantID{here}, removed(there, admin, model.RetirementRetiring), false},
			{"another organization's removal waits for someone", model.User{}, []model.TenantID{here}, removed(there, admin, model.RetirementBlocked), false},
			{"another organization's removal is complete", model.User{}, []model.TenantID{here}, removed(there, admin, model.RetirementRetired), true},
			{"another organization's own erasure removed the person", model.User{}, []model.TenantID{here}, removed(there, erasure, model.RetirementRetiring), true},
			{"someone this organization never had, whom the deployment created", model.User{CredentialCustody: model.CustodyDeployment}, nil, nil, false},
			{"someone this organization never had, whom another one removed", model.User{}, nil, removed(there, admin, model.RetirementRetired), false},
			{"someone of unknown origin whom no organization has", model.User{}, nil, nil, true},
			{"a superadmin", model.User{IsSuperadmin: true}, []model.TenantID{here}, nil, false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				seed := tc.user
				seed.Email, seed.DisplayName, seed.Status = strings.ToLower(model.NewID().String())+"@held.example", "Maria", model.StatusActive
				var u model.User
				if err := st.AuthMutate(ctx, func(as store.AuthScope) (err error) {
					if u, err = as.Users().Create(ctx, seed); err != nil {
						return err
					}
					for _, tenant := range tc.members {
						if _, err := as.Memberships().Create(ctx, model.Membership{UserID: u.ID, TargetTenantID: tenant, Role: RoleViewer}); err != nil {
							return err
						}
					}
					for _, rec := range tc.removed {
						rec.UserID = u.ID
						if _, err := as.TenantExclusions().Create(ctx, rec); err != nil {
							return err
						}
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}

				if got := eraseFrom(t, a, st, u.ID, here); got.Anonymized != tc.want || got.AlreadyErased {
					t.Errorf("erasure = %+v, want anonymized %t", got, tc.want)
				}
				now := accountOf(t, st, u.ID)
				if AccountErased(now) != tc.want {
					t.Errorf("the account = %q %q %s, want erased %t", now.Email, now.DisplayName, now.Status, tc.want)
				}
				if !tc.want && (now.Email != seed.Email || now.DisplayName != seed.DisplayName || now.Status != model.StatusActive) {
					t.Errorf("an account held elsewhere was changed: %q %q %s", now.Email, now.DisplayName, now.Status)
				}
				if err := st.AuthView(ctx, func(as store.AuthScope) error {
					if _, member, err := membershipOf(ctx, as, u.ID, here); err != nil || member {
						t.Errorf("the person is still a member here (%v)", err)
					}
					for _, tenant := range tc.members {
						if _, member, err := membershipOf(ctx, as, u.ID, tenant); tenant != here && (err != nil || !member) {
							t.Errorf("the erasure reached the person's membership elsewhere (%v)", err)
						}
					}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			})
		}
	})
}

// TestTheLastOrganizationToEraseAnonymizesTheAccount: two organizations erase the person one after
// the other, before the first one's removal has completed. The first leaves the account to the
// second, and the second anonymizes it, also when it was the first that had created it. A restore
// that replays both erasures in order runs the same two steps.
func TestTheLastOrganizationToEraseAnonymizesTheAccount(t *testing.T) {
	forEachConsentEngine(t, func(t *testing.T, st store.Store) {
		ctx := context.Background()
		a := NewAuthenticator(st, nil)
		first, last := consentTenant(t, st, "erase-first"), consentTenant(t, st, "erase-last")
		for _, creator := range []struct {
			name   string
			tenant model.TenantID
		}{{"unknown", ""}, {"first", first}, {"last", last}} {
			t.Run("created by "+creator.name, func(t *testing.T) {
				user := consentMember(t, ctx, st, "maria@"+creator.name+".example", first, last)
				if creator.tenant != "" {
					if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
						u, err := as.Users().Get(ctx, user)
						if err != nil {
							return err
						}
						u.CredentialCustody, u.CustodyTenantID = model.CustodyTenant, creator.tenant
						_, err = as.Users().Update(ctx, u)
						return err
					}); err != nil {
						t.Fatal(err)
					}
				}
				if got := eraseFrom(t, a, st, user, first); got.Anonymized || AccountErased(accountOf(t, st, user)) {
					t.Fatalf("the first organization's erasure = %+v, want the account left to the other one", got)
				}
				if rec := removalOf(t, st, user, first); rec.RetirementState != model.RetirementRetiring {
					t.Fatalf("the first organization's removal is %s: this test needs it not completed", rec.RetirementState)
				}
				if got := eraseFrom(t, a, st, user, last); !got.Anonymized || !AccountErased(accountOf(t, st, user)) {
					t.Fatalf("the last organization's erasure = %+v, want the account anonymized", got)
				}
			})
		}
	})
}

// TestAnErasureTakesOverAnEarlierRemoval: an organization that removed the person and later erases
// them has let them go for good, whoever its first removal was by: the record says so, in the same
// retirement, and another organization's erasure then anonymizes the account.
func TestAnErasureTakesOverAnEarlierRemoval(t *testing.T) {
	forEachConsentEngine(t, func(t *testing.T, st store.Store) {
		ctx := context.Background()
		a := NewAuthenticator(st, nil)
		super := consentSuperadmin(t, ctx, a)
		first, last := consentTenant(t, st, "take-first"), consentTenant(t, st, "take-last")
		user := consentMember(t, ctx, st, "maria@take.example", first, last)
		if err := a.RemoveMember(ctx, super, first, user); err != nil {
			t.Fatal(err)
		}
		removal := removalOf(t, st, user, first)
		if got := eraseFrom(t, a, st, user, first); got.Anonymized {
			t.Fatalf("erasure = %+v, want the account left to the organization it is a member of", got)
		}
		taken := removalOf(t, st, user, first)
		if !erasureRemoval(taken.CreatedBy) || taken.ID != removal.ID || taken.RetirementGeneration != removal.RetirementGeneration || taken.RetirementState != removal.RetirementState {
			t.Errorf("the removal after the erasure = %+v, was %+v; want the same one, by the erasure", taken, removal)
		}
		if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
			_, err := a.scopedOffboard(ctx, as, super, user, first, memberRemoveCause)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if again := removalOf(t, st, user, first); again.CreatedBy != taken.CreatedBy {
			t.Errorf("a later removal by %s took the erasure's record over", again.CreatedBy)
		}
		if got := eraseFrom(t, a, st, user, last); !got.Anonymized {
			t.Errorf("the other organization's erasure = %+v, want the account anonymized", got)
		}
	})
}

// TestEraseFromTenantRefusesAnAccountWhoseNamesMoved: the legal holds were asked by the names the
// caller read. When one of them changed since, nothing is written: a hold on the new name may
// exist, and once the account is anonymized no name would find it.
func TestEraseFromTenantRefusesAnAccountWhoseNamesMoved(t *testing.T) {
	forEachConsentEngine(t, func(t *testing.T, st store.Store) {
		ctx := context.Background()
		a := NewAuthenticator(st, nil)
		tenant := consentTenant(t, st, "erase-moved")
		user := consentMember(t, ctx, st, "maria@moved.example", tenant)
		seen := accountOf(t, st, user)
		if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
			u := seen
			u.Email = "maria.vega@moved.example"
			_, err := as.Users().Update(ctx, u)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		renamed := accountOf(t, st, user)
		err := st.AuthMutate(ctx, func(as store.AuthScope) error {
			_, err := a.EraseFromTenant(ctx, as, seen, tenant)
			return err
		})
		if !errors.Is(err, store.ErrConflict) {
			t.Fatalf("erasure on names that moved = %v, want %v", err, store.ErrConflict)
		}
		if now := accountOf(t, st, user); now.Version != renamed.Version || now.Email != renamed.Email {
			t.Errorf("the refused erasure changed the account: %+v, was %+v", now, renamed)
		}
		if err := st.AuthView(ctx, func(as store.AuthScope) error {
			_, member, err := membershipOf(ctx, as, user, tenant)
			if err == nil && !member {
				t.Error("the refused erasure removed the person from the organization")
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	})
}
