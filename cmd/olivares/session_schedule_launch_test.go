// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/approvalcore"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
)

// holdGrantEdition makes the live license edition this build reads (thisEdition.grantEdition)
// answer edition for the rest of the test, as an activated license of that edition does.
func holdGrantEdition(t *testing.T, edition string) {
	t.Helper()
	saved := thisEdition.grantEdition
	thisEdition.grantEdition = func() string { return edition }
	t.Cleanup(func() { thisEdition.grantEdition = saved })
}

// holdEngineer makes this build answer as an Engineer license does for the rest of the test:
// the edition's route gate, the live license edition, and, in the paid build, its
// registered-route gate, which otherwise reads the installed license.
func holdEngineer(t *testing.T) {
	t.Helper()
	holdEdition(t, license.EditionEngineer)
	holdGrantEdition(t, license.EditionEngineer)
	if saved := thisEdition.registeredRouteGate; saved != nil {
		thisEdition.registeredRouteGate = func(method, pattern string) error {
			return api.EditionRouteRefusal(license.EditionEngineer, method, pattern)
		}
		t.Cleanup(func() { thisEdition.registeredRouteGate = saved })
	}
}

// A recurring session schedule (K3, Olivares AI Engineer) starts a session as its owner, the
// person who made it, through the same launch gate a person's own start passes: on run-now and
// when it is due. Real boot, API, worker, run controller and launch gate; a protocol stub for the
// CLI. Before the fix both starts were refused with «a scheduled launch needs its approved period»,
// the approval of an orchestration cron period, which a session schedule never has.
func TestSessionScheduleStartsASessionThroughTheRealLaunchGate(t *testing.T) {
	holdEngineer(t)
	s := bootStubSessionEngineAs(t, true, false)
	ctx := context.Background()
	tenant := model.TenantID(s.tenant)

	ws := s.do("POST", "/v1/m/sessions/workspaces", map[string]any{"root_path": s.folder, "name": "folder"}, http.StatusCreated)
	profile := s.do("POST", "/v1/m/sessions/provider-profiles", map[string]any{"driver": "claude", "config_home": s.home, "user_home": s.home, "auth_source": "provider_account_home", "display_name": "stub"}, http.StatusCreated)
	sched := s.do("POST", "/v1/m/sessions/schedules", map[string]any{
		"name": "Every 5", "driver": "claude", "schedule_kind": "interval", "interval_seconds": 300,
		"prompt": "say hello", "workspace_ref": ws["workspace_ref"], "provider_ref": profile["profile_ref"],
	}, http.StatusCreated)
	id, _ := sched["id"].(string)
	if id == "" {
		t.Fatalf("schedule = %v, want an id", sched)
	}

	// Run now: the owner's start goes through the real gate and a session runs.
	run := s.do("POST", "/v1/m/sessions/schedules/"+id+"/run-now", map[string]any{}, http.StatusOK)
	nowRef, _ := run["run_ref"].(string)
	if run["outcome"] != sessions.ScheduleOutcomeLaunched || nowRef == "" {
		t.Fatalf("run-now = %v, want outcome launched with a run_ref", run)
	}
	expectScheduledSession(t, s, nowRef)

	// Due: the schedule's next start is in the past, and the worker's pass starts it. On a
	// profile of its own: the stub reports one session id, which a profile binds once.
	home2 := t.TempDir()
	second := s.do("POST", "/v1/m/sessions/provider-profiles", map[string]any{"driver": "claude", "config_home": home2, "user_home": home2, "auth_source": "provider_account_home", "display_name": "stub 2"}, http.StatusCreated)
	s.do("PATCH", "/v1/m/sessions/schedules/"+id, map[string]any{"provider_ref": second["profile_ref"]}, http.StatusOK)
	if err := s.eng.store.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext("sessions.schedule")
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, model.ID(id))
		if err != nil {
			return err
		}
		rec["next_run_at"] = model.NewTimestamp(time.Now().Add(-time.Minute)).String()
		_, err = repo.Update(ctx, rec)
		return err
	}); err != nil {
		t.Fatalf("make the schedule due: %v", err)
	}
	if err := s.eng.sessionsMod.ScheduleWorker().RunOnce(ctx); err != nil {
		t.Fatalf("worker pass: %v", err)
	}
	var dueRef string
	eventually(t, "the due start's record", func() bool {
		runs := s.do("GET", "/v1/m/sessions/schedules/"+id+"/runs", nil, http.StatusOK)
		items, _ := runs["items"].([]any)
		for _, it := range items {
			r, _ := it.(map[string]any)
			if r["run_ref"] != nowRef && r["outcome"] != nil {
				if r["outcome"] != sessions.ScheduleOutcomeLaunched {
					t.Fatalf("due start = %v, want outcome launched", r)
				}
				dueRef, _ = r["run_ref"].(string)
				return true
			}
		}
		return false
	})
	expectScheduledSession(t, s, dueRef)

	// A start that is rightly refused is recorded with its own reason, the one POST /runs gives
	// the owner for the same start, not as a refusal of the owner's rights. A profile that does
	// not exist is refused when the schedule is saved; one removed after that is refused at the
	// start.
	gone := "ppf_" + model.NewID().String()
	s.do("PATCH", "/v1/m/sessions/schedules/"+id, map[string]any{"provider_ref": gone}, http.StatusBadRequest)
	if err := s.eng.store.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext("sessions.schedule")
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, model.ID(id))
		if err != nil {
			return err
		}
		rec["provider_ref"] = gone
		_, err = repo.Update(ctx, rec)
		return err
	}); err != nil {
		t.Fatalf("remove the schedule's profile: %v", err)
	}
	s.do("POST", "/v1/m/sessions/schedules/"+id+"/run-now", map[string]any{}, http.StatusNotFound)
	detail := s.do("GET", "/v1/m/sessions/schedules/"+id, nil, http.StatusOK)
	runs, _ := detail["runs"].([]any)
	found := false
	for _, it := range runs {
		r, _ := it.(map[string]any)
		if r["outcome"] == sessions.ScheduleOutcomeDenied {
			found = true
			if r["detail"] != "provider profile not found" {
				t.Errorf("refused start detail = %q, want the launch's own reason «provider profile not found»", r["detail"])
			}
		}
	}
	if !found {
		t.Fatalf("no refused start recorded: %v", runs)
	}
}

// expectScheduledSession checks that ref is a live session whose CLI started (its init frame
// went through the bridge), then stops it.
func expectScheduledSession(t *testing.T, s stubSessionEngine, ref string) {
	t.Helper()
	if ref == "" {
		t.Fatal("no session reference")
	}
	got := s.do("GET", "/v1/m/sessions/runs/"+ref, nil, http.StatusOK)
	// A live session reads running, or idle once its first turn has ended (runtime_ports.go stateIdle).
	if got["state"] != "running" && got["state"] != "idle" {
		t.Fatalf("scheduled session %s state = %v, want a live session (running or idle): %v", ref, got["state"], got)
	}
	last := ""
	eventually(t, "the stub's init frame", func() bool {
		got := s.do("GET", "/v1/m/sessions/runs/"+ref, nil, http.StatusOK)
		if state := fmt.Sprintf("%v/%v", got["state"], got["reason"]); state != last {
			t.Logf("scheduled session %s: %s", ref, state)
			last = state
		}
		if got["state"] != "running" && got["state"] != "idle" && got["state"] != "pending" {
			t.Fatalf("scheduled session %s ended before its CLI started: %v", ref, got)
		}
		return got["claude_session_id"] == "dormant-stub"
	})
	s.do("POST", "/v1/m/sessions/runs/"+ref+"/stop", map[string]any{}, http.StatusOK)
}

// The governed cron schedules of orchestration (Olivares AI Business) keep their two-person rule:
// a launch that carries a schedule's provenance starts only on the approval a second administrator
// granted for that period, whatever else it carries. A person's credential on it, the reference of
// a session schedule, or no agent at all do not stand in for that approval. Nothing outside this
// process sets LaunchIntent.Schedule (it is not serialized, and CreateRunParams keeps it unexported),
// and a session schedule's launch carries none: it is the owner's own start and passes every check
// a person's start passes, so there is no label that skips the gate.
func TestScheduledCronLaunchStillNeedsItsApprovedPeriod(t *testing.T) {
	ctx := context.Background()
	tenant := model.TenantID("t1")
	person := auth.ScopedPrincipal(model.ID("u1"), "Ana", tenant, "admin")
	for _, status := range []string{nbPending, approvalcore.Rejected, ""} {
		gate := &sessionLaunchGate{bridge: &scheduleApprovals{status: status}}
		for name, intent := range map[string]sessions.LaunchIntent{
			"cron fire without an approval": {Actor: "agent:a1", AgentRef: "a1", RunRef: "r1",
				Schedule: &sessions.ScheduledLaunch{ScheduleRef: "sched-1"}},
			"cron fire whose period is not approved": {Actor: "agent:a1", AgentRef: "a1", RunRef: "r2",
				Schedule: &sessions.ScheduledLaunch{ScheduleRef: "sched-1", ApprovalRef: "apr-1", PlanHash: "plan"}},
			"cron fire carrying a person": {Actor: person.Actor(), ActorKind: person.ActorKind(), RunRef: "r3",
				LauncherPrincipal: person, Schedule: &sessions.ScheduledLaunch{ScheduleRef: "sched-1"}},
			"cron fire naming a session schedule": {Actor: person.Actor(), ActorKind: person.ActorKind(), RunRef: "r4",
				LauncherPrincipal: person, Schedule: &sessions.ScheduledLaunch{ScheduleRef: model.NewID().String()}},
		} {
			dec, err := gate.Authorize(ctx, tenant, intent)
			if err != nil {
				t.Fatalf("%s (%q): %v", name, status, err)
			}
			if dec.Allowed || dec.Reason != "a scheduled launch needs its approved period (deny-closed)" {
				t.Errorf("%s (%q) = %+v, want refused for its approved period", name, status, dec)
			}
		}
	}
	// The approved period, and only it, lets the cron fire through.
	approved := &sessionLaunchGate{bridge: &scheduleApprovals{status: nbApproved}}
	dec, err := approved.Authorize(ctx, tenant, sessions.LaunchIntent{Actor: "agent:a1", AgentRef: "a1", RunRef: "r5",
		Schedule: &sessions.ScheduledLaunch{ScheduleRef: "sched-1", ApprovalRef: "apr-1", PlanHash: "plan"}})
	if err != nil || !dec.Allowed {
		t.Fatalf("approved cron fire = %+v, %v; want allowed", dec, err)
	}
}
