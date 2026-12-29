// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/core/api"
)

func mustProfile(t *testing.T, sel []string) moduleProfile {
	t.Helper()
	p, err := resolveModuleProfile(sel)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func usedReturns(names ...string) func(context.Context) ([]string, error) {
	return func(context.Context) ([]string, error) { return names, nil }
}

func recordedSelection(t *testing.T, p *productSettings) []string {
	t.Helper()
	doc, found, err := p.load(context.Background())
	if err != nil || !found || doc.Modules == nil {
		t.Fatalf("no module selection recorded (found=%v err=%v)", found, err)
	}
	return doc.Modules.Selected
}

// A profile-free existing installation keeps the published default, including
// modules with no data, without depending on the data census or restarting.
func TestReconcileModulesKeepsEveryModuleAnExistingInstallationUses(t *testing.T) {
	_, p := bootForSettings(t)
	// This installation ran 26.10.0, before skills joined the catalog.
	want := []string{
		"accessmap", "adoption", "capabilities", "catalog", "claude-agents",
		"claude-policy", "compliance", "consoleviews", "deploy", "evals", "eventing",
		"finops", "gitpublish", "governance", "health", "identity", "inferenceproxy",
		"inventory", "knowledge", "liveingest", "models", "notify", "observability",
		"orchestration", "posture", "recording", "redteam", "reporting", "sandbox",
		"security", "sessions", "siemforward", "sourcescope", "voice",
	}
	booted := mustProfile(t, want)
	booted.existingInstallation = true
	mods := &moduleReconcile{booted: booted, used: func(context.Context) ([]string, error) {
		t.Fatal("an existing installation's default must not depend on module rows")
		return nil, nil
	}}
	if err := reconcileSettings(context.Background(), p, mods, slog.Default()); err != nil {
		t.Fatalf("first start of an existing installation = %v, want serve", err)
	}
	if got := recordedSelection(t, p); !slices.Equal(got, want) {
		t.Fatalf("recorded selection = %v, want %v", got, want)
	}
	if node, found, _ := loadNodeModuleSelection(p.dataDir); !found || !slices.Equal(node, want) {
		t.Fatalf("node copy = %v (found %v), want %v", node, found, want)
	}
	if _, err := os.Stat(filepath.Join(p.dataDir, settingsRestartMarker)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preserving the published default requested a restart: %v", err)
	}
}

func TestReconcileModulesImportsExplicitNodeSelectionExactly(t *testing.T) {
	for _, selected := range [][]string{{}, {"eventing"}} {
		t.Run(fmt.Sprint(selected), func(t *testing.T) {
			_, p := bootForSettings(t)
			if err := saveNodeModuleSelection(p.dataDir, selected, productSettingsT); err != nil {
				t.Fatal(err)
			}
			booted := mustProfile(t, selected)
			booted.existingInstallation = true
			mods := &moduleReconcile{booted: booted, used: func(context.Context) ([]string, error) {
				t.Fatal("an explicit selection must not depend on module rows")
				return nil, nil
			}}
			if err := reconcileSettings(context.Background(), p, mods, slog.Default()); err != nil {
				t.Fatalf("explicit selection import: %v", err)
			}
			if got := recordedSelection(t, p); !slices.Equal(got, selected) {
				t.Fatalf("recorded selection = %v, want exactly %v", got, selected)
			}
		})
	}
}

// A new installation already runs the standard selection: it is recorded and
// nothing restarts.
func TestReconcileModulesRecordsANewInstallationWithoutRestart(t *testing.T) {
	_, p := bootForSettings(t)
	mods := &moduleReconcile{booted: mustProfile(t, standardModuleSelection()), used: usedReturns()}
	if err := reconcileSettings(context.Background(), p, mods, slog.Default()); err != nil {
		t.Fatalf("new installation = %v, want serve", err)
	}
	if got := recordedSelection(t, p); !slices.Equal(got, standardModuleSelection()) {
		t.Fatalf("recorded selection = %v", got)
	}
}

// The record wins: a node built from another selection takes the record's and
// restarts once; after that one restart it serves.
func TestReconcileModulesFollowsTheRecordAndRestartsOnce(t *testing.T) {
	_, p := bootForSettings(t)
	if err := p.writeModules(context.Background(), operator(t), "deployment.settings.modules", []string{"eventing"}); err != nil {
		t.Fatal(err)
	}
	booted := mustProfile(t, standardModuleSelection())
	mods := &moduleReconcile{booted: booted, used: usedReturns()}
	var restart *selfRestartError
	if err := reconcileSettings(context.Background(), p, mods, slog.Default()); !errors.As(err, &restart) {
		t.Fatalf("node differing from the record = %v, want one restart", err)
	}
	if node, _, _ := loadNodeModuleSelection(p.dataDir); !slices.Equal(node, []string{"eventing"}) {
		t.Fatalf("node copy = %v, want [eventing]", node)
	}
	// Still differing after that restart (the marker is present): serve.
	if err := reconcileSettings(context.Background(), p, mods, slog.Default()); err != nil {
		t.Fatalf("after one restart = %v, want serve", err)
	}
	// Built from the record: in step, no restart.
	mods.booted = mustProfile(t, []string{"eventing"})
	if err := reconcileSettings(context.Background(), p, mods, slog.Default()); err != nil {
		t.Fatalf("in step = %v, want serve", err)
	}
}

// The activation and the module selection share one record; writing one keeps
// the other.
func TestDeploymentSettingsWritesKeepEachOther(t *testing.T) {
	_, p := bootForSettings(t)
	p.used = usedReturns() // a usage reader, as boot wires one: without it every module an edition stops running is kept
	ctx := context.Background()
	if err := p.SaveActivation(ctx, operator(t), activationWith(reportingActive), nil); err != nil {
		t.Fatal(err)
	}
	if err := p.writeModules(ctx, operator(t), "deployment.settings.modules", []string{"finops"}); err != nil {
		t.Fatal(err)
	}
	if err := p.SaveActivation(ctx, operator(t), activationWith(rtbfActive), nil); err != nil {
		t.Fatal(err)
	}
	doc, _, err := p.load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Modules == nil || !slices.Equal(doc.Modules.Selected, []string{"finops"}) {
		t.Fatalf("module selection lost by an activation write: %+v", doc.Modules)
	}
	if doc.Activation == nil || len(doc.Activation.Entries) != 1 || doc.Activation.Entries[0].Addon != "rtbf-depth" {
		t.Fatalf("activation = %+v", doc.Activation)
	}
}

// The console's selection is recorded and copied to the node; the engine restarts
// only when the modules it runs change, and a restart it cannot do is a failure.
func TestModuleSelectionRestartsOnlyWhenTheRunningModulesChange(t *testing.T) {
	_, p := bootForSettings(t)
	ctx := context.Background()
	restarts := 0
	svc := moduleSelectionService{settings: p, running: mustProfile(t, standardModuleSelection()), log: slog.Default(),
		restart: func(string) error { restarts++; return nil }}

	dto, err := svc.SelectModules(ctx, operator(t), standardModuleSelection())
	if err != nil || dto.Restarting || restarts != 0 {
		t.Fatalf("unchanged selection: restarting=%v restarts=%d err=%v", dto.Restarting, restarts, err)
	}
	svc.running = mustProfile(t, []string{"identity", "consoleviews", "claude-policy", "capabilities", "liveingest"})
	dto, err = svc.SelectModules(ctx, operator(t), []string{"eventing", "consoleviews"})
	if err != nil || !dto.Restarting || restarts != 1 {
		t.Fatalf("added module: restarting=%v restarts=%d err=%v", dto.Restarting, restarts, err)
	}
	if got := recordedSelection(t, p); !slices.Equal(got, []string{"consoleviews", "eventing"}) {
		t.Fatalf("recorded = %v", got)
	}
	if node, _, _ := loadNodeModuleSelection(p.dataDir); !slices.Equal(node, []string{"consoleviews", "eventing"}) {
		t.Fatalf("node copy = %v", node)
	}
	states := map[string]api.ModuleStateDTO{}
	for _, m := range dto.Modules {
		states[m.Name] = m
	}
	if e := states["eventing"]; !e.Selected || e.Running {
		t.Fatalf("eventing = %+v, want selected and not yet running", e)
	}
	if g := states["governance"]; !g.AlwaysOn || !g.Running {
		t.Fatalf("governance = %+v, want always on", g)
	}
	if l := states["liveingest"]; len(l.RequiredBy) != 0 {
		t.Fatalf("liveingest required by %v, want none", l.RequiredBy)
	}

	if _, err := svc.SelectModules(ctx, operator(t), []string{"teleport"}); !errors.Is(err, api.ErrUnknownModule) {
		t.Fatalf("unknown module = %v, want ErrUnknownModule", err)
	}
	if got := recordedSelection(t, p); !slices.Equal(got, []string{"consoleviews", "eventing"}) {
		t.Fatalf("an unknown module changed the record: %v", got)
	}
	// Saved, and the engine could not restart itself: the change waits for the next start.
	svc.restart = func(string) error { return errors.New("not serving") }
	if dto, err := svc.SelectModules(ctx, operator(t), []string{"finops"}); err != nil || !dto.RestartRequired || dto.Restarting {
		t.Fatalf("restart failure: restart_required=%v restarting=%v err=%v, want the change saved for the next start", dto.RestartRequired, dto.Restarting, err)
	}
}

// Enabling a module applies live: the engine is not restarted, so no running
// session stops. When the engine cannot follow live and sessions run, nothing
// restarts either: the selection stays saved and the reply says it did not apply.
func TestModuleSelectionAppliesLiveAndNeverStopsRunningSessions(t *testing.T) {
	_, p := bootForSettings(t)
	ctx := context.Background()
	restarts, applied := 0, 0
	live := newLiveModuleProfile(mustProfile(t, standardModuleSelection()))
	svc := moduleSelectionService{settings: p, running: live.Load(), live: live, log: slog.Default(),
		restart:  func(string) error { restarts++; return nil },
		sessions: func() int { return 2 },
		apply: func(context.Context) error {
			applied++
			want, _ := resolveModuleProfile([]string{"eventing", "finops"})
			live.p.Store(&want)
			return nil
		}}
	dto, err := svc.SelectModules(ctx, operator(t), []string{"eventing", "finops"})
	if err != nil || dto.Restarting || restarts != 0 || applied != 1 {
		t.Fatalf("live apply: restarting=%v restarts=%d applied=%d err=%v, want no restart and one live apply", dto.Restarting, restarts, applied, err)
	}
	for _, m := range dto.Modules {
		if m.Name == "finops" && !m.Running {
			t.Fatalf("finops = %+v, want running after the live apply", m)
		}
	}

	// The engine cannot follow live and sessions run: the selection is kept, nothing restarts.
	live = newLiveModuleProfile(mustProfile(t, standardModuleSelection()))
	svc.live, svc.running = live, live.Load()
	svc.apply = func(context.Context) error { return errors.New("module refused to start") }
	if _, err := svc.SelectModules(ctx, operator(t), []string{"eventing", "orchestration"}); !errors.Is(err, api.ErrModulesRestartUnavailable) || restarts != 0 {
		t.Fatalf("live apply failed with sessions running: err=%v restarts=%d, want ErrModulesRestartUnavailable and no restart", err, restarts)
	}
	if got := recordedSelection(t, p); !slices.Contains(got, "orchestration") {
		t.Fatalf("the selection was not kept: %v", got)
	}
	// No session runs, but the failure is not a boot-bound change: a restart would
	// stop whatever the refusing module kept running (a live voice call), so the
	// change is saved for the next start and nothing restarts.
	svc.sessions = func() int { return 0 }
	if _, err := svc.SelectModules(ctx, operator(t), []string{"eventing", "orchestration"}); !errors.Is(err, api.ErrModulesRestartUnavailable) || restarts != 0 {
		t.Fatalf("live apply failed, no session: err=%v restarts=%d, want ErrModulesRestartUnavailable and no restart", err, restarts)
	}
	// Only a boot-bound change, which the running engine cannot follow at all,
	// restarts it, and only when no session runs.
	svc.apply = func(context.Context) error { return fmt.Errorf("%w: eventing", errBootBound) }
	if dto, err := svc.SelectModules(ctx, operator(t), []string{"orchestration"}); err != nil || !dto.Restarting || restarts != 1 {
		t.Fatalf("boot-bound change, no session: restarting=%v restarts=%d err=%v, want one restart", dto.Restarting, restarts, err)
	}
}

// A change that turns a boot-bound module on together with others, while a session runs:
// only the boot-bound one waits for the next start, the rest runs now, and nothing
// restarts. If the running engine cannot follow even that part, the reply says so.
func TestAChangeWithABootBoundModuleAppliesTheRestWhileASessionRuns(t *testing.T) {
	_, p := bootForSettings(t)
	ctx := context.Background()
	if err := p.writeModules(ctx, operator(t), "test.modules", standardModuleSelection()); err != nil {
		t.Fatal(err)
	}
	live := newLiveModuleProfile(mustProfile(t, standardModuleSelection()))
	restarts := 0
	want := append(standardModuleSelection(), "eventing", "siemforward", "finops", "skills")
	svc := moduleSelectionService{settings: p, running: live.Load(), live: live, log: discardLogger(),
		restart:  func(string) error { restarts++; return nil },
		sessions: func() int { return 1 },
		apply:    func(context.Context) error { return fmt.Errorf("%w: eventing", errBootBound) },
		applyNow: func(context.Context) error {
			now := followNow(live.Load(), mustProfile(t, recordedSelection(t, p)))
			live.p.Store(&now)
			return nil
		}}
	dto, err := svc.SelectModules(ctx, operator(t), want)
	if err != nil || !dto.RestartRequired || dto.Restarting || dto.RunningSessions != 1 || restarts != 0 {
		t.Fatalf("restart_required=%v restarting=%v running_sessions=%d restarts=%d err=%v, want the change taken, one part waiting and no restart",
			dto.RestartRequired, dto.Restarting, dto.RunningSessions, restarts, err)
	}
	runs := map[string]bool{"finops": true, "skills": true, "eventing": false, "siemforward": false}
	for _, m := range dto.Modules {
		if want, asked := runs[m.Name]; asked && (!m.Selected || m.Running != want) {
			t.Errorf("%s: selected=%v running=%v, want selected and running=%v", m.Name, m.Selected, m.Running, want)
		}
	}

	svc.applyNow = func(context.Context) error { return errors.New("module refused to start") }
	if _, err := svc.SelectModules(ctx, operator(t), append(want, "posture")); !errors.Is(err, api.ErrModulesRestartUnavailable) || restarts != 0 {
		t.Fatalf("the part that needs no restart failed: err=%v restarts=%d, want ErrModulesRestartUnavailable and no restart", err, restarts)
	}
	if got := recordedSelection(t, p); !slices.Contains(got, "posture") {
		t.Fatalf("the selection was not kept: %v", got)
	}
}

// followNow keeps a boot-bound module as it runs, holds back only what needs it, and
// follows everything else, in both directions.
func TestFollowNowHoldsBackOnlyWhatNeedsTheBootBoundModule(t *testing.T) {
	plain := slices.DeleteFunc(standardModuleSelection(), func(n string) bool { return n == "eventing" || n == "finops" })
	off := mustProfile(t, plain)
	on := mustProfile(t, append(slices.Clone(plain), "eventing", "siemforward", "finops"))
	for _, tc := range []struct {
		name       string
		have, want moduleProfile
		runs       map[string]bool
	}{
		{"turned on", off, on, map[string]bool{"eventing": false, "siemforward": false, "finops": true}},
		{"turned off", on, off, map[string]bool{"eventing": true, "siemforward": false, "finops": false}},
	} {
		now := followNow(tc.have, tc.want)
		for name, want := range tc.runs {
			if now.Active(name) != want {
				t.Errorf("%s: %s runs=%v, want %v", tc.name, name, now.Active(name), want)
			}
		}
		if bound := bootBoundChange(tc.have, now); len(bound) != 0 {
			t.Errorf("%s: the part to follow now still changes %v", tc.name, bound)
		}
	}
}

// A session that starts while Apply runs is never stopped by the restart fallback:
// the count is read again just before the restart.
func TestModuleSelectionRestartRereadsTheRunningSessions(t *testing.T) {
	_, p := bootForSettings(t)
	running, restarts := 0, 0
	live := newLiveModuleProfile(mustProfile(t, standardModuleSelection()))
	svc := moduleSelectionService{settings: p, running: live.Load(), live: live, log: slog.Default(),
		restart:  func(string) error { restarts++; return nil },
		sessions: func() int { return running },
		apply: func(context.Context) error {
			running = 1 // a session starts during Apply
			return fmt.Errorf("%w: eventing", errBootBound)
		}}
	dto, err := svc.SelectModules(context.Background(), operator(t), []string{"eventing", "orchestration"})
	if err != nil || !dto.RestartRequired || dto.RunningSessions != 1 || restarts != 0 {
		t.Fatalf("a session started during Apply: restart_required=%v running_sessions=%d restarts=%d err=%v, want the change saved for the next start and no restart",
			dto.RestartRequired, dto.RunningSessions, restarts, err)
	}
}

// A module whose wiring the engine builds once, at start, is never reported as
// applied live; every other module, recording included, follows live.
func TestBootBoundModulesAreNotAppliedLive(t *testing.T) {
	have := mustProfile(t, standardModuleSelection())
	with := func(extra ...string) moduleProfile {
		return mustProfile(t, append(standardModuleSelection(), extra...))
	}
	if got := bootBoundChange(have, with("recording", "inferenceproxy", "finops", "notify", "knowledge")); len(got) != 0 {
		t.Fatalf("modules that follow live = %v, want none", got)
	}
	if got := bootBoundChange(mustProfile(t, nil), with("eventing")); !slices.Contains(got, "eventing") {
		t.Fatalf("turning eventing on = %v, want eventing", got)
	}
}

// The API's route recorder asks the live profile on every call: recording turned
// on in a running engine gates and records the next privileged call, and turned
// off it lets calls through unrecorded, as an engine started without it does.
func TestRouteRecorderFollowsTheLiveProfile(t *testing.T) {
	live := newLiveModuleProfile(mustProfile(t, standardModuleSelection()))
	inner := &countingRecorder{}
	rec := liveSessionRecorder{rec: inner, on: live.Active}
	call := api.RecordedCall{Namespace: "governance", Method: "POST", Pattern: "/breakglass"}

	if dec, err := rec.Gate(context.Background(), call); err != nil || dec.Record || inner.gates != 0 {
		t.Fatalf("recording off: decision=%+v err=%v gates=%d, want an unrecorded call and no gate", dec, err, inner.gates)
	}
	on := mustProfile(t, append(standardModuleSelection(), "recording"))
	live.p.Store(&on)
	if dec, err := rec.Gate(context.Background(), call); err != nil || !dec.Record || inner.gates != 1 {
		t.Fatalf("recording turned on live: decision=%+v err=%v gates=%d, want the recorder to gate the call", dec, err, inner.gates)
	}
}

type countingRecorder struct{ gates int }

func (c *countingRecorder) Gate(context.Context, api.RecordedCall) (api.RecordingDecision, error) {
	c.gates++
	return api.RecordingDecision{Record: true, Session: "rs-1"}, nil
}

func (*countingRecorder) Record(context.Context, api.RecordedCall, api.RecordingDecision, api.RecordedResult) error {
	return nil
}

// The selection says how many sessions run now, before Apply and in the reply
// ; a change that would need a restart is not applied while any run.
func TestModuleSelectionSaysHowManySessionsRun(t *testing.T) {
	_, p := bootForSettings(t)
	ctx := context.Background()
	svc := moduleSelectionService{settings: p, running: mustProfile(t, standardModuleSelection()), log: slog.Default(),
		restart: func(string) error { return nil }, sessions: func() int { return 2 }}
	dto, err := svc.ModuleSelection(ctx)
	if err != nil || dto.RunningSessions != 2 {
		t.Fatalf("before Apply: running_sessions = %d (%v), want 2", dto.RunningSessions, err)
	}
	dto, err = svc.SelectModules(ctx, operator(t), []string{"eventing"})
	if err != nil || !dto.RestartRequired || dto.Restarting || dto.RunningSessions != 2 {
		t.Fatalf("a change that needs a restart while 2 sessions run: %+v (%v), want it saved for the next start", dto, err)
	}
	// A change that keeps what runs restarts nothing, and its reply still counts them.
	dto, err = svc.SelectModules(ctx, operator(t), standardModuleSelection())
	if err != nil || dto.Restarting || dto.RestartRequired || dto.RunningSessions != 2 {
		t.Fatalf("the reply without a restart: restarting=%v restart_required=%v running_sessions=%d (%v), want false false 2", dto.Restarting, dto.RestartRequired, dto.RunningSessions, err)
	}
	svc.sessions = nil
	if dto, err := svc.ModuleSelection(ctx); err != nil || dto.RunningSessions != 0 {
		t.Fatalf("no sessions module: running_sessions = %d (%v), want 0", dto.RunningSessions, err)
	}
}

// A selection that cannot be reconciled never stops the engine: it serves with the
// modules this start built, and the next start tries again.
func TestReconcileModulesFailureServesWithTheModulesThisStartBuilt(t *testing.T) {
	_, p := bootForSettings(t)
	mods := &moduleReconcile{booted: mustProfile(t, standardModuleSelection()),
		used: func(context.Context) ([]string, error) { return nil, errors.New("tenant directory unavailable") }}
	if err := reconcileSettings(context.Background(), p, mods, slog.Default()); err != nil {
		t.Fatalf("an unreadable selection stopped the engine: %v", err)
	}
	if doc, _, _ := p.load(context.Background()); doc.Modules != nil {
		t.Fatalf("a selection was recorded although usage could not be read: %+v", doc.Modules)
	}
}

// A module whose tables hold rows says so, running or not: turned off, its data stays
// and nothing acts on it (finops: budgets are no longer enforced).
func TestModuleSelectionMarksModulesThatHoldData(t *testing.T) {
	_, p := bootForSettings(t)
	svc := moduleSelectionService{settings: p, running: mustProfile(t, standardModuleSelection()), log: slog.Default(),
		used: func(context.Context) ([]string, error) { return []string{"finops"}, nil }}
	dto, err := svc.ModuleSelection(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range dto.Modules {
		if want := m.Name == "finops"; m.HoldsData != want {
			t.Errorf("%s holds_data = %v, want %v", m.Name, m.HoldsData, want)
		}
	}
	svc.used = func(context.Context) ([]string, error) { return nil, errors.New("tenant directory unavailable") }
	if _, err := svc.ModuleSelection(context.Background()); err == nil {
		t.Fatal("an unreadable usage was reported as no data")
	}
}

// The read side says which module changes apply live: every module does except a
// boot-bound one, whose wiring the engine builds once at start.
func TestModuleSelectionDTOSaysWhichChangesApplyLive(t *testing.T) {
	withEventing := append(standardModuleSelection(), "eventing")
	dto := moduleSelectionDTO(withEventing, mustProfile(t, withEventing), nil)
	if len(dto.Modules) == 0 {
		t.Fatal("no modules in the selection")
	}
	for _, m := range dto.Modules {
		want := !slices.Contains(bootBoundModules, m.Name)
		if m.AppliesLive != want {
			t.Errorf("%s: applies_live = %v, want %v", m.Name, m.AppliesLive, want)
		}
	}
}

// After a change the engine could not undo (undo_failed), the engine differs from
// its record. Saving the same selection again runs Apply, which reads what the
// engine runs and converges, instead of answering that nothing changed.
func TestSavingTheSameSelectionAgainRepairsTheEngine(t *testing.T) {
	_, p := bootForSettings(t)
	applied := 0
	live := newLiveModuleProfile(mustProfile(t, standardModuleSelection()))
	svc := moduleSelectionService{settings: p, running: live.Load(), live: live, log: slog.Default(),
		restart: func(string) error { t.Fatal("an unchanged selection restarted the engine"); return nil },
		apply:   func(context.Context) error { applied++; return nil }}
	dto, err := svc.SelectModules(context.Background(), operator(t), standardModuleSelection())
	if err != nil || dto.Restarting || applied != 1 {
		t.Fatalf("the same selection saved again: restarting=%v applied=%d err=%v, want one live apply", dto.Restarting, applied, err)
	}
	// An Apply that fails on an unchanged selection is not "Applied": the engine
	// still differs from its record, so the answer is the same 503 as a changed
	// selection's, and nothing restarts.
	svc.apply = func(context.Context) error { applied++; return errors.New("module refused to start") }
	if _, err := svc.SelectModules(context.Background(), operator(t), standardModuleSelection()); !errors.Is(err, api.ErrModulesRestartUnavailable) || applied != 2 {
		t.Fatalf("a failed repair: applied=%d err=%v, want the apply tried and ErrModulesRestartUnavailable", applied, err)
	}
}

// What a module "runs" is what the engine runs, not the profile it last applied:
// after a failed undo the two differ, and the read says so.
func TestModuleSelectionReadsRunningFromTheEngine(t *testing.T) {
	_, p := bootForSettings(t)
	live := newLiveModuleProfile(mustProfile(t, standardModuleSelection()))
	svc := moduleSelectionService{settings: p, running: live.Load(), live: live, log: slog.Default(),
		engineRuns: func(name string) bool { return name != "documents" && live.Active(name) }}
	dto, err := svc.ModuleSelection(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range dto.Modules {
		if m.Name == "documents" && (m.Running || !m.Selected) {
			t.Fatalf("documents = %+v, want selected and not running: the engine does not run it", m)
		}
		if m.Name == "identity" && !m.Running {
			t.Fatalf("identity = %+v, want running", m)
		}
	}
}

func TestModuleSelectionReportsUnavailableWhenConverterIsMissing(t *testing.T) {
	_, p := bootForSettings(t)
	live := newLiveModuleProfile(mustProfile(t, standardModuleSelection()))
	const wantReason = "Document converter is not installed at /usr/lib/olivares/markitdown/bin/python3; install the olivares-documents package."
	svc := moduleSelectionService{
		settings:   p,
		running:    live.Load(),
		live:       live,
		log:        slog.Default(),
		engineRuns: func(name string) bool { return live.Active(name) },
		moduleUnavailable: func(name string) (string, string) {
			if name == "documents" {
				return "converter_missing", wantReason
			}
			return "", ""
		},
	}
	dto, err := svc.ModuleSelection(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, m := range dto.Modules {
		if m.Name != "documents" {
			continue
		}
		found = true
		if !m.Selected || m.Running || m.UnavailableCode != "converter_missing" || m.UnavailableReason != wantReason {
			t.Fatalf("documents = %+v, want selected=true running=false unavailable_code=%q unavailable_reason=%q", m, "converter_missing", wantReason)
		}
	}
	if !found {
		t.Fatal("documents module missing from selection DTO")
	}
}

// A module that applies live alone may not when its change turns a boot-bound
// module on or off with it: siemforward requires eventing, so on an engine that
// does not run eventing, turning siemforward on waits for the next start.
func TestAppliesLiveCountsTheModulesAChangeBringsWithIt(t *testing.T) {
	without := slices.DeleteFunc(standardModuleSelection(), func(n string) bool { return n == "eventing" })
	withEventing := append(slices.Clone(without), "eventing")
	states := func(selected []string) map[string]bool {
		out := map[string]bool{}
		for _, m := range moduleSelectionDTO(selected, mustProfile(t, selected), nil).Modules {
			out[m.Name] = m.AppliesLive
		}
		return out
	}
	off := states(without)
	if off["siemforward"] || off["eventing"] || !off["finops"] {
		t.Fatalf("eventing off: applies_live siemforward=%v eventing=%v finops=%v, want false, false, true", off["siemforward"], off["eventing"], off["finops"])
	}
	if on := states(withEventing); !on["siemforward"] || on["eventing"] {
		t.Fatalf("eventing on: applies_live siemforward=%v eventing=%v, want true, false", on["siemforward"], on["eventing"])
	}
	// Eventing selected and waiting for the next start holds back only what needs it.
	running := mustProfile(t, without)
	if appliesLive(withEventing, running, "siemforward") || !appliesLive(withEventing, running, "finops") {
		t.Fatalf("eventing waiting: applies_live siemforward=%v finops=%v, want false, true",
			appliesLive(withEventing, running, "siemforward"), appliesLive(withEventing, running, "finops"))
	}
}

// When sessions route their inference through the proxy, turning the proxy off
// in the running engine would fail a session's next model call mid-turn. That
// change waits for the next start like a boot-bound one, and the read says so;
// turning the proxy on, or off when nothing routes through it, applies live.
func TestTurningTheProxyOffWaitsWhileSessionsRouteThroughIt(t *testing.T) {
	routed := true
	was := routedInference
	routedInference = func() bool { return routed }
	t.Cleanup(func() { routedInference = was })
	with := append(standardModuleSelection(), "inferenceproxy")
	on, off := mustProfile(t, with), mustProfile(t, standardModuleSelection())
	if got := bootBoundChange(on, off); !slices.Contains(got, "inferenceproxy") {
		t.Fatalf("routed, proxy going off: boot-bound change = %v, want inferenceproxy", got)
	}
	if got := bootBoundChange(off, on); len(got) != 0 {
		t.Fatalf("routed, proxy going on: boot-bound change = %v, want none", got)
	}
	if appliesLive(with, on, "inferenceproxy") {
		t.Fatal("routed: turning the running proxy off reads applies_live true")
	}
	routed = false
	if got := bootBoundChange(on, off); len(got) != 0 {
		t.Fatalf("not routed, proxy going off: boot-bound change = %v, want none", got)
	}
	if !appliesLive(with, on, "inferenceproxy") {
		t.Fatal("not routed: turning the proxy off reads applies_live false")
	}
}
