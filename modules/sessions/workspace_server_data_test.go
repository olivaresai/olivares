// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// serverDataNode is a node whose data directory (<parent>/data, protected as the engine
// protects it) holds the database and the store's key, and whose accounts root is
// configured outside it (<elsewhere>/accounts), as a deployment may configure it.
type serverDataNode struct {
	h                       *harness
	admin                   string
	tenant                  model.TenantID
	parent, data, elsewhere string
}

func newServerDataNode(t *testing.T) serverDataNode {
	t.Helper()
	parent, elsewhere := t.TempDir(), t.TempDir()
	data := filepath.Join(parent, "data")
	for _, dir := range []string{data, filepath.Join(elsewhere, "accounts", "a-tenant")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{"secret-store.key": "the store's sealing key", "olivares.db": "the database"} {
		if err := os.WriteFile(filepath.Join(data, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m := New(WithConfinement([]string{data}, false))
	m.UseAccountsRoot(filepath.Join(elsewhere, "accounts"))
	h := newHarness(t, m)
	admin := h.adminLogin()
	return serverDataNode{h: h, admin: admin, tenant: h.createOrg(admin, "server-data"), parent: parent, data: data, elsewhere: elsewhere}
}

// register posts a folder through the one route every door uses: the console and the
// API post it, gRPC reaches the same handler, and `olivares agent workspace add` and
// `olivares netfolder add` post to it.
func (n serverDataNode) register(root string) resp {
	return n.h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", n.admin, map[string]any{"root_path": root}, tenantHdr(n.tenant))
}

func (n serverDataNode) refused(t *testing.T, what, root string) {
	t.Helper()
	r := n.register(root)
	if r.code != http.StatusBadRequest || !strings.Contains(r.raw, "where this server keeps its own data") {
		t.Fatalf("registering %s (%s) = %d %s, want 400 naming the server's own data", what, root, r.code, r.raw)
	}
}

// B1 step 5 (audit row F14): a folder that holds the accounts root, where every
// person's AI tool login lives, is refused, and so are the accounts root itself and a folder
// inside it. A folder beside them still registers.
func TestFolderContainingAccountsRootIsRefused(t *testing.T) {
	n := newServerDataNode(t)
	n.refused(t, "a folder holding the accounts root", n.elsewhere)
	n.refused(t, "the accounts root", filepath.Join(n.elsewhere, "accounts"))
	n.refused(t, "a folder inside the accounts root", filepath.Join(n.elsewhere, "accounts", "a-tenant"))
	beside := filepath.Join(n.elsewhere, "projects")
	if err := os.Mkdir(beside, 0o700); err != nil {
		t.Fatal(err)
	}
	if r := n.register(beside); r.code != http.StatusCreated {
		t.Fatalf("registering a folder beside the accounts root = %d %s, want 201", r.code, r.raw)
	}
}

// The data directory itself (the database, secret-store.key) is refused as a folder.
func TestDataDirectoryIsRefusedAsAFolder(t *testing.T) {
	n := newServerDataNode(t)
	n.refused(t, "the data directory", n.data)
}

// A folder above the data directory is refused, and so is the same folder named
// through a link; a folder beside the data directory still registers.
func TestParentOfDataDirectoryIsRefusedAsAFolder(t *testing.T) {
	n := newServerDataNode(t)
	n.refused(t, "the data directory's parent", n.parent)
	n.refused(t, "the filesystem root", "/")
	link := filepath.Join(t.TempDir(), "parent-link")
	if err := os.Symlink(n.parent, link); err != nil {
		t.Skip("symlinks unavailable")
	}
	n.refused(t, "a link to the data directory's parent", link)
	beside := filepath.Join(n.parent, "projects")
	if err := os.Mkdir(beside, 0o700); err != nil {
		t.Fatal(err)
	}
	if r := n.register(beside); r.code != http.StatusCreated {
		t.Fatalf("registering a folder beside the data directory = %d %s, want 201", r.code, r.raw)
	}
}

// A folder above the data directory registered before the rule (here: before the node
// protected its data directory) is kept, and every use of it is refused with what to do:
// its files are not read, and removing the registration touches no file.
func TestAFolderHoldingServerDataRegisteredBeforeIsRefusedAtUse(t *testing.T) {
	parent := t.TempDir()
	data := filepath.Join(parent, "data")
	if err := os.Mkdir(data, 0o700); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(data, "secret-store.key")
	if err := os.WriteFile(key, []byte("the store's sealing key"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := New()
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "registered-before")
	created := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": parent}, tenantHdr(tenant))
	if created.code != http.StatusCreated {
		t.Fatalf("register before the rule = %d %s", created.code, created.raw)
	}
	ref, _ := created.body["workspace_ref"].(string)
	WithConfinement([]string{data}, false)(m) // the upgraded engine protects its data directory

	base := "/v1/m/sessions/workspaces/" + ref
	for _, use := range []string{
		base + "/files?path=data",
		base + "/files/raw?path=" + url.QueryEscape("data/secret-store.key"),
		base + "/files/stat?path=" + url.QueryEscape("data/secret-store.key"),
	} {
		r := h.do(http.MethodGet, use, admin, tenantHdr(tenant))
		if r.code != http.StatusConflict || strings.Contains(r.raw, "sealing key") || !strings.Contains(r.raw, "registration and its files were kept") {
			t.Fatalf("GET %s = %d %s, want 409 saying what was kept and what to do", use, r.code, r.raw)
		}
	}
	if _, err := m.startTerminal(t.Context(), tenant, ref, terminalWho1, 24, 80); err == nil || !strings.Contains(err.Error(), "where this server keeps its own data") {
		t.Fatalf("a terminal in the folder = %v, want the same refusal", err)
	}
	if got := h.do(http.MethodGet, base, admin, tenantHdr(tenant)); got.code != http.StatusOK {
		t.Fatalf("the registration after the upgrade = %d %s, want it kept", got.code, got.raw)
	}
	if removed := h.do(http.MethodDelete, base, admin, tenantHdr(tenant)); removed.code != http.StatusOK && removed.code != http.StatusNoContent {
		t.Fatalf("removing the registration = %d %s", removed.code, removed.raw)
	}
	if content, err := os.ReadFile(key); err != nil || string(content) != "the store's sealing key" {
		t.Fatalf("the data directory after the registration was removed: %q, %v; want it untouched", content, err)
	}
}

// No folder anywhere inside the data directory
// either, not only the homes of the AI tools' logins: <data>/terminal-history holds every
// person's terminal output and <data>/run the credential files of their sessions. Registering
// one answers 400, and one registered before answers 409 at every use.
func TestFolderInsideTheDataDirectoryIsRefused(t *testing.T) {
	n := newServerDataNode(t)
	for _, rel := range []string{"terminal-history", filepath.Join("run", "a-run")} {
		dir := filepath.Join(n.data, rel)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		n.refused(t, "a folder inside the data directory ("+rel+")", dir)
	}

	data := filepath.Join(t.TempDir(), "data")
	inside := filepath.Join(data, "terminal-history")
	if err := os.MkdirAll(inside, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inside, "history"), []byte("another person's terminal"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := New()
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "inside-before")
	created := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": inside}, tenantHdr(tenant))
	if created.code != http.StatusCreated {
		t.Fatalf("register before the rule = %d %s", created.code, created.raw)
	}
	ref, _ := created.body["workspace_ref"].(string)
	WithConfinement([]string{data}, false)(m) // the upgraded engine protects its data directory
	use := "/v1/m/sessions/workspaces/" + ref + "/files/raw?path=history"
	if r := h.do(http.MethodGet, use, admin, tenantHdr(tenant)); r.code != http.StatusConflict || strings.Contains(r.raw, "another person's") {
		t.Fatalf("GET %s = %d %s, want 409", use, r.code, r.raw)
	}
}

// An MCP probe's named directory inside such a folder is not granted to the probe.
func TestMCPProbePolicyGrantsNothingThroughAFolderHoldingServerData(t *testing.T) {
	parent := t.TempDir()
	data := filepath.Join(parent, "data")
	if err := os.Mkdir(data, 0o700); err != nil {
		t.Fatal(err)
	}
	m := New()
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "probe-before")
	if r := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": parent, "dlp_mode": "off"}, tenantHdr(tenant)); r.code != http.StatusCreated {
		t.Fatalf("register before the rule = %d %s", r.code, r.raw)
	}
	WithConfinement([]string{data}, false)(m)
	policy, err := m.MCPProbePolicy(t.Context(), tenant, t.TempDir(), t.TempDir(), []string{data})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range policy.ReadOnly {
		if pathsOverlap(path, data) {
			t.Fatalf("the probe was granted %s, inside the data directory, through a folder registered above it", path)
		}
	}
}

// The two places inside the data directory that hold a deployment's folders keep them. The
// folder home (<data>/workspaces: the documented, packaged and appliance-labeled place)
// registers and serves its folders. A person's "My files", which the engine registers in its
// tenant's part of <data>/files, is still made and used; a caller may not register a folder
// there.
func TestFolderHomeAndMyFilesStayUsableInsideTheDataDirectory(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	project := filepath.Join(data, "workspaces", "project-x")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "plan.md"), []byte("the plan"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := New(WithConfinement([]string{data}, false), WithCredentialDataDir(data), WithFolderHome(filepath.Join(data, "workspaces")))
	if err := m.UsePersonalFilesRoot(filepath.Join(data, "files")); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "folder-home")
	created := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": project}, tenantHdr(tenant))
	ref, _ := created.body["workspace_ref"].(string)
	if created.code != http.StatusCreated || ref == "" {
		t.Fatalf("registering a folder in the folder home = %d %s, want 201", created.code, created.raw)
	}
	if r := h.do(http.MethodGet, "/v1/m/sessions/workspaces/"+ref+"/files/raw?path=plan.md", admin, tenantHdr(tenant)); r.code != http.StatusOK || !strings.Contains(r.raw, "the plan") {
		t.Fatalf("reading the folder home's folder = %d %s, want 200", r.code, r.raw)
	}

	person := auth.Principal{Kind: auth.KindUser, UserID: model.NewID()}
	mine, err := m.ensurePersonalFolder(t.Context(), tenant, person)
	if err != nil || mine == "" {
		t.Fatalf("a person's own folder = %q, %v; want it made", mine, err)
	}
	if _, err := m.resolveWorkspace(t.Context(), tenant, mine); err != nil {
		t.Fatalf("a person's own folder at use: %v", err)
	}
	other := filepath.Join(data, "files", "tenant-"+tenant.String(), model.NewID().String())
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if r := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": other}, tenantHdr(tenant)); r.code != http.StatusBadRequest {
		t.Fatalf("a caller registering a folder in the personal files root = %d %s, want 400", r.code, r.raw)
	}
}

// A file the engine reads a secret from outside its data directory (ProtectServerFiles: here
// a TLS key) refuses the folder that holds it and a folder above it, as the data directory
// does, and is out of a session child's reach. With confinement not wired nothing is added.
func TestAFolderHoldingAConfiguredSecretFileIsRefused(t *testing.T) {
	n := newServerDataNode(t)
	keys := filepath.Join(t.TempDir(), "etc", "keys")
	if err := os.MkdirAll(keys, 0o700); err != nil {
		t.Fatal(err)
	}
	tlsKey := filepath.Join(keys, "tls.key")
	if err := os.WriteFile(tlsKey, []byte("the TLS private key"), 0o600); err != nil {
		t.Fatal(err)
	}
	n.h.m.ProtectServerFiles([]string{tlsKey, "relative/ignored"})
	n.refused(t, "the TLS key's folder", keys)
	n.refused(t, "a folder above the TLS key", filepath.Dir(keys))
	if p := n.h.m.ConfinementPolicy([]string{t.TempDir()}, nil); p == nil || !slices.Contains(p.Protect, tlsKey) || slices.Contains(p.Protect, "relative/ignored") {
		t.Fatalf("a session child's protected paths = %v, want the TLS key and no relative path", p)
	}
	unwired := New()
	unwired.ProtectServerFiles([]string{tlsKey})
	if p := unwired.ConfinementPolicy([]string{t.TempDir()}, nil); p != nil {
		t.Fatalf("a module with no confinement wired = %v, want no policy", p)
	}
}

// A folder grant on a folder that holds the server's data gets the sentence every use of it
// gets; a folder that holds none, a resource that is no folder registered here and a value
// that is no id get no refusal (FolderGrantRefusal, asked by governance).
func TestFolderGrantRefusalNamesAFolderHoldingServerData(t *testing.T) {
	parent := t.TempDir()
	data := filepath.Join(parent, "data")
	if err := os.Mkdir(data, 0o700); err != nil {
		t.Fatal(err)
	}
	m := New()
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "grant-check")
	resource := func(root string) string {
		r := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": root}, tenantHdr(tenant))
		id, _ := r.body["resource_id"].(string)
		if r.code != http.StatusCreated || id == "" {
			t.Fatalf("register %s = %d %s", root, r.code, r.raw)
		}
		return id
	}
	holding, plain := resource(parent), resource(t.TempDir())
	WithConfinement([]string{data}, false)(m) // the upgraded engine protects its data directory
	for folder, want := range map[string]string{holding: "where this server keeps its own data", plain: "", model.NewID().String(): "", "not-an-id": ""} {
		if got, err := m.FolderGrantRefusal(t.Context(), tenant, folder); err != nil || (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("FolderGrantRefusal(%s) = %q, %v; want %q", folder, got, err, want)
		}
	}
}

func TestACommunityBuildRefusesAFolderOverALicensedModulesData(t *testing.T) {
	n := newServerDataNode(t)
	WithCredentialDataDir(n.data)(n.h.m)
	child := filepath.Join(n.data, "unlisted")
	if err := os.MkdirAll(child, 0o700); err != nil {
		t.Fatal(err)
	}
	n.refused(t, "an unlisted directory", child)
	link := filepath.Join(n.elsewhere, "linked")
	if err := os.Symlink(child, link); err != nil {
		t.Fatal(err)
	}
	n.refused(t, "a link into engine data", link)
	n.refused(t, "a parent segment into engine data", child+string(filepath.Separator)+".."+string(filepath.Separator)+"unlisted")
}

// Row 8. A server Olivares AI Business ran keeps data under names in the data directory that
// the Community build does not list. Served by the Community build, a folder over such a name
// is refused as over any of its own: every name inside the data directory is the server's.
func TestAFolderOverANameOnlyALicensedBuildKeepsIsRefused(t *testing.T) {
	n := newServerDataNode(t)
	dir := filepath.Join(n.data, "a-licensed-modules-own-data", "inside")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	n.refused(t, "a folder over a name only a licensed build keeps", filepath.Dir(dir))
	n.refused(t, "a folder inside a name only a licensed build keeps", dir)
}
