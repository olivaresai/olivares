// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
package sessions

import (
	"net/http"
	"net/url"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestWorkspaceCursorPagination(t *testing.T) {
	h := newHarness(t, New())
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "folder-pages")
	wanted := map[string]bool{}
	var newest string
	for range 5 {
		folder := mkWorkspace(t, h.m, tenant, CreateWorkspaceParams{})
		wanted[folder.WorkspaceRef] = true
		newest = folder.WorkspaceRef
	}
	other := h.createOrg(admin, "other-folder-pages")
	mkWorkspace(t, h.m, other, CreateWorkspaceParams{})

	seen := map[string]bool{}
	cursor := ""
	for page := 0; page < 5; page++ {
		response := h.do(http.MethodGet, "/v1/m/sessions/workspaces?pagination=cursor&limit=2&cursor="+url.QueryEscape(cursor), admin, tenantHdr(tenant))
		if response.code != http.StatusOK {
			t.Fatalf("page status = %d", response.code)
		}
		for _, item := range response.body["items"].([]any) {
			ref := item.(map[string]any)["workspace_ref"].(string)
			if !wanted[ref] || seen[ref] {
				t.Fatalf("unexpected or repeated folder %s", ref)
			}
			seen[ref] = true
		}
		if response.body["has_more"] == false {
			break
		}
		next, _ := response.body["cursor"].(string)
		if next == "" || next == cursor {
			t.Fatal("more folders without an advancing cursor")
		}
		cursor = next
	}
	if len(seen) != len(wanted) {
		t.Fatalf("read %d folders, want %d", len(seen), len(wanted))
	}
	// Existing callers retain the newest-first page when they do not opt in.
	response := h.do(http.MethodGet, "/v1/m/sessions/workspaces?limit=1", admin, tenantHdr(tenant))
	if response.code != http.StatusOK {
		t.Fatalf("recency status = %d", response.code)
	}
	if cursor, _ := response.body["cursor"].(string); cursor != "" {
		t.Fatal("recency page advertised a cursor it cannot honor")
	}
	items := response.body["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["workspace_ref"] != newest {
		t.Fatal("default list no longer returns the newest folder first")
	}
}

func TestWorkspaceCursorKeepsPersonalFoldersPrivate(t *testing.T) {
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	if err := f.m.UsePersonalFilesRoot(filepath.Join(t.TempDir(), "files")); err != nil {
		t.Fatal(err)
	}
	admin := f.adminLogin()
	tenant := f.createOrg(admin, "private-folder-pages")
	ann := f.member(t, admin, tenant, "ann@test.io", model.ID(""))
	bob := f.member(t, admin, tenant, "bob@test.io", model.ID(""))
	own := map[string]string{}
	for _, token := range []string{ann, bob} {
		response := f.do("GET", "/v1/m/sessions/workspaces", token, tenantHdr(tenant))
		if response.code != http.StatusOK {
			t.Fatalf("personal folder status = %d", response.code)
		}
		items := response.body["items"].([]any)
		if len(items) != 1 {
			t.Fatalf("personal folders = %d, want one", len(items))
		}
		own[token] = items[0].(map[string]any)["workspace_ref"].(string)
	}
	for _, token := range []string{ann, bob} {
		cursor, found := "", 0
		given := map[string]bool{}
		for page := 0; page < 6; page++ {
			response := f.do("GET", "/v1/m/sessions/workspaces?pagination=cursor&limit=1&cursor="+url.QueryEscape(cursor), token, tenantHdr(tenant))
			if response.code != http.StatusOK {
				t.Fatalf("cursor page status = %d", response.code)
			}
			items := response.body["items"].([]any)
			for _, item := range items {
				if item.(map[string]any)["workspace_ref"] != own[token] {
					t.Fatal("cursor page exposed another person's folder")
				}
				given[item.(map[string]any)["resource_id"].(string)] = true
				found++
			}
			if response.body["has_more"] == false {
				break
			}
			// The cursor is the id of a folder row; it must be one this person was given,
			// and a page that says more follows must not be empty.
			next, _ := response.body["cursor"].(string)
			if len(items) == 0 || !given[next] {
				t.Fatalf("cursor page of %d folders names a folder this person was not given", len(items))
			}
			if next == cursor {
				t.Fatal("filtered page cannot advance")
			}
			cursor = next
		}
		if found != 1 {
			t.Fatalf("cursor traversal returned the personal folder %d times, want once", found)
		}
	}
}
