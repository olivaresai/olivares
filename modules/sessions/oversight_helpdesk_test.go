// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance/testsupport"
)

// The helpdesk under Business oversight: a viewer granted the organization's member directory
// (user:read) finds the person, and no account list beyond the organization's. Granted the
// read of what sessions are (sessions:oversight:read) and their stop (sessions:stop:write), it
// finds another person's session in the list and reads what it is, and
// stops it, and the stop is in the record as an act under oversight. It reads none of the
// session's words, output or changes, and types into it nothing. Finding and stopping follow
// one rule: a viewer who holds the stop and reaches the session in no way gets the 404 an
// unknown session gets for both, and without oversight so does the helpdesk.
func TestTheHelpdeskFindsAndStopsAnotherPersonsSessionAndReadsNoneOfIt(t *testing.T) {
	ctx := context.Background()
	f := newStreamConfinementFixtureScoped(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, nil, nil)
	admin := f.adminLogin()
	tenant := f.createOrg(admin, "helpdesk")
	workspace, _ := launchTargetWorkspaces(t, f.m, tenant)
	developer := f.memberAs(t, admin, tenant, "developer@helpdesk.test", "", auth.RoleEditor)
	helpdesk := f.memberAs(t, admin, tenant, "helpdesk@helpdesk.test", "", auth.RoleViewer)
	stopper := f.memberAs(t, admin, tenant, "stopper@helpdesk.test", "", auth.RoleViewer)
	userOf := func(token string) string {
		t.Helper()
		p, err := f.authr.Authenticate(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		return p.UserID.String()
	}
	grant := func(user, action string) string {
		return `permit(principal in User::"` + user + `", action == Action::"` + action + `", resource);` + "\n"
	}
	// Asked before any store transaction below: the store of this fixture has one connection.
	developerID, helpdeskID, stopperID := userOf(developer), userOf(helpdesk), userOf(stopper)
	// Without the directory read a viewer lists nobody.
	if r := f.do("GET", "/v1/members", helpdesk, tenantHdr(tenant)); r.code != http.StatusForbidden {
		t.Fatalf("a viewer's member list = %d %s, want 403", r.code, r.raw)
	}
	testsupport.SeedCedar(t, f.st, tenant,
		grant(helpdeskID, "user:read")+
			grant(helpdeskID, "sessions:oversight:read")+
			grant(helpdeskID, "sessions:stop:write")+
			grant(stopperID, "sessions:stop:write"), f.gov)
	const ref = "run-of-the-developer"
	seedLaunchTargetRun(t, f.m, tenant, workspace, ref, nil, func(rec model.Record) {
		rec[colRunLauncherUserID] = developerID
	})
	hdr := tenantHdr(tenant)
	get := func(path, token string) resp {
		t.Helper()
		return f.do("GET", "/v1/m/sessions/"+path, token, hdr)
	}
	stop := func(token string) resp {
		t.Helper()
		return f.do("POST", "/v1/m/sessions/runs/"+ref+"/stop", token, hdr)
	}
	stillRunning := func(what string) {
		t.Helper()
		if d, err := f.m.getRun(ctx, tenant, ref); err != nil || d.State != stateRunning {
			t.Fatalf("%s: the session is %q (%v), want it still running", what, d.State, err)
		}
	}

	// The helpdesk finds the person in the organization's member directory, and the grant
	// reaches no account list beyond the organization's: those are the system's.
	if r := f.do("GET", "/v1/members", helpdesk, hdr); r.code != http.StatusOK || !strings.Contains(r.raw, "developer@helpdesk.test") {
		t.Fatalf("the helpdesk's member list = %d %s, want the developer", r.code, r.raw)
	}
	for _, path := range []string{"/v1/users", "/v1/users/superadmins"} {
		if r := f.do("GET", path, helpdesk, hdr); r.code != http.StatusForbidden {
			t.Fatalf("the helpdesk's GET %s = %d %s, want 403", path, r.code, r.raw)
		}
	}

	// Oversight on.
	f.m.rt.SteerOthers = steerOthersLicensed
	if r := get("runs", helpdesk); r.code != http.StatusOK || !strings.Contains(r.raw, ref) {
		t.Fatalf("the helpdesk's list = %d %s, want the developer's session", r.code, r.raw)
	}
	if r := get("runs/"+ref, helpdesk); r.code != http.StatusOK || r.body["run_ref"] != ref {
		t.Fatalf("the helpdesk's read of the session = %d %s, want what it is", r.code, r.raw)
	}
	for _, path := range []string{"/messages", "/messages?text=1&role=all", "/outputs", "/changes", "/events", "/activity"} {
		if r := get("runs/"+ref+path, helpdesk); r.code != http.StatusNotFound {
			t.Fatalf("the helpdesk's GET %s = %d %s, want 404: the session's content stays its launcher's", path, r.code, r.raw)
		}
	}
	if r := f.doJSON("POST", "/v1/m/sessions/runs/"+ref+"/input", helpdesk, map[string]any{"text": "hello"}, hdr); r.code < 400 {
		t.Fatalf("the helpdesk typed into the session: %d %s", r.code, r.raw)
	}
	// The stop permission alone reaches nothing: the stop answers as the read does.
	if r := get("runs/"+ref, stopper); r.code != http.StatusNotFound {
		t.Fatalf("a viewer with the stop's read of the session = %d %s, want 404", r.code, r.raw)
	}
	if r := stop(stopper); r.code != http.StatusNotFound {
		t.Fatalf("a viewer with the stop stopped a session it cannot read: %d %s, want 404", r.code, r.raw)
	}
	stillRunning("after the refused stop")

	// Oversight off: the helpdesk reaches nothing either.
	f.m.rt.SteerOthers = nil
	if r := get("runs", helpdesk); strings.Contains(r.raw, ref) {
		t.Fatalf("the helpdesk's list without oversight holds the developer's session: %s", r.raw)
	}
	if r := get("runs/"+ref, helpdesk); r.code != http.StatusNotFound {
		t.Fatalf("the helpdesk's read without oversight = %d %s, want 404", r.code, r.raw)
	}
	if r := stop(helpdesk); r.code != http.StatusNotFound {
		t.Fatalf("the helpdesk's stop without oversight = %d %s, want 404", r.code, r.raw)
	}
	stillRunning("after the stop without oversight")

	// Oversight on: the helpdesk stops it, in the record as an act under oversight.
	f.m.rt.SteerOthers = steerOthersLicensed
	if r := stop(helpdesk); r.code != http.StatusOK {
		t.Fatalf("the helpdesk's stop = %d %s, want 200", r.code, r.raw)
	}
	if d, err := f.m.getRun(ctx, tenant, ref); err != nil || d.State == stateRunning {
		t.Fatalf("after the helpdesk's stop the session is %q (%v)", d.State, err)
	}
	acts := 0
	if err := f.st.View(ctx, tenant, func(sc store.Scope) error {
		return sc.Audit().Walk(ctx, 0, func(ev model.AuditEvent) error {
			if ev.Action == auditRunOversightAct && strings.HasSuffix(ev.Actor, helpdeskID) {
				acts++
			}
			return nil
		})
	}); err != nil {
		t.Fatal(err)
	}
	if acts != 1 {
		t.Fatalf("the record holds %d acts of the helpdesk under oversight, want its stop", acts)
	}
}

// The helpdesk reads what a live session is (its state, tool, folder, times and cost), never
// what it touches: under Business oversight the live list, one row by its live_ref, the legacy
// row by its session ref and the live stream give it another person's row, and a row the plane
// only observes, without current_resource (the file or command line a tool is on), summary or
// goal, and the ports a session's tools listen on (GET /runs/{ref}/preview) answer the 404 of a
// session not reached. The person who started the session reads all of it on their own row.
func TestTheHelpdeskSeesWhatALiveSessionIsNeverWhatItTouches(t *testing.T) {
	ctx := context.Background()
	f := newStreamConfinementFixtureScoped(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, nil, nil)
	admin := f.adminLogin()
	tenant := f.createOrg(admin, "helpdesk-live")
	workspace, _ := launchTargetWorkspaces(t, f.m, tenant)
	developer := f.memberAs(t, admin, tenant, "developer@helpdesk-live.test", "", auth.RoleEditor)
	helpdesk := f.memberAs(t, admin, tenant, "helpdesk@helpdesk-live.test", "", auth.RoleViewer)
	userOf := func(token string) string {
		t.Helper()
		p, err := f.authr.Authenticate(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		return p.UserID.String()
	}
	developerID, helpdeskID := userOf(developer), userOf(helpdesk)
	testsupport.SeedCedar(t, f.st, tenant,
		`permit(principal in User::"`+helpdeskID+`", action == Action::"sessions:oversight:read", resource);`+"\n", f.gov)
	const ref, devSession, observedSession = "run-of-the-developer", "developer-live-session", "observed-live-session"
	seedLaunchTargetRun(t, f.m, tenant, workspace, ref, nil, func(rec model.Record) {
		rec[colRunLauncherUserID] = developerID
	})
	seedRow := func(sessionRef, runRef, resource string) string {
		t.Helper()
		var id string
		if err := f.st.Mutate(ctx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(liveKind)
			if err != nil {
				return err
			}
			at := model.NewTimestamp(time.Now()).String()
			rec := model.Record{colSessionRef: sessionRef, colInputTokens: int64(0), colOutputTokens: int64(0),
				colCostMicroUSD: int64(0), colEventCount: int64(0), colToolCalls: int64(0),
				colFirstEventAt: at, colLastEventAt: at, colCurrentTool: "Read", colCurrentRes: resource,
				colSummary: "summary of " + sessionRef, colGoal: "goal of " + sessionRef}
			if runRef != "" {
				rec[colLiveRunRef] = runRef
			}
			created, err := repo.Create(ctx, rec)
			id = created.String(model.ColID)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	devLive := seedRow(devSession, ref, "/home/developer/payroll.xlsx")
	observedLive := seedRow(observedSession, "", "/srv/observed/contract.docx")
	hdr := tenantHdr(tenant)
	get := func(path, token string) resp {
		t.Helper()
		return f.do("GET", "/v1/m/sessions/"+path, token, hdr)
	}
	structureOnly := func(what string, row map[string]any) {
		t.Helper()
		if row == nil {
			t.Fatalf("%s: the row is not there, want it listed for what it is", what)
		}
		for _, field := range []string{"current_resource", "summary", "goal"} {
			if v, ok := row[field]; ok {
				t.Errorf("%s: %s = %v, want it withheld from the helpdesk", what, field, v)
			}
		}
		if row["current_action"] != "Read" {
			t.Errorf("%s: current_action = %v, want the tool it runs (what the session is)", what, row["current_action"])
		}
	}

	f.m.rt.SteerOthers = steerOthersLicensed
	list := get("live", helpdesk)
	if list.code != http.StatusOK {
		t.Fatalf("the helpdesk's live list = %d %s", list.code, list.raw)
	}
	items := liveItemsOf(list)
	structureOnly("GET /live, the developer's row", items[devLive])
	structureOnly("GET /live, an observed row", items[observedLive])
	if r := get("live/by-id/"+devLive, helpdesk); r.code != http.StatusOK {
		t.Fatalf("the helpdesk's GET /live/by-id = %d %s", r.code, r.raw)
	} else {
		structureOnly("GET /live/by-id/{live_ref}", r.body)
	}
	if r := get("live/"+devSession, helpdesk); r.code != http.StatusOK {
		t.Fatalf("the helpdesk's GET /live/{ref} = %d %s", r.code, r.raw)
	} else {
		structureOnly("GET /live/{ref}", r.body)
	}
	if r := get("runs/"+ref+"/preview", helpdesk); r.code != http.StatusNotFound {
		t.Errorf("the helpdesk's GET /runs/{ref}/preview = %d %s, want 404: the ports are what runs inside the session", r.code, r.raw)
	}
	for _, r := range []resp{get("live", helpdesk), get("live/by-id/"+devLive, helpdesk)} {
		if strings.Contains(r.raw, "payroll.xlsx") || strings.Contains(r.raw, "contract.docx") {
			t.Errorf("a live answer to the helpdesk names a file a session touched: %s", r.raw)
		}
	}

	// The stream sends the helpdesk the same rows, with the same fields withheld.
	reader := streamConnected(t, f.get(t, "stream", helpdesk, tenant))
	f.m.broker.publish(liveSnapshot{tenant: tenant, dto: liveDTO{LiveRef: devLive, RunRef: ref, CurrentAction: "Read",
		CurrentResource: "s6-developer-file", Summary: "s6-developer-summary", Goal: "s6-developer-goal"}})
	f.m.broker.publish(liveSnapshot{tenant: tenant, dto: liveDTO{LiveRef: observedLive, CurrentAction: "Read",
		CurrentResource: "s6-observed-file", Summary: "s6-observed-summary"}})
	for _, what := range []string{"the developer's frame", "an observed frame"} {
		dto := streamSession(t, reader)
		if dto.CurrentResource != "" || dto.Summary != "" || dto.Goal != "" || dto.CurrentAction != "Read" {
			t.Errorf("%s to the helpdesk = %+v, want the tool and none of current_resource, summary, goal", what, dto)
		}
	}

	// The person who started the session reads all of it on their own row.
	mine := liveItemsOf(get("live", developer))[devLive]
	if mine == nil || mine["current_resource"] != "/home/developer/payroll.xlsx" || mine["summary"] != "summary of "+devSession {
		t.Errorf("the developer's own live row = %v, want its current_resource and summary", mine)
	}
	if r := get("runs/"+ref+"/preview", developer); r.code == http.StatusNotFound {
		t.Errorf("the developer's GET /runs/{ref}/preview = 404: the route does not reach their own session")
	}
}
