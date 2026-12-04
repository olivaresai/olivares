// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/olivaresai/olivares/core/api/genpb/apiv1"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// serverFolders is a Community server as journey 4 meets it: a data directory the engine
// protects (the database, the store's key, each person's own folder under <data>/files),
// an accounts root outside it, an administrator, and the people of the server, reached on
// REST and on gRPC. Community gives no member role (the member's portal is Business): its
// people are developers (editor) and readers (viewer); member is the second.
type serverFolders struct {
	h                        *harness
	tenant                   model.TenantID
	admin, developer, member string
	data, accounts, srv      string
	grpc                     apiv1.ControlPlaneClient
}

func newServerFolders(t *testing.T) serverFolders {
	t.Helper()
	data := filepath.Join(t.TempDir(), "data")
	accounts := filepath.Join(t.TempDir(), "accounts")
	srv := t.TempDir()
	for _, dir := range []string{data, filepath.Join(accounts, "a-tenant"), filepath.Join(srv, "contabilidad")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(data, "secret-store.key"), []byte("the store's sealing key"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := New(WithConfinement([]string{data}, false))
	m.UseAccountsRoot(accounts)
	if err := m.UsePersonalFilesRoot(filepath.Join(data, "files")); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "brezo")

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gs := h.srv.NewGRPCServer()
	go func() { _ = gs.Serve(lis) }()
	t.Cleanup(gs.Stop)
	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return serverFolders{
		h: h, tenant: tenant, admin: admin,
		developer: h.userToken(admin, tenant, "ivan@brezo.test", auth.RoleEditor),
		member:    h.userToken(admin, tenant, "lucia@brezo.test", auth.RoleViewer),
		data:      data, accounts: accounts, srv: srv,
		grpc: apiv1.NewControlPlaneClient(conn),
	}
}

func (f serverFolders) as(token string) context.Context {
	return metadata.AppendToOutgoingContext(context.Background(), "authorization", "Bearer "+token)
}

// names is what New session › Folder offers token: the names of the folders the cursor
// listing gives, as the console asks for them.
func (f serverFolders) names(t *testing.T, token string) []string {
	t.Helper()
	r := f.h.do(http.MethodGet, "/v1/m/sessions/workspaces?pagination=cursor&state=active", token, tenantHdr(f.tenant))
	if r.code != http.StatusOK {
		t.Fatalf("listing the folders = %d %s", r.code, r.raw)
	}
	var out []string
	items, _ := r.body["items"].([]any)
	for _, item := range items {
		folder, _ := item.(map[string]any)
		name, _ := folder["name"].(string)
		out = append(out, name)
	}
	return out
}

func has(names []string, name string) bool {
	for _, n := range names {
		if n == name {
			return true
		}
	}
	return false
}

// Journey 4 in Community on REST, the route the console's Files › Add folder posts to: the
// administrator registers a server folder, every person of the server finds it by its name,
// the administrator renames it and every person finds the new name, and its removal takes
// it from everyone and leaves its files where they were.
func TestAnAdministratorRegistersRenamesAndRemovesAServerFolder(t *testing.T) {
	f := newServerFolders(t)
	root := filepath.Join(f.srv, "contabilidad")
	if err := os.WriteFile(filepath.Join(root, "facturas.csv"), []byte("2026,1"), 0o600); err != nil {
		t.Fatal(err)
	}
	created := f.h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", f.admin, map[string]any{"root_path": root, "name": "contabilidad"}, tenantHdr(f.tenant))
	ref, _ := created.body["workspace_ref"].(string)
	if created.code != http.StatusCreated || ref == "" {
		t.Fatalf("registering a server folder = %d %s, want 201", created.code, created.raw)
	}
	for who, token := range map[string]string{"the administrator": f.admin, "a developer": f.developer, "a member": f.member} {
		if names := f.names(t, token); !has(names, "contabilidad") {
			t.Fatalf("%s's New session lists %q, want the server folder contabilidad", who, names)
		}
	}

	path := "/v1/m/sessions/workspaces/" + ref
	renamed := f.h.doJSON(http.MethodPatch, path, f.admin, map[string]any{"name": "  Contabilidad 2026  "}, tenantHdr(f.tenant))
	if renamed.code != http.StatusOK || renamed.body["name"] != "Contabilidad 2026" || renamed.body["root_path"] != root {
		t.Fatalf("renaming the folder = %d %s, want 200, the trimmed name and the same path", renamed.code, renamed.raw)
	}
	for who, token := range map[string]string{"a developer": f.developer, "a member": f.member} {
		if names := f.names(t, token); !has(names, "Contabilidad 2026") || has(names, "contabilidad") {
			t.Fatalf("%s's New session lists %q after the rename, want only the new name", who, names)
		}
	}

	if r := f.h.do(http.MethodDelete, path, f.admin, tenantHdr(f.tenant)); r.code != http.StatusOK {
		t.Fatalf("removing the folder = %d %s, want 200", r.code, r.raw)
	}
	if names := f.names(t, f.member); has(names, "Contabilidad 2026") {
		t.Fatalf("a member's New session still lists the removed folder: %q", names)
	}
	if b, err := os.ReadFile(filepath.Join(root, "facturas.csv")); err != nil || string(b) != "2026,1" {
		t.Fatalf("removing the registration touched its files: %q %v", b, err)
	}
}

// What the console refuses on REST: a name that is empty, too long or holds a control
// character; a new name for a person's own folder; a rename or a registration by someone
// who does not administer folders. A refusal changes nothing.
func TestARenameOfAServerFolderIsRefusedWhereItMustBe(t *testing.T) {
	f := newServerFolders(t)
	created := f.h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", f.admin, map[string]any{"root_path": filepath.Join(f.srv, "contabilidad"), "name": "contabilidad"}, tenantHdr(f.tenant))
	ref, _ := created.body["workspace_ref"].(string)
	if created.code != http.StatusCreated {
		t.Fatalf("registering = %d %s", created.code, created.raw)
	}
	path := "/v1/m/sessions/workspaces/" + ref
	before := f.h.do(http.MethodGet, path, f.admin, tenantHdr(f.tenant)).raw
	for _, tc := range []struct {
		what   string
		token  string
		name   any
		status int
	}{
		{"an empty name", f.admin, "   ", http.StatusBadRequest},
		{"a name too long", f.admin, strings.Repeat("a", maxFolderName+1), http.StatusBadRequest},
		{"a control character", f.admin, "conta\nbilidad", http.StatusBadRequest},
		{"a number", f.admin, 7, http.StatusBadRequest},
		{"a developer", f.developer, "mine now", http.StatusForbidden},
		{"a member", f.member, "mine now", http.StatusForbidden},
		{"nobody", "", "mine now", http.StatusUnauthorized},
	} {
		if r := f.h.doJSON(http.MethodPatch, path, tc.token, map[string]any{"name": tc.name}, tenantHdr(f.tenant)); r.code != tc.status {
			t.Fatalf("renaming with %s = %d %s, want %d", tc.what, r.code, r.raw, tc.status)
		}
	}
	if after := f.h.do(http.MethodGet, path, f.admin, tenantHdr(f.tenant)).raw; after != before {
		t.Fatalf("a refused rename changed the folder:\nbefore %s\nafter  %s", before, after)
	}

	// A person's own folder is «My files» in their language: its name is not stored to be read.
	f.names(t, f.member) // makes the member's own folder
	own := f.h.do(http.MethodGet, "/v1/m/sessions/workspaces?pagination=cursor", f.admin, tenantHdr(f.tenant))
	var personal string
	for _, item := range own.body["items"].([]any) {
		folder := item.(map[string]any)
		p, _ := folder["root_path"].(string)
		if mine := strings.HasPrefix(p, filepath.Join(f.data, "files")); folder["personal"] != mine {
			t.Fatalf("folder %s says personal=%v, want %v", p, folder["personal"], mine)
		} else if mine {
			personal = folder["workspace_ref"].(string)
		}
	}
	if personal == "" {
		t.Fatalf("no person's own folder listed for the administrator: %s", own.raw)
	}
	if r := f.h.doJSON(http.MethodPatch, "/v1/m/sessions/workspaces/"+personal, f.admin, map[string]any{"name": "Lucia"}, tenantHdr(f.tenant)); r.code != http.StatusConflict {
		t.Fatalf("renaming a person's own folder = %d %s, want 409", r.code, r.raw)
	}
	if r := f.h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", f.member, map[string]any{"root_path": f.srv}, tenantHdr(f.tenant)); r.code != http.StatusForbidden {
		t.Fatalf("a member registering a server folder = %d %s, want 403", r.code, r.raw)
	}
}

// The registration refuses what the server holds, on REST and on gRPC alike: the data
// directory and a folder above it, a folder inside a protected engine folder (outside what
// a folder may be: the accounts root, every person's tool logins), and a link that leads
// into the data directory, which the engine resolves to its real path before it judges it.
func TestAServerFolderIsRefusedOverWhatTheServerHolds(t *testing.T) {
	f := newServerFolders(t)
	before := f.names(t, f.admin)
	link := filepath.Join(f.srv, "looks-harmless")
	if err := os.Symlink(f.data, link); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ what, root string }{
		{"the data directory", f.data},
		{"the folder above the data directory", filepath.Dir(f.data)},
		{"a folder inside the accounts root", filepath.Join(f.accounts, "a-tenant")},
		{"a link into the data directory", link},
		{"a relative path", "srv/contabilidad"},
	} {
		r := f.h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", f.admin, map[string]any{"root_path": tc.root}, tenantHdr(f.tenant))
		if r.code != http.StatusBadRequest {
			t.Fatalf("REST: registering %s = %d %s, want 400", tc.what, r.code, r.raw)
		}
		_, err := f.grpc.RegisterFolder(f.as(f.admin), &apiv1.RegisterFolderRequest{Tenant: f.tenant.String(), RootPath: tc.root})
		if status.Code(err) != codes.InvalidArgument {
			t.Fatalf("gRPC: registering %s = %v, want InvalidArgument", tc.what, err)
		}
		message, _ := r.body["error"].(map[string]any)["message"].(string)
		if message == "" || !strings.Contains(status.Convert(err).Message(), message) {
			t.Fatalf("gRPC refusal of %s = %q, want the REST message %q", tc.what, status.Convert(err).Message(), message)
		}
	}
	if after := f.names(t, f.admin); len(after) != len(before) {
		t.Fatalf("a refused registration left a folder: %q, before %q", after, before)
	}
}

// The same journey on gRPC: register, every person finds it, rename, remove; and the
// refusals of REST (a member may not register, rename or remove: PermissionDenied, REST's
// 403; nobody signed in is Unauthenticated).
func TestTheServerFoldersOnGRPC(t *testing.T) {
	f := newServerFolders(t)
	root := filepath.Join(f.srv, "contabilidad")
	tenant := f.tenant.String()
	if _, err := f.grpc.RegisterFolder(context.Background(), &apiv1.RegisterFolderRequest{Tenant: tenant, RootPath: root}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("registering signed out = %v, want Unauthenticated", err)
	}
	if _, err := f.grpc.RegisterFolder(f.as(f.member), &apiv1.RegisterFolderRequest{Tenant: tenant, RootPath: root}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("a member registering = %v, want PermissionDenied", err)
	}
	folder, err := f.grpc.RegisterFolder(f.as(f.admin), &apiv1.RegisterFolderRequest{Tenant: tenant, RootPath: root, Name: "contabilidad"})
	if err != nil || folder.GetWorkspaceRef() == "" || folder.GetRootPath() != root || folder.GetName() != "contabilidad" || folder.GetState() != "active" {
		t.Fatalf("registering on gRPC = %v, %v", folder, err)
	}
	listed := func(token, name string) bool {
		t.Helper()
		page, err := f.grpc.ListFolders(f.as(token), &apiv1.ListFoldersRequest{Tenant: tenant, Limit: 50})
		if err != nil {
			t.Fatalf("listing on gRPC: %v", err)
		}
		for _, got := range page.GetFolders() {
			if got.GetName() == name && got.GetWorkspaceRef() == folder.GetWorkspaceRef() {
				return true
			}
		}
		return false
	}
	for _, token := range []string{f.admin, f.developer, f.member} {
		if !listed(token, "contabilidad") {
			t.Fatal("a person of the server does not find the folder on gRPC")
		}
	}
	if _, err := f.grpc.RenameFolder(f.as(f.member), &apiv1.RenameFolderRequest{Tenant: tenant, WorkspaceRef: folder.GetWorkspaceRef(), Name: "mine"}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("a member renaming = %v, want PermissionDenied", err)
	}
	if _, err := f.grpc.RenameFolder(f.as(f.admin), &apiv1.RenameFolderRequest{Tenant: tenant, WorkspaceRef: folder.GetWorkspaceRef(), Name: " "}); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("renaming to nothing = %v, want InvalidArgument", err)
	}
	renamed, err := f.grpc.RenameFolder(f.as(f.admin), &apiv1.RenameFolderRequest{Tenant: tenant, WorkspaceRef: folder.GetWorkspaceRef(), Name: "Contabilidad 2026"})
	if err != nil || renamed.GetName() != "Contabilidad 2026" {
		t.Fatalf("renaming on gRPC = %v, %v", renamed, err)
	}
	if !listed(f.member, "Contabilidad 2026") {
		t.Fatal("a member does not find the renamed folder on gRPC")
	}
	if rest := f.h.do(http.MethodGet, "/v1/m/sessions/workspaces/"+folder.GetWorkspaceRef(), f.admin, tenantHdr(f.tenant)); rest.body["name"] != "Contabilidad 2026" {
		t.Fatalf("REST reads the gRPC rename as %s", rest.raw)
	}
	if _, err := f.grpc.RemoveFolder(f.as(f.member), &apiv1.RemoveFolderRequest{Tenant: tenant, WorkspaceRef: folder.GetWorkspaceRef()}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("a member removing = %v, want PermissionDenied", err)
	}
	removed, err := f.grpc.RemoveFolder(f.as(f.admin), &apiv1.RemoveFolderRequest{Tenant: tenant, WorkspaceRef: folder.GetWorkspaceRef()})
	if err != nil || !removed.GetRemoved() {
		t.Fatalf("removing on gRPC = %v, %v", removed, err)
	}
	if listed(f.member, "Contabilidad 2026") {
		t.Fatal("a member still finds the removed folder on gRPC")
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("removing the registration touched the folder: %v", err)
	}
}
