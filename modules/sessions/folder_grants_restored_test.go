// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
)

// A store that carries folder grants, opened by a server that does not author them (this
// build, with no grant edition: the Community composition, as after a restore or a
// downgrade), keeps every folder those grants cover closed to the people they did not
// reach. The store is written by a server that authors grants: its access is adopted, so
// Elena (editor) keeps «accounting» to work and Victor (viewer) to read, and Nora, an
// editor added afterwards, has no grant. The same file is then served by a server with no
// grant edition: Nora neither lists, reads nor writes «accounting», Victor still reads it
// and may not write it, Elena works in it, and the administrator reaches it.
func TestStoredFolderGrantsHoldWhereGrantsAreNotAuthored(t *testing.T) {
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	cfg := store.Config{Engine: store.EngineSQLite, DSN: filepath.Join(t.TempDir(), "olivares.db"), Debug: true}

	// The server that authored the grants.
	s := &upgradedServer{edition: license.EditionEngineer}
	{
		paid := newStreamConfinementFixtureWith(t, cfg, []governance.Option{governance.WithGrantEdition(func() string { return license.EditionEngineer })})
		WithRunner(&fakeRunner{})(paid.m)
		paid.gov.UseStanding(paid.authr)
		s.f = paid
		s.admin = paid.adminLogin()
		s.tenant = paid.createOrg(s.admin, "conservas-restored")
		s.hdr = tenantHdr(s.tenant)
		s.elena = paid.userToken(s.admin, s.tenant, "elena@conservas.test", auth.RoleEditor)
		s.victor = paid.userToken(s.admin, s.tenant, "victor@conservas.test", auth.RoleViewer)
		s.accounting, s.root = s.folder(t, "accounting")
		ctx := context.Background()
		since, err := paid.gov.FolderAccessSince(ctx)
		if err != nil {
			t.Fatal(err)
		}
		people := func(ctx context.Context) ([]auth.Principal, error) {
			return paid.authr.TenantPrincipals(ctx, s.tenant, auth.AAL3)
		}
		authorize := func(q auth.Request) auth.Decision { return paid.authz.Authorize(ctx, q) }
		if n, adopted, err := paid.m.AdoptFolderAccess(ctx, s.tenant, paid.gov, since, people, authorize); err != nil || n != 2 || !adopted {
			t.Fatalf("adoption = (%d, %v, %v); want Elena's and Victor's grants", n, adopted, err)
		}
		s.marta = paid.userToken(s.admin, s.tenant, "marta@conservas.test", auth.RoleAdmin)
		_ = paid.userToken(s.admin, s.tenant, "nora@conservas.test", auth.RoleEditor)
		_ = paid.st.Close()
	}

	// The same store, served by a server that authors no grant.
	f := newStreamConfinementFixtureWith(t, cfg, nil)
	WithRunner(&fakeRunner{})(f.m)
	// Boot activates each organization's stored grants before it serves (cmd/olivares boot.go
	// pdpReload).
	if err := f.gov.ReloadActivePDP(context.Background(), s.tenant); err != nil {
		t.Fatalf("activate the stored grants: %v", err)
	}
	login := func(email, password string) string {
		t.Helper()
		r := f.doJSON("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": password}, nil)
		token, _ := r.body["token"].(string)
		if r.code != http.StatusOK || token == "" {
			t.Fatalf("login %s = %d %s", email, r.code, r.raw)
		}
		return token
	}
	s.f = f
	s.admin = login("root@x.io", "supersecret1")
	elena, victor := login("elena@conservas.test", "userpass12"), login("victor@conservas.test", "userpass12")
	nora, marta := login("nora@conservas.test", "userpass12"), login("marta@conservas.test", "userpass12")
	reads := func(token string) int {
		return f.do("GET", "/v1/m/sessions/workspaces/"+s.accounting.WorkspaceRef+"/files/raw?path=hello.txt", token, s.hdr).code
	}
	writes := func(token string) int {
		hdr := tenantHdr(s.tenant)
		hdr["If-None-Match"] = "*"
		return f.do("PUT", "/v1/m/sessions/workspaces/"+s.accounting.WorkspaceRef+"/files/raw?path=restored.txt", token, hdr).code
	}

	listed := f.do("GET", "/v1/m/sessions/workspaces", nora, s.hdr)
	if listed.code != http.StatusOK {
		t.Fatalf("Nora lists the folders = %d %s", listed.code, listed.raw)
	}
	items, _ := listed.body["items"].([]any)
	for _, item := range items {
		if row, _ := item.(map[string]any); row["workspace_ref"] == s.accounting.WorkspaceRef {
			t.Errorf("Nora, no grant, lists accounting on the server that authors no grant")
		}
	}
	if code := reads(nora); code != http.StatusNotFound {
		t.Errorf("Nora, no grant, reads accounting = %d; want 404", code)
	}
	if code := writes(nora); code != http.StatusNotFound {
		t.Errorf("Nora, no grant, writes accounting = %d; want 404", code)
	}
	if code := reads(victor); code != http.StatusOK {
		t.Errorf("Victor, granted to read, reads accounting = %d; want 200", code)
	}
	if code := writes(victor); code != http.StatusForbidden {
		t.Errorf("Victor, granted to read, writes accounting = %d; want 403", code)
	}
	if code := reads(elena); code != http.StatusOK {
		t.Errorf("Elena, granted to work, reads accounting = %d; want 200", code)
	}
	if code := reads(marta); code != http.StatusOK {
		t.Errorf("Marta, the administrator, reads accounting = %d; want 200", code)
	}
	if roles, _ := s.grants(t); len(roles) != 2 {
		t.Errorf("the administrator lists %d stored grants; want Elena's and Victor's", len(roles))
	}
}
