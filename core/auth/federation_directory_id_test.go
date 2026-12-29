// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// An account made at a first sign-in keeps the provider's subject as its external id, and an external id
// that starts with "idpsync:" is the directory sync's to give. So a first sign-in with such a subject makes
// no account, whatever the provider. An account that is here already signs in as before, and keeps the
// external id it has.
func TestAFirstSignInTakesNoIDOfTheDirectorySync(t *testing.T) {
	ctx := context.Background()
	const reserved, alike = "idpsync:okta:carol", "IDPSYNC:okta:carol"
	for _, engine := range store.SupportedEngines() {
		t.Run(string(engine)+"/in the browser", func(t *testing.T) {
			st := openScopeStore(t, engine)
			f := &scopeFixture{st: st, a: auth.NewAuthenticator(st, nil)}
			f.super = mustSuperadmin(t, ctx, f.a)
			f.tA = provisionTenant(t, st, "tenant-a")
			seedConfig(t, st, f.tA, "default", "https://idp.a.test", "a.test")
			signIn := func(subject, email string, scope model.TenantID) error {
				_, _, err := f.a.CompleteSSO(ctx, auth.FederatedIdentity{
					Protocol: auth.ProtocolSAML, Issuer: "https://idp.a.test", Subject: subject, Email: email,
				}, scopeIP, scope, false)
				return err
			}

			for email, scope := range map[string]model.TenantID{"organization@a.test": f.tA, "server@a.test": auth.GlobalFederationScope} {
				head := auditHead(t, ctx, st)
				var refused *auth.SSORefusal
				if err := signIn(reserved+email, email, scope); !errors.As(err, &refused) || refused.Reason != auth.SSORefusedAccount || strings.Contains(refused.Why, "carol") {
					t.Errorf("a first sign-in as %s = %v, want it refused, with a cause that does not repeat the subject", email, err)
				}
				if u, made := f.account(t, email); made {
					t.Errorf("a first sign-in as %s made an account with the external id %q", email, u.ExternalID)
				}
				if auditHead(t, ctx, st) != head {
					t.Errorf("a refused first sign-in as %s left something in the audit", email)
				}
			}

			if err := signIn(alike, "alike@a.test", f.tA); err != nil {
				t.Errorf("a first sign-in with the ordinary subject %q = %v", alike, err)
			}
			if u, _ := f.account(t, "alike@a.test"); u.ExternalID != alike {
				t.Errorf("its account has the external id %q, want the subject as sent", u.ExternalID)
			}

			mustMember(t, ctx, f.a, f.super, f.tA, "member@a.test", auth.RoleViewer)
			for _, by := range []string{"the address", "the link its first sign-in left"} {
				if err := signIn(reserved, "member@a.test", f.tA); err != nil {
					t.Errorf("a member found by %s = %v, want them signed in", by, err)
				}
			}
			if u, _ := f.account(t, "member@a.test"); u.ExternalID != "" || u.SsoSubject != qualified("https://idp.a.test", reserved) {
				t.Errorf("the member has the external id %q and the link %q, want no external id and the link", u.ExternalID, u.SsoSubject)
			}
		})

		t.Run(string(engine)+"/through an installed verifier", func(t *testing.T) {
			f := newExternalFixtureOver(t, openScopeStore(t, engine))
			f.activate(t)
			head := auditHead(t, ctx, f.st)
			f.builder.identity.Subject = reserved
			if user, admission, err := f.prepare(); !errors.Is(err, auth.ErrUnauthenticated) || !user.ID.IsZero() || admission != nil {
				t.Errorf("a first sign-in = the account %q with the external id %q, %v; want it refused", user.ID, user.ExternalID, err)
			}
			if users, _, memberships := externalAccountCounts(t, f); users != 1 || memberships != 0 {
				t.Errorf("a refused first sign-in left %d accounts and %d memberships, want the superadmin alone", users, memberships)
			}
			if auditHead(t, ctx, f.st) != head {
				t.Error("a refused first sign-in left something in the audit")
			}
			f.builder.identity.Subject = alike
			if user, _, err := f.prepare(); err != nil || user.ExternalID != alike {
				t.Errorf("a first sign-in with the ordinary subject %q = the external id %q, %v", alike, user.ExternalID, err)
			}
		})
	}
}
