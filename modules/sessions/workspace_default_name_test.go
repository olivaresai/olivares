// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/store"
)

// Registering a shared folder with an empty name populates its name from the
// folder's own basename so GET /v1/m/sessions/workspaces never returns a null or
// omitted name, including for rows stored with a NULL name before the fix.
func TestWorkspaceDefaultNameFromRootPath(t *testing.T) {
	m := New()
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "ws-default-name")
	hdr := tenantHdr(tenant)

	dir := filepath.Join(t.TempDir(), "platform-api")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	created := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{
		"root_path": dir,
		"name":      "",
	}, hdr)
	if created.code != http.StatusCreated {
		t.Fatalf("POST /workspaces = %d %s", created.code, created.raw)
	}
	ref, _ := created.body["workspace_ref"].(string)
	if got, _ := created.body["name"].(string); got != "platform-api" {
		t.Errorf("POST /workspaces name = %#v, want %q (raw=%s)", created.body["name"], "platform-api", created.raw)
	}

	listed := h.doJSON(http.MethodGet, "/v1/m/sessions/workspaces", admin, nil, hdr)
	if listed.code != http.StatusOK {
		t.Fatalf("GET /workspaces = %d %s", listed.code, listed.raw)
	}
	items, _ := listed.body["items"].([]any)
	found := false
	for _, raw := range items {
		row, _ := raw.(map[string]any)
		if row["workspace_ref"] == ref {
			found = true
			if got, _ := row["name"].(string); got != "platform-api" {
				t.Errorf("GET /workspaces name = %#v, want %q", row["name"], "platform-api")
			}
		}
	}
	if !found {
		t.Fatalf("registered workspace %s not found in listing %s", ref, listed.raw)
	}

	// Simulate a pre-existing stored row whose name column was NULL in the DB.
	if err := h.st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(workspaceKind)
		if err != nil {
			return err
		}
		rec, err := findWorkspaceRec(context.Background(), repo, ref)
		if err != nil {
			return err
		}
		rec[colWsName] = nil
		_, err = repo.Update(context.Background(), rec)
		return err
	}); err != nil {
		t.Fatalf("clear stored colWsName: %v", err)
	}

	listedAfter := h.doJSON(http.MethodGet, "/v1/m/sessions/workspaces", admin, nil, hdr)
	if listedAfter.code != http.StatusOK {
		t.Fatalf("GET /workspaces (after NULL) = %d %s", listedAfter.code, listedAfter.raw)
	}
	itemsAfter, _ := listedAfter.body["items"].([]any)
	for _, raw := range itemsAfter {
		row, _ := raw.(map[string]any)
		if row["workspace_ref"] == ref {
			if got, _ := row["name"].(string); got != "platform-api" {
				t.Errorf("GET /workspaces for NULL-name row = %#v, want %q", row["name"], "platform-api")
			}
		}
	}

	// Basenames violating validFolderName (>200 bytes or containing control characters)
	// fall back to empty rather than persisting an invalid name.
	longBase := strings.Repeat("a", maxFolderName+20)
	if got := defaultWorkspaceName("/tmp/" + longBase); got != "" {
		t.Errorf("defaultWorkspaceName(220-byte basename) = %q, want empty", got)
	}
	if got := defaultWorkspaceName("/tmp/bad\tname\x1bdir"); got != "" {
		t.Errorf("defaultWorkspaceName(control-char basename) = %q, want empty", got)
	}
	if got := defaultWorkspaceName("/tmp/" + strings.Repeat("b", maxFolderName)); len(got) != maxFolderName {
		t.Errorf("defaultWorkspaceName(200-byte basename) len = %d, want %d", len(got), maxFolderName)
	}

	// End-to-end POST /workspaces with a >200-byte directory basename omits invalid name.
	longDir := filepath.Join(t.TempDir(), longBase)
	if err := os.MkdirAll(longDir, 0o755); err != nil {
		t.Fatal(err)
	}
	longCreated := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{
		"root_path": longDir,
		"name":      "",
	}, hdr)
	if longCreated.code != http.StatusCreated {
		t.Fatalf("POST /workspaces (long basename) = %d %s", longCreated.code, longCreated.raw)
	}
	if got, _ := longCreated.body["name"].(string); got != "" {
		t.Errorf("POST /workspaces (long basename) name = %q, want empty", got)
	}
}
