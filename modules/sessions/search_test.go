// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// storeReadingAdmission answers as the scoped engine does for a person of a department: it
// reads the store before it decides. Asked from inside a view of a store of one connection
// it waits for its own caller, and with it every other request of the server.
func storeReadingAdmission(t *testing.T, f *moveFixture, asked *int) func(context.Context, auth.Request) bool {
	return func(ctx context.Context, _ auth.Request) bool {
		*asked++
		if err := f.h.st.View(ctx, f.tenant, func(store.Scope) error { return nil }); err != nil {
			t.Errorf("the admission seam could not read the store: %v", err)
		}
		return false
	}
}

// A search by a person of a department asks who may be read before it opens the store.
func TestSearchAsksWhoIsReadBeforeItOpensTheStore(t *testing.T) {
	f := messagesFixture(t, messagesTranscript)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	asked := 0
	if _, err := f.m.searchRuns(ctx, api.ModuleContext{
		Tenant: f.tenant, Data: api.NewScopedData(f.h.st, f.tenant),
		Principal: auth.Principal{Kind: auth.KindUser, UserID: model.NewID()},
		Admission: storeReadingAdmission(t, f, &asked),
	}, "separate", 10); err != nil {
		t.Fatalf("the search waited for itself: %v", err)
	}
	if asked == 0 {
		t.Fatal("the search never asked the admission seam: this test proves nothing")
	}
}

// The console's one search box (GET /v1/search) finds a session by its name and by the
// title cut from its first message, and opens it by its address. Sessions used to
// register no search kind, so every query answered nothing. The title is matched only
// for a caller who may read the conversation it was cut from, as a read of the run shows
// it only to them.
func TestSearchFindsASessionByItsNameAndItsTitle(t *testing.T) {
	f := messagesFixture(t, titleTranscript)
	run := "/v1/m/sessions/runs/" + f.runRef
	if r := f.h.doJSON("PUT", run+"/name", f.admin, map[string]any{"name": "dbg-console-1"}, f.hdr); r.code != http.StatusOK {
		t.Fatalf("rename = %d %s", r.code, r.raw)
	}
	search := func(token, q string) []map[string]any {
		t.Helper()
		r := f.h.do("GET", "/v1/search?q="+url.QueryEscape(q), token, f.hdr)
		if r.code != http.StatusOK {
			t.Fatalf("search %q = %d %s", q, r.code, r.raw)
		}
		var hits []map[string]any
		list, _ := r.body["results"].([]any)
		for _, item := range list {
			if hit, _ := item.(map[string]any); hit["kind"] == "sessions.run" {
				hits = append(hits, hit)
			}
		}
		return hits
	}
	byName := search(f.admin, "DBG-console")
	if len(byName) != 1 || byName[0]["id"] != "run:"+f.runRef || byName[0]["name"] != "dbg-console-1" {
		t.Fatalf("search by name = %v, want the session as run:%s named dbg-console-1", byName, f.runRef)
	}
	if hits := search(f.admin, "authentication"); len(hits) != 1 {
		t.Fatalf("search by message text before a title exists = %v, want the session", hits)
	}
	if r := f.h.doJSON("POST", run+"/title", f.admin, map[string]any{}, f.hdr); r.code != http.StatusOK {
		t.Fatalf("title = %d %s", r.code, r.raw)
	}
	if hits := search(f.admin, "authentication"); len(hits) != 1 || hits[0]["id"] != "run:"+f.runRef {
		t.Fatalf("search by a word of its title = %v, want the session", hits)
	}
	viewer := f.h.viewerToken(f.admin, f.tenant, "v@search.io")
	if hits := search(viewer, "authentication"); len(hits) != 0 {
		t.Fatalf("a viewer who may not read the conversation found it by its title: %v", hits)
	}
	// Another person's session is not found by its name either: the search lists the runs
	// the caller may list.
	if hits := search(viewer, "dbg-console"); len(hits) != 0 {
		t.Fatalf("a viewer found another person's session by its name: %v", hits)
	}
}

func TestSearchFindsReplyTextOnlyForConversationReaders(t *testing.T) {
	f := messagesFixture(t, messagesTranscript)
	for _, tc := range []struct {
		token, query string
		want         int
	}{
		{f.admin, "separate down migration", 1},
		{f.admin, "SEPARATE DOWN MIGRATION", 1},
		{f.admin, "phrase that never occurred", 0},
		{f.h.viewerToken(f.admin, f.tenant, "reply-viewer@search.io"), "separate down migration", 0},
	} {
		r := f.h.do("GET", "/v1/search?q="+url.QueryEscape(tc.query), tc.token, f.hdr)
		if r.code != http.StatusOK {
			t.Fatalf("search = %d %s", r.code, r.raw)
		}
		count := 0
		for _, item := range r.body["results"].([]any) {
			hit := item.(map[string]any)
			if hit["kind"] == "sessions.run" {
				count++
				if hit["id"] != "run:"+f.runRef {
					t.Fatalf("wrong session: %v", hit)
				}
			}
		}
		if count != tc.want {
			t.Fatalf("reply search count = %d, want %d", count, tc.want)
		}
	}
}

func TestSearchWithholdsSecretBearingReplyAndAuditsConversationRead(t *testing.T) {
	f := messagesFixture(t, messagesTranscript)
	r := f.h.do("GET", "/v1/search?q=separate", f.admin, f.hdr)
	if r.code != http.StatusOK || countAudit(t, f, "sessions.run.messages") != 1 {
		t.Fatalf("conversation search was not recorded: %d", r.code)
	}
	setRunColumn(t, f, colRunGitRead, "binding:owner/name")
	r = f.h.do("GET", "/v1/search?q=separate", f.admin, f.hdr)
	if r.code != http.StatusOK {
		t.Fatalf("search status = %d", r.code)
	}
	for _, item := range r.body["results"].([]any) {
		if item.(map[string]any)["kind"] == "sessions.run" {
			t.Fatal("search disclosed a secret-bearing transcript")
		}
	}
}

func TestSearchRequiresOutputPermissionEvenForOwnRun(t *testing.T) {
	f := messagesFixture(t, messagesTranscript)
	viewer := f.h.viewerToken(f.admin, f.tenant, "own-reply-viewer@search.io")
	launchedBy(t, f.h, f.tenant, viewer, f.runRef)
	if r := f.h.do("GET", "/v1/m/sessions/runs/"+f.runRef, viewer, f.hdr); r.code != http.StatusOK {
		t.Fatalf("own run should be readable: %d", r.code)
	}
	r := f.h.do("GET", "/v1/search?q=separate", viewer, f.hdr)
	if r.code != http.StatusOK {
		t.Fatalf("search status = %d", r.code)
	}
	for _, item := range r.body["results"].([]any) {
		if item.(map[string]any)["kind"] == "sessions.run" {
			t.Fatal("run ownership disclosed reply text without output permission")
		}
	}
	if countAudit(t, f, "sessions.run.messages") != 0 {
		t.Fatal("a refused conversation must not be read")
	}
}

// Another person's session is not opened for a Community administrator, so a word of its
// replies finds nothing for them and nothing of it is read on their behalf.
func TestSearchKeepsAnotherPersonsRepliesFromAnAdministrator(t *testing.T) {
	f := messagesFixture(t, messagesTranscript)
	// A role a Community server gives (the member role needs its edition's gate).
	member := f.h.userToken(f.admin, f.tenant, "reply-member@search.io", auth.RoleEditor)
	launchedBy(t, f.h, f.tenant, member, f.runRef)
	if r := f.h.do("GET", "/v1/m/sessions/runs/"+f.runRef+"/messages", f.admin, f.hdr); r.code != http.StatusNotFound {
		t.Fatalf("an administrator opened another person's conversation: %d", r.code)
	}
	r := f.h.do("GET", "/v1/search?q=separate", f.admin, f.hdr)
	if r.code != http.StatusOK {
		t.Fatalf("search status = %d", r.code)
	}
	for _, item := range r.body["results"].([]any) {
		if item.(map[string]any)["kind"] == "sessions.run" {
			t.Fatal("search found another person's session by its replies")
		}
	}
	if countAudit(t, f, "sessions.run.messages") != 0 {
		t.Fatal("search read another person's conversation")
	}
}

// Opening a session asks whether an administrator reaches it on the run itself, in its
// own workspace (refuseUnreachedRun on the route's resource). The reply search asks the
// same question: an administrator refused there does not have the transcript read for
// them, even when the workspace-less question of the list would admit them.
func TestSearchAsksTheRunsOwnWorkspaceBeforeReadingItsReplies(t *testing.T) {
	f := messagesFixture(t, messagesTranscript)
	setRunColumn(t, f, colRunLauncherUserID, "")
	setRunColumn(t, f, colRunAuthzWorkspaceID, model.NewID().String())
	admin := func(inRunWorkspace bool) api.ModuleContext {
		return api.ModuleContext{
			Tenant: f.tenant, Data: api.NewScopedData(f.h.st, f.tenant),
			Principal: auth.Principal{Kind: auth.KindUser, UserID: model.NewID()},
			Admission: func(_ context.Context, req auth.Request) bool {
				if req.Permission == permRunAdmin && !req.Resource.WorkspaceID.IsZero() {
					return inRunWorkspace
				}
				return true
			},
		}
	}
	// The decision the search asks before it reads a transcript: the run's own workspace.
	rec, err := f.m.loadRun(context.Background(), f.tenant, f.runRef)
	if err != nil {
		t.Fatal(err)
	}
	if f.m.opensConversation(context.Background(), admin(false), rec) {
		t.Fatal("an administrator refused on the run's own workspace opens its conversation")
	}
	if !f.m.opensConversation(context.Background(), admin(true), rec) {
		t.Fatal("an administrator admitted on the run's own workspace does not open its conversation")
	}
	// And the search honors it: the refused administrator gets no hit and reads nothing.
	hits, err := f.m.searchRuns(context.Background(), admin(false), "separate down migration", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 0 || countAudit(t, f, "sessions.run.messages") != 0 {
		t.Fatalf("an administrator refused on the run read its replies: %d hits", len(hits))
	}
}

// A transcript its reader cannot read (here a session from before profiles, which the
// messages route answers 409) matches nothing; it never fails the whole sessions search.
func TestSearchSkipsAnUnreadableTranscript(t *testing.T) {
	f := messagesFixture(t, messagesTranscript)
	setRunColumn(t, f, colRunProfileID, "")
	r := f.h.do("GET", "/v1/search?q=separate", f.admin, f.hdr)
	if r.code != http.StatusOK {
		t.Fatalf("search status = %d", r.code)
	}
	kinds, _ := r.body["degraded_kinds"].([]any)
	for _, kind := range kinds {
		if kind == "sessions.run" {
			t.Fatalf("one unreadable transcript degraded the sessions search: %v", kinds)
		}
	}
}
