// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	coreengine "github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
	complianceschema "github.com/olivaresai/olivares/modules/schema/compliance"
	"github.com/olivaresai/olivares/modules/schema/compliance/holdtest"
)

// The account eraser anonymizes an account no other organization holds, removes only this
// organization's part of one that another holds, refuses a superadmin, stops at a legal
// hold that names the account by any of its names, and resolves the "user:<id>" alias.
// What the auth partition keeps of an erased account is core/auth's
// account_erasure_test.go. The provider adapter is erasurewiring_enterprise_test.go.

// erasureSchema registers what the account eraser reads in an organization's own data: its
// legal holds, and the policies and agent identities that may name the person.
func erasureSchema(reg store.ExtensionRegistry) error {
	if err := complianceschema.Register(reg); err != nil {
		return err
	}
	return governance.New().RegisterSchema(reg)
}

func erasureTestStore(t *testing.T) store.Store {
	t.Helper()
	st, err := coreengine.Open(context.Background(), store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, erasureSchema)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.System(context.Background(), func(sys store.SystemScope) error {
		_, e := sys.EnsureSystemTenant(context.Background())
		return e
	}); err != nil {
		t.Fatal(err)
	}
	return st
}

func seedUser(t *testing.T, st store.Store, email string, super bool, tenants ...model.TenantID) model.User {
	t.Helper()
	var user model.User
	if err := st.AuthMutate(context.Background(), func(as store.AuthScope) error {
		var err error
		user, err = as.Users().Create(context.Background(), model.User{
			Email: email, DisplayName: "Maria", Status: model.StatusActive,
			PasswordHash: "argon2id$fake", IsSuperadmin: super, ExternalID: "scim-1",
		})
		if err != nil {
			return err
		}
		for _, tn := range tenants {
			if _, err := as.Memberships().Create(context.Background(), model.Membership{
				UserID: user.ID, TargetTenantID: tn, Role: "editor",
			}); err != nil {
				return err
			}
		}
		if _, err := as.Sessions().Create(context.Background(), model.AuthSession{
			UserID: user.ID, Selector: "sel-" + user.ID.String(), SecretHash: []byte{1},
			ExpiresAt: model.NewTimestamp(model.SystemClock{}.Now().Time()), CreatedIP: "203.0.113.7",
		}); err != nil {
			return err
		}
		_, err = as.Tokens().Create(context.Background(), model.APIToken{
			Name: "maria's laptop", UserID: user.ID, Selector: "tok-" + user.ID.String(),
			SecretHash: []byte{2}, BoundTenantID: tenants[0], Role: "editor",
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return user
}

func mkTenant(t *testing.T, st store.Store, slug string) model.TenantID {
	t.Helper()
	var tid model.TenantID
	if err := st.System(context.Background(), func(sys store.SystemScope) error {
		org, err := sys.CreateOrg(context.Background(), model.Org{Name: slug, Slug: slug, Status: model.StatusActive})
		if err != nil {
			return err
		}
		tid = org.TenantID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return tid
}

// erasureAdapter is the composition's account eraser over st.
func erasureAdapter(st store.Store) *accountEraserAdapter {
	a := &accountEraserAdapter{log: discardLogger()}
	a.use(st, auth.NewAuthenticator(st, nil))
	return a
}

// storedUser is the account id as the auth partition holds it.
func storedUser(t *testing.T, st store.Store, id model.ID) model.User {
	t.Helper()
	ctx := context.Background()
	var user model.User
	if err := st.AuthView(ctx, func(as store.AuthScope) error {
		var err error
		user, err = as.Users().Get(ctx, id)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return user
}

// organizationsOf is every organization the account is a member of.
func organizationsOf(t *testing.T, st store.Store, id model.ID) []model.TenantID {
	t.Helper()
	ctx := context.Background()
	var out []model.TenantID
	if err := st.AuthView(ctx, func(as store.AuthScope) error {
		ms, _, err := as.Memberships().List(ctx, model.Query{Filters: []model.Filter{eqFilter("user_id", id.String())}})
		for _, m := range ms {
			out = append(out, m.TargetTenantID)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// deploymentLedger is every event of action in the deployment's own ledger, as
// "<actor kind> <actor> <target> <meta>".
func deploymentLedger(t *testing.T, st store.Store, action string) []string {
	t.Helper()
	ctx := context.Background()
	var out []string
	if err := st.AuthView(ctx, func(as store.AuthScope) error {
		walker, ok := as.Audit().(store.CanonicalWalker)
		if !ok {
			return errors.New("the ledger cannot be walked")
		}
		return walker.WalkCanonical(ctx, 1, func(ev model.AuditEvent, meta string, _ []byte) error {
			if ev.Action == action {
				out = append(out, ev.ActorKind+" "+ev.Actor+" "+ev.TargetID.String()+" "+meta)
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAccountEraserAnonymizesAndRefuses(t *testing.T) {
	st := erasureTestStore(t)
	tenant := mkTenant(t, st, "acme")
	other := mkTenant(t, st, "globex")
	a := erasureAdapter(st)
	ctx := context.Background()
	erase := func(tenant model.TenantID, ref string) complianceschema.AccountEraseOutcome {
		t.Helper()
		out, err := a.EraseAccount(ctx, tenant, []string{ref}, "user:dpo", "user")
		if err != nil {
			t.Fatal(err)
		}
		if !out.Attempted {
			t.Fatalf("the outcome for %s says the account leg did not run: %+v", ref, out)
		}
		return out
	}

	// 1) An account only this organization holds, matched by EMAIL, is anonymized in
	// place: its id stays, and nothing in its row names the person or signs them in.
	user := seedUser(t, st, "maria@example.com", false, tenant)
	if out := erase(tenant, "Maria@Example.com "); out.Erased != 1 || !strings.Contains(out.Detail, accountAnonymizedNote) {
		t.Fatalf("outcome = %+v, want one account anonymized", out)
	}
	if u := storedUser(t, st, user.ID); !auth.AccountErased(u) || strings.Contains(strings.ToLower(u.DisplayName), "maria") ||
		u.PasswordHash != "" || u.ExternalID != "" || u.Status != model.StatusInactive {
		t.Fatalf("the erased account still holds the person: %+v", u)
	}
	if orgs := organizationsOf(t, st, user.ID); len(orgs) != 0 {
		t.Fatalf("the erased person is still a member of %v", orgs)
	}

	// 2) The "user:<id>" alias resolves to the SAME account, which has nothing left to erase.
	if out := erase(tenant, "user:"+user.ID.String()); out.Erased != 0 || !strings.Contains(out.Detail, "already anonymized") {
		t.Fatalf("alias resolution outcome = %+v", out)
	}

	// 3) A superadmin is REFUSED, and nothing of the account changes.
	root := seedUser(t, st, "root@example.com", true, tenant)
	if out := erase(tenant, "root@example.com"); out.Erased != 0 || !strings.Contains(out.Detail, "superadmin") {
		t.Fatalf("superadmin outcome = %+v", out)
	}
	if u := storedUser(t, st, root.ID); u.Email != "root@example.com" || u.Status != model.StatusActive || len(organizationsOf(t, st, root.ID)) != 1 {
		t.Fatalf("the refusal changed the superadmin's account: %+v", u)
	}

	// 4) An account ANOTHER organization holds loses this one's part only, and the
	// receipt says what stays; that organization's own erasure then anonymizes it.
	shared := seedUser(t, st, "shared@example.com", false, tenant, other)
	if out := erase(tenant, "shared@example.com"); out.Erased != 0 || !strings.Contains(out.Detail, accountContainmentNote) {
		t.Fatalf("shared account outcome = %+v", out)
	}
	if u := storedUser(t, st, shared.ID); u.Email != "shared@example.com" || u.DisplayName != "Maria" || u.PasswordHash == "" || u.Status != model.StatusActive {
		t.Fatalf("one organization's erasure changed the account another one holds: %+v", u)
	}
	if orgs := organizationsOf(t, st, shared.ID); !slices.Equal(orgs, []model.TenantID{other}) {
		t.Fatalf("the shared account's organizations after the erasure = %v, want only the other one", orgs)
	}
	if out := erase(other, "shared@example.com"); out.Erased != 1 || !strings.Contains(out.Detail, accountAnonymizedNote) {
		t.Fatalf("the last organization's erasure = %+v, want the account anonymized", out)
	}
	if u := storedUser(t, st, shared.ID); !auth.AccountErased(u) {
		t.Fatalf("the account no organization holds any more still names the person: %+v", u)
	}

	// 5) No match is an honest, non-fabricated outcome.
	if out := erase(tenant, "nobody@example.com"); out.Erased != 0 || !strings.Contains(out.Detail, "no matching engine account") {
		t.Fatalf("no-match outcome = %+v", out)
	}
}

// TestAccountEraserStopsAtAHoldOnAnotherNameOfTheAccount: the request names the person one way and
// the legal hold another. Once the account is anonymized nothing would find that hold again, so the
// eraser finds it first, by every name the account has.
func TestAccountEraserStopsAtAHoldOnAnotherNameOfTheAccount(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct{ name, held string }{
		{"its e-mail", "Maria@Example.com"},
		{"its directory id", "scim-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := erasureTestStore(t)
			tenant, other := mkTenant(t, st, "acme"), mkTenant(t, st, "globex")
			a := erasureAdapter(st)
			user := seedUser(t, st, "maria@example.com", false, tenant, other)
			refs := []string{user.ID.String()}
			if err := a.AccountHeld(ctx, tenant, refs); err != nil {
				t.Fatalf("no hold names the person yet: %v", err)
			}
			if err := holdtest.Place(ctx, st, tenant, holdtest.Subject("user", tc.held)); err != nil {
				t.Fatal(err)
			}
			if err := a.AccountHeld(ctx, tenant, refs); !errors.Is(err, complianceschema.ErrErasureHeld) {
				t.Fatalf("AccountHeld = %v, want the hold that names the account by %s", err, tc.name)
			}
			out, err := a.EraseAccount(ctx, tenant, refs, "user:dpo", "user")
			if !errors.Is(err, complianceschema.ErrErasureHeld) || out.Erased != 0 {
				t.Fatalf("EraseAccount under the hold = %+v, %v, want it refused", out, err)
			}
			if u := storedUser(t, st, user.ID); u.Email != "maria@example.com" || u.PasswordHash == "" || len(organizationsOf(t, st, user.ID)) != 2 {
				t.Fatalf("the held account was changed: %+v", u)
			}
			// A hold is its own organization's: it does not stop another one's erasure.
			if err := a.AccountHeld(ctx, other, refs); err != nil {
				t.Fatalf("another organization's hold stops this one: %v", err)
			}
		})
	}
}

// TestAccountErasureRecordsWhoAskedAndWhatIsLeft: each erasure of an account is one event on the
// deployment's ledger, by the person who asked for it, which counts what went and names no address;
// and the receipt says what an administrator still has to do.
func TestAccountErasureRecordsWhoAskedAndWhatIsLeft(t *testing.T) {
	ctx := context.Background()
	st := erasureTestStore(t)
	tenant, other := mkTenant(t, st, "acme"), mkTenant(t, st, "globex")
	a := erasureAdapter(st)
	alone := seedUser(t, st, "maria@example.com", false, tenant)
	shared := seedUser(t, st, "shared@example.com", false, tenant, other)
	if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
		_, err := as.Tokens().Create(ctx, model.APIToken{
			Name: "deployment backup", UserID: alone.ID, Selector: "tok-system", SecretHash: []byte{3}, IsSuperadmin: true,
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	out, err := a.EraseAccount(ctx, tenant, []string{"maria@example.com", "user:" + alone.ID.String(), "shared@example.com"}, "user:dpo", "")
	if err != nil {
		t.Fatal(err)
	}
	if out.Erased != 1 {
		t.Errorf("accounts erased = %d, want the one only this organization holds", out.Erased)
	}
	for _, want := range []string{accountAnonymizedNote, "still lists this person", "1 live token(s) with the system role", accountContainmentNote} {
		if !strings.Contains(out.Detail, want) {
			t.Errorf("the receipt does not say %q:\n%s", want, out.Detail)
		}
	}
	if strings.Contains(out.Detail, "already anonymized") {
		t.Errorf("the account's two names are counted as two accounts:\n%s", out.Detail)
	}

	// The requester's kind is unknown here, and an unknown requester is never recorded as a person.
	erased := deploymentLedger(t, st, "auth.user.erase")
	if len(erased) != 1 || !strings.HasPrefix(erased[0], "system user:dpo "+alone.ID.String()+" ") ||
		!strings.Contains(erased[0], tenant.String()) || !strings.Contains(erased[0], `"retired_password":true`) {
		t.Errorf("auth.user.erase events = %q, want one, by the requester, with what was retired", erased)
	}
	held := deploymentLedger(t, st, "auth.user.erase.tenant_hold")
	if len(held) != 1 || !strings.HasPrefix(held[0], "system user:dpo "+shared.ID.String()+" ") {
		t.Errorf("auth.user.erase.tenant_hold events = %q, want one for the account another organization holds", held)
	}
	for _, line := range append(erased, held...) {
		if strings.Contains(line, "@") {
			t.Errorf("the ledger names an address: %s", line)
		}
	}
}

// TestAccountEraserRemovesTheInvitationsOfAPersonAlreadyErased: another organization's erasure
// anonymized the account, so no account has the address any more, and this organization still holds
// the invitation it once sent there, redeemed or not.
func TestAccountEraserRemovesTheInvitationsOfAPersonAlreadyErased(t *testing.T) {
	ctx := context.Background()
	st := erasureTestStore(t)
	tenant, other := mkTenant(t, st, "acme"), mkTenant(t, st, "globex")
	now := model.SystemClock{}.Now()
	invite := func(selector string, tenant model.TenantID, accepted *model.Timestamp) {
		t.Helper()
		if err := st.AuthMutate(ctx, func(as store.AuthScope) error {
			_, err := as.Invites().Create(ctx, model.UserInvite{
				Email: "maria@example.com", TargetTenantID: tenant, Role: auth.RoleViewer, Selector: selector,
				SecretHash: []byte{4}, ExpiresAt: now, AcceptedAt: accepted, CreatedBy: "user:root",
			})
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	invite("redeemed", tenant, &now)
	invite("pending", tenant, nil)
	invite("elsewhere", other, &now)

	out, err := erasureAdapter(st).EraseAccount(ctx, tenant, []string{"maria@example.com"}, "user:dpo", "user")
	if err != nil || !strings.Contains(out.Detail, "no matching engine account") {
		t.Fatalf("outcome = %+v, %v, want no matching account", out, err)
	}
	var left []string
	if err := st.AuthView(ctx, func(as store.AuthScope) error {
		invites, _, err := as.Invites().List(ctx, model.Query{})
		for _, inv := range invites {
			left = append(left, inv.Selector)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(left, []string{"elsewhere"}) {
		t.Errorf("invitations left = %v, want only the other organization's", left)
	}
}
