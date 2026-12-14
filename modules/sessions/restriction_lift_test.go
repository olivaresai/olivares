// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
)

// auditedBy lists the actors of a tenant's audit events of one action.
func auditedBy(t *testing.T, st store.Store, tenant model.TenantID, action string) []string {
	t.Helper()
	var actors []string
	ctx := context.Background()
	if err := st.View(ctx, tenant, func(sc store.Scope) error {
		return sc.Audit().Walk(ctx, 0, func(ev model.AuditEvent) error {
			if ev.Action == action {
				actors = append(actors, ev.Actor)
			}
			return nil
		})
	}); err != nil {
		t.Fatalf("walk audit: %v", err)
	}
	return actors
}

// openedTo returns, for each item a restriction view opens, the people and their access.
func openedTo(body map[string]any) map[string]map[string]string {
	out := map[string]map[string]string{}
	items, _ := body["opens"].([]any)
	for _, item := range items {
		row, _ := item.(map[string]any)
		ref, _ := row["ref"].(string)
		people := map[string]string{}
		list, _ := row["people"].([]any)
		for _, p := range list {
			person, _ := p.(map[string]any)
			email, _ := person["email"].(string)
			access, _ := person["access"].(string)
			people[email] = access
		}
		out[ref] = people
	}
	return out
}

// Below the edition a stored folder restriction keeps holding (FolderGuarded), and only an
// administrator of the organization lifts it, by an explicit act that says before it runs
// exactly what opens and to whom, and that the audit log records under that administrator.
// The store is written by a server that authors grants (Elena works in «accounting», Victor
// reads it; Nora, an editor added afterwards, has no grant) and served by one that does not.
// After the lift every folder is reached by role, as on a server that never restricted
// folders. Under the edition the lift is refused, and the edition adopts the tenant again:
// «accounting» goes back to its grants.
func TestAnAdministratorLiftsAStoredFolderRestrictionBelowTheEdition(t *testing.T) {
	liftsAStoredFolderRestriction(t, store.Config{Engine: store.EngineSQLite, DSN: filepath.Join(t.TempDir(), "olivares.db"), Debug: true})
}

func liftsAStoredFolderRestriction(t *testing.T, cfg store.Config) {
	t.Helper()
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	engineer := []governance.Option{governance.WithGrantEdition(func() string { return license.EditionEngineer })}

	s := &upgradedServer{edition: license.EditionEngineer}
	adopt := func(f *streamConfinementFixture) (int, bool, error) {
		ctx := context.Background()
		since, err := f.gov.FolderAccessSince(ctx)
		if err != nil {
			t.Fatal(err)
		}
		people := func(ctx context.Context) ([]auth.Principal, error) {
			return f.authr.TenantPrincipals(ctx, s.tenant, auth.AAL3)
		}
		authorize := func(q auth.Request) auth.Decision { return f.authz.Authorize(ctx, q) }
		return f.m.AdoptFolderAccess(ctx, s.tenant, f.gov, since, people, authorize)
	}
	{
		paid := newStreamConfinementFixtureWith(t, cfg, engineer)
		WithRunner(&fakeRunner{})(paid.m)
		paid.gov.UseStanding(paid.authr)
		s.f = paid
		s.admin = paid.adminLogin()
		s.tenant = paid.createOrg(s.admin, "conservas-lift")
		s.hdr = tenantHdr(s.tenant)
		_ = paid.userToken(s.admin, s.tenant, "elena@conservas.test", auth.RoleEditor)
		_ = paid.userToken(s.admin, s.tenant, "victor@conservas.test", auth.RoleViewer)
		s.accounting, s.root = s.folder(t, "accounting")
		if n, adopted, err := adopt(paid); err != nil || n != 2 || !adopted {
			t.Fatalf("adoption = (%d, %v, %v); want Elena's and Victor's grants", n, adopted, err)
		}
		_ = paid.userToken(s.admin, s.tenant, "marta@conservas.test", auth.RoleAdmin)
		_ = paid.userToken(s.admin, s.tenant, "nora@conservas.test", auth.RoleEditor)
		_ = paid.st.Close()
	}

	serve := func(opts []governance.Option) (*streamConfinementFixture, func(string) string) {
		f := newStreamConfinementFixtureWith(t, cfg, opts)
		WithRunner(&fakeRunner{})(f.m)
		f.gov.UseStanding(f.authr)
		f.m.rt.TenantPeople = func(ctx context.Context, tenant model.TenantID) ([]auth.Person, error) {
			return f.authr.TenantPeople(ctx, tenant, auth.AAL3)
		}
		if err := f.gov.ReloadActivePDP(context.Background(), s.tenant); err != nil {
			t.Fatalf("activate the stored grants: %v", err)
		}
		login := func(email string) string {
			t.Helper()
			password := "userpass12"
			if email == "root@x.io" {
				password = "supersecret1"
			}
			r := f.doJSON("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": password}, nil)
			token, _ := r.body["token"].(string)
			if r.code != http.StatusOK || token == "" {
				t.Fatalf("login %s = %d %s", email, r.code, r.raw)
			}
			return token
		}
		return f, login
	}

	// Below the edition: the server authors no grant.
	f, login := serve(nil)
	s.f = f
	nora, marta, elena := login("nora@conservas.test"), login("marta@conservas.test"), login("elena@conservas.test")
	reads := func(token string) int {
		return f.do("GET", "/v1/m/sessions/workspaces/"+s.accounting.WorkspaceRef+"/files/raw?path=hello.txt", token, s.hdr).code
	}
	writes := func(token string) int {
		hdr := tenantHdr(s.tenant)
		hdr["If-None-Match"] = "*"
		return f.do("PUT", "/v1/m/sessions/workspaces/"+s.accounting.WorkspaceRef+"/files/raw?path=n-"+model.NewID().String()+".txt", token, hdr).code
	}
	if code := reads(nora); code != http.StatusNotFound {
		t.Fatalf("before the lift Nora reads accounting = %d; want 404 (the stored restriction holds)", code)
	}
	for _, who := range []struct{ name, token string }{{"Nora (editor)", nora}, {"Elena (editor with a grant)", elena}} {
		if r := f.do("GET", "/v1/m/sessions/restrictions/folders", who.token, s.hdr); r.code != http.StatusForbidden {
			t.Errorf("%s reads the folder restriction = %d %s; want 403", who.name, r.code, r.raw)
		}
		if r := f.doJSON("POST", "/v1/m/sessions/restrictions/folders/lift", who.token, map[string]any{"confirm": true}, s.hdr); r.code != http.StatusForbidden {
			t.Errorf("%s lifts the folder restriction = %d %s; want 403", who.name, r.code, r.raw)
		}
	}
	preview := f.do("GET", "/v1/m/sessions/restrictions/folders", marta, s.hdr)
	if preview.code != http.StatusOK {
		t.Fatalf("Marta reads the folder restriction = %d %s", preview.code, preview.raw)
	}
	if preview.body["in_force"] != true || preview.body["edition_in_force"] != false || preview.body["edition"] != license.EditionEngineer || preview.body["lifted"] != false {
		t.Fatalf("the folder restriction below the edition = %s; want in force, below Engineer, not lifted", preview.raw)
	}
	opens := openedTo(preview.body)
	if got := opens[s.accounting.WorkspaceRef]; got["nora@conservas.test"] != "work" || len(got) != 1 {
		t.Errorf("the lift opens accounting to %v; want Nora only, to work (Elena works and Victor reads already): %s", got, preview.raw)
	}
	if r := f.doJSON("POST", "/v1/m/sessions/restrictions/folders/lift", marta, map[string]any{}, s.hdr); r.code != http.StatusBadRequest || r.body["error"] == nil {
		t.Errorf("a lift without its confirmation = %d %s; want 400 confirmation_required", r.code, r.raw)
	} else if code, _ := r.body["error"].(map[string]any)["code"].(string); code != codeConfirmationRequired {
		t.Errorf("a lift without its confirmation answers code %q; want %q", code, codeConfirmationRequired)
	}
	if code := reads(nora); code != http.StatusNotFound {
		t.Fatalf("an unconfirmed lift opened accounting to Nora: %d", code)
	}
	lifted := f.doJSON("POST", "/v1/m/sessions/restrictions/folders/lift", marta, map[string]any{"confirm": true}, s.hdr)
	if lifted.code != http.StatusOK || lifted.body["lifted"] != true || lifted.body["in_force"] != false {
		t.Fatalf("Marta lifts the folder restriction = %d %s; want 200, lifted", lifted.code, lifted.raw)
	}
	if got := openedTo(lifted.body)[s.accounting.WorkspaceRef]; got["nora@conservas.test"] != "work" {
		t.Errorf("the lift says it opened accounting to %v; want Nora, to work", got)
	}
	if code := reads(nora); code != http.StatusOK {
		t.Errorf("after the lift Nora reads accounting = %d; want 200, by her role", code)
	}
	if code := writes(nora); code/100 != 2 {
		t.Errorf("after the lift Nora writes accounting = %d; want 2xx, by her role", code)
	}
	if again := f.doJSON("POST", "/v1/m/sessions/restrictions/folders/lift", marta, map[string]any{"confirm": true}, s.hdr); again.code != http.StatusConflict {
		t.Errorf("a second lift = %d %s; want 409 nothing_to_lift", again.code, again.raw)
	}
	if after := f.do("GET", "/v1/m/sessions/restrictions/folders", marta, s.hdr); after.body["lifted"] != true || after.body["in_force"] != false {
		t.Errorf("the folder restriction after the lift = %s; want lifted, not in force", after.raw)
	}
	martaActor := ""
	if people, err := f.authr.TenantPeople(context.Background(), s.tenant, auth.AAL3); err == nil {
		for _, p := range people {
			if strings.EqualFold(p.Email, "marta@conservas.test") {
				martaActor = p.Principal.Actor()
			}
		}
	}
	if actors := auditedBy(t, f.st, s.tenant, "governance.access.lifted"); len(actors) != 1 || martaActor == "" || actors[0] != martaActor {
		t.Errorf("the audit log records the lift under %v; want one record under Marta (%s), the administrator who lifted it", actors, martaActor)
	}
	if roles, _ := s.grants(t); len(roles) != 2 {
		t.Errorf("after the lift the administrator lists %d stored grants; want Elena's and Victor's, kept", len(roles))
	}
	_ = f.st.Close()

	// The edition again: the lift is refused, and the adoption restores the restriction.
	f, login = serve(engineer)
	s.f = f
	nora, marta = login("nora@conservas.test"), login("marta@conservas.test")
	if r := f.do("GET", "/v1/m/sessions/restrictions/folders", marta, s.hdr); r.code != http.StatusOK || r.body["edition_in_force"] != true {
		t.Errorf("under Engineer the folder restriction reads %d %s; want the edition in force", r.code, r.raw)
	}
	if r := f.doJSON("POST", "/v1/m/sessions/restrictions/folders/lift", marta, map[string]any{"confirm": true}, s.hdr); r.code != http.StatusConflict {
		t.Errorf("under Engineer a lift = %d %s; want 409 edition_in_force", r.code, r.raw)
	} else if code, _ := r.body["error"].(map[string]any)["code"].(string); code != codeEditionInForce {
		t.Errorf("under Engineer a lift answers code %q; want %q", code, codeEditionInForce)
	}
	if _, adopted, err := adopt(f); err != nil || !adopted {
		t.Fatalf("the edition adopts the lifted tenant again = (%v, %v)", adopted, err)
	}
	if code := f.do("GET", "/v1/m/sessions/workspaces/"+s.accounting.WorkspaceRef+"/files/raw?path=hello.txt", nora, s.hdr).code; code != http.StatusNotFound {
		t.Errorf("once the edition restored it, Nora reads accounting = %d; want 404 (it goes back to its grants)", code)
	}
}
