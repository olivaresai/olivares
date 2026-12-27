// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/cron"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// Schedule is the domain representation of one recurring session schedule.
type Schedule struct {
	ID                model.ID `json:"id"`
	Name              string   `json:"name"`
	Description       string   `json:"description,omitempty"`
	OwnerUserID       model.ID `json:"owner_user_id"`
	WorkspaceRef      string   `json:"workspace_ref"`
	Driver            string   `json:"driver"`
	ProviderRef       string   `json:"provider_ref,omitempty"`
	Model             string   `json:"model,omitempty"`
	TemplateRef       string   `json:"template_ref,omitempty"`
	Prompt            string   `json:"prompt"`
	PermissionMode    string   `json:"permission_mode"`
	ScheduleKind      string   `json:"schedule_kind"`
	CronExpr          string   `json:"cron_expr,omitempty"`
	IntervalSeconds   int64    `json:"interval_seconds,omitempty"`
	Timezone          string   `json:"timezone"`
	OverlapPolicy     string   `json:"overlap_policy"`
	DeliveryChannelID string   `json:"delivery_channel_id,omitempty"`
	State             string   `json:"state"`
	NextRunAt         string   `json:"next_run_at,omitempty"`
	ClaimedUntil      string   `json:"claimed_until,omitempty"`
	ClaimedByNode     string   `json:"claimed_by_node,omitempty"`
	LastRunRef        string   `json:"last_run_ref,omitempty"`
	LastFiredAt       string   `json:"last_fired_at,omitempty"`
	LastOutcome       string   `json:"last_outcome,omitempty"`
	// LastDetail is the detail of the latest firing: why a start was refused or skipped,
	// or that a start which went through ended the run before it, in the words the run
	// history records. Empty when there is nothing to say.
	LastDetail                string   `json:"last_detail,omitempty"`
	ConsecutiveErrors         int64    `json:"consecutive_errors"`
	MaxFiresPerDay            int      `json:"max_fires_per_day,omitempty"`
	MaxSessionDurationMinutes int      `json:"max_session_duration_minutes,omitempty"`
	MaxConcurrentRuns         int      `json:"max_concurrent_runs,omitempty"`
	MaxCostMicroUSD           int64    `json:"max_cost_micro_usd,omitempty"`
	PreviewNext5              []string `json:"preview_next_5,omitempty"`
	// AwaitsApproval is a schedule the organization's rules hold until a person approves it.
	AwaitsApproval bool `json:"awaits_approval,omitempty"`
	// Approval is the approval this schedule waits for, in the answer of the request that
	// asked for it.
	Approval *ScheduleApproval `json:"approval,omitempty"`
	// ApprovedPlan is the SchedulePlan a person approved, scheduleApprovalAsked while one is
	// waited for, empty when none was needed.
	ApprovedPlan string `json:"-"`
	Version      int64  `json:"version"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

// ScheduleRun is one execution-history record for a recurring session schedule.
type ScheduleRun struct {
	ID           model.ID `json:"id"`
	ScheduleID   model.ID `json:"schedule_id"`
	ScheduledFor string   `json:"scheduled_for"`
	RunRef       string   `json:"run_ref,omitempty"`
	Outcome      string   `json:"outcome"`
	Detail       string   `json:"detail,omitempty"`
	FiredAt      string   `json:"fired_at"`
}

// CreateScheduleInput is the validated payload for creating a schedule.
type CreateScheduleInput struct {
	Name                      string `json:"name"`
	Description               string `json:"description,omitempty"`
	WorkspaceRef              string `json:"workspace_ref"`
	Driver                    string `json:"driver"`
	ProviderRef               string `json:"provider_ref,omitempty"`
	Model                     string `json:"model,omitempty"`
	TemplateRef               string `json:"template_ref,omitempty"`
	Prompt                    string `json:"prompt"`
	PermissionMode            string `json:"permission_mode,omitempty"`
	ScheduleKind              string `json:"schedule_kind"`
	CronExpr                  string `json:"cron_expr,omitempty"`
	IntervalSeconds           int64  `json:"interval_seconds,omitempty"`
	Timezone                  string `json:"timezone,omitempty"`
	OverlapPolicy             string `json:"overlap_policy,omitempty"`
	DeliveryChannelID         string `json:"delivery_channel_id,omitempty"`
	MaxFiresPerDay            int    `json:"max_fires_per_day,omitempty"`
	MaxSessionDurationMinutes int    `json:"max_session_duration_minutes,omitempty"`
	MaxConcurrentRuns         int    `json:"max_concurrent_runs,omitempty"`
	MaxCostMicroUSD           int64  `json:"max_cost_micro_usd,omitempty"`
	// RunOn is accepted on decode only to refuse remote fleet scheduling cleanly
	// with 403 edition_required naming Olivares AI Business.
	RunOn string `json:"run_on,omitempty"`
	// secretStepUp refuses a schedule whose template gives its sessions secrets: they get them
	// later, with nobody there to ask. The route sets it for a caller without the step-up
	// storing a secret asks (stepUpRunErr).
	secretStepUp error
}

// errScheduleStepUp marks the refusal of secretStepUp.
var errScheduleStepUp = errors.New("sessions: the schedule gives its sessions secrets")

// UpdateScheduleInput is the partial-update payload for PATCH /schedules/{id}.
type UpdateScheduleInput struct {
	Name                      *string `json:"name,omitempty"`
	Description               *string `json:"description,omitempty"`
	WorkspaceRef              *string `json:"workspace_ref,omitempty"`
	Driver                    *string `json:"driver,omitempty"`
	ProviderRef               *string `json:"provider_ref,omitempty"`
	Model                     *string `json:"model,omitempty"`
	TemplateRef               *string `json:"template_ref,omitempty"`
	Prompt                    *string `json:"prompt,omitempty"`
	PermissionMode            *string `json:"permission_mode,omitempty"`
	ScheduleKind              *string `json:"schedule_kind,omitempty"`
	CronExpr                  *string `json:"cron_expr,omitempty"`
	IntervalSeconds           *int64  `json:"interval_seconds,omitempty"`
	Timezone                  *string `json:"timezone,omitempty"`
	OverlapPolicy             *string `json:"overlap_policy,omitempty"`
	DeliveryChannelID         *string `json:"delivery_channel_id,omitempty"`
	MaxFiresPerDay            *int    `json:"max_fires_per_day,omitempty"`
	MaxSessionDurationMinutes *int    `json:"max_session_duration_minutes,omitempty"`
	MaxConcurrentRuns         *int    `json:"max_concurrent_runs,omitempty"`
	MaxCostMicroUSD           *int64  `json:"max_cost_micro_usd,omitempty"`
	RunOn                     *string `json:"run_on,omitempty"`
	// secretStepUp: as CreateScheduleInput's, for any change of such a schedule.
	secretStepUp error
}

type claimedSchedule struct {
	Schedule     Schedule
	ScheduledFor string
}

var scheduleDriverPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

var validSchedulePermissionModes = map[string]bool{
	"supervised":         true,
	"read-only":          true,
	"auto-accept-edits":  true,
	"edits-and-commands": true,
	"auto":               true,
	"full":               true,
	"default":            true,
	"acceptEdits":        true,
	"plan":               true,
	"dontAsk":            true,
	"bypassPermissions":  true,
}

const (
	maxScheduleIntervalSeconds = 366 * 24 * 3600
	scheduleCronSearchHorizon  = 4 * 366 * 24 * time.Hour
	minScheduleCadence         = minScheduleIntervalSeconds * time.Second
)

// errScheduleRemoteNodeRequired refuses fleet run_on inside Engineer K3 schedules.
var errScheduleRemoteNodeRequired = api.NewEditionRequired(
	license.EditionBusiness,
	"orchestration",
	"Running a scheduled session on another node",
)

// ValidateScheduleCadence validates schedule kind, cron/interval cadence (enforcing
// the 5-minute minimum floor), and IANA timezone.
func ValidateScheduleCadence(kind, cronExpr string, intervalSeconds int64, timezone string) (*time.Location, string, error) {
	tz := strings.TrimSpace(timezone)
	if tz == "" {
		tz = "UTC"
	}
	if strings.EqualFold(tz, "local") {
		return nil, "", badRequest("timezone must be an explicit IANA timezone (e.g. UTC or Europe/Madrid), not Local")
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, "", badRequest("invalid IANA timezone: " + tz)
	}
	switch kind {
	case ScheduleKindCron:
		expr := cron.Canonical(cronExpr)
		if expr == "" {
			return nil, "", badRequest("cron_expr is required when schedule_kind is cron")
		}
		if intervalSeconds != 0 {
			return nil, "", badRequest("interval_seconds must be 0 when schedule_kind is cron")
		}
		spec, err := cron.Parse(expr)
		if err != nil {
			return nil, "", badRequest("invalid cron_expr: " + err.Error())
		}
		if gap, bounded := spec.MinGap(); bounded && gap < minScheduleCadence {
			return nil, "", badRequest(fmt.Sprintf("cron_expr fires more often than the 5-minute minimum cadence (observed gap %s)", gap))
		}
		return loc, expr, nil
	case ScheduleKindInterval:
		if strings.TrimSpace(cronExpr) != "" {
			return nil, "", badRequest("cron_expr must be empty when schedule_kind is interval")
		}
		if intervalSeconds < minScheduleIntervalSeconds {
			return nil, "", badRequest(fmt.Sprintf("interval_seconds must be at least %d (5 minutes)", minScheduleIntervalSeconds))
		}
		if intervalSeconds > maxScheduleIntervalSeconds {
			return nil, "", badRequest(fmt.Sprintf("interval_seconds must not exceed %d (366 days)", maxScheduleIntervalSeconds))
		}
		return loc, "", nil
	default:
		return nil, "", badRequest("schedule_kind must be cron or interval")
	}
}

// ComputeNextScheduleRun computes the next UTC firing time strictly after from.
func ComputeNextScheduleRun(kind, cronExpr string, intervalSeconds int64, timezone string, from time.Time) (time.Time, error) {
	loc, expr, err := ValidateScheduleCadence(kind, cronExpr, intervalSeconds, timezone)
	if err != nil {
		return time.Time{}, err
	}
	base := from.UTC()
	if kind == ScheduleKindInterval {
		return base.Add(time.Duration(intervalSeconds) * time.Second).UTC(), nil
	}
	spec, err := cron.Parse(expr)
	if err != nil {
		return time.Time{}, badRequest("invalid cron_expr: " + err.Error())
	}
	return nextCronInLocation(spec, loc, base)
}

// PreviewNextScheduleRuns computes up to count future UTC firing times strictly after from.
func PreviewNextScheduleRuns(kind, cronExpr string, intervalSeconds int64, timezone string, from time.Time, count int) ([]string, error) {
	if count <= 0 {
		return nil, nil
	}
	loc, expr, err := ValidateScheduleCadence(kind, cronExpr, intervalSeconds, timezone)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, count)
	cursor := from.UTC()
	var spec cron.Spec
	if kind == ScheduleKindCron {
		spec, err = cron.Parse(expr)
		if err != nil {
			return nil, badRequest("invalid cron_expr: " + err.Error())
		}
	}
	for i := 0; i < count; i++ {
		var next time.Time
		if kind == ScheduleKindInterval {
			next = cursor.Add(time.Duration(intervalSeconds) * time.Second).UTC()
		} else {
			next, err = nextCronInLocation(spec, loc, cursor)
			if err != nil {
				return nil, err
			}
		}
		out = append(out, model.NewTimestamp(next).String())
		cursor = next
	}
	return out, nil
}

// nextCronInLocation finds the earliest instant strictly after from (in UTC) whose
// wall-clock components in loc match spec.
func nextCronInLocation(spec cron.Spec, loc *time.Location, from time.Time) (time.Time, error) {
	start := from.UTC().Truncate(time.Minute).Add(time.Minute)
	deadline := start.Add(scheduleCronSearchHorizon)
	for cur := start; !cur.After(deadline); cur = cur.Add(time.Minute) {
		local := cur.In(loc)
		wall := time.Date(local.Year(), local.Month(), local.Day(), local.Hour(), local.Minute(), 0, 0, time.UTC)
		if spec.Matches(wall) {
			return cur.UTC(), nil
		}
	}
	return time.Time{}, badRequest("cron_expr has no firing time within the next 4 years")
}

func validateScheduleFields(s *Schedule) error {
	s.Name = strings.TrimSpace(s.Name)
	if s.Name == "" {
		return badRequest("name is required")
	}
	if len(s.Name) > maxScheduleNameBytes {
		return badRequest(fmt.Sprintf("name exceeds %d bytes", maxScheduleNameBytes))
	}
	for _, r := range s.Name {
		if unicode.IsControl(r) {
			return badRequest("name must not contain control characters")
		}
	}
	s.Description = strings.TrimSpace(s.Description)
	if len(s.Description) > maxScheduleDescBytes {
		return badRequest(fmt.Sprintf("description exceeds %d bytes", maxScheduleDescBytes))
	}
	if s.OwnerUserID.IsZero() {
		return forbiddenErr("an authenticated user account is required to own a schedule")
	}
	s.WorkspaceRef = strings.TrimSpace(s.WorkspaceRef)
	if s.WorkspaceRef == "" {
		return badRequest("workspace_ref is required")
	}
	s.Driver = strings.ToLower(strings.TrimSpace(s.Driver))
	if !scheduleDriverPattern.MatchString(s.Driver) {
		return badRequest("driver must be a valid tool key (e.g. claude, codex, opencode, antigravity)")
	}
	s.ProviderRef = strings.TrimSpace(s.ProviderRef)
	s.Model = strings.TrimSpace(s.Model)
	s.TemplateRef = strings.TrimSpace(s.TemplateRef)
	s.DeliveryChannelID = strings.TrimSpace(s.DeliveryChannelID)
	s.Prompt = strings.TrimSpace(s.Prompt)
	if s.Prompt == "" {
		return badRequest("prompt is required")
	}
	if len(s.Prompt) > maxSchedulePromptBytes {
		return badRequest(fmt.Sprintf("prompt exceeds %d bytes", maxSchedulePromptBytes))
	}
	s.PermissionMode = strings.TrimSpace(s.PermissionMode)
	if s.PermissionMode == "" {
		s.PermissionMode = "supervised"
	}
	if !validSchedulePermissionModes[s.PermissionMode] {
		return badRequest("unsupported permission_mode: " + s.PermissionMode)
	}
	s.OverlapPolicy = strings.TrimSpace(s.OverlapPolicy)
	if s.OverlapPolicy == "" {
		s.OverlapPolicy = ScheduleOverlapSkip
	}
	if s.OverlapPolicy != ScheduleOverlapSkip && s.OverlapPolicy != ScheduleOverlapCancelPrevious {
		return badRequest("overlap_policy must be skip or cancel_previous")
	}
	s.Timezone = strings.TrimSpace(s.Timezone)
	if s.Timezone == "" {
		s.Timezone = "UTC"
	}
	_, canonicalCron, err := ValidateScheduleCadence(s.ScheduleKind, s.CronExpr, s.IntervalSeconds, s.Timezone)
	if err != nil {
		return err
	}
	s.CronExpr = canonicalCron
	if s.MaxFiresPerDay < 0 {
		return badRequest("max_fires_per_day must not be negative")
	}
	if s.TemplateRef == "" && s.MaxFiresPerDay > maxMissionMaxFiresPerDay {
		return badRequest(fmt.Sprintf("max_fires_per_day %d exceeds platform ceiling %d", s.MaxFiresPerDay, maxMissionMaxFiresPerDay))
	}
	if s.MaxSessionDurationMinutes < 0 {
		return badRequest("max_session_duration_minutes must not be negative")
	}
	if s.MaxConcurrentRuns < 0 {
		return badRequest("max_concurrent_runs must not be negative")
	}
	if s.MaxCostMicroUSD < 0 {
		return badRequest("max_cost_micro_usd must not be negative")
	}
	return nil
}

func loadScheduleTemplateInScope(ctx context.Context, sc store.Scope, tplRef string) (templateDTO, error) {
	tplRepo, terr := sc.Ext(templateKind)
	if terr != nil {
		return templateDTO{}, terr
	}
	tplRec, terr := tplRepo.Get(ctx, model.ID(tplRef))
	if terr != nil {
		if errors.Is(terr, store.ErrNotFound) {
			return templateDTO{}, unprocessableErr("linked template " + tplRef + " was not found")
		}
		return templateDTO{}, terr
	}
	tpl := toTemplateDTO(tplRec)
	if tpl.ArchivedAt != "" {
		return templateDTO{}, unprocessableErr("template " + tpl.Name + " is archived and cannot govern a schedule")
	}
	return tpl, nil
}

func scheduleToRecord(s Schedule) model.Record {
	rec := model.Record{
		colSchedName:                      s.Name,
		colSchedDescription:               s.Description,
		colSchedOwnerUserID:               s.OwnerUserID.String(),
		colSchedWorkspaceRef:              s.WorkspaceRef,
		colSchedDriver:                    s.Driver,
		colSchedProviderRef:               s.ProviderRef,
		colSchedModel:                     s.Model,
		colSchedTemplateRef:               s.TemplateRef,
		colSchedPrompt:                    s.Prompt,
		colSchedPermissionMode:            s.PermissionMode,
		colSchedKind:                      s.ScheduleKind,
		colSchedCronExpr:                  s.CronExpr,
		colSchedIntervalSeconds:           s.IntervalSeconds,
		colSchedTimezone:                  s.Timezone,
		colSchedOverlapPolicy:             s.OverlapPolicy,
		colSchedDeliveryChannelID:         s.DeliveryChannelID,
		colSchedState:                     s.State,
		colSchedNextRunAt:                 s.NextRunAt,
		colSchedClaimedUntil:              s.ClaimedUntil,
		colSchedClaimedByNode:             s.ClaimedByNode,
		colSchedLastRunRef:                s.LastRunRef,
		colSchedLastFiredAt:               s.LastFiredAt,
		colSchedLastOutcome:               s.LastOutcome,
		colSchedLastDetail:                s.LastDetail,
		colSchedConsecutiveErrors:         s.ConsecutiveErrors,
		colSchedMaxFiresPerDay:            int64(s.MaxFiresPerDay),
		colSchedMaxSessionDurationMinutes: int64(s.MaxSessionDurationMinutes),
		colSchedMaxConcurrentRuns:         int64(s.MaxConcurrentRuns),
		colSchedMaxCostMicroUSD:           s.MaxCostMicroUSD,
		colSchedApprovedPlan:              s.ApprovedPlan,
	}
	if !s.ID.IsZero() {
		rec[model.ColID] = s.ID.String()
	}
	if s.Version > 0 {
		rec[model.ColVersion] = s.Version
	}
	return rec
}

func scheduleFromRecord(rec model.Record) Schedule {
	return Schedule{
		ID:                        model.ID(rec.String(model.ColID)),
		Name:                      rec.String(colSchedName),
		Description:               rec.String(colSchedDescription),
		OwnerUserID:               model.ID(rec.String(colSchedOwnerUserID)),
		WorkspaceRef:              rec.String(colSchedWorkspaceRef),
		Driver:                    rec.String(colSchedDriver),
		ProviderRef:               rec.String(colSchedProviderRef),
		Model:                     rec.String(colSchedModel),
		TemplateRef:               rec.String(colSchedTemplateRef),
		Prompt:                    rec.String(colSchedPrompt),
		PermissionMode:            rec.String(colSchedPermissionMode),
		ScheduleKind:              rec.String(colSchedKind),
		CronExpr:                  rec.String(colSchedCronExpr),
		IntervalSeconds:           rec.Int(colSchedIntervalSeconds),
		Timezone:                  rec.String(colSchedTimezone),
		OverlapPolicy:             rec.String(colSchedOverlapPolicy),
		DeliveryChannelID:         rec.String(colSchedDeliveryChannelID),
		State:                     rec.String(colSchedState),
		NextRunAt:                 rec.String(colSchedNextRunAt),
		ClaimedUntil:              rec.String(colSchedClaimedUntil),
		ClaimedByNode:             rec.String(colSchedClaimedByNode),
		LastRunRef:                rec.String(colSchedLastRunRef),
		LastFiredAt:               rec.String(colSchedLastFiredAt),
		LastOutcome:               rec.String(colSchedLastOutcome),
		LastDetail:                rec.String(colSchedLastDetail),
		ConsecutiveErrors:         rec.Int(colSchedConsecutiveErrors),
		MaxFiresPerDay:            int(rec.Int(colSchedMaxFiresPerDay)),
		MaxSessionDurationMinutes: int(rec.Int(colSchedMaxSessionDurationMinutes)),
		MaxConcurrentRuns:         int(rec.Int(colSchedMaxConcurrentRuns)),
		MaxCostMicroUSD:           rec.Int(colSchedMaxCostMicroUSD),
		AwaitsApproval:            rec.String(colSchedApprovedPlan) == scheduleApprovalAsked,
		ApprovedPlan:              rec.String(colSchedApprovedPlan),
		Version:                   rec.Int(model.ColVersion),
		CreatedAt:                 rec.String(model.ColCreatedAt),
		UpdatedAt:                 rec.String(model.ColUpdatedAt),
	}
}

func scheduleRunFromRecord(rec model.Record) ScheduleRun {
	return ScheduleRun{
		ID:           model.ID(rec.String(model.ColID)),
		ScheduleID:   model.ID(rec.String(colSchedRunScheduleID)),
		ScheduledFor: rec.String(colSchedRunScheduledFor),
		RunRef:       rec.String(colSchedRunRunRef),
		Outcome:      rec.String(colSchedRunOutcome),
		Detail:       rec.String(colSchedRunDetail),
		FiredAt:      rec.String(colSchedRunFiredAt),
	}
}

func appendScheduleAudit(ctx context.Context, sc store.Scope, actor, actorKind, action string, schedID model.ID, meta map[string]any) error {
	if actor == "" {
		actor = model.ActorSystem
	}
	if actorKind == "" {
		actorKind = model.ActorSystem
	}
	payloadBytes, err := json.Marshal(struct {
		Action     string         `json:"action"`
		ScheduleID string         `json:"schedule_id"`
		Meta       map[string]any `json:"meta,omitempty"`
	}{
		Action:     action,
		ScheduleID: schedID.String(),
		Meta:       meta,
	})
	if err != nil {
		return err
	}
	sum := sha256.Sum256(payloadBytes)
	_, err = sc.Audit().Append(ctx, model.AuditDraft{
		Actor:       actor,
		ActorKind:   actorKind,
		Action:      action,
		TargetKind:  scheduleKind,
		TargetID:    schedID,
		PayloadHash: sum[:],
		Meta:        meta,
	})
	return err
}

func (m *Module) createSchedule(ctx context.Context, tenant model.TenantID, ownerID model.ID, actor, actorKind string, in CreateScheduleInput) (Schedule, error) {
	if strings.TrimSpace(in.RunOn) != "" {
		return Schedule{}, errScheduleRemoteNodeRequired
	}
	if m.Data == nil {
		return Schedule{}, &runErr{http.StatusServiceUnavailable, "schedules are not available on this node"}
	}
	now := m.now().UTC()
	sched := Schedule{
		Name:                      in.Name,
		Description:               in.Description,
		OwnerUserID:               ownerID,
		WorkspaceRef:              in.WorkspaceRef,
		Driver:                    in.Driver,
		ProviderRef:               in.ProviderRef,
		Model:                     in.Model,
		TemplateRef:               in.TemplateRef,
		Prompt:                    in.Prompt,
		PermissionMode:            in.PermissionMode,
		ScheduleKind:              in.ScheduleKind,
		CronExpr:                  in.CronExpr,
		IntervalSeconds:           in.IntervalSeconds,
		Timezone:                  in.Timezone,
		OverlapPolicy:             in.OverlapPolicy,
		DeliveryChannelID:         in.DeliveryChannelID,
		MaxFiresPerDay:            in.MaxFiresPerDay,
		MaxSessionDurationMinutes: in.MaxSessionDurationMinutes,
		MaxConcurrentRuns:         in.MaxConcurrentRuns,
		MaxCostMicroUSD:           in.MaxCostMicroUSD,
		State:                     ScheduleStateActive,
	}
	if err := validateScheduleFields(&sched); err != nil {
		return Schedule{}, err
	}
	nextRun, err := ComputeNextScheduleRun(sched.ScheduleKind, sched.CronExpr, sched.IntervalSeconds, sched.Timezone, now)
	if err != nil {
		return Schedule{}, err
	}
	preview, err := PreviewNextScheduleRuns(sched.ScheduleKind, sched.CronExpr, sched.IntervalSeconds, sched.Timezone, now, 5)
	if err != nil {
		return Schedule{}, err
	}
	sched.NextRunAt = model.NewTimestamp(nextRun).String()

	refused := func(err error) error {
		return m.refusedBySchedule(ctx, tenant, "", actor, actorKind, auditScheduleCreate, err)
	}
	ruling, err := m.scheduleRuling(ctx, tenant, ownerID)
	if err != nil {
		return Schedule{}, refused(err)
	}
	if ruling != nil {
		if err := ruling.Keep(sched); err != nil {
			return Schedule{}, refused(err)
		}
		if ruling.Approved(sched) != nil {
			awaitScheduleApproval(&sched)
		}
	}

	var created Schedule
	writeSchedule := func(sc store.Scope) error {
		// Enforce template restriction lock on direct POST /schedules whenever
		// template_ref is set, matching instantiate-schedule and PATCH.
		if sched.TemplateRef != "" {
			tpl, terr := loadScheduleTemplateInScope(ctx, sc, sched.TemplateRef)
			if terr != nil {
				return terr
			}
			if err := validateScheduleAgainstTemplate(tpl, sched); err != nil {
				return err
			}
			if in.secretStepUp != nil && tpl.Body.givesSecrets() {
				return errors.Join(errScheduleStepUp, in.secretStepUp)
			}
			if canon, ok := canonicalSchedulePermissionMode(sched.PermissionMode); ok && canon != "" {
				sched.PermissionMode = canon
			}
		}
		if ruling != nil {
			if err := ruling.Room(ctx, sc, sched, false); err != nil {
				return err
			}
		}
		repo, err := sc.Ext(scheduleKind)
		if err != nil {
			return err
		}
		rec, err := repo.Create(ctx, scheduleToRecord(sched))
		if err != nil {
			return err
		}
		created = scheduleFromRecord(rec)
		return appendScheduleAudit(ctx, sc, actor, actorKind, auditScheduleCreate, created.ID, map[string]any{
			"name":           created.Name,
			"owner_user_id":  created.OwnerUserID.String(),
			"workspace_ref":  created.WorkspaceRef,
			"driver":         created.Driver,
			"schedule_kind":  created.ScheduleKind,
			"timezone":       created.Timezone,
			"overlap_policy": created.OverlapPolicy,
			"next_run_at":    created.NextRunAt,
		})
	}
	if reader := m.standingFor(ctx); reader != nil {
		err = auth.FencedWrite(ctx, reader, tenant, []model.ID{ownerID}, auth.FenceDirectory,
			func(write func(store.Scope) error) error { return m.Data.Mutate(ctx, tenant, write) },
			func(sc store.Scope, _ bool) error { return writeSchedule(sc) },
		)
	} else {
		err = m.Data.Mutate(ctx, tenant, writeSchedule)
	}
	if err != nil {
		return Schedule{}, refused(err)
	}
	if created.State != ScheduleStateActive {
		created = m.askScheduleApproval(ctx, tenant, ruling, created, actor, actorKind)
	}
	if created.State == ScheduleStateActive {
		created.PreviewNext5 = preview
	}
	return created, nil
}

func (m *Module) getSchedule(ctx context.Context, tenant model.TenantID, id model.ID) (Schedule, error) {
	if m.Data == nil {
		return Schedule{}, &runErr{http.StatusServiceUnavailable, "schedules are not available on this node"}
	}
	var out Schedule
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(scheduleKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, id)
		if err != nil {
			return err
		}
		out = scheduleFromRecord(rec)
		return nil
	})
	return out, err
}

func (m *Module) listSchedules(ctx context.Context, tenant model.TenantID, ownerID model.ID, allOwners bool, q model.Query) ([]Schedule, model.Page, error) {
	if m.Data == nil {
		return nil, model.Page{}, &runErr{http.StatusServiceUnavailable, "schedules are not available on this node"}
	}
	if !allOwners {
		q.Filters = append(q.Filters, eq(colSchedOwnerUserID, ownerID.String()))
	}
	var (
		items []Schedule
		page  model.Page
	)
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(scheduleKind)
		if err != nil {
			return err
		}
		recs, p, err := repo.List(ctx, q)
		if err != nil {
			return err
		}
		items = make([]Schedule, 0, len(recs))
		for _, rec := range recs {
			items = append(items, scheduleFromRecord(rec))
		}
		page = p
		return nil
	})
	return items, page, err
}

func (m *Module) updateSchedule(ctx context.Context, tenant model.TenantID, id model.ID, actor, actorKind string, patch UpdateScheduleInput) (Schedule, error) {
	if patch.RunOn != nil && strings.TrimSpace(*patch.RunOn) != "" {
		return Schedule{}, errScheduleRemoteNodeRequired
	}
	if m.Data == nil {
		return Schedule{}, &runErr{http.StatusServiceUnavailable, "schedules are not available on this node"}
	}
	refused := func(err error) error {
		return m.refusedBySchedule(ctx, tenant, id, actor, actorKind, auditScheduleUpdate, err)
	}
	_, ruling, err := m.scheduleWithRuling(ctx, tenant, id)
	if err != nil {
		return Schedule{}, refused(err)
	}
	now := m.now().UTC()
	var updated Schedule
	ask := false
	err = m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(scheduleKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, id)
		if err != nil {
			return err
		}
		s := scheduleFromRecord(rec)
		prevTemplateRef := strings.TrimSpace(s.TemplateRef)
		if patch.Name != nil {
			s.Name = *patch.Name
		}
		if patch.Description != nil {
			s.Description = *patch.Description
		}
		if patch.WorkspaceRef != nil {
			s.WorkspaceRef = *patch.WorkspaceRef
		}
		if patch.Driver != nil {
			s.Driver = *patch.Driver
		}
		if patch.ProviderRef != nil {
			s.ProviderRef = *patch.ProviderRef
		}
		if patch.Model != nil {
			s.Model = *patch.Model
		}
		if patch.TemplateRef != nil {
			nextTemplateRef := strings.TrimSpace(*patch.TemplateRef)
			if prevTemplateRef != "" && nextTemplateRef != prevTemplateRef {
				return unprocessableErr("cannot change or detach template_ref on a template-linked schedule")
			}
			s.TemplateRef = nextTemplateRef
		}
		if patch.Prompt != nil {
			s.Prompt = *patch.Prompt
		}
		if patch.PermissionMode != nil {
			s.PermissionMode = *patch.PermissionMode
		}
		if patch.ScheduleKind != nil {
			s.ScheduleKind = *patch.ScheduleKind
		}
		if patch.CronExpr != nil {
			s.CronExpr = *patch.CronExpr
		}
		if patch.IntervalSeconds != nil {
			s.IntervalSeconds = *patch.IntervalSeconds
		}
		if patch.Timezone != nil {
			s.Timezone = *patch.Timezone
		}
		if patch.OverlapPolicy != nil {
			s.OverlapPolicy = *patch.OverlapPolicy
		}
		if patch.DeliveryChannelID != nil {
			s.DeliveryChannelID = *patch.DeliveryChannelID
		}
		if patch.MaxFiresPerDay != nil {
			s.MaxFiresPerDay = *patch.MaxFiresPerDay
		}
		if patch.MaxSessionDurationMinutes != nil {
			s.MaxSessionDurationMinutes = *patch.MaxSessionDurationMinutes
		}
		if patch.MaxConcurrentRuns != nil {
			s.MaxConcurrentRuns = *patch.MaxConcurrentRuns
		}
		if patch.MaxCostMicroUSD != nil {
			s.MaxCostMicroUSD = *patch.MaxCostMicroUSD
		}
		if err := validateScheduleFields(&s); err != nil {
			return err
		}
		// Enforce template restriction lock when the schedule is linked to a template
		// so a post-creation PATCH can never relax template restrictions.
		if s.TemplateRef != "" {
			tpl, terr := loadScheduleTemplateInScope(ctx, sc, s.TemplateRef)
			if terr != nil {
				return terr
			}
			if err := validateScheduleAgainstTemplate(tpl, s); err != nil {
				return err
			}
			if patch.secretStepUp != nil && tpl.Body.givesSecrets() {
				return errors.Join(errScheduleStepUp, patch.secretStepUp)
			}
			if canon, ok := canonicalSchedulePermissionMode(s.PermissionMode); ok && canon != "" {
				s.PermissionMode = canon
			}
		}
		if ruling != nil {
			if err := ruling.Keep(s); err != nil {
				return err
			}
			// The approval was for the schedule as it was: a changed one waits for its own.
			if ask = s.State == ScheduleStateActive && ruling.Approved(s) != nil; ask {
				awaitScheduleApproval(&s)
			}
		}
		if s.State == ScheduleStateActive {
			nextRun, err := ComputeNextScheduleRun(s.ScheduleKind, s.CronExpr, s.IntervalSeconds, s.Timezone, now)
			if err != nil {
				return err
			}
			s.NextRunAt = model.NewTimestamp(nextRun).String()
		}
		saved, err := repo.Update(ctx, scheduleToRecord(s))
		if err != nil {
			return err
		}
		updated = scheduleFromRecord(saved)
		return appendScheduleAudit(ctx, sc, actor, actorKind, auditScheduleUpdate, updated.ID, map[string]any{
			"name":           updated.Name,
			"workspace_ref":  updated.WorkspaceRef,
			"driver":         updated.Driver,
			"schedule_kind":  updated.ScheduleKind,
			"timezone":       updated.Timezone,
			"overlap_policy": updated.OverlapPolicy,
			"state":          updated.State,
			"next_run_at":    updated.NextRunAt,
		})
	})
	if err != nil {
		return Schedule{}, refused(err)
	}
	if ask {
		updated = m.askScheduleApproval(ctx, tenant, ruling, updated, actor, actorKind)
	}
	if updated.State == ScheduleStateActive {
		if preview, perr := PreviewNextScheduleRuns(updated.ScheduleKind, updated.CronExpr, updated.IntervalSeconds, updated.Timezone, now, 5); perr == nil {
			updated.PreviewNext5 = preview
		}
	}
	return updated, nil
}

func (m *Module) deleteSchedule(ctx context.Context, tenant model.TenantID, id model.ID, actor, actorKind string) error {
	if m.Data == nil {
		return &runErr{http.StatusServiceUnavailable, "schedules are not available on this node"}
	}
	return m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(scheduleKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, id)
		if err != nil {
			return err
		}
		s := scheduleFromRecord(rec)
		if err := repo.Delete(ctx, id); err != nil {
			return err
		}
		return appendScheduleAudit(ctx, sc, actor, actorKind, auditScheduleDelete, id, map[string]any{
			"name":          s.Name,
			"owner_user_id": s.OwnerUserID.String(),
		})
	})
}

func (m *Module) pauseSchedule(ctx context.Context, tenant model.TenantID, id model.ID, actor, actorKind string) (Schedule, error) {
	if m.Data == nil {
		return Schedule{}, &runErr{http.StatusServiceUnavailable, "schedules are not available on this node"}
	}
	var updated Schedule
	err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(scheduleKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, id)
		if err != nil {
			return err
		}
		s := scheduleFromRecord(rec)
		if s.State == ScheduleStateOwnerRetired {
			updated = s
			return nil
		}
		s.State = ScheduleStatePaused
		s.NextRunAt = ""
		s.ClaimedUntil = ""
		s.ClaimedByNode = ""
		// An approval is for one activation: the next one asks for its own.
		s.ApprovedPlan = ""
		saved, err := repo.Update(ctx, scheduleToRecord(s))
		if err != nil {
			return err
		}
		updated = scheduleFromRecord(saved)
		return appendScheduleAudit(ctx, sc, actor, actorKind, auditSchedulePause, updated.ID, map[string]any{
			"name":          updated.Name,
			"owner_user_id": updated.OwnerUserID.String(),
		})
	})
	return updated, err
}

// resumeSchedule activates a paused schedule. When the organization's rules require an approval
// it does not hold, the approval is asked for and the schedule stays paused, with Approval set;
// the resume that finds it given activates the schedule.
func (m *Module) resumeSchedule(ctx context.Context, tenant model.TenantID, id model.ID, actor, actorKind string) (Schedule, error) {
	if m.Data == nil {
		return Schedule{}, &runErr{http.StatusServiceUnavailable, "schedules are not available on this node"}
	}
	resumed, err := m.resumeByRules(ctx, tenant, id, actor, actorKind)
	if err != nil {
		return Schedule{}, m.refusedBySchedule(ctx, tenant, id, actor, actorKind, auditScheduleResume, err)
	}
	return resumed, nil
}

func (m *Module) resumeByRules(ctx context.Context, tenant model.TenantID, id model.ID, actor, actorKind string) (Schedule, error) {
	s, ruling, err := m.scheduleWithRuling(ctx, tenant, id)
	if err != nil {
		return Schedule{}, err
	}
	if ruling == nil || s.State == ScheduleStateOwnerRetired || ruling.Approved(s) == nil {
		return m.activateSchedule(ctx, tenant, id, actor, actorKind, ruling, "")
	}
	// Nobody is asked to approve a schedule the rules would refuse anyway.
	if err := ruling.Keep(s); err != nil {
		return Schedule{}, err
	}
	if err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		if err := ruling.Room(ctx, sc, s, false); err != nil || s.State != ScheduleStatePaused || s.AwaitsApproval {
			return err
		}
		repo, err := sc.Ext(scheduleKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, id)
		if err != nil {
			return err
		}
		if now := scheduleFromRecord(rec); now.State != s.State || now.ApprovedPlan != s.ApprovedPlan {
			return conflictErr("the schedule changed while it was being resumed; resume it again")
		}
		rec[colSchedApprovedPlan] = scheduleApprovalAsked
		if rec, err = repo.Update(ctx, rec); err == nil {
			s = scheduleFromRecord(rec)
		}
		return err
	}); err != nil {
		return Schedule{}, err
	}
	return m.settleScheduleApproval(ctx, tenant, ruling, s, actor, actorKind)
}

// activateSchedule makes a schedule active under ruling (nil: no rules). approvedPlan is the
// plan of an approval just spent for it, empty when none was needed or it already holds one.
func (m *Module) activateSchedule(ctx context.Context, tenant model.TenantID, id model.ID, actor, actorKind string, ruling ScheduleRuling, approvedPlan string) (Schedule, error) {
	now := m.now().UTC()
	var updated Schedule
	err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(scheduleKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, id)
		if err != nil {
			return err
		}
		s := scheduleFromRecord(rec)
		if s.State == ScheduleStateOwnerRetired {
			return conflictErr("schedule cannot be resumed because its owner account was retired")
		}
		if approvedPlan != "" {
			if SchedulePlan(s) != approvedPlan {
				return conflictErr("the schedule changed while it was being resumed; resume it again")
			}
			s.ApprovedPlan = approvedPlan
		}
		if s.ApprovedPlan == scheduleApprovalAsked && (ruling == nil || ruling.Approved(s) == nil) {
			s.ApprovedPlan = "" // The rules that asked for it are gone.
		}
		if ruling != nil {
			if err := ruling.Keep(s); err != nil {
				return err
			}
			if err := ruling.Approved(s); err != nil {
				return err
			}
			if err := ruling.Room(ctx, sc, s, false); err != nil {
				return err
			}
		}
		nextRun, err := ComputeNextScheduleRun(s.ScheduleKind, s.CronExpr, s.IntervalSeconds, s.Timezone, now)
		if err != nil {
			return err
		}
		s.State = ScheduleStateActive
		s.NextRunAt = model.NewTimestamp(nextRun).String()
		s.ClaimedUntil = ""
		s.ClaimedByNode = ""
		s.ConsecutiveErrors = 0
		saved, err := repo.Update(ctx, scheduleToRecord(s))
		if err != nil {
			return err
		}
		updated = scheduleFromRecord(saved)
		return appendScheduleAudit(ctx, sc, actor, actorKind, auditScheduleResume, updated.ID, map[string]any{
			"name":          updated.Name,
			"owner_user_id": updated.OwnerUserID.String(),
			"next_run_at":   updated.NextRunAt,
		})
	})
	if err != nil {
		return Schedule{}, err
	}
	if preview, perr := PreviewNextScheduleRuns(updated.ScheduleKind, updated.CronExpr, updated.IntervalSeconds, updated.Timezone, now, 5); perr == nil {
		updated.PreviewNext5 = preview
	}
	return updated, nil
}

func (m *Module) listScheduleRuns(ctx context.Context, tenant model.TenantID, scheduleID model.ID, q model.Query) ([]ScheduleRun, model.Page, error) {
	if m.Data == nil {
		return nil, model.Page{}, &runErr{http.StatusServiceUnavailable, "schedules are not available on this node"}
	}
	q.Filters = append(q.Filters, eq(colSchedRunScheduleID, scheduleID.String()))
	q.Sort = []model.Sort{{Column: colSchedRunFiredAt, Desc: true}}
	if q.Limit <= 0 || q.Limit > 100 {
		q.Limit = 20
	}
	var (
		runs []ScheduleRun
		page model.Page
	)
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(scheduleRunKind)
		if err != nil {
			return err
		}
		recs, p, err := repo.List(ctx, q)
		if err != nil {
			return err
		}
		runs = make([]ScheduleRun, 0, len(recs))
		for _, rec := range recs {
			runs = append(runs, scheduleRunFromRecord(rec))
		}
		page = p
		return nil
	})
	return runs, page, err
}

// claimDueSchedules atomically claims up to limit active schedules whose next_run_at <= now
// and whose lease has expired or is unset. NextRunAt advances strictly into the future so
// server downtime never produces a catch-up storm, and optimistic-concurrency / row-lock
// fencing guarantees two concurrent claimers never claim the same slot.
func (m *Module) claimDueSchedules(ctx context.Context, tenant model.TenantID, now time.Time, nodeID string, lease time.Duration, limit int) ([]claimedSchedule, error) {
	if m.Data == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = scheduleClaimBatchLimit
	}
	if lease <= 0 {
		lease = scheduleDefaultLease * time.Second
	}
	nowUTC := now.UTC()
	nowStr := model.NewTimestamp(nowUTC).String()
	leaseUntilStr := model.NewTimestamp(nowUTC.Add(lease)).String()

	// Step 1: discover candidate due schedule IDs.
	var candidateIDs []model.ID
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(scheduleKind)
		if err != nil {
			return err
		}
		recs, _, err := repo.List(ctx, model.Query{
			Limit: limit,
			Filters: []model.Filter{
				eq(colSchedState, ScheduleStateActive),
				{Column: colSchedNextRunAt, Op: model.OpNe, Value: ""},
				{Column: colSchedNextRunAt, Op: model.OpLte, Value: nowStr},
			},
			Sort: []model.Sort{{Column: colSchedNextRunAt, Desc: false}},
		})
		if err != nil {
			return err
		}
		for _, rec := range recs {
			claimedUntil := rec.String(colSchedClaimedUntil)
			if claimedUntil != "" && claimedUntil >= nowStr {
				continue
			}
			candidateIDs = append(candidateIDs, model.ID(rec.String(model.ColID)))
		}
		return nil
	})
	if err != nil || len(candidateIDs) == 0 {
		return nil, err
	}

	// Step 2: atomically claim each candidate with row locking (Postgres) and optimistic concurrency.
	claimed := make([]claimedSchedule, 0, len(candidateIDs))
	for _, id := range candidateIDs {
		var got *claimedSchedule
		err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
			repo, err := sc.Ext(scheduleKind)
			if err != nil {
				return err
			}
			var rec model.Record
			if locker, ok := repo.(store.RowLocker[model.Record]); ok {
				rec, err = locker.Lock(ctx, id)
			} else {
				rec, err = repo.Get(ctx, id)
			}
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return nil
				}
				return err
			}
			s := scheduleFromRecord(rec)
			if s.State != ScheduleStateActive || s.NextRunAt == "" || s.NextRunAt > nowStr {
				return nil
			}
			if s.ClaimedUntil != "" && s.ClaimedUntil >= nowStr {
				return nil
			}
			scheduledFor := s.NextRunAt
			nextRun, err := ComputeNextScheduleRun(s.ScheduleKind, s.CronExpr, s.IntervalSeconds, s.Timezone, nowUTC)
			if err != nil {
				return err
			}
			s.NextRunAt = model.NewTimestamp(nextRun).String()
			s.ClaimedUntil = leaseUntilStr
			s.ClaimedByNode = nodeID
			saved, err := repo.Update(ctx, scheduleToRecord(s))
			if err != nil {
				if errors.Is(err, store.ErrConflict) {
					return nil
				}
				return err
			}
			got = &claimedSchedule{
				Schedule:     scheduleFromRecord(saved),
				ScheduledFor: scheduledFor,
			}
			return nil
		})
		if err != nil {
			return claimed, err
		}
		if got != nil {
			claimed = append(claimed, *got)
		}
	}
	return claimed, nil
}

// retireScheduleOwner marks a schedule owner_retired, clears next_run_at/claim,
// records a denied history row when scheduledFor is non-empty, and emits the
// sessions.schedule.owner_retired audit event.
func (m *Module) retireScheduleOwner(ctx context.Context, tenant model.TenantID, schedID model.ID, scheduledFor string, now time.Time) error {
	if m.Data == nil {
		return nil
	}
	nowStr := model.NewTimestamp(now.UTC()).String()
	return m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(scheduleKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, schedID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return nil
			}
			return err
		}
		s := scheduleFromRecord(rec)
		s.State = ScheduleStateOwnerRetired
		s.NextRunAt = ""
		s.ClaimedUntil = ""
		s.ClaimedByNode = ""
		s.LastFiredAt = nowStr
		s.LastOutcome = ScheduleOutcomeDenied
		s.LastDetail = "owner account removed or disabled"
		if _, err := repo.Update(ctx, scheduleToRecord(s)); err != nil {
			return err
		}
		if scheduledFor != "" {
			runRepo, err := sc.Ext(scheduleRunKind)
			if err != nil {
				return err
			}
			if _, err := runRepo.Create(ctx, model.Record{
				colSchedRunScheduleID:   schedID.String(),
				colSchedRunScheduledFor: scheduledFor,
				colSchedRunRunRef:       "",
				colSchedRunOutcome:      ScheduleOutcomeDenied,
				colSchedRunDetail:       "owner account removed or disabled",
				colSchedRunFiredAt:      nowStr,
			}); err != nil && !errors.Is(err, store.ErrConflict) {
				return err
			}
		}
		return appendScheduleAudit(ctx, sc, model.ActorSystem, model.ActorSystem, auditScheduleOwnerRetired, schedID, map[string]any{
			"name":          s.Name,
			"owner_user_id": s.OwnerUserID.String(),
			"scheduled_for": scheduledFor,
		})
	})
}

// recordScheduleRunOutcome records a firing/skip outcome idempotently, updates the
// schedule's last-outcome & consecutive-error circuit breaker (auto-pausing after
// 5 consecutive denied/error outcomes), clears the claim lease, and emits audit events.
func (m *Module) recordScheduleRunOutcome(
	ctx context.Context,
	tenant model.TenantID,
	schedID model.ID,
	scheduledFor, runRef, outcome, detail string,
	now time.Time,
) (ScheduleRun, bool, error) {
	if m.Data == nil {
		return ScheduleRun{}, false, nil
	}
	nowStr := model.NewTimestamp(now.UTC()).String()
	var (
		run        ScheduleRun
		autoPaused bool
	)
	err := m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		runRepo, err := sc.Ext(scheduleRunKind)
		if err != nil {
			return err
		}
		runRec, err := runRepo.Create(ctx, model.Record{
			colSchedRunScheduleID:   schedID.String(),
			colSchedRunScheduledFor: scheduledFor,
			colSchedRunRunRef:       runRef,
			colSchedRunOutcome:      outcome,
			colSchedRunDetail:       detail,
			colSchedRunFiredAt:      nowStr,
		})
		if err != nil {
			if errors.Is(err, store.ErrConflict) {
				// Idempotent replay of the exact same (tenant, schedule, scheduled_for) slot.
				return nil
			}
			return err
		}
		run = scheduleRunFromRecord(runRec)

		schedRepo, err := sc.Ext(scheduleKind)
		if err != nil {
			return err
		}
		sRec, err := schedRepo.Get(ctx, schedID)
		if err != nil {
			return err
		}
		s := scheduleFromRecord(sRec)
		if runRef != "" {
			s.LastRunRef = runRef
		}
		s.LastFiredAt = nowStr
		s.LastOutcome = outcome
		s.LastDetail = detail
		s.ClaimedUntil = ""
		s.ClaimedByNode = ""

		switch outcome {
		case ScheduleOutcomeLaunched:
			s.ConsecutiveErrors = 0
		case ScheduleOutcomeSkippedBudget:
			s.ConsecutiveErrors++
			if s.ConsecutiveErrors >= scheduleBudgetAutoPauseThreshold && s.State == ScheduleStateActive {
				s.State = ScheduleStatePaused
				s.NextRunAt = ""
				autoPaused = true
			}
		case ScheduleOutcomeDenied, ScheduleOutcomeError:
			s.ConsecutiveErrors++
			if s.ConsecutiveErrors >= scheduleAutoPauseThreshold && s.State == ScheduleStateActive {
				s.State = ScheduleStatePaused
				s.NextRunAt = ""
				autoPaused = true
			}
		}
		if _, err := schedRepo.Update(ctx, scheduleToRecord(s)); err != nil {
			return err
		}

		auditAction := auditScheduleFire
		switch outcome {
		case ScheduleOutcomeSkippedOverlap, ScheduleOutcomeSkippedKillSwitch, ScheduleOutcomeSkippedEdition:
			auditAction = auditScheduleSkip
		case ScheduleOutcomeSkippedRateLimit, ScheduleOutcomeSkippedConcurrencyLimit, ScheduleOutcomeSkippedBudget, ScheduleOutcomeSkippedCircuitOpen:
			auditAction = auditScheduleCircuitTripped
		}
		if err := appendScheduleAudit(ctx, sc, model.ActorSystem, model.ActorSystem, auditAction, schedID, map[string]any{
			"name":          s.Name,
			"owner_user_id": s.OwnerUserID.String(),
			"scheduled_for": scheduledFor,
			"run_ref":       runRef,
			"outcome":       outcome,
			"detail":        detail,
			// A scheduled start, made for the owner by the schedule worker of this node.
			"started_by":   "schedule",
			"on_behalf_of": s.OwnerUserID.String(),
			"worker":       scheduleWorkerNode(ctx),
		}); err != nil {
			return err
		}
		if autoPaused {
			return appendScheduleAudit(ctx, sc, model.ActorSystem, model.ActorSystem, auditScheduleAutoPaused, schedID, map[string]any{
				"name":               s.Name,
				"owner_user_id":      s.OwnerUserID.String(),
				"consecutive_errors": s.ConsecutiveErrors,
			})
		}
		return nil
	})
	return run, autoPaused, err
}

// retireUserSchedules runs inside the account-retirement transaction (retirement.go)
// so removing a person immediately retires every schedule they own in the same act.
func retireUserSchedules(ctx context.Context, sc store.Scope, user model.ID) error {
	repo, err := sc.Ext(scheduleKind)
	if err != nil {
		return err
	}
	decl, err := declaredColumn(repo, colSchedOwnerUserID)
	if err != nil {
		return err
	}
	rows, _, err := auth.RowsNaming(ctx, repo, decl, colSchedOwnerUserID, user,
		model.Filter{Column: colSchedOwnerUserID, Op: model.OpEq, Value: user.String()})
	if err != nil || len(rows) == 0 {
		return err
	}
	for _, rec := range rows {
		s := scheduleFromRecord(rec)
		if s.State == ScheduleStateOwnerRetired {
			continue
		}
		s.State = ScheduleStateOwnerRetired
		s.NextRunAt = ""
		s.ClaimedUntil = ""
		s.ClaimedByNode = ""
		// The schedule's own view says why it starts nothing any more.
		s.LastDetail = "owner account removed"
		if _, err := repo.Update(ctx, scheduleToRecord(s)); err != nil {
			return err
		}
		if err := appendScheduleAudit(ctx, sc, model.ActorSystem, model.ActorSystem, auditScheduleOwnerRetired, s.ID, map[string]any{
			"name":          s.Name,
			"owner_user_id": s.OwnerUserID.String(),
			"reason":        "account_retirement",
		}); err != nil {
			return err
		}
	}
	return nil
}
