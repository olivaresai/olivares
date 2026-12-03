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

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/store"
)

// «A new folder for this session» is what happens: a session started with new_folder
// works in a new, empty folder of its own under the node's session root, never in the
// person's «My files», and two such sessions never share one. A session that names no
// folder still starts in «My files».
func TestRunNewFolderIsASessionsOwn(t *testing.T) {
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	files := filepath.Join(t.TempDir(), "files")
	if err := f.m.UsePersonalFilesRoot(files); err != nil {
		t.Fatal(err)
	}
	sessionRoot := filepath.Join(t.TempDir(), "session-workspaces")
	if err := f.m.UseSessionWorkspaceRoot(sessionRoot); err != nil {
		t.Fatal(err)
	}
	WithRunner(&fakeRunner{initSID: "new-folder"})(f.m)
	WithCredentialSource(staticCred())(f.m)
	admin := f.adminLogin()
	tenant := f.createOrg(admin, "larkspur-freight")
	noah := f.member(t, admin, tenant, "noah.bennett@larkspur.example", "")
	profile := ensureRuntimeTestProfileRef(t, f.m, tenant)
	// An organization profile reaches the people it is assigned to: Noah is one.
	f.m.rt.ProfileAccess = toolForPeople(t, f.harness, tenant, "claude", noah).withProfiles(profile)
	launch := func(extra map[string]any) resp {
		t.Helper()
		body := map[string]any{
			"provider_profile_ref": profile, "transport": "stream-json",
			"permission_mode": "default", "isolation": "native",
		}
		for k, v := range extra {
			body[k] = v
		}
		return f.doJSON(http.MethodPost, "/v1/m/sessions/runs", noah, body, tenantHdr(tenant))
	}
	pathOf := func(r resp) string {
		t.Helper()
		if r.code != http.StatusCreated {
			t.Fatalf("launch = %d %s", r.code, r.raw)
		}
		p, _ := r.body["workspace_path"].(string)
		return p
	}

	if mine := pathOf(launch(nil)); !strings.HasPrefix(mine, files) {
		t.Errorf("a session that names no folder works in %q, want the person's «My files» under %s", mine, files)
	}
	first := pathOf(launch(map[string]any{"new_folder": true}))
	second := pathOf(launch(map[string]any{"new_folder": true}))
	for _, p := range []string{first, second} {
		if strings.HasPrefix(p, files) || !strings.HasPrefix(p, sessionRoot) {
			t.Errorf("a new folder for this session is %q, want a folder of its own under %s", p, sessionRoot)
			continue
		}
		entries, err := os.ReadDir(p)
		if err != nil || len(entries) != 0 {
			t.Errorf("the session's new folder %q = %v entries, %v; want an empty folder", p, len(entries), err)
		}
	}
	if first == second {
		t.Errorf("two sessions with a new folder share %q", first)
	}
	// A new folder and a named one are two answers to one question.
	if r := launch(map[string]any{"new_folder": true, "workspace_ref": "ws_any"}); r.code != http.StatusBadRequest {
		t.Errorf("new_folder with a workspace_ref = %d %s, want 400", r.code, r.raw)
	}
}
