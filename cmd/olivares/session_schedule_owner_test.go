// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

// A recurring session schedule made by a person starts, when it is due and nobody is signed
// in, on that person's rights as they are at that moment, and its session lives only as long
// as they do. These tests boot the real engine, API, worker, launch gate and credential issuer
// on SQLite and on PostgreSQL, with a member of the organization (an editor) owning the
// schedule, and a protocol stub for the CLI.

const scheduleOwnerEmail = "schedule-owner@olivares.ai"

type scheduleOwnerEngine struct {
	departmentEngine
	db       store.Config
	dir      string
	owner    model.ID
	ownerTok string
	schedule string
	name     string
}

// forEachScheduleEngine runs body on SQLite and on PostgreSQL. Without a PostgreSQL server the
// second leg is skipped by name, and the skip says it is not a pass.
func forEachScheduleEngine(t *testing.T, body func(*testing.T, store.Config)) {
	t.Helper()
	t.Run("sqlite", func(t *testing.T) {
		body(t, store.Config{Engine: store.EngineSQLite})
	})
	t.Run("postgres", func(t *testing.T) {
		if !enginetest.PostgresAvailable(t) {
			t.Skipf("%s unset: this PostgreSQL leg is NOT RUN. This is not a pass.", enginetest.EnvSuperuserDSN)
		}
		pg := enginetest.IsolatedPostgres(t)
		body(t, store.Config{Engine: store.EnginePostgres, DSN: pg.App, AdminDSN: pg.Admin, OwnerDSN: pg.Owner, MaxConns: 8})
	})
}

// newScheduleOwnerEngine boots the engine as serve does, with the owner-access and emergency
// stop sweeps on a short cadence, and gives an editor a folder, a profile and a schedule of
// their own (every five minutes, interval schedule).
//
// The Engineer license comes after the folder and the editor. An Engineer server keeps for its
// people, as grants, the folders they reached before the license, and from then on opens a folder
// to an editor only through a grant (boot_access_adoption.go). A pass does that within 15 seconds;
// here it is done at once, so that no test changes when it outlives the pass.
func newScheduleOwnerEngine(t *testing.T, db store.Config) *scheduleOwnerEngine {
	t.Helper()
	holdEngineer(t)
	engineer := thisEdition.grantEdition
	var licensed atomic.Bool
	thisEdition.grantEdition = func() string {
		if !licensed.Load() {
			return license.EditionCommunity
		}
		return engineer()
	}
	t.Setenv(envSessionKillSwitchSweep, "50ms")
	dir := t.TempDir()
	s := bootScheduleEngine(t, dir, "", db)
	e := &scheduleOwnerEngine{departmentEngine: departmentEngine{t: t, s: s, tenant: model.TenantID(s.tenant)}, db: db, dir: dir}
	ws := s.do("POST", "/v1/m/sessions/workspaces", map[string]any{"root_path": s.folder, "name": "folder"}, http.StatusCreated)
	profile := e.sharedProfile(s.home, "stub")
	e.owner = e.user(scheduleOwnerEmail)
	licensed.Store(true)
	folder, _ := ws["resource_id"].(string)
	if _, adopted, err := s.eng.accessAdoption.gov.AdoptFolderAccess(t.Context(), e.tenant, func(context.Context) (map[model.ID]map[model.ID]string, error) {
		return map[model.ID]map[model.ID]string{model.ID(folder): {e.owner: auth.RoleEditor}}, nil
	}); err != nil || !adopted {
		t.Fatalf("keep the folder of the schedule's owner = %t, %v", adopted, err)
	}
	e.ownerTok = e.login(scheduleOwnerEmail)
	e.name = "Nightly review"
	code, sched, raw := e.as(e.ownerTok, "POST", "/v1/m/sessions/schedules", map[string]any{
		"name": e.name, "driver": "claude", "schedule_kind": "interval", "interval_seconds": 300,
		"prompt": "say hello", "workspace_ref": ws["workspace_ref"], "provider_ref": profile,
	})
	if code != http.StatusCreated {
		t.Fatalf("owner creates a schedule = %d %s", code, raw)
	}
	e.schedule, _ = sched["id"].(string)
	return e
}

// bootScheduleEngine boots the engine with the schedule worker's own loop stopped: each pass is
// the test's (due). The loop ticks every 15 seconds, and a start it claimed first would leave
// due without its record.
func bootScheduleEngine(t *testing.T, dir, reopened string, db store.Config) stubSessionEngine {
	t.Helper()
	s := bootStubSessionEngineIn(t, dir, reopened, db, true, false)
	if err := s.eng.sessionsMod.ScheduleWorker().Pause(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s
}

// ownerDo is a request of the schedule's owner that must answer status.
func (e *scheduleOwnerEngine) ownerDo(method, path string, body any, status int) map[string]any {
	e.t.Helper()
	code, out, raw := e.as(e.ownerTok, method, path, body)
	if code != status {
		e.t.Fatalf("owner %s %s = %d, want %d: %s", method, path, code, status, raw)
	}
	return out
}

// records is the schedule's run history, read from the store: the owner may no longer be
// able to read it (removed, suspended, confined elsewhere).
func (e *scheduleOwnerEngine) records() []map[string]any {
	e.t.Helper()
	var out []map[string]any
	if err := e.s.eng.store.View(e.t.Context(), e.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext("sessions.schedule_run")
		if err != nil {
			return err
		}
		rows, _, err := repo.List(e.t.Context(), model.Query{Filters: []model.Filter{{Column: "schedule_id", Op: model.OpEq, Value: e.schedule}}, Limit: 1000})
		for _, row := range rows {
			out = append(out, map[string]any(row))
		}
		return err
	}); err != nil {
		e.t.Fatal(err)
	}
	return out
}

// setColumn writes one column of the schedule's row, past the checks a request passes.
func (e *scheduleOwnerEngine) setColumn(column string, value any) {
	e.t.Helper()
	ctx := e.t.Context()
	if err := e.s.eng.store.Mutate(ctx, e.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext("sessions.schedule")
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, model.ID(e.schedule))
		if err != nil {
			return err
		}
		rec[column] = value
		_, err = repo.Update(ctx, rec)
		return err
	}); err != nil {
		e.t.Fatalf("write %s of the schedule: %v", column, err)
	}
}

// due makes the schedule due and runs one worker pass, as the worker does on its tick with
// nobody signed in, and returns the record that pass left (nil when it left none).
func (e *scheduleOwnerEngine) due() map[string]any {
	e.t.Helper()
	seen := map[any]bool{}
	for _, r := range e.records() {
		seen[r["id"]] = true
	}
	e.setColumn("next_run_at", model.NewTimestamp(time.Now().Add(-time.Minute)).String())
	if err := e.s.eng.sessionsMod.ScheduleWorker().RunOnce(e.t.Context()); err != nil {
		e.t.Fatalf("worker pass: %v", err)
	}
	for _, r := range e.records() {
		if !seen[r["id"]] {
			return r
		}
	}
	return nil
}

// started is a due start that launched: its session's reference.
func (e *scheduleOwnerEngine) started() string {
	e.t.Helper()
	r := e.due()
	ref, _ := r["run_ref"].(string)
	if r == nil || r["outcome"] != sessions.ScheduleOutcomeLaunched || ref == "" {
		e.t.Fatalf("due start = %v, want launched with a session", r)
	}
	eventually(e.t, "the scheduled session's CLI started", func() bool {
		return e.ownerDo("GET", "/v1/m/sessions/runs/"+ref, nil, http.StatusOK)["claude_session_id"] == "dormant-stub"
	})
	return ref
}

// runRow reads the session's row from the store: an administrator in this edition does not
// read another person's session, and the owner may have lost the right to.
func (e *scheduleOwnerEngine) runRow(ref string) model.Record {
	e.t.Helper()
	var row model.Record
	if err := e.s.eng.store.View(e.t.Context(), e.tenant, func(sc store.Scope) error {
		repo, err := sc.Ext("sessions.run")
		if err != nil {
			return err
		}
		rows, _, err := repo.List(e.t.Context(), model.Query{Filters: []model.Filter{{Column: "run_ref", Op: model.OpEq, Value: ref}}, Limit: 1})
		if err != nil || len(rows) != 1 {
			return fmt.Errorf("session %s: %d rows, %v", ref, len(rows), err)
		}
		row = rows[0]
		return nil
	}); err != nil {
		e.t.Fatal(err)
	}
	return row
}

// stoppedFor waits for the session to stop and returns the reason it records.
func (e *scheduleOwnerEngine) stoppedFor(ref string) string {
	e.t.Helper()
	var reason string
	eventually(e.t, "the scheduled session stopped", func() bool {
		row := e.runRow(ref)
		reason = row.String("reason")
		return row.String("state") == "stopped"
	})
	return reason
}

// scheduleTokens are the schedule-launch credentials of the organization, by run.
func (e *scheduleOwnerEngine) scheduleTokens() map[string]model.APIToken {
	e.t.Helper()
	out := map[string]model.APIToken{}
	if err := e.s.eng.store.AuthView(e.t.Context(), func(as store.AuthScope) error {
		rows, _, err := as.Tokens().List(e.t.Context(), model.Query{Filters: []model.Filter{
			{Column: "bound_tenant_id", Op: model.OpEq, Value: e.tenant.String()},
			{Column: "purpose", Op: model.OpEq, Value: auth.ScheduleLaunchCredentialPurpose},
		}, Limit: 100})
		for _, row := range rows {
			out[row.SessionRunRef] = row
		}
		return err
	}); err != nil {
		e.t.Fatal(err)
	}
	return out
}

// systemAudit is the meta of every event of action on the signed system ledger.
func (e *scheduleOwnerEngine) systemAudit(action string) []map[string]any {
	e.t.Helper()
	var out []map[string]any
	if err := e.s.eng.store.AuthView(e.t.Context(), func(as store.AuthScope) error {
		return walkCanonicalAudit(e.t.Context(), as.Audit(), func(ev model.AuditEvent) {
			if ev.Action == action {
				out = append(out, ev.Meta)
			}
		})
	}); err != nil {
		e.t.Fatal(err)
	}
	return out
}

// walkCanonicalAudit walks a signed ledger with each event's canonical metadata: a ledger
// with metadata blinding actuated keeps the metadata there, not in the walked row.
func walkCanonicalAudit(ctx context.Context, ledger any, each func(model.AuditEvent)) error {
	walker, ok := ledger.(store.CanonicalWalker)
	if !ok {
		return errors.New("audit lacks canonical metadata")
	}
	return walker.WalkCanonical(ctx, 0, func(ev model.AuditEvent, meta string, _ []byte) error {
		ev.Meta = map[string]any{}
		if err := json.Unmarshal([]byte(meta), &ev.Meta); err != nil {
			return err
		}
		each(ev)
		return nil
	})
}

// tenantAudit is every event of action on the organization's signed ledger.
func (e *scheduleOwnerEngine) tenantAudit(action string) []model.AuditEvent {
	e.t.Helper()
	var out []model.AuditEvent
	if err := e.s.eng.store.View(e.t.Context(), e.tenant, func(sc store.Scope) error {
		return walkCanonicalAudit(e.t.Context(), sc.Audit(), func(ev model.AuditEvent) {
			if ev.Action == action {
				out = append(out, ev)
			}
		})
	}); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func (e *scheduleOwnerEngine) membership(edit func(*model.Membership)) {
	e.t.Helper()
	ctx := e.t.Context()
	if err := e.s.eng.store.AuthMutate(ctx, func(as store.AuthScope) error {
		rows, _, err := as.Memberships().List(ctx, model.Query{Filters: []model.Filter{{Column: "user_id", Op: model.OpEq, Value: e.owner.String()}}, Limit: 10})
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.TargetTenantID == e.tenant {
				edit(&row)
				_, err = as.Memberships().Update(ctx, row)
				return err
			}
		}
		return store.ErrNotFound
	}); err != nil {
		e.t.Fatal(err)
	}
}

// moveElsewhere places the owner in a department of its own and returns it.
func (e *scheduleOwnerEngine) moveElsewhere() model.ID {
	e.t.Helper()
	var other model.ID
	if err := e.s.eng.store.Mutate(e.t.Context(), e.tenant, func(sc store.Scope) error {
		ws, err := sc.Workspaces().Create(e.t.Context(), model.Workspace{Name: "elsewhere", Slug: "elsewhere", Status: model.StatusActive})
		other = ws.ID
		return err
	}); err != nil {
		e.t.Fatal(err)
	}
	e.membership(func(m *model.Membership) { m.WorkspaceID = other })
	return other
}

// takeGrantsBack revokes every grant that names the owner, as an administrator does.
func (e *scheduleOwnerEngine) takeGrantsBack() {
	e.t.Helper()
	revoked := 0
	items, _ := e.s.do("GET", "/v1/m/governance/rbac/grants", nil, http.StatusOK)["items"].([]any)
	for _, it := range items {
		if g, _ := it.(map[string]any); g["subject_ref"] == e.owner.String() {
			e.s.do("DELETE", fmt.Sprintf("/v1/m/governance/rbac/grants/%v", g["id"]), nil, http.StatusNoContent)
			revoked++
		}
	}
	if revoked == 0 {
		e.t.Fatal("no grant names the schedule's owner")
	}
}

// The due start is the owner's, made by the worker, and reads as a scheduled start
// everywhere: the session, its ledger, the signed audit of the credential and of the
// schedule. The credential is minted for that one run and withdrawn when it ends; the
// owner's run-now runs on their own sign-in and mints none; nothing a request carries asks
// for one; a paused schedule mints nothing; a refused start shows its reason on the
// schedule itself at once.
func TestScheduledStartIsTheOwnersAndReadsAsAScheduledStart(t *testing.T) {
	forEachScheduleEngine(t, func(t *testing.T, db store.Config) {
		e := newScheduleOwnerEngine(t, db)
		ref := e.started()

		run := e.ownerDo("GET", "/v1/m/sessions/runs/"+ref, nil, http.StatusOK)
		by, _ := run["started_by_schedule"].(map[string]any)
		if by["schedule_id"] != e.schedule || by["name"] != e.name {
			t.Fatalf("session started_by_schedule = %v, want the schedule %s %q", run["started_by_schedule"], e.schedule, e.name)
		}
		listed := false
		items, _ := e.ownerDo("GET", "/v1/m/sessions/runs", nil, http.StatusOK)["items"].([]any)
		for _, it := range items {
			if r, _ := it.(map[string]any); r["run_ref"] == ref {
				b, _ := r["started_by_schedule"].(map[string]any)
				listed = b["name"] == e.name
			}
		}
		if !listed {
			t.Fatal("the session list does not say the session was started by its schedule")
		}
		created := ""
		for _, ev := range storedRunEvents(t, e.s.eng.store, e.tenant, ref) {
			if ev.String("event") == "created" {
				created = ev.String("detail")
			}
		}
		if want := "started by schedule " + e.name; len(created) < len(want) || created[:len(want)] != want {
			t.Fatalf("created event detail = %q, want it to begin %q", created, want)
		}

		// The signed audit names the schedule, the owner and the worker, and tells the start
		// apart from the owner's own.
		issued := e.systemAudit("schedule_launch_credential.issue")
		if len(issued) != 1 || issued[0]["on_behalf_of"] != e.owner.String() || issued[0]["schedule_ref"] != e.schedule ||
			issued[0]["run_ref"] != ref || issued[0]["worker"] == "" || issued[0]["started_by"] != "schedule" {
			t.Fatalf("credential issue audit = %v", issued)
		}
		var startAudit map[string]any
		for _, ev := range e.tenantAudit("sessions.run.created") {
			if ev.Meta["run_ref"] == ref {
				startAudit = ev.Meta
				if ev.Actor != "user:"+e.owner.String() {
					t.Fatalf("scheduled start actor = %q, want the owner", ev.Actor)
				}
			}
		}
		if startAudit["started_by"] != "schedule" || startAudit["on_behalf_of"] != e.owner.String() || startAudit["started_by_schedule_ref"] != e.schedule || startAudit["worker"] == "" {
			t.Fatalf("session start audit = %v", startAudit)
		}
		var fire map[string]any
		for _, ev := range e.tenantAudit("sessions.schedule.fire") {
			if ev.Meta["run_ref"] == ref {
				fire = ev.Meta
			}
		}
		if fire["started_by"] != "schedule" || fire["on_behalf_of"] != e.owner.String() || fire["worker"] == "" {
			t.Fatalf("schedule fire audit = %v", fire)
		}

		// One credential, for this run, at base assurance; withdrawn when the run ends.
		tokens := e.scheduleTokens()
		if tok, ok := tokens[ref]; len(tokens) != 1 || !ok || tok.Revoked || tok.UserID != e.owner {
			t.Fatalf("schedule-launch credentials = %+v", tokens)
		}
		e.ownerDo("POST", "/v1/m/sessions/runs/"+ref+"/stop", map[string]any{}, http.StatusOK)
		eventually(t, "the run's credential withdrawn at its end", func() bool { return e.scheduleTokens()[ref].Revoked })

		// The owner's run-now is their own start, on their sign-in: it mints nothing.
		now := e.ownerDo("POST", "/v1/m/sessions/schedules/"+e.schedule+"/run-now", map[string]any{}, http.StatusOK)
		nowRef, _ := now["run_ref"].(string)
		if now["outcome"] != sessions.ScheduleOutcomeLaunched || nowRef == "" {
			t.Fatalf("run-now = %v", now)
		}
		if _, minted := e.scheduleTokens()[nowRef]; minted {
			t.Fatal("run-now minted a schedule-launch credential")
		}
		if b, _ := e.ownerDo("GET", "/v1/m/sessions/runs/"+nowRef, nil, http.StatusOK)["started_by_schedule"].(map[string]any); b["schedule_id"] != e.schedule {
			t.Fatal("run-now's session does not name its schedule")
		}
		e.ownerDo("POST", "/v1/m/sessions/runs/"+nowRef+"/stop", map[string]any{}, http.StatusOK)

		// Nothing a request carries asks for a schedule's start: the launch body has no such
		// field and refuses unknown ones.
		for _, field := range []string{"owner_schedule", "OwnerSchedule", "started_by_schedule", "ownerSchedule", "schedule"} {
			code, _, raw := e.as(e.ownerTok, "POST", "/v1/m/sessions/runs", map[string]any{
				"transport": "stream-json", "permission_mode": "default", "isolation": "native",
				field: map[string]any{"ScheduleRef": e.schedule, "OwnerUserID": e.owner.String()},
			})
			if code != http.StatusBadRequest {
				t.Fatalf("a launch carrying %q = %d %s, want 400", field, code, raw)
			}
		}
		if got := len(e.scheduleTokens()); got != 1 {
			t.Fatalf("%d schedule-launch credentials after the refused launches, want the one", got)
		}

		// Paused: the worker starts nothing and nothing is minted. (The owner's run-now still
		// runs it, on their own sign-in, as it always did.)
		e.ownerDo("POST", "/v1/m/sessions/schedules/"+e.schedule+"/pause", map[string]any{}, http.StatusOK)
		if r := e.due(); r != nil {
			t.Fatalf("a paused schedule left a record: %v", r)
		}
		if got := len(e.scheduleTokens()); got != 1 {
			t.Fatalf("a paused schedule minted: %d credentials", got)
		}
		e.ownerDo("POST", "/v1/m/sessions/schedules/"+e.schedule+"/resume", map[string]any{}, http.StatusOK)

		// A refused start shows its reason on the schedule itself, at once. Its profile was
		// removed after it was saved: a request that names a missing one is refused.
		e.setColumn("provider_ref", "ppf_"+model.NewID().String())
		if r := e.due(); r["outcome"] != sessions.ScheduleOutcomeDenied || r["detail"] != "provider profile not found" {
			t.Fatalf("refused due start = %v", r)
		}
		view := e.ownerDo("GET", "/v1/m/sessions/schedules/"+e.schedule, nil, http.StatusOK)
		if view["last_outcome"] != sessions.ScheduleOutcomeDenied || view["last_detail"] != "provider profile not found" {
			t.Fatalf("schedule view last_outcome=%v last_detail=%v, want the refusal and its reason", view["last_outcome"], view["last_detail"])
		}
		listedReason := false
		items, _ = e.ownerDo("GET", "/v1/m/sessions/schedules", nil, http.StatusOK)["items"].([]any)
		for _, it := range items {
			if r, _ := it.(map[string]any); r["id"] == e.schedule {
				listedReason = r["last_detail"] == "provider profile not found"
			}
		}
		if !listedReason {
			t.Fatal("the schedule list does not carry the last refusal reason")
		}
		if got := len(e.scheduleTokens()); got != 1 {
			t.Fatalf("a refused start minted: %d credentials", got)
		}

		// An administrator lists and stops any person's schedules, and changes none of them:
		// changing one is its owner's, with the rights creating one needs.
		all := e.s.do("GET", "/v1/m/sessions/schedules?owner=all", nil, http.StatusOK)
		found := false
		items, _ = all["items"].([]any)
		for _, it := range items {
			if r, _ := it.(map[string]any); r["id"] == e.schedule {
				found = r["last_detail"] == "provider profile not found"
			}
		}
		if !found {
			t.Fatal("the administrator's list of every schedule misses the owner's, or its reason")
		}
		e.s.do("PATCH", "/v1/m/sessions/schedules/"+e.schedule, map[string]any{"prompt": "something else"}, http.StatusForbidden)
		e.s.do("POST", "/v1/m/sessions/schedules/"+e.schedule+"/run-now", map[string]any{}, http.StatusForbidden)
		e.s.do("POST", "/v1/m/sessions/schedules/"+e.schedule+"/pause", map[string]any{}, http.StatusOK)
		e.membership(func(m *model.Membership) { m.Role = auth.RoleViewer })
		code, _, raw := e.as(e.ownerTok, "PATCH", "/v1/m/sessions/schedules/"+e.schedule, map[string]any{"prompt": "something else"})
		if code != http.StatusForbidden {
			t.Fatalf("a viewer changes their schedule = %d %s, want 403", code, raw)
		}
		// Deleted: the worker finds nothing to start, and mints nothing.
		e.s.do("DELETE", "/v1/m/sessions/schedules/"+e.schedule, nil, http.StatusOK)
		if err := e.s.eng.sessionsMod.ScheduleWorker().RunOnce(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := len(e.scheduleTokens()); got != 1 {
			t.Fatalf("a deleted schedule minted: %d credentials", got)
		}
	})
}

// The session a schedule started for its owner ends with the owner's rights, the way their own
// session does (journey 2): removal, suspension, a disabled account, confinement to another
// department and the emergency stop each end it at once, and withdraw its credential; the
// worker's next start is refused, and a schedule whose owner is gone is retired with its reason.
func TestScheduledSessionEndsWithItsOwnersRights(t *testing.T) {
	cases := []struct {
		name   string
		change func(e *scheduleOwnerEngine)
		// retired: the next start retires the schedule (the owner is gone).
		retired bool
	}{
		{name: "removed", retired: true, change: func(e *scheduleOwnerEngine) {
			deprovisionMember(e.t, e.s.eng.authr, principalOfToken(e.t, e.s.eng.authr, adminTokenOf(e)), e.tenant, e.owner)
		}},
		// A suspension can be lifted: the schedule stays, and each start is refused with why.
		{name: "suspended", change: func(e *scheduleOwnerEngine) {
			if err := e.s.eng.store.AuthMutate(e.t.Context(), func(as store.AuthScope) error {
				_, err := as.TenantExclusions().Create(e.t.Context(), model.TenantExclusion{UserID: e.owner, TargetTenantID: e.tenant, Kind: model.ExclusionSuspend, CreatedBy: "fixture"})
				return err
			}); err != nil {
				e.t.Fatal(err)
			}
		}},
		{name: "account disabled", retired: true, change: func(e *scheduleOwnerEngine) {
			if err := e.s.eng.store.AuthMutate(e.t.Context(), func(as store.AuthScope) error {
				u, err := as.Users().Get(e.t.Context(), e.owner)
				if err != nil {
					return err
				}
				u.Status = model.StatusInactive
				_, err = as.Users().Update(e.t.Context(), u)
				return err
			}); err != nil {
				e.t.Fatal(err)
			}
		}},
		// The folder was granted to them by name, and that is taken back with the move: they hold
		// no right to start a session in it from the department they are in now.
		{name: "confined to another department", change: func(e *scheduleOwnerEngine) {
			e.moveElsewhere()
			e.takeGrantsBack()
		}},
		{name: "emergency stop", change: func(e *scheduleOwnerEngine) {
			code, _, raw := doDemoViewJSON(e.t, e.s.eng.api.Handler(), "POST", "/v1/m/governance/killswitch", adminTokenOf(e), e.s.tenant, map[string]any{"scope_kind": "estate", "reason": "schedule proof"})
			if code != http.StatusCreated && code != http.StatusOK {
				e.t.Fatalf("engage the emergency stop = %d %s", code, raw)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			forEachScheduleEngine(t, func(t *testing.T, db store.Config) {
				e := newScheduleOwnerEngine(t, db)
				ref := e.started()
				c.change(e)
				reason := e.stoppedFor(ref)
				if reason == "" {
					t.Fatal("the stopped session records no reason")
				}
				eventually(t, "the run's credential withdrawn", func() bool { return e.scheduleTokens()[ref].Revoked })
				// A retired schedule is not started at all; any other one is refused with its
				// reason, which its own view shows.
				next := e.due()
				if (next == nil && !c.retired) || (next != nil && next["outcome"] == sessions.ScheduleOutcomeLaunched) {
					t.Fatalf("after %s the next start = %v, want it refused", c.name, next)
				}
				if got := len(e.scheduleTokens()); got != 1 {
					t.Fatalf("after %s the refused start minted: %d credentials", c.name, got)
				}
				var sched model.Record
				if err := e.s.eng.store.View(t.Context(), e.tenant, func(sc store.Scope) error {
					repo, err := sc.Ext("sessions.schedule")
					if err != nil {
						return err
					}
					sched, err = repo.Get(t.Context(), model.ID(e.schedule))
					return err
				}); err != nil {
					t.Fatal(err)
				}
				if retired := sched.String("state") == sessions.ScheduleStateOwnerRetired; retired != c.retired || sched.String("last_detail") == "" {
					t.Fatalf("after %s the schedule is %q with reason %q, want retired=%v with its reason", c.name, sched.String("state"), sched.String("last_detail"), c.retired)
				}
			})
		})
	}
}

// Revoking the owner's right to start sessions refuses the next start with its reason and mints
// nothing. (The running session is refused at its next use of the right, exactly as the owner's
// own session is: core/auth TestScheduledSessionEndsWithTheOwnersRightsAsTheirOwnSessionDoes.)
func TestScheduledStartRefusedOnceTheOwnerLostTheRight(t *testing.T) {
	forEachScheduleEngine(t, func(t *testing.T, db store.Config) {
		e := newScheduleOwnerEngine(t, db)
		ref := e.started()
		e.ownerDo("POST", "/v1/m/sessions/runs/"+ref+"/stop", map[string]any{}, http.StatusOK)
		e.membership(func(m *model.Membership) { m.Role = auth.RoleViewer })
		next := e.due()
		if next["outcome"] != sessions.ScheduleOutcomeDenied || next["detail"] != "owner no longer holds permission to launch sessions" {
			t.Fatalf("start after the right was revoked = %v", next)
		}
		if got := len(e.scheduleTokens()); got != 1 {
			t.Fatalf("the refused start minted: %d credentials", got)
		}
	})
}

// A schedule stored by 1.0.4 or 1.0.5 starts after the upgrade without being made again: its
// row lacks every column this release adds, and the next start goes through.
func TestScheduleFromAnEarlierReleaseStartsAfterTheUpgrade(t *testing.T) {
	forEachScheduleEngine(t, func(t *testing.T, db store.Config) {
		e := newScheduleOwnerEngine(t, db)
		if err := e.s.eng.Close(); err != nil {
			t.Fatal(err)
		}
		// The store as 1.0.5 left it: the schedule and session tables without the columns
		// this release adds.
		driver, dsn := "sqlite", filepath.Join(e.dir, "olivares.db")
		if db.Engine == store.EnginePostgres {
			driver, dsn = "pgx", db.OwnerDSN
		}
		raw, err := sql.Open(driver, dsn)
		if err != nil {
			t.Fatal(err)
		}
		for _, stmt := range []string{
			"ALTER TABLE sessions_schedule DROP COLUMN last_detail",
			"ALTER TABLE sessions_schedule DROP COLUMN approved_plan",
			"ALTER TABLE sessions_run DROP COLUMN started_by_schedule_ref",
			"ALTER TABLE sessions_run DROP COLUMN started_by_schedule_name",
		} {
			if _, err := raw.ExecContext(t.Context(), stmt); err != nil {
				t.Fatalf("%s: %v", stmt, err)
			}
		}
		_ = raw.Close()
		s := bootScheduleEngine(t, e.dir, e.s.tenant, db)
		e.departmentEngine = departmentEngine{t: t, s: s, tenant: model.TenantID(s.tenant)}
		e.ownerTok = e.login(scheduleOwnerEmail)
		ref := e.started()
		if b, _ := e.ownerDo("GET", "/v1/m/sessions/runs/"+ref, nil, http.StatusOK)["started_by_schedule"].(map[string]any); b["schedule_id"] != e.schedule {
			t.Fatal("the upgraded store's scheduled session does not name its schedule")
		}
	})
}

// A start a limit skips is recorded with its reason on both stores. The authored migration of
// the run history still lists the six outcomes of its first draft; the table comes from the
// module's descriptor, which has no such list, and this holds it so: a store that refused an
// outcome would lose the record of the skip and the pause that three budget skips cause.
func TestScheduleSkipsAreRecordedOnBothStores(t *testing.T) {
	forEachScheduleEngine(t, func(t *testing.T, db store.Config) {
		e := newScheduleOwnerEngine(t, db)
		e.ownerDo("PATCH", "/v1/m/sessions/schedules/"+e.schedule, map[string]any{"max_fires_per_day": 1}, http.StatusOK)
		ref := e.started()
		e.ownerDo("POST", "/v1/m/sessions/runs/"+ref+"/stop", map[string]any{}, http.StatusOK)
		next := e.due()
		if next["outcome"] != sessions.ScheduleOutcomeSkippedRateLimit || next["detail"] == "" {
			t.Fatalf("second start of a schedule with one start a day = %v, want it skipped with its reason", next)
		}
		sched := e.ownerDo("GET", "/v1/m/sessions/schedules/"+e.schedule, nil, http.StatusOK)
		if sched["last_outcome"] != sessions.ScheduleOutcomeSkippedRateLimit || sched["last_detail"] != next["detail"] {
			t.Fatalf("the schedule shows %v / %v, want the skip and its reason", sched["last_outcome"], sched["last_detail"])
		}
		for i, outcome := range []string{
			sessions.ScheduleOutcomeLaunched, sessions.ScheduleOutcomeSkippedOverlap, sessions.ScheduleOutcomeSkippedKillSwitch,
			sessions.ScheduleOutcomeSkippedEdition, sessions.ScheduleOutcomeSkippedRateLimit, sessions.ScheduleOutcomeSkippedConcurrencyLimit,
			sessions.ScheduleOutcomeSkippedBudget, sessions.ScheduleOutcomeSkippedCircuitOpen, sessions.ScheduleOutcomeDenied, sessions.ScheduleOutcomeError,
		} {
			if err := e.s.eng.store.Mutate(t.Context(), e.tenant, func(sc store.Scope) error {
				repo, err := sc.Ext("sessions.schedule_run")
				if err != nil {
					return err
				}
				_, err = repo.Create(t.Context(), model.Record{
					"schedule_id": e.schedule, "scheduled_for": fmt.Sprintf("fixture:%d", i), "run_ref": "", "outcome": outcome,
					"detail": "", "fired_at": model.NewTimestamp(time.Now()).String(),
				})
				return err
			}); err != nil {
				t.Errorf("the store refuses the outcome %s: %v", outcome, err)
			}
		}
	})
}

func adminTokenOf(e *scheduleOwnerEngine) string {
	e.t.Helper()
	code, out, raw := doDemoViewJSON(e.t, e.s.eng.api.Handler(), "POST", "/v1/auth/login", "", "", map[string]any{"email": "dormant@olivares.ai", "password": "fixture-password-2026!"})
	if code != http.StatusOK {
		e.t.Fatalf("admin login = %d %s", code, raw)
	}
	tok, _ := out["token"].(string)
	return tok
}
