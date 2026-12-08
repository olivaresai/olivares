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

// COURSE: «person A cannot read or use B's … session, transcript …», tried from the portal and
// the API; journey 8 gives the Business administrator «who used what: sessions, tools, folders,
// connections and cost». An owner under Business oversight lists a Developer's session, live
// and once it has exited, and reads what it is, and none of its words: not the title cut from
// its first message, not its last message, not its transcript, not its output, and a search
// finds none of them. The Developer reads all of it.
func TestAnOwnerUnderOversightSeesWhoUsedWhatAndNoneOfADevelopersWords(t *testing.T) {
	f := lastMessageFixture(t, messagesTranscript, nil)
	const lastWords = "PostgreSQL needs a separate down migration."
	const transcriptWords = "Here is the plan."
	f.liveRowOfRun(t, f.admin, f.hdr)
	developer := f.h.userToken(f.admin, f.tenant, "developer@acme.test", auth.RoleEditor)
	owner := f.h.userToken(f.admin, f.tenant, "owner@acme.test", auth.RoleOwner)
	launchedBy(t, f.h, f.tenant, developer, f.runRef)
	f.m.rt.SteerOthers = steerOthersLicensed

	titled := f.h.doJSON("POST", "/v1/m/sessions/runs/"+f.runRef+"/title", developer, map[string]any{}, f.hdr)
	title, _ := titled.body["title"].(string)
	if titled.code != http.StatusOK || title == "" {
		t.Fatalf("the Developer's title = %d %s", titled.code, titled.raw)
	}
	words := []string{title, lastWords, transcriptWords, "Plan the migration"}
	noWords := func(t *testing.T, what, raw string) {
		t.Helper()
		for _, w := range words {
			if strings.Contains(raw, w) {
				t.Fatalf("%s carries the Developer's words %q: %s", what, w, raw)
			}
		}
	}

	check := func(t *testing.T, state string) {
		list := f.h.do("GET", "/v1/m/sessions/runs", owner, f.hdr)
		if list.code != http.StatusOK || !strings.Contains(list.raw, f.runRef) {
			t.Fatalf("%s: the owner's list = %d %s, want the session listed", state, list.code, list.raw)
		}
		noWords(t, state+": the owner's list", list.raw)
		one := f.h.do("GET", "/v1/m/sessions/runs/"+f.runRef, owner, f.hdr)
		if one.code != http.StatusOK || one.body["run_ref"] != f.runRef {
			t.Fatalf("%s: the owner's read of the session = %d %s, want its metadata", state, one.code, one.raw)
		}
		noWords(t, state+": the owner's read of the session", one.raw)
		// The conversation surfaces it would refuse are not offered to the owner either: the
		// run says it is not read, in the list and in the read of it (showContent).
		if one.body["reads_conversation"] != false || one.body["reads_agent_transcripts"] != false {
			t.Fatalf("%s: the owner's read offers the Developer's conversation: %s", state, one.raw)
		}
		items, _ := list.body["items"].([]any)
		for _, item := range items {
			if row, _ := item.(map[string]any); row["run_ref"] == f.runRef && row["reads_conversation"] != false {
				t.Fatalf("%s: the owner's list offers the Developer's conversation: %v", state, row)
			}
		}
		for _, path := range []string{"/messages?text=1&role=all", "/messages", "/events", "/activity", "/queue", "/checkpoints", "/outputs", "/changes"} {
			r := f.h.do("GET", "/v1/m/sessions/runs/"+f.runRef+path, owner, f.hdr)
			if r.code != http.StatusNotFound {
				t.Fatalf("%s: the owner's GET %s = %d %s, want 404", state, path, r.code, r.raw)
			}
			noWords(t, state+": the owner's GET "+path, r.raw)
		}
		for _, q := range []string{"plan", "postgresql"} {
			r := f.h.do("GET", "/v1/search?q="+q, owner, f.hdr)
			if strings.Contains(r.raw, f.runRef) {
				t.Fatalf("%s: the owner's search for %q found the Developer's session by its words: %s", state, q, r.raw)
			}
		}
		mine := f.h.do("GET", "/v1/m/sessions/runs/"+f.runRef, developer, f.hdr)
		if mine.code != http.StatusOK || mine.body["title"] != title || mine.body["reads_conversation"] != true {
			t.Fatalf("%s: the Developer's own read = %d %s, want the title", state, mine.code, mine.raw)
		}
		said := f.h.do("GET", "/v1/m/sessions/runs/"+f.runRef+"/messages?text=1&role=all", developer, f.hdr)
		if said.code != http.StatusOK || !strings.Contains(said.raw, transcriptWords) {
			t.Fatalf("%s: the Developer's own transcript = %d %s", state, said.code, said.raw)
		}
	}

	live := f.h.do("GET", "/v1/m/sessions/live", owner, f.hdr)
	if live.code != http.StatusOK || !strings.Contains(live.raw, f.runRef) {
		t.Fatalf("the owner's live list = %d %s, want the live session listed", live.code, live.raw)
	}
	noWords(t, "the owner's live list", live.raw)
	if !strings.Contains(live.raw, `"last_message_withheld":true`) {
		t.Fatalf("the owner's live list does not say the last message is withheld: %s", live.raw)
	}
	check(t, "live")

	if r := f.h.do("POST", "/v1/m/sessions/runs/"+f.runRef+"/stop", developer, f.hdr); r.code >= 300 {
		t.Fatalf("the Developer's stop = %d %s", r.code, r.raw)
	}
	waitFor(t, "the session to exit", func() bool {
		d, _ := f.m.getRun(context.Background(), f.tenant, f.runRef)
		return d.State != stateRunning
	})
	check(t, "exited")
}

// Releasing another person's session under oversight clears its queue without returning the
// messages the launcher had lined up: queue text is session content and stays the launcher's.
func TestCleanupUnderOversightDoesNotDiscloseQueuedMessages(t *testing.T) {
	f := newSteeringFixture(t)
	f.m.rt.SteerOthers = steerOthersLicensed
	const marker = "private queued follow-up"
	seed := func(launcher string) string {
		t.Helper()
		ref := f.launch(launcher)
		if got := f.do(launcher, ref, steeringCall{"stop", "POST", "/stop", nil}); got.code != http.StatusOK {
			t.Fatalf("stop = %d %s", got.code, got.raw)
		}
		if got := f.do(launcher, ref, steeringCall{"queue", "POST", "/queue", map[string]any{"text": marker}}); got.code != http.StatusCreated {
			t.Fatalf("queue = %d %s", got.code, got.raw)
		}
		return ref
	}

	other := seed(f.owner)
	if got := f.do(f.admin, other, steeringCall{"read queue", "GET", "/queue", nil}); got.code != http.StatusNotFound || strings.Contains(got.raw, marker) {
		t.Fatalf("administrator GET /queue = %d %s, want 404 without queued text", got.code, got.raw)
	}
	cleaned := f.do(f.admin, other, steeringCall{"cleanup", "POST", "/cleanup", nil})
	if cleaned.code != http.StatusOK || cleaned.body["state"] != stateCleaned {
		t.Fatalf("administrator POST /cleanup = %d %s, want 200 cleaned", cleaned.code, cleaned.raw)
	}
	if cleaned.body["discarded_queue"] != nil || strings.Contains(cleaned.raw, marker) {
		t.Fatalf("administrator POST /cleanup disclosed queued messages: %s", cleaned.raw)
	}

	// The person who launched the session still receives their own waiting messages on cleanup.
	own := seed(f.owner)
	ownCleaned := f.do(f.owner, own, steeringCall{"cleanup", "POST", "/cleanup", nil})
	assertCleanupQueue(t, ownCleaned, marker)
}

// Live session timelines record per-tool resource paths and titles. Under oversight, an
// administrator or helpdesk reader lists another person's live row without its words, and
// neither the scoped nor legacy timeline route serves another person's session timeline.
// Observed rows without a launching run remain readable by an administrator.
func TestOversightDoesNotReadAnotherPersonsLiveTimeline(t *testing.T) {
	ctx := context.Background()
	f := newStreamConfinementFixtureScoped(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, nil, nil)
	admin := f.adminLogin()
	tenant := f.createOrg(admin, "timeline-oversight")
	workspace, _ := launchTargetWorkspaces(t, f.m, tenant)
	developer := f.memberAs(t, admin, tenant, "developer@timeline.test", "", auth.RoleEditor)
	owner := f.memberAs(t, admin, tenant, "owner@timeline.test", "", auth.RoleOwner)
	helpdesk := f.memberAs(t, admin, tenant, "helpdesk@timeline.test", "", auth.RoleViewer)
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

	const runRef = "run-timeline-dev"
	const scopedSession = "scoped-dev-session"
	const legacySession = "legacy-dev-session"
	const observedSession = "observed-session"
	seedLaunchTargetRun(t, f.m, tenant, workspace, runRef, nil, func(rec model.Record) {
		rec[colRunLauncherUserID] = developerID
	})
	seedLiveAndTimeline := func(sessionRef, rRef, obsScope, resourceRef, title string) string {
		t.Helper()
		var liveID string
		if err := f.st.Mutate(ctx, tenant, func(sc store.Scope) error {
			liveRepo, err := sc.Ext(liveKind)
			if err != nil {
				return err
			}
			at := model.NewTimestamp(time.Now()).String()
			liveRec := model.Record{
				colSessionRef:   sessionRef,
				colInputTokens:  int64(10),
				colOutputTokens: int64(5),
				colCostMicroUSD: int64(0),
				colEventCount:   int64(1),
				colToolCalls:    int64(1),
				colFirstEventAt: at,
				colLastEventAt:  at,
				colCurrentTool:  "Read",
				colCurrentRes:   resourceRef,
			}
			if rRef != "" {
				liveRec[colLiveRunRef] = rRef
			}
			if obsScope != "" {
				liveRec[colObservationScope] = obsScope
			}
			created, err := liveRepo.Create(ctx, liveRec)
			if err != nil {
				return err
			}
			liveID = created.String(model.ColID)
			tlRepo, err := sc.Ext(timelineKind)
			if err != nil {
				return err
			}
			tlRec := model.Record{
				colTLSessionRef: sessionRef,
				colTLAt:         at,
				colTLKind:       tlTool,
				colTLToolRef:    "Read",
				colTLResource:   resourceRef,
				colTLTitle:      title,
			}
			if obsScope != "" {
				tlRec[colTLLiveRef] = liveID
			}
			_, err = tlRepo.Create(ctx, tlRec)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return liveID
	}

	scopedLive := seedLiveAndTimeline(scopedSession, runRef, "managed:test-sid", "/home/developer/payroll.xlsx", "inspect payroll")
	legacyLive := seedLiveAndTimeline(legacySession, runRef, "", "/home/developer/legacy.xlsx", "inspect legacy")
	observedLive := seedLiveAndTimeline(observedSession, "", "observed:test-obs", "/srv/observed/status.log", "check status")

	f.m.rt.SteerOthers = steerOthersLicensed
	hdr := tenantHdr(tenant)
	for _, reader := range []struct {
		name  string
		token string
	}{
		{"owner", owner},
		{"helpdesk", helpdesk},
	} {
		for _, path := range []string{
			"/v1/m/sessions/live/by-id/" + scopedLive + "/timeline",
			"/v1/m/sessions/live/by-id/" + legacyLive + "/timeline",
			"/v1/m/sessions/live/" + legacySession + "/timeline",
		} {
			got := f.do("GET", path, reader.token, hdr)
			if got.code != http.StatusNotFound {
				t.Errorf("%s GET %s = %d %s, want 404", reader.name, path, got.code, got.raw)
			}
			for _, secret := range []string{"payroll.xlsx", "legacy.xlsx", "inspect payroll", "inspect legacy"} {
				if strings.Contains(got.raw, secret) {
					t.Errorf("%s GET %s disclosed %q: %s", reader.name, path, secret, got.raw)
				}
			}
		}
	}

	// The launcher reads their own scoped and legacy timelines.
	for _, tc := range []struct {
		path string
		want string
	}{
		{"/v1/m/sessions/live/by-id/" + scopedLive + "/timeline", "payroll.xlsx"},
		{"/v1/m/sessions/live/" + legacySession + "/timeline", "legacy.xlsx"},
	} {
		got := f.do("GET", tc.path, developer, hdr)
		if got.code != http.StatusOK || !strings.Contains(got.raw, tc.want) {
			t.Errorf("developer GET %s = %d %s, want 200 with %q", tc.path, got.code, got.raw, tc.want)
		}
	}

	// An observed session with no launching run stays readable by an administrator.
	gotObs := f.do("GET", "/v1/m/sessions/live/by-id/"+observedLive+"/timeline", owner, hdr)
	if gotObs.code != http.StatusOK || !strings.Contains(gotObs.raw, "status.log") {
		t.Errorf("owner GET observed timeline = %d %s, want 200 with status.log", gotObs.code, gotObs.raw)
	}
}

// Removing or reordering queued messages on another person's session under oversight
// must never return the launcher's remaining queued message text in the response body.
func TestQueueMutationsUnderOversightDoNotDiscloseQueuedMessages(t *testing.T) {
	f := newSteeringFixture(t)
	f.m.rt.SteerOthers = steerOthersLicensed
	const secret = "private launcher queued prompt"

	ref := f.launch(f.owner)
	if got := f.do(f.owner, ref, steeringCall{"stop", "POST", "/stop", nil}); got.code != http.StatusOK {
		t.Fatalf("stop = %d %s", got.code, got.raw)
	}
	if got := f.do(f.owner, ref, steeringCall{"queue", "POST", "/queue", map[string]any{"text": secret}}); got.code != http.StatusCreated {
		t.Fatalf("launcher POST /queue = %d %s", got.code, got.raw)
	}
	// Admin cannot read GET /queue, and posting + deleting their own queued item must not
	// return the launcher's queued item in the DELETE response.
	if got := f.do(f.admin, ref, steeringCall{"read queue", "GET", "/queue", nil}); got.code != http.StatusNotFound || strings.Contains(got.raw, secret) {
		t.Fatalf("admin GET /queue = %d %s, want 404 without secret", got.code, got.raw)
	}
	added := f.do(f.admin, ref, steeringCall{"admin queue", "POST", "/queue", map[string]any{"text": "admin probe"}})
	if added.code != http.StatusCreated {
		t.Fatalf("admin POST /queue = %d %s", added.code, added.raw)
	}
	probeID, _ := added.body["id"].(string)
	if probeID == "" {
		t.Fatalf("admin POST /queue returned no id: %s", added.raw)
	}
	removed := f.do(f.admin, ref, steeringCall{"admin delete", "DELETE", "/queue/" + probeID, nil})
	if removed.code != http.StatusOK {
		t.Fatalf("admin DELETE /queue/%s = %d %s", probeID, removed.code, removed.raw)
	}
	if strings.Contains(removed.raw, secret) {
		t.Fatalf("admin DELETE /queue/%s disclosed launcher's queued text: %s", probeID, removed.raw)
	}
	if items, _ := removed.body["items"].([]any); len(items) != 0 {
		t.Fatalf("admin DELETE /queue/%s returned %d items, want 0 without content read: %s", probeID, len(items), removed.raw)
	}
}

// POST /runs/{ref}/title reads the session's first message from the transcript. Under
// oversight it is concealed (404) for another person's session, like every other route
// that reads conversation content.
func TestTitleGenerationUnderOversightIsConcealed(t *testing.T) {
	f := lastMessageFixture(t, messagesTranscript, nil)
	developer := f.h.userToken(f.admin, f.tenant, "developer-title@acme.test", auth.RoleEditor)
	owner := f.h.userToken(f.admin, f.tenant, "owner-title@acme.test", auth.RoleOwner)
	launchedBy(t, f.h, f.tenant, developer, f.runRef)
	f.m.rt.SteerOthers = steerOthersLicensed

	got := f.h.doJSON("POST", "/v1/m/sessions/runs/"+f.runRef+"/title", owner, map[string]any{"style": "short"}, f.hdr)
	if got.code != http.StatusNotFound {
		t.Fatalf("owner POST /title on developer's run = %d %s, want 404", got.code, got.raw)
	}
	// Developer's own run remains untitled until the developer titles it.
	mine := f.h.do("GET", "/v1/m/sessions/runs/"+f.runRef, developer, f.hdr)
	if mine.code != http.StatusOK {
		t.Fatalf("developer GET /runs = %d %s", mine.code, mine.raw)
	}
	if title, _ := mine.body["title"].(string); title != "" {
		t.Fatalf("owner POST /title mutated developer's run title to %q", title)
	}
}
