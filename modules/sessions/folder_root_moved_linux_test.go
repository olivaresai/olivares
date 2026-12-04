// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// A folder is stored by its real path when it is registered. Once that path passes through a
// link, it no longer names the folder that was registered: every use and every grant is
// refused (409, with a sentence for the administrator and a ledger entry, one per folder an
// hour), wherever the link leads. The first two tests are the probes of an independent re-review, with no race: the root is replaced and the folder is asked.

const (
	rootMovedSentence = "registers the folder again"
	rootMovedAction   = "sessions.workspace.use-refused"
)

// swapRootFor replaces the folder root at real by a link to target and returns what puts
// the folder back.
func swapRootFor(t *testing.T, real, target string) func() {
	t.Helper()
	if err := os.Rename(real, real+".real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, real); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := os.Remove(real); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(real+".real", real); err != nil {
			t.Fatal(err)
		}
	}
}

// A root replaced by a link to another person's "My files" in the same organization, to the
// organisation's whole "My files" area, to a person of another organization, and to a
// directory outside every protected path: none is listed, read or granted.
func TestARootReplacedByALinkToAnotherPersonsMyFilesIsRefused(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(parent, "data")
	home := filepath.Join(data, "workspaces")
	b := filepath.Join(home, "b")
	outside := filepath.Join(parent, "outside")
	for _, dir := range []string{b, outside} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for file, text := range map[string]string{filepath.Join(outside, "note.txt"): "outside-note", filepath.Join(b, "own.txt"): "b-own"} {
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m := New(WithConfinement([]string{data}, false), WithFolderHome(home))
	if err := m.UsePersonalFilesRoot(filepath.Join(data, "files")); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "moved")
	other := h.createOrg(admin, "moved-other")
	hdr := tenantHdr(tenant)
	ana := auth.Principal{Kind: auth.KindUser, UserID: model.NewID()}
	mine := func(org model.TenantID) string {
		t.Helper()
		ref, err := m.ensurePersonalFolder(context.Background(), org, ana)
		if err != nil || ref == "" {
			t.Fatalf("Ana's My files in %s: ref=%q err=%v", org, ref, err)
		}
		dir := filepath.Join(personalTenantDir(filepath.Join(data, "files"), org), ana.UserID.String())
		if err := os.WriteFile(filepath.Join(dir, "diary.txt"), []byte("ana-diary"), 0o600); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	anaDir, anaOtherOrg := mine(tenant), mine(other)
	created := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": b, "name": "b"}, hdr)
	ref, _ := created.body["workspace_ref"].(string)
	resource, _ := created.body["resource_id"].(string)
	if created.code != http.StatusCreated || ref == "" || resource == "" {
		t.Fatalf("register = %d %s", created.code, created.raw)
	}
	base := "/v1/m/sessions/workspaces/" + ref
	if r := h.do(http.MethodGet, base+"/files/raw?path=own.txt", admin, hdr); r.code != http.StatusOK || !strings.Contains(r.raw, "b-own") {
		t.Fatalf("folder b before its root is replaced = %d %s, want its own file", r.code, r.raw)
	}
	for _, c := range []struct{ what, target, file, secret string }{
		{"another person's My files, same organization", anaDir, "diary.txt", "ana-diary"},
		{"the organisation's whole My files area", filepath.Dir(anaDir), ana.UserID.String() + "/diary.txt", "ana-diary"},
		{"a person's My files in another organization", anaOtherOrg, "diary.txt", "ana-diary"},
		{"a directory outside every protected path", outside, "note.txt", "outside-note"},
	} {
		t.Run(c.what, func(t *testing.T) {
			restore := swapRootFor(t, b, c.target)
			listed := h.do(http.MethodGet, base+"/files?path=", admin, hdr)
			read := h.do(http.MethodGet, base+"/files/raw?path="+c.file, admin, hdr)
			refusal, gerr := m.FolderGrantRefusal(context.Background(), tenant, resource)
			restore()
			for call, r := range map[string]resp{"list": listed, "read": read} {
				if r.code != http.StatusConflict || !strings.Contains(r.raw, rootMovedSentence) || strings.Contains(r.raw, c.secret) {
					t.Errorf("%s of folder b, its root replaced by a link to %s = %d %.200s, want 409 telling the administrator to register the folder again", call, c.what, r.code, r.raw)
				}
				if strings.Contains(r.raw, c.target) {
					t.Errorf("the %s refusal names where the link leads: %s", call, r.raw)
				}
			}
			if gerr != nil || !strings.Contains(refusal, rootMovedSentence) {
				t.Errorf("the grant check on folder b, its root replaced by a link to %s = %q, %v; want the same refusal", c.what, refusal, gerr)
			}
		})
	}
	// Twelve refusals of one folder within the hour: one ledger entry, naming the folder.
	if after := acctAuditsOf(t, m, tenant, rootMovedAction); len(after) != 1 || !strings.Contains(fmt.Sprint(after), ref) {
		t.Errorf("ledger entries %s = %d, want one for the folder's refusals within the hour, naming it: %v", rootMovedAction, len(after), after)
	}
	// Put back, the folder is the one that was registered again, and it is used.
	if r := h.do(http.MethodGet, base+"/files/raw?path=own.txt", admin, hdr); r.code != http.StatusOK || !strings.Contains(r.raw, "b-own") {
		t.Errorf("folder b with its root put back = %d %s, want its own file", r.code, r.raw)
	}
	if refusal, gerr := m.FolderGrantRefusal(context.Background(), tenant, resource); refusal != "" || gerr != nil {
		t.Errorf("the grant check on folder b with its root put back = %q, %v; want none", refusal, gerr)
	}
}

// Across organizations: organization A's folder, its root replaced by a link to organization
// B's folder under the same folder home. A's file routes and A's terminal reach nothing of B.
func TestARootReplacedByALinkToAnotherOrganisationsFolderIsRefused(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(parent, "data")
	home := filepath.Join(data, "workspaces")
	b := filepath.Join(home, "teamA", "b")
	other := filepath.Join(home, "org-b-project")
	for _, dir := range []string{b, other} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(other, "plan.txt"), []byte("org-b-plan"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := New(WithConfinement([]string{data}, false), WithFolderHome(home))
	m.UseAccountsRoot(filepath.Join(data, "accounts"))
	h := newHarness(t, m)
	admin := h.adminLogin()
	orgA, orgB := h.createOrg(admin, "moved-a"), h.createOrg(admin, "moved-b")
	theirs := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": other, "name": "org-b-project"}, tenantHdr(orgB))
	theirRef, _ := theirs.body["workspace_ref"].(string)
	if theirs.code != http.StatusCreated || theirRef == "" {
		t.Fatalf("register organization B's folder = %d %s", theirs.code, theirs.raw)
	}
	created := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": b, "name": "b"}, tenantHdr(orgA))
	ref, _ := created.body["workspace_ref"].(string)
	if created.code != http.StatusCreated || ref == "" {
		t.Fatalf("register = %d %s", created.code, created.raw)
	}
	swapRootFor(t, b, other)

	base := "/v1/m/sessions/workspaces/" + ref
	listed := h.do(http.MethodGet, base+"/files?path=", admin, tenantHdr(orgA))
	read := h.do(http.MethodGet, base+"/files/raw?path=plan.txt", admin, tenantHdr(orgA))
	for call, r := range map[string]resp{"list": listed, "read": read} {
		if r.code != http.StatusConflict || !strings.Contains(r.raw, rootMovedSentence) || strings.Contains(r.raw, "plan.txt") || strings.Contains(r.raw, "org-b-plan") {
			t.Errorf("%s of organization A's folder b, its root a link to organization B's folder = %d %.200s, want 409 telling the administrator to register the folder again", call, r.code, r.raw)
		}
	}
	if entries := acctAuditsOf(t, m, orgA, rootMovedAction); len(entries) != 1 {
		t.Errorf("organization A's ledger has %d %s entries, want one for the folder's 2 refusals within the hour: %v", len(entries), rootMovedAction, entries)
	}
	if entries := acctAuditsOf(t, m, orgB, rootMovedAction); len(entries) != 0 {
		t.Errorf("organization B's ledger has %d %s entries, want none: its folder was not asked", len(entries), rootMovedAction)
	}
	// Organization B's own folder is still its own.
	if r := h.do(http.MethodGet, "/v1/m/sessions/workspaces/"+theirRef+"/files/raw?path=plan.txt", admin, tenantHdr(orgB)); r.code != http.StatusOK || !strings.Contains(r.raw, "org-b-plan") {
		t.Errorf("organization B's read of its own folder = %d %s, want its file", r.code, r.raw)
	}

	// The resolution every launch goes through: a session's tool, its resume, SFTP.
	if ws, err := m.resolveLaunchWorkspace(context.Background(), orgA, ref); err == nil {
		ws.close()
		t.Errorf("a launch in organization A's folder b was resolved to %s", ws.rootReal)
	} else {
		var refused *runErr
		if !errors.As(err, &refused) || refused.status != http.StatusConflict || !strings.Contains(refused.msg, rootMovedSentence) {
			t.Errorf("a launch in organization A's folder b = %v, want 409 telling the administrator to register the folder again", err)
		}
	}
	if s := confine.Probe(); s.Mode != confine.ModeLandlock {
		t.Logf("terminal part skipped: %s", s.Reason)
		return
	}
	term, err := m.startTerminal(context.Background(), orgA, ref, terminalWho{Actor: "user:luis", Kind: model.ActorUser}, 24, 80)
	if err != nil {
		var refused *runErr
		if !errors.As(err, &refused) || refused.status != http.StatusConflict || !strings.Contains(refused.msg, rootMovedSentence) {
			t.Errorf("a terminal in organization A's folder b was refused with %v, want 409 telling the administrator to register the folder again", err)
		}
		return
	}
	t.Cleanup(func() { term.close("test") })
	where := shellSays(t, term, "movedwhere", `$(pwd -P)`)
	got := shellSays(t, term, "movedread", `$(cat plan.txt 2>/dev/null; echo :$?)`)
	_ = shellSays(t, term, "movedwrite", `$(echo x > planted-by-org-a 2>/dev/null; echo $?)`)
	t.Errorf("organization A's terminal started in %s and read %q, want it refused", where, got)
	if _, err := os.Lstat(filepath.Join(other, "planted-by-org-a")); err == nil {
		t.Errorf("organization A's terminal wrote into organization B's folder")
	}
}

// A session is not started in a folder whose root was replaced by a link: the launch
// answers 409 and no tool is launched.
func TestASessionIsNotStartedInAFolderWhoseRootBecameALink(t *testing.T) {
	h, ctx := newWorktreeHarness(t)
	h.launch(ctx, false) // the folder as it was registered starts a session
	started := len(h.fr.specs)
	real, err := filepath.EvalSymlinks(h.repo)
	if err != nil {
		t.Fatal(err)
	}
	elsewhere, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	swapRootFor(t, real, elsewhere)
	_, err = createProfiledTestRun(t, h.m, ctx, h.tenant, h.params(false))
	var refused *runErr
	if !errors.As(err, &refused) || refused.status != http.StatusConflict || !strings.Contains(refused.msg, rootMovedSentence) {
		t.Errorf("a session in a folder whose root became a link = %v, want 409 telling the administrator to register the folder again", err)
	}
	if n := len(h.fr.specs); n != started {
		t.Errorf("%d tool launch(es) after the root became a link, want none; the last ran in %s", n-started, h.fr.specs[n-1].Dir)
	}
	if entries := acctAuditsOf(t, h.m, h.tenant, rootMovedAction); len(entries) == 0 {
		t.Errorf("no %s ledger entry for the refused session", rootMovedAction)
	}
}

// A folder registered through a link is stored by its real path, as every release stores
// it, and stays usable: the rule refuses a path that crosses a link now, not one that was
// typed through a link.
func TestAFolderRegisteredThroughALinkStaysUsable(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real, alias := filepath.Join(parent, "disk", "project"), filepath.Join(parent, "alias")
	if err := os.MkdirAll(real, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(parent, "disk"), alias); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(real, "own.txt"), []byte("own"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, New(WithConfinement([]string{filepath.Join(parent, "data")}, false)))
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "through-a-link")
	created := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": filepath.Join(alias, "project")}, tenantHdr(tenant))
	ref, _ := created.body["workspace_ref"].(string)
	if created.code != http.StatusCreated || created.body["root_path"] != real {
		t.Fatalf("register through a link = %d %s, want it stored as %s", created.code, created.raw, real)
	}
	if r := h.do(http.MethodGet, "/v1/m/sessions/workspaces/"+ref+"/files/raw?path=own.txt", admin, tenantHdr(tenant)); r.code != http.StatusOK || !strings.Contains(r.raw, "own") {
		t.Errorf("a folder registered through a link = %d %s, want its file", r.code, r.raw)
	}
	if entries := acctAuditsOf(t, h.m, tenant, rootMovedAction); len(entries) != 0 {
		t.Errorf("%d %s ledger entries for a folder that was never refused", len(entries), rootMovedAction)
	}
}

// The case an upgrade can meet: the data directory was moved to another disk and a link left
// where it was. A person's "My files" registered before the move is refused under its old
// path, and the engine registers it again at its real path the next time that person asks
// for their folders, with the same files in it.
func TestMyFilesAfterTheDataDirectoryMovedBehindALink(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(parent, "data")
	m := New(WithConfinement([]string{data}, false), WithFolderHome(filepath.Join(data, "workspaces")))
	if err := m.UsePersonalFilesRoot(filepath.Join(data, "files")); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, m)
	tenant := h.createOrg(h.adminLogin(), "moved-data")
	ctx := context.Background()
	ana := auth.Principal{Kind: auth.KindUser, UserID: model.NewID()}
	first, err := m.ensurePersonalFolder(ctx, tenant, ana)
	if err != nil || first == "" {
		t.Fatalf("Ana's My files: ref=%q err=%v", first, err)
	}
	dir := filepath.Join(personalTenantDir(filepath.Join(data, "files"), tenant), ana.UserID.String())
	if err := os.WriteFile(filepath.Join(dir, "diary.txt"), []byte("ana-diary"), 0o600); err != nil {
		t.Fatal(err)
	}
	disk := filepath.Join(parent, "disk2")
	if err := os.Mkdir(disk, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(data, filepath.Join(disk, "data")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(disk, "data"), data); err != nil {
		t.Fatal(err)
	}
	m.rt.serverData.Store(nil) // the engine starts again and resolves its configured paths as they are now

	if ws, err := m.resolveWorkspace(ctx, tenant, first); err == nil {
		ws.close()
		t.Errorf("My files under its old path, now behind a link, resolves to %s; want it refused", ws.rootReal)
	} else {
		var refused *runErr
		if !errors.As(err, &refused) || refused.status != http.StatusConflict || !strings.Contains(refused.msg, rootMovedSentence) {
			t.Errorf("My files under its old path = %v, want 409 telling the administrator to register the folder again", err)
		}
	}
	second, err := m.ensurePersonalFolder(ctx, tenant, ana)
	if err != nil || second == "" || second == first {
		t.Fatalf("Ana's My files after the move: ref=%q (was %q) err=%v, want a new registration", second, first, err)
	}
	ws, err := m.resolveWorkspace(ctx, tenant, second)
	if err != nil {
		t.Fatalf("Ana's My files registered again: %v", err)
	}
	defer ws.close()
	want := filepath.Join(personalTenantDir(filepath.Join(disk, "data", "files"), tenant), ana.UserID.String())
	if got, err := ws.root.ReadFile("diary.txt"); ws.rootReal != want || err != nil || string(got) != "ana-diary" {
		t.Errorf("Ana's My files registered again is %s and holds %q (%v), want %s with her diary", ws.rootReal, got, err, want)
	}
}

// The grant check also refuses a folder whose root was replaced by a link that leads nowhere
// : every use of it fails, and a grant on it would reach whatever the link is pointed
// at later.
func TestTheGrantCheckRefusesARootReplacedByALinkThatLeadsNowhere(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(parent, "data")
	home := filepath.Join(data, "workspaces")
	b := filepath.Join(home, "b")
	if err := os.MkdirAll(b, 0o700); err != nil {
		t.Fatal(err)
	}
	m := New(WithConfinement([]string{data}, false), WithFolderHome(home))
	h := newHarness(t, m)
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "dangling")
	created := h.doJSON(http.MethodPost, "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": b, "name": "b"}, tenantHdr(tenant))
	resource, _ := created.body["resource_id"].(string)
	if created.code != http.StatusCreated || resource == "" {
		t.Fatalf("register = %d %s", created.code, created.raw)
	}
	restore := swapRootFor(t, b, filepath.Join(parent, "nowhere"))
	refusal, gerr := m.FolderGrantRefusal(context.Background(), tenant, resource)
	restore()
	if gerr != nil || !strings.Contains(refusal, rootMovedSentence) {
		t.Errorf("the grant check on a folder whose root is a link that leads nowhere = %q, %v; want the refusal telling the administrator to register the folder again", refusal, gerr)
	}
	if refusal, gerr := m.FolderGrantRefusal(context.Background(), tenant, resource); refusal != "" || gerr != nil {
		t.Errorf("the grant check with the root put back = %q, %v; want none", refusal, gerr)
	}
}

// A stopped estate writes nothing, not even the ledger entry of a refused folder: a
// launch into a folder whose root became a link answers the emergency stop and records no
// refusal.
func TestAStoppedEstateRecordsNoFolderRefusal(t *testing.T) {
	h, ctx := newWorktreeHarness(t, WithStopGate(stopGateFunc(func(context.Context, model.TenantID, StopDims) (StopDecision, error) {
		return StopDecision{Stopped: true, StopRef: "stop-1", Scope: "estate"}, nil
	})))
	real, err := filepath.EvalSymlinks(h.repo)
	if err != nil {
		t.Fatal(err)
	}
	elsewhere, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	swapRootFor(t, real, elsewhere)
	_, err = createProfiledTestRun(t, h.m, ctx, h.tenant, h.params(false))
	var refused *runErr
	if !errors.As(err, &refused) || refused.status != http.StatusForbidden || !strings.Contains(refused.msg, "emergency stop") {
		t.Errorf("a launch in a stopped estate = %v, want the emergency stop's 403", err)
	}
	if entries := acctAuditsOf(t, h.m, h.tenant, rootMovedAction); len(entries) != 0 {
		t.Errorf("a stopped estate wrote %d %s ledger entries", len(entries), rootMovedAction)
	}
}
