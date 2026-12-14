// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/json"
	"net/http"
	"testing"
)

// What the folder list shows opens: the «My files» of a person who left is listed to an
// administrator of folders to manage (hand it over or deregister it), and its single read
// answers it as the list does, saying its owner left. Its files stay its owner's (404), and
// a person who still works in the organization keeps their home to themselves.
func TestTheHomeOfAPersonWhoLeftOpensAsItIsListed(t *testing.T) {
	fx := newFolderAccessFixture(t)
	fx.remove(t, "olivia")
	ref := fx.homes["olivia"]

	row := byRef(fx.list(t, "emma", "limit=50"))[ref]
	if row == nil || row["access"] != folderAccessManage || row["owner_left"] != true {
		t.Fatalf("emma's list: the home of Olivia, who left = %v, want access=manage owner_left=true", row)
	}
	got := fx.do(http.MethodGet, "/v1/m/sessions/workspaces/"+ref, fx.tokens["emma"], tenantHdr(fx.tenant))
	if got.code != http.StatusOK {
		t.Fatalf("emma reads the home of Olivia, who left = %d %s, want 200 as it is listed", got.code, got.raw)
	}
	var one map[string]any
	if err := json.Unmarshal([]byte(got.raw), &one); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"workspace_ref", "access", "owner_left", "owner_name", "personal_kind", "root_path"} {
		if one[field] != row[field] {
			t.Errorf("the single read's %s = %v, the list's = %v", field, one[field], row[field])
		}
	}
	if got := fx.do(http.MethodGet, "/v1/m/sessions/workspaces/"+ref+"/files", fx.tokens["emma"], tenantHdr(fx.tenant)); got.code != http.StatusNotFound {
		t.Errorf("emma reads the files of Olivia, who left = %d, want 404: they stay hers", got.code)
	}
	// Liam administers no folder: the home is not his to read.
	if got := fx.do(http.MethodGet, "/v1/m/sessions/workspaces/"+ref, fx.tokens["liam"], tenantHdr(fx.tenant)); got.code != http.StatusNotFound {
		t.Errorf("liam, an editor, reads the home of Olivia, who left = %d %s, want 404", got.code, got.raw)
	}
	// A person who still works in the organization keeps their home to themselves.
	if got := fx.do(http.MethodGet, "/v1/m/sessions/workspaces/"+fx.homes["liam"], fx.tokens["emma"], tenantHdr(fx.tenant)); got.code != http.StatusNotFound {
		t.Errorf("emma reads the home of liam, who works here = %d %s, want 404", got.code, got.raw)
	}
	// Her own home reads as before, with no owner_left.
	if got := fx.do(http.MethodGet, "/v1/m/sessions/workspaces/"+fx.homes["emma"], fx.tokens["emma"], tenantHdr(fx.tenant)); got.code != http.StatusOK || json.Valid([]byte(got.raw)) && containsKey(got.raw, "owner_left") {
		t.Errorf("emma reads her own home = %d %s", got.code, got.raw)
	}
}

func containsKey(raw, key string) bool {
	var m map[string]any
	if json.Unmarshal([]byte(raw), &m) != nil {
		return false
	}
	_, ok := m[key]
	return ok
}
