// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// In every edition, a member connects their OWN provider
// account and nothing else. Avery, a member, makes her own account of a tool and reads her own
// accounts, each whole; she lists no other account (not Logan's own, not a shared provider,
// P5), reads none by its reference, claims no shared one and signs in none that is not hers.
// Making it is audited with Avery as the actor.
func TestAMemberConnectsOnlyTheirOwnAccount(t *testing.T) {
	ctx := context.Background()
	m := New()
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m, func(o *api.Options) { o.Authenticator.SetMemberRoleGate(func() error { return nil }) })
	acctHomeRoot(t, m)
	root := h.adminLogin()
	tenant := h.createOrg(root, "ashwood")
	avery := h.userToken(root, tenant, "avery@ashwood.test", auth.RoleMember)
	logan := h.userToken(root, tenant, "logan@ashwood.test", auth.RoleMember)
	morgan := h.userToken(root, tenant, "morgan@ashwood.test", auth.RoleAdmin)
	hdr := tenantHdr(tenant)
	base := "/v1/m/sessions/provider-accounts"

	// Avery makes her own account of the tool.
	made := h.doJSON("POST", base+"/mine", avery, map[string]any{"driver": acctHomeDriver}, hdr)
	if made.code != http.StatusCreated {
		t.Fatalf("Avery, a member, makes her own account = %d %s, want 201", made.code, made.raw)
	}
	ref, _ := made.body["account_ref"].(string)
	averyID, _ := made.body["owner_id"].(string)
	loganMade := h.doJSON("POST", base+"/mine", logan, map[string]any{"driver": acctHomeDriver}, hdr)
	if loganMade.code != http.StatusCreated {
		t.Fatalf("Logan, a member, makes his own account = %d %s, want 201", loganMade.code, loganMade.raw)
	}
	loganRef, _ := loganMade.body["account_ref"].(string)

	// A shared provider (P5): an account nobody owns, marked shared by its administrator.
	shared := h.doJSON("POST", base, morgan, map[string]any{"driver": acctHomeDriver, "name": "team-claude", "idempotency_key": "shared-team-claude"}, hdr)
	if shared.code != http.StatusCreated {
		t.Fatalf("the administrator makes an account = %d %s", shared.code, shared.raw)
	}
	sharedRef, _ := shared.body["account_ref"].(string)
	if err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		rec, err := findProfileRec(ctx, sc, sharedRef)
		if err != nil {
			return err
		}
		repo, err := sc.Ext(providerProfileKind)
		if err != nil {
			return err
		}
		rec[colPPSharedProvider] = true
		_, err = repo.Update(ctx, rec)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// Her own accounts: hers, whole, and no other.
	mine := h.do("GET", base+"/mine", avery, hdr)
	if mine.code != http.StatusOK || !listed(mine, ref) || listed(mine, loganRef) || listed(mine, sharedRef) {
		t.Fatalf("Avery's own accounts = %d %s, want hers only", mine.code, mine.raw)
	}
	items, _ := mine.body["items"].([]any)
	if row, _ := items[0].(map[string]any); len(items) != 1 || row["home_relative"] == "" || row["owner_id"] != averyID {
		t.Fatalf("Avery reads her own account as %v, want it whole and hers", items)
	}
	if r := h.do("GET", base+"/mine", logan, hdr); r.code != http.StatusOK || listed(r, ref) || !listed(r, loganRef) {
		t.Fatalf("Logan's own accounts = %d %s, want his only", r.code, r.raw)
	}

	// Nothing else: not the organization's list, not another account by its reference.
	if r := h.do("GET", base, avery, hdr); r.code != http.StatusForbidden {
		t.Fatalf("Avery lists the organization's accounts = %d %s, want 403", r.code, r.raw)
	}
	// Each refusal is pinned to its status. Reading an account by its reference takes the
	// organization's account read, which a member does not hold (403). Another person's own
	// account does not exist for her sign-in (404, as an unknown reference), and neither does
	// an account home marked shared: a vendor's sign-in is never shared between people, so
	// the mark gives her nothing to sign in or claim (404).
	for _, other := range []struct {
		ref           string
		signIn, claim int
	}{{loganRef, http.StatusNotFound, http.StatusNotFound}, {sharedRef, http.StatusNotFound, http.StatusNotFound}} {
		if r := h.do("GET", base+"/"+other.ref, avery, hdr); r.code != http.StatusForbidden {
			t.Fatalf("Avery reads the account %s = %d %s, want 403", other.ref, r.code, r.raw)
		}
		if r := h.do("GET", base+"/"+other.ref+"/sign-in", avery, hdr); r.code != other.signIn {
			t.Fatalf("Avery reads the sign-in of the account %s = %d %s, want %d", other.ref, r.code, r.raw, other.signIn)
		}
		if r := h.doJSON("POST", base+"/"+other.ref+"/sign-in", avery, map[string]any{}, hdr); r.code != other.signIn {
			t.Fatalf("Avery signs in the account %s = %d %s, want %d", other.ref, r.code, r.raw, other.signIn)
		}
		if r := h.doJSON("POST", base+"/"+other.ref+"/claim", avery, map[string]any{}, hdr); r.code != other.claim {
			t.Fatalf("Avery claims the account %s = %d %s, want %d", other.ref, r.code, r.raw, other.claim)
		}
		if r := h.doJSON("PATCH", base+"/"+other.ref, avery, map[string]any{"display_name": "mine now"}, hdr); r.code != http.StatusForbidden {
			t.Fatalf("Avery edits the account %s = %d %s, want 403", other.ref, r.code, r.raw)
		}
	}

	// Another organization reaches none of it. Parker, a member of Oakridge, is refused
	// Ashwood's own-account list (he is not a member there), lists nothing of Avery's in his
	// own, and her account does not exist for his sign-in. Avery is refused Oakridge's list.
	oakridge := h.createOrg(root, "oakridge")
	parker := h.userToken(root, oakridge, "parker@oakridge.test", auth.RoleMember)
	if r := h.do("GET", base+"/mine", parker, hdr); r.code != http.StatusForbidden {
		t.Fatalf("Parker of Oakridge lists Ashwood's own accounts = %d %s, want 403", r.code, r.raw)
	}
	if r := h.do("GET", base+"/mine", parker, tenantHdr(oakridge)); r.code != http.StatusOK || listed(r, ref) || listed(r, loganRef) {
		t.Fatalf("Parker's own accounts in Oakridge = %d %s, want none of Ashwood's", r.code, r.raw)
	}
	if r := h.doJSON("POST", base+"/"+ref+"/sign-in", parker, map[string]any{}, tenantHdr(oakridge)); r.code != http.StatusNotFound {
		t.Fatalf("Parker signs in Avery's account from Oakridge = %d %s, want 404", r.code, r.raw)
	}
	if r := h.do("GET", base+"/mine", avery, tenantHdr(oakridge)); r.code != http.StatusForbidden {
		t.Fatalf("Avery lists Oakridge's own accounts = %d %s, want 403", r.code, r.raw)
	}

	// Making it is audited, with Avery as the actor.
	audited := false
	if err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		return sc.Audit().Walk(ctx, 0, func(ev model.AuditEvent) error {
			if ev.Action == "sessions.provider_account.create" && strings.Contains(ev.Actor, averyID) {
				audited = true
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if !audited {
		t.Fatalf("Avery's own account was made with no audit event naming her")
	}
}

// Both ownerless accounts are assigned to Avery's group and have no stored shared flag.
// Logan used one account in a session that has ended. Nobody has used the other.
// The group assignment prevents Avery from claiming either account as her own.
func TestAMemberCannotClaimAnOrganizationLogin(t *testing.T) {
	ctx := context.Background()
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()))
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m, func(o *api.Options) { o.Authenticator.SetMemberRoleGate(func() error { return nil }) })
	acctHomeRoot(t, m)
	root := h.adminLogin()
	tenant := h.createOrg(root, "legacy-team")
	hdr := tenantHdr(tenant)
	avery := h.userToken(root, tenant, "avery@legacy-team.test", auth.RoleMember)
	h.userToken(root, tenant, "logan@legacy-team.test", auth.RoleMember)
	var loganID model.ID
	if err := h.st.AuthView(ctx, func(as store.AuthScope) error {
		users, _, err := as.Users().List(ctx, model.Query{Limit: 10})
		for _, u := range users {
			if u.Email == "logan@legacy-team.test" {
				loganID = u.ID
			}
		}
		return err
	}); err != nil || loganID.IsZero() {
		t.Fatalf("Logan identity: %v", err)
	}

	// Store both accounts with a NULL shared flag so the claim must honor their assignment.
	legacy := func(name string) ProviderAccount {
		t.Helper()
		a, err := m.CreateProviderAccount(ctx, auth.Principal{}, tenant, CreateProviderAccountInput{Driver: acctHomeDriver, Name: name})
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
			rec, err := findProfileRec(ctx, sc, a.Ref)
			if err != nil {
				return err
			}
			repo, err := sc.Ext(providerProfileKind)
			if err != nil {
				return err
			}
			rec[colPPSharedProvider] = nil
			_, err = repo.Update(ctx, rec)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return a
	}
	used, unused := legacy("team-used"), legacy("team-unused")
	// Profiles are default-deny: the group assignment that shares both logins reaches Avery.
	access := &fakeProfileAccess{}
	access.limit(used.Ref, unused.Ref)
	access.grantBearer(t, h, tenant, avery, used.Ref, unused.Ref)
	m.rt.ProfileAccess = access
	if err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		_, err = repo.Create(ctx, model.Record{colRunRef: "run_" + model.NewID().String(), colTransport: string(TransportStreamJSON), colPermissionMode: "default", colIsolation: string(IsolationNative), colState: stateStopped, colLastEventSeq: int64(0), colRunProfileID: used.Ref, colRunLauncherUserID: loganID.String()})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	for _, a := range []ProviderAccount{used, unused} {
		r := h.doJSON("POST", "/v1/m/sessions/provider-accounts/"+a.Ref+"/claim", avery, map[string]any{}, hdr)
		if r.code != http.StatusConflict {
			t.Errorf("Avery, a member, claims the organization login %s = %d %s, want 409", a.Name, r.code, r.raw)
		}
		after, err := m.GetProfile(ctx, tenant, a.Ref)
		if err != nil || after.OwnerRef != "" {
			t.Errorf("after Avery's claim the login %s is owned by %q (%v), want nobody's", a.Name, after.OwnerRef, err)
		}
	}
}

// A member confined to a department cannot request
// confinement. A member whose membership is confined to one department is refused both doors of
// their own account, making it and listing it, with 403 «workspace confined», and an
// administrator provides their provider account. whoami names that department and leaves the
// own account out of the grant, so the console shows no My accounts and asks neither door.
func TestAConfinedMemberIsRefusedBothOwnAccountDoors(t *testing.T) {
	ctx := context.Background()
	m := New()
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m, func(o *api.Options) { o.Authenticator.SetMemberRoleGate(func() error { return nil }) })
	acctHomeRoot(t, m)
	root := h.adminLogin()
	tenant := h.createOrg(root, "confined-accounts")
	hdr := tenantHdr(tenant)
	var department model.Workspace
	if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		var err error
		department, err = sc.Workspaces().Create(ctx, model.Workspace{Name: "Accounting", Slug: "accounting", Status: model.StatusActive})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if r := h.doJSON("POST", "/v1/users", root, map[string]any{
		"email": "riley@confined.test", "password": "userpass12", "tenant": tenant.String(), "role": auth.RoleMember, "workspace_id": department.ID.String(),
	}, nil); r.code != http.StatusCreated {
		t.Fatalf("a member confined to Accounting = %d %s", r.code, r.raw)
	}
	login := h.doJSON("POST", "/v1/auth/login", "", map[string]any{"email": "riley@confined.test", "password": "userpass12"}, nil)
	riley, _ := login.body["token"].(string)
	if login.code != http.StatusOK || riley == "" {
		// The login answer carries a session token: only its status is printed.
		t.Fatalf("Riley signs in = %d, token present %v", login.code, riley != "")
	}

	base := "/v1/m/sessions/provider-accounts/mine"
	if r := h.doJSON("POST", base, riley, map[string]any{"driver": acctHomeDriver}, hdr); r.code != http.StatusForbidden || !strings.Contains(r.raw, "workspace confined") {
		t.Fatalf("Riley makes her own account = %d %s, want 403 workspace confined", r.code, r.raw)
	}
	if r := h.do("GET", base, riley, hdr); r.code != http.StatusForbidden || !strings.Contains(r.raw, "workspace confined") {
		t.Fatalf("Riley lists her own accounts = %d %s, want 403 workspace confined", r.code, r.raw)
	}

	// whoami names her department, her own and no other.
	who := h.do("GET", "/v1/auth/whoami", riley, hdr)
	grants, _ := who.body["grants"].([]any)
	if who.code != http.StatusOK || len(grants) != 1 {
		t.Fatalf("Riley's whoami = %d %s", who.code, who.raw)
	}
	grant, _ := grants[0].(map[string]any)
	if grant["confined_workspace"] != department.ID.String() || grant["confined_workspace_name"] != "Accounting" {
		t.Fatalf("Riley's grant = %v, want it confined to Accounting, by id and by name", grant)
	}
	// ...and holds no account of her own, the door both answers above refuse: the console reads
	// the set and asks neither.
	perms, _ := grant["permissions"].([]any)
	if slices.Contains(perms, any(string(permAccountOwn))) || !slices.Contains(perms, any(string(permRunWrite))) {
		t.Fatalf("Riley's permissions = %v, want %s out and %s in", perms, permAccountOwn, permRunWrite)
	}
}

// With one active person, an unassigned ownerless login reaches the session history check.
// Logan used one login before leaving the organization. Avery cannot claim it, even as the
// only active person. She can claim the login that only her own sessions used.
func TestAMemberCannotClaimALoginSomeoneElseUsed(t *testing.T) {
	ctx := context.Background()
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()))
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m, func(o *api.Options) { o.Authenticator.SetMemberRoleGate(func() error { return nil }) })
	acctHomeRoot(t, m)
	root := h.adminLogin()
	tenant := h.createOrg(root, "one-person")
	hdr := tenantHdr(tenant)
	avery := h.userToken(root, tenant, "avery@one-person.test", auth.RoleMember)
	idOf := func(email string) model.ID {
		t.Helper()
		var id model.ID
		if err := h.st.AuthView(ctx, func(as store.AuthScope) error {
			users, _, err := as.Users().List(ctx, model.Query{Limit: 10})
			for _, u := range users {
				if u.Email == email {
					id = u.ID
				}
			}
			return err
		}); err != nil || id.IsZero() {
			t.Fatalf("%s identity: %v", email, err)
		}
		return id
	}
	averyID := idOf("avery@one-person.test")
	h.userToken(root, tenant, "logan@one-person.test", auth.RoleMember)
	loganID := idOf("logan@one-person.test")
	// One active person: Logan has left. No assignment is wired, so none shares a login.
	m.ActiveUserCount = func(context.Context, int) (int, bool, error) { return 1, false, nil }
	m.rt.ProfileAccess = nil

	legacy := func(name string, launcher model.ID) ProviderAccount {
		t.Helper()
		a, err := m.CreateProviderAccount(ctx, auth.Principal{}, tenant, CreateProviderAccountInput{Driver: acctHomeDriver, Name: name})
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
			rec, err := findProfileRec(ctx, sc, a.Ref)
			if err != nil {
				return err
			}
			profiles, err := sc.Ext(providerProfileKind)
			if err != nil {
				return err
			}
			rec[colPPSharedProvider] = nil
			if _, err := profiles.Update(ctx, rec); err != nil {
				return err
			}
			runs, err := sc.Ext(runKind)
			if err != nil {
				return err
			}
			_, err = runs.Create(ctx, model.Record{colRunRef: "run_" + model.NewID().String(), colTransport: string(TransportStreamJSON), colPermissionMode: "default", colIsolation: string(IsolationNative), colState: stateStopped, colLastEventSeq: int64(0), colRunProfileID: a.Ref, colRunLauncherUserID: launcher.String()})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return a
	}
	theirs, hers := legacy("used-by-logan", loganID), legacy("used-by-avery", averyID)
	claim := func(a ProviderAccount) resp {
		return h.doJSON("POST", "/v1/m/sessions/provider-accounts/"+a.Ref+"/claim", avery, map[string]any{}, hdr)
	}

	if r := claim(theirs); r.code != http.StatusConflict || !strings.Contains(r.raw, "another person has used") {
		t.Fatalf("Avery claims the login Logan used = %d %s, want 409 another person has used", r.code, r.raw)
	}
	if after, err := m.GetProfile(ctx, tenant, theirs.Ref); err != nil || after.OwnerRef != "" {
		t.Fatalf("after Avery's refused claim the login is owned by %q (%v), want nobody's", after.OwnerRef, err)
	}
	if r := claim(hers); r.code != http.StatusOK || r.body["owner_id"] != averyID.String() {
		t.Fatalf("Avery claims the login only she used = %d %s, want 200 with her as owner", r.code, r.raw)
	}
}
