// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/engine/enginetest"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	complianceschema "github.com/olivaresai/olivares/modules/schema/compliance"
	"github.com/olivaresai/olivares/modules/schema/compliance/holdtest"
	"github.com/olivaresai/olivares/sdk/event"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

type legalHoldEnv struct {
	h      *harness
	m      *Module
	st     store.Store
	tenant model.TenantID
	wsID   model.ID
	clk    *testClock
	authr  *auth.Authenticator
	human  auth.Principal
	bus    []event.Event
}

func runOnLegalHoldBackends(t *testing.T, fn func(t *testing.T, open func() *legalHoldEnv)) {
	t.Run("sqlite", func(t *testing.T) {
		fn(t, func() *legalHoldEnv { return newLegalHoldEnv(t, false) })
	})
	if !enginetest.PostgresAvailable(t) {
		t.Logf("%s unset: PostgreSQL NOT exercised (SQLite-only this run)", enginetest.EnvSuperuserDSN)
		return
	}
	t.Run("postgres", func(t *testing.T) {
		fn(t, func() *legalHoldEnv { return newLegalHoldEnv(t, true) })
	})
}

func newLegalHoldEnv(t *testing.T, postgres bool) *legalHoldEnv {
	t.Helper()
	ctx := context.Background()
	clk := &testClock{now: baseTime}
	gate := &holdtest.SubjectGate{}
	m := New(
		WithClock(clk),
		WithHoldGate(gate),
		WithRunner(&fakeRunner{}),
		WithCredentialSource(staticCred()),
		WithSessionWorkspaceRoot(t.TempDir()),
	)
	m.UseExecutionEnvironmentRef(testEnvRef)

	cfg := store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true}
	if postgres {
		pg := enginetest.IsolatedPostgres(t)
		cfg = store.Config{Engine: store.EnginePostgres, DSN: pg.App, MaxConns: 8}
	}
	st, err := openSessionsComplianceTemplateStore(ctx, t, cfg, func(reg store.ExtensionRegistry) error {
		if err := complianceschema.Register(reg); err != nil {
			return err
		}
		return m.RegisterSchema(reg)
	})
	if err != nil {
		t.Fatalf("engine.Open: %v", err)
	}

	h := newHarnessOnStore(t, m, st, nil)
	data := api.NewModuleData(st)
	m.RecoveryData = data
	gate.Records.Store(holdtest.Records(data))

	adminTok := h.adminLogin()
	tenant := h.createOrg(adminTok, "hold-"+model.NewID().String()[:8])

	var wsID model.ID
	if err := st.View(ctx, tenant, func(sc store.Scope) error {
		ws, err := sc.DefaultWorkspace(ctx)
		if err != nil {
			return err
		}
		wsID = ws.ID
		return nil
	}); err != nil {
		t.Fatalf("default workspace: %v", err)
	}

	authr := auth.NewAuthenticator(st, nil)
	human, err := authr.Authenticate(ctx, adminTok)
	if err != nil {
		t.Fatalf("authenticate admin: %v", err)
	}
	env := &legalHoldEnv{h: h, m: m, st: st, tenant: tenant, wsID: wsID, clk: clk, authr: authr, human: human}
	m.publishObservation = func(_ context.Context, e event.Event) error {
		env.bus = append(env.bus, e)
		return nil
	}
	return env
}

// seedManagedSession launches a real managed session via createProfiledTestRun,
// ensures its managed sessions.live row exists, and mints a real session bearer
// principal bound to its live Claim fence.
func (e *legalHoldEnv) seedManagedSession(t *testing.T, agentRef string) (runRef, sid string, liveID model.ID, lr *liveRun, principal auth.Principal) {
	t.Helper()
	ctx := context.Background()
	created, err := createProfiledTestRun(t, e.m, ctx, e.tenant, CreateRunParams{
		Transport: TransportStreamJSON,
		Isolation: IsolationNative,
		Actor:     "user:owner",
		ActorKind: model.ActorUser,
		AgentRef:  agentRef,
	})
	if err != nil {
		t.Fatalf("createProfiledTestRun: %v", err)
	}
	runRef = created.RunRef
	rec, err := e.m.loadRun(ctx, e.tenant, runRef)
	if err != nil {
		t.Fatalf("load run: %v", err)
	}
	sid = rec.String(colRunClaimSID)
	var ok bool
	lr, ok = e.m.rt.getLive(e.tenant, runRef)
	if !ok {
		t.Fatalf("launched run %s has no live handle", runRef)
	}
	if err := e.st.Mutate(ctx, e.tenant, func(sc store.Scope) error {
		liveRec, err := e.m.upsertManagedLive(ctx, sc, managedAliasInput{
			profileID: lr.profile.ProfileID, provider: lr.profile.Driver, externalID: "ext-" + runRef,
			sid: sid, runRef: runRef, launchID: lr.launchID, claimFence: lr.claim.Fence,
		}, lr.profile.EnvironmentRef, e.clk.get())
		if err != nil {
			return err
		}
		liveID = model.ID(liveRec.String(model.ColID))
		return nil
	}); err != nil {
		t.Fatalf("seed managed live row: %v", err)
	}
	wsID := model.ID(rec.String(colRunAuthzWorkspaceID))
	issuer := auth.NewSessionCredentials(e.authr, func(ctx context.Context, scope auth.SessionScope) error {
		return e.m.Authority(ctx, scope.TenantID, scope.SessionRef, scope.Holder, scope.Fence)
	})
	tok, err := issuer.Mint(ctx, e.human, auth.SessionScope{
		TenantID:    e.tenant,
		WorkspaceID: wsID,
		FolderRef:   runRef,
		SessionRef:  sid,
		RunRef:      runRef,
		AgentRef:    agentRef,
		Holder:      lr.claim.Holder,
		Fence:       lr.claim.Fence,
	})
	if err != nil {
		t.Fatalf("mint session credential: %v", err)
	}
	principal, err = issuer.Authenticate(ctx, tok)
	if err != nil {
		t.Fatalf("authenticate session credential: %v", err)
	}
	return runRef, sid, liveID, lr, principal
}

func TestLegalHoldAllowsSessionObservationsTimelineCostAndStop(t *testing.T) {
	runOnLegalHoldBackends(t, func(t *testing.T, open func() *legalHoldEnv) {
		scopes := []struct {
			name string
			hold func(sid string) holdtest.Hold
		}{
			{
				name: "tenant",
				hold: func(string) holdtest.Hold {
					return holdtest.Hold{Scope: complianceschema.HoldScopeTenant}
				},
			},
			{
				name: "class_session_timeline",
				hold: func(string) holdtest.Hold {
					return holdtest.Hold{Scope: complianceschema.HoldScopeClass, DataClass: complianceschema.ClassSessionTimeline}
				},
			},
			{
				name: "subject_agent_existing",
				hold: func(string) holdtest.Hold {
					return holdtest.Subject(complianceschema.SubjectKindAgent, "agent-held")
				},
			},
			{
				name: "subject_agent_nonexistent",
				hold: func(string) holdtest.Hold {
					return holdtest.Subject(complianceschema.SubjectKindAgent, "agent-does-not-exist")
				},
			},
			{
				name: "subject_session_existing",
				hold: func(sid string) holdtest.Hold {
					return holdtest.Subject(complianceschema.SubjectKindSession, sid)
				},
			},
			{
				name: "subject_session_nonexistent",
				hold: func(string) holdtest.Hold {
					return holdtest.Subject(complianceschema.SubjectKindSession, "osn_does-not-exist")
				},
			},
			{
				name: "subject_user",
				hold: func(string) holdtest.Hold {
					return holdtest.Subject(complianceschema.SubjectKindUser, "user-1")
				},
			},
			{
				name: "class_agent_memory",
				hold: func(string) holdtest.Hold {
					return holdtest.Hold{Scope: complianceschema.HoldScopeClass, DataClass: complianceschema.ClassAgentMemory}
				},
			},
		}

		for _, sc := range scopes {
			t.Run(sc.name, func(t *testing.T) {
				ctx := context.Background()
				env := open()
				runRef, sid, liveID, _, principal := env.seedManagedSession(t, "agent-held")
				if err := holdtest.Place(ctx, env.st, env.tenant, sc.hold(sid)); err != nil {
					t.Fatalf("place hold: %v", err)
				}

				// 1. Tool edge observation must update sessions.live, append sessions.timeline, and publish.
				env.clk.advance(time.Second)
				if err := env.m.RecordSessionObservation(ctx, principal, sdkmodel.EdgeObservation{
					OriginKind:   "session",
					OriginRef:    sid,
					ResourceKind: "file",
					ResourceRef:  "notes.md",
					ToolRef:      "Read",
					Mode:         sdkmodel.ModeRead,
					Source:       sdkmodel.SignalSource("hook"),
					ObservedAt:   env.clk.get(),
				}); err != nil {
					t.Fatalf("tool observation under %s hold failed: %v", sc.name, err)
				}

				// 2. Cost observation must update sessions.live, append sessions.timeline, and publish to spend ledger bus.
				env.clk.advance(time.Second)
				if err := env.m.RecordSessionObservation(ctx, principal, sdkmodel.CostSample{
					ProviderRef:  "anthropic",
					ModelRef:     "claude-sonnet-4",
					SessionRef:   sid,
					InputTokens:  120,
					OutputTokens: 45,
					CostMicroUSD: 350,
					OccurredAt:   env.clk.get(),
				}); err != nil {
					t.Fatalf("cost observation under %s hold failed: %v", sc.name, err)
				}

				// 3. Finding observation must update sessions.live and append sessions.timeline.
				env.clk.advance(time.Second)
				if err := env.m.RecordSessionObservation(ctx, principal, sdkmodel.FindingReport{
					Kind:        forensicFindingKind,
					SubjectKind: "session",
					SubjectRef:  sid,
					Title:       "context compacted",
					OccurredAt:  env.clk.get(),
				}); err != nil {
					t.Fatalf("finding observation under %s hold failed: %v", sc.name, err)
				}

				tl := timelineRows(t, env.st, env.tenant, []model.Filter{eq(colTLLiveRef, liveID.String())})
				if len(tl) != 3 {
					t.Fatalf("timeline rows under %s hold = %d, want 3", sc.name, len(tl))
				}
				if len(env.bus) != 3 {
					t.Fatalf("published bus observations under %s hold = %d, want 3", sc.name, len(env.bus))
				}

				// 4. Stopping the session (transition + endManagedLive) must succeed and set ended_at.
				env.clk.advance(time.Second)
				env.m.rt.dropLive(env.tenant, runRef)
				rec, err := env.m.loadRun(ctx, env.tenant, runRef)
				if err != nil {
					t.Fatalf("load run: %v", err)
				}
				dto, err := env.m.reconcileTerminal(ctx, env.tenant, runRef, rec, model.ActorSystem, model.ActorSystem, "stopped by user")
				if err != nil {
					t.Fatalf("stop/settle session under %s hold failed: %v", sc.name, err)
				}
				if dto.State != stateStopped {
					t.Fatalf("run state = %q, want %q", dto.State, stateStopped)
				}
				var endedAt string
				if err := env.st.View(ctx, env.tenant, func(s store.Scope) error {
					live, err := findLiveByID(ctx, s, liveID)
					if err != nil {
						return err
					}
					endedAt = live.String(colLiveEndedAt)
					if live.Int(colInputTokens) != 120 || live.Int(colOutputTokens) != 45 || live.Int(colCostMicroUSD) != 350 || live.Int(colToolCalls) != 1 {
						t.Fatalf("live counters lost: %+v", live)
					}
					return nil
				}); err != nil {
					t.Fatalf("read live row: %v", err)
				}
				if endedAt == "" {
					t.Fatalf("sessions.live ended_at empty after stop under %s hold", sc.name)
				}

				// 5. Resuming a stopped managed session under a hold clears ended_at and
				// advances last_event_at via upsertManagedLive without failing.
				env.clk.advance(time.Second)
				if err := env.st.Mutate(ctx, env.tenant, func(s store.Scope) error {
					live, err := findLiveByID(ctx, s, liveID)
					if err != nil {
						return err
					}
					_, err = env.m.upsertManagedLive(ctx, s, managedAliasInput{
						profileID:  live.String(colLiveProfileID),
						provider:   live.String(colLiveProvider),
						externalID: "ext-resumed-" + runRef,
						sid:        sid,
						runRef:     runRef,
					}, live.String(colLiveEnvRef), env.clk.get())
					return err
				}); err != nil {
					t.Fatalf("resume managed live under %s hold failed: %v", sc.name, err)
				}
			})
		}
	})
}

func TestLegalHoldRefusesDestructiveSessionMutations(t *testing.T) {
	runOnLegalHoldBackends(t, func(t *testing.T, open func() *legalHoldEnv) {
		ctx := context.Background()
		env := open()
		runRef, sid, liveID, _, principal := env.seedManagedSession(t, "agent-held")

		// Record initial additive activity before placing the hold.
		env.clk.advance(time.Second)
		if err := env.m.RecordSessionObservation(ctx, principal, sdkmodel.EdgeObservation{
			OriginKind: "session", OriginRef: sid,
			ResourceKind: resIdentityAgent, ResourceRef: "agent-held",
			ToolRef: "Read", Mode: sdkmodel.ModeRead, Source: sdkmodel.SignalSource("hook"),
			Labels:     map[string]string{labelPosture: "enforced", labelProjectFolder: "repo-a"},
			ObservedAt: env.clk.get(),
		}); err != nil {
			t.Fatalf("seed edge: %v", err)
		}
		env.clk.advance(time.Second)
		if err := env.m.RecordSessionObservation(ctx, principal, sdkmodel.CostSample{
			ProviderRef: "anthropic", ModelRef: "claude-sonnet-4", SessionRef: sid,
			InputTokens: 100, OutputTokens: 50, CostMicroUSD: 250, OccurredAt: env.clk.get(),
		}); err != nil {
			t.Fatalf("seed cost: %v", err)
		}
		env.clk.advance(time.Second)
		if err := env.m.RecordSessionObservation(ctx, principal, sdkmodel.FindingReport{
			Kind: forensicFindingKind, SubjectKind: "session", SubjectRef: sid,
			Title: "initial compaction", OccurredAt: env.clk.get(),
		}); err != nil {
			t.Fatalf("seed finding: %v", err)
		}
		tl := timelineRows(t, env.st, env.tenant, []model.Filter{eq(colTLLiveRef, liveID.String())})
		if len(tl) != 3 {
			t.Fatalf("seeded timeline rows = %d, want 3", len(tl))
		}
		tlID := model.ID(tl[0].String(model.ColID))

		// Also seed a non-managed (legacy) live row with ended_at, posture=observed,
		// engine, unclaimed_at and evasion_at set, plus a stopped managed live row
		// with ended_at set so we can verify every destructive direction stays refused.
		var legacyID, stoppedManagedID model.ID
		if err := env.st.Mutate(ctx, env.tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(liveKind)
			if err != nil {
				return err
			}
			nowTS := model.NewTimestamp(env.clk.get()).String()
			rec, err := repo.Create(ctx, model.Record{
				colSessionRef: "legacy-1", colInputTokens: int64(10), colOutputTokens: int64(5),
				colCostMicroUSD: int64(20), colEventCount: int64(2), colToolCalls: int64(1),
				colFirstEventAt: nowTS, colLastEventAt: nowTS, colLiveEndedAt: nowTS,
				colEngine: "claude", colPosture: postureObserved,
				colUnclaimedAt: nowTS, colEvasionAt: nowTS,
			})
			if err != nil {
				return err
			}
			legacyID = model.ID(rec.String(model.ColID))
			stoppedRec, err := repo.Create(ctx, model.Record{
				colSessionRef: "managed-stopped-1", colObservationScope: "managed:osn_stopped_1",
				colLiveCanonicalSID: "osn_stopped_1", colLiveRunRef: "run-stopped-1",
				colInputTokens: int64(10), colOutputTokens: int64(5), colCostMicroUSD: int64(20),
				colEventCount: int64(2), colToolCalls: int64(1),
				colFirstEventAt: nowTS, colLastEventAt: nowTS, colLiveEndedAt: nowTS,
				colRunAuthzWorkspaceID: env.wsID.String(),
			})
			if err != nil {
				return err
			}
			stoppedManagedID = model.ID(stoppedRec.String(model.ColID))
			return nil
		}); err != nil {
			t.Fatalf("seed legacy and stopped managed live rows: %v", err)
		}

		// Place an active tenant hold.
		if err := holdtest.Place(ctx, env.st, env.tenant, holdtest.Hold{Scope: complianceschema.HoldScopeTenant}); err != nil {
			t.Fatalf("place tenant hold: %v", err)
		}

		// Delete on sessions.live and sessions.timeline must be refused.
		for _, tc := range []struct {
			name string
			kind model.Kind
			id   model.ID
		}{
			{"delete_sessions_live", liveKind, liveID},
			{"delete_sessions_timeline", timelineKind, tlID},
		} {
			t.Run(tc.name, func(t *testing.T) {
				err := env.st.Mutate(ctx, env.tenant, func(sc store.Scope) error {
					repo, err := sc.Ext(tc.kind)
					if err != nil {
						return err
					}
					return repo.Delete(ctx, tc.id)
				})
				if !errors.Is(err, store.ErrDispositionHeld) {
					t.Fatalf("%s = %v, want store.ErrDispositionHeld", tc.name, err)
				}
			})
		}

		// Updating an existing sessions.timeline row must be refused.
		t.Run("update_sessions_timeline", func(t *testing.T) {
			err := env.st.Mutate(ctx, env.tenant, func(sc store.Scope) error {
				repo, err := sc.Ext(timelineKind)
				if err != nil {
					return err
				}
				rec, err := repo.Get(ctx, tlID)
				if err != nil {
					return err
				}
				rec[colTLTitle] = "tampered"
				_, err = repo.Update(ctx, rec)
				return err
			})
			if !errors.Is(err, store.ErrDispositionHeld) {
				t.Fatalf("update sessions.timeline = %v, want store.ErrDispositionHeld", err)
			}
		})

		// Destructive updates on sessions.live must all be refused.
		earlierTS := model.NewTimestamp(baseTime.Add(-time.Hour)).String()
		laterTS := model.NewTimestamp(env.clk.get().Add(time.Hour)).String()
		destructive := []struct {
			name   string
			id     model.ID
			mutate func(rec model.Record)
		}{
			{"shrink_input_tokens", liveID, func(r model.Record) { r[colInputTokens] = int64(10) }},
			{"shrink_output_tokens", liveID, func(r model.Record) { r[colOutputTokens] = int64(10) }},
			{"shrink_cost", liveID, func(r model.Record) { r[colCostMicroUSD] = int64(10) }},
			{"shrink_event_count", liveID, func(r model.Record) { r[colEventCount] = int64(0) }},
			{"shrink_tool_calls", liveID, func(r model.Record) { r[colToolCalls] = int64(0) }},
			{"backdate_last_event_at", liveID, func(r model.Record) { r[colLastEventAt] = earlierTS }},
			{"change_first_event_at", liveID, func(r model.Record) { r[colFirstEventAt] = earlierTS }},
			{"change_observation_scope", liveID, func(r model.Record) { r[colObservationScope] = "managed:other" }},
			{"change_canonical_sid", liveID, func(r model.Record) { r[colLiveCanonicalSID] = "osn_other" }},
			{"change_run_ref", liveID, func(r model.Record) { r[colLiveRunRef] = "other-run" }},
			{"change_profile_id", liveID, func(r model.Record) { r[colLiveProfileID] = "other-profile" }},
			{"reassign_agent_ref", liveID, func(r model.Record) { r[colAgentRef] = "other-agent" }},
			{"clear_agent_ref", liveID, func(r model.Record) { r[colAgentRef] = nil }},
			{"clear_summary", liveID, func(r model.Record) { r[colSummary] = nil }},
			{"overwrite_summary_same_ts", liveID, func(r model.Record) { r[colSummary] = "rewritten" }},
			{"clear_project", liveID, func(r model.Record) { r[colProject] = nil }},
			{"project_change_without_event_count_growth", liveID, func(r model.Record) { r[colProject] = "repo-other" }},
			{"clear_model_ref", liveID, func(r model.Record) { r[colModelRef] = nil }},
			{"model_ref_change_without_cost_or_time_movement", liveID, func(r model.Record) { r[colModelRef] = "claude-haiku-4" }},
			{"clear_posture", liveID, func(r model.Record) { r[colPosture] = nil }},
			{"posture_weaken_without_event_count_growth", liveID, func(r model.Record) { r[colPosture] = postureObserved }},
			{"posture_strengthen_observed_to_enforced", legacyID, func(r model.Record) { r[colPosture] = "enforced" }},
			{"tamper_current_tool_without_call", liveID, func(r model.Record) { r[colCurrentTool] = "Bash" }},
			{"current_action_emptied_while_tool_call_count_grows", liveID, func(r model.Record) {
				r[colToolCalls] = r.Int(colToolCalls) + 1
				r[colCurrentTool] = nil
			}},
			{"overwrite_engine", liveID, func(r model.Record) { r[colEngine] = "codex" }},
			{"overwrite_unclaimed_at", legacyID, func(r model.Record) { r[colUnclaimedAt] = laterTS }},
			{"overwrite_authz_workspace_id", liveID, func(r model.Record) { r[colRunAuthzWorkspaceID] = model.NewID().String() }},
			{"evasion_at_backdated", legacyID, func(r model.Record) { r[colEvasionAt] = earlierTS }},
			{"clear_session_ref_managed", liveID, func(r model.Record) { r[colSessionRef] = "" }},
			{"change_session_ref_legacy", legacyID, func(r model.Record) { r[colSessionRef] = "legacy-2" }},
			{"clear_ended_at_legacy", legacyID, func(r model.Record) { r[colLiveEndedAt] = nil }},
			{"backdate_ended_at_legacy", legacyID, func(r model.Record) { r[colLiveEndedAt] = earlierTS }},
			{"advance_ended_at_legacy", legacyID, func(r model.Record) { r[colLiveEndedAt] = laterTS }},
			{"advance_ended_at_managed", stoppedManagedID, func(r model.Record) { r[colLiveEndedAt] = laterTS }},
		}
		for _, tc := range destructive {
			t.Run(tc.name, func(t *testing.T) {
				err := env.st.Mutate(ctx, env.tenant, func(sc store.Scope) error {
					repo, err := sc.Ext(liveKind)
					if err != nil {
						return err
					}
					rec, err := repo.Get(ctx, tc.id)
					if err != nil {
						return err
					}
					tc.mutate(rec)
					_, err = repo.Update(ctx, rec)
					return err
				})
				if !errors.Is(err, store.ErrDispositionHeld) {
					t.Fatalf("%s = %v, want store.ErrDispositionHeld", tc.name, err)
				}
			})
		}

		// Cleanly stop the live run before cleanup so test teardown is quiet.
		env.m.rt.dropLive(env.tenant, runRef)
	})
}

// TestLegalHoldPreservesReplacedLiveLabelsOnTimeline proves that when project,
// posture or model_ref changes on sessions.live under an active legal hold, both
// the previous and new values are written onto the append-only sessions.timeline
// row in the same fold and remain readable via the store, timelineDTO, and
// TimelineByCredential on both SQLite and PostgreSQL.
func TestLegalHoldPreservesReplacedLiveLabelsOnTimeline(t *testing.T) {
	runOnLegalHoldBackends(t, func(t *testing.T, open func() *legalHoldEnv) {
		ctx := context.Background()
		env := open()

		// 1. Seed a pre-existing observed (legacy) row whose earlier timeline has no
		// label columns (matching a 1.0.0-1.0.5 store upgraded in place).
		const observedRef = "obs-labels-1"
		t0 := model.NewTimestamp(env.clk.get()).String()
		if err := env.st.Mutate(ctx, env.tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(liveKind)
			if err != nil {
				return err
			}
			_, err = repo.Create(ctx, model.Record{
				colSessionRef:   observedRef,
				colProject:      "repo-a",
				colPosture:      "enforced",
				colModelRef:     "claude-opus-4",
				colInputTokens:  int64(100),
				colOutputTokens: int64(25),
				colCostMicroUSD: int64(500),
				colEventCount:   int64(1),
				colToolCalls:    int64(1),
				colFirstEventAt: t0,
				colLastEventAt:  t0,
			})
			return err
		}); err != nil {
			t.Fatalf("seed observed live row: %v", err)
		}

		// 2. Seed a managed session with initial project/posture/model_ref and a
		// credential_id so we also verify TimelineByCredential export shape.
		runRef, sid, managedLiveID, _, principal := env.seedManagedSession(t, "agent-labels")
		const credID = "cred-labels-1"
		if err := env.st.Mutate(ctx, env.tenant, func(sc store.Scope) error {
			runs, err := sc.Ext(runKind)
			if err != nil {
				return err
			}
			rec, err := findRunRec(ctx, runs, runRef)
			if err != nil {
				return err
			}
			rec[colCredentialID] = credID
			_, err = runs.Update(ctx, rec)
			return err
		}); err != nil {
			t.Fatalf("stamp credential_id: %v", err)
		}
		env.clk.advance(time.Second)
		if err := env.m.RecordSessionObservation(ctx, principal, sdkmodel.EdgeObservation{
			OriginKind: "session", OriginRef: sid,
			ToolRef: "Read", ResourceRef: "README.md", Mode: sdkmodel.ModeRead,
			Source:     sdkmodel.SignalSource("hook"),
			Labels:     map[string]string{labelProjectFolder: "repo-a", labelPosture: "enforced"},
			ObservedAt: env.clk.get(),
		}); err != nil {
			t.Fatalf("initial managed edge: %v", err)
		}
		env.clk.advance(time.Second)
		if err := env.m.RecordSessionObservation(ctx, principal, sdkmodel.CostSample{
			ProviderRef: "anthropic", ModelRef: "claude-opus-4", SessionRef: sid,
			InputTokens: 100, OutputTokens: 25, CostMicroUSD: 500, OccurredAt: env.clk.get(),
		}); err != nil {
			t.Fatalf("initial managed cost: %v", err)
		}

		// Place an active tenant hold before changing project, posture and model_ref.
		if err := holdtest.Place(ctx, env.st, env.tenant, holdtest.Hold{Scope: complianceschema.HoldScopeTenant}); err != nil {
			t.Fatalf("place tenant hold: %v", err)
		}

		// Fold changes on the pre-existing observed row under the hold.
		env.clk.advance(time.Second)
		if err := env.m.onEdge(ctx, env.tenant.String(), sdkmodel.EdgeObservation{
			OriginKind: "session", OriginRef: observedRef,
			ToolRef: "Edit", ResourceRef: "main.go", Mode: sdkmodel.ModeWrite,
			Source:     sdkmodel.SignalSource("hook"),
			Labels:     map[string]string{labelProjectFolder: "repo-b", labelPosture: postureObserved},
			ObservedAt: env.clk.get(),
		}); err != nil {
			t.Fatalf("observed edge under hold: %v", err)
		}
		env.clk.advance(time.Second)
		if err := env.m.onCost(ctx, env.tenant.String(), sdkmodel.CostSample{
			ProviderRef: "anthropic", ModelRef: "claude-haiku-4", SessionRef: observedRef,
			InputTokens: 50, OutputTokens: 20, CostMicroUSD: 100, OccurredAt: env.clk.get(),
		}); err != nil {
			t.Fatalf("observed cost under hold: %v", err)
		}

		obsTL := timelineRows(t, env.st, env.tenant, legacyTimelineFilters(observedRef))
		if len(obsTL) != 2 {
			t.Fatalf("observed timeline rows = %d, want 2", len(obsTL))
		}
		edgeDTO := toTimelineDTO(obsTL[0])
		if edgeDTO.Project != "repo-b" || edgeDTO.PreviousProject != "repo-a" {
			t.Fatalf("observed edge project transition = (%q -> %q), want (repo-a -> repo-b)", edgeDTO.PreviousProject, edgeDTO.Project)
		}
		if edgeDTO.Posture != postureObserved || edgeDTO.PreviousPosture != "enforced" {
			t.Fatalf("observed edge posture transition = (%q -> %q), want (enforced -> observed)", edgeDTO.PreviousPosture, edgeDTO.Posture)
		}
		costDTO := toTimelineDTO(obsTL[1])
		if costDTO.ModelRef != "claude-haiku-4" || costDTO.PreviousModelRef != "claude-opus-4" {
			t.Fatalf("observed cost model transition = (%q -> %q), want (claude-opus-4 -> claude-haiku-4)", costDTO.PreviousModelRef, costDTO.ModelRef)
		}

		// Fold changes on the managed row under the hold and read via TimelineByCredential.
		env.clk.advance(time.Second)
		if err := env.m.RecordSessionObservation(ctx, principal, sdkmodel.EdgeObservation{
			OriginKind: "session", OriginRef: sid,
			ToolRef: "Edit", ResourceRef: "main.go", Mode: sdkmodel.ModeWrite,
			Source:     sdkmodel.SignalSource("hook"),
			Labels:     map[string]string{labelProjectFolder: "repo-b", labelPosture: postureObserved},
			ObservedAt: env.clk.get(),
		}); err != nil {
			t.Fatalf("managed edge under hold: %v", err)
		}
		env.clk.advance(time.Second)
		if err := env.m.RecordSessionObservation(ctx, principal, sdkmodel.CostSample{
			ProviderRef: "anthropic", ModelRef: "claude-haiku-4", SessionRef: sid,
			InputTokens: 50, OutputTokens: 20, CostMicroUSD: 100, OccurredAt: env.clk.get(),
		}); err != nil {
			t.Fatalf("managed cost under hold: %v", err)
		}

		_, credTL, _, _, err := env.m.TimelineByCredential(ctx, env.tenant, credID, 10, "")
		if err != nil {
			t.Fatalf("TimelineByCredential: %v", err)
		}
		if len(credTL) != 4 {
			t.Fatalf("managed timeline entries = %d, want 4", len(credTL))
		}
		if credTL[0].Project != "repo-a" || credTL[0].PreviousProject != "" || credTL[0].Posture != "enforced" || credTL[0].PreviousPosture != "" {
			t.Fatalf("initial managed edge labels = %+v", credTL[0])
		}
		if credTL[1].ModelRef != "claude-opus-4" || credTL[1].PreviousModelRef != "" {
			t.Fatalf("initial managed cost labels = %+v", credTL[1])
		}
		if credTL[2].Project != "repo-b" || credTL[2].PreviousProject != "repo-a" || credTL[2].Posture != postureObserved || credTL[2].PreviousPosture != "enforced" {
			t.Fatalf("changed managed edge labels = %+v", credTL[2])
		}
		if credTL[3].ModelRef != "claude-haiku-4" || credTL[3].PreviousModelRef != "claude-opus-4" {
			t.Fatalf("changed managed cost labels = %+v", credTL[3])
		}

		// The appended timeline rows carrying the history remain immutable under hold.
		managedTL := timelineRows(t, env.st, env.tenant, []model.Filter{eq(colTLLiveRef, managedLiveID.String())})
		if len(managedTL) != 4 {
			t.Fatalf("stored managed timeline rows = %d, want 4", len(managedTL))
		}
		if err := env.st.Mutate(ctx, env.tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(timelineKind)
			if err != nil {
				return err
			}
			rec, err := repo.Get(ctx, model.ID(managedTL[2].String(model.ColID)))
			if err != nil {
				return err
			}
			rec[colTLPrevProject] = "tampered"
			_, err = repo.Update(ctx, rec)
			return err
		}); !errors.Is(err, store.ErrDispositionHeld) {
			t.Fatalf("updating timeline label history = %v, want ErrDispositionHeld", err)
		}

		env.m.rt.dropLive(env.tenant, runRef)
	})
}

// TestDeferredSettlementWorkerStopRace verifies two invariants deterministically
// across 200 runs under -race:
//  1. Tick-before-stop with nil runtime data: the worker ticker fires and runs
//     sweepDeferredSettlements while m.Data == nil without panicking, then stops
//     cleanly and refuses to restart after stopDeferredSettlementWorker.
//  2. Concurrent deferHeldSettlement vs stopDeferredSettlementWorker cannot race
//     WaitGroup.Add with Wait or leave a worker running after Stop.
func TestDeferredSettlementWorkerStopRace(t *testing.T) {
	m := New()
	m.rt.deferredSettlementInterval = 200 * time.Microsecond
	tenant := model.TenantID(model.NewID())

	// Phase 1: deterministic tick-before-stop on nil runtime data (200 runs).
	for i := range 200 {
		m.rt.mu.Lock()
		m.rt.deferredSettlementStopped = false
		m.rt.deferredSettlements = nil
		m.rt.mu.Unlock()

		before := m.rt.deferredSettlementSweeps.Load()
		m.deferHeldSettlement(tenant, fmt.Sprintf("tick-run-%d", i), "deferred")

		deadline := time.Now().Add(2 * time.Second)
		for m.rt.deferredSettlementSweeps.Load() == before {
			if time.Now().After(deadline) {
				t.Fatalf("iteration %d: deferred settlement ticker did not fire before stop", i)
			}
			time.Sleep(100 * time.Microsecond)
		}

		m.stopDeferredSettlementWorker()
		m.deferHeldSettlement(tenant, fmt.Sprintf("late-run-%d", i), "deferred")

		m.rt.mu.Lock()
		running := m.rt.deferredSettlementCancel != nil
		m.rt.mu.Unlock()
		if running {
			t.Fatalf("iteration %d: deferred settlement worker restarted or stayed running after stop", i)
		}
	}

	// Phase 2: concurrent defer vs stop race (200 runs).
	for i := range 200 {
		m.rt.mu.Lock()
		m.rt.deferredSettlementStopped = false
		m.rt.deferredSettlements = nil
		m.rt.mu.Unlock()

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := range 20 {
				m.deferHeldSettlement(tenant, fmt.Sprintf("race-run-%d-%d", i, j), "deferred")
			}
		}()
		go func() {
			defer wg.Done()
			m.stopDeferredSettlementWorker()
		}()
		wg.Wait()
		m.stopDeferredSettlementWorker()

		m.rt.mu.Lock()
		running := m.rt.deferredSettlementCancel != nil
		m.rt.mu.Unlock()
		if running {
			t.Fatalf("race iteration %d: deferred settlement worker still running after stop", i)
		}
	}
}

func TestStartupRecoverySettlesStuckRunFromPriorVersionUnderHold(t *testing.T) {
	runOnLegalHoldBackends(t, func(t *testing.T, open func() *legalHoldEnv) {
		ctx := context.Background()
		env := open()
		probe := &dualCredentialProbe{now: env.clk.get}
		wireDualCredentialProbe(env.m, probe)
		env.m.RecoveryWorkSessionCreds = env.m.WorkSessionCreds
		env.m.RecoveryCommunicationSessionCreds = env.m.CommunicationSessionCreds

		// Seed a stuck "running" run with live work + communication credentials and an
		// open sessions.live row (ended_at == NULL, 0 timeline rows), as left by 1.0.0-1.0.5
		// while a tenant hold was active.
		runRef, sid, liveID, lr, _ := env.seedManagedSession(t, "agent-stuck")
		runRec, err := env.m.loadRun(ctx, env.tenant, runRef)
		if err != nil {
			t.Fatalf("load run: %v", err)
		}
		wsID := model.ID(runRec.String(colRunAuthzWorkspaceID))
		if wsID.IsZero() {
			wsID = env.wsID
		}
		workCred, err := env.m.rt.WorkSessionCreds.Mint(ctx, WorkSessionCredentialRequest{
			Tenant: env.tenant, SessionRef: sid, RunRef: runRef, AgentRef: "agent-stuck", ClaimFence: lr.claim.Fence,
		})
		if err != nil {
			t.Fatalf("issue work cred: %v", err)
		}
		commCred, err := env.m.rt.CommunicationSessionCreds.Mint(ctx, CommunicationSessionCredentialRequest{
			Tenant: env.tenant, WorkspaceID: wsID, SessionRef: sid, RunRef: runRef, AgentRef: "agent-stuck", ClaimFence: lr.claim.Fence,
		})
		if err != nil {
			t.Fatalf("issue comm cred: %v", err)
		}
		if err := env.st.Mutate(ctx, env.tenant, func(sc store.Scope) error {
			runs, err := sc.Ext(runKind)
			if err != nil {
				return err
			}
			rec, err := findRunRec(ctx, runs, runRef)
			if err != nil {
				return err
			}
			rec[colCommunicationWorkspaceID] = wsID.String()
			rec[colWorkCredentialID] = workCred.ID.String()
			rec[colWorkCredentialExpiresAt] = model.NewTimestamp(workCred.NotAfter).String()
			rec[colCommunicationCredentialID] = commCred.ID.String()
			rec[colCommunicationExpiresAt] = model.NewTimestamp(commCred.NotAfter).String()
			_, err = runs.Update(ctx, rec)
			return err
		}); err != nil {
			t.Fatalf("stamp credentials: %v", err)
		}
		probe.reset()
		// Simulate server restart: local process handle is gone, tenant hold is active.
		env.m.rt.dropLive(env.tenant, runRef)
		if err := holdtest.Place(ctx, env.st, env.tenant, holdtest.Hold{Scope: complianceschema.HoldScopeTenant}); err != nil {
			t.Fatalf("place tenant hold: %v", err)
		}

		// Recovery at boot must succeed, revoke both credentials, and settle the stuck run.
		if err := env.m.RecoverRuntimeCredentials(ctx, env.tenant); err != nil {
			t.Fatalf("RecoverRuntimeCredentials under tenant hold failed: %v", err)
		}
		calls := probe.snapshot()
		if calls.workRevoke != 1 || calls.commRevoke != 1 {
			t.Fatalf("credential revokes = work:%d comm:%d, want 1/1", calls.workRevoke, calls.commRevoke)
		}
		rec, err := env.m.loadRun(ctx, env.tenant, runRef)
		if err != nil {
			t.Fatalf("load run: %v", err)
		}
		if rec.String(colState) != stateStopped {
			t.Fatalf("recovered run state = %q, want %q", rec.String(colState), stateStopped)
		}
		if rec.String(colWorkCredentialID) != "" || rec.String(colCommunicationCredentialID) != "" {
			t.Fatalf("credential handles not cleared: work=%q comm=%q", rec.String(colWorkCredentialID), rec.String(colCommunicationCredentialID))
		}
		if err := env.st.View(ctx, env.tenant, func(sc store.Scope) error {
			live, err := findLiveByID(ctx, sc, liveID)
			if err != nil {
				return err
			}
			if live.String(colLiveEndedAt) == "" {
				t.Fatalf("sessions.live ended_at was not set on recovery")
			}
			return nil
		}); err != nil {
			t.Fatalf("read live row: %v", err)
		}
		// Still refuse deleting the held sessions.live row after recovery.
		if err := env.st.Mutate(ctx, env.tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(liveKind)
			if err != nil {
				return err
			}
			return repo.Delete(ctx, liveID)
		}); !errors.Is(err, store.ErrDispositionHeld) {
			t.Fatalf("deleting held sessions.live = %v, want ErrDispositionHeld", err)
		}
	})
}

// heldLiveUpdateData wraps api.ModuleData and injects store.ErrDispositionHeld
// on sessions.live updates while blockHeld is true, simulating a disposition
// refusal encountered during recovery row settlement.
type heldLiveUpdateData struct {
	inner     api.ModuleData
	blockHeld *atomic.Bool
}

func (d heldLiveUpdateData) View(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	return d.inner.View(ctx, tenant, fn)
}

func (d heldLiveUpdateData) Mutate(ctx context.Context, tenant model.TenantID, fn func(store.Scope) error) error {
	return d.inner.Mutate(ctx, tenant, func(sc store.Scope) error {
		return fn(heldLiveUpdateScope{Scope: sc, blockHeld: d.blockHeld})
	})
}

type heldLiveUpdateScope struct {
	store.Scope
	blockHeld *atomic.Bool
}

func (s heldLiveUpdateScope) Ext(kind model.Kind) (store.GenericRepo, error) {
	repo, err := s.Scope.Ext(kind)
	if err != nil || kind != liveKind {
		return repo, err
	}
	return heldLiveUpdateRepo{GenericRepo: repo, blockHeld: s.blockHeld}, nil
}

type heldLiveUpdateRepo struct {
	store.GenericRepo
	blockHeld *atomic.Bool
}

func (r heldLiveUpdateRepo) Update(ctx context.Context, rec model.Record) (model.Record, error) {
	if r.blockHeld.Load() {
		return nil, &store.HeldError{Kind: liveKind, Target: model.ID(rec.String(model.ColID))}
	}
	return r.GenericRepo.Update(ctx, rec)
}

type realAuthWorkCredSource struct {
	authr *auth.Authenticator
}

func (s realAuthWorkCredSource) Mint(ctx context.Context, req WorkSessionCredentialRequest) (WorkSessionCredential, error) {
	op, err := auth.NewSystemOperator("sessions-test", "mint work cred")
	if err != nil {
		return WorkSessionCredential{}, err
	}
	cred, err := s.authr.IssueWorkSessionCredential(ctx, op, auth.WorkSessionCredentialSpec{
		Tenant: req.Tenant, SessionRef: req.SessionRef, RunRef: req.RunRef,
		AgentRef: req.AgentRef, ClaimFence: req.ClaimFence,
	})
	if err != nil {
		return WorkSessionCredential{}, err
	}
	return WorkSessionCredential{
		ID: cred.ID, Token: cred.Token, Tenant: req.Tenant, SessionRef: req.SessionRef,
		RunRef: req.RunRef, AgentRef: req.AgentRef, ClaimFence: req.ClaimFence, NotAfter: cred.ExpiresAt,
	}, nil
}

func (s realAuthWorkCredSource) Renew(context.Context, model.ID, WorkSessionCredentialRequest) (time.Time, error) {
	return time.Time{}, errors.New("unused in test")
}

func (s realAuthWorkCredSource) Revoke(ctx context.Context, id model.ID, req WorkSessionCredentialRequest) error {
	op, err := auth.NewSystemOperator("sessions-test", "revoke work cred")
	if err != nil {
		return err
	}
	return s.authr.RevokeWorkSessionCredential(ctx, op, id, auth.WorkSessionCredentialSpec{
		Tenant: req.Tenant, SessionRef: req.SessionRef, RunRef: req.RunRef,
		AgentRef: req.AgentRef, ClaimFence: req.ClaimFence,
	})
}

type realAuthCommCredSource struct {
	authr *auth.Authenticator
}

func (s realAuthCommCredSource) Mint(ctx context.Context, req CommunicationSessionCredentialRequest) (CommunicationSessionCredential, error) {
	op, err := auth.NewSystemOperator("sessions-test", "mint comm cred")
	if err != nil {
		return CommunicationSessionCredential{}, err
	}
	cred, err := s.authr.IssueCommunicationSessionCredential(ctx, op, auth.CommunicationSessionCredentialSpec{
		Tenant: req.Tenant, WorkspaceID: req.WorkspaceID, SessionRef: req.SessionRef,
		RunRef: req.RunRef, AgentRef: req.AgentRef, ClaimFence: req.ClaimFence,
	})
	if err != nil {
		return CommunicationSessionCredential{}, err
	}
	return CommunicationSessionCredential{
		ID: cred.ID, Token: cred.Token, Tenant: req.Tenant, WorkspaceID: req.WorkspaceID,
		SessionRef: req.SessionRef, RunRef: req.RunRef, AgentRef: req.AgentRef,
		ClaimFence: req.ClaimFence, NotAfter: cred.ExpiresAt,
	}, nil
}

func (s realAuthCommCredSource) Renew(context.Context, model.ID, CommunicationSessionCredentialRequest) (time.Time, error) {
	return time.Time{}, errors.New("unused in test")
}

func (s realAuthCommCredSource) Revoke(ctx context.Context, id model.ID, req CommunicationSessionCredentialRequest) error {
	op, err := auth.NewSystemOperator("sessions-test", "revoke comm cred")
	if err != nil {
		return err
	}
	return s.authr.RevokeCommunicationSessionCredential(ctx, op, id, auth.CommunicationSessionCredentialSpec{
		Tenant: req.Tenant, WorkspaceID: req.WorkspaceID, SessionRef: req.SessionRef,
		RunRef: req.RunRef, AgentRef: req.AgentRef, ClaimFence: req.ClaimFence,
	})
}

func TestStartupRecoveryRevokesCredentialsAndDefersWhenSettlementHeld(t *testing.T) {
	runOnLegalHoldBackends(t, func(t *testing.T, open func() *legalHoldEnv) {
		ctx := context.Background()
		env := open()
		env.clk.mu.Lock()
		env.clk.now = time.Now().UTC()
		env.clk.mu.Unlock()
		runRef, sid, liveID, lr, _ := env.seedManagedSession(t, "agent-deferred")

		workSrc := realAuthWorkCredSource{authr: env.authr}
		commSrc := realAuthCommCredSource{authr: env.authr}
		env.m.WorkSessionCreds = workSrc
		env.m.CommunicationSessionCreds = commSrc
		env.m.RecoveryWorkSessionCreds = workSrc
		env.m.RecoveryCommunicationSessionCreds = commSrc
		env.m.EnableCommunicationSessionCredentials()
		env.m.rt.deferredSettlementInterval = 20 * time.Millisecond

		runRec, err := env.m.loadRun(ctx, env.tenant, runRef)
		if err != nil {
			t.Fatalf("load run: %v", err)
		}
		wsID := model.ID(runRec.String(colRunAuthzWorkspaceID))
		if wsID.IsZero() {
			wsID = env.wsID
		}
		workCred, err := workSrc.Mint(ctx, WorkSessionCredentialRequest{
			Tenant: env.tenant, SessionRef: sid, RunRef: runRef, AgentRef: "agent-deferred", ClaimFence: lr.claim.Fence,
		})
		if err != nil {
			t.Fatalf("mint work cred: %v", err)
		}
		commCred, err := commSrc.Mint(ctx, CommunicationSessionCredentialRequest{
			Tenant: env.tenant, WorkspaceID: wsID, SessionRef: sid, RunRef: runRef, AgentRef: "agent-deferred", ClaimFence: lr.claim.Fence,
		})
		if err != nil {
			t.Fatalf("mint comm cred: %v", err)
		}
		if err := env.st.Mutate(ctx, env.tenant, func(sc store.Scope) error {
			runs, err := sc.Ext(runKind)
			if err != nil {
				return err
			}
			rec, err := findRunRec(ctx, runs, runRef)
			if err != nil {
				return err
			}
			rec[colCommunicationWorkspaceID] = wsID.String()
			rec[colWorkCredentialID] = workCred.ID.String()
			rec[colWorkCredentialExpiresAt] = model.NewTimestamp(workCred.NotAfter).String()
			rec[colCommunicationCredentialID] = commCred.ID.String()
			rec[colCommunicationExpiresAt] = model.NewTimestamp(commCred.NotAfter).String()
			_, err = runs.Update(ctx, rec)
			return err
		}); err != nil {
			t.Fatalf("stamp credentials: %v", err)
		}
		// Verify both real bearers authenticate before recovery.
		if _, err := env.authr.Authenticate(ctx, workCred.Token); err != nil {
			t.Fatalf("work bearer precheck: %v", err)
		}
		if _, err := env.authr.Authenticate(ctx, commCred.Token); err != nil {
			t.Fatalf("comm bearer precheck: %v", err)
		}

		// Simulate restart with a defensive disposition refusal on settling the live
		// row (because sessions.live admits additive updates under hold, this exercises
		// the defensive fallback when another held kind or stricter policy refuses
		// the settlement transaction).
		env.m.rt.dropLive(env.tenant, runRef)
		var blockHeld atomic.Bool
		blockHeld.Store(true)
		env.m.RecoveryData = heldLiveUpdateData{inner: api.NewModuleData(env.st), blockHeld: &blockHeld}

		// Recovery must NOT fail promotion for a disposition refusal.
		if err := env.m.RecoverRuntimeCredentials(ctx, env.tenant); err != nil {
			t.Fatalf("RecoverRuntimeCredentials failed on held settlement: %v", err)
		}

		// Security invariant: BOTH live bearers must already be revoked even though the
		// row could not be settled yet!
		if _, err := env.authr.Authenticate(ctx, workCred.Token); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Fatalf("work bearer survived held-settlement recovery: err=%v, want ErrUnauthenticated", err)
		}
		if _, err := env.authr.Authenticate(ctx, commCred.Token); !errors.Is(err, auth.ErrUnauthenticated) {
			t.Fatalf("communication bearer survived held-settlement recovery: err=%v, want ErrUnauthenticated", err)
		}
		rec, err := env.m.loadRun(ctx, env.tenant, runRef)
		if err != nil {
			t.Fatalf("load run after deferred recovery: %v", err)
		}
		if rec.String(colWorkCredentialID) != "" || rec.String(colCommunicationCredentialID) != "" {
			t.Fatalf("revoked credential handles not cleared on run row: work=%q comm=%q",
				rec.String(colWorkCredentialID), rec.String(colCommunicationCredentialID))
		}
		if env.m.deferredSettlementCount() != 1 {
			t.Fatalf("deferredSettlementCount = %d, want 1", env.m.deferredSettlementCount())
		}

		// Once the hold/refusal clears, the deferred retry worker settles the run automatically.
		blockHeld.Store(false)
		waitFor(t, "deferred settlement clears", func() bool {
			return env.m.deferredSettlementCount() == 0
		})
		rec, err = env.m.loadRun(ctx, env.tenant, runRef)
		if err != nil {
			t.Fatalf("load settled run: %v", err)
		}
		if rec.String(colState) != stateStopped {
			t.Fatalf("settled run state = %q, want %q", rec.String(colState), stateStopped)
		}
		if err := env.st.View(ctx, env.tenant, func(sc store.Scope) error {
			live, err := findLiveByID(ctx, sc, liveID)
			if err != nil {
				return err
			}
			if live.String(colLiveEndedAt) == "" {
				t.Fatalf("sessions.live ended_at not set after deferred retry")
			}
			return nil
		}); err != nil {
			t.Fatalf("read live row: %v", err)
		}
	})
}

// holdDriverRunner spawns an in-process fake CLI/ACP child for each driver family so
// a real createRun -> handshake -> turn -> stopRun lifecycle runs end-to-end against
// a real store with an active legal hold.
type holdDriverRunner struct {
	driver string
	answer launchTermsAnswer
}

func (r *holdDriverRunner) Launch(_ context.Context, _ LaunchSpec) (Process, error) {
	p := &holdDriverProc{
		driver: r.driver,
		answer: r.answer,
		out:    make(chan OutputFrame, 64),
		done:   make(chan struct{}),
	}
	if r.driver == providerDriverClaude {
		p.out <- OutputFrame{
			Stream: streamStdout,
			Data:   []byte(`{"type":"system","subtype":"init","session_id":"claude-hold-sess"}`),
		}
	}
	return p, nil
}

type holdDriverProc struct {
	driver string
	answer launchTermsAnswer
	out    chan OutputFrame
	done   chan struct{}
	once   sync.Once
	mu     sync.Mutex
	closed bool
}

func (p *holdDriverProc) emit(data []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	p.out <- OutputFrame{Stream: streamStdout, Data: data}
}

func (p *holdDriverProc) Send(_ context.Context, line []byte) error {
	if p.driver == providerDriverClaude {
		p.emit([]byte(`{"type":"result","subtype":"success","session_id":"claude-hold-sess","total_cost_usd":0.002,"usage":{"input_tokens":12,"output_tokens":7}}`))
		return nil
	}
	var req struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  map[string]any  `json:"params"`
	}
	if err := json.Unmarshal(line, &req); err != nil {
		return nil
	}
	if len(req.ID) == 0 || string(req.ID) == "null" || req.Method == "" {
		return nil
	}
	var (
		result any
		ok     bool
	)
	if req.Method == acpMethodSessionPrompt {
		result, ok = map[string]any{
			"stopReason": "end_turn",
			"usage":      map[string]any{"inputTokens": 11, "outputTokens": 6},
		}, true
	} else if p.answer != nil {
		result, ok = p.answer(req.Method, req.Params)
	}
	if !ok {
		return nil
	}
	reply := map[string]any{"id": req.ID, "result": result}
	if req.JSONRPC != "" {
		reply["jsonrpc"] = req.JSONRPC
	}
	raw, err := json.Marshal(reply)
	if err != nil {
		return err
	}
	p.emit(raw)
	if req.Method == codexMethodTurnStart {
		// Emit turn/completed notification so Codex settles the turn cleanly.
		doneNotif := []byte(`{"method":"turn/completed","params":{"threadId":"thread-probe","turn":{"id":"turn-probe","status":"completed"}}}`)
		p.emit(doneNotif)
	}
	return nil
}

func (p *holdDriverProc) Output() <-chan OutputFrame { return p.out }

func (p *holdDriverProc) Wait() (int, error) {
	<-p.done
	return 0, nil
}

func (p *holdDriverProc) Stop(_ context.Context) error {
	p.once.Do(func() {
		p.mu.Lock()
		p.closed = true
		close(p.out)
		p.mu.Unlock()
		close(p.done)
	})
	return nil
}

func (p *holdDriverProc) PID() int { return 4242 }

func newLegalHoldEnvWithOpts(t *testing.T, postgres bool, extra ...Option) *legalHoldEnv {
	t.Helper()
	ctx := context.Background()
	clk := &testClock{now: baseTime}
	gate := &holdtest.SubjectGate{}
	opts := append([]Option{
		WithClock(clk),
		WithHoldGate(gate),
		WithRunner(&fakeRunner{}),
		WithCredentialSource(staticCred()),
		WithSessionWorkspaceRoot(t.TempDir()),
	}, extra...)
	m := New(opts...)
	m.UseExecutionEnvironmentRef(testEnvRef)

	cfg := store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true}
	if postgres {
		pg := enginetest.IsolatedPostgres(t)
		cfg = store.Config{Engine: store.EnginePostgres, DSN: pg.App, MaxConns: 8}
	}
	st, err := openSessionsComplianceTemplateStore(ctx, t, cfg, func(reg store.ExtensionRegistry) error {
		if err := complianceschema.Register(reg); err != nil {
			return err
		}
		return m.RegisterSchema(reg)
	})
	if err != nil {
		t.Fatalf("engine.Open: %v", err)
	}

	h := newHarnessOnStore(t, m, st, nil)
	data := api.NewModuleData(st)
	m.RecoveryData = data
	gate.Records.Store(holdtest.Records(data))

	adminTok := h.adminLogin()
	tenant := h.createOrg(adminTok, "hold-"+model.NewID().String()[:8])

	var wsID model.ID
	if err := st.View(ctx, tenant, func(sc store.Scope) error {
		ws, err := sc.DefaultWorkspace(ctx)
		if err != nil {
			return err
		}
		wsID = ws.ID
		return nil
	}); err != nil {
		t.Fatalf("default workspace: %v", err)
	}

	authr := auth.NewAuthenticator(st, nil)
	human, err := authr.Authenticate(ctx, adminTok)
	if err != nil {
		t.Fatalf("authenticate admin: %v", err)
	}
	env := &legalHoldEnv{h: h, m: m, st: st, tenant: tenant, wsID: wsID, clk: clk, authr: authr, human: human}
	m.publishObservation = func(_ context.Context, e event.Event) error {
		env.bus = append(env.bus, e)
		return nil
	}
	return env
}

// TestLegalHoldAllowsEveryDriverFamilyToRunTurnAndStop proves that under an active
// tenant-wide legal hold, EVERY driver family in the tree (Claude stream-json, Codex
// app-server, Grok, Cursor, OpenCode ACP, Gemini ACP, and the generic ACP Registry
// driver) starts, runs a turn, stops cleanly (state=stopped, sessions.live.ended_at
// set), and still refuses deletion of the held sessions.live row.
func TestLegalHoldAllowsEveryDriverFamilyToRunTurnAndStop(t *testing.T) {
	drivers := []struct {
		name   string
		driver string
		impl   ProviderDriver
		answer launchTermsAnswer
	}{
		{name: "claude_stream_json", driver: providerDriverClaude},
		{name: "codex_cli", driver: providerDriverCodex, impl: NewCodexDriver(), answer: launchTermsCodexAnswer},
		{name: "grok_cli", driver: providerDriverGrok, impl: NewGrokDriver(), answer: launchTermsGrokAnswer},
		{name: "cursor_acp", driver: providerDriverCursor, impl: NewCursorDriver(), answer: launchTermsCursorAnswer},
		{name: "opencode_acp", driver: providerDriverOpenCode, impl: NewOpenCodeDriver(), answer: launchTermsOpenCodeAnswer},
		{name: "gemini_acp", driver: providerDriverGemini, impl: NewGeminiDriver(), answer: launchTermsGeminiAnswer},
		{name: "generic_acp_vibe", driver: providerDriverVibe, impl: mustACPDriver(providerDriverVibe), answer: launchTermsVibeAnswer},
	}

	runDriverSuite := func(t *testing.T, postgres bool) {
		for _, dc := range drivers {
			t.Run(dc.name, func(t *testing.T) {
				ctx := context.Background()
				extra := []Option{
					WithRunner(&holdDriverRunner{driver: dc.driver, answer: dc.answer}),
					WithDriverTimeouts(5*time.Second, 5*time.Second),
				}
				if dc.impl != nil {
					extra = append(extra, WithProviderDriver(dc.impl))
				}
				if dc.driver == providerDriverCursor {
					fakeExe := filepath.Join(t.TempDir(), "cursor-agent")
					if err := os.WriteFile(fakeExe, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
						t.Fatalf("write fake cursor binary: %v", err)
					}
					extra = append(extra, WithDriverProgram(providerDriverCursor, fakeExe))
				}
				env := newLegalHoldEnvWithOpts(t, postgres, extra...)
				env.m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) {
					return true, true, nil
				}
				if err := holdtest.Place(ctx, env.st, env.tenant, holdtest.Hold{Scope: complianceschema.HoldScopeTenant}); err != nil {
					t.Fatalf("place tenant hold: %v", err)
				}

				userHome := t.TempDir()
				configHome := t.TempDir()
				if dc.driver == providerDriverGemini {
					configHome = filepath.Join(userHome, ".gemini")
					if err := os.MkdirAll(configHome, 0o700); err != nil {
						t.Fatalf("mkdir .gemini: %v", err)
					}
				}
				prof := mustCreateProfile(t, env.m, env.tenant, CreateProfileInput{
					Driver:      dc.driver,
					AuthSource:  AuthSourceAccountHome,
					ConfigHome:  configHome,
					UserHome:    userHome,
					DisplayName: "Hold driver " + dc.name,
				})
				params := CreateRunParams{
					Transport:          TransportStreamJSON,
					Isolation:          IsolationNative,
					ProviderProfileRef: prof.Ref,
					Actor:              "user:owner",
					ActorKind:          model.ActorUser,
					AgentRef:           "agent-" + dc.driver,
				}
				if dc.driver == providerDriverOpenCode {
					params.Model = "opencode/big-pickle"
				}
				created, err := env.m.createRun(ctx, env.tenant, params)
				if err != nil {
					t.Fatalf("%s createRun under tenant hold: %v", dc.name, err)
				}

				// Wait until the driver handshake / init frame binds the managed sessions.live row.
				var liveID model.ID
				waitFor(t, dc.name+" managed live row created", func() bool {
					var found bool
					_ = env.st.View(ctx, env.tenant, func(sc store.Scope) error {
						repo, err := sc.Ext(liveKind)
						if err != nil {
							return err
						}
						recs, _, err := repo.List(ctx, model.Query{Filters: []model.Filter{eq(colLiveRunRef, created.RunRef)}, Limit: 1})
						if err == nil && len(recs) == 1 {
							liveID = model.ID(recs[0].String(model.ColID))
							found = true
						}
						return nil
					})
					return found
				})

				// Drive a turn under the active hold.
				if err := env.m.sendTextInput(ctx, env.tenant, created.RunRef, "hello under hold"); err != nil {
					t.Fatalf("%s sendTextInput under tenant hold: %v", dc.name, err)
				}

				// Stop the session under the active hold (the POST .../stop path).
				if _, err := env.m.stopRun(ctx, env.tenant, created.RunRef, "user:owner", model.ActorUser); err != nil {
					t.Fatalf("%s stopRun under tenant hold: %v", dc.name, err)
				}

				// Wait for process exit + finalize transition + endManagedLive to settle.
				waitFor(t, dc.name+" run settles to stopped", func() bool {
					rec, err := env.m.loadRun(ctx, env.tenant, created.RunRef)
					return err == nil && rec.String(colState) == stateStopped
				})
				var endedAt string
				if err := env.st.View(ctx, env.tenant, func(sc store.Scope) error {
					live, err := findLiveByID(ctx, sc, liveID)
					if err != nil {
						return err
					}
					endedAt = live.String(colLiveEndedAt)
					return nil
				}); err != nil {
					t.Fatalf("%s read live row: %v", dc.name, err)
				}
				if endedAt == "" {
					t.Fatalf("%s sessions.live ended_at is empty after stop under hold", dc.name)
				}
				// Deleting the held sessions.live row must stay refused.
				if err := env.st.Mutate(ctx, env.tenant, func(sc store.Scope) error {
					repo, err := sc.Ext(liveKind)
					if err != nil {
						return err
					}
					return repo.Delete(ctx, liveID)
				}); !errors.Is(err, store.ErrDispositionHeld) {
					t.Fatalf("%s deleting held sessions.live = %v, want ErrDispositionHeld", dc.name, err)
				}
			})
		}
	}

	t.Run("sqlite", func(t *testing.T) { runDriverSuite(t, false) })
	if !enginetest.PostgresAvailable(t) {
		t.Logf("%s unset: PostgreSQL NOT exercised (SQLite-only this run)", enginetest.EnvSuperuserDSN)
		return
	}
	t.Run("postgres", func(t *testing.T) { runDriverSuite(t, true) })
}
