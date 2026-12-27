// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/model"
)

// InstantiateScheduleInput is the request payload for
// POST /v1/m/sessions/templates/{id}/instantiate-schedule.
// Caller-supplied overrides may narrow a template's bounds or supply schedule
// routing details, but may never weaken template restrictions.
type InstantiateScheduleInput struct {
	Name                      string `json:"name"`
	Description               string `json:"description,omitempty"`
	WorkspaceRef              string `json:"workspace_ref"`
	Driver                    string `json:"driver"`
	ProviderRef               string `json:"provider_ref,omitempty"`
	Model                     string `json:"model,omitempty"`
	Prompt                    string `json:"prompt,omitempty"`
	PermissionMode            string `json:"permission_mode,omitempty"`
	ScheduleKind              string `json:"schedule_kind,omitempty"`
	CronExpr                  string `json:"cron_expr,omitempty"`
	IntervalSeconds           int64  `json:"interval_seconds,omitempty"`
	Timezone                  string `json:"timezone,omitempty"`
	OverlapPolicy             string `json:"overlap_policy,omitempty"`
	DeliveryChannelID         string `json:"delivery_channel_id,omitempty"`
	MaxFiresPerDay            int    `json:"max_fires_per_day,omitempty"`
	MaxSessionDurationMinutes int    `json:"max_session_duration_minutes,omitempty"`
	MaxConcurrentRuns         int    `json:"max_concurrent_runs,omitempty"`
	MaxCostMicroUSD           int64  `json:"max_cost_micro_usd,omitempty"`
	ReadOnlyEnforced          *bool  `json:"read_only_enforced,omitempty"`
	RunOn                     string `json:"run_on,omitempty"`
	// secretStepUp: as CreateScheduleInput's.
	secretStepUp error
}

func unprocessableErr(msg string) *runErr {
	return &runErr{status: http.StatusUnprocessableEntity, msg: msg}
}

// isEditsAndCommandsPreset reports whether raw names the built-in writable
// "edits-and-commands" preset (by name, label, or alias).
func isEditsAndCommandsPreset(raw string) bool {
	preset, ok := ResolvePermission(raw)
	return ok && preset.Template
}

// canonicalSchedulePermissionMode maps schedule permission presets and engine
// permission modes to their canonical engine mode string for strictness ranking.
func canonicalSchedulePermissionMode(raw string) (string, bool) {
	mode := strings.TrimSpace(raw)
	if mode == "" {
		return "", true
	}
	if validPermissionModes[mode] {
		return mode, true
	}
	if preset, ok := ResolvePermission(mode); ok {
		if preset.Template {
			return permModeDontAsk, true
		}
		return preset.Mode, true
	}
	return "", false
}

// validateSchedulePermissionAgainstTemplate refuses any permission_mode that
// relaxes the template's read-only posture, tool allowlist mode, or declared
// permission_mode ceiling. Fails closed with 422.
func validateSchedulePermissionAgainstTemplate(tpl templateDTO, requestedMode string) error {
	if tpl.Body.Policies != nil && tpl.Body.Policies.SessionsDisabled {
		return unprocessableErr("template disables sessions and cannot govern a schedule")
	}

	var (
		tplMode  string
		tplCanon string
	)
	if tpl.Body.Settings != nil {
		tplMode = strings.TrimSpace(tpl.Body.Settings.PermissionMode)
	}
	hasAllowlist := tpl.Body.Policies != nil && len(tpl.Body.Policies.AllowedTools) > 0
	if tplMode != "" {
		canon, ok := canonicalSchedulePermissionMode(tplMode)
		if !ok || canon == "" {
			return unprocessableErr("template declares unsupported permission_mode: " + tplMode)
		}
		tplCanon = canon
	} else if hasAllowlist {
		tplCanon = permModeDontAsk
		tplMode = permModeDontAsk
	}

	reqRaw := strings.TrimSpace(requestedMode)
	if reqRaw == "" {
		return nil
	}
	reqMode, ok := canonicalSchedulePermissionMode(reqRaw)
	if !ok {
		return unprocessableErr("unsupported permission_mode: " + reqRaw)
	}

	readOnly := tpl.Body.Mission != nil && tpl.Body.Mission.ReadOnlyEnforced
	if readOnly {
		if isEditsAndCommandsPreset(reqRaw) {
			return unprocessableErr("permission_mode " + reqRaw + " cannot relax read_only_enforced on mission template " + tpl.Name)
		}
		// Read-only mission templates allow only plan (read-only) or dontAsk
		// (when confined by the template's read-only allowed_tools).
		switch reqMode {
		case "plan":
		case permModeDontAsk:
			if tpl.Body.Policies == nil || len(tpl.Body.Policies.AllowedTools) == 0 {
				return unprocessableErr("permission_mode cannot relax a read-only mission template without a read-only tool allowlist")
			}
		default:
			return unprocessableErr("permission_mode " + reqRaw + " cannot relax read_only_enforced on mission template " + tpl.Name)
		}
	}

	if hasAllowlist {
		if isEditsAndCommandsPreset(reqRaw) && tpl.Name != EditsAndCommandsTemplate {
			return unprocessableErr("permission_mode " + reqRaw + " cannot relax template tool allowlist enforcement")
		}
		if reqMode != permModeDontAsk && reqMode != "plan" {
			return unprocessableErr("permission_mode " + reqRaw + " cannot relax template tool allowlist enforcement")
		}
	}
	if tplCanon != "" {
		if permissionRank(reqMode) > permissionRank(tplCanon) {
			return unprocessableErr("permission_mode " + reqRaw + " exceeds template ceiling " + tplMode)
		}
	}
	return nil
}

// validateScheduleCapsAgainstTemplate refuses any caller-supplied cap that is
// negative or exceeds the template's or platform's ceiling. Fails closed with 422.
func validateScheduleCapsAgainstTemplate(
	tpl templateDTO,
	maxFiresPerDay, maxSessionDurationMinutes, maxConcurrentRuns int,
	maxCostMicroUSD int64,
) error {
	mission := tpl.Body.Mission
	if maxFiresPerDay < 0 {
		return unprocessableErr("max_fires_per_day must not be negative")
	}
	if maxFiresPerDay > 0 {
		if maxFiresPerDay > maxMissionMaxFiresPerDay {
			return unprocessableErr(fmt.Sprintf("max_fires_per_day %d exceeds platform ceiling %d", maxFiresPerDay, maxMissionMaxFiresPerDay))
		}
		if mission != nil && mission.MaxFiresPerDay > 0 && maxFiresPerDay > mission.MaxFiresPerDay {
			return unprocessableErr(fmt.Sprintf("max_fires_per_day %d exceeds mission template ceiling %d", maxFiresPerDay, mission.MaxFiresPerDay))
		}
	}

	if maxSessionDurationMinutes < 0 {
		return unprocessableErr("max_session_duration_minutes must not be negative")
	}
	if maxSessionDurationMinutes > 0 && tpl.Body.Policies != nil && tpl.Body.Policies.MaxSessionDurationMinutes > 0 {
		if maxSessionDurationMinutes > tpl.Body.Policies.MaxSessionDurationMinutes {
			return unprocessableErr(fmt.Sprintf("max_session_duration_minutes %d exceeds template ceiling %d", maxSessionDurationMinutes, tpl.Body.Policies.MaxSessionDurationMinutes))
		}
	}

	if maxConcurrentRuns < 0 {
		return unprocessableErr("max_concurrent_runs must not be negative")
	}
	if maxConcurrentRuns > 0 && mission != nil && mission.MaxConcurrentRuns > 0 {
		if maxConcurrentRuns > mission.MaxConcurrentRuns {
			return unprocessableErr(fmt.Sprintf("max_concurrent_runs %d exceeds mission template ceiling %d", maxConcurrentRuns, mission.MaxConcurrentRuns))
		}
	}

	if maxCostMicroUSD < 0 {
		return unprocessableErr("max_cost_micro_usd must not be negative")
	}
	if maxCostMicroUSD > 0 && mission != nil && mission.MaxCostMicroUSD > 0 {
		if maxCostMicroUSD > mission.MaxCostMicroUSD {
			return unprocessableErr(fmt.Sprintf("max_cost_micro_usd %d exceeds mission template ceiling %d", maxCostMicroUSD, mission.MaxCostMicroUSD))
		}
	}
	return nil
}

// validateScheduleAgainstTemplate enforces both permission and numeric ceiling
// locks for a schedule linked to tpl.
func validateScheduleAgainstTemplate(tpl templateDTO, s Schedule) error {
	if err := validateTplMission(tpl.Body.Mission); err != nil {
		return unprocessableErr(err.Error())
	}
	if err := validateSchedulePermissionAgainstTemplate(tpl, s.PermissionMode); err != nil {
		return err
	}
	return validateScheduleCapsAgainstTemplate(
		tpl,
		s.MaxFiresPerDay,
		s.MaxSessionDurationMinutes,
		s.MaxConcurrentRuns,
		s.MaxCostMicroUSD,
	)
}

// validateInstantiateOverrides enforces strict policy inheritance when
// instantiating a recurring schedule from a session/mission template. Any attempt
// to weaken read_only_enforced, permission_mode, max_fires_per_day,
// max_session_duration_minutes, max_concurrent_runs, or max_cost_micro_usd fails
// closed with HTTP 422 before any row is created.
func validateInstantiateOverrides(tpl templateDTO, in InstantiateScheduleInput) error {
	if tpl.Body.Policies != nil && tpl.Body.Policies.SessionsDisabled {
		return unprocessableErr("template disables sessions and cannot be instantiated as a schedule")
	}
	if err := validateTplMission(tpl.Body.Mission); err != nil {
		return unprocessableErr(err.Error())
	}

	mission := tpl.Body.Mission
	if mission != nil && mission.ReadOnlyEnforced && in.ReadOnlyEnforced != nil && !*in.ReadOnlyEnforced {
		return unprocessableErr("cannot disable read_only_enforced required by mission template " + tpl.Name)
	}
	if err := validateSchedulePermissionAgainstTemplate(tpl, in.PermissionMode); err != nil {
		return err
	}
	return validateScheduleCapsAgainstTemplate(
		tpl,
		in.MaxFiresPerDay,
		in.MaxSessionDurationMinutes,
		in.MaxConcurrentRuns,
		in.MaxCostMicroUSD,
	)
}

// buildScheduleInputFromTemplate merges template mission defaults with validated
// caller overrides and pins template_ref to tpl.ID.
func buildScheduleInputFromTemplate(tpl templateDTO, in InstantiateScheduleInput) (CreateScheduleInput, error) {
	if err := validateInstantiateOverrides(tpl, in); err != nil {
		return CreateScheduleInput{}, err
	}

	prompt := strings.TrimSpace(in.Prompt)
	if prompt == "" && tpl.Body.Mission != nil {
		prompt = strings.TrimSpace(tpl.Body.Mission.DefaultPrompt)
	}

	kind := strings.TrimSpace(in.ScheduleKind)
	cronExpr := strings.TrimSpace(in.CronExpr)
	intervalSecs := in.IntervalSeconds
	if kind == "" {
		switch {
		case cronExpr != "":
			kind = ScheduleKindCron
		case intervalSecs > 0:
			kind = ScheduleKindInterval
		case tpl.Body.Mission != nil && strings.TrimSpace(tpl.Body.Mission.SuggestedCron) != "":
			kind = ScheduleKindCron
			cronExpr = strings.TrimSpace(tpl.Body.Mission.SuggestedCron)
		}
	} else if kind == ScheduleKindCron && cronExpr == "" && tpl.Body.Mission != nil {
		cronExpr = strings.TrimSpace(tpl.Body.Mission.SuggestedCron)
	}

	tz := strings.TrimSpace(in.Timezone)
	if tz == "" && tpl.Body.Mission != nil && strings.TrimSpace(tpl.Body.Mission.SuggestedTimezone) != "" {
		tz = strings.TrimSpace(tpl.Body.Mission.SuggestedTimezone)
	}

	overlap := strings.TrimSpace(in.OverlapPolicy)
	if overlap == "" && tpl.Body.Mission != nil && strings.TrimSpace(tpl.Body.Mission.OverlapPolicy) != "" {
		overlap = strings.TrimSpace(tpl.Body.Mission.OverlapPolicy)
	}

	permMode := strings.TrimSpace(in.PermissionMode)
	if permMode == "" {
		if tpl.Body.Settings != nil && strings.TrimSpace(tpl.Body.Settings.PermissionMode) != "" {
			permMode = strings.TrimSpace(tpl.Body.Settings.PermissionMode)
		} else if tpl.Body.Policies != nil && len(tpl.Body.Policies.AllowedTools) > 0 {
			permMode = permModeDontAsk
		} else if tpl.Body.Mission != nil && tpl.Body.Mission.ReadOnlyEnforced {
			permMode = "plan"
		}
	}
	if permMode != "" {
		if canon, ok := canonicalSchedulePermissionMode(permMode); ok && canon != "" {
			permMode = canon
		}
	}

	modelName := strings.TrimSpace(in.Model)
	if modelName == "" && tpl.Body.Settings != nil {
		modelName = strings.TrimSpace(tpl.Body.Settings.Model)
	}

	desc := strings.TrimSpace(in.Description)
	if desc == "" {
		desc = strings.TrimSpace(tpl.Description)
	}

	return CreateScheduleInput{
		Name:                      in.Name,
		Description:               desc,
		WorkspaceRef:              in.WorkspaceRef,
		Driver:                    in.Driver,
		ProviderRef:               in.ProviderRef,
		Model:                     modelName,
		TemplateRef:               tpl.ID,
		Prompt:                    prompt,
		PermissionMode:            permMode,
		ScheduleKind:              kind,
		CronExpr:                  cronExpr,
		IntervalSeconds:           intervalSecs,
		Timezone:                  tz,
		OverlapPolicy:             overlap,
		DeliveryChannelID:         in.DeliveryChannelID,
		MaxFiresPerDay:            in.MaxFiresPerDay,
		MaxSessionDurationMinutes: in.MaxSessionDurationMinutes,
		MaxConcurrentRuns:         in.MaxConcurrentRuns,
		MaxCostMicroUSD:           in.MaxCostMicroUSD,
		RunOn:                     in.RunOn,
	}, nil
}

// instantiateScheduleFromTemplate validates policy inheritance against tpl and
// persists the resulting schedule linked to tpl.ID.
func (m *Module) instantiateScheduleFromTemplate(
	ctx context.Context,
	tenant model.TenantID,
	ownerID model.ID,
	actor, actorKind string,
	tpl templateDTO,
	in InstantiateScheduleInput,
) (Schedule, error) {
	if strings.TrimSpace(in.RunOn) != "" {
		return Schedule{}, errScheduleRemoteNodeRequired
	}
	createIn, err := buildScheduleInputFromTemplate(tpl, in)
	if err != nil {
		return Schedule{}, err
	}
	createIn.secretStepUp = in.secretStepUp
	return m.createSchedule(ctx, tenant, ownerID, actor, actorKind, createIn)
}

// handleInstantiateSchedule creates a recurring session schedule from a template with strict policy inheritance, requiring sessions:schedule:write and sessions:template:read and rejecting agent identities with 403.
func (m *Module) handleInstantiateSchedule(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if rejectAgentScheduleMutation(w, mc) {
		return
	}
	if !mc.Admits(r.Context(), permTemplateRead, mc.Resource) {
		writeJSON(w, http.StatusForbidden, errorBody("instantiating a schedule from a template requires "+string(permTemplateRead)))
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, errorBody("template id is required"))
		return
	}
	in := InstantiateScheduleInput{secretStepUp: stepUpRunErr(r.Context(), mc.Principal)}
	if err := decodeScheduleBody(w, r, &in); err != nil {
		writeScheduleError(w, r, err)
		return
	}
	if strings.TrimSpace(in.RunOn) != "" {
		writeScheduleError(w, r, errScheduleRemoteNodeRequired)
		return
	}
	if err := m.requireScheduleProvider(r.Context(), mc, in.ProviderRef); err != nil {
		writeScheduleError(w, r, err)
		return
	}
	// The template is the organization's and the schedule the caller's own: a person placed in
	// a department makes one as POST /schedules does, with the engine's authority.
	ctx := launchConfig(withRequestStanding(r.Context(), mc.Standing))
	tpl, err := m.loadTemplate(ctx, mc.Tenant, id)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	sched, err := m.instantiateScheduleFromTemplate(
		ctx, mc.Tenant, mc.Principal.UserID, mc.Principal.Actor(), mc.Principal.ActorKind(), tpl, in,
	)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, sched)
}
