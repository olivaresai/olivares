// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
)

// asSession runs one console route as the principal a session's credential resolves to, as the
// session tools run theirs (api.Server.ServeSession).
func (r *agentBoundRig) asSession(bearer, method, path string, body any) (int, string) {
	r.t.Helper()
	launcher, err := r.eng.sessionHooks.AuthenticateLauncher(r.t.Context(), bearer)
	if err != nil {
		r.t.Fatalf("the session's credential: %v", err)
	}
	payload, err := json.Marshal(body)
	if err != nil {
		r.t.Fatal(err)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.eng.api.ServeSession(w, req, launcher)
	return w.Code, w.Body.String()
}

// addFolder registers a folder of the organization as the person.
func (r *agentBoundRig) addFolder(name, root string) string {
	r.t.Helper()
	code, folder, raw := r.console(r.owner, r.tenantID, http.MethodPost, "/v1/m/sessions/workspaces", map[string]any{"name": name, "root_path": root})
	ref, _ := folder["workspace_ref"].(string)
	if code != http.StatusCreated || ref == "" {
		r.t.Fatalf("the person adding %s = %d %s", name, code, raw)
	}
	return ref
}

// Which folders the organization has, and on what terms, is a person's to decide. A session
// holds its person's rights in the routes it reaches, here the organization's owner's, and is
// still refused every change of the registry: adding a folder, changing one, removing one, the
// same for a network folder, a folder's setup command and wiki, and the organization's rules for
// folders. The person's own changes go on as before.
func TestASessionNeverChangesTheFolderRegistry(t *testing.T) {
	withoutEditionRouteGate(t) // network folders are Olivares AI Engineer's
	r := newAgentBoundRig(t)
	bearer := r.bearer(r.launch("default"))
	outside, other := t.TempDir(), r.addFolder("Other", t.TempDir())
	const folders, networkFolders = "/v1/m/sessions/workspaces", "/v1/m/sessions/network-folders"
	const personalFolders = "/v1/m/sessions/personal-folders-settings"
	share := map[string]any{"name": "exports", "source": "nas.example.test:/srv/exports", "host_already_mounted": true}
	if code, _, raw := r.console(r.owner, r.tenantID, http.MethodPost, networkFolders, share); code != http.StatusCreated {
		t.Fatalf("the person adding a network folder = %d %s", code, raw)
	}
	registry := func() string {
		t.Helper()
		var all strings.Builder
		for _, path := range []string{folders, folders + "/" + other, networkFolders, personalFolders} {
			code, _, raw := r.console(r.owner, r.tenantID, http.MethodGet, path, nil)
			if code != http.StatusOK {
				t.Fatalf("the person reading %s = %d %s", path, code, raw)
			}
			all.WriteString(raw)
		}
		return all.String()
	}
	// A command the person set waits for a person's approval, never a session's.
	if code, _, raw := r.console(r.owner, r.tenantID, http.MethodPut, folders+"/"+other+"/setup-command", map[string]any{"command": "make setup"}); code != http.StatusOK {
		t.Fatalf("the person setting a setup command = %d %s", code, raw)
	}
	before := registry()

	refused := func(what string, code int, raw string) {
		t.Helper()
		if code != http.StatusForbidden || !strings.Contains(raw, "a person adds, changes and removes folders") {
			t.Errorf("a session %s = %d %s; want 403 saying who does it", what, code, raw)
		}
	}
	code, _, raw := r.call(r.h, bearer, "olivares_folder_add", map[string]any{"name": "keys", "root_path": outside})
	refused("adding a folder with its tool", code, raw)
	for _, change := range []struct {
		what, method, path string
		body               any
	}{
		{"adding a folder", http.MethodPost, folders, map[string]any{"name": "keys", "root_path": outside}},
		{"giving a folder another host folder to read", http.MethodPatch, folders + "/" + other, map[string]any{"read_only_folders": []string{outside}}},
		{"letting its own folder's sessions do anything", http.MethodPatch, folders + "/" + r.folder, map[string]any{"default_permission": "full"}},
		{"removing a folder", http.MethodDelete, folders + "/" + other, nil},
		{"adding a network folder", http.MethodPost, networkFolders, map[string]any{"name": "more", "source": "nas.example.test:/srv/more", "host_already_mounted": true}},
		{"removing a network folder", http.MethodDelete, networkFolders + "/exports", nil},
		{"setting its own folder's setup command", http.MethodPut, folders + "/" + r.folder + "/setup-command", map[string]any{"command": "true"}},
		{"approving a folder's setup command", http.MethodPost, folders + "/" + other + "/setup-command/approve", map[string]any{"sha256": hexSHA("make setup")}},
		{"making a folder a wiki", http.MethodPost, folders + "/" + other + "/wiki", map[string]any{}},
		{"ending personal folders", http.MethodPut, personalFolders, map[string]any{"enabled": false}},
	} {
		code, raw := r.asSession(bearer, change.method, change.path, change.body)
		refused(change.what, code, raw)
	}
	if after := registry(); after != before {
		t.Errorf("the refused changes left the folders\n%s\nwant\n%s", after, before)
	}

	// The person the session runs for changes them as before.
	if code, _, raw := r.console(r.owner, r.tenantID, http.MethodPatch, folders+"/"+other, map[string]any{"read_only_folders": []string{outside}}); code != http.StatusOK {
		t.Errorf("the person changing a folder = %d %s", code, raw)
	}
	if code, _, raw := r.console(r.owner, r.tenantID, http.MethodPost, folders+"/"+other+"/setup-command/approve", map[string]any{"sha256": hexSHA("make setup")}); code != http.StatusOK {
		t.Errorf("the person approving a setup command = %d %s", code, raw)
	}
	if code, _, raw := r.console(r.owner, r.tenantID, http.MethodPut, personalFolders, map[string]any{"enabled": false}); code != http.StatusOK {
		t.Errorf("the person ending personal folders = %d %s", code, raw)
	}
	if code, _, raw := r.console(r.owner, r.tenantID, http.MethodDelete, folders+"/"+other, nil); code != http.StatusOK {
		t.Errorf("the person removing a folder = %d %s", code, raw)
	}
	if code, _, raw := r.console(r.owner, r.tenantID, http.MethodDelete, networkFolders+"/exports", nil); code != http.StatusOK {
		t.Errorf("the person removing a network folder = %d %s", code, raw)
	}
}

// What the organization closed is a person's to open: a session of its owner is refused every
// lift, while the owner is told there is nothing to lift here.
func TestASessionLiftsNoStoredRestriction(t *testing.T) {
	r := newAgentBoundRig(t)
	bearer := r.bearer(r.launch("default"))
	for _, restriction := range []string{"folders", "providers", auth.ControlRecording, auth.ControlToolPins} {
		path := "/v1/m/sessions/restrictions/" + restriction + "/lift"
		if code, raw := r.asSession(bearer, http.MethodPost, path, map[string]any{"confirm": true}); code != http.StatusForbidden || !strings.Contains(raw, "lifts a stored restriction") {
			t.Errorf("a session lifting %s = %d %s; want 403 saying who does it", restriction, code, raw)
		}
		if code, _, raw := r.console(r.owner, r.tenantID, http.MethodPost, path, map[string]any{"confirm": true}); code != http.StatusConflict {
			t.Errorf("its person lifting %s = %d %s; want 409, nothing to lift", restriction, code, raw)
		}
	}
}
