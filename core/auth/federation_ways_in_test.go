// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/internal/store/dialect"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The first password of a person is somebody else's: the one who added them typed it, or could open the
// invitation. That is held to the role the person has then. The groups that the identity provider names at a
// sign-in can give them a role above an administrator's later, so what opened the account before that
// sign-in ends with it.

const (
	waysInIssuer  = "https://idp.acme.test"
	givenPassword = "given-by-the-administrator-1"
	nextPassword  = "chosen-at-that-first-sign-in-1"
	waysInEnded   = "user.local_sign_in_ended"
	// everything is what open lists of a person added with used.
	everything = "password session passkey app code"
)

// waysInFixture is an organization with an identity provider of its own, an administrator, and a group for
// each role, which the provider names by that role.
type waysInFixture struct {
	*scopeFixture
	tenant model.TenantID
	admin  auth.Principal
	groups map[string]model.ID
	people int
}

func newWaysInFixture(t *testing.T, st store.Store) *waysInFixture {
	t.Helper()
	ctx := context.Background()
	a := auth.NewAuthenticator(st, nil).WithGroupMapper(fakeGroupMapper{})
	f := &waysInFixture{scopeFixture: &scopeFixture{st: st, a: a, super: mustSuperadmin(t, ctx, a)}, groups: map[string]model.ID{}}
	f.tenant = provisionTenant(t, st, "acme")
	seedConfig(t, st, f.tenant, "default", waysInIssuer, "acme.com")
	_, f.admin = mustMember(t, ctx, a, f.super, f.tenant, "admin@acme.com", auth.RoleAdmin)
	for _, role := range []string{auth.RoleOwner, auth.RoleAdmin} {
		g := authtest.Group(t, st, f.tenant, role, role)
		// The mapping writer is Business (scim_groups.go); the store fixture stands in for it.
		authtest.Edit(t, st, g.Group.ID, func(g *model.UserGroup) { g.MappedRole = role })
		f.groups[role] = g.Group.ID
	}
	return f
}

// waysIn is what may open a person's account before they come through the provider.
type waysIn struct {
	id       model.ID
	email    string
	ip       string // one for each person, because the throttle counts by address
	password string
	session  string
}

func (f *waysInFixture) person(email, password string) waysIn {
	f.people++
	return waysIn{email: email, ip: fmt.Sprintf("10.2.0.%d", f.people), password: password}
}

// added is a person whom actor added with a password actor chose. With used, somebody has signed in with it
// since: the password is the next one, a passkey and an authenticator app are registered, and the session is open.
func (f *waysInFixture) added(t *testing.T, actor auth.Principal, email, role string, used bool) waysIn {
	t.Helper()
	p := f.person(email, givenPassword)
	res, err := f.a.OnboardMember(context.Background(), actor, f.tenant, auth.OnboardInput{Email: p.email, Role: role, Password: p.password})
	if err != nil {
		t.Fatalf("add %s: %v", p.email, err)
	}
	p.id = res.User.ID
	if used {
		f.use(t, &p)
	}
	return p
}

// use signs in with p's password, replaces it, registers what a session can, and leaves the session open.
func (f *waysInFixture) use(t *testing.T, p *waysIn) {
	t.Helper()
	f.replaces(t, p)
	f.registers(t, p.id, "first")
}

// replaces signs in with p's password, replaces it, and leaves the session open.
func (f *waysInFixture) replaces(t *testing.T, p *waysIn) {
	t.Helper()
	ctx := context.Background()
	tok, _, err := f.a.Login(ctx, p.email, p.password, p.ip)
	if err != nil {
		t.Fatalf("sign in as %s: %v", p.email, err)
	}
	me, err := f.a.Authenticate(ctx, tok)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.a.ChangeOwnPassword(ctx, me, p.password, nextPassword, p.ip, nil); err != nil {
		t.Fatalf("replace the password of %s: %v", p.email, err)
	}
	p.password, p.session = nextPassword, tok
}

// registering begins to register a passkey in p's open session, and returns the call that finishes it.
func (f *waysInFixture) registering(t *testing.T, p waysIn) func() error {
	t.Helper()
	ctx, me := context.Background(), f.is(t, p.session)
	if err := f.a.ConfirmPassword(ctx, me, p.password, p.ip, nil); err != nil {
		t.Fatalf("confirm the password of %s: %v", p.email, err)
	}
	options, err := f.a.BeginWebAuthnRegistration(ctx, me, signInRP)
	if err != nil {
		t.Fatalf("begin to register a passkey for %s: %v", p.email, err)
	}
	_, answer := newSignInKey(t, "in-flight", options)
	return func() error { return f.a.FinishWebAuthnRegistration(ctx, me, signInRP, answer, "in flight") }
}

// registers stores a passkey and an authenticator app with a recovery code for the account.
func (f *waysInFixture) registers(t *testing.T, user model.ID, passkey string) {
	t.Helper()
	ctx, now := context.Background(), model.NewTimestamp(time.Now())
	if err := f.st.AuthMutate(ctx, func(as store.AuthScope) error {
		if _, err := as.WebAuthnCredentials().Create(ctx, model.WebAuthnCredential{UserID: user, CredentialID: passkey + "-" + user.String(), Credential: []byte(`{}`)}); err != nil {
			return err
		}
		if _, err := as.TOTPCredentials().Create(ctx, model.TOTPCredential{AccountID: user, SeedSealed: "sealed", Algorithm: "SHA1", Digits: 6, Period: 30, ConfirmedAt: &now}); err != nil {
			return err
		}
		_, err := as.TOTPRecoveryCodes().Create(ctx, model.TOTPRecoveryCode{AccountID: user, CodeHash: []byte("code")})
		return err
	}); err != nil {
		t.Fatalf("register a passkey and an authenticator app: %v", err)
	}
}

// open lists what there still is of p's ways in.
func (f *waysInFixture) open(t *testing.T, p waysIn) string {
	t.Helper()
	ctx := context.Background()
	var open []string
	if _, err := f.a.LoginFrom(ctx, p.email, p.password, p.ip, nil); err == nil {
		open = append(open, "password")
	} else if !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("sign in as %s: %v", p.email, err)
	}
	if p.session != "" {
		if _, err := f.a.Authenticate(ctx, p.session); err == nil {
			open = append(open, "session")
		} else if !errors.Is(err, auth.ErrUnauthenticated) {
			t.Fatalf("the open session of %s: %v", p.email, err)
		}
	}
	if err := f.st.AuthView(ctx, func(as store.AuthScope) error {
		keys, err := rowsWhere(ctx, as.WebAuthnCredentials().List, "user_id", p.id.String())
		if err != nil {
			return err
		}
		apps, err := rowsWhere(ctx, as.TOTPCredentials().List, "account_id", p.id.String())
		if err != nil {
			return err
		}
		codes, err := rowsWhere(ctx, as.TOTPRecoveryCodes().List, "account_id", p.id.String())
		for range keys {
			open = append(open, "passkey")
		}
		for range apps {
			open = append(open, "app")
		}
		for range codes {
			open = append(open, "code")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return strings.Join(open, " ")
}

func (f *waysInFixture) account(t *testing.T, id model.ID) model.User {
	t.Helper()
	ctx := context.Background()
	var u model.User
	if err := f.st.AuthView(ctx, func(as store.AuthScope) (err error) {
		u, err = as.Users().Get(ctx, id)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return u
}

func (f *waysInFixture) identity(p waysIn, groups ...string) auth.FederatedIdentity {
	return auth.FederatedIdentity{
		Protocol: auth.ProtocolOIDC, Issuer: waysInIssuer, Subject: "subject-of-" + p.email, Email: p.email, EmailVerified: true,
		Groups: groups, GroupsRead: true,
	}
}

// signsIn takes p through the organization's provider, which names groups, and returns the session's token
// and who it speaks for.
func (f *waysInFixture) signsIn(t *testing.T, p waysIn, groups ...string) (string, auth.Principal) {
	t.Helper()
	ctx := context.Background()
	tok, _, err := f.a.CompleteSSO(ctx, f.identity(p, groups...), scopeIP, f.tenant, false)
	if err != nil {
		t.Fatalf("%s signs in through the provider: %v", p.email, err)
	}
	return tok, f.is(t, tok)
}

func (f *waysInFixture) is(t *testing.T, token string) auth.Principal {
	t.Helper()
	p, err := f.a.Authenticate(context.Background(), token)
	if err != nil {
		t.Fatalf("an open session: %v", err)
	}
	return p
}

// ends lists the metadata of the audit events that say p's ways in ended.
func (f *waysInFixture) ends(t *testing.T, p waysIn) []map[string]any {
	t.Helper()
	return f.told(t, waysInEnded, p)
}

// told lists the metadata of p's audit events of action.
func (f *waysInFixture) told(t *testing.T, action string, p waysIn) []map[string]any {
	t.Helper()
	ctx := context.Background()
	var out []map[string]any
	if err := f.st.AuthView(ctx, func(as store.AuthScope) error {
		walker, ok := as.Audit().(store.CanonicalWalker)
		if !ok {
			return errors.New("audit lacks canonical metadata")
		}
		return walker.WalkCanonical(ctx, 1, func(e model.AuditEvent, meta string, _ []byte) error {
			if e.Action != action || e.TargetID != p.id {
				return nil
			}
			var m map[string]any
			if err := json.Unmarshal([]byte(meta), &m); err != nil {
				return err
			}
			out = append(out, m)
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestARoleAboveAnAdministratorsEndsWhatOpenedTheAccountBefore(t *testing.T) {
	ctx := context.Background()
	for _, engine := range store.SupportedEngines() {
		t.Run(string(engine), func(t *testing.T) {
			f := newWaysInFixture(t, openScopeStore(t, engine))
			for name, c := range map[string]struct {
				used  bool
				since func(t *testing.T, p *waysIn)
			}{
				"never-used": {},
				"used":       {used: true},
				// The first sign-in raised nobody, so it left everything.
				"signed-in-before": {used: true, since: func(t *testing.T, p *waysIn) {
					f.signsIn(t, *p)
					if got := f.open(t, *p); got != everything {
						t.Errorf("after a sign-in that raises nobody, there is %q of their own, want %q", got, everything)
					}
				}},
				// A password given again is the administrator's again, and ended with the first sign-in.
				"given-again": {used: true, since: func(t *testing.T, p *waysIn) {
					if err := f.a.ResetMemberPassword(ctx, f.admin, f.tenant, p.id, givenPassword); err != nil {
						t.Fatal(err)
					}
					p.password = givenPassword
					f.signsIn(t, *p)
					if got := f.open(t, *p); got != "" {
						t.Errorf("after a sign-in with a password that was given again, there is %q left, want nothing", got)
					}
				}},
			} {
				p := f.added(t, f.admin, name+"@acme.com", auth.RoleViewer, c.used)
				if c.since != nil {
					c.since(t, &p)
				}
				tok, me := f.signsIn(t, p, auth.RoleOwner)
				if role, _ := me.RoleIn(f.tenant); role != auth.RoleOwner || me.PasswordChangeRequired {
					t.Errorf("%s: the person signs in as %q, asked for a password of their own = %v; want an owner, not asked", name, role, me.PasswordChangeRequired)
				}
				if got := f.open(t, p); got != "" {
					t.Errorf("%s: the owner's account still opens with %q from before the sign-in", name, got)
				}
				if got := f.ends(t, p); len(got) != 1 || got[0]["retired_password"] != true || got[0]["tenant"] != f.tenant.String() {
					t.Errorf("%s: the ledger says %v, want one event with the password and the organization", name, got)
				}

				// What the person registers from now on is theirs, and so are the provider's sessions.
				f.registers(t, p.id, "second")
				later, _ := f.signsIn(t, p, auth.RoleOwner)
				if got := f.open(t, p); got != "passkey app code" {
					t.Errorf("%s: after the next sign-in there is %q, want the passkey and the app the person registered", name, got)
				}
				f.is(t, tok)
				f.is(t, later)
				if got := f.ends(t, p); len(got) != 1 {
					t.Errorf("%s: with the next sign-in the ledger says %v, want the one event", name, got)
				}

				// A password that they get again is somebody else's again.
				if err := f.a.SetPassword(ctx, f.super, p.id, givenPassword); err != nil {
					t.Fatal(err)
				}
				p.password = givenPassword
				f.signsIn(t, p, auth.RoleOwner)
				if got := f.open(t, p); got != "" {
					t.Errorf("%s: the owner's account still opens with %q after a password that was given again", name, got)
				}
			}
		})
	}
}

// A connector can raise a person with no sign-in. Their next one through the provider ends what was there,
// also where the provider's groups are not used because SCIM keeps them.
func TestASignInAfterAConnectorRaisedThePersonEndsWhatWasThere(t *testing.T) {
	for _, engine := range store.SupportedEngines() {
		t.Run(string(engine), func(t *testing.T) {
			f := newWaysInFixture(t, openScopeStore(t, engine))
			p := f.added(t, f.admin, "ana@acme.com", auth.RoleViewer, true)
			authtest.SetMembers(t, f.st, f.groups[auth.RoleOwner], p.id)
			tok, _, err := f.a.CompleteSSO(context.Background(), f.identity(p), scopeIP, f.tenant, true)
			if err != nil {
				t.Fatal(err)
			}
			if role, _ := f.is(t, tok).RoleIn(f.tenant); role != auth.RoleOwner {
				t.Fatalf("the connector's group gives the role %q, want owner", role)
			}
			if got := f.open(t, p); got != "" {
				t.Errorf("the owner's account still opens with %q from before the sign-in", got)
			}
		})
	}
}

// A sign-in through the provider ends nothing of an account where nobody below an owner gave the way in, or
// where it opens no more than they could give.
func TestASignInThroughTheProviderLeavesAPersonTheirOwnWaysIn(t *testing.T) {
	ctx := context.Background()
	for _, engine := range store.SupportedEngines() {
		t.Run(string(engine), func(t *testing.T) {
			f := newWaysInFixture(t, openScopeStore(t, engine))
			for name, c := range map[string]struct {
				person func(t *testing.T) waysIn
				groups []string
				role   string
			}{
				"member": {role: auth.RoleViewer},
				"raised-to-administrator": {
					groups: []string{auth.RoleAdmin}, role: auth.RoleAdmin,
				},
				"owner-by-an-owner": {
					person: func(t *testing.T) waysIn { return f.added(t, f.super, "owner@acme.com", auth.RoleOwner, true) },
					groups: []string{auth.RoleOwner}, role: auth.RoleOwner,
				},
				"account-of-the-server": {
					person: func(t *testing.T) waysIn {
						p := f.person("server@acme.com", "password-123")
						p.id, _ = mustMember(t, ctx, f.a, f.super, f.tenant, p.email, auth.RoleViewer)
						f.use(t, &p)
						return p
					},
					groups: []string{auth.RoleOwner}, role: auth.RoleOwner,
				},
				// Its password opens the organization that holds it, and no other.
				"account-of-another-organization": {
					person: func(t *testing.T) waysIn {
						theirs := &waysInFixture{scopeFixture: f.scopeFixture, tenant: provisionTenant(t, f.st, "partner"), people: 200}
						p := theirs.added(t, f.super, "theirs@partner.com", auth.RoleViewer, true)
						joinThroughStore(t, f.st, p.id, f.tenant)
						seedConfig(t, f.st, f.tenant, "partner", waysInIssuer, "partner.com")
						return p
					},
					groups: []string{auth.RoleOwner}, role: auth.RoleOwner,
				},
			} {
				if c.person == nil {
					c.person = func(t *testing.T) waysIn { return f.added(t, f.admin, name+"@acme.com", auth.RoleViewer, true) }
				}
				p := c.person(t)
				for range 2 { // the first sign-in links the account, the second finds it linked
					_, me := f.signsIn(t, p, c.groups...)
					if role, _ := me.RoleIn(f.tenant); role != c.role {
						t.Errorf("%s: signs in as %q, want %q", name, role, c.role)
					}
				}
				if got := f.open(t, p); got != everything {
					t.Errorf("%s: there is %q left, want %q", name, got, everything)
				}
				if got := f.ends(t, p); len(got) != 0 {
					t.Errorf("%s: the ledger says %v, want nothing", name, got)
				}
			}
		})
	}
}

// A password that was given to a person and never replaced ends at their first sign-in through the provider,
// whatever their role: until now that session asked them to replace it before anything else.
func TestAGivenPasswordEndsAtASignInThroughTheProvider(t *testing.T) {
	ctx := context.Background()
	for _, engine := range store.SupportedEngines() {
		t.Run(string(engine), func(t *testing.T) {
			f := newWaysInFixture(t, openScopeStore(t, engine))
			p := f.added(t, f.admin, "ana@acme.com", auth.RoleViewer, false)
			var err error
			if p.session, _, err = f.a.Login(ctx, p.email, p.password, p.ip); err != nil {
				t.Fatal(err)
			}
			_, me := f.signsIn(t, p)
			if role, _ := me.RoleIn(f.tenant); role != auth.RoleViewer || auth.RequireOwnPassword(me) != nil {
				t.Errorf("the person signs in as %q and %v, want a viewer who is not asked for a password", role, auth.RequireOwnPassword(me))
			}
			// The session begun with the given password was held to choosing another one, which ended with it.
			if got := f.open(t, p); got != "" {
				t.Errorf("the account still opens with %q", got)
			}
		})
	}
}

// brokenPasskeysStore fails to read passkeys in every write from the SSO session's commit on, so an end that
// begins there fails half way.
type brokenPasskeysStore struct {
	store.Store
	broken bool
}

func (s *brokenPasskeysStore) AuthMutate(ctx context.Context, fn func(store.AuthScope) error) error {
	return s.Store.AuthMutate(ctx, func(as store.AuthScope) error {
		if !s.broken {
			return fn(as)
		}
		return fn(brokenPasskeysScope{as, as.(store.TransactionLocker), as.(store.AuthUserAuthorityWriter)})
	})
}

type brokenPasskeysScope struct {
	store.AuthScope
	store.TransactionLocker
	store.AuthUserAuthorityWriter
}

func (brokenPasskeysScope) WebAuthnCredentials() store.Repository[model.WebAuthnCredential] {
	return brokenPasskeys{}
}

type brokenPasskeys struct {
	store.Repository[model.WebAuthnCredential]
}

func (brokenPasskeys) List(context.Context, model.Query) ([]model.WebAuthnCredential, model.Page, error) {
	return nil, model.Page{}, errReconcileOutage
}

// The role and the end are one write, and a sign-in that is refused ends nothing.
func TestARefusedSignInEndsNoWayIn(t *testing.T) {
	ctx := context.Background()
	for _, engine := range store.SupportedEngines() {
		t.Run(string(engine), func(t *testing.T) {
			f := newWaysInFixture(t, openScopeStore(t, engine))
			for name, failing := range map[string]func(minted func(func() error) store.Store) store.Store{
				"the-group-is-not-stored": func(minted func(func() error) store.Store) store.Store {
					s := &reconcileOutageStore{}
					s.Store = minted(func() error { s.left.Store(1); return nil })
					return s
				},
				"the-end-is-not-stored": func(minted func(func() error) store.Store) store.Store {
					s := &brokenPasskeysStore{}
					s.Store = minted(func() error { s.broken = true; return nil })
					return s
				},
			} {
				p := f.added(t, f.admin, name+"@acme.com", auth.RoleViewer, true)
				a := auth.NewAuthenticator(failing(func(then func() error) store.Store {
					return &offboardAfterSSOMintStore{Store: f.st, user: p.id, afterMint: then}
				}), nil).WithGroupMapper(fakeGroupMapper{})
				// Without an issuer nothing else is written between the session and the groups.
				id := f.identity(p, auth.RoleOwner)
				id.Issuer = ""
				if tok, _, err := a.CompleteSSO(ctx, id, scopeIP, f.tenant, false); !errors.Is(err, auth.ErrSSOGroupReconcile) || tok != "" {
					t.Errorf("%s: the sign-in answers %v (token = %v), want ErrSSOGroupReconcile", name, err, tok != "")
				}
				if role, _ := f.is(t, p.session).RoleIn(f.tenant); role != auth.RoleViewer {
					t.Errorf("%s: the person is %q now, want the viewer they were", name, role)
				}
				if got := f.open(t, p); got != everything {
					t.Errorf("%s: there is %q left, want %q", name, got, everything)
				}
			}

			p := f.added(t, f.admin, "suspended@acme.com", auth.RoleViewer, false)
			if err := f.st.AuthMutate(ctx, func(as store.AuthScope) error {
				_, err := as.TenantExclusions().Create(ctx, model.TenantExclusion{UserID: p.id, TargetTenantID: f.tenant, Kind: model.ExclusionSuspend, CreatedBy: "test"})
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if tok, _, err := f.a.CompleteSSO(ctx, f.identity(p, auth.RoleOwner), scopeIP, f.tenant, false); !errors.Is(err, auth.ErrUnauthenticated) || tok != "" {
				t.Errorf("a suspended person signs in: %v (token = %v), want them refused", err, tok != "")
			}
			if u := f.account(t, p.id); u.PasswordHash == "" || !u.PasswordChangeRequired {
				t.Error("the refused sign-in of a suspended person ended the password they were given")
			}
		})
	}
}

// Where the license no longer carries single sign-on, a sign-in links no account, and an invitation opens one
// that is not linked. The invitation ends with the rest once a group raises the person.
func TestAnInvitationEndsWhenASignInWithoutALinkRaisesThePerson(t *testing.T) {
	ctx := context.Background()
	for _, engine := range store.SupportedEngines() {
		t.Run(string(engine), func(t *testing.T) {
			f := newWaysInFixture(t, openScopeStore(t, engine))
			for role, opens := range map[string]bool{auth.RoleOwner: false, auth.RoleAdmin: true} {
				p := f.person("to-"+role+"@acme.com", "")
				res, err := f.a.OnboardMember(ctx, f.admin, f.tenant, auth.OnboardInput{Email: p.email, Role: auth.RoleViewer, Invite: true})
				if err != nil {
					t.Fatal(err)
				}
				for range 2 { // the second one finds nothing left to end
					tok, sess, err := f.a.CompleteStoredSSO(ctx, f.identity(p, role), scopeIP, f.tenant, false)
					if err != nil {
						t.Fatal(err)
					}
					if err := f.a.RevokeSession(ctx, f.is(t, tok), sess.ID); err != nil {
						t.Fatalf("the person signs out: %v", err)
					}
				}
				if u := f.account(t, res.User.ID); u.SsoSubject != "" {
					t.Fatalf("the sign-in linked the account: %q", u.SsoSubject)
				}
				_, _, err = f.a.AcceptInvite(ctx, res.InviteToken, nextPassword, p.ip)
				if opened := err == nil; opened != opens || !opened && !errors.Is(err, auth.ErrInviteInvalid) {
					t.Errorf("the invitation of a person who is %s by now opens the account = %v (%v), want %v", role, opened, err, opens)
				}
			}
		})
	}
}

// heldCommitStore calls hold once, when a write has written everything and has not committed.
type heldCommitStore struct {
	store.Store
	hold func()
}

func (s *heldCommitStore) AuthMutate(ctx context.Context, fn func(store.AuthScope) error) error {
	return s.Store.AuthMutate(ctx, func(as store.AuthScope) error {
		err := fn(as)
		if hold := s.hold; hold != nil && err == nil {
			s.hold = nil
			hold()
		}
		return err
	})
}

// raisesDuringARegistration runs raise, which is to call its argument before it commits, and finishes the
// registration of a passkey while the raise waits there. The registration waits too, and then finds its
// session ended: one that read the session first would write its passkey after the raise.
func (f *waysInFixture) raisesDuringARegistration(t *testing.T, observer *sql.DB, p waysIn, raise func(written func()) error) {
	t.Helper()
	finish := f.registering(t, p)
	written, proceed := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(proceed) })
	defer release()
	raised, registered := make(chan error, 1), make(chan error, 1)
	go func() { raised <- raise(func() { close(written); <-proceed }) }()
	select {
	case <-written:
	case err := <-raised:
		t.Fatalf("the person was raised, or not (%v), before the registration began", err)
	}
	go func() { registered <- finish() }()
	waitAdvisoryWaiter(t, observer, dialect.DirectoryWriterControlKey, registered, "the registration")
	release()
	if err := <-raised; err != nil {
		t.Fatalf("raise the person: %v", err)
	}
	if err := <-registered; !errors.Is(err, auth.ErrUnauthenticated) {
		t.Errorf("the registration answers %v, want ErrUnauthenticated", err)
	}
	if got := f.open(t, p); got != "" {
		t.Errorf("the owner's account still opens with %q", got)
	}
}

func TestAPasskeyIsNotRegisteredDuringTheRaiseOnPostgres(t *testing.T) {
	st, observer := openLoginCapabilityPostgres(t)
	f := newWaysInFixture(t, st)
	p := f.added(t, f.admin, "ana@acme.com", auth.RoleViewer, false)
	f.replaces(t, &p)
	f.raisesDuringARegistration(t, observer, p, func(written func()) error {
		held := &heldCommitStore{Store: st}
		a := auth.NewAuthenticator(&offboardAfterSSOMintStore{Store: held, user: p.id, afterMint: func() error {
			held.hold = written
			return nil
		}}, nil).WithGroupMapper(fakeGroupMapper{})
		// Without an issuer nothing else is written between the session and the groups.
		id := f.identity(p, auth.RoleOwner)
		id.Issuer = ""
		_, _, err := a.CompleteSSO(context.Background(), id, scopeIP, f.tenant, false)
		return err
	})
}
