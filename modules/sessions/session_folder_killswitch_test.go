// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance/testsupport"
)

// A session works in its folder with the rights its person has there now, not with those of
// the moment it started. When they lose the folder, or keep only its reading, the session that
// works in it stops at once and takes no further instruction; every other session goes on.

// folderKill is an organization whose people reach «accounting» and «legal» (each through a
// grant of their own, or in Community by their role), with sessions on a runner that records
// what each child is sent. No sweep runs in it: a session that stops was stopped by the act,
// or by the pass a test runs itself.
type folderKill struct {
	*upgradedServer
	t            *testing.T
	runner       *fakeRunner
	legal        workspaceDTO
	otto, ottoID string
}

// newFolderKill is that organization with a grant for each person on each folder where the
// edition authors grants, and folders the server's people share in Community.
func newFolderKill(t *testing.T, edition string) *folderKill {
	t.Helper()
	k := newSharedFolderKill(t, edition)
	if edition != license.EditionCommunity {
		// Elena, Otto and Victor, each on both folders.
		if written, adopted := k.adopt(); written != 6 || !adopted {
			t.Fatalf("adoption = (%d grants, adopted %v); want the six", written, adopted)
		}
	}
	return k
}

// newSharedFolderKill is newFolderKill with no grant yet: a person reaches a folder by their
// role.
func newSharedFolderKill(t *testing.T, edition string) *folderKill {
	t.Helper()
	k := &folderKill{upgradedServer: newUpgradedServer(t, edition), t: t, runner: &fakeRunner{initSID: "folder-kill"}}
	WithRunner(k.runner)(k.f.m)
	k.otto = k.f.userToken(k.admin, k.tenant, "otto@conservas.test", auth.RoleEditor)
	k.ottoID = k.userID(t, k.otto)
	k.f.m.rt.ProfileAccess = toolForPeople(t, k.f.harness, k.tenant, "claude", k.admin, k.marta, k.elena, k.otto).withProfiles(k.profile)
	k.legal, _ = k.folder(t, "legal")
	return k
}

// folderKillRun is a session and the process it runs.
type folderKillRun struct {
	ref  string
	proc *fakeProc
}

// start starts a session of token in folder under mode, "plan" being Read only.
func (k *folderKill) start(token string, folder workspaceDTO, mode string) folderKillRun {
	k.t.Helper()
	return k.startWith(token, folder, mode, false)
}

// startWith is start, in a worktree of the session's own when worktree is set.
func (k *folderKill) startWith(token string, folder workspaceDTO, mode string, worktree bool) folderKillRun {
	k.t.Helper()
	r := k.f.doJSON("POST", "/v1/m/sessions/runs", token, map[string]any{
		"provider_profile_ref": k.profile, "workspace_ref": folder.WorkspaceRef, "name": "session " + model.NewID().String(),
		"transport": "stream-json", "permission_mode": mode, "isolation": "native", "worktree": worktree,
	}, k.hdr)
	if r.code != http.StatusCreated {
		k.t.Fatalf("start in %s as %s = %d %s", folder.Name, mode, r.code, r.raw)
	}
	run := folderKillRun{ref: r.body["run_ref"].(string), proc: k.runner.lastProc()}
	if got := k.input(token, run); got.code != http.StatusAccepted {
		k.t.Fatalf("fixture: input to the new session in %s = %d %s; want 202", folder.Name, got.code, got.raw)
	}
	return run
}

func (k *folderKill) input(token string, run folderKillRun) resp {
	k.t.Helper()
	return k.f.doJSON("POST", "/v1/m/sessions/runs/"+run.ref+"/input", token, map[string]any{"text": "write the next line"}, k.hdr)
}

// revoke removes who's grant of role on folder, as an administrator does.
func (k *folderKill) revoke(who string, folder workspaceDTO, role string) {
	k.t.Helper()
	listed := k.f.do("GET", "/v1/m/governance/rbac/grants", k.admin, k.hdr)
	items, _ := listed.body["items"].([]any)
	for _, item := range items {
		g, _ := item.(map[string]any)
		if g["subject_ref"] != who || g["scope_ref"] != folder.ResourceID.String() || g["role"] != role {
			continue
		}
		if r := k.f.do("DELETE", "/v1/m/governance/rbac/grants/"+g["id"].(string), k.admin, k.hdr); r.code != http.StatusNoContent {
			k.t.Fatalf("revoke = %d %s", r.code, r.raw)
		}
		return
	}
	k.t.Fatalf("no %s grant on %s to revoke in %s", role, folder.Name, listed.raw)
}

// role gives who role in the organization, as an administrator does on People.
func (k *folderKill) role(who, role string) {
	k.t.Helper()
	if r := k.f.doJSON("POST", "/v1/memberships", k.admin, map[string]any{"user_id": who, "tenant": k.tenant.String(), "role": role}, nil); r.code != http.StatusCreated {
		k.t.Fatalf("role change = %d %s", r.code, r.raw)
	}
}

// forbid denies who a permission on every folder by the tenant's one authored policy, with no
// act the sessions are told of: what is left to stop the session is its own question.
func (k *folderKill) forbid(who string, permission auth.Permission) {
	k.t.Helper()
	testsupport.SeedCedar(k.t, k.f.st, k.tenant, fmt.Sprintf(`forbid(principal in User::%q, action in [Action::%q], resource);`, who, string(permission)), k.f.gov)
}

// setState makes folder active or disabled in its own row, with no act the sessions are told of.
func (k *folderKill) setState(folder workspaceDTO, state string) {
	k.t.Helper()
	ctx := context.Background()
	if err := k.f.m.Data.Mutate(ctx, k.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(workspaceKind)
		if err != nil {
			return err
		}
		rec, err := findWorkspaceRec(ctx, repo, folder.WorkspaceRef)
		if err != nil {
			return err
		}
		rec[colWsState] = state
		_, err = repo.Update(ctx, rec)
		return err
	}); err != nil {
		k.t.Fatal(err)
	}
}

// folderKillPrompt is how soon an act of an administrator stops a session here. The process of
// this fixture ends when it is asked to, so what is measured is the engine's own time.
const folderKillPrompt = 3 * time.Second

// stopped fails unless run's process is stopped by the act before the call, with a reason
// that names the folder.
func (k *folderKill) stopped(what string, run folderKillRun) {
	k.t.Helper()
	began := time.Now()
	select {
	case <-run.proc.stopped:
		k.t.Logf("measured: %s: the process was stopped %s after the act answered", what, time.Since(began).Round(time.Millisecond))
	case <-time.After(folderKillPrompt):
		k.t.Errorf("%s: the session still runs %s after the act answered; want it stopped at once", what, folderKillPrompt)
		return
	}
	waitFor(k.t, what+": the session to be recorded as stopped", func() bool {
		rec, err := k.f.m.loadRun(k.t.Context(), k.tenant, run.ref)
		return err == nil && rec.String(colState) == stateStopped
	})
	if why := strings.Join(runEventDetails(k.t, k.f.m, k.tenant, run.ref), "\n"); !strings.Contains(why, "folder") {
		k.t.Errorf("%s: the stopped session does not say it lost its folder:\n%s", what, why)
	}
}

// refusesInput fails unless run takes no further instruction from token: it answers 403 or
// 404 and nothing reaches the process.
func (k *folderKill) refusesInput(what, token string, run folderKillRun) {
	k.t.Helper()
	before := run.proc.sentCount()
	if got := k.input(token, run); got.code != http.StatusForbidden && got.code != http.StatusNotFound {
		k.t.Errorf("%s: input = %d %s; want it refused (403 or 404)", what, got.code, got.raw)
	}
	if after := run.proc.sentCount(); after != before {
		k.t.Errorf("%s: %d refused messages reached the session", what, after-before)
	}
}

// works fails unless run goes on: it takes an instruction and its process runs.
func (k *folderKill) works(what, token string, run folderKillRun) {
	k.t.Helper()
	before := run.proc.sentCount()
	if got := k.input(token, run); got.code != http.StatusAccepted {
		k.t.Errorf("%s: input = %d %s; want 202", what, got.code, got.raw)
	}
	if run.proc.finished() || run.proc.sentCount() == before {
		k.t.Errorf("%s: the session does not go on (finished %v)", what, run.proc.finished())
	}
}

// Revoking a person's grant on a folder stops the sessions they run in it, whatever they may
// do, and no other: their session in another folder and another person's session in the same
// folder go on.
func TestRevokingAFolderGrantStopsTheSessionsInThatFolder(t *testing.T) {
	k := newFolderKill(t, license.EditionBusiness)
	works, reads := k.start(k.elena, k.accounting, "default"), k.start(k.elena, k.accounting, "plan")
	elsewhere, colleague := k.start(k.elena, k.legal, "default"), k.start(k.otto, k.accounting, "default")

	k.revoke(k.elenaID, k.accounting, auth.RoleEditor)

	k.refusesInput("after the revoke", k.elena, works)
	k.stopped("the revoke, a session that works in the folder", works)
	k.stopped("the revoke, a session that reads the folder", reads)
	k.works("her session in another folder", k.elena, elsewhere)
	k.works("a colleague's session in the same folder", k.otto, colleague)
}

// Where folders are shared by the server's people, a role that no longer changes them stops
// the sessions of that person that do, and leaves their Read only session and everybody
// else's.
func TestARoleThatOnlyReadsStopsTheSessionsThatWrite(t *testing.T) {
	k := newFolderKill(t, license.EditionCommunity)
	works, reads := k.start(k.elena, k.accounting, "default"), k.start(k.elena, k.accounting, "plan")
	colleague := k.start(k.otto, k.accounting, "default")

	k.role(k.elenaID, auth.RoleViewer)

	k.refusesInput("after the role change", k.elena, works)
	k.stopped("the role change, a session that works in the folder", works)
	if reads.proc.finished() {
		t.Error("the Read only session was stopped, though its person still reads the folder")
	}
	k.works("a colleague's session in the same folder", k.otto, colleague)
}

// A department takes the rules of the one it is moved under, so a move can close its folders:
// the session that works in one of them stops, and one in a folder outside goes on.
func TestMovingADepartmentStopsTheSessionsItsNewPlaceCloses(t *testing.T) {
	k := newSharedFolderKill(t, license.EditionBusiness)
	ctx := t.Context()
	departments := map[string]model.Workspace{}
	if err := k.f.st.Mutate(ctx, k.tenant, func(sc store.Scope) error {
		for _, slug := range []string{"payables", "closed-books"} {
			var err error
			if departments[slug], err = sc.Workspaces().Create(ctx, model.Workspace{Name: slug, Slug: slug, Status: model.StatusActive}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	invoices := mkWorkspace(t, k.f.m, k.tenant, CreateWorkspaceParams{Name: "invoices", Department: departments["payables"].ID})
	testsupport.SeedCedar(t, k.f.st, k.tenant, fmt.Sprintf(`forbid(principal, action in [Action::%q], resource) when { resource in Workspace::"closed-books" };`, string(permWsWrite)), k.f.gov)
	works, reads := k.start(k.elena, invoices, "default"), k.start(k.elena, invoices, "plan")
	elsewhere := k.start(k.elena, k.accounting, "default")

	if err := k.f.st.Mutate(ctx, k.tenant, func(sc store.Scope) error {
		_, err := sc.Workspaces().SetParent(ctx, departments["payables"].ID, departments["closed-books"].ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	k.refusesInput("after the department moved", k.elena, works)
	k.stopped("the move, a session that works in the folder", works)
	k.works("her Read only session in that folder", k.elena, reads)
	k.works("her session in a folder outside the department", k.elena, elsewhere)
}

// A folder taken out of the server stops the sessions that run in it, an administrator's too.
func TestRemovingAFolderStopsTheSessionsInIt(t *testing.T) {
	k := newFolderKill(t, license.EditionCommunity)
	inIt, admins := k.start(k.elena, k.accounting, "default"), k.start(k.admin, k.accounting, "plan")
	elsewhere := k.start(k.elena, k.legal, "default")

	if r := k.f.do("DELETE", "/v1/m/sessions/workspaces/"+k.accounting.WorkspaceRef, k.admin, k.hdr); r.code != http.StatusOK {
		t.Fatalf("remove the folder = %d %s", r.code, r.raw)
	}

	k.refusesInput("after the folder was removed", k.elena, inIt)
	k.stopped("the removal, the session in the folder", inIt)
	k.stopped("the removal, an administrator's session in the folder", admins)
	k.works("her session in another folder", k.elena, elsewhere)
}

// An instruction to a session asks the right again, with nothing having told the sessions of
// the change: it is refused, nothing reaches the tool, and the session is stopped. A session
// that only reads takes the same instruction while the reading stands.
func TestInputAsksTheFolderRightAgainAndStopsASessionThatLostIt(t *testing.T) {
	k := newFolderKill(t, license.EditionBusiness)
	works, reads := k.start(k.elena, k.accounting, "default"), k.start(k.elena, k.accounting, "plan")
	colleague := k.start(k.otto, k.accounting, "default")
	k.forbid(k.elenaID, permWsWrite)

	k.refusesInput("a session that works in a folder she now only reads", k.elena, works)
	k.stopped("the refused instruction", works)
	k.works("her Read only session", k.elena, reads)
	k.works("a colleague's session", k.otto, colleague)
}

// Every other act that reaches the folder through the session asks the same question: a
// person who only reads the folder now changes nothing in it through a session they started
// when they could, and nobody does once the folder is disabled. The acts that end or tidy a
// session stay theirs.
func TestEveryActThroughTheSessionAsksTheFolderRight(t *testing.T) {
	k := newFolderKill(t, license.EditionBusiness)
	id := model.NewID().String()
	ways := []struct {
		how          string
		lose, regain func()
		says         string
	}{
		{"she only reads it", func() { k.forbid(k.elenaID, permWsWrite) },
			func() { k.forbid(model.NewID().String(), permWsWrite) }, launchCodeFolderReadOnly},
		{"it is disabled", func() { k.setState(k.accounting, wsDisabled) },
			func() { k.setState(k.accounting, wsActive) }, "this session's folder is no longer open to you"},
	}
	for _, act := range []struct{ method, path string }{
		{"POST", "input"},
		{"POST", "queue"},
		{"PUT", "queue"},
		{"PATCH", "queue/" + id},
		{"POST", "queue/" + id + "/steer"},
		{"POST", "attachments"},
		{"GET", "commands"},
		{"PUT", "peers"},
		{"POST", "preview"},
		{"POST", "checkpoints/1/rewind"},
		{"POST", "git/stage"},
		{"POST", "git/unstage"},
		{"POST", "git/commit"},
		{"POST", "git/merge"},
		{"POST", "git/branch"},
		{"POST", "git/init"},
		{"POST", "git/resolve"},
		{"POST", "git/continue"},
		{"POST", "git/abort"},
		{"POST", "git/resolve-with-agent"},
	} {
		for _, way := range ways {
			t.Run(act.method+" "+strings.ReplaceAll(act.path, id, "{id}")+", "+way.how, func(t *testing.T) {
				run := k.start(k.elena, k.accounting, "default")
				way.lose()
				defer way.regain()
				sent := run.proc.sentCount()
				got := k.f.doJSON(act.method, "/v1/m/sessions/runs/"+run.ref+"/"+act.path, k.elena, map[string]any{"text": "go on"}, k.hdr)
				if got.code != http.StatusForbidden || !strings.Contains(got.raw, way.says) {
					t.Errorf("= %d %s; want 403 %s", got.code, got.raw, way.says)
				}
				if run.proc.sentCount() != sent {
					t.Error("the refused act reached the session")
				}
				select {
				case <-run.proc.stopped:
				case <-time.After(folderKillPrompt):
					t.Error("the session still runs after an act found its right gone")
				}
			})
		}
	}
	for _, act := range []struct {
		method, path string
		body         any
	}{
		{"PUT", "name", map[string]any{"name": "old work"}},
		{"POST", "archive", nil},
		{"POST", "stop", nil},
	} {
		t.Run("stays: "+act.method+" "+act.path, func(t *testing.T) {
			run := k.start(k.elena, k.accounting, "default")
			k.forbid(k.elenaID, permWsWrite)
			defer k.forbid(model.NewID().String(), permWsWrite) // nobody: she works in it again
			if got := k.f.doJSON(act.method, "/v1/m/sessions/runs/"+run.ref+"/"+act.path, k.elena, act.body, k.hdr); got.code == http.StatusForbidden || got.code == http.StatusNotFound {
				t.Errorf("= %d %s; want it still hers", got.code, got.raw)
			}
		})
	}
}

// The pass of the lifecycle sweep asks each running session the same question, so a right that
// ended with no act on this server (an end date, a policy, another node) stops it too.
func TestTheAccessSweepStopsASessionThatLostItsFolder(t *testing.T) {
	k := newFolderKill(t, license.EditionBusiness)
	works, reads := k.start(k.elena, k.accounting, "default"), k.start(k.elena, k.accounting, "plan")
	colleague := k.start(k.otto, k.accounting, "default")
	k.f.m.SetSessionAccessCheck(func(context.Context, model.TenantID, string) (auth.SessionScope, string, error) {
		return auth.SessionScope{}, "", nil
	})

	k.f.m.sweepSessionAccess(t.Context())
	for _, run := range []folderKillRun{works, reads, colleague} {
		if run.proc.finished() {
			t.Fatal("a pass stopped a session whose person holds the folder")
		}
	}

	k.forbid(k.elenaID, permWsWrite)
	k.f.m.sweepSessionAccess(t.Context())
	k.stopped("the pass", works)
	k.works("her Read only session", k.elena, reads)
	k.works("a colleague's session", k.otto, colleague)
}

// folderOutage is the engine's authorizer with a switch that makes every answer the closed
// one of an evaluation that failed.
type folderOutage struct {
	WorkAuthorizer
	down   atomic.Bool
	broken *auth.Authorizer
}

// failedGrants is a store of grants that does not answer: it is asked before the role, so no
// question is decided.
type failedGrants struct{}

func (failedGrants) Scoped(context.Context, auth.Request) (auth.ScopedDecision, error) {
	return auth.ScopedDecision{}, errors.New("the grants cannot be read")
}

func (o *folderOutage) Authorize(ctx context.Context, q auth.Request) auth.Decision {
	if o.down.Load() {
		return o.broken.Authorize(ctx, q)
	}
	return o.WorkAuthorizer.Authorize(ctx, q)
}

func (k *folderKill) outage() *folderOutage {
	o := &folderOutage{WorkAuthorizer: k.f.m.WorkAuthorizer, broken: auth.NewAuthorizer(nil, auth.WithScopedGrants(failedGrants{}))}
	k.f.m.WorkAuthorizer = o
	return o
}

// While the right cannot be read it is not taken as held: no instruction is accepted, and
// the answer says the server could not decide. It is not taken as lost either: one read that
// failed ends nobody's work, and the session goes on when the answer is back.
func TestAnUnreadableFolderRightIsNeverTakenAsHeld(t *testing.T) {
	k := newFolderKill(t, license.EditionBusiness)
	outage := k.outage()
	run := k.start(k.elena, k.accounting, "default")

	at := model.NewTimestamp(time.Now().Add(time.Hour)).String()
	if err := mutateRunForWorkTest(k.f.m, k.tenant, run.ref, func(rec model.Record) { rec[colRunResumeAt] = at }); err != nil {
		t.Fatal(err)
	}

	outage.down.Store(true)
	before := run.proc.sentCount()
	if got := k.input(k.elena, run); got.code != http.StatusServiceUnavailable {
		t.Errorf("input while the right cannot be read = %d %s; want 503", got.code, got.raw)
	}
	if err := k.f.m.sendTextInput(t.Context(), k.tenant, run.ref, "a message of the server's own"); !errors.Is(err, errFolderUndecided) {
		t.Errorf("a message of the server's own while the right cannot be read = %v; want %v", err, errFolderUndecided)
	}
	if err := k.f.m.sendInput(t.Context(), k.tenant, run.ref, []byte(`{"type":"user","message":{"role":"user","content":"a line"}}`)); !errors.Is(err, errFolderUndecided) {
		t.Errorf("a line while the right cannot be read = %v; want %v", err, errFolderUndecided)
	}
	if after := run.proc.sentCount(); after != before {
		t.Errorf("%d messages reached the session while its right could not be read", after-before)
	}
	if rec, err := k.f.m.loadRun(t.Context(), k.tenant, run.ref); err != nil || rec.String(colRunResumeAt) != at {
		t.Errorf("the refused messages took the session's scheduled resume: %q %v, want %q", rec.String(colRunResumeAt), err, at)
	}

	outage.down.Store(false)
	k.works("the right can be read again", k.elena, run)
}
