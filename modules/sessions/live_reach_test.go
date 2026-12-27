// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// SampleLiveFor and ReplayTimelineFor are the reads the evals monitor and the sandbox
// replay get (cmd/olivares). SampleLiveFor carries behavioral signals only (state, tokens,
// cost, findings) and answers what the live list answers: own sessions; for an administrator
// also rows with no launcher and observed rows; another person's session under oversight.
// ReplayTimelineFor and ReachesObservedSessionFor carry session content (tools and resources)
// and answer what GET /live/.../timeline answers (contentRuns): another person's launched
// session stays its launcher's even under oversight.
func TestTheLiveReadersAskTheSessionOwnerRule(t *testing.T) {
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()))
	h := newHarness(t, m)
	ctx := context.Background()
	root := h.adminLogin()
	tenant := h.createOrg(root, "live-reach")
	authr := auth.NewAuthenticator(h.st, nil)
	reader := func(email, role string) SessionReader {
		t.Helper()
		p, err := authr.Authenticate(ctx, h.userToken(root, tenant, email, role))
		if err != nil || p.UserID.IsZero() {
			t.Fatalf("%s = account %q, %v", email, p.UserID, err)
		}
		return SessionReader{Principal: p, Admits: func(ctx context.Context, perm auth.Permission, resource auth.ResourceAttrs) bool {
			return m.WorkAuthorizer.Authorize(ctx, auth.Request{Principal: p, Tenant: tenant, Permission: perm, Resource: resource}).Allow
		}}
	}
	ana, luis, it := reader("ana@live-reach.test", auth.RoleEditor), reader("luis@live-reach.test", auth.RoleEditor), reader("it@live-reach.test", auth.RoleAdmin)
	// The helpdesk reads sessions for what they are (sessions:oversight:read) and nothing else:
	// these reads carry what a session touched (a replay's tools and resources, a sandbox's
	// stored steps), which stays its launcher's.
	helpdesk := SessionReader{Principal: luis.Principal, Admits: func(_ context.Context, perm auth.Permission, _ auth.ResourceAttrs) bool {
		return perm == permOversightRead
	}}

	// Ana's session, a session that records no launcher, and a row the plane only observes.
	seedUsageRuns(t, h, tenant, []model.Record{{colRunLauncherUserID: ana.Principal.UserID.String()}, {}})
	const anas, nobodys, observed = "ana-reach-session", "nobody-reach-session", "observed-reach-session"
	seedLiveRow(t, h.st, tenant, anas, "run-usage-0000")
	seedLiveRow(t, h.st, tenant, nobodys, "run-usage-0001")
	seedLiveRow(t, h.st, tenant, observed, "")
	at := model.NewTimestamp(time.Now()).String()
	if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(timelineKind)
		if err != nil {
			return err
		}
		for _, ref := range []string{anas, nobodys, observed} {
			if _, err := repo.Create(ctx, model.Record{colTLSessionRef: ref, colTLAt: at, colTLKind: tlTool,
				colTLToolRef: "Read", colTLResource: "/work/" + ref, colTLMode: "read", colTLSource: "test"}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	sampled := func(r SessionReader) string {
		t.Helper()
		samples, err := m.SampleLiveFor(ctx, tenant, r, LiveSampleQuery{Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		refs := make([]string, 0, len(samples))
		for _, s := range samples {
			refs = append(refs, s.SessionRef)
		}
		sort.Strings(refs)
		return strings.Join(refs, ",")
	}
	replayed := func(r SessionReader) string {
		t.Helper()
		var reached []string
		for _, ref := range []string{anas, nobodys, observed} {
			events, _, err := m.ReplayTimelineFor(ctx, tenant, r, ref, "", 10)
			if err != nil {
				t.Fatal(err)
			}
			if len(events) == 1 && events[0].ResourceRef == "/work/"+ref {
				reached = append(reached, ref)
			} else if len(events) != 0 {
				t.Errorf("replay of %s = %+v, want its one action or none", ref, events)
			}
		}
		return strings.Join(reached, ",")
	}
	all := strings.Join([]string{anas, nobodys, observed}, ",")
	unowned := nobodys + "," + observed
	for _, tc := range []struct {
		name       string
		reader     SessionReader
		oversight  bool
		wantSample string
		wantReplay string
	}{
		{"the launcher", ana, false, anas, anas},
		{"a colleague", luis, false, "", ""},
		{"a colleague under oversight", luis, true, "", ""},
		{"an administrator in Community", it, false, unowned, unowned},
		{"an administrator under oversight", it, true, all, unowned},
		{"the helpdesk under oversight", helpdesk, true, "", ""},
		{"a caller with no admission seam", SessionReader{Principal: it.Principal}, true, "", ""},
		{"no person", SessionReader{}, true, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m.rt.SteerOthers = nil
			if tc.oversight {
				m.rt.SteerOthers = steerOthersLicensed
			}
			if got := sampled(tc.reader); got != tc.wantSample {
				t.Errorf("sampled %q, want %q", got, tc.wantSample)
			}
			if got := replayed(tc.reader); got != tc.wantReplay {
				t.Errorf("replayed %q, want %q", got, tc.wantReplay)
			}
		})
	}
	// What a sandbox stored from a session is read under the content rule: the helpdesk
	// reaches none of it, and an administrator under oversight does not reach another
	// person's launched session while keeping unlaunched and observed rows.
	m.rt.SteerOthers = steerOthersLicensed
	for _, ref := range []string{anas, nobodys, observed} {
		if reached, err := m.ReachesObservedSessionFor(ctx, tenant, helpdesk, ref, ""); err != nil || reached {
			t.Errorf("the helpdesk reaches the observed session %s under oversight = %v, %v; want not", ref, reached, err)
		}
	}
	if reached, err := m.ReachesObservedSessionFor(ctx, tenant, it, anas, ""); err != nil || reached {
		t.Errorf("an administrator reaches Ana's observed session under oversight = %v, %v; want not", reached, err)
	}
	for _, ref := range []string{nobodys, observed} {
		if reached, err := m.ReachesObservedSessionFor(ctx, tenant, it, ref, ""); err != nil || !reached {
			t.Errorf("an administrator reaches unowned session %s under oversight = %v, %v; want true", ref, reached, err)
		}
	}
	// By its opaque reference the answer is the same, with and without oversight.
	m.rt.SteerOthers = nil
	var anaLive string
	samples, err := m.SampleLive(ctx, tenant, LiveSampleQuery{SessionRef: anas})
	if err != nil || len(samples) != 1 {
		t.Fatalf("Ana's observed row = %+v, %v", samples, err)
	}
	anaLive = samples[0].LiveRef
	if events, _, err := m.ReplayTimelineFor(ctx, tenant, luis, "", anaLive, 10); err != nil || len(events) != 0 {
		t.Errorf("Luis replays Ana's session by its live reference = %+v, %v; want none", events, err)
	}
	if events, _, err := m.ReplayTimelineFor(ctx, tenant, ana, "", anaLive, 10); err != nil || len(events) != 1 {
		t.Errorf("Ana replays her session by its live reference = %+v, %v; want its one action", events, err)
	}
	m.rt.SteerOthers = steerOthersLicensed
	if reached, err := m.ReachesObservedSessionFor(ctx, tenant, it, "", anaLive); err != nil || reached {
		t.Errorf("an administrator reaches Ana's session by live_ref under oversight = %v, %v; want not", reached, err)
	}
	if events, _, err := m.ReplayTimelineFor(ctx, tenant, it, "", anaLive, 10); err != nil || len(events) != 0 {
		t.Errorf("an administrator replays Ana's session by live_ref under oversight = %+v, %v; want none", events, err)
	}
	if events, _, err := m.ReplayTimelineFor(ctx, tenant, ana, "", anaLive, 10); err != nil || len(events) != 1 {
		t.Errorf("Ana replays her session by live_ref under oversight = %+v, %v; want its one action", events, err)
	}
	// A live row whose run record was deleted fails closed for content reads under oversight.
	const deletedRef = "deleted-run-reach-session"
	seedLiveRow(t, h.st, tenant, deletedRef, "run-missing-deleted")
	if reached, err := m.ReachesObservedSessionFor(ctx, tenant, it, deletedRef, ""); err != nil || reached {
		t.Errorf("an administrator reaches a deleted-run session under oversight = %v, %v; want not", reached, err)
	}
}

// A person names a session to replay by any id Olivares shows for it, and gets that session
// and no other: the run's own live row, the row of the legacy channel, or the only live row
// that carries the tool's id. An id of another person's session is one that is not there.
func TestObservedSessionForTakesAnyIDOfASession(t *testing.T) {
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(&fakeRunner{}), WithCredentialSource(staticCred()))
	h := newHarness(t, m)
	ctx := context.Background()
	root := h.adminLogin()
	tenant := h.createOrg(root, "observed-session")
	authr := auth.NewAuthenticator(h.st, nil)
	reader := func(email, role string) SessionReader {
		t.Helper()
		p, err := authr.Authenticate(ctx, h.userToken(root, tenant, email, role))
		if err != nil || p.UserID.IsZero() {
			t.Fatalf("%s = account %q, %v", email, p.UserID, err)
		}
		return SessionReader{Principal: p, Admits: func(ctx context.Context, perm auth.Permission, resource auth.ResourceAttrs) bool {
			return m.WorkAuthorizer.Authorize(ctx, auth.Request{Principal: p, Tenant: tenant, Permission: perm, Resource: resource}).Allow
		}}
	}
	ana, it := reader("ana@observed.test", auth.RoleEditor), reader("it@observed.test", auth.RoleAdmin)

	const toolID, coreID, sid = "7d1c1b7e-5d0e-4c0f-9f43-0b1f5b1f7a01", "0190c0de-0000-7000-8000-000000000001", "osn_observed_ana"
	const resumed = "osn_resumed_ana" // the canonical ID two runs of one session keep
	seedUsageRuns(t, h, tenant, []model.Record{
		{colRunLauncherUserID: ana.Principal.UserID.String(), colRunCoreSessionID: coreID, colRunClaimSID: sid},
		{colRunLauncherUserID: ana.Principal.UserID.String()},
		{colRunLauncherUserID: ana.Principal.UserID.String(), colRunClaimSID: resumed},
		{colRunLauncherUserID: ana.Principal.UserID.String(), colRunClaimSID: resumed},
	})
	live := func(sessionRef, scope, runRef string) string {
		t.Helper()
		id := seedLiveRow(t, h.st, tenant, sessionRef, runRef)
		if scope == "" {
			return id
		}
		if err := h.st.Mutate(ctx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(liveKind)
			if err != nil {
				return err
			}
			rec, err := repo.Get(ctx, model.ID(id))
			if err != nil {
				return err
			}
			rec[colObservationScope] = scope
			_, err = repo.Update(ctx, rec)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	anas := live(toolID, scopeManagedPrefix+sid, "run-usage-0000")
	legacy := live("legacy-observed-session", "", "")
	one, two := live("twice-observed", "home-a", ""), live("twice-observed", "home-b", "")

	for _, tc := range []struct {
		name    string
		reader  SessionReader
		session string
		live    string
		want    ObservedSession
		found   bool
	}{
		{"the run", ana, "run-usage-0000", "", ObservedSession{LiveRef: anas}, true},
		{"its core session", ana, coreID, "", ObservedSession{LiveRef: anas}, true},
		{"its canonical id", ana, sid, "", ObservedSession{LiveRef: anas}, true},
		{"its live row", ana, anas, "", ObservedSession{LiveRef: anas}, true},
		{"its live row as live_ref", ana, "", anas, ObservedSession{LiveRef: anas}, true},
		{"the tool's own id", ana, toolID, "", ObservedSession{LiveRef: anas}, true},
		{"a run that recorded no action", ana, "run-usage-0001", "", ObservedSession{SessionRef: "run-usage-0001"}, true},
		{"the newest run of a resumed session", ana, resumed, "", ObservedSession{SessionRef: "run-usage-0003"}, true},
		{"another person's run", it, "run-usage-0000", "", ObservedSession{}, false},
		{"another person's session by the tool's id", it, toolID, "", ObservedSession{}, false},
		{"another person's live row", it, "", anas, ObservedSession{}, false},
		{"a session of the legacy channel", it, "legacy-observed-session", "", ObservedSession{SessionRef: "legacy-observed-session"}, true},
		{"its live row, legacy", it, "", legacy, ObservedSession{LiveRef: legacy}, true},
		{"a tool id two homes announced", it, "twice-observed", "", ObservedSession{}, false},
		{"one of those two, by its row", it, "", one, ObservedSession{LiveRef: one}, true},
		{"the other, by its row", it, two, "", ObservedSession{LiveRef: two}, true},
		{"nothing", ana, "0190c0de-0000-7000-8000-00000000dead", "", ObservedSession{}, false},
		{"nothing as live_ref", ana, "", "not-an-id", ObservedSession{}, false},
		{"no id", ana, "", "", ObservedSession{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, found, err := m.ObservedSessionFor(ctx, tenant, tc.reader, tc.session, tc.live)
			if err != nil || found != tc.found || got != tc.want {
				t.Errorf("= %+v, %v, %v; want %+v, %v", got, found, err, tc.want, tc.found)
			}
		})
	}
}
