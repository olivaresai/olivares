// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// folderSession is a session of a person in a registered folder, on an engine composed as
// the server composes it, with a stub of the tool.
type folderSession struct {
	departmentEngine
	folder  map[string]any
	profile string
	person  model.ID
	token   string
	run     string
}

// newFolderSession prepares the folder and the person; before, when set, gives the person
// what they need there.
func newFolderSession(t *testing.T, before func(folderSession)) folderSession {
	t.Helper()
	d := newDepartmentEngine(t)
	f := folderSession{departmentEngine: d}
	f.folder = d.s.do("POST", "/v1/m/sessions/workspaces", map[string]any{"root_path": d.s.folder, "name": "accounting"}, http.StatusCreated)
	f.profile = d.sharedProfile(d.s.home, "shared")
	f.person = d.user("elena@folder-rights.test")
	f.token = d.login("elena@folder-rights.test")
	if before != nil {
		before(f)
	}
	code, body, raw := d.as(f.token, "POST", "/v1/m/sessions/runs", map[string]any{
		"transport": "stream-json", "permission_mode": "default", "isolation": "native",
		"provider_profile_ref": f.profile, "workspace_ref": f.folder["workspace_ref"],
	})
	if code != http.StatusCreated {
		t.Fatalf("start = %d %s", code, raw)
	}
	f.run = body["run_ref"].(string)
	// The periodic check would find the lost folder too. It asks the owner's account first, and
	// an account it cannot read leaves the rest unasked, so a stop seen here is the act's own.
	d.s.eng.sessionsMod.SetSessionAccessCheck(func(context.Context, model.TenantID, string) (auth.SessionScope, string, error) {
		return auth.SessionScope{}, "", errors.New("not asked in this test")
	})
	return f
}

// stops fails unless the session is stopped soon after the act before the call, for its folder.
func (f folderSession) stops(what string) {
	f.t.Helper()
	const bound = 10 * time.Second
	began := time.Now()
	for state := ""; ; time.Sleep(20 * time.Millisecond) {
		code, run, raw := f.as(f.token, "GET", "/v1/m/sessions/runs/"+f.run, nil)
		if code != http.StatusOK {
			f.t.Fatalf("%s: read the session = %d %s", what, code, raw)
		}
		if state, _ = run["state"].(string); state == "stopped" {
			break
		}
		if time.Since(began) > bound {
			f.t.Fatalf("%s: the session is %q %s later, want it stopped", what, state, bound)
		}
	}
	f.t.Logf("measured: %s: the session was stopped %s after the act answered", what, time.Since(began).Round(time.Millisecond))
	code, _, raw := f.as(f.token, "POST", "/v1/m/sessions/runs/"+f.run+"/input", map[string]any{"text": "go on"})
	if code == http.StatusAccepted {
		f.t.Errorf("%s: input = %d %s, want it refused", what, code, raw)
	}
}

// says fails unless the stopped session tells its person that it lost its folder.
func (f folderSession) says(what string) {
	f.t.Helper()
	_, _, events := f.as(f.token, "GET", "/v1/m/sessions/runs/"+f.run+"/events", nil)
	if !strings.Contains(events, "its folder") {
		f.t.Errorf("%s: the session does not say it lost its folder: %s", what, events)
	}
}

// role gives the person role in the organization, as an administrator does on People.
func (f folderSession) role(role string) {
	f.t.Helper()
	f.s.do("POST", "/v1/memberships", map[string]any{"user_id": f.person.String(), "tenant": f.s.tenant, "role": role}, http.StatusCreated)
}

// The server, as it is composed, stops a person's session when their role no longer changes
// the folder the session works in: the store tells the sessions of the change.
func TestTheServerStopsTheSessionOfAPersonWhoseRoleLostTheFolder(t *testing.T) {
	f := newFolderSession(t, nil)
	f.role(auth.RoleViewer)
	f.stops("a role that only reads")
	f.role(auth.RoleEditor) // a viewer reads no session's history
	f.says("a role that only reads")
}

// The removal of a person takes their folders by the same commit, and the store tells the
// sessions of it at once, before the periodic check asks about the person. Their session says
// that their access ended, and its audit keeps that cause.
func TestTheServerEndsTheSessionOfARemovedPersonForTheirAccess(t *testing.T) {
	f := newFolderSession(t, nil)
	f.s.eng.sessionsMod.SetSessionAccessCheck(f.s.eng.hookCredentials().CheckOwnerAccess)
	person, err := f.s.eng.authr.Authenticate(t.Context(), f.token)
	if err != nil {
		t.Fatal(err)
	}
	if person.DisplayName == "" { // the session then names them by their account
		person.DisplayName = person.UserID.String()
	}

	f.s.do("DELETE", "/v1/members/"+f.person.String(), nil, http.StatusNoContent)

	const bound = 10 * time.Second
	detail := ""
	for deadline := time.Now().Add(bound); detail == ""; time.Sleep(20 * time.Millisecond) {
		for _, event := range storedRunEvents(t, f.s.eng.store, f.tenant, f.run) {
			if event.String("event") == "stopped" {
				detail = event.String("detail")
			}
		}
		if detail == "" && time.Now().After(deadline) {
			t.Fatalf("the session of a removed person is not stopped %s later", bound)
		}
	}
	if want := "Access ended for " + person.DisplayName; detail != want {
		t.Errorf("the session ended with %q, want %q", detail, want)
	}
	assertOwnerEndedAudit(t, f.s.eng.store, f.tenant, f.run, person)
}
