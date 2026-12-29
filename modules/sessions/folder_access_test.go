// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// folderAccessFixture is an organization of several people, each with their own «My
// files», and the folders an administrator registered for them: the server an
// administrator's New session, Files and Settings › Folders read.
type folderAccessFixture struct {
	*streamConfinementFixture
	tenant model.TenantID
	// tokens and homes by person: emma (owner), noah and olivia (editors), ava (viewer),
	// liam (editor with no name of his own).
	tokens, homes map[string]string
	ids           map[string]model.ID
	shared, ro    string
}

func newFolderAccessFixture(t *testing.T) *folderAccessFixture {
	t.Helper()
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	if err := f.m.UsePersonalFilesRoot(filepath.Join(t.TempDir(), "files")); err != nil {
		t.Fatal(err)
	}
	f.m.UseOwnerNames(storeOwnerNames(f.st))
	f.m.UsePeopleWhoLeft(f.authr.PeopleWhoLeft)
	f.m.UseActorRoles(storeActorRoles(f.st))
	WithRunner(&fakeRunner{initSID: "folder-access"})(f.m)
	WithCredentialSource(staticCred())(f.m)
	root := f.adminLogin()
	fx := &folderAccessFixture{
		streamConfinementFixture: f, tenant: f.createOrg(root, "larkspur-freight"),
		tokens: map[string]string{}, homes: map[string]string{}, ids: map[string]model.ID{},
	}
	for _, p := range []struct{ who, email, name, role string }{
		{"emma", "emma.carter@larkspur.example", "Emma Carter", auth.RoleOwner},
		{"olivia", "olivia.hayes@larkspur.example", "Olivia Hayes", auth.RoleEditor},
		{"noah", "noah.bennett@larkspur.example", "Noah Bennett", auth.RoleEditor},
		{"ava", "ava.mitchell@larkspur.example", "Ava Mitchell", auth.RoleViewer},
		{"liam", "liam.foster@larkspur.example", "", auth.RoleEditor},
	} {
		r := f.doJSON(http.MethodPost, "/v1/users", root, map[string]any{
			"email": p.email, "display_name": p.name, "password": "memberpass1", "tenant": fx.tenant.String(), "role": p.role,
		}, nil)
		if r.code != http.StatusCreated {
			t.Fatalf("create %s = %d %s", p.who, r.code, r.raw)
		}
		r = f.doJSON(http.MethodPost, "/v1/auth/login", "", map[string]any{"email": p.email, "password": "memberpass1"}, nil)
		if r.code != http.StatusOK {
			t.Fatalf("login %s = %d %s", p.who, r.code, r.raw)
		}
		fx.tokens[p.who] = r.body["token"].(string)
		principal, err := f.authr.Authenticate(t.Context(), fx.tokens[p.who])
		if err != nil {
			t.Fatal(err)
		}
		fx.ids[p.who] = principal.UserID
		// Each person's first listing makes their own folder, which is all they hold yet.
		items := fx.list(t, p.who, "")
		if len(items) != 1 {
			t.Fatalf("%s's first listing holds %d folders, want their own", p.who, len(items))
		}
		fx.homes[p.who] = items[0]["workspace_ref"].(string)
	}
	register := func(body map[string]any) string {
		t.Helper()
		r := f.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", fx.tokens["emma"], body, tenantHdr(fx.tenant))
		if r.code != http.StatusCreated {
			t.Fatalf("register %v = %d %s", body["name"], r.code, r.raw)
		}
		return r.body["workspace_ref"].(string)
	}
	fx.shared = register(map[string]any{"name": "finance-reports", "root_path": t.TempDir()})
	fx.ro = register(map[string]any{"name": "legal-contracts", "root_path": t.TempDir(), "mount_mode": "ro"})
	return fx
}

// storeOwnerNames reads people's names from the account store, as the composition root
// binds the listing's names (cmd/olivares folderOwnerNames).
func storeOwnerNames(st store.Store) OwnerNames {
	return func(ctx context.Context, _ model.TenantID, users []model.ID) (map[model.ID]PersonName, error) {
		out := map[model.ID]PersonName{}
		return out, st.AuthView(ctx, func(as store.AuthScope) error {
			for _, id := range users {
				user, err := as.Users().Get(ctx, id)
				if errors.Is(err, store.ErrNotFound) {
					continue
				}
				if err != nil {
					return err
				}
				out[id] = PersonName{DisplayName: user.DisplayName, Email: user.Email}
			}
			return nil
		})
	}
}

// storeActorRoles reads people's role labels from the account store, as the composition
// root binds upgrade role labels (cmd/olivares folderActorRoles).
func storeActorRoles(st store.Store) ActorRoles {
	return func(ctx context.Context, tenant model.TenantID, users []model.ID) (map[model.ID]string, error) {
		out := map[model.ID]string{}
		return out, st.AuthView(ctx, func(as store.AuthScope) error {
			for _, id := range users {
				user, err := as.Users().Get(ctx, id)
				if errors.Is(err, store.ErrNotFound) {
					continue
				}
				if err != nil {
					return err
				}
				if user.IsSuperadmin {
					out[id] = "superadmin"
					continue
				}
				memberships, _, err := as.Memberships().List(ctx, model.Query{
					Filters: []model.Filter{
						{Column: "user_id", Op: model.OpEq, Value: id.String()},
						{Column: "target_tenant_id", Op: model.OpEq, Value: tenant.String()},
					},
					Limit: 100,
				})
				if err != nil {
					return err
				}
				best := ""
				for _, mem := range memberships {
					if mem.Role != "" && (best == "" || auth.RoleRank(mem.Role) > auth.RoleRank(best)) {
						best = mem.Role
					}
				}
				if best != "" {
					out[id] = best
				}
			}
			return nil
		})
	}
}

// remove takes who out of the organization, as its owner does on People (J2).
func (fx *folderAccessFixture) remove(t *testing.T, who string) {
	t.Helper()
	emma, err := fx.authr.Authenticate(t.Context(), fx.tokens["emma"])
	if err != nil {
		t.Fatal(err)
	}
	if err := fx.authr.RemoveMember(t.Context(), emma, fx.tenant, fx.ids[who]); err != nil {
		t.Fatalf("remove %s: %v", who, err)
	}
}

// suspend suspends who in the organization: their membership stays, they work in it no more.
func (fx *folderAccessFixture) suspend(t *testing.T, who string) {
	t.Helper()
	if err := fx.st.AuthMutate(t.Context(), func(as store.AuthScope) error {
		_, err := as.TenantExclusions().Create(t.Context(), model.TenantExclusion{UserID: fx.ids[who], TargetTenantID: fx.tenant, Kind: model.ExclusionSuspend})
		return err
	}); err != nil {
		t.Fatalf("suspend %s: %v", who, err)
	}
}

// deactivate deactivates who's account, as a directory's leaver does.
func (fx *folderAccessFixture) deactivate(t *testing.T, who string) {
	t.Helper()
	if err := fx.st.AuthMutate(t.Context(), func(as store.AuthScope) error {
		user, err := as.Users().Get(t.Context(), fx.ids[who])
		if err != nil {
			return err
		}
		user.Status = model.StatusInactive
		_, err = as.Users().Update(t.Context(), user)
		return err
	}); err != nil {
		t.Fatalf("deactivate %s: %v", who, err)
	}
}

func (fx *folderAccessFixture) list(t *testing.T, who, query string) []map[string]any {
	t.Helper()
	page := fx.page(t, who, query)
	var out []map[string]any
	for _, item := range page.body["items"].([]any) {
		out = append(out, item.(map[string]any))
	}
	return out
}

func (fx *folderAccessFixture) page(t *testing.T, who, query string) resp {
	t.Helper()
	path := "/v1/m/sessions/workspaces"
	if query != "" {
		path += "?" + query
	}
	got := fx.do(http.MethodGet, path, fx.tokens[who], tenantHdr(fx.tenant))
	if got.code != http.StatusOK {
		t.Fatalf("%s GET %s = %d %s", who, path, got.code, got.raw)
	}
	return got
}

// walk reads every cursor page of who's listing, limit folders at a time, and returns the
// rows by ref; a folder given twice, or a page that cannot advance, fails.
func (fx *folderAccessFixture) walk(t *testing.T, who, filter string, limit int) map[string]map[string]any {
	t.Helper()
	seen := map[string]map[string]any{}
	given := map[string]bool{}
	cursor := ""
	for range 40 {
		q := url.Values{"pagination": {"cursor"}, "limit": {strconv.Itoa(limit)}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		extra, _ := url.ParseQuery(filter)
		for k, v := range extra {
			q[k] = v
		}
		page := fx.page(t, who, q.Encode())
		items := page.body["items"].([]any)
		for _, raw := range items {
			row := raw.(map[string]any)
			ref := row["workspace_ref"].(string)
			if seen[ref] != nil {
				t.Fatalf("%s walk %q: folder %s given twice", who, filter, ref)
			}
			seen[ref] = row
			given[row["resource_id"].(string)] = true
		}
		if page.body["has_more"] != true {
			return seen
		}
		next, _ := page.body["cursor"].(string)
		if len(items) == 0 || !given[next] || next == cursor {
			t.Fatalf("%s walk %q: page of %d folders with cursor %q after %q", who, filter, len(items), next, cursor)
		}
		cursor = next
	}
	t.Fatalf("%s walk %q never ended", who, filter)
	return nil
}

func byRef(items []map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, item := range items {
		out[item["workspace_ref"].(string)] = item
	}
	return out
}

// A listing says on each folder what the caller may do with it and whose it is. Everyone,
// the administrator included, lists their own «My files» and the shared folders, never the
// home of another person who works in the organization; a leaver's is
// TestAnAdministratorFindsOnlyTheHomesOfPeopleWhoLeft.
func TestFolderListingSaysWhatEachFolderIsToTheCaller(t *testing.T) {
	fx := newFolderAccessFixture(t)
	type want struct{ access, personal, owner string }
	cases := map[string]map[string]want{
		"emma": {
			fx.homes["emma"]: {folderAccessWork, personalOwn, "Emma Carter"},
			fx.shared:        {folderAccessWork, "", ""},
			fx.ro:            {folderAccessWork, "", ""},
		},
		"olivia": {
			fx.homes["olivia"]: {folderAccessWork, personalOwn, "Olivia Hayes"},
			fx.shared:          {folderAccessWork, "", ""},
			fx.ro:              {folderAccessWork, "", ""},
		},
		// A viewer reads the folders and writes none: a session that writes does not
		// start in any of them, one that only reads does.
		"ava": {
			fx.homes["ava"]: {folderAccessRead, personalOwn, "Ava Mitchell"},
			fx.shared:       {folderAccessRead, "", ""},
			fx.ro:           {folderAccessWork, "", ""},
		},
		// An editor who may not read people is not told the email of anyone.
		"liam": {
			fx.homes["liam"]: {folderAccessWork, personalOwn, ""},
			fx.shared:        {folderAccessWork, "", ""},
			fx.ro:            {folderAccessWork, "", ""},
		},
	}
	for who, wanted := range cases {
		for _, mode := range []struct{ name, query string }{
			{"recency page", "limit=50"},
			{"cursor walk", ""},
		} {
			var got map[string]map[string]any
			if mode.query != "" {
				got = byRef(fx.list(t, who, mode.query))
			} else {
				got = fx.walk(t, who, "", 1)
			}
			if len(got) != len(wanted) {
				t.Errorf("%s %s lists %d folders, want %d: %v", who, mode.name, len(got), len(wanted), got)
			}
			for ref, w := range wanted {
				row := got[ref]
				if row == nil {
					t.Errorf("%s %s: folder %s is missing", who, mode.name, ref)
					continue
				}
				access, _ := row["access"].(string)
				personal, _ := row["personal_kind"].(string)
				// personal (bool) still marks every «My files», whoever's it is.
				if marked, _ := row["personal"].(bool); marked != (w.personal != "") {
					t.Errorf("%s %s: folder %s says personal=%v, want %v", who, mode.name, ref, marked, w.personal != "")
				}
				owner, _ := row["owner_name"].(string)
				if access != w.access || personal != w.personal || owner != w.owner {
					t.Errorf("%s %s: folder %s says access=%q personal_kind=%q owner_name=%q, want %q %q %q",
						who, mode.name, ref, access, personal, owner, w.access, w.personal, w.owner)
				}
			}
		}
	}
}

// The filters a cursor walk carries hold on every page: a walk under a root path or a
// state lists each folder it matches exactly once, with the same answer on each.
func TestFolderListingFiltersHoldAcrossCursorPages(t *testing.T) {
	fx := newFolderAccessFixture(t)
	// Two people left, so the walk holds homes emma manages beside those she works in.
	fx.remove(t, "noah")
	fx.deactivate(t, "ava")
	all := fx.walk(t, "emma", "", 1)
	if len(all) != 5 {
		t.Fatalf("emma's walk lists %d folders, want 5", len(all))
	}
	for _, who := range []string{"noah", "ava"} {
		if row := all[fx.homes[who]]; row == nil || row["access"] != folderAccessManage {
			t.Fatalf("emma's walk: %s's home = %v, want it to manage", who, row)
		}
	}
	active := fx.walk(t, "emma", "state=active", 2)
	if len(active) != len(all) {
		t.Errorf("a walk of the active folders lists %d, want %d", len(active), len(all))
	}
	for ref, row := range all {
		if active[ref] == nil || active[ref]["access"] != row["access"] {
			t.Errorf("active walk: folder %s = %v, want %v", ref, active[ref], row)
		}
		root := row["root_path"].(string)
		under := fx.walk(t, "emma", "root_path="+url.QueryEscape(root), 1)
		if len(under) != 1 || under[ref] == nil || under[ref]["access"] != row["access"] || under[ref]["owner_name"] != row["owner_name"] {
			t.Errorf("walk under %s = %v, want only folder %s as listed", root, under, ref)
		}
	}
}

// J2: once a person left the organization (removed, suspended there or deactivated) an
// administrator of folders finds their «My files», which keeps their work, to hand it over
// or deregister it, and only theirs: the home of everyone who still works there stays out
// of every listing but its owner's. A leaver's home is listed to manage only:
// its files stay its owner's and no session starts in it, so no picker that starts a session
// or opens files offers it.
func TestAnAdministratorFindsOnlyTheHomesOfPeopleWhoLeft(t *testing.T) {
	fx := newFolderAccessFixture(t)
	fx.remove(t, "olivia")
	fx.suspend(t, "noah")
	fx.deactivate(t, "ava")
	leavers := map[string]string{fx.homes["olivia"]: "Olivia Hayes", fx.homes["noah"]: "Noah Bennett", fx.homes["ava"]: "Ava Mitchell"}
	var listed map[string]map[string]any
	for _, mode := range []struct{ name, query string }{
		{"recency page", "limit=50"},
		{"cursor walk", ""},
	} {
		var got map[string]map[string]any
		if mode.query != "" {
			got = byRef(fx.list(t, "emma", mode.query))
		} else {
			got = fx.walk(t, "emma", "", 1)
		}
		listed = got
		if len(got) != 3+len(leavers) {
			t.Errorf("emma %s lists %d folders, want her own, the two shared and the %d leavers' homes: %v", mode.name, len(got), len(leavers), got)
		}
		if row := got[fx.homes["liam"]]; row != nil {
			t.Errorf("emma %s lists liam's home, who still works in the organization: %v", mode.name, row)
		}
		if row := got[fx.homes["emma"]]; row == nil || row["access"] != folderAccessWork || row["personal_kind"] != personalOwn {
			t.Errorf("emma %s: her own home = %v, want one she works in", mode.name, row)
		}
		for ref, owner := range leavers {
			row := got[ref]
			if row == nil || row["access"] != folderAccessManage || row["personal_kind"] != personalOther || row["owner_name"] != owner {
				t.Errorf("emma %s: the home of %s, who left = %v, want access=%q personal_kind=%q owner_name=%q", mode.name, owner, row, folderAccessManage, personalOther, owner)
			}
		}
	}
	// A person who administers no folder finds no leaver's home.
	for ref, row := range byRef(fx.list(t, "liam", "limit=50")) {
		if leavers[ref] != "" {
			t.Errorf("liam, an editor, lists the home of %s, who left: %v", leavers[ref], row)
		}
	}
	// Listed to manage, nothing more: its files and a session in it stay refused.
	emma, err := fx.authr.Authenticate(t.Context(), fx.tokens["emma"])
	if err != nil {
		t.Fatal(err)
	}
	launch := fx.m.askWorkspaceRights(t.Context(), fx.tenant, emma, func(q auth.Request) bool {
		return fx.authz.Authorize(t.Context(), q).Allow
	})
	for ref, owner := range leavers {
		var missing *runErr
		if err := launch(ref, false); !errors.As(err, &missing) || missing.status != http.StatusNotFound {
			t.Errorf("a session of emma's in the home of %s, who left = %v, want the 404 refusal", owner, err)
		}
		if got := fx.do(http.MethodGet, "/v1/m/sessions/workspaces/"+ref+"/files", fx.tokens["emma"], tenantHdr(fx.tenant)); got.code != http.StatusNotFound {
			t.Errorf("emma reads the files of %s, who left = %d %s, want 404", owner, got.code, got.raw)
		}
	}
	// Deregistering a leaver's home ends its registration, never their work.
	ref := fx.homes["olivia"]
	dir, _ := listed[ref]["root_path"].(string)
	if got := fx.do(http.MethodDelete, "/v1/m/sessions/workspaces/"+ref, fx.tokens["emma"], tenantHdr(fx.tenant)); got.code != http.StatusOK {
		t.Fatalf("emma deregisters the home of Olivia Hayes, who left = %d %s, want 200", got.code, got.raw)
	}
	if row := byRef(fx.list(t, "emma", "limit=50"))[ref]; row != nil {
		t.Errorf("emma still lists a deregistered home: %v", row)
	}
	if info, err := os.Stat(dir); dir == "" || err != nil || !info.IsDir() {
		t.Errorf("Olivia's work after the deregistration (%q): %v, want her directory kept", dir, err)
	}
}

// A session starts only in a folder its launcher may work in: the administrator's in their
// own «My files», and in another person's never, by the API or by the engine's own
// question for a launch restored from a queue or a resume. The refusal is the 404 the
// folder's files answer.
func TestSessionStartsOnlyInAFolderTheCallerMayWorkIn(t *testing.T) {
	fx := newFolderAccessFixture(t)
	profile := ensureRuntimeTestProfileRef(t, fx.m, fx.tenant)
	// Each person is assigned the tool and its profile (an organization profile nobody is
	// assigned to is nobody's), so the folder alone decides where their session starts.
	people := make([]string, 0, len(fx.tokens))
	for _, token := range fx.tokens {
		people = append(people, token)
	}
	fx.m.rt.ProfileAccess = toolForPeople(t, fx.harness, fx.tenant, "claude", people...).withProfiles(profile)
	launch := func(who, ref string) resp {
		return fx.doJSON(http.MethodPost, "/v1/m/sessions/runs", fx.tokens[who], map[string]any{
			"provider_profile_ref": profile, "workspace_ref": ref,
			"transport": "stream-json", "permission_mode": "default", "isolation": "native",
		}, tenantHdr(fx.tenant))
	}
	for _, tc := range []struct {
		who, home string
		want      int
	}{
		{"emma", "emma", http.StatusCreated},
		{"emma", "olivia", http.StatusBadRequest},
		{"emma", "liam", http.StatusBadRequest},
		{"olivia", "olivia", http.StatusCreated},
		{"olivia", "noah", http.StatusBadRequest},
	} {
		if got := launch(tc.who, fx.homes[tc.home]); got.code != tc.want {
			t.Errorf("%s starts a session in %s's «My files» = %d %s, want %d", tc.who, tc.home, got.code, got.raw, tc.want)
		}
	}
	emma, err := fx.authr.Authenticate(t.Context(), fx.tokens["emma"])
	if err != nil {
		t.Fatal(err)
	}
	restored := fx.m.askWorkspaceRights(t.Context(), fx.tenant, emma, func(q auth.Request) bool {
		return fx.authz.Authorize(t.Context(), q).Allow
	})
	if err := restored(fx.homes["emma"], false); err != nil {
		t.Errorf("a restored launch of emma's in her own «My files»: %v", err)
	}
	if err := restored(fx.homes["olivia"], false); err != errFolderRefUnknown {
		t.Errorf("a restored launch of emma's in olivia's «My files» = %v, want the refusal of a folder never registered", err)
	}
	// Every folder the listing says emma may work in is one a session of hers starts in.
	for ref, row := range byRef(fx.list(t, "emma", "limit=50")) {
		if row["access"] != folderAccessWork {
			continue
		}
		if got := launch("emma", ref); got.code != http.StatusCreated {
			t.Errorf("emma starts a session in %s, listed as one she may work in = %d %s", ref, got.code, got.raw)
		}
	}
}

// An administrator cannot configure, approve execution for, initialize a wiki in, patch, or
// deregister an active person's «My files», nor configure setup commands, project config
// approval, or wiki files in any other person's owned folder (active, leaver, or
// administrator-registered). Deregistering a leaver's home and administering an
// administrator-registered owned folder's metadata keep working, as does administering the
// administrator's own «My files».
func TestAnAdministratorCannotMutateOrConfigureAnotherPersonsHome(t *testing.T) {
	fx := newFolderAccessFixture(t)
	fx.remove(t, "olivia")
	hdr := tenantHdr(fx.tenant)
	emmaTok, liamTok := fx.tokens["emma"], fx.tokens["liam"]

	// Register an administrator-created folder owned by Liam (like a personal network share).
	ownedDir := t.TempDir()
	createdOwned := fx.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", emmaTok, map[string]any{
		"name": "Liam's share", "root_path": ownedDir, "owner": fx.ids["liam"].String(),
	}, hdr)
	if createdOwned.code != http.StatusCreated {
		t.Fatalf("register owned folder = %d %s", createdOwned.code, createdOwned.raw)
	}
	ownedRef := createdOwned.body["workspace_ref"].(string)

	cmd := "echo setup"
	cmdHash := sha256Hex([]byte(cmd))
	pcHash := sha256Hex([]byte("flagged"))

	// Content-affecting administration routes must return 404 for another person's folder,
	// whether active home, leaver home, or administrator-registered owned folder.
	for _, folder := range []struct{ label, ref string }{
		{"active member's home", fx.homes["liam"]},
		{"leaver's home", fx.homes["olivia"]},
		{"member-owned registered folder", ownedRef},
	} {
		base := "/v1/m/sessions/workspaces/" + folder.ref
		for _, call := range []struct {
			name, method, suffix string
			body                 map[string]any
		}{
			{"set setup command", http.MethodPut, "/setup-command", map[string]any{"command": cmd}},
			{"approve setup command", http.MethodPost, "/setup-command/approve", map[string]any{"sha256": cmdHash}},
			{"get project config", http.MethodGet, "/project-config", nil},
			{"approve project config", http.MethodPost, "/project-config/approve", map[string]any{"sha256": pcHash}},
			{"init wiki", http.MethodPost, "/wiki", map[string]any{}},
		} {
			var got resp
			if call.body != nil {
				got = fx.doJSON(call.method, base+call.suffix, emmaTok, call.body, hdr)
			} else {
				got = fx.do(call.method, base+call.suffix, emmaTok, hdr)
			}
			if got.code != http.StatusNotFound {
				t.Errorf("admin %s on %s = %d %s, want 404", call.name, folder.label, got.code, got.raw)
			}
		}
	}

	// Non-admin editor Liam can set, approve, and clear setup commands and read/approve
	// project configuration on both his own «My files» and his admin-registered owned
	// folder, while remaining refused (404) on a shared organization folder.
	for _, owned := range []struct{ label, ref string }{
		{"own «My files»", fx.homes["liam"]},
		{"own registered folder", ownedRef},
	} {
		base := "/v1/m/sessions/workspaces/" + owned.ref
		if got := fx.doJSON(http.MethodPut, base+"/setup-command", liamTok, map[string]any{"command": cmd}, hdr); got.code != http.StatusOK || got.body["setup_command"] != cmd || got.body["setup_approved"] != false {
			t.Errorf("editor owner PUT setup-command on %s = %d %s, want 200 unapproved", owned.label, got.code, got.raw)
		}
		if got := fx.doJSON(http.MethodPost, base+"/setup-command/approve", liamTok, map[string]any{"sha256": cmdHash}, hdr); got.code != http.StatusOK || got.body["setup_approved"] != true {
			t.Errorf("editor owner POST setup-command/approve on %s = %d %s, want 200 approved", owned.label, got.code, got.raw)
		}
		if got := fx.doJSON(http.MethodPut, base+"/setup-command", liamTok, map[string]any{"command": ""}, hdr); got.code != http.StatusOK || got.body["setup_command"] != "" {
			t.Errorf("editor owner clear setup-command on %s = %d %s, want 200 cleared", owned.label, got.code, got.raw)
		}
		if got := fx.do(http.MethodGet, base+"/project-config", liamTok, hdr); got.code != http.StatusOK {
			t.Errorf("editor owner GET project-config on %s = %d %s, want 200", owned.label, got.code, got.raw)
		}
		if got := fx.doJSON(http.MethodPost, base+"/project-config/approve", liamTok, map[string]any{"sha256": pcHash}, hdr); got.code != http.StatusOK || got.body["sha256"] != pcHash {
			t.Errorf("editor owner POST project-config/approve on %s = %d %s, want 200", owned.label, got.code, got.raw)
		}
	}
	sharedBase := "/v1/m/sessions/workspaces/" + fx.shared
	for _, call := range []struct {
		name, method, suffix string
		body                 map[string]any
	}{
		{"set setup command", http.MethodPut, "/setup-command", map[string]any{"command": cmd}},
		{"approve setup command", http.MethodPost, "/setup-command/approve", map[string]any{"sha256": cmdHash}},
		{"get project config", http.MethodGet, "/project-config", nil},
		{"approve project config", http.MethodPost, "/project-config/approve", map[string]any{"sha256": pcHash}},
	} {
		var got resp
		if call.body != nil {
			got = fx.doJSON(call.method, sharedBase+call.suffix, liamTok, call.body, hdr)
		} else {
			got = fx.do(call.method, sharedBase+call.suffix, liamTok, hdr)
		}
		if got.code != http.StatusNotFound {
			t.Errorf("editor %s on shared folder = %d %s, want 404", call.name, got.code, got.raw)
		}
	}

	// Active member's «My files» is concealed from DELETE and PATCH too (DELETE tested first
	// so no retention_days side effect could mask a regression); Liam keeps it intact.
	liamBase := "/v1/m/sessions/workspaces/" + fx.homes["liam"]
	if got := fx.do(http.MethodDelete, liamBase, emmaTok, hdr); got.code != http.StatusNotFound {
		t.Errorf("admin DELETE active member's home = %d %s, want 404", got.code, got.raw)
	}
	if got := fx.doJSON(http.MethodPatch, liamBase, emmaTok, map[string]any{"backup": false}, hdr); got.code != http.StatusNotFound {
		t.Errorf("admin PATCH backup on active member's home = %d %s, want 404", got.code, got.raw)
	}
	if got := fx.doJSON(http.MethodPatch, liamBase, emmaTok, map[string]any{"retention_days": 30}, hdr); got.code != http.StatusNotFound {
		t.Errorf("admin PATCH retention_days on active member's home = %d %s, want 404", got.code, got.raw)
	}
	if got := fx.do(http.MethodGet, liamBase, liamTok, hdr); got.code != http.StatusOK {
		t.Fatalf("liam reading his own home after refused admin calls = %d %s, want 200", got.code, got.raw)
	}

	// Leaver's «My files» can still be deregistered.
	if got := fx.do(http.MethodDelete, "/v1/m/sessions/workspaces/"+fx.homes["olivia"], emmaTok, hdr); got.code != http.StatusOK {
		t.Errorf("admin DELETE leaver's home = %d %s, want 200", got.code, got.raw)
	}

	// Administrator-registered owned folder can still have its metadata patched and be deregistered.
	if got := fx.doJSON(http.MethodPatch, "/v1/m/sessions/workspaces/"+ownedRef, emmaTok, map[string]any{"backup": false}, hdr); got.code != http.StatusOK {
		t.Errorf("admin PATCH member-owned registered folder = %d %s, want 200", got.code, got.raw)
	}
	if got := fx.do(http.MethodDelete, "/v1/m/sessions/workspaces/"+ownedRef, emmaTok, hdr); got.code != http.StatusOK {
		t.Errorf("admin DELETE member-owned registered folder = %d %s, want 200", got.code, got.raw)
	}

	// Administrator's own «My files» remains administrable by its owner.
	emmaBase := "/v1/m/sessions/workspaces/" + fx.homes["emma"]
	if got := fx.doJSON(http.MethodPut, emmaBase+"/setup-command", emmaTok, map[string]any{"command": cmd}, hdr); got.code != http.StatusOK {
		t.Errorf("admin PUT setup-command on own home = %d %s, want 200", got.code, got.raw)
	}
	if got := fx.doJSON(http.MethodPost, emmaBase+"/setup-command/approve", emmaTok, map[string]any{"sha256": cmdHash}, hdr); got.code != http.StatusOK {
		t.Errorf("admin POST setup-command/approve on own home = %d %s, want 200", got.code, got.raw)
	}
	if got := fx.doJSON(http.MethodPatch, emmaBase, emmaTok, map[string]any{"retention_days": 30}, hdr); got.code != http.StatusOK {
		t.Errorf("admin PATCH own home = %d %s, want 200", got.code, got.raw)
	}
}

// Every route in the /workspaces/{ref}... family returns byte-for-byte identical 404 JSON
// for a concealed folder (another active person's «My files») and for a nonexistent ref,
// so no caller can probe whether a folder ref belongs to another person.
func TestConcealedAndMissingFolderReturnIdenticalNotFoundBody(t *testing.T) {
	fx := newFolderAccessFixture(t)
	hdr := tenantHdr(fx.tenant)
	concealedRef := fx.homes["liam"]
	missingRef := "ws_nonexistent_ref_for_404_parity"
	hash := sha256Hex([]byte("echo parity"))

	type routeCase struct {
		name, method, suffix string
		body                 map[string]any
		callers              []string // keys in fx.tokens
	}
	routes := []routeCase{
		{"get folder", http.MethodGet, "", nil, []string{"emma", "noah"}},
		{"patch folder", http.MethodPatch, "", map[string]any{"backup": false}, []string{"emma"}},
		{"delete folder", http.MethodDelete, "", nil, []string{"emma"}},
		{"put setup-command", http.MethodPut, "/setup-command", map[string]any{"command": "echo parity"}, []string{"emma", "noah"}},
		{"approve setup-command", http.MethodPost, "/setup-command/approve", map[string]any{"sha256": hash}, []string{"emma", "noah"}},
		{"get project-config", http.MethodGet, "/project-config", nil, []string{"emma", "noah"}},
		{"approve project-config", http.MethodPost, "/project-config/approve", map[string]any{"sha256": hash}, []string{"emma", "noah"}},
		{"init wiki", http.MethodPost, "/wiki", map[string]any{}, []string{"emma", "noah"}},
		{"get remote", http.MethodGet, "/remote", nil, []string{"emma", "noah"}},
		{"put remote", http.MethodPut, "/remote", map[string]any{"remote": "https://github.com/a/b", "kind": "github", "credential": "tok"}, []string{"emma", "noah"}},
		{"delete remote", http.MethodDelete, "/remote", nil, []string{"emma", "noah"}},
		{"list files", http.MethodGet, "/files", nil, []string{"emma", "noah"}},
		{"stat file", http.MethodGet, "/files/stat?path=a.txt", nil, []string{"emma", "noah"}},
		{"search files", http.MethodGet, "/files/search?q=a", nil, []string{"emma", "noah"}},
		{"read file", http.MethodGet, "/files/raw?path=a.txt", nil, []string{"emma", "noah"}},
		{"archive files", http.MethodGet, "/files/archive?path=a.txt", nil, []string{"emma", "noah"}},
		{"write file", http.MethodPut, "/files/raw?path=a.txt", nil, []string{"emma", "noah"}},
		{"mkdir", http.MethodPost, "/files/dir?path=sub", nil, []string{"emma", "noah"}},
		{"move file", http.MethodPost, "/files/move", map[string]any{"from": "a.txt", "to": "b.txt"}, []string{"emma", "noah"}},
		{"delete file", http.MethodDelete, "/files?path=a.txt", nil, []string{"emma", "noah"}},
		{"sftp status", http.MethodGet, "/sftp", nil, []string{"emma", "noah"}},
		{"sftp connect", http.MethodPost, "/sftp", nil, []string{"emma", "noah"}},
	}

	call := func(rc routeCase, ref, tok string) resp {
		path := "/v1/m/sessions/workspaces/" + ref + rc.suffix
		if rc.body != nil {
			return fx.doJSON(rc.method, path, tok, rc.body, hdr)
		}
		return fx.do(rc.method, path, tok, hdr)
	}

	const wantBody = `{"error":{"code":"not_found","message":"not found"}}`
	for _, rc := range routes {
		for _, who := range rc.callers {
			tok := fx.tokens[who]
			concealed := call(rc, concealedRef, tok)
			missing := call(rc, missingRef, tok)
			if concealed.code != http.StatusNotFound || missing.code != http.StatusNotFound {
				t.Errorf("%s (%s): concealed=%d %q missing=%d %q, want both 404", rc.name, who, concealed.code, concealed.raw, missing.code, missing.raw)
				continue
			}
			if concealed.raw != missing.raw {
				t.Errorf("%s (%s): concealed body %q != missing body %q", rc.name, who, concealed.raw, missing.raw)
			}
			if concealed.raw != wantBody && concealed.raw != wantBody+"\n" {
				t.Errorf("%s (%s): 404 body = %q, want %q", rc.name, who, concealed.raw, wantBody)
			}
		}
	}
}

// folderRefRoute is one request to a route that takes a folder by its reference: its
// method, what follows /workspaces/{ref} (with a query), and its body (nil: none).
type folderRefRoute struct {
	method, suffix string
	body           map[string]any
}

func (rc folderRefRoute) String() string {
	name := rc.method + " /workspaces/{ref}" + rc.suffix
	if rc.body == nil {
		name += " (no body)"
	}
	return name
}

// mountedRoute is one route as a module mounts it; ref is nil for a collection route.
type mountedRoute struct {
	method, pattern string
	ref             *api.EntityRef
}

// routeRecorder records what a module mounts, as the engine's own route census does.
type routeRecorder struct{ out *[]mountedRoute }

func (r routeRecorder) Handle(method, pattern string, _ auth.Permission, _ api.ModuleHandler) {
	*r.out = append(*r.out, mountedRoute{method: method, pattern: pattern})
}

func (r routeRecorder) HandleEntity(method, pattern string, _ auth.Permission, ref api.EntityRef, _ api.ModuleHandler) {
	*r.out = append(*r.out, mountedRoute{method: method, pattern: pattern, ref: &ref})
}

// folderRouteRequests are, by route, the query and body of a request the folder's owner
// may send; any other route is called with neither.
var folderRouteRequests = map[string]struct {
	query string
	body  map[string]any
}{
	"PATCH /workspaces/{ref}":                       {"", map[string]any{"backup": false}},
	"GET /workspaces/{ref}/files/stat":              {"?path=a.txt", nil},
	"GET /workspaces/{ref}/files/search":            {"?q=a", nil},
	"GET /workspaces/{ref}/files/raw":               {"?path=a.txt", nil},
	"GET /workspaces/{ref}/files/archive":           {"?path=a.txt", nil},
	"PUT /workspaces/{ref}/files/raw":               {"?path=a.txt", nil},
	"POST /workspaces/{ref}/files/dir":              {"?path=sub", nil},
	"POST /workspaces/{ref}/files/move":             {"", map[string]any{"from": "a.txt", "to": "b.txt"}},
	"DELETE /workspaces/{ref}/files":                {"?path=a.txt", nil},
	"POST /workspaces/{ref}/restore":                {"", map[string]any{"backup": "x.drbundle"}},
	"POST /workspaces/{ref}/quick-commands":         {"", map[string]any{"name": "Review", "prompt": "Review the changes."}},
	"PATCH /workspaces/{ref}/quick-commands/{id}":   {"", map[string]any{"name": "Review"}},
	"PUT /workspaces/{ref}/remote":                  {"", map[string]any{"remote": "https://github.com/a/b", "kind": "github", "credential": "tok"}},
	"PUT /workspaces/{ref}/setup-command":           {"", map[string]any{"command": "echo parity"}},
	"POST /workspaces/{ref}/setup-command/approve":  {"", map[string]any{"sha256": sha256Hex([]byte("echo parity"))}},
	"POST /workspaces/{ref}/project-config/approve": {"", map[string]any{"sha256": sha256Hex([]byte("echo parity"))}},
	"POST /workspaces/{ref}/wiki":                   {"", map[string]any{}},
	"POST /workspaces/{ref}/terminals":              {"", map[string]any{}},
	"POST /workspaces/{ref}/terminals/{tid}/input":  {"", map[string]any{"data": "ls\n"}},
	"POST /workspaces/{ref}/terminals/{tid}/size":   {"", map[string]any{"cols": 80, "rows": 24}},
	"POST /workspaces/{ref}/shares":                 {"", map[string]any{"path": "", "access": "read"}},
}

// everyFolderRefRoute is every route m mounts on /workspaces/{ref}, read from what the
// module registers (so a route added later is in it), each asked with no body and, where
// the owner's request has one, with it. A route that takes a folder by its reference
// outside the folder door (folderRoutes) fails the test.
func everyFolderRefRoute(t *testing.T, m *Module) []folderRefRoute {
	t.Helper()
	var mounted []mountedRoute
	m.APIRoutes(routeRecorder{out: &mounted})
	var routes []folderRefRoute
	for _, r := range mounted {
		if !strings.HasPrefix(r.pattern, "/workspaces/{ref}") {
			continue
		}
		// A route that reads the folder is an entity route through the door; a collection
		// route reads no folder (the Community build's edition refusal of share links) and
		// is held to the same answer below.
		if r.ref != nil && (r.ref.Kind != workspaceKind || r.ref.HiddenFrom == nil) {
			t.Errorf("%s %s takes a folder by its reference outside the folder door (folderRoutes)", r.method, r.pattern)
			continue
		}
		suffix := strings.TrimPrefix(r.pattern, "/workspaces/{ref}")
		suffix = routeParam.ReplaceAllString(strings.ReplaceAll(suffix, "*", "a.txt"), "x_unknown")
		request := folderRouteRequests[r.method+" "+r.pattern]
		routes = append(routes, folderRefRoute{r.method, suffix + request.query, nil})
		if request.body != nil {
			routes = append(routes, folderRefRoute{r.method, suffix + request.query, request.body})
		}
	}
	if len(routes) < 29 {
		t.Fatalf("the module mounts %d requests on /workspaces/{ref}; the census found fewer routes than it holds", len(routes))
	}
	return routes
}

// departmentFolders is an organization with two departments: Noah, an editor of
// Engineering; Ava, a member of Legal (both confined to their department, as a directory
// places them); Leo, a member of Legal; Mia, a member of no department; Ned, an editor of
// no department; Vic, a viewer of Legal; Lex, an administrator of Legal; Emma, the
// organization's owner; and Xena, the owner of another organization asking with this one's
// header. Each has their own «My files»; Emma registered a folder for Noah, and a shared
// folder in each department. Everyone may start a session with the organization's tool.
type departmentFolders struct {
	*streamConfinementFixture
	tenant                 model.TenantID
	tokens, homes          map[string]string
	ids                    map[string]model.ID
	noahOwned, engShared   string
	legalShared            string
	engineering, legalDept model.ID
	profile                string
}

func newDepartmentFolders(t *testing.T, cfg store.Config, configure ...func(*api.Options)) *departmentFolders {
	t.Helper()
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	f := newStreamConfinementFixture(t, cfg, configure...)
	f.authr.SetMemberRoleGate(func() error { return nil })
	if err := f.m.UsePersonalFilesRoot(filepath.Join(t.TempDir(), "files")); err != nil {
		t.Fatal(err)
	}
	f.m.UsePeopleWhoLeft(f.authr.PeopleWhoLeft)
	f.m.UseOwnerNames(storeOwnerNames(f.st))
	f.m.UseActorRoles(storeActorRoles(f.st))
	WithRunner(&fakeRunner{initSID: "department-folders"})(f.m)
	WithCredentialSource(staticCred())(f.m)
	root := f.adminLogin()
	d := &departmentFolders{streamConfinementFixture: f, tenant: f.createOrg(root, "department-folders"),
		tokens: map[string]string{}, homes: map[string]string{}, ids: map[string]model.ID{}}
	ctx := t.Context()
	if err := f.st.Mutate(ctx, d.tenant, func(sc store.Scope) error {
		for slug, dst := range map[string]*model.ID{"engineering": &d.engineering, "legal": &d.legalDept} {
			ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: slug, Slug: slug, Status: model.StatusActive})
			if err != nil {
				return err
			}
			*dst = ws.ID
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	hdr := tenantHdr(d.tenant)
	for _, p := range []struct {
		who, role string
		dept      model.ID
	}{
		{"emma", auth.RoleOwner, ""},
		{"noah", auth.RoleEditor, d.engineering},
		{"ava", auth.RoleMember, d.legalDept},
		{"leo", auth.RoleMember, d.legalDept},
		{"mia", auth.RoleMember, ""},
		{"ned", auth.RoleEditor, ""},
		{"vic", auth.RoleViewer, d.legalDept},
		{"lex", auth.RoleAdmin, d.legalDept},
	} {
		body := map[string]any{"email": p.who + "@departments.test", "password": "memberpass1", "tenant": d.tenant.String(), "role": p.role}
		if !p.dept.IsZero() {
			body["workspace_id"] = p.dept.String()
		}
		if r := f.doJSON(http.MethodPost, "/v1/users", root, body, nil); r.code != http.StatusCreated {
			t.Fatalf("create %s = %d %s", p.who, r.code, r.raw)
		}
		r := f.doJSON(http.MethodPost, "/v1/auth/login", "", map[string]any{"email": p.who + "@departments.test", "password": "memberpass1"}, nil)
		if r.code != http.StatusOK {
			t.Fatalf("login %s = %d %s", p.who, r.code, r.raw)
		}
		d.tokens[p.who] = r.body["token"].(string)
		principal, err := f.authr.Authenticate(ctx, d.tokens[p.who])
		if err != nil {
			t.Fatal(err)
		}
		d.ids[p.who] = principal.UserID
		list := f.do(http.MethodGet, "/v1/m/sessions/workspaces", d.tokens[p.who], hdr)
		items, _ := list.body["items"].([]any)
		if list.code != http.StatusOK || len(items) != 1 {
			t.Fatalf("%s's first listing = %d %s, want their own «My files»", p.who, list.code, list.raw)
		}
		d.homes[p.who] = items[0].(map[string]any)["workspace_ref"].(string)
	}
	register := func(body map[string]any) string {
		t.Helper()
		r := f.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", d.tokens["emma"], body, hdr)
		if r.code != http.StatusCreated {
			t.Fatalf("register %v = %d %s", body["name"], r.code, r.raw)
		}
		return r.body["workspace_ref"].(string)
	}
	d.noahOwned = register(map[string]any{"name": "noah-share", "root_path": t.TempDir(), "owner": d.ids["noah"].String()})
	d.engShared = register(map[string]any{"name": "eng-shared", "root_path": t.TempDir(), "workspace_id": d.engineering.String()})
	d.legalShared = register(map[string]any{"name": "legal-shared", "root_path": t.TempDir(), "workspace_id": d.legalDept.String()})
	other := f.createOrg(root, "another-organization")
	if r := f.doJSON(http.MethodPost, "/v1/users", root, map[string]any{"email": "xena@departments.test", "password": "memberpass1", "tenant": other.String(), "role": auth.RoleOwner}, nil); r.code != http.StatusCreated {
		t.Fatalf("create xena = %d %s", r.code, r.raw)
	}
	r := f.doJSON(http.MethodPost, "/v1/auth/login", "", map[string]any{"email": "xena@departments.test", "password": "memberpass1"}, nil)
	if r.code != http.StatusOK {
		t.Fatalf("login xena = %d %s", r.code, r.raw)
	}
	d.tokens["xena"] = r.body["token"].(string)
	d.profile = ensureRuntimeTestProfileRef(t, f.m, d.tenant)
	var people []string
	for who, token := range d.tokens {
		if who != "xena" {
			people = append(people, token)
		}
	}
	f.m.rt.ProfileAccess = toolForPeople(t, f.harness, d.tenant, "claude", people...).withProfiles(d.profile)
	return d
}

// adminToken signs the superadmin of newDepartmentFolders in again.
func (d *departmentFolders) adminToken(t *testing.T) string {
	t.Helper()
	r := d.doJSON(http.MethodPost, "/v1/auth/login", "", map[string]any{"email": "root@x.io", "password": "supersecret1"}, nil)
	token, _ := r.body["token"].(string)
	if r.code != http.StatusOK || token == "" {
		t.Fatalf("login = %d %s", r.code, r.raw)
	}
	return token
}

// start is POST /runs of a session in the folder ref names in the body.
func (d *departmentFolders) start(who, ref string) resp {
	return d.doJSON(http.MethodPost, "/v1/m/sessions/runs", d.tokens[who], map[string]any{
		"provider_profile_ref": d.profile, "workspace_ref": ref,
		"transport": "stream-json", "permission_mode": "default", "isolation": "native",
	}, tenantHdr(d.tenant))
}

func (d *departmentFolders) call(who, ref string, rc folderRefRoute) resp {
	path := "/v1/m/sessions/workspaces/" + ref + rc.suffix
	if rc.body != nil {
		return d.doJSON(rc.method, path, d.tokens[who], rc.body, tenantHdr(d.tenant))
	}
	return d.do(rc.method, path, d.tokens[who], tenantHdr(d.tenant))
}

const folderNotFoundBody = `{"error":{"code":"not_found","message":"not found"}}`

// folderStranger is a caller and the folders they may not see.
type folderStranger struct {
	who     string
	folders []string
}

// strangers are, for d, who may not see which folder: another person's «My files» and the
// folder registered for him are nobody else's (Ava, a member confined to another
// department, Leo of the same department as Ava, Mia and Ned of no department, Lex, an
// administrator confined to Legal, Emma, the organization's owner, and Xena of another
// organization); Engineering's shared folder is not Legal's (Ava, Leo, Vic, Lex).
func (d *departmentFolders) strangers() []folderStranger {
	personal := []string{d.homes["noah"], d.noahOwned}
	return []folderStranger{
		{"ava", append(personal, d.engShared)},
		{"leo", append(personal, d.engShared)},
		{"vic", append(personal, d.engShared)},
		{"lex", append(personal, d.engShared)},
		{"mia", personal},
		{"ned", personal},
		{"emma", personal[:1]},
		{"xena", append(personal, d.engShared, d.legalShared)},
	}
}

// sameAnswer fails unless got is the unknown reference's answer: the same status, the same
// body byte for byte and the same headers, every one of them but those each request has
// its own value of (its id and its date).
func sameAnswer(t *testing.T, what string, got, absent resp) {
	t.Helper()
	if got.code != absent.code || got.raw != absent.raw {
		t.Errorf("%s = %d %q, want the unknown reference's %d %q", what, got.code, got.raw, absent.code, absent.raw)
	}
	perRequest := map[string]bool{"X-Request-Id": true, "Date": true}
	for _, header := range []http.Header{got.header, absent.header} {
		for h := range header {
			if !perRequest[h] && !slices.Equal(got.header.Values(h), absent.header.Values(h)) {
				t.Errorf("%s: header %s = %q, want the unknown reference's %q", what, h, got.header.Values(h), absent.header.Values(h))
			}
		}
	}
}

// A folder the caller may not see does not exist for them: on every route the module
// mounts on /workspaces/{ref} (read from its registration) and every verb, with a body and
// without, each caller gets for each folder they may not see the very answer a reference
// that was never issued gets: the same status, the same body byte for byte, the same
// headers. That answer is 404, except the 403 a route that did not conceal before still
// gives, alike for every reference, to a role that grants its permission nowhere (a member
// administering folders, opening a terminal or SFTP). Noah, the owner, reaches each route
// (his answer is not that refusal).
func TestEveryFolderRouteAnswersAnotherPersonsFolderAsOneThatDoesNotExist(t *testing.T) {
	d := newDepartmentFolders(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	const missing = "ws_never_issued_parity"
	for _, rc := range everyFolderRefRoute(t, d.m) {
		for _, s := range d.strangers() {
			absent := d.call(s.who, missing, rc)
			if (absent.code != http.StatusNotFound || strings.TrimSpace(absent.raw) != folderNotFoundBody) && absent.code != http.StatusForbidden {
				t.Errorf("%s by %s on a reference never issued = %d %q, want 404 %s or a role's 403", rc, s.who, absent.code, absent.raw, folderNotFoundBody)
			}
			for _, ref := range s.folders {
				got := d.call(s.who, ref, rc)
				t.Logf("%s | %s on %s = %d, unknown %d", rc, s.who, ref, got.code, absent.code)
				sameAnswer(t, rc.String()+" by "+s.who+" on "+ref, got, absent)
			}
		}
		// A route Noah's role (editor) never grants refuses him alike everywhere: a 403, or
		// the wiki's concealed 404 (it needs folder administration). Any other answer of his
		// on his own «My files» must be the folder's, not the unknown one's.
		owner, ownMissing := d.call("noah", d.homes["noah"], rc), d.call("noah", missing, rc)
		if owner.code != http.StatusForbidden && !strings.HasPrefix(rc.suffix, "/wiki") && owner.code == ownMissing.code && owner.raw == ownMissing.raw {
			t.Errorf("%s by Noah on his own «My files» = %d %s, his answer for a reference never issued; want the route to reach his folder", rc, owner.code, owner.raw)
		}
	}
}

// A folder named in a request's body or query is held to the same rule: starting a session
// in a folder the caller may not see, and reading an issue for one (GET /source-items), get
// the unknown reference's answer, which is the one an unknown reference always got (400
// "not a registered workspace"); the folder's owner starts there.
func TestAFolderNamedInABodyOrAQueryIsUnknownToWhoMayNotSeeIt(t *testing.T) {
	d := newDepartmentFolders(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	const missing = "ws_never_issued_parity"
	for _, s := range d.strangers() {
		if s.who == "xena" {
			continue // she starts nothing in an organization she is not in
		}
		absent := d.start(s.who, missing)
		if (absent.code != http.StatusBadRequest || !strings.Contains(absent.raw, "workspace_ref is not a registered workspace")) && absent.code != http.StatusForbidden {
			t.Errorf("%s starts a session in a folder never registered = %d %s, want the 400 an unknown folder always got, or the 403 of a role that starts none", s.who, absent.code, absent.raw)
		}
		for _, ref := range s.folders {
			sameAnswer(t, "POST /runs by "+s.who+" in "+ref, d.start(s.who, ref), absent)
		}
	}
	if got := d.start("noah", d.homes["noah"]); got.code/100 != 2 {
		t.Errorf("Noah starts a session in his own «My files» = %d %s, want it started", got.code, got.raw)
	}
	d.m.GitRead = &fakeItemSource{fakeGitRead: newFakeGitRead("https://github.com/acme/widgets.git"), item: SourceItem{Number: 1, Title: "t", URL: "https://github.com/acme/widgets/issues/1"}}
	item := func(ref string) resp {
		q := url.Values{"workspace_ref": {ref}, "url": {"https://github.com/acme/widgets/issues/1"}}
		return d.do(http.MethodGet, "/v1/m/sessions/source-items?"+q.Encode(), d.tokens["emma"], tenantHdr(d.tenant))
	}
	absent := item(missing)
	if absent.code != http.StatusBadRequest {
		t.Errorf("the owner reads an issue for a folder never registered = %d %s, want 400", absent.code, absent.raw)
	}
	sameAnswer(t, "GET /source-items by the owner for Noah's «My files»", item(d.homes["noah"]), absent)
}

// The folder door hides only what is not the caller's to know of. A department still
// confines its people (Ava does not reach Engineering's shared folder, and is answered as for
// an unknown reference: 404 on a read and a write, the 403 of her role on what it never
// grants); a person who may read a folder is still told that a refused act is refused (403):
// Vic, a viewer of Legal, reads Legal's shared folder and may not write it or administer it;
// Ava may not administer it either; and the organization's owner is still refused another
// active person's «My files» with the same 404, while she administers the folder she
// registered for Noah.
func TestTheFolderDoorKeepsDepartmentsAndTheRefusalsAReaderKnows(t *testing.T) {
	d := newDepartmentFolders(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	const missing = "ws_never_issued_parity"
	get := folderRefRoute{http.MethodGet, "", nil}
	patch := folderRefRoute{http.MethodPatch, "", map[string]any{"backup": false}}
	write := folderRefRoute{http.MethodPut, "/files/raw?path=a.txt", nil}
	for _, rc := range []folderRefRoute{get, patch, write, {http.MethodGet, "/files", nil}, {http.MethodGet, "/sftp", nil}} {
		got, absent := d.call("ava", d.engShared, rc), d.call("ava", missing, rc)
		if got.code != absent.code || got.raw != absent.raw {
			t.Errorf("Ava %s on Engineering's shared folder = %d %s, want the unknown reference's %d %s", rc.method+rc.suffix, got.code, got.raw, absent.code, absent.raw)
		}
		if (rc.method == http.MethodGet && rc.suffix != "/sftp" || rc.method == http.MethodPut) && got.code != http.StatusNotFound {
			t.Errorf("Ava %s on Engineering's shared folder = %d %s, want 404", rc.method+rc.suffix, got.code, got.raw)
		}
	}
	for _, c := range []struct {
		who  string
		rc   folderRefRoute
		want int
	}{
		{"ava", get, http.StatusOK},
		{"vic", get, http.StatusOK},
		{"vic", write, http.StatusForbidden},
		{"vic", patch, http.StatusForbidden},
		{"ava", patch, http.StatusForbidden},
		{"noah", get, http.StatusOK},
	} {
		ref := d.legalShared
		if c.who == "noah" {
			ref = d.engShared
		}
		if got := d.call(c.who, ref, c.rc); got.code != c.want {
			t.Errorf("%s %s on their department's shared folder = %d %s, want %d", c.who, c.rc.method+c.rc.suffix, got.code, got.raw, c.want)
		}
	}
	for _, rc := range []folderRefRoute{get, patch, {http.MethodGet, "/files", nil}, {http.MethodGet, "/remote", nil}} {
		got, absent := d.call("emma", d.homes["noah"], rc), d.call("emma", missing, rc)
		if got.code != http.StatusNotFound || got.raw != absent.raw {
			t.Errorf("the owner %s on Noah's «My files» = %d %s, want the unknown reference's %s", rc.method+rc.suffix, got.code, got.raw, absent.raw)
		}
	}
	if got := d.call("emma", d.noahOwned, folderRefRoute{http.MethodGet, "/remote", nil}); got.code != http.StatusOK {
		t.Errorf("the owner reads the remote of the folder she registered for Noah = %d %s, want 200", got.code, got.raw)
	}
	if got := d.call("emma", d.noahOwned, patch); got.code != http.StatusOK {
		t.Errorf("the owner changes the folder she registered for Noah = %d %s, want 200", got.code, got.raw)
	}
}

// An administrator of folders still manages the «My files» of a person who left — reads its
// remote, changes and deregisters it — and never reads its files; to an editor it does not
// exist, on the same routes, exactly as a reference never issued (404, or the 403 of a role
// that never administers folders, alike for both).
func TestALeaversHomeIsManagedByAnAdministratorAndUnknownToOthers(t *testing.T) {
	fx := newFolderAccessFixture(t)
	fx.m.WorkAuthorizer = fx.authz // the engine's authorizer, as boot.go wires it
	fx.remove(t, "olivia")
	hdr := tenantHdr(fx.tenant)
	home := "/v1/m/sessions/workspaces/" + fx.homes["olivia"]
	const missing = "/v1/m/sessions/workspaces/ws_never_issued_parity"
	if got := fx.do(http.MethodGet, home+"/remote", fx.tokens["emma"], hdr); got.code != http.StatusOK {
		t.Errorf("emma reads the remote of a leaver's home = %d %s, want 200", got.code, got.raw)
	}
	if got := fx.doJSON(http.MethodPatch, home, fx.tokens["emma"], map[string]any{"backup": false}, hdr); got.code != http.StatusOK {
		t.Errorf("emma changes a leaver's home = %d %s, want 200", got.code, got.raw)
	}
	if got := fx.do(http.MethodGet, home+"/files", fx.tokens["emma"], hdr); got.code != http.StatusNotFound {
		t.Errorf("emma reads the files of a leaver's home = %d %s, want 404", got.code, got.raw)
	}
	for _, c := range []struct{ method, suffix string }{{http.MethodGet, "/remote"}, {http.MethodPatch, ""}, {http.MethodDelete, ""}, {http.MethodGet, "/files"}} {
		var got, absent resp
		if c.method == http.MethodPatch {
			got = fx.doJSON(c.method, home+c.suffix, fx.tokens["liam"], map[string]any{"backup": false}, hdr)
			absent = fx.doJSON(c.method, missing+c.suffix, fx.tokens["liam"], map[string]any{"backup": false}, hdr)
		} else {
			got = fx.do(c.method, home+c.suffix, fx.tokens["liam"], hdr)
			absent = fx.do(c.method, missing+c.suffix, fx.tokens["liam"], hdr)
		}
		if got.code != absent.code || got.raw != absent.raw {
			t.Errorf("liam %s %s on a leaver's home = %d %s, want the unknown reference's %d %s", c.method, c.suffix, got.code, got.raw, absent.code, absent.raw)
		}
	}
	if got := fx.do(http.MethodDelete, home, fx.tokens["emma"], hdr); got.code != http.StatusOK {
		t.Errorf("emma deregisters a leaver's home = %d %s, want 200", got.code, got.raw)
	}
}

// Telling a folder the caller may not see from an unknown reference takes no measurable
// time: the two take the same path from the engine's door on (the same questions, the same
// decision, recorded alike, on a file-backed store with the authorization record kept), so
// their medians agree: another person's «My files», a department's shared folder seen from
// another department (it measured 7 to 8 times an unknown reference's time when its refusal
// was decided and recorded on the folder), and a folder named in a launch's body.
func TestAnotherPersonsFolderAndAnUnknownReferenceTakeTheSameTime(t *testing.T) {
	if testing.Short() {
		t.Skip("timing comparison")
	}
	d := newDepartmentFolders(t, store.Config{Engine: store.EngineSQLite, DSN: filepath.Join(t.TempDir(), "timing.db")}, func(o *api.Options) {
		for _, m := range o.Modules {
			if rec, ok := m.(api.AuthorizationDecisionRecorder); ok {
				o.AuthorizationRecorder = rec
			}
		}
	})
	const missing = "ws_never_issued_parity"
	settle := func() { d.srv.WaitRecordedAfterAnswer(t.Context()) }
	path := func(who string, rc folderRefRoute) func(string) resp {
		return func(ref string) resp { return d.call(who, ref, rc) }
	}
	for _, c := range []struct {
		name string
		call func(ref string) resp
		ref  string
	}{
		{"ava GET (Noah's «My files»)", path("ava", folderRefRoute{http.MethodGet, "", nil}), d.homes["noah"]},
		{"leo GET (Ava's «My files»)", path("leo", folderRefRoute{http.MethodGet, "", nil}), d.homes["ava"]},
		{"ava PUT files/raw (Noah's «My files»)", path("ava", folderRefRoute{http.MethodPut, "/files/raw?path=a.txt", nil}), d.homes["noah"]},
		{"mia PATCH (the folder registered for Noah)", path("mia", folderRefRoute{http.MethodPatch, "", map[string]any{"backup": false}}), d.noahOwned},
		{"mia GET files (the folder registered for Noah)", path("mia", folderRefRoute{http.MethodGet, "/files", nil}), d.noahOwned},
		{"ava GET files (the folder registered for Noah)", path("ava", folderRefRoute{http.MethodGet, "/files", nil}), d.noahOwned},
		{"ava GET (Engineering's shared folder)", path("ava", folderRefRoute{http.MethodGet, "", nil}), d.engShared},
		{"ava GET files (Engineering's shared folder)", path("ava", folderRefRoute{http.MethodGet, "/files", nil}), d.engShared},
		{"ava PUT files/raw (Engineering's shared folder)", path("ava", folderRefRoute{http.MethodPut, "/files/raw?path=a.txt", nil}), d.engShared},
		{"noah GET (Legal's shared folder)", path("noah", folderRefRoute{http.MethodGet, "", nil}), d.legalShared},
		{"mia POST /runs (Noah's «My files»)", func(ref string) resp { return d.start("mia", ref) }, d.homes["noah"]},
		{"ava POST /runs (Engineering's shared folder)", func(ref string) resp { return d.start("ava", ref) }, d.engShared},
	} {
		mt, ma := sameTime(t, c.name, c.call, c.ref, missing, settle)
		t.Logf("%s: folder median %v, unknown reference median %v, ratio %.2f", c.name, mt, ma, float64(mt)/float64(ma))
	}
}

// sameTime calls call on ref and on missing, interleaved, and fails unless both are
// refused and their medians are within 1.3 of each other. A loaded host can push one
// measurement past the bound, so a measurement past it is taken again, up to three times
// in all, and the test fails only when none is within it. settle runs after each call,
// untimed: it waits for what the server keeps once a request has been answered (a refusal
// kept after the answer), so that each call measures the time of its own answer, not the
// time of the work a previous one left.
func sameTime(t *testing.T, name string, call func(string) resp, ref, missing string, settle func()) (time.Duration, time.Duration) {
	t.Helper()
	var mt, ma time.Duration
	var ratios []string
	for range 3 {
		mt, ma = timeBoth(t, name, call, ref, missing, settle)
		ratio := float64(mt) / float64(ma)
		if ratio <= 1.3 && ratio >= 1/1.3 {
			return mt, ma
		}
		ratios = append(ratios, fmt.Sprintf("%.2f (%v against %v)", ratio, mt, ma))
	}
	t.Errorf("%s: the folder and an unknown reference take different times (median ratios %s in three measurements), want one within 1.3", name, strings.Join(ratios, ", "))
	return mt, ma
}

// timeBoth is one measurement of sameTime: the medians of call on ref and on missing.
func timeBoth(t *testing.T, name string, call func(string) resp, ref, missing string, settle func()) (time.Duration, time.Duration) {
	t.Helper()
	took := timeEach(t, name, call, settle, ref, missing)
	return took[0], took[1]
}

// timeEach returns the median time of call on each of refs, called by turns.
func timeEach(t *testing.T, name string, call func(string) resp, settle func(), refs ...string) []time.Duration {
	t.Helper()
	const rounds = 150
	took := make([][]time.Duration, len(refs))
	for i := range rounds + 10 {
		for k := range refs {
			at := (i + k) % len(refs)
			start := time.Now()
			got := call(refs[at])
			d := time.Since(start)
			settle()
			if got.code/100 != 4 {
				t.Fatalf("%s on %s = %d %s, want the refusal of an unknown reference", name, refs[at], got.code, got.raw)
			}
			if i >= 10 { // after a warm-up
				took[at] = append(took[at], d)
			}
		}
	}
	medians := make([]time.Duration, len(refs))
	for i := range took {
		medians[i] = medianDuration(took[i])
	}
	return medians
}

func medianDuration(ds []time.Duration) time.Duration {
	s := slices.Clone(ds)
	slices.Sort(s)
	return s[len(s)/2]
}
