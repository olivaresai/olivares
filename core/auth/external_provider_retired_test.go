// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

const retiredIssuer = "https://keycloak.corp.example/realms/corp"

// retire turns the fixture's directory off, as its administrator does before the organization
// moves to an identity provider. The directory keeps everything else it stores.
func (f *externalFixture) retire(t *testing.T) {
	t.Helper()
	if _, err := f.service.PutConfigIdP(context.Background(), f.super, f.tenant, "corp", externalInput(false)); err != nil {
		t.Fatal(err)
	}
}

// events are the audit records of one action, oldest first, each with its stored details: a
// plain walk leaves those out.
func (f *externalFixture) events(t *testing.T, action string) []model.AuditEvent {
	t.Helper()
	var out []model.AuditEvent
	if err := f.st.AuthView(context.Background(), func(as store.AuthScope) error {
		stored, ok := as.Audit().(store.CanonicalWalker)
		if !ok {
			return errors.New("the audit log does not give an event's stored details")
		}
		return stored.WalkCanonical(context.Background(), 0, func(e model.AuditEvent, details string, _ []byte) error {
			if e.Action != action {
				return nil
			}
			out = append(out, e)
			return json.Unmarshal([]byte(details), &out[len(out)-1].Meta)
		})
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// configOf is the stored configuration of one provider.
func (f *externalFixture) configOf(t *testing.T, scope model.TenantID, alias string) model.FederationConfig {
	t.Helper()
	var config model.FederationConfig
	if err := f.st.AuthView(context.Background(), func(as store.AuthScope) error {
		rows, _, err := as.FederationConfigs().List(context.Background(), byTenantAlias(scope, alias))
		if err == nil && len(rows) == 1 {
			config = rows[0]
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return config
}

func (f *externalFixture) subjectOf(t *testing.T, user model.ID) string {
	t.Helper()
	var subject string
	if err := f.st.AuthView(context.Background(), func(as store.AuthScope) error {
		u, err := as.Users().Get(context.Background(), user)
		subject = u.SsoSubject
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return subject
}

func (f *externalFixture) domainsOf(t *testing.T, scope model.TenantID, alias string) []string {
	t.Helper()
	view, err := f.service.GetConfigIdP(context.Background(), scope, alias)
	if err != nil {
		t.Fatal(err)
	}
	return view.ClaimedDomains
}

// A directory that is turned off signs nobody in, so it does not hold its email domain
// against the organization's identity provider, nor against the deployment's: the domain
// moves to the provider that claims it, in the write that claims it, and only that domain.
// The directory asks for it again like any other claimant.
func TestADirectoryTurnedOffGivesItsDomainToTheProviderThatClaimsIt(t *testing.T) {
	ctx := context.Background()
	for name, target := range map[string]struct {
		scope func(*externalFixture) model.TenantID
		alias string
	}{
		"the organization's identity provider": {func(f *externalFixture) model.TenantID { return f.tenant }, "keycloak"},
		"the deployment's identity provider":   {func(*externalFixture) model.TenantID { return auth.GlobalFederationScope }, model.DefaultFederationAlias},
	} {
		t.Run(name, func(t *testing.T) {
			f := newExternalFixture(t)
			directory := func(enabled bool) auth.FederationConfigInput {
				in := externalInput(enabled)
				in.ClaimedDomains = []string{"corp.example", "plant.example"}
				return in
			}
			for _, enabled := range []bool{true, false} {
				if _, err := f.service.PutConfigIdP(ctx, f.super, f.tenant, "corp", directory(enabled)); err != nil {
					t.Fatal(err)
				}
			}
			scope := target.scope(f)
			if _, err := f.service.PutConfigIdP(ctx, f.super, scope, target.alias, oidcDomains(retiredIssuer, true, "corp.example")); err != nil {
				t.Fatalf("the domain of a directory that is off was refused: %v", err)
			}
			if got := f.domainsOf(t, scope, target.alias); !slices.Equal(got, []string{"corp.example"}) {
				t.Errorf("the identity provider claims %v, want corp.example", got)
			}
			if got := f.domainsOf(t, f.tenant, "corp"); !slices.Equal(got, []string{"plant.example"}) {
				t.Errorf("the directory still claims %v, want plant.example alone", got)
			}
			if got := u5Issuer(t, f.service, auth.SelectionInput{EmailDomain: "corp.example"}); got != retiredIssuer {
				t.Errorf("a sign-in for corp.example goes to %q, want the identity provider", got)
			}
			held, claims := f.configOf(t, f.tenant, "corp").ID, f.configOf(t, scope, target.alias).ID
			released := f.events(t, "federation.config.domain_released")
			if len(released) != 1 || released[0].TargetKind != "core.federation_config" || held.IsZero() || released[0].TargetID != held {
				t.Fatalf("released events = %+v, want one on the directory's configuration %s", released, held)
			}
			if released[0].Meta["to"] != claims.String() {
				t.Errorf("the domain was released to %v, want the identity provider %s", released[0].Meta["to"], claims)
			}

			_, err := f.service.PutConfigIdP(ctx, f.super, f.tenant, "corp", directory(true))
			var claimed *auth.DomainClaimedError
			if !errors.As(err, &claimed) || claimed.Domain != "corp.example" || !claimed.ByDirectory {
				t.Fatalf("the directory took its domain back from the identity provider: %v", err)
			}
		})
	}
}

// The domain stays where it is when its holder still answers for it: a directory that is on,
// the directory of another organization whatever its state, and an identity provider, which
// has a form where the domain is removed.
func TestADomainIsNotTakenFromAHolderThatAnswersForIt(t *testing.T) {
	ctx := context.Background()
	refused := func(t *testing.T, f *externalFixture, scope model.TenantID, holder string) {
		t.Helper()
		_, err := f.service.PutConfigIdP(ctx, f.super, scope, "keycloak", oidcDomains(retiredIssuer, false, "corp.example"))
		var claimed *auth.DomainClaimedError
		if !errors.As(err, &claimed) || claimed.HolderKind != holder {
			t.Fatalf("claim = %v, want refused naming the holder as %s", err, holder)
		}
		if got := f.events(t, "federation.config.domain_released"); len(got) != 0 {
			t.Fatalf("a refused claim released a domain: %+v", got)
		}
	}
	t.Run("a directory that is on", func(t *testing.T) {
		f := newExternalFixture(t)
		f.activate(t)
		refused(t, f, f.tenant, auth.DomainHolderDirectory)
	})
	t.Run("the directory of another organization", func(t *testing.T) {
		f := newExternalFixture(t)
		f.activate(t)
		f.retire(t)
		refused(t, f, provisionTenant(t, f.st, "another-organization"), auth.DomainHolderOtherScope)
	})
	t.Run("an identity provider that is off", func(t *testing.T) {
		f := newExternalFixture(t)
		if _, err := f.service.PutConfigIdP(ctx, f.super, f.tenant, "sso", oidcDomains("https://sso.corp.example", false, "corp.example")); err != nil {
			t.Fatal(err)
		}
		refused(t, f, f.tenant, auth.DomainHolderIdentityProvider)
	})
}

// A claim that is refused for another reason leaves the directory its domain: the release is
// part of the write it serves.
func TestARefusedProviderReleasesNoDomain(t *testing.T) {
	ctx := context.Background()
	f := newExternalFixture(t)
	f.activate(t)
	f.retire(t)
	if _, err := f.service.PutConfigIdP(ctx, f.super, f.tenant, "sso", oidcDomains("https://sso.corp.example", true, "sso.example")); err != nil {
		t.Fatal(err)
	}
	refusal := errors.New("no second identity provider")
	f.service = auth.NewFederationService(f.st, fedTestSealer{}, fedTestBuilder, auth.NoFederation{}, fedTestMultiIDP{refuse: refusal}).WithExternalProviderBuilder(f.builder)
	if _, err := f.service.PutConfigIdP(ctx, f.super, f.tenant, "keycloak", oidcDomains(retiredIssuer, true, "corp.example")); !errors.Is(err, refusal) {
		t.Fatalf("second active provider = %v, want the refusal", err)
	}
	if got := f.domainsOf(t, f.tenant, "corp"); !slices.Equal(got, []string{"corp.example"}) {
		t.Fatalf("the refused provider left the directory with %v", got)
	}
	if got := f.events(t, "federation.config.domain_released"); len(got) != 0 {
		t.Fatalf("the refused provider released a domain: %+v", got)
	}
}

// People who signed in through a directory the organization has left sign in through the
// provider that answers for their email domain now, with the account and the role they had:
// their verified address selects it, once, and from then on the new subject does.
func TestPeopleOfADirectoryTurnedOffSignInThroughTheProviderThatTookItsDomain(t *testing.T) {
	ctx := context.Background()
	for name, scopeOf := range map[string]func(*externalFixture) (model.TenantID, string){
		"the organization's identity provider": func(f *externalFixture) (model.TenantID, string) { return f.tenant, "keycloak" },
		"the deployment's identity provider":   func(*externalFixture) (model.TenantID, string) { return "", model.DefaultFederationAlias },
	} {
		t.Run(name, func(t *testing.T) {
			f := newExternalFixture(t)
			f.activate(t)
			person, _, err := f.prepare()
			if err != nil {
				t.Fatal(err)
			}
			f.retire(t)
			signIn, alias := scopeOf(f)
			config := signIn
			if config == "" {
				config = auth.GlobalFederationScope
			}
			if _, err := f.service.PutConfigIdP(ctx, f.super, config, alias, oidcDomains(retiredIssuer, true, "corp.example")); err != nil {
				t.Fatal(err)
			}
			identity := auth.FederatedIdentity{Protocol: auth.ProtocolOIDC, Issuer: retiredIssuer, Subject: "kc-1", Email: "account@corp.example"}

			// An address the provider did not verify selects nobody.
			if _, _, err := f.a.CompleteSSO(ctx, identity, "10.0.0.5", signIn, false); !errors.Is(err, auth.ErrUnauthenticated) {
				t.Fatalf("an unverified address signed in: %v", err)
			}
			if got := f.subjectOf(t, person.ID); got != person.SsoSubject {
				t.Fatalf("a refused sign-in changed the link to %q", got)
			}

			identity.EmailVerified = true
			token, session, err := f.a.CompleteSSO(ctx, identity, "10.0.0.5", signIn, false)
			if err != nil || session.UserID != person.ID {
				t.Fatalf("sign-in through the new provider = %s / %v, want the person's own account", session.UserID, err)
			}
			if principal, err := f.a.Authenticate(ctx, token); err != nil {
				t.Fatal(err)
			} else if role, _ := principal.RoleIn(f.tenant); role != auth.RoleViewer {
				t.Fatalf("role after the move = %q, want the role the directory's sign-in gave", role)
			}
			if got := f.subjectOf(t, person.ID); got != identity.QualifiedSubject() {
				t.Fatalf("link after the move = %q, want the new provider's", got)
			}
			bound := f.events(t, "sso.user.subject_bound")
			directory := f.configOf(t, f.tenant, "corp").ID.String()
			if len(bound) != 1 || bound[0].TargetID != person.ID || bound[0].Meta["replaced_provider"] != directory {
				t.Fatalf("binding events = %+v, want one that names the directory %s it left", bound, directory)
			}

			// The new subject alone carries the account from now on.
			identity.Email, identity.EmailVerified = "renamed@corp.example", false
			if _, session, err := f.a.CompleteSSO(ctx, identity, "10.0.0.5", signIn, false); err != nil || session.UserID != person.ID {
				t.Fatalf("second sign-in by subject = %s / %v", session.UserID, err)
			}
			if users, _, _ := externalAccountCounts(t, f); users != 2 {
				t.Fatalf("%d accounts, want the superadmin and the person", users)
			}
		})
	}
}

// Every other link still holds: the address alone never moves an account from a directory
// that is on or still answers for the domain, from another organization's directory, or from
// another identity provider. A sign-in that provisions nothing leaves the link as it is.
func TestAnAddressDoesNotMoveALinkThatHolds(t *testing.T) {
	ctx := context.Background()
	identity := auth.FederatedIdentity{Protocol: auth.ProtocolOIDC, EmailVerified: true, Issuer: retiredIssuer, Subject: "kc-1", Email: "account@corp.example"}
	linked := func(t *testing.T) (*externalFixture, model.User) {
		t.Helper()
		f := newExternalFixture(t)
		f.activate(t)
		person, _, err := f.prepare()
		if err != nil {
			t.Fatal(err)
		}
		return f, person
	}
	held := func(t *testing.T, f *externalFixture, person model.User, tenant model.TenantID) {
		t.Helper()
		var refusal *auth.SSORefusal
		if _, _, err := f.a.CompleteSSO(ctx, identity, "10.0.0.5", tenant, false); !errors.As(err, &refusal) {
			t.Fatalf("sign-in = %v, want refused", err)
		}
		if got := f.subjectOf(t, person.ID); got != person.SsoSubject {
			t.Fatalf("the refused sign-in changed the link to %q", got)
		}
	}
	t.Run("the directory is on", func(t *testing.T) {
		f, person := linked(t)
		held(t, f, person, "")
	})
	t.Run("the directory is off and still holds the domain", func(t *testing.T) {
		f, person := linked(t)
		f.retire(t)
		held(t, f, person, "")
	})
	t.Run("the directory is on for other domains", func(t *testing.T) {
		f, person := linked(t)
		in := externalInput(true)
		in.ClaimedDomains = []string{"plant.example"}
		if _, err := f.service.PutConfigIdP(ctx, f.super, f.tenant, "corp", in); err != nil {
			t.Fatal(err)
		}
		if _, err := f.service.PutConfigIdP(ctx, f.super, f.tenant, "keycloak", oidcDomains(retiredIssuer, true, "corp.example")); err != nil {
			t.Fatal(err)
		}
		held(t, f, person, f.tenant)
	})
	t.Run("another organization's directory", func(t *testing.T) {
		f, person := linked(t)
		in := externalInput(false)
		in.ClaimedDomains = []string{"plant.example"}
		if _, err := f.service.PutConfigIdP(ctx, f.super, f.tenant, "corp", in); err != nil {
			t.Fatal(err)
		}
		other := provisionTenant(t, f.st, "another-organization")
		if err := f.st.AuthMutate(ctx, func(as store.AuthScope) error {
			_, err := as.Memberships().Create(ctx, model.Membership{UserID: person.ID, TargetTenantID: other, Role: auth.RoleViewer})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.service.PutConfigIdP(ctx, f.super, other, "keycloak", oidcDomains(retiredIssuer, true, "corp.example")); err != nil {
			t.Fatal(err)
		}
		held(t, f, person, other)
	})
	t.Run("another identity provider", func(t *testing.T) {
		f := newExternalFixture(t)
		first := identity
		first.Issuer, first.Subject = "https://sso.corp.example", "sso-1"
		_, session, err := f.a.CompleteSSO(ctx, first, "10.0.0.5", "", false)
		if err != nil {
			t.Fatal(err)
		}
		held(t, f, model.User{BaseFields: model.BaseFields{ID: session.UserID}, SsoSubject: first.QualifiedSubject()}, "")
	})
	t.Run("a sign-in that provisions nothing", func(t *testing.T) {
		f, person := linked(t)
		f.retire(t)
		if _, err := f.service.PutConfigIdP(ctx, f.super, f.tenant, "keycloak", oidcDomains(retiredIssuer, true, "corp.example")); err != nil {
			t.Fatal(err)
		}
		if _, session, err := f.a.CompleteStoredSSO(ctx, identity, "10.0.0.5", f.tenant, false); err != nil || session.UserID != person.ID {
			t.Fatalf("stored sign-in = %s / %v, want the person's account", session.UserID, err)
		}
		if got := f.subjectOf(t, person.ID); got != person.SsoSubject {
			t.Fatalf("a stored sign-in changed the link to %q", got)
		}
	})
}
