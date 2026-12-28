// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// HOT MID-SESSION MODEL, EFFORT & PROVIDER SWITCH (POST /v1/m/sessions/runs/{ref}/switch).
//
// Three honest tiers, previewable before click via dry_run: true:
//
//  1. live_hot: zero-restart protocol update (ACP session/set_config_option / session/set_model,
//     Codex next-turn model/effort, Claude Code engine-authored control_request set_model while
//     keeping raw user /input controlFrame blocked).
//  2. in_place_relaunch: same run_ref cleanly stopped and resumed under the new profile/model/effort
//     (e.g. Claude Code effort change, cross-account Claude Code move+resume, Grok model/effort).
//  3. handoff_created: seamless cross-driver (or non-Claude cross-account) handoff creating a
//     linked session from the conversation summary and transcript attachment.
//
// Governance: strictly launcher-only (404 to non-launchers and overseers), enforces
// provider_model_access, template model/effort pins, launch source bindings, LaunchGate
// (KeepLiveBearer on live_hot so active bearers are never revoked; read-only DryRun with
// zero DB/disk writes), pre-stop Tier-2 checks, workspace/profile data-class ceiling,
// budget/cost cap (fail-closed), work_lease_fence, refuseSecretBearing (409 on cross-account/
// cross-driver switch), detached completion contexts once side-effects start, durable pending
// switch state across human approvals, and atomic sessions.run.switched sealing.

const (
	switchModeLiveHot         = "live_hot"
	switchModeInPlaceRelaunch = "in_place_relaunch"
	switchModeHandoffCreated  = "handoff_created"

	eventSwitched    = "switched"
	auditRunSwitched = "sessions.run.switched"
)

// claudeSetModelWait bounds how long an engine-authored Claude Code set_model control_request
// waits for its control_response. switchEffectTimeout bounds detached live_hot completion,
// while switchRelaunchTimeout exceeds startQueueCeiling (20m) so a busy start queue never
// aborts a detached Tier-2 stop + copy + relaunch sequence. All three are variables so unit
// tests stay fast.
var (
	claudeSetModelWait    = 10 * time.Second
	switchEffectTimeout   = 60 * time.Second
	switchRelaunchTimeout = startQueueCeiling + 5*time.Minute
)

type switchRunRequest struct {
	ProviderProfileRef string `json:"provider_profile_ref,omitempty"`
	Model              string `json:"model,omitempty"`
	Effort             string `json:"effort,omitempty"`
	Summary            string `json:"summary,omitempty"`
	Name               string `json:"name,omitempty"`
	WorkLeaseFence     *int64 `json:"work_lease_fence,omitempty"`
	DryRun             bool   `json:"dry_run,omitempty"`
}

type switchRunResponse struct {
	ModeApplied       string            `json:"mode_applied"`
	DryRun            bool              `json:"dry_run,omitempty"`
	Allowed           bool              `json:"allowed"`
	WaitingApproval   bool              `json:"waiting_approval,omitempty"`
	ResumeApprovalRef string            `json:"resume_approval_ref,omitempty"`
	RefusalReason     string            `json:"refusal_reason,omitempty"`
	RefusalCode       string            `json:"refusal_code,omitempty"`
	Run               *runDTO           `json:"run,omitempty"`
	Handoff           *handoffResultDTO `json:"handoff,omitempty"`
}

// pendingSwitchSpec is the non-secret, references-only description of a Tier-2 switch
// persisted alongside colRunResumeApprovalRef while awaiting human launch approval so the
// run row's committed profile/model/effort are never mutated before the grant, and the
// approved relaunch applies the target settings and seals sessions.run.switched atomically.
type pendingSwitchSpec struct {
	ApprovalRef string `json:"approval_ref,omitempty"`
	Mode        string `json:"mode"`
	FromProfile string `json:"from_profile,omitempty"`
	ToProfile   string `json:"to_profile,omitempty"`
	FromModel   string `json:"from_model,omitempty"`
	ToModel     string `json:"to_model,omitempty"`
	FromEffort  string `json:"from_effort,omitempty"`
	ToEffort    string `json:"to_effort,omitempty"`
}

func encodePendingSwitch(spec pendingSwitchSpec) string {
	b, err := json.Marshal(spec)
	if err != nil {
		return ""
	}
	return string(b)
}

func decodePendingSwitch(raw string) (pendingSwitchSpec, bool) {
	if strings.TrimSpace(raw) == "" {
		return pendingSwitchSpec{}, false
	}
	var spec pendingSwitchSpec
	if err := json.Unmarshal([]byte(raw), &spec); err != nil || spec.Mode == "" {
		return pendingSwitchSpec{}, false
	}
	return spec, true
}

// switchOverrides carries effective model/effort overrides and an optional Tier-2 pending
// switch descriptor into resumeRunLocked or createRunInternal without mutating stored
// columns prior to launch.
type switchOverridesKey struct{}

type switchOverrides struct {
	model   string
	effort  string
	pending *pendingSwitchSpec
}

func withSwitchOverrides(ctx context.Context, modelRef, effort string, pending *pendingSwitchSpec) context.Context {
	if modelRef == "" && effort == "" && pending == nil {
		return ctx
	}
	return context.WithValue(ctx, switchOverridesKey{}, switchOverrides{
		model:   modelRef,
		effort:  effort,
		pending: pending,
	})
}

func switchOverridesFrom(ctx context.Context) (switchOverrides, bool) {
	ov, ok := ctx.Value(switchOverridesKey{}).(switchOverrides)
	return ov, ok
}

// uncertainLiveSwitchErr marks a live_hot wire command that was transmitted to the tool
// but timed out before confirmation, leaving the live tool's active model/effort unknown.
type uncertainLiveSwitchErr struct {
	cause error
}

func (e *uncertainLiveSwitchErr) Error() string { return e.cause.Error() }
func (e *uncertainLiveSwitchErr) Unwrap() error { return e.cause }

func isUncertainLiveSwitchErr(err error) bool {
	var unc *uncertainLiveSwitchErr
	if errors.As(err, &unc) {
		return true
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var re *runErr
	return errors.As(err, &re) && re.status == http.StatusGatewayTimeout
}

func detachedSwitchContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), switchEffectTimeout)
}

func detachedTier2SwitchContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), switchRelaunchTimeout)
}

// handleSwitchRun changes the model, the effort or the provider profile of a running or stopped session: in the running tool, by starting the tool again on the same conversation, or in a new session that goes on from a summary. The answer says which of them it was; with dry_run it says which it would be and changes nothing.
func (m *Module) handleSwitchRun(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	var body switchRunRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	if body.WorkLeaseFence != nil && *body.WorkLeaseFence <= 0 {
		writeJSON(w, http.StatusBadRequest, errorBody("work_lease_fence must be positive"))
		return
	}
	body.ProviderProfileRef = strings.TrimSpace(body.ProviderProfileRef)
	body.Model = strings.TrimSpace(body.Model)
	body.Effort = strings.TrimSpace(body.Effort)
	if body.ProviderProfileRef == "" && body.Model == "" && body.Effort == "" {
		writeJSON(w, http.StatusBadRequest, errorBody("switch requires at least one of provider_profile_ref, model, or effort"))
		return
	}
	if body.ProviderProfileRef != "" && !validProfileRef(body.ProviderProfileRef) {
		writeJSON(w, http.StatusBadRequest, errorBody("provider_profile_ref is not a valid profile reference"))
		return
	}
	if body.Model != "" && !validOpenProviderTerm(body.Model) {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid model"))
		return
	}
	if body.Effort != "" && !validOpenProviderTerm(body.Effort) {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid effort"))
		return
	}
	if len(body.Summary) > handoffSummaryMax {
		writeJSON(w, http.StatusBadRequest, errorBody("summary is too long"))
		return
	}

	res, err := m.switchRun(r.Context(), mc, chi.URLParam(r, "ref"), body)
	if err != nil {
		writeRuntimeControlErr(w, r, err)
		return
	}
	if !body.DryRun && res.WaitingApproval && res.ResumeApprovalRef != "" {
		w.Header().Set("Location", approvalURL(res.ResumeApprovalRef))
		writeJSON(w, http.StatusAccepted, res)
		return
	}
	if !body.DryRun && res.Handoff != nil && res.Handoff.State == stateWaitingApproval {
		w.Header().Set("Location", approvalURL(res.Handoff.ApprovalRef))
		writeJSON(w, http.StatusAccepted, res)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (m *Module) switchRun(ctx context.Context, mc api.ModuleContext, runRef string, req switchRunRequest) (switchRunResponse, error) {
	tenant := mc.Tenant
	release, err := m.rt.lockRunContext(ctx, liveKey(tenant, runRef))
	if err != nil {
		return switchRunResponse{}, err
	}
	released := false
	unlock := func() {
		if !released {
			released = true
			release()
		}
	}
	defer unlock()

	rec, err := m.loadRun(ctx, tenant, runRef)
	if err != nil {
		return switchRunResponse{}, err
	}
	// Defense-in-depth launcher-only check (ownedRunRoutes also enforces launcherOnlyRoutes).
	if !launches(rec, mc.Principal) {
		return switchRunResponse{}, store.ErrNotFound
	}

	state := rec.String(colState)
	switch state {
	case stateRunning, stateStopped, stateFailed:
	default:
		return switchRunResponse{}, conflictErr("session cannot be switched while in state " + state)
	}

	src := storedProfileSnapshot(rec)
	if src.ProfileID == "" {
		return switchRunResponse{}, conflictErr("legacy session has no proven provider profile and cannot be switched")
	}
	fromModel := rec.String(colRunModelRef)
	fromEffort := rec.String(colEffort)
	targetRef := req.ProviderProfileRef
	if targetRef == "" {
		targetRef = src.ProfileID
	}
	profileChanged := targetRef != src.ProfileID

	// Resolve target profile metadata early so we can classify the exact switch tier even on dry_run.
	var targetProfile ProviderProfile
	var targetPolicy sessionPolicy
	var dst ProviderHomeSnapshot
	var profileErr error
	if profileChanged {
		if err := m.refuseUnassignedTarget(ctx, mc, targetRef); err != nil {
			profileErr = err
		} else if resolvedDst, resolvedPolicy, rerr := m.resolveLaunchProfile(launchConfig(ctx), tenant, targetRef); rerr != nil {
			profileErr = rerr
		} else if prof, gerr := m.GetProfile(launchConfig(ctx), tenant, targetRef); gerr != nil {
			profileErr = gerr
		} else {
			dst = resolvedDst
			targetPolicy = resolvedPolicy
			targetProfile = prof
		}
	} else {
		if prof, gerr := m.GetProfile(launchConfig(ctx), tenant, src.ProfileID); gerr == nil {
			targetProfile = prof
			targetPolicy = profileSessionPolicy(prof)
		}
		dst = src
	}

	// Normalize Claude Code model aliases to exact model IDs before governance checks,
	// classification, or persistence (matching resolveClaudeModelAlias on launch/resume).
	if req.Model != "" && dst.Driver == providerDriverClaude && dst.ProviderRecordRef == "" {
		req.Model = claudeModelID(req.Model)
	}

	driverChanged := profileChanged && dst.Driver != "" && dst.Driver != src.Driver
	modelChanged := req.Model != "" && req.Model != fromModel
	effortChanged := req.Effort != "" && req.Effort != fromEffort
	lr, isLive := m.currentLiveOf(rec)

	mode := classifySwitchMode(rec, src, dst, profileChanged, driverChanged, modelChanged, effortChanged, lr, isLive)

	dryRefusal := func(err error) (switchRunResponse, error) {
		if !req.DryRun {
			return switchRunResponse{}, err
		}
		return switchRunResponse{
			ModeApplied:   mode,
			DryRun:        true,
			Allowed:       false,
			RefusalReason: err.Error(),
			RefusalCode:   switchRefusalCode(err),
		}, nil
	}

	if profileErr != nil {
		return dryRefusal(profileErr)
	}

	// Validate driver-specific model/effort terms BEFORE stopping or mutating anything.
	if req.Effort != "" && dst.Driver == providerDriverClaude && !validEffortLevels[req.Effort] {
		return dryRefusal(badRequest("invalid effort (want low|medium|high|xhigh|max)"))
	}

	// 1. Work-lease fence governance gate. Work-bound sessions retain their launch
	// commitment and cannot be stopped and relaunched in place (refuseLegacyControlUnderWork),
	// so refuse Tier 2 up front in both dry_run and execution rather than stopping first.
	if err := m.checkSwitchWorkFence(ctx, tenant, rec, req.WorkLeaseFence); err != nil {
		return dryRefusal(err)
	}
	if runHasWorkBinding(rec) {
		if mode == switchModeInPlaceRelaunch {
			return dryRefusal(&codedRunErr{
				runErr: conflictErr("work-bound session cannot be relaunched in place"),
				code:   "work_bound_relaunch_unsupported",
			})
		}
		if mode == switchModeHandoffCreated && state == stateRunning {
			if err := m.refuseUnfencedActiveWork(ctx, tenant, rec); err != nil {
				return dryRefusal(err)
			}
		}
	}

	// 2. Secret-bearing refusal (409 Conflict) on any cross-account or cross-driver switch.
	if profileChanged || driverChanged {
		if err := m.refuseSecretBearing(ctx, tenant, rec, "switched"); err != nil {
			return dryRefusal(err)
		}
	}

	// 3. Provider model access governance gate.
	asks := m.callerQuestions(ctx, mc)
	effectiveModel := req.Model
	if effectiveModel == "" && profileChanged {
		effectiveModel = targetProfile.DefaultModel
	}
	if effectiveModel != "" && dst.Driver == providerDriverClaude && dst.ProviderRecordRef == "" {
		effectiveModel = claudeModelID(effectiveModel)
	}
	if effectiveModel != "" && asks.modelAccess != nil {
		if err := asks.modelAccess(effectiveModel); err != nil {
			return dryRefusal(err)
		}
	}

	// 4. Workspace/profile data-class ceiling gate.
	if err := m.checkSwitchDataClassCeiling(ctx, tenant, rec, targetProfile); err != nil {
		return dryRefusal(err)
	}

	// 5. Budget / cost cap gate (fail-closed on unreadable limits; dry_run avoids TurnBudget
	//    FinOps writes because LaunchGate.Authorize runs read-only CheckBudget/CheckSpendLimit).
	if err := m.checkSwitchBudgetCap(ctx, tenant, rec, lr, req.DryRun); err != nil {
		return dryRefusal(err)
	}

	actor, actorKind := controlActor(ctx, mc.Principal)
	requestedModel := req.Model
	if requestedModel == "" {
		if profileChanged && targetProfile.DefaultModel != "" {
			requestedModel = effectiveModel
		} else {
			requestedModel = fromModel
		}
	}
	requestedEffort := req.Effort
	if requestedEffort == "" {
		requestedEffort = fromEffort
	}

	// 6. Full launch governance preflight (kill-switch, circuit breaker, template/policy
	// terms, source bindings on model & provider, and workspace resolution) before stopping
	// or sending any live switch command.
	ws, err := m.resolveLaunchWorkspace(ctx, tenant, rec.String(colWorkspaceRef))
	if err != nil {
		return dryRefusal(err)
	}
	defer ws.close()

	cand, tpl, storedSecretEnv, err := m.buildSwitchCandidate(ctx, tenant, rec, targetProfile, dst, targetPolicy, requestedModel, requestedEffort, actor, actorKind, mc.Principal.AgentIdentity, asks)
	if err != nil {
		return dryRefusal(err)
	}
	// Enforce session template pinned model/effort in BOTH dry_run and execution; always use
	// the merged cand.Model and cand.Effort (never raw req.Model / req.Effort) afterwards.
	if err := refuseTemplatePinnedSwitch(tpl, cand.TemplateID, dst.Driver, req.Model, req.Effort, cand.Model, cand.Effort); err != nil {
		return dryRefusal(err)
	}
	toModel := cand.Model
	toEffort := cand.Effort

	agentRef := cand.AgentRef
	if agentRef == "" && actorKind == model.ActorAgent {
		agentRef = actor
	}
	switchDims := stopDimsOf(runRef, agentRef, model.ID(rec.String(colRunLauncherUserID)), asks.userGroups, cand.RunOn, cand.ProviderHome)
	if err := m.preflightStop(ctx, tenant, switchDims); err != nil {
		return dryRefusal(err)
	}
	if err := m.refuseSuspendedResume(ctx, tenant, rec, agentRef); err != nil {
		return dryRefusal(err)
	}
	if err := m.refuseLaunchSources(ctx, tenant, &cand, ws, rec); err != nil {
		return dryRefusal(err)
	}
	if err := refuseNativeCustomPreset(cand, dst.Driver); err != nil {
		return dryRefusal(err)
	}
	if err := refuseGrokWithoutItsSandbox(cand, dst.Driver); err != nil {
		return dryRefusal(err)
	}
	if tool := nativeACPToolName(dst.Driver); tool != "" {
		if err := refuseACPUnsupportedControls(cand, tool); err != nil {
			return dryRefusal(err)
		}
	}

	// 7. Tier-specific preflight checks (read-only on dry_run: zero disk writes, zero DB writes).
	if mode == switchModeInPlaceRelaunch {
		if err := m.preflightTier2Switch(ctx, tenant, rec, state, profileChanged, src, targetProfile, &dst, ws, &cand, storedSecretEnv, asks); err != nil {
			return dryRefusal(err)
		}
	}
	if mode == switchModeHandoffCreated {
		if _, _, err := m.checkHandoffSource(ctx, tenant, rec); err != nil {
			return dryRefusal(err)
		}
	}

	if req.DryRun {
		// Route dry_run through the real LaunchGate.Authorize with DryRun: true so dry_run
		// and execution always agree on budgets, context policy, circuit breaker, and
		// critical-launch approval — with zero DB rows written and zero bearer revocation.
		if mode == switchModeLiveHot || mode == switchModeInPlaceRelaunch {
			dryLease := Lease{
				SID:    rec.String(colRunClaimSID),
				Holder: rec.String(colClaimHolder),
				Fence:  rec.Int(colClaimFence),
			}
			if isLive && lr != nil {
				dryLease = lr.claim
			}
			dryIntent := launchIntentFor(ctx, LaunchActionResume, runRef, cand, ws, dryLease)
			dryIntent.DryRun = true
			dryIntent.KeepLiveBearer = true
			if _, err := m.preflight(ctx, tenant, dryIntent, switchDims, dst.Driver); err != nil {
				if _, _, isWaiting := waitingApprovalFrom(err); isWaiting {
					return dryRefusal(&codedRunErr{
						runErr: conflictErr("switching this session requires human launch approval"),
						code:   "approval_required",
					})
				}
				return dryRefusal(err)
			}
		}
		dto := m.toRunDTO(rec)
		return switchRunResponse{
			ModeApplied: mode,
			DryRun:      true,
			Allowed:     true,
			Run:         &dto,
		}, nil
	}

	// Execute chosen tier.
	switch mode {
	case switchModeLiveHot:
		if !isLive || lr == nil {
			return switchRunResponse{}, conflictErr("session is no longer live for a hot switch")
		}
		// Run full LaunchGate.Authorize with KeepLiveBearer: true (budget, context policy,
		// circuit breaker, and human launch approval) WITHOUT revoking the running session's
		// active bearer token.
		switchIntent := launchIntentFor(ctx, LaunchActionResume, runRef, cand, ws, lr.claim)
		switchIntent.KeepLiveBearer = true
		if _, err := m.preflight(ctx, tenant, switchIntent, switchDims, dst.Driver); err != nil {
			if waiting, _, isWaiting := waitingApprovalFrom(err); isWaiting && waiting.ref != "" {
				return switchRunResponse{}, &codedRunErr{
					runErr: conflictErr("switching this session requires human launch approval (" + approvalURL(waiting.ref) + "); once approved, send the switch again"),
					code:   "approval_required",
				}
			}
			return switchRunResponse{}, err
		}
		// Re-check StopGate after budget admission and approval so a kill-switch engaged
		// during LaunchGate.Authorize still denies before sending any wire command.
		if err := m.preflightStop(ctx, tenant, switchDims); err != nil {
			return switchRunResponse{}, err
		}
		if err := m.assertRunAuthority(ctx, lr); err != nil {
			return switchRunResponse{}, err
		}
		if err := ctx.Err(); err != nil {
			return switchRunResponse{}, err
		}

		// Send only the effective merged terms (cand.Model / cand.Effort).
		wireReq := LiveSettingsRequest{}
		if req.Model != "" || toModel != fromModel {
			wireReq.Model = toModel
		}
		if req.Effort != "" || toEffort != fromEffort {
			wireReq.Effort = toEffort
		}

		// Once the wire side-effect begins, detach from client disconnect cancellation so a
		// dropped browser/HTTP request never leaves the tool running an unrecorded model.
		effectCtx, cancelEffect := detachedSwitchContext(ctx)
		defer cancelEffect()

		if err := m.applyLiveHotSwitch(effectCtx, lr, wireReq); err != nil {
			var partial *partialLiveSwitchErr
			if errors.As(err, &partial) && partial.appliedModel != "" {
				// Keep stored row and sealed audit consistent with the model that
				// actually took effect on the live tool before returning the effort error.
				pDetail := switchDetail(mode, src.ProfileID, targetRef, fromModel, partial.appliedModel, fromEffort, fromEffort)
				if _, terr := m.transition(effectCtx, tenant, runRef, transitionInput{
					event:      eventSwitched,
					actor:      actor,
					actorKind:  actorKind,
					detail:     pDetail,
					keepReason: true,
					guard:      guardRuntimeLaunch(lr.launchID),
					mutate: func(r model.Record) {
						setOrNull(r, colRunModelRef, partial.appliedModel)
					},
					within: func(ctx context.Context, sc store.Scope, r model.Record) error {
						return appendRunSwitchedAudit(ctx, sc, actor, actorKind, r, mode, src.ProfileID, targetRef, fromModel, partial.appliedModel, fromEffort, fromEffort, "")
					},
				}); terr != nil {
					return switchRunResponse{}, errors.Join(partial.cause, terr)
				}
				return switchRunResponse{}, partial.cause
			}
			if isUncertainLiveSwitchErr(err) {
				// The wire switch timed out after transmission: record an honest unknown
				// outcome in the lifecycle ledger and signed audit chain without claiming
				// the new model succeeded.
				auditCtx, cancelAudit := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
				defer cancelAudit()
				uDetail := fmt.Sprintf("switch outcome unknown (%s): profile %s->%s, model %s->%s, effort %s->%s (%s)",
					mode, src.ProfileID, targetRef, fromModel, toModel, fromEffort, toEffort, clipCause(err.Error()))
				if _, terr := m.transition(auditCtx, tenant, runRef, transitionInput{
					event:      eventSwitched,
					actor:      actor,
					actorKind:  actorKind,
					detail:     uDetail,
					keepReason: true,
					guard:      guardRuntimeLaunch(lr.launchID),
					within: func(ctx context.Context, sc store.Scope, r model.Record) error {
						return appendRunSwitchedOutcomeAudit(ctx, sc, actor, actorKind, r, mode, src.ProfileID, targetRef, fromModel, toModel, fromEffort, toEffort, "", "unknown", clipCause(err.Error()))
					},
				}); terr != nil {
					return switchRunResponse{}, errors.Join(err, terr)
				}
			}
			return switchRunResponse{}, err
		}

		detail := switchDetail(mode, src.ProfileID, targetRef, fromModel, toModel, fromEffort, toEffort)
		updated, err := m.transition(effectCtx, tenant, runRef, transitionInput{
			event:      eventSwitched,
			actor:      actor,
			actorKind:  actorKind,
			detail:     detail,
			keepReason: true,
			guard:      guardRuntimeLaunch(lr.launchID),
			mutate: func(r model.Record) {
				if wireReq.Model != "" {
					setOrNull(r, colRunModelRef, toModel)
				}
				if wireReq.Effort != "" {
					setOrNull(r, colEffort, toEffort)
				}
			},
			within: func(ctx context.Context, sc store.Scope, r model.Record) error {
				return appendRunSwitchedAudit(ctx, sc, actor, actorKind, r, mode, src.ProfileID, targetRef, fromModel, toModel, fromEffort, toEffort, "")
			},
		})
		if err != nil {
			return switchRunResponse{}, err
		}
		dto := m.toRunDTO(updated)
		return switchRunResponse{
			ModeApplied: switchModeLiveHot,
			Allowed:     true,
			Run:         &dto,
		}, nil

	case switchModeInPlaceRelaunch:
		if err := ctx.Err(); err != nil {
			return switchRunResponse{}, err
		}
		// Once the stop begins, complete stop + copy + start-queue wait + relaunch + audit/
		// pending persistence on a detached context exceeding startQueueCeiling (20m) so a
		// client disconnect or busy start queue never strands the session stopped.
		effectCtx, cancelEffect := detachedTier2SwitchContext(ctx)
		defer cancelEffect()
		// The caller's questions read under the context they were made with. The relaunch asks
		// them again, so they must not end with the request either.
		asks = m.callerQuestions(effectCtx, mc)

		if state == stateRunning {
			if _, _, err := m.stopRunLoaded(effectCtx, tenant, runRef, actor, actorKind, "switched settings for the next turn", rec); err != nil {
				return switchRunResponse{}, err
			}
		}
		pending := &pendingSwitchSpec{
			Mode:        switchModeInPlaceRelaunch,
			FromProfile: src.ProfileID,
			ToProfile:   targetRef,
			FromModel:   fromModel,
			ToModel:     toModel,
			FromEffort:  fromEffort,
			ToEffort:    toEffort,
		}
		resumeCtx := withSwitchOverrides(effectCtx, toModel, toEffort, pending)
		dto, err := m.resumeRunLocked(resumeCtx, tenant, runRef, actor, actorKind, mc.Principal.AgentIdentity, false, asks, "")
		if err != nil {
			if waiting, intent, isWaiting := waitingApprovalFrom(err); isWaiting && waiting.ref != "" {
				m.rememberPendingResumeIntent(tenant, runRef, waiting.ref, intent)
				cred, _ := auth.QueuedCredentialFrom(mc.Principal)
				cred = m.bindResumeCredential(effectCtx, runRef, cred)
				if !cred.ID.IsZero() && cred.Seal != "" {
					m.watchResumeApproval(tenant, runRef, waiting.ref, intent, cred, rec.String(model.ColID), model.ID(rec.String(colRunAuthzWorkspaceID)), false)
				}
				waitingDTO, gerr := m.getRun(effectCtx, tenant, runRef)
				if gerr != nil {
					waitingDTO = m.toRunDTO(rec)
					waitingDTO.ResumeApprovalRef = waiting.ref
				}
				return switchRunResponse{
					ModeApplied:       switchModeInPlaceRelaunch,
					Allowed:           false,
					WaitingApproval:   true,
					ResumeApprovalRef: waiting.ref,
					RefusalReason:     "switching this session requires human launch approval",
					RefusalCode:       "approval_required",
					Run:               &waitingDTO,
				}, nil
			}
			return switchRunResponse{}, err
		}
		return switchRunResponse{
			ModeApplied: switchModeInPlaceRelaunch,
			Allowed:     true,
			Run:         &dto,
		}, nil

	case switchModeHandoffCreated:
		if err := ctx.Err(); err != nil {
			return switchRunResponse{}, err
		}
		// Release the non-reentrant per-run lock before delegating to handoffRun, which acquires it.
		unlock()
		handoffCtx := withSwitchOverrides(withHomeReader(ctx, tenant, mc.Principal.Actor()), toModel, toEffort, nil)
		handoff, err := m.handoffRun(handoffCtx, mc, runRef, handoffRunRequest{
			ProviderProfileRef: targetRef,
			Summary:            req.Summary,
			Name:               req.Name,
		})
		if err != nil {
			return switchRunResponse{}, err
		}
		auditCtx, cancelAudit := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancelAudit()
		if err := m.sealSwitchAudit(auditCtx, tenant, runRef, actor, actorKind, mode, src.ProfileID, targetRef, fromModel, toModel, fromEffort, toEffort, handoff.RunRef); err != nil {
			m.warnf("sessions: switch audit event could not be sealed after handoff", "run_ref", runRef, "new_run_ref", handoff.RunRef, "err", redactErr(err))
		}
		return switchRunResponse{
			ModeApplied: switchModeHandoffCreated,
			Allowed:     true,
			Handoff:     &handoff,
		}, nil
	}

	return switchRunResponse{}, conflictErr("unsupported switch mode")
}

// buildSwitchCandidate resolves the full launch terms (template, profile policy, model alias,
// speed, secrets, credentials, deadline) read-only for preflight governance checks using the
// shared storedRunBaseParams builder.
func (m *Module) buildSwitchCandidate(
	ctx context.Context,
	tenant model.TenantID,
	rec model.Record,
	targetProfile ProviderProfile,
	dst ProviderHomeSnapshot,
	targetPolicy sessionPolicy,
	toModel, toEffort, actor, actorKind, agentIdentity string,
	asks callerAsks,
) (CreateRunParams, templateDTO, []SecretEnvRef, error) {
	standardsRefs, err := decodeStandardsRefs(rec.String(colRunStandardsRefs))
	if err != nil {
		return CreateRunParams{}, templateDTO{}, nil, m.errStandardsUnreadable(err)
	}
	egressGrants, _ := decodeEgressGrants(rec.String(colRunEgressGrants))
	p, storedSecretEnv, err := m.storedRunBaseParams(rec, actor, actorKind, agentIdentity, standardsRefs, egressGrants, m.launcherGrants(tenant, rec, asks))
	if err != nil {
		return CreateRunParams{}, templateDTO{}, nil, err
	}
	p.Model = toModel
	p.Effort = toEffort
	snap := dst
	p.ProviderProfileRef = dst.ProfileID
	p.ProviderHome = &snap
	p.orchestrationGrant = targetPolicy.workGrant
	p.admittedProfile = targetProfile.ID

	tpl, _, err := m.prepareLaunchTerms(ctx, tenant, &p, targetPolicy)
	if err != nil {
		return CreateRunParams{}, templateDTO{}, nil, err
	}
	p.askCallerQuestions()
	p.PermissionMode = launchPermissionMode(dst.Driver, p.PermissionMode)
	return p, tpl, storedSecretEnv, nil
}

// preflightTier2Switch runs all preventable resumeRunLocked checks BEFORE stopping a live
// session (and during dry_run) with zero disk or database writes so refusals never strand
// a running session in stopped state.
func (m *Module) preflightTier2Switch(
	ctx context.Context,
	tenant model.TenantID,
	rec model.Record,
	state string,
	profileChanged bool,
	src ProviderHomeSnapshot,
	targetProfile ProviderProfile,
	dst *ProviderHomeSnapshot,
	ws *resolvedWorkspace,
	cand *CreateRunParams,
	storedSecretEnv []SecretEnvRef,
	asks callerAsks,
) error {
	runRef := rec.String(colRunRef)
	if !profileChanged {
		if _, _, _, err := m.revalidateResumeProfile(ctx, tenant, rec, asks.profileAccess); err != nil {
			return err
		}
	}
	placementPrincipal, _ := api.RequestPrincipal(ctx)
	if _, err := m.checkRunPlacement(ctx, tenant, rec.String(colRunOn), placementPrincipal); err != nil {
		return err
	}
	if err := m.refuseUnsupportedIsolation(ctx, Isolation(rec.String(colIsolation))); err != nil {
		return err
	}
	askedPreset := (LaunchIntent{PermissionMode: rec.String(colPermissionMode)}).Preset()
	if err := asks.refuseWorkspace(rec.String(colWorkspaceRef), askedPreset); err != nil {
		return err
	}
	if err := cand.checkTemplateWorkspace(ws); err != nil {
		return err
	}
	if askedPreset == PresetReadOnly && launchPreset(*cand) != PresetReadOnly {
		if err := asks.refuseWorkspace(rec.String(colWorkspaceRef), launchPreset(*cand)); err != nil {
			return err
		}
	}
	// Resolve workspace directory read-only so checkProjectConfig evaluates the exact path
	// without creating directories during dry_run.
	if ws == nil {
		dir, err := m.runWorkspaceDirPath(runRef)
		if err != nil {
			return err
		}
		if stored := rec.String(colRunWorkspacePath); stored != "" && stored != dir {
			return conflictErr(
				"this session ran in a directory this node no longer resolves to; " +
					"resume is refused rather than continued somewhere else")
		}
		cand.WorkspaceDir = dir
		cand.WorkspaceDirOwned = true
	} else if stored := rec.String(colRunWorkspacePath); rec.String(colRunWorktreeBranch) != "" && stored != "" {
		cand.WorkspaceDir = stored
	} else {
		cand.WorkspaceDir = ws.rootReal
	}

	cand.SecretEnv, cand.grantedSecretEnv = ungrantedSecretEnv(storedSecretEnv), grantedSecretEnv(storedSecretEnv)
	if err := cand.bindGrantedSecrets(ctx); err != nil {
		return err
	}
	if err := validateSecretEnv(cand.SecretEnv, cand.EnvAllow); err != nil {
		return err
	}
	cand.askCallerQuestions()
	if err := m.refuseSecretEnv(ctx, tenant, cand, runRef); err != nil {
		return err
	}
	if err := refuseEnvAllowFor(cand); err != nil {
		return err
	}
	if hasUngrantedSecretEnv(cand.SecretEnv) && m.rt.ProviderVault == nil {
		return &runErr{http.StatusServiceUnavailable,
			"this session names secrets that agents use, and no sealed store is wired on this node to open them (the launch is denied)"}
	}
	if err := m.refuseGitReadFor(*cand); err != nil {
		return err
	}
	if err := m.refuseCredentialsFor(*cand); err != nil {
		return err
	}
	if err := refuseUnrestrictedFor(cand.PermissionMode, cand.MayRunUnrestricted); err != nil {
		return err
	}
	// Allow switching account/model while held by a usage/quota limit; refuse only when a
	// turn, approval wait, or startup is actively in flight.
	if state == stateRunning {
		if hold := m.queueHold(rec); hold != "" && hold != queueHoldLimit {
			return conflictErr("wait for the current turn to finish before switching")
		}
	} else {
		if err := m.refuseUncollectedProcess(tenant, runRef, state, "switch"); err != nil {
			return err
		}
	}
	if profileChanged {
		if err := m.provenSourceHome(ctx, tenant, rec, src); err != nil {
			return err
		}
		resolved, err := m.resolveSwitchTargetHomes(ctx, tenant, targetProfile, *dst, runHomeOwner(rec), true)
		if err != nil {
			return err
		}
		*dst = resolved
		snap := resolved
		cand.ProviderHome = &snap
		if sid := rec.String(colClaudeSessionID); sid != "" {
			if err := m.refuseBoundScopedAlias(ctx, tenant, resolved, sid, rec.String(colRunClaimSID)); err != nil {
				return err
			}
		}
	}
	if cand.ProviderHome != nil && cand.RunOn == "" && (profileChanged || !ranInSessionHome(tenant, rec)) {
		if err := m.rt.homes.canEnter(*cand.ProviderHome, runRef, handedOwnValues(*cand)); err != nil {
			return err
		}
	}
	projectConfig := m.checkProjectConfig(ctx, tenant, *cand, ws)
	if projectConfig.refusal != nil && !m.claudeHooksMayApply(*cand) {
		return projectConfig.refusal
	}
	excludeRef := ""
	if state == stateRunning {
		excludeRef = runRef
	}
	if err := m.refuseOverSessionCapExcluding(ctx, tenant, model.ID(rec.String(colRunLauncherUserID)), excludeRef); err != nil {
		return err
	}
	if err := m.ensureRuntimeCredentialWiring(); err != nil {
		return err
	}
	return m.ensureRuntimeCredentialReadiness(ctx)
}

func hasUngrantedSecretEnv(refs []SecretEnvRef) bool {
	for _, ref := range refs {
		if ref.Grant == "" {
			return true
		}
	}
	return false
}

func sameSwitchModel(driver, a, b string) bool {
	if a == b {
		return true
	}
	return driver == providerDriverClaude && claudeModelID(a) == claudeModelID(b)
}

func templateLabel(tpl templateDTO, id string) string {
	if strings.TrimSpace(tpl.Name) != "" {
		return tpl.Name
	}
	return id
}

// refuseTemplatePinnedSwitch refuses a switch whose requested model or effort was
// overridden by the session's template so neither dry_run nor execution silently runs or
// audits a term the template forbids.
func refuseTemplatePinnedSwitch(tpl templateDTO, templateID, driver, askedModel, askedEffort, mergedModel, mergedEffort string) error {
	label := templateLabel(tpl, templateID)
	if askedModel != "" && mergedModel != "" && !sameSwitchModel(driver, askedModel, mergedModel) {
		return &codedRunErr{
			runErr: conflictErr(fmt.Sprintf("session template %q pins model %q and cannot be switched to %q", label, mergedModel, askedModel)),
			code:   "template_pins_model",
		}
	}
	if askedEffort != "" && mergedEffort != "" && mergedEffort != askedEffort {
		return &codedRunErr{
			runErr: conflictErr(fmt.Sprintf("session template %q pins effort %q and cannot be switched to %q", label, mergedEffort, askedEffort)),
			code:   "template_pins_effort",
		}
	}
	return nil
}

// resolveSwitchTargetHomes checks (and when dryRun is false, creates) the target homes
// for a cross-profile switch. dryRun never writes directories or files to disk.
func (m *Module) resolveSwitchTargetHomes(
	ctx context.Context,
	tenant model.TenantID,
	prof ProviderProfile,
	snap ProviderHomeSnapshot,
	owner homeOwner,
	dryRun bool,
) (ProviderHomeSnapshot, error) {
	if !dryRun {
		return m.sessionHomes(ctx, tenant, prof, snap, owner)
	}
	if !m.sharedHome(prof, owner) {
		for _, home := range []string{snap.UserHome, snap.ConfigHome} {
			for _, root := range m.persons.within(home) {
				if err := m.persons.refuseUncoverable(ctx, root); err != nil {
					return ProviderHomeSnapshot{}, err
				}
			}
		}
		return snap, nil
	}
	configHome, userHome, err := m.ownerHomes(tenant, prof, owner, false)
	if err != nil {
		return ProviderHomeSnapshot{}, err
	}
	for _, root := range m.persons.within(userHome) {
		if err := m.persons.refuseUncoverable(ctx, root); err != nil {
			return ProviderHomeSnapshot{}, err
		}
	}
	if err := m.persons.admit(ctx, userHome); err != nil {
		return ProviderHomeSnapshot{}, err
	}
	snap.ConfigHome, snap.UserHome = configHome, userHome
	return snap, nil
}

func classifySwitchMode(
	rec model.Record,
	src, dst ProviderHomeSnapshot,
	profileChanged, driverChanged, modelChanged, effortChanged bool,
	lr *liveRun,
	isLive bool,
) string {
	if driverChanged {
		return switchModeHandoffCreated
	}
	if profileChanged {
		// Only Claude Code carries conversation files across homes cleanly on the same run_ref.
		if src.Driver != providerDriverClaude && rec.String(colClaudeSessionID) != "" {
			return switchModeHandoffCreated
		}
		return switchModeInPlaceRelaunch
	}
	if !isLive || lr == nil || rec.String(colState) != stateRunning {
		return switchModeInPlaceRelaunch
	}
	// Frame-driven Claude Code supports Tier 1 set_model via engine-authored control_request;
	// effort changes require Tier 2 in-place relaunch until live effort switching is proven.
	if lr.session == nil {
		if Transport(rec.String(colTransport)) == TransportStreamJSON && !effortChanged {
			return switchModeLiveHot
		}
		return switchModeInPlaceRelaunch
	}
	if ls, ok := lr.session.(LiveSettingsSession); ok {
		caps := ls.LiveSettingsCapabilities()
		if (!modelChanged || caps.Model) && (!effortChanged || caps.Effort) {
			return switchModeLiveHot
		}
	}
	return switchModeInPlaceRelaunch
}

func (m *Module) applyLiveHotSwitch(ctx context.Context, lr *liveRun, req LiveSettingsRequest) error {
	if lr.session == nil {
		if req.Model == "" {
			return nil
		}
		return m.sendClaudeSetModel(ctx, lr, req.Model)
	}
	ls, ok := lr.session.(LiveSettingsSession)
	if !ok {
		return conflictErr("this session driver does not support live hot switching")
	}
	return ls.ApplyLiveSettings(ctx, req)
}

// sendClaudeSetModel sends an engine-authored control_request (subtype "set_model") on the
// Claude Code stream-json stdin and awaits its correlated control_response. Raw user /input
// remains blocked by controlFrame(line) in streamjson.go.
func (m *Module) sendClaudeSetModel(ctx context.Context, lr *liveRun, modelRef string) error {
	id := "olv-switch-" + string(model.NewID())
	line, err := json.Marshal(map[string]any{
		"type":       "control_request",
		"request_id": id,
		"request": map[string]any{
			"subtype": "set_model",
			"model":   modelRef,
		},
	})
	if err != nil {
		return err
	}
	proc := lr.process()
	if proc == nil {
		return conflictErr("session has no process to switch")
	}
	cursor := lr.ring.cursorNow()
	if err := proc.Send(ctx, line); err != nil {
		return &runErr{http.StatusBadGateway, "could not send model switch request to Claude Code"}
	}
	timer := time.NewTimer(claudeSetModelWait)
	defer timer.Stop()
	for {
		wake := lr.ring.wait()
		rd := lr.ring.readFrom(cursor)
		for _, f := range rd.frames {
			if f.Stream != streamStdout || !bytes.Contains(f.Data, []byte(id)) {
				continue
			}
			var resp struct {
				Type     string `json:"type"`
				Response struct {
					Subtype   string `json:"subtype"`
					RequestID string `json:"request_id"`
					Error     string `json:"error"`
				} `json:"response"`
			}
			if json.Unmarshal(bytes.TrimSpace(f.Data), &resp) != nil || resp.Type != "control_response" || resp.Response.RequestID != id {
				continue
			}
			if resp.Response.Subtype == "success" {
				return nil
			}
			msg := "Claude Code refused the model switch"
			if resp.Response.Error != "" {
				msg += ": " + clipCause(resp.Response.Error)
			}
			return &runErr{http.StatusConflict, msg}
		}
		cursor = rd.next
		if rd.closed {
			return &runErr{http.StatusConflict, "the session ended before Claude Code confirmed the model switch"}
		}
		select {
		case <-wake:
		case <-ctx.Done():
			return &uncertainLiveSwitchErr{cause: &runErr{http.StatusGatewayTimeout, "Claude Code did not confirm the model switch before the deadline; live tool state is unknown"}}
		case <-timer.C:
			return &uncertainLiveSwitchErr{cause: &runErr{http.StatusGatewayTimeout, "Claude Code did not confirm the model switch in time; live tool state is unknown"}}
		}
	}
}

func (m *Module) checkSwitchWorkFence(ctx context.Context, tenant model.TenantID, rec model.Record, fence *int64) error {
	if !runHasWorkBinding(rec) {
		return nil
	}
	if fence == nil {
		return m.refuseUnfencedActiveWork(ctx, tenant, rec)
	}
	storedFence := rec.Int(colRunWorkLeaseFence)
	if *fence != storedFence {
		return &codedRunErr{
			runErr: conflictErr("work_lease_fence does not match this session's current lease"),
			code:   "stale_fence",
		}
	}
	// Verify lease is still active if a lease table exists.
	var state string
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		state = runWorkLeaseState(ctx, sc, rec)
		return nil
	})
	if err != nil {
		return err
	}
	if state == "ended" {
		return &codedRunErr{
			runErr: conflictErr("this session's work lease has ended"),
			code:   "stale_fence",
		}
	}
	return nil
}

// dataClassSensitivityRank maps the closed data-class vocabulary (data_class.go) onto an
// ordered sensitivity ceiling so a workspace holding confidential/regulated/tre data cannot
// be switched onto a provider profile with a lower max_data_class ceiling.
func dataClassSensitivityRank(class string) int {
	switch strings.TrimSpace(strings.ToLower(class)) {
	case "", "scratch":
		return 0
	case "public":
		return 1
	case "internal":
		return 2
	case "confidential":
		return 3
	case "regulated":
		return 4
	case "tre":
		return 5
	default:
		return 6 // fail-closed for any unknown future high classification
	}
}

func (m *Module) checkSwitchDataClassCeiling(ctx context.Context, tenant model.TenantID, rec model.Record, targetProfile ProviderProfile) error {
	maxClass := strings.TrimSpace(targetProfile.MaxDataClass)
	wsRef := strings.TrimSpace(rec.String(colWorkspaceRef))
	if maxClass == "" || wsRef == "" {
		return nil
	}
	var wsClass string
	err := m.runtimeData(launchConfig(ctx)).View(launchConfig(ctx), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(workspaceKind)
		if err != nil {
			return err
		}
		rows, _, err := repo.List(launchConfig(ctx), model.Query{Filters: []model.Filter{eq(colWsRef, wsRef)}, Limit: 1})
		if err != nil || len(rows) == 0 {
			return err
		}
		wsClass = strings.TrimSpace(rows[0].String(colWsDataClass))
		return nil
	})
	if err != nil {
		return denyClosedErr("workspace data classification could not be verified", err)
	}
	if wsClass == "" {
		return nil
	}
	if dataClassSensitivityRank(wsClass) > dataClassSensitivityRank(maxClass) {
		return &codedRunErr{
			runErr: forbiddenErr(fmt.Sprintf("target provider profile allows data up to %q, below this folder's %q classification", maxClass, wsClass)),
			code:   "data_class_exceeded",
		}
	}
	return nil
}

func isDefaultLaunchGate(g LaunchGate) bool {
	if g == nil {
		return true
	}
	_, ok := g.(allowLaunchGate)
	return ok
}

func (m *Module) checkSwitchBudgetCap(ctx context.Context, tenant model.TenantID, rec model.Record, lr *liveRun, dryRun bool) error {
	if capMicro := rec.Int(colRunCostCap); capMicro > 0 {
		spent := rec.Int(colRunCostMicroUSD)
		if lr != nil {
			lr.mu.Lock()
			if lr.costSpent > spent {
				spent = lr.costSpent
			}
			lr.mu.Unlock()
		}
		if spent >= capMicro || rec.String(colReason) == "run cost cap reached" {
			return &codedRunErr{runErr: conflictErr("run cost cap reached"), code: "cost_cap_reached"}
		}
	}
	// On dry_run with a real LaunchGate wired, LaunchGate.Authorize(DryRun: true) checks
	// CheckBudget and CheckSpendLimit read-only without writing FinOps admission rows.
	if m.rt.TurnBudget != nil && (!dryRun || isDefaultLaunchGate(m.rt.LaunchGate)) {
		if err := m.refuseTurnOverBudget(ctx, tenant, rec.String(colRunRef), rec); err != nil {
			return err
		}
	}
	if m.rt.SessionFacts != nil {
		if spent := rec.Int(colRunCostMicroUSD); spent > 0 {
			limits, err := m.rt.SessionFacts.BudgetLimits(ctx, tenant, []SessionBudgetSubject{{
				Key:        rec.String(colRunRef),
				SessionRef: rec.String(colRunClaimSID),
				AgentRef:   rec.String(colRunAgentRef),
			}})
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return denyClosedErr("session budget limit could not be verified", err)
			}
			if err != nil {
				// Nothing says that the session is under its limit, so the switch is refused as
				// unavailable: it can be asked again. The cause is for the log only.
				m.warnf("sessions: a switch was refused because the session's budget limit could not be read",
					"run_ref", rec.String(colRunRef), "err", redactErr(err))
				return &runErr{http.StatusServiceUnavailable, "the session's budget limit could not be read, so nothing was switched; try again"}
			}
			if lim, ok := limits[rec.String(colRunRef)]; ok && lim.LimitMicroUSD > 0 && spent >= lim.LimitMicroUSD {
				return &codedRunErr{runErr: conflictErr("session budget limit reached"), code: "budget_limit_reached"}
			}
		}
	}
	return nil
}

func switchDetail(mode, fromProfile, toProfile, fromModel, toModel, fromEffort, toEffort string) string {
	return fmt.Sprintf("switched (%s): profile %s->%s, model %s->%s, effort %s->%s",
		mode, fromProfile, toProfile, fromModel, toModel, fromEffort, toEffort)
}

func appendRunSwitchedAudit(
	ctx context.Context,
	sc store.Scope,
	actor, actorKind string,
	rec model.Record,
	mode, fromProfile, toProfile, fromModel, toModel, fromEffort, toEffort, newRunRef string,
) error {
	return appendRunSwitchedOutcomeAudit(ctx, sc, actor, actorKind, rec, mode, fromProfile, toProfile, fromModel, toModel, fromEffort, toEffort, newRunRef, "", "")
}

func appendRunSwitchedOutcomeAudit(
	ctx context.Context,
	sc store.Scope,
	actor, actorKind string,
	rec model.Record,
	mode, fromProfile, toProfile, fromModel, toModel, fromEffort, toEffort, newRunRef, outcome, errDetail string,
) error {
	meta := map[string]any{
		"run_ref":      rec.String(colRunRef),
		"mode_applied": mode,
		"from_profile": fromProfile,
		"to_profile":   toProfile,
		"from_model":   fromModel,
		"to_model":     toModel,
		"from_effort":  fromEffort,
		"to_effort":    toEffort,
	}
	if newRunRef != "" {
		meta["new_run_ref"] = newRunRef
	}
	if outcome != "" {
		meta["outcome"] = outcome
	}
	if errDetail != "" {
		meta["error"] = errDetail
	}
	_, err := sc.Audit().Append(ctx, model.AuditDraft{
		Actor:      actor,
		ActorKind:  actorKind,
		Action:     auditRunSwitched,
		TargetKind: runKind,
		TargetID:   model.ID(rec.String(model.ColID)),
		Meta:       meta,
	})
	return err
}

func (m *Module) sealSwitchAudit(
	ctx context.Context,
	tenant model.TenantID,
	runRef, actor, actorKind, mode, fromProfile, toProfile, fromModel, toModel, fromEffort, toEffort, newRunRef string,
) error {
	return m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		rec, err := findRunRec(ctx, repo, runRef)
		if err != nil {
			return err
		}
		return appendRunSwitchedAudit(ctx, sc, actor, actorKind, rec, mode, fromProfile, toProfile, fromModel, toModel, fromEffort, toEffort, newRunRef)
	})
}

func switchRefusalCode(err error) string {
	var coded *codedRunErr
	if errors.As(err, &coded) && coded.code != "" {
		return coded.code
	}
	var detailed *detailedRunErr
	if errors.As(err, &detailed) && detailed.code != "" {
		return detailed.code
	}
	var re *runErr
	if errors.As(err, &re) {
		switch re.status {
		case http.StatusBadRequest:
			return "invalid_request"
		case http.StatusForbidden:
			return "forbidden"
		case http.StatusConflict:
			return "conflict"
		case http.StatusPaymentRequired:
			return "budget_exceeded"
		case http.StatusTooManyRequests:
			return "rate_limited"
		case http.StatusUnprocessableEntity:
			return "unprocessable"
		}
	}
	return "refused"
}
