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
)

// A registration refused because the folder holds the server's data says where a folder may
// be registered instead: under the folder home, the product's own place for folders inside
// the data directory, or outside the data directory. A node with no folder home names none.
func TestTheRegistrationRefusalNamesTheFolderHome(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(parent, "data")
	home := filepath.Join(data, "workspaces")
	history := filepath.Join(data, "terminal-history")
	for _, dir := range []string{home, history} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	register := func(m *Module) resp {
		h := newHarness(t, m)
		admin := h.adminLogin()
		return h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": history}, tenantHdr(h.createOrg(admin, "sentence")))
	}
	r := register(New(WithConfinement([]string{data}, false), WithFolderHome(home)))
	if r.code != http.StatusBadRequest {
		t.Fatalf("registering %s = %d %s, want 400", history, r.code, r.raw)
	}
	if !strings.Contains(r.raw, "folder home, "+home+",") || !strings.Contains(r.raw, "outside the server's data directory") {
		t.Errorf("the refusal = %s, want it to name the folder home %s and the outside of the data directory", r.raw, home)
	}
	r = register(New(WithConfinement([]string{data}, false)))
	if r.code != http.StatusBadRequest || strings.Contains(r.raw, "folder home") || !strings.Contains(r.raw, "Choose a folder outside the server's data directory.") {
		t.Errorf("with no folder home, the refusal = %d %s, want 400 naming only the outside of the data directory", r.code, r.raw)
	}
}
