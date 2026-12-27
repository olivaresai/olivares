// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth/authtest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// providerStopGate stops, once engaged, every session whose provider references hold ref:
// the scoped stop of A9 row 9.2 as the sessions module sees it through its StopGate.
type providerStopGate struct {
	mu      sync.Mutex
	ref     string
	engaged bool
	seen    []StopDims
}

func (g *providerStopGate) engage() { g.mu.Lock(); g.engaged = true; g.mu.Unlock() }

func (g *providerStopGate) Check(_ context.Context, _ model.TenantID, d StopDims) (StopDecision, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.seen = append(g.seen, d)
	if g.engaged && slices.Contains(d.ProviderRefs, g.ref) {
		return StopDecision{Stopped: true, StopRef: "ks-provider", Scope: "provider"}, nil
	}
	return StopDecision{}, nil
}

// A stop scoped to a provider ends the running session of that provider within one sweep,
// and the sweep asks about the session's own subject (its run, its provider references),
// not only its agent.
func TestRuntime_ScopedStopSweepEndsTheSessionsOfItsSubject(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	fr := &fakeRunner{initSID: "sess-scoped"}
	// The administrator names the AI tool, as the console's hint says (the test profile's driver).
	gate := &providerStopGate{ref: providerDriverClaude}
	m, _, tenant, _ := newRuntimeHarness(t, WithRunner(fr), WithCredentialSource(staticCred()),
		WithStopGate(gate), WithKillSwitchSweep(20*time.Millisecond))
	if err := m.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = m.Stop(context.Background()) })

	dto, err := createProfiledTestRun(t, m, ctx, tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative,
		WorkspaceRef: registerTestWorkspace(t, m, tenant, t.TempDir()), Actor: "agent:a1", ActorKind: "agent",
	})
	if err != nil {
		t.Fatalf("createRun: %v", err)
	}
	if dto.State != stateRunning {
		t.Fatalf("session should be running, got %s", dto.State)
	}
	dims, live := m.LiveStopDims(tenant, dto.RunRef)
	if !live || dims.RunRef != dto.RunRef || !slices.Contains(dims.ProviderRefs, providerDriverClaude) || slices.Contains(dims.ProviderRefs, string(TransportStreamJSON)) {
		t.Fatalf("live stop subject = %+v (live %v), want the run and its tool, never the transport", dims, live)
	}

	gate.engage()
	waitFor(t, "the session of the stopped provider ended by the sweep", func() bool {
		d, _ := m.getRun(ctx, tenant, dto.RunRef)
		return d.State == stateStopped
	})
	gate.mu.Lock()
	defer gate.mu.Unlock()
	asked := false
	for _, d := range gate.seen {
		if d.RunRef == dto.RunRef && slices.Contains(d.ProviderRefs, providerDriverClaude) {
			asked = true
		}
	}
	if !asked {
		t.Fatalf("the sweep never asked about the run's provider: %+v", gate.seen)
	}
}

// What a person starts with an API token is asked about with the groups they are in, as what they
// start signed in is: its launch, for the limits of those groups, and a stop of one of them, which
// ends what runs and lets nothing more start. A colleague's session goes on.
func TestASessionStartedWithATokenIsHeldToTheGroupsOfItsPerson(t *testing.T) {
	d := newDepartmentFolders(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	ctx := t.Context()
	crew := authtest.Group(t, d.st, d.tenant, "Crew", "", d.ids["ned"]).Group.ID.String()
	var (
		mu    sync.Mutex
		asked = map[string][]string{} // the groups a launch was asked about with, by who starts it
	)
	WithLaunchGate(launchGateFunc(func(_ context.Context, _ model.TenantID, launch LaunchIntent) (LaunchDecision, error) {
		mu.Lock()
		defer mu.Unlock()
		asked[launch.Actor] = launch.UserGroupRefs
		return LaunchDecision{Allowed: true}, nil
	}))(d.m)
	var engaged atomic.Bool
	WithStopGate(stopGateFunc(func(_ context.Context, _ model.TenantID, session StopDims) (StopDecision, error) {
		if engaged.Load() && slices.Contains(session.GroupRefs, crew) {
			return StopDecision{Stopped: true, StopRef: "ks-crew", Scope: "group"}, nil
		}
		return StopDecision{}, nil
	}))(d.m)
	WithKillSwitchSweep(20 * time.Millisecond)(d.m)
	if err := d.m.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	d.tokens["ned's token"] = authtest.Exchange(t, d.authr, d.tokens["ned"], "write")

	runs := map[string]string{}
	for who, member := range map[string]bool{"noah": false, "ned": true, "ned's token": true} {
		started := d.start(who, d.engShared)
		runs[who], _ = started.body["run_ref"].(string)
		if started.code != http.StatusCreated || runs[who] == "" {
			t.Fatalf("%s starts a session = %d %s", who, started.code, started.raw)
		}
		p, err := d.authr.Authenticate(ctx, d.tokens[who])
		if err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		if groups := asked[p.Actor()]; slices.Contains(groups, crew) != member {
			t.Errorf("the launch of %s was asked about with the groups %v, want the crew among them = %t", who, groups, member)
		}
		mu.Unlock()
	}
	state := func(who string) string {
		run, err := d.m.getRun(ctx, d.tenant, runs[who])
		if err != nil {
			t.Errorf("read the session of %s: %v", who, err)
		}
		return run.State
	}
	engaged.Store(true)
	for _, who := range []string{"ned", "ned's token"} {
		waitFor(t, "the session started by "+who+" ended", func() bool { return state(who) == stateStopped })
	}
	if got := state("noah"); got != stateRunning {
		t.Errorf("the session of a colleague outside the group is %s, want it running", got)
	}
	signedIn, byToken := d.start("ned", d.engShared), d.start("ned's token", d.engShared)
	if signedIn.code < http.StatusBadRequest || byToken.code != signedIn.code {
		t.Errorf("under the stop a session starts with %d signed in and %d with a token, want one refusal: %s", signedIn.code, byToken.code, byToken.raw)
	}
}

// stopDimsOf names the session's person, groups, node and every provider reference once.
func TestStopDimsOfNamesTheSessionsSubject(t *testing.T) {
	owner := model.NewID()
	d := stopDimsOf("run-1", "agent:a1", owner, []string{"grp-a"}, " node-7 ",
		&ProviderHomeSnapshot{Driver: "codex", ProfileID: "profile-1", ProviderRecordRef: "profile-1"})
	if d.RunRef != "run-1" || d.AgentRef != "agent:a1" || d.OwnerRef != owner.String() || d.NodeRef != "node-7" {
		t.Fatalf("dims = %+v", d)
	}
	if !slices.Equal(d.GroupRefs, []string{"grp-a"}) || !slices.Equal(d.ProviderRefs, []string{"codex", "profile-1"}) {
		t.Fatalf("groups %v providers %v", d.GroupRefs, d.ProviderRefs)
	}
	if z := stopDimsOf("", "", "", nil, "", nil); z.OwnerRef != "" || len(z.ProviderRefs) != 0 || z.NodeRef != "" {
		t.Fatalf("an empty subject names nothing: %+v", z)
	}
}
