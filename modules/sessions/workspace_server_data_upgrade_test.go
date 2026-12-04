// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// storedFolderNode is a node configured as in production (sessionConfinementOption): its data
// directory is protected and named, and its folder home is <data>/workspaces. The data
// directory holds the database and the store's key, as on a real node.
type storedFolderNode struct {
	h      *harness
	admin  string
	tenant model.TenantID
	data   string
}

func newStoredFolderNode(t *testing.T, data string) storedFolderNode {
	t.Helper()
	real, err := filepath.EvalSymlinks(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"workspaces", "run", "backups", "terminal-history"} {
		if err := os.MkdirAll(filepath.Join(real, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{"secret-store.key": "the store's sealing key", "olivares.db": "the database"} {
		if err := os.WriteFile(filepath.Join(real, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m := New(WithConfinement([]string{data}, false), WithCredentialDataDir(data), WithFolderHome(filepath.Join(data, "workspaces")))
	h := newHarness(t, m)
	admin := h.adminLogin()
	return storedFolderNode{h: h, admin: admin, tenant: h.createOrg(admin, "upgraded"), data: real}
}

// storedFolder seeds a registry row with its canonical root and resource anchor.
func (n storedFolderNode) storedFolder(t *testing.T, root string) string {
	t.Helper()
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(real, "contract.txt"), []byte("the contract"), 0o600); err != nil {
		t.Fatal(err)
	}
	ref := string(model.NewID())
	err = n.h.m.Data.Mutate(t.Context(), n.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(workspaceKind)
		if err != nil {
			return err
		}
		resource, err := sc.Resources().Create(t.Context(), model.Resource{Name: ref, Kind: "folder", URI: "workspace:" + ref})
		if err != nil {
			return err
		}
		_, err = repo.CreateWithID(t.Context(), resource.ID, model.Record{
			"workspace_ref":     ref,
			"root_path":         real,
			"mount_mode":        "rw",
			"container_target":  "/workspace",
			"data_class":        "",
			"dlp_mode":          "off",
			"state":             "active",
			"read_only_folders": "[]",
		})
		return err
	})
	if err != nil {
		t.Fatalf("writing the stored row of %s: %v", root, err)
	}
	return ref
}

func (n storedFolderNode) use(method, ref, rest string) resp {
	return n.h.do(method, "/v1/m/sessions/workspaces/"+ref+rest, n.admin, tenantHdr(n.tenant))
}

// usable asserts that the folder lists, reads its file and takes a write, and that a grant
// on it and a session's resolution of it are not refused.
func (n storedFolderNode) usable(t *testing.T, what, ref string) {
	t.Helper()
	if r := n.use(http.MethodGet, ref, "/files"); r.code != http.StatusOK || !strings.Contains(r.raw, "contract.txt") {
		t.Fatalf("listing %s = %d %s, want 200 with its file", what, r.code, r.raw)
	}
	if r := n.use(http.MethodGet, ref, "/files/raw?path=contract.txt"); r.code != http.StatusOK || !strings.Contains(r.raw, "the contract") {
		t.Fatalf("reading %s = %d %s, want 200 with the file", what, r.code, r.raw)
	}
	if r := n.use(http.MethodPut, ref, "/files/raw?path=note.txt"); r.code != http.StatusOK {
		t.Fatalf("writing in %s = %d %s, want 200", what, r.code, r.raw)
	}
	if _, err := n.h.m.resolveWorkspace(t.Context(), n.tenant, ref); err != nil {
		t.Fatalf("a session's resolution of %s: %v", what, err)
	}
	got := n.use(http.MethodGet, ref, "")
	resource, _ := got.body["resource_id"].(string)
	if resource == "" {
		t.Fatalf("reading the registration of %s = %d %s, want it with its resource id", what, got.code, got.raw)
	}
	if refusal, err := n.h.m.FolderGrantRefusal(t.Context(), n.tenant, resource); err != nil || refusal != "" {
		t.Fatalf("a grant on %s = %q, %v; want none", what, refusal, err)
	}
}

// refusedNaming asserts that every use of the folder answers 409 with one sentence naming
// the folder, the server path it touches and the step to take, and reads none of its files.
func (n storedFolderNode) refusedNaming(t *testing.T, what, ref, folder, serverPath string) {
	t.Helper()
	for _, rest := range []string{"/files", "/files/raw?path=" + url.QueryEscape("contract.txt")} {
		r := n.use(http.MethodGet, ref, rest)
		switch {
		case r.code != http.StatusConflict || strings.Contains(r.raw, "the contract"):
			t.Fatalf("GET %s of %s = %d %s, want 409", rest, what, r.code, r.raw)
		case !strings.Contains(r.raw, folder) || !strings.Contains(r.raw, serverPath):
			t.Fatalf("the refusal of %s = %s, want it to name the folder %s and the server path %s", what, r.raw, folder, serverPath)
		case !strings.Contains(r.raw, "move the project") || !strings.Contains(r.raw, "register the new path"):
			t.Fatalf("the refusal of %s = %s, want the step: move the project, then register the new path", what, r.raw)
		}
	}
	if _, err := n.h.m.resolveWorkspace(t.Context(), n.tenant, ref); err == nil {
		t.Fatalf("a session's resolution of %s succeeded, want it refused", what)
	}
}

func TestStoredFoldersInsideEngineDataAreRefusedExceptUnderFolderHome(t *testing.T) {
	n := newStoredFolderNode(t, t.TempDir())
	for _, path := range []string{"arnela-u/legal", "accounting"} {
		root := filepath.Join(n.data, path)
		n.refusedNaming(t, path, n.storedFolder(t, root), root, n.data)
	}
	n.usable(t, "archive under the folder home", n.storedFolder(t, filepath.Join(n.data, "workspaces", "archive")))
}

// A folder already registered that is, contains or lies inside a place the server keeps its own
// data in stays refused: the data directory itself, a folder above it, an entry the engine
// keeps (backups, the sessions' run files, every person's terminal output, a hidden name
// where a tool keeps its login), and an entry spelled in capitals, which a case-insensitive
// filesystem opens as the entry itself.
func TestAFolderAlreadyRegisteredHoldingServerDataStaysRefusedWithTheSentence(t *testing.T) {
	n := newStoredFolderNode(t, t.TempDir())
	for _, c := range []struct{ what, root, serverPath string }{
		{"the data directory", n.data, n.data},
		{"a folder above the data directory", filepath.Dir(n.data), n.data},
		{"a folder inside the backups", filepath.Join(n.data, "backups", "old"), filepath.Join(n.data, "backups")},
		{"the sessions' run files", filepath.Join(n.data, "run"), filepath.Join(n.data, "run")},
		{"a folder inside terminal history", filepath.Join(n.data, "terminal-history", "someone"), filepath.Join(n.data, "terminal-history")},
		{"a hidden folder of the data directory", filepath.Join(n.data, ".claude"), filepath.Join(n.data, ".claude")},
		{"an entry spelled in capitals", filepath.Join(n.data, "BACKUPS", "old"), filepath.Join(n.data, "BACKUPS")},
	} {
		ref := n.storedFolder(t, c.root)
		n.refusedNaming(t, c.what, ref, c.root, c.serverPath)
	}
}

// Registration and use both compare canonical paths.
func TestAFolderAlreadyRegisteredIsJudgedWithLinksResolved(t *testing.T) {
	n := newStoredFolderNode(t, t.TempDir())
	target := filepath.Join(n.data, "backups", "2026-11")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(n.data, "project")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks unavailable")
	}
	n.refusedNaming(t, "a folder registered through a link into the backups", n.storedFolder(t, link), target, filepath.Join(n.data, "backups"))

	holder := filepath.Join(n.data, "workspaces", "shared")
	if err := os.MkdirAll(filepath.Join(holder, "copies"), 0o700); err != nil {
		t.Fatal(err)
	}
	ref := n.storedFolder(t, holder)
	entry := filepath.Join(n.data, "model-servers")
	if err := os.Symlink(filepath.Join(holder, "copies"), entry); err != nil {
		t.Fatal(err)
	}
	n.refusedNaming(t, "a folder a server entry links into", ref, holder, entry)

	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	backupDisk := filepath.Join(outside, "backup-disk")
	outsideRef := n.storedFolder(t, outside)
	if err := os.MkdirAll(backupDisk, 0o700); err != nil {
		t.Fatal(err)
	}
	ollama := filepath.Join(n.data, "ollama")
	if err := os.Symlink(backupDisk, ollama); err != nil {
		t.Fatal(err)
	}
	n.refusedNaming(t, "a folder outside the data directory that a server entry links into", outsideRef, outside, ollama)

	viaLink := filepath.Join(t.TempDir(), "data-link")
	if err := os.Symlink(t.TempDir(), viaLink); err != nil {
		t.Fatal(err)
	}
	linked := newStoredFolderNode(t, viaLink)
	legal := filepath.Join(linked.data, "arnela-u", "legal")
	linked.refusedNaming(t, "a linked data directory", linked.storedFolder(t, legal), legal, linked.data)
	inBackups := filepath.Join(linked.data, "backups", "old")
	linked.refusedNaming(t, "a folder in the backups of a data directory configured through a link", linked.storedFolder(t, inBackups), inBackups, filepath.Join(linked.data, "backups"))

	moved := filepath.Join(n.data, "arnela-u", "moved")
	movedRef := n.storedFolder(t, moved)
	if err := os.RemoveAll(moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(n.data, "backups"), moved); err != nil {
		t.Fatal(err)
	}
	if r := n.use(http.MethodGet, movedRef, "/files"); r.code != http.StatusConflict || !strings.Contains(r.raw, "passes through a link") {
		t.Fatalf("a folder whose registered path now leads into the backups = %d %s, want 409", r.code, r.raw)
	}
}

// The same directory boundary applies to new and stored folders.
func TestANewRegistrationInsideTheDataDirectoryFollowsTheSameRule(t *testing.T) {
	n := newStoredFolderNode(t, t.TempDir())
	register := func(root string) resp {
		t.Helper()
		if err := os.MkdirAll(root, 0o700); err != nil {
			t.Fatal(err)
		}
		return n.h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", n.admin, map[string]any{"root_path": root}, tenantHdr(n.tenant))
	}
	for _, c := range []struct{ what, root, serverPath string }{
		{"an unlisted directory", filepath.Join(n.data, "arnela-u", "other"), n.data},
		{"a new folder inside the backups", filepath.Join(n.data, "backups", "new"), filepath.Join(n.data, "backups")},
		{"the data directory", n.data, n.data},
		{"a folder above the data directory", filepath.Dir(n.data), n.data},
	} {
		r := register(c.root)
		if r.code != http.StatusBadRequest || !strings.Contains(r.raw, c.root) || !strings.Contains(r.raw, c.serverPath) || !strings.Contains(r.raw, "where this server keeps its own data") {
			t.Fatalf("registering %s (%s) = %d %s, want 400 naming it and %s", c.what, c.root, r.code, r.raw, c.serverPath)
		}
	}
	project := filepath.Join(n.data, "workspaces", "new-project")
	r := register(project)
	if r.code != http.StatusCreated {
		t.Fatalf("registering a folder under the folder home = %d %s, want 201", r.code, r.raw)
	}
	if err := os.WriteFile(filepath.Join(project, "contract.txt"), []byte("the contract"), 0o600); err != nil {
		t.Fatal(err)
	}
	ref, _ := r.body["workspace_ref"].(string)
	n.usable(t, "the new folder under the folder home", ref)
}

// One rule at every use too: a folder registered on this release (under the folder home) that
// a server entry comes to link into is refused at its next use with the sentence naming the
// folder and the entry, as a folder registered before the upgrade is.
func TestAFolderRegisteredOnThisReleaseThatComesToHoldServerDataIsRefusedWithTheSentence(t *testing.T) {
	n := newStoredFolderNode(t, t.TempDir())
	project := filepath.Join(n.data, "workspaces", "project")
	if err := os.MkdirAll(filepath.Join(project, "models"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "contract.txt"), []byte("the contract"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := n.h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", n.admin, map[string]any{"root_path": project}, tenantHdr(n.tenant))
	ref, _ := r.body["workspace_ref"].(string)
	if r.code != http.StatusCreated || ref == "" {
		t.Fatalf("registering %s = %d %s, want 201", project, r.code, r.raw)
	}
	n.usable(t, "the project", ref)
	ollama := filepath.Join(n.data, "ollama")
	if err := os.Symlink(filepath.Join(project, "models"), ollama); err != nil {
		t.Skip("symlinks unavailable")
	}
	n.refusedNaming(t, "the project an entry now links into", ref, project, ollama)
}
