// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

const (
	permScheduleRead  auth.Permission = "sessions:schedule:read"
	permScheduleWrite auth.Permission = "sessions:schedule:write"
	permScheduleAdmin auth.Permission = "sessions:schedule:admin"
)

const maxScheduleRequestBytes = 64 * 1024

func schedulePermissions() []auth.Permission {
	return []auth.Permission{permScheduleRead, permScheduleWrite, permScheduleAdmin}
}

// scheduleRoutes mounts the K3 recurring session schedule endpoints.
// Edition placement (core/api/edition_routes.go) enforces Rule 2.5:
//   - GET, DELETE, and POST /{id}/pause remain open below Engineer.
//   - POST /schedules, PATCH /{id}, POST /{id}/resume, and POST /{id}/run-now
//     require Olivares AI Engineer (403 edition_required).
func (m *Module) scheduleRoutes(reg api.RouteRegistrar) {
	own := reg
	if scoped, capable := reg.(api.CollectionScopeRouteRegistrar); capable {
		own = scoped.WithCollectionScope(ownScheduleScope)
	}
	reg.Handle("GET", "/schedules", permScheduleRead, m.handleListSchedules)
	own.Handle("POST", "/schedules", permScheduleWrite, m.handleCreateSchedule)
	reg.Handle("GET", "/schedules/{id}", permScheduleRead, m.handleGetSchedule)
	own.Handle("PATCH", "/schedules/{id}", permScheduleWrite, m.handleUpdateSchedule)
	own.Handle("DELETE", "/schedules/{id}", permScheduleWrite, m.handleDeleteSchedule)
	own.Handle("POST", "/schedules/{id}/pause", permScheduleWrite, m.handlePauseSchedule)
	own.Handle("POST", "/schedules/{id}/resume", permScheduleWrite, m.handleResumeSchedule)
	own.Handle("POST", "/schedules/{id}/run-now", permScheduleWrite, m.handleRunNowSchedule)
	reg.Handle("GET", "/schedules/{id}/runs", permScheduleRead, m.handleListScheduleRuns)
}

// ownScheduleScope is the scope of the routes that change a schedule, so that a person placed in
// a department keeps schedules as they start sessions: the route names that department as its
// target (POST /runs does the same), since without a target the engine refuses every write of
// such a person. Their Scope holds their own schedules and nobody else's, whatever their role
// (the kind's OwnerLineage). Once a handler has read the schedule through it, or the row it
// makes is the caller's own, the work runs with the engine's authority (launchConfig): it reads
// the organization's templates and the schedule's history, which no department holds.
//
// Each function that mounts such a route scopes its registrar itself, as runtimeRoutes does:
// scripts/openapi-op-descriptions reads the texts of the API from the source and does not follow
// a registrar that another function returns.
var ownScheduleScope = api.CollectionScopeRef{PrincipalWorkspace: true}

type scheduleDetailResponse struct {
	Schedule
	Runs []ScheduleRun `json:"runs"`
}

type scheduleDeletedResponse struct {
	Deleted bool   `json:"deleted"`
	ID      string `json:"id"`
}

func decodeScheduleBody(w http.ResponseWriter, r *http.Request, dst any) error {
	if err := api.DecodeRequestBody(w, r, dst, api.RequestBodySpec{MaxBytes: maxScheduleRequestBytes}); err != nil {
		return badRequest("invalid JSON request body: " + err.Error())
	}
	return nil
}

func writeScheduleError(w http.ResponseWriter, r *http.Request, err error) {
	if writeAccountFenceRefusal(w, err) {
		return
	}
	if errors.Is(err, errScheduleStepUp) {
		writeRunErr(w, r, err)
		return
	}
	var editionErr *api.EditionRequiredError
	if errors.As(err, &editionErr) {
		writeJSON(w, http.StatusForbidden, api.EditionRefusalBody(editionErr))
		return
	}
	var refusal *ScheduleRefusal
	if errors.As(err, &refusal) {
		refusal.Write(w)
		return
	}
	var re *runErr
	if errors.As(err, &re) {
		logRunFault(r, re.status, err)
		writeJSON(w, re.status, errorBody(re.msg))
		return
	}
	writeStoreError(w, r, err)
}

func isScheduleOwner(mc api.ModuleContext, s Schedule) bool {
	return !mc.Principal.UserID.IsZero() && s.OwnerUserID == mc.Principal.UserID
}

func canAccessSchedule(r *http.Request, mc api.ModuleContext, sched Schedule) bool {
	if isScheduleOwner(mc, sched) {
		return true
	}
	return mc.Admits(r.Context(), permScheduleAdmin, mc.Resource)
}

func rejectAgentScheduleMutation(w http.ResponseWriter, mc api.ModuleContext) bool {
	if mc.Principal.AgentIdentity != "" {
		writeJSON(w, http.StatusForbidden, errorBody("agent credentials cannot create, modify, resume, or trigger recurring schedules"))
		return true
	}
	return false
}

// requireScheduleProvider refuses a provider_ref that names no provider profile the caller may
// start a session with: such a schedule would be saved and every one of its starts refused with
// «provider profile not found». A profile the caller is not assigned answers the same, so the
// answer does not tell another person's profile from one that does not exist. An empty reference
// lets each start choose the caller's profile for the driver, as a start by hand does. The profile
// is read as that start reads it (launchConfig): a department's Scope holds no row of it.
func (m *Module) requireScheduleProvider(ctx context.Context, mc api.ModuleContext, ref string) error {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil
	}
	_, found, err := m.authorizedProfile(launchConfig(ctx), mc, ref)
	if errors.Is(err, ErrProfileNotFound) || (err == nil && !found) {
		return badRequest("provider_ref names no provider profile you can start a session with")
	}
	return err
}

func parseScheduleIDParam(r *http.Request) (model.ID, error) {
	raw := strings.TrimSpace(chi.URLParam(r, "id"))
	if raw == "" {
		return "", badRequest("schedule id is required")
	}
	return model.ID(raw), nil
}

// handleListSchedules lists recurring session schedules owned by the caller, or all tenant schedules for administrators.
func (m *Module) handleListSchedules(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	allOwners := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("owner")), "all")
	if allOwners && !mc.Admits(r.Context(), permScheduleAdmin, mc.Resource) {
		writeJSON(w, http.StatusForbidden, errorBody("listing other users' schedules requires "+string(permScheduleAdmin)))
		return
	}
	if !allOwners && mc.Principal.UserID.IsZero() {
		writeJSON(w, http.StatusOK, listResponse[Schedule]{Items: []Schedule{}})
		return
	}
	items, page, err := m.listSchedules(r.Context(), mc.Tenant, mc.Principal.UserID, allOwners, listQuery(r))
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	if items == nil {
		items = []Schedule{}
	}
	writeJSON(w, http.StatusOK, listResponse[Schedule]{
		Items:   items,
		Cursor:  page.Cursor,
		HasMore: page.HasMore,
	})
}

// handleCreateSchedule creates a recurring session schedule for a workspace and driver in the caller's tenant.
func (m *Module) handleCreateSchedule(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if rejectAgentScheduleMutation(w, mc) {
		return
	}
	in := CreateScheduleInput{secretStepUp: stepUpRunErr(r.Context(), mc.Principal)}
	if err := decodeScheduleBody(w, r, &in); err != nil {
		writeScheduleError(w, r, err)
		return
	}
	if err := m.requireScheduleProvider(r.Context(), mc, in.ProviderRef); err != nil {
		writeScheduleError(w, r, err)
		return
	}
	sched, err := m.createSchedule(launchConfig(withRequestStanding(r.Context(), mc.Standing)), mc.Tenant, mc.Principal.UserID, mc.Principal.Actor(), mc.Principal.ActorKind(), in)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, sched)
}

// handleGetSchedule returns one recurring session schedule by id.
func (m *Module) handleGetSchedule(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	id, err := parseScheduleIDParam(r)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	sched, err := m.getSchedule(r.Context(), mc.Tenant, id)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	if !canAccessSchedule(r, mc, sched) {
		writeJSON(w, http.StatusNotFound, errorBody("not found"))
		return
	}
	if sched.State == ScheduleStateActive {
		if preview, perr := PreviewNextScheduleRuns(sched.ScheduleKind, sched.CronExpr, sched.IntervalSeconds, sched.Timezone, m.now(), 5); perr == nil {
			sched.PreviewNext5 = preview
		}
	}
	runs, _, err := m.listScheduleRuns(launchConfig(r.Context()), mc.Tenant, id, listQuery(r))
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	if runs == nil {
		runs = []ScheduleRun{}
	}
	writeJSON(w, http.StatusOK, scheduleDetailResponse{Schedule: sched, Runs: runs})
}

// handleUpdateSchedule updates mutable settings on a recurring session schedule.
func (m *Module) handleUpdateSchedule(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if rejectAgentScheduleMutation(w, mc) {
		return
	}
	id, err := parseScheduleIDParam(r)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	existing, err := m.getSchedule(r.Context(), mc.Tenant, id)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	if !isScheduleOwner(mc, existing) {
		if canAccessSchedule(r, mc, existing) {
			writeJSON(w, http.StatusForbidden, errorBody("only the schedule owner can modify this schedule"))
			return
		}
		writeJSON(w, http.StatusNotFound, errorBody("not found"))
		return
	}
	patch := UpdateScheduleInput{secretStepUp: stepUpRunErr(r.Context(), mc.Principal)}
	if err := decodeScheduleBody(w, r, &patch); err != nil {
		writeScheduleError(w, r, err)
		return
	}
	// Only a ref this edit changes: a schedule stored with a bad one stays editable.
	if patch.ProviderRef != nil && strings.TrimSpace(*patch.ProviderRef) != existing.ProviderRef {
		if err := m.requireScheduleProvider(r.Context(), mc, *patch.ProviderRef); err != nil {
			writeScheduleError(w, r, err)
			return
		}
	}
	updated, err := m.updateSchedule(launchConfig(r.Context()), mc.Tenant, id, mc.Principal.Actor(), mc.Principal.ActorKind(), patch)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// handleDeleteSchedule deletes a stored recurring session schedule by id.
func (m *Module) handleDeleteSchedule(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	id, err := parseScheduleIDParam(r)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	existing, err := m.getSchedule(r.Context(), mc.Tenant, id)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	if !canAccessSchedule(r, mc, existing) {
		writeJSON(w, http.StatusNotFound, errorBody("not found"))
		return
	}
	if err := m.deleteSchedule(launchConfig(r.Context()), mc.Tenant, id, mc.Principal.Actor(), mc.Principal.ActorKind()); err != nil {
		writeScheduleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, scheduleDeletedResponse{Deleted: true, ID: id.String()})
}

// handlePauseSchedule pauses a recurring session schedule so no further runs fire until resumed.
func (m *Module) handlePauseSchedule(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	id, err := parseScheduleIDParam(r)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	existing, err := m.getSchedule(r.Context(), mc.Tenant, id)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	if !canAccessSchedule(r, mc, existing) {
		writeJSON(w, http.StatusNotFound, errorBody("not found"))
		return
	}
	updated, err := m.pauseSchedule(launchConfig(r.Context()), mc.Tenant, id, mc.Principal.Actor(), mc.Principal.ActorKind())
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// handleResumeSchedule resumes a paused recurring session schedule and recomputes its next fire time.
func (m *Module) handleResumeSchedule(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if rejectAgentScheduleMutation(w, mc) {
		return
	}
	id, err := parseScheduleIDParam(r)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	existing, err := m.getSchedule(r.Context(), mc.Tenant, id)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	if !isScheduleOwner(mc, existing) {
		if canAccessSchedule(r, mc, existing) {
			writeJSON(w, http.StatusForbidden, errorBody("only the schedule owner can resume this schedule"))
			return
		}
		writeJSON(w, http.StatusNotFound, errorBody("not found"))
		return
	}
	if _, active, rerr := m.ScheduleWorker().resolveOwner(r.Context(), mc.Tenant, existing.OwnerUserID); rerr != nil {
		writeScheduleError(w, r, rerr)
		return
	} else if !active {
		_ = m.retireScheduleOwner(launchConfig(r.Context()), mc.Tenant, existing.ID, "", m.now())
		writeScheduleError(w, r, conflictErr("schedule cannot be resumed because its owner account was retired"))
		return
	}
	updated, err := m.resumeSchedule(launchConfig(r.Context()), mc.Tenant, id, mc.Principal.Actor(), mc.Principal.ActorKind())
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	status := http.StatusOK
	if updated.Approval != nil {
		status = http.StatusAccepted // It waits for a person's approval and is not active.
	}
	writeJSON(w, status, updated)
}

// handleRunNowSchedule queues an immediate one-off run of a recurring session schedule.
func (m *Module) handleRunNowSchedule(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	if rejectAgentScheduleMutation(w, mc) {
		return
	}
	id, err := parseScheduleIDParam(r)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	existing, err := m.getSchedule(r.Context(), mc.Tenant, id)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	if !isScheduleOwner(mc, existing) {
		if canAccessSchedule(r, mc, existing) {
			writeJSON(w, http.StatusForbidden, errorBody("only the schedule owner can trigger this schedule"))
			return
		}
		writeJSON(w, http.StatusNotFound, errorBody("not found"))
		return
	}
	run, err := m.ScheduleWorker().FireNow(r.Context(), mc.Tenant, existing)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

// handleListScheduleRuns lists recorded run executions for a recurring session schedule.
func (m *Module) handleListScheduleRuns(w http.ResponseWriter, r *http.Request, mc api.ModuleContext) {
	id, err := parseScheduleIDParam(r)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	existing, err := m.getSchedule(r.Context(), mc.Tenant, id)
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	if !canAccessSchedule(r, mc, existing) {
		writeJSON(w, http.StatusNotFound, errorBody("not found"))
		return
	}
	runs, page, err := m.listScheduleRuns(launchConfig(r.Context()), mc.Tenant, id, listQuery(r))
	if err != nil {
		writeScheduleError(w, r, err)
		return
	}
	if runs == nil {
		runs = []ScheduleRun{}
	}
	writeJSON(w, http.StatusOK, listResponse[ScheduleRun]{
		Items:   runs,
		Cursor:  page.Cursor,
		HasMore: page.HasMore,
	})
}
