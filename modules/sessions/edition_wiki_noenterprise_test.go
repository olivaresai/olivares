//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/license"
)

// In a Community build (without -tags enterprise), wiki.go is not compiled and
// POST /workspaces/{ref}/wiki answers 403 edition_required naming Olivares AI Engineer
// after the folder's own checks, without creating any wiki files.
func TestInitWikiRouteCommunityAnswersEditionRequired(t *testing.T) {
	_, h, admin, tenant := journeyOnProductionTransport(t)
	root := t.TempDir()
	wr := h.doJSON("POST", "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": root, "name": "ws-wiki"}, tenantHdr(tenant))
	if wr.code != http.StatusCreated {
		t.Fatalf("workspace = %d %s", wr.code, wr.raw)
	}
	ref, _ := wr.body["workspace_ref"].(string)
	r := h.doJSON("POST", "/v1/m/sessions/workspaces/"+ref+"/wiki", admin, map[string]any{}, tenantHdr(tenant))
	if r.code != http.StatusForbidden {
		t.Fatalf("community init wiki = %d %s, want 403", r.code, r.raw)
	}
	errObj, _ := r.body["error"].(map[string]any)
	if errObj["code"] != "edition_required" || errObj["edition"] != license.EditionEngineer || errObj["capability"] != "skills" {
		t.Fatalf("community init wiki envelope = %s, want edition_required for engineer skills", r.raw)
	}
	for _, name := range []string{"raw", "wiki", "index.md", "log.md", "AGENTS.md"} {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatalf("community init wiki created %s (err=%v)", name, err)
		}
	}
}
