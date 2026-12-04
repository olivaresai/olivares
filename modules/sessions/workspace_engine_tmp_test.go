// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
)

// The engine's temporary directory holds every session's helper sockets: a folder that is it, or
// lies above it, would grant one person's session or terminal the place where another person's
// session talks to the engine. It is refused as the data directory is, at registration and at
// every use. A folder inside it holds none of that and is kept.
func TestAFolderAtOrAboveTheEnginesTemporaryDirectoryIsRefused(t *testing.T) {
	data := t.TempDir()
	base, err := os.MkdirTemp("", "k")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	// The engine's temporary directory outside its data directory, as the shipped unit has it.
	scratch := filepath.Join(base, "tmp")
	inside := filepath.Join(scratch, "project")
	if err := os.MkdirAll(inside, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", scratch)
	m := New(WithConfinement([]string{data}, true))
	tenant := model.NewTenantID()
	for _, root := range []string{scratch, base} {
		if !m.folderHoldsServerData(tenant, root, false) {
			t.Errorf("a folder at %s, the engine's temporary directory or above it, may be registered", root)
		}
	}
	if m.folderHoldsServerData(tenant, inside, false) {
		t.Errorf("a folder inside the engine's temporary directory, %s, is refused", inside)
	}
}

// The refusal of such a folder says why, in its own words: the folder is, or lies above, this
// server's temporary directory, which holds every session's temporary files, and a folder inside
// it may be registered instead. It never says the folder holds the server's own data, which a
// folder such as /tmp does not, or to choose a folder outside the data directory, which it is.
// A folder registered there before is kept, and each use of it says how to recover: an
// administrator removes the registration, which touches no file, and registers a folder inside.
func TestAFolderAtTheEnginesTemporaryDirectorySaysWhyAndWhatToDo(t *testing.T) {
	base, err := os.MkdirTemp("", "k")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	scratch, before := filepath.Join(base, "tmp"), filepath.Join(base, "before")
	for _, dir := range []string{scratch, before} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(scratch, "notes.txt"), []byte("a person's notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", before)
	m := New()
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "engine-tmp")
	// Registered while it was not the engine's temporary directory.
	created := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": scratch}, tenantHdr(tenant))
	if created.code != http.StatusCreated {
		t.Fatalf("register the folder = %d %s", created.code, created.raw)
	}
	ref, _ := created.body["workspace_ref"].(string)
	t.Setenv("TMPDIR", scratch) // the upgraded engine's temporary directory is that folder

	refused := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": base}, tenantHdr(tenant))
	if refused.code != http.StatusBadRequest || !strings.Contains(refused.raw, "temporary directory") || !strings.Contains(refused.raw, scratch) ||
		!strings.Contains(refused.raw, "inside it") || strings.Contains(refused.raw, "own data") {
		t.Fatalf("registering a folder above the engine's temporary directory = %d %s, want 400 naming that directory and a folder inside it", refused.code, refused.raw)
	}
	use := h.do(http.MethodGet, "/v1/m/sessions/workspaces/"+ref+"/files/stat?path=notes.txt", admin, tenantHdr(tenant))
	if use.code != http.StatusConflict || !strings.Contains(use.raw, "temporary directory") || !strings.Contains(use.raw, "removes the registration") ||
		!strings.Contains(use.raw, "inside it") || strings.Contains(use.raw, "own data") {
		t.Fatalf("using a folder registered at the engine's temporary directory = %d %s, want 409 saying why and how to recover", use.code, use.raw)
	}
}
