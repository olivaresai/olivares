// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/engine"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// memberLaunch is a server of several people where the organization prepared nothing: its own
// login of the tool is installed and not signed in, Providers is empty, and the assignment port
// is wired as a server with no assignment wires it. Avery and Blake are members; Avery made her
// own account of the tool and signed it in; Blake has nothing. Morgan is an administrator,
// Vera a viewer, and Cleo holds a custom role that reads profiles and nothing more: a member's
// with sessions:own-account:write and sessions:run:write withheld.
type memberLaunch struct {
	h                          *harness
	m                          *Module
	tenant                     model.TenantID
	hdr                        map[string]string
	root, avery, blake, morgan string
	vera, cleo                 string
	averyRef, averyID          string
	averySignedIn              *bool
	preview                    func(token string) resp
	resolve                    func(token string, body map[string]any) resp
	launch                     func(token, ref string) resp
	profiles                   func() int
}

// cleoEmail is the person of the custom role that reads profiles and nothing more.
const cleoEmail = "cleo@larch.test"

// withheldFrom withholds permissions from one person, as a custom role without them does.
type withheldFrom struct {
	email string
	perms []auth.Permission
}

func (w withheldFrom) Evaluate(_ context.Context, req auth.Request) (auth.Decision, error) {
	if req.Principal.Email == w.email && slices.Contains(w.perms, req.Permission) {
		return auth.Decision{Allow: false, Reason: "withheld by the custom role", Class: auth.ClassPolicy}, nil
	}
	return auth.Decision{Allow: true}, nil
}

func newMemberLaunch(t *testing.T) memberLaunch {
	t.Helper()
	return newMemberLaunchOf(t, true)
}

// newMemberLaunchOf is newMemberLaunch; without averyAccount, nobody made an account of their
// own and the server holds nothing at all.
func newMemberLaunchOf(t *testing.T, averyAccount bool) memberLaunch {
	t.Helper()
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()))
	m.UseExecutionEnvironmentRef(testEnvRef)
	cleo := withheldFrom{email: cleoEmail, perms: []auth.Permission{permAccountOwn, permRunWrite}}
	h := newHarnessWithPolicy(t, m, cleo, func(o *api.Options) { o.Authenticator.SetMemberRoleGate(func() error { return nil }) })
	acctHomeRoot(t, m)
	m.UseToolLoginsRoot(t.TempDir())
	m.UseProfileHomesRoot(t.TempDir())
	root := h.adminLogin()
	tenant := h.createOrg(root, "larch")
	f := memberLaunch{h: h, m: m, tenant: tenant, hdr: tenantHdr(tenant), root: root}
	f.avery = h.userToken(root, tenant, "avery@larch.test", auth.RoleMember)
	f.blake = h.userToken(root, tenant, "blake@larch.test", auth.RoleMember)
	f.morgan = h.userToken(root, tenant, "morgan@larch.test", auth.RoleAdmin)
	f.vera = h.viewerToken(root, tenant, "vera@larch.test")
	f.cleo = h.userToken(root, tenant, cleoEmail, auth.RoleMember)
	signedIn := true
	f.averySignedIn = &signedIn
	// The organization's own login of the tool is installed and nobody signed it in.
	m.ToolLogin = func(context.Context, model.TenantID, string) (bool, bool, error) { return true, false, nil }
	m.rt.ProfileAccess = fixtureToolAssignment{tenant: tenant}
	if averyAccount {
		made := h.doJSON("POST", accountsBase+"/mine", f.avery, map[string]any{"driver": acctHomeDriver}, f.hdr)
		if made.code != http.StatusCreated {
			t.Fatalf("Avery, a member, makes her own account = %d %s", made.code, made.raw)
		}
		f.averyRef, _ = made.body["account_ref"].(string)
		f.averyID, _ = made.body["owner_id"].(string)
	}
	// Avery's own account answers signed in while averySignedIn says so; any other is not.
	m.ProfileLogin = func(_ context.Context, _ model.TenantID, _ string, ref string) (bool, bool, error) {
		return true, ref == f.averyRef && *f.averySignedIn, nil
	}
	f.preview = func(token string) resp {
		return h.do("GET", "/v1/m/sessions/provider-profiles/resolve?driver="+acctHomeDriver, token, f.hdr)
	}
	f.resolve = func(token string, body map[string]any) resp {
		return h.doJSON("POST", "/v1/m/sessions/provider-profiles/resolve", token, body, f.hdr)
	}
	f.launch = func(token, ref string) resp {
		return h.doJSON("POST", "/v1/m/sessions/runs", token, map[string]any{"provider_profile_ref": ref, "transport": "stream-json", "permission_mode": "default", "isolation": "native"}, f.hdr)
	}
	f.profiles = func() int {
		t.Helper()
		n := 0
		if err := m.Data.View(context.Background(), tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(providerProfileKind)
			if err != nil {
				return err
			}
			rows, _, err := repo.List(context.Background(), model.Query{Limit: 500})
			n = len(rows)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	return f
}

// previewProfileRef is the profile a preview names ("" for none).
func previewProfileRef(r resp) string {
	prof, _ := r.body["profile"].(map[string]any)
	ref, _ := prof["profile_ref"].(string)
	return ref
}

// errMessageOf is the sentence of a module error answer.
func errMessageOf(r resp) string {
	e, _ := r.body["error"].(map[string]any)
	msg, _ := e["message"].(string)
	return msg
}

// A member who signed in her own account of a tool, and for whom the organization prepared
// nothing, is answered by the preview with that account, the profile the quick start launches,
// and the session starts on it. Before, the preview looked only at the organization's rule and
// at a key she added, found nothing, and the quick start showed the resolve's 403
// («needs sessions:profile:write»), which a member does not hold and is not asked to.
func TestAMemberStartsOnHerOwnSignedInAccount(t *testing.T) {
	f := newMemberLaunch(t)
	before := f.profiles()
	r := f.preview(f.avery)
	if r.code != http.StatusOK || previewProfileRef(r) != f.averyRef || r.body["reason"] != ResolveAccount {
		t.Fatalf("Avery's preview = %d %s, want 200 naming her own account %s (reason %q)", r.code, r.raw, f.averyRef, ResolveAccount)
	}
	if after := f.profiles(); after != before {
		t.Fatalf("the preview made %d profiles, want none", after-before)
	}
	// The resolve stays the administrators' and editors' (it may make a profile): she is not
	// given it, and nothing is made.
	if r := f.resolve(f.avery, map[string]any{"driver": acctHomeDriver}); r.code != http.StatusForbidden {
		t.Fatalf("Avery's resolve = %d %s, want 403", r.code, r.raw)
	}
	if launched := f.launch(f.avery, f.averyRef); launched.code != http.StatusCreated {
		t.Fatalf("Avery starts on the profile her preview named = %d %s, want 201", launched.code, launched.raw)
	}
	if after := f.profiles(); after != before {
		t.Fatalf("Avery's start made %d profiles, want none", after-before)
	}
}

// The refusal for «nothing to start on» is one sentence whatever anyone else holds: Blake, who
// has nothing, hears the same answer with Avery's signed-in account on the server as without
// it, with an organization account assigned to someone else as without it, and it names none
// of them. Avery, once she signs out, hears that same answer, and her account is not started.
// The viewer hears it too. A deactivated Avery reaches nothing at all.
func TestNothingToStartOnIsTheSameWhateverOthersHold(t *testing.T) {
	f := newMemberLaunch(t)
	want := f.preview(f.blake)
	if want.code != http.StatusConflict || errCodeOf(want) != resolveCodeSignInRequired ||
		!strings.Contains(errMessageOf(want), "Your accounts") || !strings.Contains(errMessageOf(want), "ask an administrator") {
		t.Fatalf("Blake's preview with nothing of his = %d %s, want 409 %s saying to sign in his own account or ask an administrator", want.code, want.raw, resolveCodeSignInRequired)
	}
	same := func(who string, r resp) {
		t.Helper()
		if r.code != want.code || r.raw != want.raw {
			t.Errorf("%s = %d %s, want exactly Blake's answer %d %s", who, r.code, r.raw, want.code, want.raw)
		}
		for _, secret := range []string{f.averyRef, f.averyID} {
			if secret != "" && strings.Contains(r.raw, secret) {
				t.Errorf("%s names %q: %s", who, secret, r.raw)
			}
		}
	}

	// An account the organization made and assigned to Morgan alone (another department's).
	org := f.h.doJSON("POST", accountsBase, f.morgan, map[string]any{"driver": acctHomeDriver, "name": "finance-claude", "idempotency_key": "finance-claude"}, f.hdr)
	if org.code != http.StatusCreated {
		t.Fatalf("the administrator makes an account = %d %s", org.code, org.raw)
	}
	orgRef, _ := org.body["account_ref"].(string)
	finance := toolForPeople(t, f.h, f.tenant, acctHomeDriver, f.morgan).withProfiles(orgRef)
	finance.drivers = nil // the tool stays everyone's; only the account is Morgan's
	f.m.rt.ProfileAccess = finance
	r := f.preview(f.blake)
	same("Blake's preview with another department's account on the server", r)
	if strings.Contains(r.raw, orgRef) {
		t.Errorf("Blake's preview names the other department's account %s: %s", orgRef, r.raw)
	}
	// Nor does that account start for him by its reference, nor Avery's: each is refused as a
	// profile he was not given, and nothing is made.
	before := f.profiles()
	for name, ref := range map[string]string{"the other department's account": orgRef, "Avery's own account": f.averyRef} {
		if launched := f.launch(f.blake, ref); launched.code == http.StatusCreated {
			t.Errorf("Blake starts on %s = %d %s, want a refusal", name, launched.code, launched.raw)
		}
	}
	if after := f.profiles(); after != before {
		t.Errorf("Blake's refused starts made %d profiles, want none", after-before)
	}

	// Avery signs out a moment ago: her preview is Blake's answer, and her account does not start.
	*f.averySignedIn = false
	same("Avery's preview after she signed out", f.preview(f.avery))
	*f.averySignedIn = true

	// A viewer, who may sign in no account of their own, is not told to: they hear the one
	// refusal a viewer always heard (TestACallerWhoCannotSignInHearsOneRefusal).
	if r := f.preview(f.vera); r.code != http.StatusForbidden || errMessageOf(r) != errProfileNotAssignedNoDepartments.Error() {
		t.Errorf("the viewer's preview = %d %s, want 403 %q", r.code, r.raw, errProfileNotAssignedNoDepartments.Error())
	}
	if r := f.resolve(f.vera, map[string]any{"driver": acctHomeDriver}); r.code != http.StatusForbidden {
		t.Errorf("the viewer's resolve = %d %s, want 403", r.code, r.raw)
	}

	// Deactivated, Avery reaches neither the preview nor a start.
	if err := f.h.st.AuthMutate(context.Background(), func(as store.AuthScope) error {
		user, err := as.Users().Get(context.Background(), model.ID(f.averyID))
		if err != nil {
			return err
		}
		user.Status = model.StatusInactive
		_, err = as.Users().Update(context.Background(), user)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if r := f.preview(f.avery); r.code != http.StatusUnauthorized && r.code != http.StatusForbidden {
		t.Errorf("deactivated Avery's preview = %d %s, want 401 or 403", r.code, r.raw)
	} else if strings.Contains(r.raw, f.averyRef) {
		t.Errorf("deactivated Avery's preview names her account: %s", r.raw)
	}
	if r := f.launch(f.avery, f.averyRef); r.code != http.StatusUnauthorized && r.code != http.StatusForbidden {
		t.Errorf("deactivated Avery starts on her account = %d %s, want 401 or 403", r.code, r.raw)
	}
}

// A caller who may sign in no account of their own (a viewer, or a custom role that reads
// profiles and may neither sign in an account nor start a session) is never told to sign in:
// whatever anyone else holds, the preview answers them the one 403 they were always given, and
// it names nothing of what others hold.
func TestACallerWhoCannotSignInHearsOneRefusal(t *testing.T) {
	situations := []struct {
		name         string
		averyAccount bool
		setUp        func(t *testing.T, f memberLaunch) (secrets []string)
	}{
		{"nothing set up", false, func(*testing.T, memberLaunch) []string { return nil }},
		{"another person's own signed-in account", true, func(_ *testing.T, f memberLaunch) []string {
			return []string{f.averyRef}
		}},
		{"a profile assigned to another person", false, func(t *testing.T, f memberLaunch) []string {
			org := f.h.doJSON("POST", accountsBase, f.morgan, map[string]any{"driver": acctHomeDriver, "name": "finance-claude", "idempotency_key": "finance-claude"}, f.hdr)
			if org.code != http.StatusCreated {
				t.Fatalf("the administrator makes an account = %d %s", org.code, org.raw)
			}
			ref, _ := org.body["account_ref"].(string)
			finance := toolForPeople(t, f.h, f.tenant, acctHomeDriver, f.morgan).withProfiles(ref)
			finance.drivers = nil // the tool stays everyone's; only the account is Morgan's
			f.m.rt.ProfileAccess = finance
			return []string{ref}
		}},
		{"an organization account", false, func(_ *testing.T, f memberLaunch) []string {
			f.m.ToolLogin = func(context.Context, model.TenantID, string) (bool, bool, error) { return true, true, nil }
			return nil
		}},
		{"a key of another person", false, func(t *testing.T, f memberLaunch) []string {
			f.m.rt.ProviderVault = newFakeVault()
			f.m.rt.ProviderProbe = &fakeProbe{}
			blake, err := auth.NewAuthenticator(f.h.st, nil).Authenticate(t.Context(), f.blake)
			if err != nil {
				t.Fatal(err)
			}
			rec := mustCreateRecord(t, f.m, f.tenant, CreateProviderRecordInput{
				Kind: ProviderKindAnthropic, DisplayName: "Blake's key", APIKey: testProviderKey, ownerPerson: blake.UserID.String(),
			})
			return []string{rec.Ref, "Blake's key"}
		}},
	}
	var first resp
	for _, sit := range situations {
		t.Run(sit.name, func(t *testing.T) {
			f := newMemberLaunchOf(t, sit.averyAccount)
			secrets := sit.setUp(t, f)
			for who, tok := range map[string]string{"the viewer": f.vera, "the custom role": f.cleo} {
				r := f.preview(tok)
				if r.code != http.StatusForbidden || errMessageOf(r) != errProfileNotAssignedNoDepartments.Error() {
					t.Errorf("%s's preview = %d %s, want 403 %q", who, r.code, r.raw, errProfileNotAssignedNoDepartments.Error())
				}
				if first.code == 0 {
					first = r
				} else if r.code != first.code || r.raw != first.raw {
					t.Errorf("%s's preview = %d %s, want exactly the first answer %d %s", who, r.code, r.raw, first.code, first.raw)
				}
				for _, secret := range secrets {
					if secret != "" && strings.Contains(r.raw, secret) {
						t.Errorf("%s's preview names %q: %s", who, secret, r.raw)
					}
				}
			}
			// Nor do they start anything: the start route refuses each by the permission it needs.
			for who, tok := range map[string]string{"the viewer": f.vera, "the custom role": f.cleo} {
				r := f.h.doJSON("POST", "/v1/m/sessions/runs", tok, map[string]any{"transport": "stream-json", "permission_mode": "default", "isolation": "native"}, f.hdr)
				if r.code != http.StatusForbidden || !strings.Contains(errMessageOf(r), string(permRunWrite)) {
					t.Errorf("%s starts a session = %d %s, want 403 naming %s", who, r.code, r.raw, permRunWrite)
				}
			}
		})
	}
}

// Avery names Blake's account: nothing she can read lists it or names it, and a start on it is
// refused, makes nothing and says nothing of Blake. (That a reference she already holds exists
// is said by 403 against 404 on every profile route, as for any profile not hers; the
// reference is random and never shown to her.)
func TestAMemberNamingAnotherPersonsAccountIsRefusedAndToldNothingOfIt(t *testing.T) {
	f := newMemberLaunch(t)
	made := f.h.doJSON("POST", accountsBase+"/mine", f.blake, map[string]any{"driver": acctHomeDriver}, f.hdr)
	if made.code != http.StatusCreated {
		t.Fatalf("Blake makes his own account = %d %s", made.code, made.raw)
	}
	blakeRef, _ := made.body["account_ref"].(string)
	blakeID, _ := made.body["owner_id"].(string)
	if blakeRef == "" || blakeID == "" {
		t.Fatalf("Blake's account = %s, want its reference and owner", made.raw)
	}
	before := f.profiles()
	named := f.launch(f.avery, blakeRef)
	if named.code != http.StatusForbidden && named.code != http.StatusNotFound {
		t.Fatalf("Avery starts on Blake's account = %d %s, want a refusal", named.code, named.raw)
	}
	for _, his := range []string{blakeID, "blake@larch.test"} {
		if strings.Contains(named.raw, his) {
			t.Errorf("the refusal of Avery's start on Blake's account names him (%s): %s", his, named.raw)
		}
	}
	if after := f.profiles(); after != before {
		t.Errorf("the refused start made %d profiles, want none", after-before)
	}
	// What she reads never lists or names his account: her accounts, the profiles she may
	// see, and the preview, which takes no account and names hers.
	for _, path := range []string{accountsBase + "/mine", "/v1/m/sessions/provider-profiles"} {
		if r := f.h.do("GET", path, f.avery, f.hdr); r.code == http.StatusOK && (strings.Contains(r.raw, blakeRef) || strings.Contains(r.raw, blakeID)) {
			t.Errorf("Avery's %s names Blake's account: %s", path, r.raw)
		}
	}
	if r := f.preview(f.avery); r.code != http.StatusOK || previewProfileRef(r) != f.averyRef || strings.Contains(r.raw, blakeRef) {
		t.Errorf("Avery's preview = %d %s, want her own account and nothing of Blake's", r.code, r.raw)
	}
}

// The administrator's answers are the resolve's, as before: on this server of several people
// the organization's login is nobody's, so with no account of her own Morgan is told to sign
// in first by the resolve and by the preview alike, and nothing is made; once she has her own
// account signed in, the preview and the resolve name it, the same profile.
func TestTheAdministratorsPreviewIsTheResolve(t *testing.T) {
	f := newMemberLaunch(t)
	before := f.profiles()
	pre, res := f.preview(f.morgan), f.resolve(f.morgan, map[string]any{"driver": acctHomeDriver})
	if res.code != http.StatusConflict || errCodeOf(res) != resolveCodeSignInRequired {
		t.Fatalf("Morgan's resolve with nothing of hers = %d %s, want 409 %s", res.code, res.raw, resolveCodeSignInRequired)
	}
	if pre.code != res.code || pre.raw != res.raw {
		t.Errorf("Morgan's preview = %d %s, want the resolve's answer %d %s", pre.code, pre.raw, res.code, res.raw)
	}
	if after := f.profiles(); after != before {
		t.Fatalf("Morgan's resolve and preview made %d profiles, want none", after-before)
	}
	made := f.h.doJSON("POST", accountsBase+"/mine", f.morgan, map[string]any{"driver": acctHomeDriver}, f.hdr)
	if made.code != http.StatusCreated {
		t.Fatalf("Morgan makes her own account = %d %s", made.code, made.raw)
	}
	morganRef, _ := made.body["account_ref"].(string)
	f.m.ProfileLogin = func(_ context.Context, _ model.TenantID, _ string, ref string) (bool, bool, error) {
		return true, ref == morganRef || ref == f.averyRef, nil
	}
	pre, res = f.preview(f.morgan), f.resolve(f.morgan, map[string]any{"driver": acctHomeDriver})
	resProf, _ := res.body["profile"].(map[string]any)
	if res.code != http.StatusOK || resProf["profile_ref"] != morganRef {
		t.Fatalf("Morgan's resolve with her own account = %d %s, want it", res.code, res.raw)
	}
	if pre.code != http.StatusOK || previewProfileRef(pre) != morganRef || pre.body["reason"] != res.body["reason"] {
		t.Errorf("Morgan's preview = %d %s, want the resolve's profile %s and reason %v", pre.code, pre.raw, morganRef, res.body["reason"])
	}
}

// The member tests on PostgreSQL, whenever the run has one (enginetest.EnvSuperuserDSN): each
// on a database of its own, through the same routes, where confinement is the database's.
func TestTheMemberLaunchHoldsOnPostgreSQL(t *testing.T) {
	if !enginetest.PostgresAvailable(t) {
		t.Skipf("%s unset: PostgreSQL not exercised", enginetest.EnvSuperuserDSN)
	}
	for _, c := range []struct {
		name string
		run  func(*testing.T)
	}{
		{"AMemberStartsOnHerOwnSignedInAccount", TestAMemberStartsOnHerOwnSignedInAccount},
		{"NothingToStartOnIsTheSameWhateverOthersHold", TestNothingToStartOnIsTheSameWhateverOthersHold},
		{"ACallerWhoCannotSignInHearsOneRefusal", TestACallerWhoCannotSignInHearsOneRefusal},
		{"AMemberNamingAnotherPersonsAccountIsRefusedAndToldNothingOfIt", TestAMemberNamingAnotherPersonsAccountIsRefusedAndToldNothingOfIt},
		{"TheAdministratorsPreviewIsTheResolve", TestTheAdministratorsPreviewIsTheResolve},
	} {
		t.Run(c.name, func(t *testing.T) {
			saved := harnessStore
			t.Cleanup(func() { harnessStore = saved })
			harnessStore = func(ctx context.Context, _ *testing.T, m *Module) (store.Store, error) {
				pg := enginetest.IsolatedPostgres(t)
				return engine.Open(ctx, store.Config{Engine: store.EnginePostgres, DSN: pg.App, AdminDSN: pg.Admin}, m.RegisterSchema)
			}
			c.run(t)
		})
	}
	t.Run("AConfinedPersonStartsOnTheirOwnKeyWithNoProfileYet", func(t *testing.T) {
		pg := enginetest.IsolatedPostgres(t)
		aConfinedPersonStartsOnTheirOwnKey(t, store.Config{Engine: store.EnginePostgres, DSN: pg.App, AdminDSN: pg.Admin})
	})
}
