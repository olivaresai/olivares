// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// The history a terminal keeps across an engine restart (S29b) is its person's
// alone, at rest and in the API: the file is 0600, and the person who started it, once their
// folder right is removed, is refused it like a live terminal (TestTerminalAPIRevokedFolderRightEndsShell).
// The restart itself, another person and the close are held by the tests beside it
// (TestTerminalAPIHistorySurvivesARestart, TestTerminalAPIRestoredHistoryIsHiddenFromAnotherPerson,
// TestTerminalAPICloseRemovesTheHistory).
func TestTerminalAPIRestoredHistoryIsPrivateAtRestAndGoneWithTheFolderRight(t *testing.T) {
	root := t.TempDir()
	a := newTerminalAPI(t, WithTerminalHistoryRoot(root))
	id := a.startTyped(t)
	a.restart(t)

	file := filepath.Join(root, a.tenant.String(), id)
	info, err := os.Stat(file)
	if err != nil {
		t.Fatalf("history at rest after a restart: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("history at rest has mode %o, want 0600: only the engine user reads it", perm)
	}

	restored := a.h.m.terminals.get(id)
	if restored == nil || !restored.restored {
		t.Fatalf("terminal %s was not restored from its history", id)
	}
	user, ok := strings.CutPrefix(restored.who.Actor, "user:")
	if !ok {
		t.Fatalf("restored terminal belongs to %q, want a person", restored.who.Actor)
	}
	uid, err := model.ParseID(user)
	if err != nil {
		t.Fatal(err)
	}
	folder := a.h.do(http.MethodGet, "/v1/m/sessions/workspaces/"+a.ref, a.admin, tenantHdr(a.tenant))
	resourceID, _ := folder.body["resource_id"].(string)
	if folder.code != http.StatusOK || resourceID == "" {
		t.Fatalf("get folder = %d %s", folder.code, folder.raw)
	}
	// The same person, whose folder right is now refused.
	mc := api.ModuleContext{
		Tenant:    a.tenant,
		Principal: auth.Principal{Kind: auth.KindUser, UserID: uid, CredID: model.NewID(), AAL: 3},
		Resource:  auth.ResourceAttrs{Kind: "resource", ID: resourceID},
		Admission: func(context.Context, auth.Request) bool { return false },
	}
	req := httptest.NewRequest(http.MethodGet, "/?from=0", nil)
	rc := chi.NewRouteContext()
	rc.URLParams.Add("ref", a.ref)
	rc.URLParams.Add("tid", id)
	ctx, cancel := context.WithTimeout(context.WithValue(req.Context(), chi.RouteCtxKey, rc), time.Second)
	defer cancel()
	rec := httptest.NewRecorder()
	a.h.m.handleTerminalStream(rec, req.WithContext(ctx), mc)
	if rec.Code != http.StatusForbidden && rec.Code != http.StatusNotFound {
		t.Fatalf("history stream for a person whose folder right was removed = %d %s, want it refused", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); strings.Contains(body, "event: out") || strings.Contains(body, "kept-42") {
		t.Fatalf("the refused stream carried the history: %q", body)
	}
}
