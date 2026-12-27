// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// createNamingHomes makes a profile whose homes body names, below the route: what CreateProfile
// checks of a named home holds whoever names it, and a person's own profile with one is as an
// earlier release stored it. It answers as the route does.
func createNamingHomes(t *testing.T, m *Module, tenant model.TenantID, body map[string]any) resp {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	var req createProfileRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		t.Fatal(err)
	}
	prof, err := m.CreateProfile(context.Background(), tenant, CreateProfileInput{
		Driver: req.Driver, ConfigHome: req.ConfigHome, UserHome: req.UserHome, DisplayName: req.DisplayName,
		AuthSource: req.AuthSource, ProviderRecordRef: req.ProviderRecordRef,
	})
	if err != nil {
		return resp{code: statusOf(err), raw: err.Error()}
	}
	return resp{code: http.StatusCreated, body: map[string]any{"profile_ref": prof.Ref}}
}

// Only someone who administers the organization's profiles names a new profile's homes by path.
// Anyone else who may add a profile gets the homes the server makes, and a profile stored with
// named homes before keeps working and is what olivares doctor lists.
func TestOnlyAnAdministratorNamesAProfilesHomes(t *testing.T) {
	m := New()
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m)
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	folders := DataDirHomesFolders(data)
	m.UseProfileHomesRoot(folders[0])
	m.UseToolLoginsRoot(folders[1])
	root := h.adminLogin()
	tenant := h.createOrg(root, "named-homes")
	hdr := tenantHdr(tenant)
	editor := h.userToken(root, tenant, "editor@named-homes.test", auth.RoleEditor)
	admin := h.userToken(root, tenant, "admin@named-homes.test", auth.RoleAdmin)
	// Both may use the tool: without it neither adds a profile of it, whatever the homes.
	m.rt.ProfileAccess = toolForPeople(t, h, tenant, "claude", editor, admin)
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(outside, "data") // another way to the data directory
	if err := os.Symlink(data, link); err != nil {
		t.Fatal(err)
	}
	create := func(token string, homes map[string]any) resp {
		body := map[string]any{"driver": "claude", "auth_source": AuthSourceAccountHome}
		for k, v := range homes {
			body[k] = v
		}
		return h.doJSON("POST", "/v1/m/sessions/provider-profiles", token, body, hdr)
	}
	for name, homes := range map[string]map[string]any{
		"both homes":         {"config_home": outside, "user_home": outside},
		"config_home alone":  {"config_home": outside},
		"user_home alone":    {"user_home": outside},
		"a missing folder":   {"config_home": filepath.Join(outside, "none"), "user_home": filepath.Join(outside, "none")},
		"the server's data":  {"config_home": data, "user_home": data},
		"a path with spaces": {"config_home": "  " + outside + " ", "user_home": outside},
	} {
		// One answer whatever the path is: it says nothing about what is on this server.
		if r := create(editor, homes); r.code != http.StatusForbidden || !strings.Contains(r.raw, errHomesNeedAdministrator.msg) {
			t.Errorf("an editor names %s = %d %s, want 403 with the way to go on", name, r.code, r.raw)
		}
	}
	for name, homes := range map[string]map[string]any{"no homes": nil, "empty homes": {"config_home": "", "user_home": " "}} {
		r := create(editor, homes)
		if r.code != http.StatusCreated {
			t.Fatalf("an editor adds a profile with %s = %d %s, want 201", name, r.code, r.raw)
		}
		prof, err := m.GetProfile(context.Background(), tenant, r.body["profile_ref"].(string))
		if err != nil {
			t.Fatal(err)
		}
		if !pathWithin(prof.ConfigHome, data) || !pathWithin(prof.UserHome, data) {
			t.Errorf("%s: homes %s and %s, want the server's own", name, prof.ConfigHome, prof.UserHome)
		}
		for _, dir := range []string{data, link} {
			if found, err := StoredNamedHomes(context.Background(), dir, []model.TenantID{tenant}, m.Data.View); err != nil || len(found) != 0 {
				t.Errorf("%s, data directory %s: a profile on the server's own homes is listed: %+v, %v", name, dir, found, err)
			}
		}
		if r := h.doJSON("POST", "/v1/m/sessions/provider-profiles/"+prof.Ref+"/retire", admin, map[string]any{}, hdr); r.code != http.StatusOK {
			t.Fatalf("retire = %d %s", r.code, r.raw)
		}
	}
	named := create(admin, map[string]any{"config_home": outside, "user_home": outside})
	if named.code != http.StatusCreated {
		t.Fatalf("an administrator names the homes = %d %s, want 201", named.code, named.raw)
	}
	ref := named.body["profile_ref"].(string)
	stored, err := m.GetProfile(context.Background(), tenant, ref)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.snapshotForLaunch(tenant, stored, stored.EnvironmentRef); err != nil {
		t.Errorf("a stored profile with named homes no longer launches: %v", err)
	}
	found, err := StoredNamedHomes(context.Background(), data, []model.TenantID{tenant}, m.Data.View)
	if err != nil || len(found) != 1 || found[0].Profile != ref || found[0].ConfigHome != outside || found[0].UserHome != outside {
		t.Errorf("olivares doctor's listing = %+v, %v, want the profile with named homes alone", found, err)
	}
}
