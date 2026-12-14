// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
)

// upgradedServer is an organization as an upgrade finds it ( steps 4 and 5): Elena
// (editor) and Victor (viewer) reach «accounting» by their roles, no grant exists, and
// the edition under test runs. adopt is the boot's pass for this tenant
// (cmd/olivares boot_access_adoption.go).

type upgradedServer struct {
	f                     *streamConfinementFixture
	edition               string
	tenant                model.TenantID
	hdr                   map[string]string
	admin, marta          string
	elena, victor         string
	elenaID, victorID     string
	accounting            workspaceDTO
	root                  string
	editorPermsBefore     []auth.Permission
	adopt                 func() (int, bool)
	profile               string
	reads, writes, listed func(token string, folder workspaceDTO) int
}

func newUpgradedServer(t *testing.T, edition string, configure ...func(*api.Options)) *upgradedServer {
	t.Helper()
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	f := newStreamConfinementFixtureWith(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true},
		[]governance.Option{governance.WithGrantEdition(func() string { return edition })}, configure...)
	WithRunner(&fakeRunner{})(f.m)
	WithCredentialSource(staticCred())(f.m)
	// The adoption's grants name accounts: it reads their standing through the port the
	// composition gives governance (boot.go UseStanding).
	f.gov.UseStanding(f.authr)
	s := &upgradedServer{f: f, edition: edition}
	s.admin = f.adminLogin()
	s.tenant = f.createOrg(s.admin, "conservas-"+edition)
	s.hdr = tenantHdr(s.tenant)
	s.marta = f.userToken(s.admin, s.tenant, "marta@conservas.test", auth.RoleAdmin)
	s.elena = f.userToken(s.admin, s.tenant, "elena@conservas.test", auth.RoleEditor)
	s.victor = f.userToken(s.admin, s.tenant, "victor@conservas.test", auth.RoleViewer)
	s.elenaID, s.victorID = s.userID(t, s.elena), s.userID(t, s.victor)
	s.accounting, s.root = s.folder(t, "accounting")
	s.profile = ensureRuntimeTestProfileRef(t, f.m, s.tenant)
	s.editorPermsBefore = auth.RoleResourcePerms(auth.RoleEditor)
	ctx := context.Background()
	s.adopt = func() (int, bool) {
		t.Helper()
		if !f.gov.AdoptsFolderAccess() {
			return 0, false
		}
		since, err := f.gov.FolderAccessSince(ctx)
		if err != nil {
			t.Fatalf("when default-deny began: %v", err)
		}
		people := func(ctx context.Context) ([]auth.Principal, error) {
			return f.authr.TenantPrincipals(ctx, s.tenant, auth.AAL3)
		}
		authorize := func(q auth.Request) auth.Decision { return f.authz.Authorize(ctx, q) }
		n, adopted, err := f.m.AdoptFolderAccess(ctx, s.tenant, f.gov, since, people, authorize)
		if err != nil {
			t.Fatalf("adopt the folder access: %v", err)
		}
		return n, adopted
	}
	base := func(folder workspaceDTO) string { return "/v1/m/sessions/workspaces/" + folder.WorkspaceRef }
	s.reads = func(token string, folder workspaceDTO) int {
		return f.do("GET", base(folder)+"/files/raw?path=hello.txt", token, s.hdr).code
	}
	s.writes = func(token string, folder workspaceDTO) int {
		hdr := tenantHdr(s.tenant)
		hdr["If-None-Match"] = "*"
		return f.do("PUT", base(folder)+"/files/raw?path="+model.NewID().String()+".txt", token, hdr).code
	}
	s.listed = func(token string, folder workspaceDTO) int {
		r := f.do("GET", "/v1/m/sessions/workspaces", token, s.hdr)
		if r.code != http.StatusOK {
			t.Fatalf("GET /workspaces = %d %s", r.code, r.raw)
		}
		items, _ := r.body["items"].([]any)
		for _, item := range items {
			if row, _ := item.(map[string]any); row["workspace_ref"] == folder.WorkspaceRef {
				return http.StatusOK
			}
		}
		return http.StatusNotFound
	}
	return s
}
func (s *upgradedServer) userID(t *testing.T, token string) string {
	t.Helper()
	p, err := s.f.authr.Authenticate(context.Background(), token)
	if err != nil {
		t.Fatal(err)
	}
	return p.UserID.String()
}

// folder registers a folder holding hello.txt.
func (s *upgradedServer) folder(t *testing.T, name string) (workspaceDTO, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "hello.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	return mkWorkspace(t, s.f.m, s.tenant, CreateWorkspaceParams{Name: name, RootPath: root}), root
}

// grants lists the stored grants as subject -> role, with their ids.
func (s *upgradedServer) grants(t *testing.T) (map[string]string, map[string]string) {
	t.Helper()
	r := s.f.do("GET", "/v1/m/governance/rbac/grants", s.admin, s.hdr)
	if r.code != http.StatusOK {
		t.Fatalf("list grants = %d %s", r.code, r.raw)
	}
	roles, ids := map[string]string{}, map[string]string{}
	items, _ := r.body["items"].([]any)
	for _, item := range items {
		g, _ := item.(map[string]any)
		key := g["subject_ref"].(string) + "@" + g["scope_ref"].(string)
		roles[key], ids[key] = g["role"].(string), g["id"].(string)
	}
	return roles, ids
}
func (s *upgradedServer) launch(token string, folder workspaceDTO) resp { //nolint:unused // used by modules/sessions/folder_default_deny_enterprise_test.go (//go:build enterprise)
	return s.f.doJSON("POST", "/v1/m/sessions/runs", token, map[string]any{
		"provider_profile_ref": s.profile, "workspace_ref": folder.WorkspaceRef, "name": "session " + model.NewID().String(),
		"transport": "stream-json", "permission_mode": "default", "isolation": "native",
	}, s.hdr)
}
func (s *upgradedServer) terminals(token string, folder workspaceDTO) int { //nolint:unused // used by modules/sessions/folder_default_deny_enterprise_test.go (//go:build enterprise)
	return s.f.do("GET", "/v1/m/sessions/workspaces/"+folder.WorkspaceRef+"/terminals", token, s.hdr).code
}

// TestAccessAdoptionKeepsReach: where folder grants are authored (Engineer, Business), the
// upgrade writes down once what each person reached, as grants, before a folder is
// reached only through one. Elena keeps work and Victor keeps
// read on «accounting»; Nora, an editor added after, and «legal», a folder registered
// after, get nothing; a second pass adds no row; a revoked adopted grant is not written
// again. Community adopts nothing: its folders stay shared by the server's people.
func TestAccessAdoptionKeepsReach(t *testing.T) {
	for _, edition := range []string{license.EditionCommunity, license.EditionEngineer, license.EditionBusiness} {
		t.Run(edition, func(t *testing.T) {
			s := newUpgradedServer(t, edition)
			written, adopted := s.adopt()
			nora := s.f.userToken(s.admin, s.tenant, "nora@conservas.test", auth.RoleEditor)
			legal, _ := s.folder(t, "legal")

			if edition == license.EditionCommunity {
				if written != 0 || adopted {
					t.Fatalf("Community adoption = (%d, %v); want nothing", written, adopted)
				}
				if roles, _ := s.grants(t); len(roles) != 0 {
					t.Fatalf("Community wrote grants %v", roles)
				}
				for who, token := range map[string]string{"Elena": s.elena, "Nora": nora} {
					for _, folder := range []workspaceDTO{s.accounting, legal} {
						if code := s.reads(token, folder); code != http.StatusOK {
							t.Errorf("Community: %s reads %s = %d; want 200 (shared folders)", who, folder.Name, code)
						}
						if code := s.writes(token, folder); code != http.StatusOK {
							t.Errorf("Community: %s writes %s = %d; want 200", who, folder.Name, code)
						}
					}
				}
				return
			}

			if written != 2 || !adopted {
				t.Fatalf("adoption = (%d grants, adopted %v); want Elena's and Victor's, adopted", written, adopted)
			}
			roles, ids := s.grants(t)
			folder := s.accounting.ResourceID.String()
			want := map[string]string{s.elenaID + "@" + folder: auth.RoleEditor, s.victorID + "@" + folder: auth.RoleViewer}
			if len(roles) != len(want) {
				t.Fatalf("grants after the adoption = %v; want %v", roles, want)
			}
			for key, role := range want {
				if roles[key] != role {
					t.Fatalf("grants after the adoption = %v; want %v", roles, want)
				}
			}
			if code := s.reads(s.elena, s.accounting); code != http.StatusOK {
				t.Errorf("Elena reads accounting = %d; want 200", code)
			}
			if code := s.writes(s.elena, s.accounting); code != http.StatusOK {
				t.Errorf("Elena writes accounting = %d; want 200", code)
			}
			if code := s.reads(s.victor, s.accounting); code != http.StatusOK {
				t.Errorf("Victor reads accounting = %d; want 200", code)
			}
			if code := s.writes(s.victor, s.accounting); code != http.StatusForbidden {
				t.Errorf("Victor writes accounting = %d; want 403 (he reads it, he does not work in it)", code)
			}
			for who, token := range map[string]string{"Nora, added after,": nora, "Elena": s.elena} {
				if code := s.reads(token, legal); code != http.StatusNotFound {
					t.Errorf("%s reads legal, registered after = %d; want 404", who, code)
				}
			}
			if code := s.reads(nora, s.accounting); code != http.StatusNotFound {
				t.Errorf("Nora, added after, reads accounting = %d; want 404", code)
			}

			if again, adopted := s.adopt(); again != 0 || !adopted {
				t.Fatalf("a second pass = (%d, %v); want no row and the tenant adopted", again, adopted)
			}
			if r := s.f.do("DELETE", "/v1/m/governance/rbac/grants/"+ids[s.victorID+"@"+folder], s.admin, s.hdr); r.code != http.StatusNoContent {
				t.Fatalf("revoke Victor's grant = %d %s", r.code, r.raw)
			}
			if again, _ := s.adopt(); again != 0 {
				t.Fatalf("a pass after the revoke wrote %d grants; want none", again)
			}
			if code := s.reads(s.victor, s.accounting); code != http.StatusNotFound {
				t.Errorf("Victor reads accounting after his grant was revoked = %d; want 404", code)
			}
			if roles, _ := s.grants(t); len(roles) != 1 {
				t.Errorf("grants after the revoke and a pass = %v; want Elena's alone", roles)
			}
		})
	}
}

// TestAPersonKeepsTheirOwnFolderAfterTheAdoption: a person's own folder is theirs by the
// owner rule, never by a grant (CheckFolderRight), so the adoption writes none for it and the
// flip closes nothing of it: after the adoption Nora, an editor added later with no grant,
// reads and writes her own folder; Elena, a colleague who works in the shared folder, is
// answered 404 there, as before. (Carried from task/4996-default-deny's
// TestEditorWithoutGrantReachesNothing, whose owner grant this design does not need.)
func TestAPersonKeepsTheirOwnFolderAfterTheAdoption(t *testing.T) {
	for _, edition := range []string{license.EditionEngineer, license.EditionBusiness} {
		t.Run(edition, func(t *testing.T) {
			s := newUpgradedServer(t, edition)
			if _, adopted := s.adopt(); !adopted {
				t.Fatal("the tenant was not adopted")
			}
			nora := s.f.userToken(s.admin, s.tenant, "nora@conservas.test", auth.RoleEditor)
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, "hello.txt"), []byte("hello"), 0o600); err != nil {
				t.Fatal(err)
			}
			own := mkWorkspace(t, s.f.m, s.tenant, CreateWorkspaceParams{Name: "nora", RootPath: root, Owner: personalOwnerPrefix + s.userID(t, nora)})
			if again, _ := s.adopt(); again != 0 {
				t.Errorf("a pass after the personal folder wrote %d grants; want none", again)
			}
			if roles, _ := s.grants(t); len(roles) != 2 {
				t.Errorf("grants after the adoption = %v; want Elena's and Victor's at accounting, none for a personal folder", roles)
			}
			if code := s.reads(nora, own); code != http.StatusOK {
				t.Errorf("Nora reads her own folder after the adoption = %d; want 200", code)
			}
			if code := s.writes(nora, own); code != http.StatusOK {
				t.Errorf("Nora writes her own folder after the adoption = %d; want 200", code)
			}
			if code := s.reads(s.elena, own); code != http.StatusNotFound {
				t.Errorf("Elena reads Nora's own folder = %d; want 404", code)
			}
			if code := s.reads(nora, s.accounting); code != http.StatusNotFound {
				t.Errorf("Nora, no grant, reads accounting = %d; want 404", code)
			}
		})
	}
}
