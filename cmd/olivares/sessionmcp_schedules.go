// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	mcpc "github.com/olivaresai/olivares/connectors/mcp"
	"github.com/olivaresai/olivares/connectors/redact"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	orchestrationschema "github.com/olivaresai/olivares/modules/schema/orchestration"
	"github.com/olivaresai/olivares/modules/sessions"
)

// SessionOneShotScheduleMinEdition is the minimum edition required for one-shot
// session timers (schedule_type == "once" bound to the current session).
const SessionOneShotScheduleMinEdition = license.EditionCommunity

// SessionScheduleMCPMinEdition is the minimum edition required for recurring
// session schedules (interval, fixed_time) and unbound fresh-session launches.
const SessionScheduleMCPMinEdition = license.EditionEngineer

// DefaultMaxSessionSchedulesPerUser bounds active session schedules per account.
const DefaultMaxSessionSchedulesPerUser = 32

const (
	scheduleCreateTool = "olivares_schedule_create"
	scheduleListTool   = "olivares_schedule_list"
	scheduleUpdateTool = "olivares_schedule_update"
	scheduleDeleteTool = "olivares_schedule_delete"
	scheduleRunNowTool = "olivares_schedule_run_now"

	sessionSchedulesJobName    = "session-schedules"
	sessionScheduleMinEveryMs  = 60_000
	sessionScheduleMaxEveryMs  = 30 * 24 * 3600 * 1000
	sessionScheduleMaxDuration = 365 * 24 * 3600
	sessionScheduleMaxTitleLen = 200
	sessionScheduleMaxPrompt   = 32 << 10
	sessionScheduleFenceKey    = "session_schedule"
)

type sessionScheduleTriggerSpec struct {
	Type            string `json:"type,omitempty"`
	EveryMs         int64  `json:"every_ms,omitempty"`
	TimeOfDay       string `json:"time_of_day,omitempty"`
	Weekdays        []int  `json:"weekdays,omitempty"`
	RunAt           string `json:"run_at,omitempty"`
	DurationSeconds int64  `json:"duration_seconds,omitempty"`
}

type sessionScheduleCreateArgs struct {
	Title                string                      `json:"title,omitempty"`
	Prompt               string                      `json:"prompt"`
	Schedule             *sessionScheduleTriggerSpec `json:"schedule,omitempty"`
	Type                 string                      `json:"type,omitempty"`
	EveryMs              int64                       `json:"every_ms,omitempty"`
	TimeOfDay            string                      `json:"time_of_day,omitempty"`
	Weekdays             []int                       `json:"weekdays,omitempty"`
	RunAt                string                      `json:"run_at,omitempty"`
	DurationSeconds      int64                       `json:"duration_seconds,omitempty"`
	BindToCurrentSession *bool                       `json:"bind_to_current_session,omitempty"`
	FreshSession         bool                        `json:"fresh_session,omitempty"`
	Enabled              *bool                       `json:"enabled,omitempty"`
	ClientRequestID      string                      `json:"client_request_id,omitempty"`
}

type sessionScheduleListArgs struct {
	ScheduledTaskID    string `json:"scheduled_task_id,omitempty"`
	CurrentSessionOnly bool   `json:"current_session_only,omitempty"`
	All                bool   `json:"all,omitempty"`
}

type sessionScheduleUpdateArgs struct {
	ScheduledTaskID      string                      `json:"scheduled_task_id"`
	Title                *string                     `json:"title,omitempty"`
	Prompt               *string                     `json:"prompt,omitempty"`
	Schedule             *sessionScheduleTriggerSpec `json:"schedule,omitempty"`
	Type                 string                      `json:"type,omitempty"`
	EveryMs              int64                       `json:"every_ms,omitempty"`
	TimeOfDay            string                      `json:"time_of_day,omitempty"`
	Weekdays             []int                       `json:"weekdays,omitempty"`
	RunAt                string                      `json:"run_at,omitempty"`
	DurationSeconds      int64                       `json:"duration_seconds,omitempty"`
	BindToCurrentSession *bool                       `json:"bind_to_current_session,omitempty"`
	FreshSession         *bool                       `json:"fresh_session,omitempty"`
	Enabled              *bool                       `json:"enabled,omitempty"`
}

type sessionScheduleDeleteArgs struct {
	ScheduledTaskID string `json:"scheduled_task_id"`
}

type sessionScheduleRunNowArgs struct {
	ScheduledTaskID string `json:"scheduled_task_id"`
}

type sessionScheduleDTO struct {
	ID                   string                     `json:"id"`
	ScheduledTaskID      string                     `json:"scheduled_task_id"`
	Title                string                     `json:"title,omitempty"`
	Prompt               string                     `json:"prompt"`
	Schedule             sessionScheduleTriggerSpec `json:"schedule"`
	BindToCurrentSession bool                       `json:"bind_to_current_session"`
	FreshSession         bool                       `json:"fresh_session"`
	SessionRun           string                     `json:"session_run,omitempty"`
	Enabled              bool                       `json:"enabled"`
	PauseReason          string                     `json:"pause_reason,omitempty"`
	NextRunAt            string                     `json:"next_run_at,omitempty"`
	LastRunAt            string                     `json:"last_run_at,omitempty"`
	LastRunRef           string                     `json:"last_run_ref,omitempty"`
	RunCount             int64                      `json:"run_count"`
}

// sessionScheduler is the engine side of the session MCP schedule and timer tools.
type sessionScheduler interface {
	schedulesAvailable() bool
	callSchedule(ctx context.Context, w http.ResponseWriter, session, launcher auth.Principal, folderRef string, tenant model.TenantID, tool string, arguments json.RawMessage) error
}

type sessionScopeLauncherResolver interface {
	Resolve(context.Context, string) (auth.Principal, auth.SessionScope, error)
	LauncherForRun(context.Context, auth.Principal) (auth.Principal, error)
}

func (h *sessionMCPHandler) resolveScheduler() sessionScheduler {
	if s, ok := h.configurer.(sessionScheduler); ok && s != nil && s.schedulesAvailable() {
		return s
	}
	return nil
}

// scheduleTools lists the session schedule and timer tools when offered on this session edge.
func (h *sessionMCPHandler) scheduleTools(_ context.Context, _ auth.Principal, _ model.TenantID) []mcpc.Tool {
	if !h.issuedSessionOnly {
		return nil
	}
	if !sessionMCPEditionCovers(SessionOneShotScheduleMinEdition) && !sessionMCPEditionCovers(SessionScheduleMCPMinEdition) {
		return nil
	}
	if _, ok := h.authr.(sessionLauncherAuthenticator); !ok || h.resolveScheduler() == nil {
		return nil
	}
	return []mcpc.Tool{
		sessionTool(scheduleCreateTool, "Create a one-shot timer (once with run_at or duration_seconds) or recurring schedule (interval with every_ms >= 60000, or fixed_time with UTC time_of_day HH:MM and optional weekdays 0..6) under your launcher's exact RBAC ceiling. Bound to this session by default (bind_to_current_session=true) or launches a fresh session in this session's folder.",
			sessionScheduleCreateArgs{}, []string{"prompt"}, false),
		sessionTool(scheduleListTool, "List the schedules and timers that this session and the sessions it started made in this workspace, including next_run_at, enabled state, and run_count. not_listed counts your person's others: all, or the scheduled_task_id of one of them, lists them too once a person approves it.",
			sessionScheduleListArgs{}, nil, true),
		sessionTool(scheduleUpdateTool, "Update an existing session schedule or pause/resume it with enabled=false/true. A change waits for a person's approval when the schedule belongs to a session that this one did not start or that may do more than it, or when it starts sessions in a folder that is not this session's. Pausing waits only for one that this session, or a session it started, did not make.",
			sessionScheduleUpdateArgs{}, []string{"scheduled_task_id"}, false),
		sessionTool(scheduleDeleteTool, "Delete a session schedule or timer by scheduled_task_id. It waits for a person's approval when neither this session nor a session it started made it.",
			sessionScheduleDeleteArgs{}, []string{"scheduled_task_id"}, false),
		sessionTool(scheduleRunNowTool, "Trigger a session schedule immediately under your launcher's live RBAC ceiling and S7 emergency-stop checks. It waits for a person's approval when the schedule belongs to a session that this one did not start or that may do more than it, or when it starts a session in a folder that is not this session's.",
			sessionScheduleRunNowArgs{}, []string{"scheduled_task_id"}, false),
	}
}

// callScheduleTool serves a call to one of the session schedule tools and reports whether it handled name.
func (h *sessionMCPHandler) callScheduleTool(w http.ResponseWriter, r *http.Request, p auth.Principal, tenant model.TenantID, id json.RawMessage, name string, arguments json.RawMessage, bearer string) bool {
	switch name {
	case scheduleCreateTool, scheduleListTool, scheduleUpdateTool, scheduleDeleteTool, scheduleRunNowTool:
	default:
		return false
	}
	if !h.issuedSessionOnly {
		return false
	}
	sched := h.resolveScheduler()
	launcherAuth, ok := h.authr.(sessionLauncherAuthenticator)
	if sched == nil || !ok {
		return false
	}
	launcher, err := launcherAuth.AuthenticateLauncher(r.Context(), bearer)
	if err != nil {
		if errors.Is(err, store.ErrStoreUnavailable) {
			sessionRPCError(w, id, -32001, "Session tools unavailable")
			return true
		}
		w.WriteHeader(http.StatusUnauthorized)
		return true
	}
	folderRef := ""
	if resolver, ok := h.authr.(sessionScopeLauncherResolver); ok {
		if _, scope, rerr := resolver.Resolve(r.Context(), bearer); rerr == nil {
			folderRef = scope.FolderRef
		}
		if lp, lerr := resolver.LauncherForRun(r.Context(), p); lerr == nil {
			launcher = lp
		}
	}
	response := &sessionAPIResponse{header: make(http.Header)}
	if err := sched.callSchedule(r.Context(), response, p, launcher, folderRef, tenant, name, arguments); err != nil {
		sessionRPCError(w, id, -32602, err.Error())
		return true
	}
	writeSessionAPIResult(w, id, response, bearer)
	return true
}

func (e *engine) schedulesAvailable() bool {
	return e != nil && e.store != nil && e.authr != nil && e.authz != nil && e.sessionsMod != nil && e.api != nil
}

func (e *engine) sessionScheduleCap() int {
	if e != nil && e.maxSessionSchedules > 0 {
		return e.maxSessionSchedules
	}
	return DefaultMaxSessionSchedulesPerUser
}

func sessionScheduleRequiredEdition(scheduleType string, bindCurrent, freshSession bool) string {
	if scheduleType == "once" && bindCurrent && !freshSession {
		return SessionOneShotScheduleMinEdition
	}
	return SessionScheduleMCPMinEdition
}

func mergeScheduleTriggerSpec(nested *sessionScheduleTriggerSpec, typ string, everyMs int64, timeOfDay string, weekdays []int, runAt string, durationSec int64) sessionScheduleTriggerSpec {
	out := sessionScheduleTriggerSpec{
		Type:            strings.ToLower(strings.TrimSpace(typ)),
		EveryMs:         everyMs,
		TimeOfDay:       strings.TrimSpace(timeOfDay),
		Weekdays:        slices.Clone(weekdays),
		RunAt:           strings.TrimSpace(runAt),
		DurationSeconds: durationSec,
	}
	if nested != nil {
		if t := strings.ToLower(strings.TrimSpace(nested.Type)); t != "" {
			out.Type = t
		}
		if nested.EveryMs != 0 {
			out.EveryMs = nested.EveryMs
		}
		if strings.TrimSpace(nested.TimeOfDay) != "" {
			out.TimeOfDay = strings.TrimSpace(nested.TimeOfDay)
		}
		if len(nested.Weekdays) > 0 {
			out.Weekdays = slices.Clone(nested.Weekdays)
		}
		if strings.TrimSpace(nested.RunAt) != "" {
			out.RunAt = strings.TrimSpace(nested.RunAt)
		}
		if nested.DurationSeconds != 0 {
			out.DurationSeconds = nested.DurationSeconds
		}
	}
	if out.Type == "" {
		switch {
		case out.DurationSeconds > 0 || out.RunAt != "":
			out.Type = "once"
		case out.EveryMs > 0:
			out.Type = "interval"
		case out.TimeOfDay != "":
			out.Type = "fixed_time"
		}
	}
	return out
}

type validatedSessionScheduleSpec struct {
	scheduleType string
	everyMs      int64
	timeOfDay    string
	weekdaysCSV  string
	weekdays     []int
	runAt        *model.Timestamp
	nextRunAt    *model.Timestamp
}

func parseTimeOfDayHHMM(raw string) (int, int, string, error) {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) != 2 || len(parts[0]) != 2 || len(parts[1]) != 2 {
		return 0, 0, "", errors.New("time_of_day must be UTC HH:MM (00:00..23:59)")
	}
	hh, err1 := strconv.Atoi(parts[0])
	mm, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, 0, "", errors.New("time_of_day must be UTC HH:MM (00:00..23:59)")
	}
	return hh, mm, fmt.Sprintf("%02d:%02d", hh, mm), nil
}

func normalizeWeekdays(days []int) ([]int, string, error) {
	if len(days) == 0 {
		return nil, "", nil
	}
	var clean []int
	for _, d := range days {
		if d < 0 || d > 6 {
			return nil, "", errors.New("weekdays entries must be integers from 0 (Sunday) through 6 (Saturday)")
		}
		if !slices.Contains(clean, d) {
			clean = append(clean, d)
		}
	}
	slices.Sort(clean)
	strs := make([]string, len(clean))
	for i, d := range clean {
		strs[i] = strconv.Itoa(d)
	}
	return clean, strings.Join(strs, ","), nil
}

func parseWeekdaysCSV(csv string) []int {
	if strings.TrimSpace(csv) == "" {
		return nil
	}
	var out []int
	for _, p := range strings.Split(csv, ",") {
		if n, err := strconv.Atoi(strings.TrimSpace(p)); err == nil && n >= 0 && n <= 6 {
			out = append(out, n)
		}
	}
	return out
}

func computeNextFixedTimeUTC(after time.Time, hh, mm int, weekdays []int) time.Time {
	utc := after.UTC()
	base := time.Date(utc.Year(), utc.Month(), utc.Day(), hh, mm, 0, 0, time.UTC)
	for offset := 0; offset < 8; offset++ {
		cand := base.AddDate(0, 0, offset)
		if !cand.After(utc) {
			continue
		}
		if len(weekdays) == 0 || slices.Contains(weekdays, int(cand.Weekday())) {
			return cand
		}
	}
	return base.AddDate(0, 0, 1)
}

func validateSessionScheduleSpec(spec sessionScheduleTriggerSpec, enabled bool, now time.Time) (validatedSessionScheduleSpec, error) {
	switch spec.Type {
	case "once":
		var target time.Time
		switch {
		case spec.DurationSeconds > 0:
			if spec.DurationSeconds > sessionScheduleMaxDuration {
				return validatedSessionScheduleSpec{}, errors.New("duration_seconds exceeds the maximum 365-day horizon")
			}
			target = now.UTC().Add(time.Duration(spec.DurationSeconds) * time.Second)
		case spec.RunAt != "":
			parsed, err := time.Parse(time.RFC3339, spec.RunAt)
			if err != nil {
				parsed, err = time.Parse(time.RFC3339Nano, spec.RunAt)
			}
			if err != nil {
				return validatedSessionScheduleSpec{}, errors.New("run_at must be a valid RFC 3339 timestamp")
			}
			if parsed.Before(now.Add(-5 * time.Second)) {
				return validatedSessionScheduleSpec{}, errors.New("run_at must not be in the past")
			}
			target = parsed.UTC()
		default:
			return validatedSessionScheduleSpec{}, errors.New("once schedule requires run_at or a positive duration_seconds")
		}
		ts := model.NewTimestamp(target)
		var next *model.Timestamp
		if enabled {
			next = &ts
		}
		return validatedSessionScheduleSpec{
			scheduleType: "once",
			runAt:        &ts,
			nextRunAt:    next,
		}, nil

	case "interval":
		if spec.EveryMs < sessionScheduleMinEveryMs {
			return validatedSessionScheduleSpec{}, fmt.Errorf("interval every_ms must be at least %d (1 minute)", sessionScheduleMinEveryMs)
		}
		if spec.EveryMs > sessionScheduleMaxEveryMs {
			return validatedSessionScheduleSpec{}, errors.New("interval every_ms exceeds the maximum 30-day period")
		}
		var next *model.Timestamp
		if enabled {
			ts := model.NewTimestamp(now.UTC().Add(time.Duration(spec.EveryMs) * time.Millisecond))
			next = &ts
		}
		return validatedSessionScheduleSpec{
			scheduleType: "interval",
			everyMs:      spec.EveryMs,
			nextRunAt:    next,
		}, nil

	case "fixed_time":
		hh, mm, canonicalHHMM, err := parseTimeOfDayHHMM(spec.TimeOfDay)
		if err != nil {
			return validatedSessionScheduleSpec{}, err
		}
		days, daysCSV, err := normalizeWeekdays(spec.Weekdays)
		if err != nil {
			return validatedSessionScheduleSpec{}, err
		}
		var next *model.Timestamp
		if enabled {
			ts := model.NewTimestamp(computeNextFixedTimeUTC(now, hh, mm, days))
			next = &ts
		}
		return validatedSessionScheduleSpec{
			scheduleType: "fixed_time",
			timeOfDay:    canonicalHHMM,
			weekdaysCSV:  daysCSV,
			weekdays:     days,
			nextRunAt:    next,
		}, nil

	default:
		return validatedSessionScheduleSpec{}, errors.New("schedule type must be once, interval, or fixed_time")
	}
}

type sessionScheduleRow struct {
	ID           model.ID
	Version      int64
	WorkspaceID  model.ID
	FolderRef    string
	OwnerUserID  model.ID
	OwnerActor   string
	OwnerActorK  string
	SessionRun   string
	BindCurrent  bool
	FreshSession bool
	Title        string
	Prompt       string
	ScheduleType string
	EveryMs      int64
	TimeOfDay    string
	WeekdaysCSV  string
	RunAt        *model.Timestamp
	Enabled      bool
	PauseReason  string
	NextRunAt    *model.Timestamp
	LastRunAt    *model.Timestamp
	LastRunRef   string
	RunCount     int64
	CredID       model.ID
	CredKind     auth.PrincipalKind
	CredVersion  int64
	CredSeal     string
	ClientReqID  string
}

func parseRecordTimestamp(rec model.Record, col string) *model.Timestamp {
	raw := rec.String(col)
	if raw == "" {
		return nil
	}
	ts, err := model.ParseTimestamp(raw)
	if err != nil || ts.IsZero() {
		return nil
	}
	return &ts
}

func sessionScheduleFromRecord(rec model.Record) sessionScheduleRow {
	return sessionScheduleRow{
		ID:           model.ID(rec.String(model.ColID)),
		Version:      rec.Int(model.ColVersion),
		WorkspaceID:  model.ID(rec.String(orchestrationschema.ColSsWorkspaceID)),
		FolderRef:    rec.String(orchestrationschema.ColSsFolderRef),
		OwnerUserID:  model.ID(rec.String(orchestrationschema.ColSsOwnerUserID)),
		OwnerActor:   rec.String(orchestrationschema.ColSsOwnerActor),
		OwnerActorK:  rec.String(orchestrationschema.ColSsOwnerActorK),
		SessionRun:   rec.String(orchestrationschema.ColSsSessionRun),
		BindCurrent:  rec.Bool(orchestrationschema.ColSsBindCurrent),
		FreshSession: rec.Bool(orchestrationschema.ColSsFreshSession),
		Title:        rec.String(orchestrationschema.ColSsTitle),
		Prompt:       rec.String(orchestrationschema.ColSsPrompt),
		ScheduleType: rec.String(orchestrationschema.ColSsScheduleType),
		EveryMs:      rec.Int(orchestrationschema.ColSsEveryMs),
		TimeOfDay:    rec.String(orchestrationschema.ColSsTimeOfDay),
		WeekdaysCSV:  rec.String(orchestrationschema.ColSsWeekdays),
		RunAt:        parseRecordTimestamp(rec, orchestrationschema.ColSsRunAt),
		Enabled:      rec.Bool(orchestrationschema.ColSsEnabled),
		PauseReason:  rec.String(orchestrationschema.ColSsPauseReason),
		NextRunAt:    parseRecordTimestamp(rec, orchestrationschema.ColSsNextRunAt),
		LastRunAt:    parseRecordTimestamp(rec, orchestrationschema.ColSsLastRunAt),
		LastRunRef:   rec.String(orchestrationschema.ColSsLastRunRef),
		RunCount:     rec.Int(orchestrationschema.ColSsRunCount),
		CredID:       model.ID(rec.String(orchestrationschema.ColSsCredID)),
		CredKind:     auth.PrincipalKind(rec.String(orchestrationschema.ColSsCredKind)),
		CredVersion:  rec.Int(orchestrationschema.ColSsCredVersion),
		CredSeal:     rec.String(orchestrationschema.ColSsCredSeal),
		ClientReqID:  rec.String(orchestrationschema.ColSsClientReqID),
	}
}

func (r sessionScheduleRow) toRecord() model.Record {
	rec := model.Record{
		orchestrationschema.ColSsWorkspaceID:  r.WorkspaceID.String(),
		orchestrationschema.ColSsFolderRef:    r.FolderRef,
		orchestrationschema.ColSsOwnerUserID:  r.OwnerUserID.String(),
		orchestrationschema.ColSsOwnerActor:   r.OwnerActor,
		orchestrationschema.ColSsOwnerActorK:  r.OwnerActorK,
		orchestrationschema.ColSsSessionRun:   r.SessionRun,
		orchestrationschema.ColSsBindCurrent:  r.BindCurrent,
		orchestrationschema.ColSsFreshSession: r.FreshSession,
		orchestrationschema.ColSsTitle:        r.Title,
		orchestrationschema.ColSsPrompt:       r.Prompt,
		orchestrationschema.ColSsScheduleType: r.ScheduleType,
		orchestrationschema.ColSsEveryMs:      r.EveryMs,
		orchestrationschema.ColSsTimeOfDay:    nilIfEmptyStr(r.TimeOfDay),
		orchestrationschema.ColSsWeekdays:     nilIfEmptyStr(r.WeekdaysCSV),
		orchestrationschema.ColSsEnabled:      r.Enabled,
		orchestrationschema.ColSsPauseReason:  nilIfEmptyStr(r.PauseReason),
		orchestrationschema.ColSsLastRunRef:   nilIfEmptyStr(r.LastRunRef),
		orchestrationschema.ColSsRunCount:     r.RunCount,
		orchestrationschema.ColSsCredID:       r.CredID.String(),
		orchestrationschema.ColSsCredKind:     string(r.CredKind),
		orchestrationschema.ColSsCredVersion:  r.CredVersion,
		orchestrationschema.ColSsCredSeal:     r.CredSeal,
		orchestrationschema.ColSsClientReqID:  nilIfEmptyStr(r.ClientReqID),
	}
	if !r.ID.IsZero() {
		rec[model.ColID] = r.ID.String()
	}
	if r.Version > 0 {
		rec[model.ColVersion] = r.Version
	}
	if r.RunAt != nil {
		rec[orchestrationschema.ColSsRunAt] = r.RunAt.String()
	} else {
		rec[orchestrationschema.ColSsRunAt] = nil
	}
	if r.NextRunAt != nil {
		rec[orchestrationschema.ColSsNextRunAt] = r.NextRunAt.String()
	} else {
		rec[orchestrationschema.ColSsNextRunAt] = nil
	}
	if r.LastRunAt != nil {
		rec[orchestrationschema.ColSsLastRunAt] = r.LastRunAt.String()
	} else {
		rec[orchestrationschema.ColSsLastRunAt] = nil
	}
	return rec
}

func nilIfEmptyStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (r sessionScheduleRow) queuedCredential() auth.QueuedCredential {
	return auth.QueuedCredential{
		ID:      r.CredID,
		UserID:  r.OwnerUserID,
		Kind:    r.CredKind,
		Version: r.CredVersion,
		Seal:    r.CredSeal,
	}
}

// startsElsewhere reports whether r starts sessions of its own in a folder other than
// folderRef, the calling session's: its maker worked there, not the session that calls.
func (r sessionScheduleRow) startsElsewhere(folderRef string) bool {
	return (!r.BindCurrent || r.FreshSession) && r.FolderRef != folderRef
}

// repeats says when r runs, as a person reads it.
func (r sessionScheduleRow) repeats() string {
	switch r.ScheduleType {
	case "once":
		return "once, at " + rRunAtStr(r.RunAt)
	case "interval":
		return "every " + (time.Duration(r.EveryMs) * time.Millisecond).String()
	}
	days := make([]string, 0, 7)
	for _, d := range parseWeekdaysCSV(r.WeekdaysCSV) {
		days = append(days, time.Weekday(d).String())
	}
	if len(days) == 0 {
		return "every day at " + r.TimeOfDay + " UTC"
	}
	return "every " + strings.Join(days, ", ") + " at " + r.TimeOfDay + " UTC"
}

// facts are what a person reads of the schedule before they approve it.
func (r sessionScheduleRow) facts() string {
	facts := "schedule: " + firstNonEmptyStr(r.Title, r.ID.String()) + "\nruns: " + r.repeats()
	if !r.Enabled {
		facts += " (paused)"
	}
	if r.NextRunAt != nil {
		facts += "\nnext run: " + r.NextRunAt.String()
	}
	if !r.BindCurrent || r.FreshSession {
		facts += "\nstarts: a new session each time"
	} else {
		facts += "\nwakes: the session that made it"
	}
	return facts + "\nprompt: " + r.Prompt
}

// terms are what a person approves of r: all of it but what each of its runs changes.
func (r sessionScheduleRow) terms() sessionScheduleDTO {
	terms := r.dto()
	terms.NextRunAt, terms.LastRunAt, terms.LastRunRef, terms.RunCount = "", "", "", 0
	return terms
}

// readSchedule is the launcher's schedule id in workspace; ok is false when there is none.
func (e *engine) readSchedule(ctx context.Context, tenant model.TenantID, launcher auth.Principal, workspace, id model.ID) (row sessionScheduleRow, ok bool, err error) {
	err = e.store.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(orchestrationschema.SessionScheduleKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		row = sessionScheduleFromRecord(rec)
		ok = row.OwnerUserID == launcher.UserID && row.WorkspaceID == workspace
		return nil
	})
	return row, ok, err
}

// scheduleAct is what a call does with a schedule. stops: it starts nothing, so it is the
// calling session's to do on the schedules of every session it started, whatever these hold.
type scheduleAct struct {
	tool, does string
	stops      bool
}

var (
	scheduleChanges = scheduleAct{tool: scheduleUpdateTool, does: "This session changes a schedule"}
	schedulePauses  = scheduleAct{tool: scheduleUpdateTool, does: "This session pauses a schedule", stops: true}
	scheduleDeletes = scheduleAct{tool: scheduleDeleteTool, does: "This session deletes a schedule", stops: true}
	scheduleRuns    = scheduleAct{tool: scheduleRunNowTool, does: "This session runs a schedule now"}
)

// askSchedule asks the person before a call changes row, stops it or runs it now, when the
// calling session would otherwise choose what runs with another session's rights
// (sessions.AgentSchedule) or in another folder than its own (startsElsewhere), or stop what
// its person had another session do.
func (e *engine) askSchedule(ctx context.Context, session, launcher auth.Principal, folderRef string, tenant model.TenantID, act scheduleAct, row sessionScheduleRow) error {
	var made *sessions.AgentReachApproval
	err := e.sessionsMod.AgentSchedule(ctx, tenant, row.WorkspaceID, session, launcher, row.SessionRun)
	if errors.As(err, &made) && act.stops {
		// One that it started and that holds more than it now is still its own to stop.
		if _, own := e.sessionsMod.AgentSession(ctx, tenant, session, launcher, row.SessionRun, false); own == nil {
			return nil
		}
		return e.askPerson(ctx, session, sessionAsk{
			tool: act.tool, why: act.does + " that another session made. It then no longer runs until someone turns it on or makes it again.",
			facts: redact.Clean(reachFacts(made.Target, "") + "\n" + row.facts()),
		})
	}
	switch {
	case errors.As(err, &made):
		facts := reachFacts(made.Target, "")
		if made.Target.PermissionMode != "" {
			facts += "\npermission mode: " + made.Target.PermissionMode
			if made.ToolMode != "" {
				facts += "\nmode its tool last reported: " + redact.Clean(oneLine(made.ToolMode))
			}
		}
		return e.askPerson(ctx, session, sessionAsk{
			tool: act.tool, why: act.does + " that another session made. Its prompt runs with the rights of that session, not of this one.",
			facts: facts + "\n" + row.facts(),
		})
	case err != nil:
		return err
	case act.stops || !row.startsElsewhere(folderRef):
		return nil
	}
	folder, err := e.sessionsMod.ReadRunWorkspacePath(ctx, tenant, row.WorkspaceID, row.SessionRun)
	if err != nil {
		folder = row.FolderRef
	}
	return e.askPerson(ctx, session, sessionAsk{
		tool: act.tool, why: act.does + " that starts sessions in a folder that is not its own.", facts: "folder: " + folder + "\n" + row.facts(),
	})
}

// ownSchedules answers, for the run_ref of the session that made a schedule, whether the
// calling session reads it as its own: it made the schedule, or it started the one that did.
func (e *engine) ownSchedules(ctx context.Context, tenant model.TenantID, session, launcher auth.Principal) func(maker string) (bool, error) {
	known := map[string]bool{session.SessionRunRef: true}
	return func(maker string) (bool, error) {
		if own, ok := known[maker]; ok {
			return own, nil
		}
		_, err := e.sessionsMod.AgentSession(ctx, tenant, session, launcher, maker, false)
		if status, _ := sessions.AgentStatusCode(err); err != nil && status != http.StatusForbidden && status != http.StatusNotFound {
			return false, err
		}
		known[maker] = err == nil
		return err == nil, nil
	}
}

// askSchedules asks the person before the calling session reads schedules that neither it nor a
// session it started made: their prompts are what the person had other sessions do.
func (e *engine) askSchedules(ctx context.Context, session, launcher auth.Principal, tenant model.TenantID, others []sessionScheduleRow) error {
	const atMost = 20
	facts := fmt.Sprintf("schedules of other sessions: %d", len(others))
	for i, row := range others {
		if i == atMost {
			facts += fmt.Sprintf("\nand %d more", len(others)-atMost)
			break
		}
		facts += "\nschedule: " + oneLineCut(firstNonEmptyStr(row.Title, row.ID.String()), 80)
	}
	return e.askPerson(ctx, session, sessionAsk{
		tool: scheduleListTool, covers: "read schedules", facts: facts,
		why: "This session reads schedules of yours that neither it nor a session it started made: their prompts, when they run and the sessions they ran in. Approved for the session, it may read all your schedules in this workspace until it stops.",
		recheck: func(ctx context.Context) error {
			_, err := e.sessionsMod.AgentSession(ctx, tenant, session, launcher, session.SessionRunRef, false)
			return err
		},
	})
}

// writeScheduleChanged answers a call whose schedule is no longer the one its person read.
func writeScheduleChanged(w http.ResponseWriter) {
	writePRWatchJSON(w, http.StatusConflict, map[string]any{
		"error": map[string]string{"code": "conflict", "message": "The schedule changed in the meantime; read it and call again."},
	})
}

// writeAskRefusal answers why a call that waited for a person does not go on.
func writeAskRefusal(w http.ResponseWriter, err error) {
	status, message := sessions.AgentStatusCode(err)
	code := agentErrorCode(status)
	if status == http.StatusUnauthorized {
		status, code = http.StatusForbidden, "session_turn_ended"
	}
	writePRWatchJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

func (r sessionScheduleRow) dto() sessionScheduleDTO {
	spec := sessionScheduleTriggerSpec{
		Type:      r.ScheduleType,
		EveryMs:   r.EveryMs,
		TimeOfDay: r.TimeOfDay,
		Weekdays:  parseWeekdaysCSV(r.WeekdaysCSV),
	}
	if r.RunAt != nil {
		spec.RunAt = r.RunAt.String()
	}
	dto := sessionScheduleDTO{
		ID:                   r.ID.String(),
		ScheduledTaskID:      r.ID.String(),
		Title:                r.Title,
		Prompt:               r.Prompt,
		Schedule:             spec,
		BindToCurrentSession: r.BindCurrent,
		FreshSession:         r.FreshSession,
		SessionRun:           r.SessionRun,
		Enabled:              r.Enabled,
		PauseReason:          r.PauseReason,
		LastRunRef:           r.LastRunRef,
		RunCount:             r.RunCount,
	}
	if r.NextRunAt != nil {
		dto.NextRunAt = r.NextRunAt.String()
	}
	if r.LastRunAt != nil {
		dto.LastRunAt = r.LastRunAt.String()
	}
	return dto
}

func acquireSessionScheduleFence(ctx context.Context, sc store.Scope) error {
	fenceRepo, err := sc.Ext(orchestrationschema.AdmissionFenceKind)
	if err != nil {
		return err
	}
	rows, _, err := fenceRepo.List(ctx, model.Query{
		Filters: []model.Filter{{Column: orchestrationschema.ColFenceKey, Op: model.OpEq, Value: sessionScheduleFenceKey}},
		Limit:   1,
	})
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		_, err = fenceRepo.Create(ctx, model.Record{orchestrationschema.ColFenceKey: sessionScheduleFenceKey})
		return err
	}
	rec := rows[0]
	rec[orchestrationschema.ColFenceKey] = sessionScheduleFenceKey
	_, err = fenceRepo.Update(ctx, rec)
	return err
}

func listAllSessionScheduleRecords(ctx context.Context, repo store.GenericRepo, filters ...model.Filter) ([]model.Record, error) {
	var all []model.Record
	cursor := ""
	for {
		batch, page, err := repo.List(ctx, model.Query{Filters: filters, Limit: 200, Cursor: cursor})
		if err != nil {
			return nil, err
		}
		all = append(all, batch...)
		if !page.HasMore || page.Cursor == "" || page.Cursor == cursor {
			return all, nil
		}
		cursor = page.Cursor
	}
}

func scheduleEditionDisplayName(minEdition string) string {
	switch minEdition {
	case license.EditionEngineer:
		return "Engineer"
	case license.EditionBusiness:
		return "Business"
	case license.EditionEnterprise:
		return "Enterprise"
	default:
		return minEdition
	}
}

func scheduleEditionRefusalBody(minEdition string) map[string]any {
	return api.EditionRequiredBody(
		minEdition,
		fmt.Sprintf("This session schedule requires Olivares AI %s.", scheduleEditionDisplayName(minEdition)),
		"channels",
	)
}

func writeScheduleEditionRefusal(w http.ResponseWriter, minEdition string) {
	writePRWatchJSON(w, http.StatusForbidden, scheduleEditionRefusalBody(minEdition))
}

func writeScheduleRulesUnavailable(w http.ResponseWriter) {
	writePRWatchJSON(w, http.StatusServiceUnavailable, map[string]any{
		"error": map[string]string{"code": "schedule_rules_unavailable", "message": "The organization's rules for schedules could not be read."},
	})
}

func validateScheduleText(title, prompt string) (string, string, error) {
	cleanTitle := strings.TrimSpace(title)
	if len([]rune(cleanTitle)) > sessionScheduleMaxTitleLen {
		return "", "", fmt.Errorf("title must be at most %d characters", sessionScheduleMaxTitleLen)
	}
	if cleanTitle != "" {
		if err := singleLine("title", cleanTitle); err != nil {
			return "", "", err
		}
	}
	cleanPrompt := strings.TrimSpace(prompt)
	if cleanPrompt == "" {
		return "", "", errors.New("prompt must not be empty")
	}
	if len(cleanPrompt) > sessionScheduleMaxPrompt {
		return "", "", fmt.Errorf("prompt must be at most %d bytes", sessionScheduleMaxPrompt)
	}
	return cleanTitle, cleanPrompt, nil
}

func (e *engine) callSchedule(ctx context.Context, w http.ResponseWriter, session, launcher auth.Principal, folderRef string, tenant model.TenantID, tool string, raw json.RawMessage) error {
	if !e.schedulesAvailable() {
		return errors.New("Session schedules are unavailable on this node") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
	}
	workspace, confined := session.ConfinedWorkspaceIn(tenant)
	if !confined || workspace.IsZero() || session.SessionRunRef == "" || launcher.UserID.IsZero() {
		return errors.New("This session has no confined workspace or accountable launcher") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
	}
	callCtx, endCall, err := e.beginSessionMCPCall(ctx, session)
	if err != nil {
		writePRWatchJSON(w, http.StatusForbidden, map[string]any{
			"error": map[string]string{"code": "session_turn_ended", "message": "The session turn has ended"},
		})
		return nil
	}
	defer endCall()

	now := time.Now().UTC()
	switch tool {
	case scheduleCreateTool:
		var a sessionScheduleCreateArgs
		if err := decodeStrictMCPArgs(raw, &a); err != nil {
			return err
		}
		cleanTitle, cleanPrompt, err := validateScheduleText(a.Title, a.Prompt)
		if err != nil {
			return err
		}
		bindCurrent := true
		if a.BindToCurrentSession != nil {
			bindCurrent = *a.BindToCurrentSession
		}
		if a.FreshSession {
			bindCurrent = false
		}
		enabled := true
		if a.Enabled != nil {
			enabled = *a.Enabled
		}
		merged := mergeScheduleTriggerSpec(a.Schedule, a.Type, a.EveryMs, a.TimeOfDay, a.Weekdays, a.RunAt, a.DurationSeconds)
		validated, err := validateSessionScheduleSpec(merged, enabled, now)
		if err != nil {
			return err
		}
		minEd := sessionScheduleRequiredEdition(validated.scheduleType, bindCurrent, a.FreshSession)
		if !sessionMCPEditionCovers(minEd) {
			writeScheduleEditionRefusal(w, minEd)
			return nil
		}
		qc, ok := auth.QueuedCredentialFrom(launcher)
		if !ok {
			writePRWatchJSON(w, http.StatusForbidden, map[string]any{
				"error": map[string]string{"code": "launcher_credential_unavailable", "message": "Launcher credential cannot authorize background schedules."},
			})
			return nil
		}
		boundQC, err := e.authr.BindQueuedCredential(callCtx, qc)
		if err != nil {
			writePRWatchJSON(w, http.StatusForbidden, map[string]any{
				"error": map[string]string{"code": "launcher_credential_unavailable", "message": "Launcher credential is no longer valid."},
			})
			return nil
		}
		if _, err := authorizeQueuedSessionLaunch(callCtx, e.authr, e.authz, tenant, boundQC, session.SessionRunRef, workspace); err != nil {
			writePRWatchJSON(w, http.StatusForbidden, map[string]any{
				"error": map[string]string{"code": "forbidden", "message": "Launcher is not authorized to schedule session work in this workspace."},
			})
			return nil
		}

		clientReqID := strings.TrimSpace(a.ClientRequestID)
		capPerUser := e.sessionScheduleCap()
		row := sessionScheduleRow{
			WorkspaceID:  workspace,
			FolderRef:    folderRef,
			OwnerUserID:  launcher.UserID,
			OwnerActor:   launcher.Actor(),
			OwnerActorK:  launcher.ActorKind(),
			SessionRun:   session.SessionRunRef,
			BindCurrent:  bindCurrent,
			FreshSession: a.FreshSession,
			Title:        cleanTitle,
			Prompt:       cleanPrompt,
			ScheduleType: validated.scheduleType,
			EveryMs:      validated.everyMs,
			TimeOfDay:    validated.timeOfDay,
			WeekdaysCSV:  validated.weekdaysCSV,
			RunAt:        validated.runAt,
			Enabled:      enabled,
			NextRunAt:    validated.nextRunAt,
			CredID:       boundQC.ID,
			CredKind:     boundQC.Kind,
			CredVersion:  boundQC.Version,
			CredSeal:     boundQC.Seal,
			ClientReqID:  clientReqID,
		}
		var ruling sessions.ScheduleRuling
		if row.recurring() {
			ruling, err = e.agentScheduleRuling(callCtx, tenant, launcher.UserID, workspace)
			if err == nil {
				err = agentScheduleKept(ruling, row, row.Enabled)
			}
			if err != nil {
				if !e.writeAgentScheduleRefusal(callCtx, w, tenant, launcher, "", "create", err) {
					e.log.Warn("session-schedules: the rules for schedules cannot be read", "tenant", tenant.String(), "err", err)
					writeScheduleRulesUnavailable(w)
				}
				return nil
			}
		}
		var created sessionScheduleRow
		var capExceeded bool
		err = e.store.Mutate(callCtx, tenant, func(sc store.Scope) error {
			if ferr := acquireSessionScheduleFence(callCtx, sc); ferr != nil {
				return ferr
			}
			repo, rerr := sc.Ext(orchestrationschema.SessionScheduleKind)
			if rerr != nil {
				return rerr
			}
			existing, lerr := listAllSessionScheduleRecords(callCtx, repo,
				model.Filter{Column: orchestrationschema.ColSsOwnerUserID, Op: model.OpEq, Value: launcher.UserID.String()})
			if lerr != nil {
				return lerr
			}
			activeCount := 0
			for _, rec := range existing {
				row := sessionScheduleFromRecord(rec)
				if clientReqID != "" && row.ClientReqID == clientReqID && row.WorkspaceID == workspace && row.SessionRun == session.SessionRunRef {
					created = row
					return nil
				}
				if row.Enabled {
					activeCount++
				}
			}
			if enabled && activeCount >= capPerUser {
				capExceeded = true
				return nil
			}
			if ruling != nil && row.Enabled {
				if rerr := ruling.Room(callCtx, sc, row.asSchedule(), false); rerr != nil {
					return rerr
				}
			}
			saved, cerr := repo.Create(callCtx, row.toRecord())
			if cerr != nil {
				return cerr
			}
			created = sessionScheduleFromRecord(saved)
			_, aerr := sc.Audit().Append(callCtx, model.AuditDraft{
				Actor:      launcher.Actor(),
				ActorKind:  launcher.ActorKind(),
				Action:     "orchestration.session_schedule.created",
				TargetKind: orchestrationschema.SessionScheduleKind,
				TargetID:   created.ID,
				Meta: map[string]any{
					"workspace_id":            workspace.String(),
					"schedule_type":           created.ScheduleType,
					"bind_to_current_session": created.BindCurrent,
					"fresh_session":           created.FreshSession,
					"session_run":             created.SessionRun,
					"enabled":                 created.Enabled,
					"next_run_at":             created.dto().NextRunAt,
				},
			})
			return aerr
		})
		if e.writeAgentScheduleRefusal(callCtx, w, tenant, launcher, "", "create", err) {
			return nil
		}
		if err != nil {
			writePRWatchJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error": map[string]string{"code": "schedule_store_unavailable", "message": "Could not persist session schedule."},
			})
			return nil
		}
		if capExceeded {
			writePRWatchJSON(w, http.StatusConflict, map[string]any{
				"error": map[string]string{
					"code":    "schedule_limit_exceeded",
					"message": fmt.Sprintf("Per-account active session schedule limit (%d) reached; delete or pause an existing schedule first.", capPerUser),
				},
			})
			return nil
		}
		writePRWatchJSON(w, http.StatusCreated, created.dto())
		return nil

	case scheduleListTool:
		var a sessionScheduleListArgs
		if err := decodeStrictMCPArgs(raw, &a); err != nil {
			return err
		}
		var filterID model.ID
		if strings.TrimSpace(a.ScheduledTaskID) != "" {
			parsed, perr := model.ParseID(strings.TrimSpace(a.ScheduledTaskID))
			if perr != nil || parsed.IsZero() {
				return errors.New("scheduled_task_id is not a valid schedule id")
			}
			filterID = parsed
		}
		var rows []sessionScheduleRow
		err = e.store.View(callCtx, tenant, func(sc store.Scope) error {
			repo, rerr := sc.Ext(orchestrationschema.SessionScheduleKind)
			if rerr != nil {
				return rerr
			}
			filters := []model.Filter{
				{Column: orchestrationschema.ColSsOwnerUserID, Op: model.OpEq, Value: launcher.UserID.String()},
				{Column: orchestrationschema.ColSsWorkspaceID, Op: model.OpEq, Value: workspace.String()},
			}
			if a.CurrentSessionOnly {
				filters = append(filters, model.Filter{Column: orchestrationschema.ColSsSessionRun, Op: model.OpEq, Value: session.SessionRunRef})
			}
			recs, lerr := listAllSessionScheduleRecords(callCtx, repo, filters...)
			if lerr != nil {
				return lerr
			}
			for _, rec := range recs {
				row := sessionScheduleFromRecord(rec)
				if !filterID.IsZero() && row.ID != filterID {
					continue
				}
				rows = append(rows, row)
			}
			return nil
		})
		if err != nil {
			writePRWatchJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error": map[string]string{"code": "schedule_store_unavailable", "message": "Could not read session schedules."},
			})
			return nil
		}
		own := e.ownSchedules(callCtx, tenant, session, launcher)
		var others []sessionScheduleRow
		listed := make([]sessionScheduleDTO, 0, len(rows))
		for _, row := range rows {
			mine, oerr := own(row.SessionRun)
			if oerr != nil {
				writeAskRefusal(w, oerr)
				return nil
			}
			if !mine {
				others = append(others, row)
				if !a.All && filterID.IsZero() {
					continue
				}
			}
			listed = append(listed, row.dto())
		}
		answer := map[string]any{"items": listed}
		if len(others) > 0 {
			if !a.All && filterID.IsZero() {
				answer["not_listed"] = len(others)
			} else if aerr := e.askSchedules(callCtx, session, launcher, tenant, others); aerr != nil {
				writeAskRefusal(w, aerr)
				return nil
			}
		}
		writePRWatchJSON(w, http.StatusOK, answer)
		return nil

	case scheduleUpdateTool:
		var a sessionScheduleUpdateArgs
		if err := decodeStrictMCPArgs(raw, &a); err != nil {
			return err
		}
		schedID, perr := model.ParseID(strings.TrimSpace(a.ScheduledTaskID))
		if perr != nil || schedID.IsZero() {
			return errors.New("scheduled_task_id is not a valid schedule id")
		}
		qc, ok := auth.QueuedCredentialFrom(launcher)
		if !ok {
			writePRWatchJSON(w, http.StatusForbidden, map[string]any{
				"error": map[string]string{"code": "launcher_credential_unavailable", "message": "Launcher credential cannot authorize schedules."},
			})
			return nil
		}
		boundQC, err := e.authr.BindQueuedCredential(callCtx, qc)
		if err != nil {
			writePRWatchJSON(w, http.StatusForbidden, map[string]any{
				"error": map[string]string{"code": "launcher_credential_unavailable", "message": "Launcher credential is no longer valid."},
			})
			return nil
		}

		triggerChanged := a.Schedule != nil || strings.TrimSpace(a.Type) != "" || a.EveryMs != 0 || strings.TrimSpace(a.TimeOfDay) != "" || len(a.Weekdays) > 0 || strings.TrimSpace(a.RunAt) != "" || a.DurationSeconds != 0
		edited := triggerChanged || a.BindToCurrentSession != nil || a.FreshSession != nil || a.Prompt != nil || a.Title != nil

		capPerUser := e.sessionScheduleCap()
		// Read before the transaction, which holds the store; they matter only to a recurring
		// schedule, so pausing one or changing a timer never waits on them.
		ruling, rulingErr := e.agentScheduleRuling(callCtx, tenant, launcher.UserID, workspace)
		var updated sessionScheduleRow
		var refusalStatus int
		var refusalBody map[string]any
		var clientErr error
		// waiting is the schedule as the change leaves it, while a person may have to approve it
		// (askSchedule); approved is the one they did, or that needs nobody.
		var waiting, approved *sessionScheduleRow
		act := scheduleChanges

		change := func(sc store.Scope) error {
			waiting = nil
			if ferr := acquireSessionScheduleFence(callCtx, sc); ferr != nil {
				return ferr
			}
			repo, rerr := sc.Ext(orchestrationschema.SessionScheduleKind)
			if rerr != nil {
				return rerr
			}
			rec, gerr := repo.Get(callCtx, schedID)
			if errors.Is(gerr, store.ErrNotFound) {
				refusalStatus = http.StatusNotFound
				refusalBody = map[string]any{"error": map[string]string{"code": "not_found", "message": "Scheduled task not found."}}
				return nil
			}
			if gerr != nil {
				return gerr
			}
			row := sessionScheduleFromRecord(rec)
			if row.OwnerUserID != launcher.UserID || row.WorkspaceID != workspace {
				refusalStatus = http.StatusNotFound
				refusalBody = map[string]any{"error": map[string]string{"code": "not_found", "message": "Scheduled task not found."}}
				return nil
			}

			wasEnabled, wasRecurring := row.Enabled, row.recurring()
			if a.Enabled != nil {
				row.Enabled = *a.Enabled
				if row.Enabled {
					row.PauseReason = ""
				}
			}
			if a.BindToCurrentSession != nil {
				row.BindCurrent = *a.BindToCurrentSession
			}
			if a.FreshSession != nil {
				row.FreshSession = *a.FreshSession
				if row.FreshSession {
					row.BindCurrent = false
				}
			}
			newTitle := row.Title
			if a.Title != nil {
				newTitle = *a.Title
			}
			newPrompt := row.Prompt
			if a.Prompt != nil {
				newPrompt = *a.Prompt
			}
			cleanTitle, cleanPrompt, verr := validateScheduleText(newTitle, newPrompt)
			if verr != nil {
				clientErr = verr
				return nil
			}
			row.Title = cleanTitle
			row.Prompt = cleanPrompt

			if triggerChanged || (!wasEnabled && row.Enabled) {
				baseSpec := sessionScheduleTriggerSpec{
					Type:      row.ScheduleType,
					EveryMs:   row.EveryMs,
					TimeOfDay: row.TimeOfDay,
					Weekdays:  parseWeekdaysCSV(row.WeekdaysCSV),
				}
				if row.RunAt != nil {
					baseSpec.RunAt = rRunAtStr(row.RunAt)
				}
				if a.Schedule != nil {
					baseSpec = mergeScheduleTriggerSpec(a.Schedule, baseSpec.Type, baseSpec.EveryMs, baseSpec.TimeOfDay, baseSpec.Weekdays, baseSpec.RunAt, 0)
				} else {
					baseSpec = mergeScheduleTriggerSpec(nil, schedFirstNonEmpty(a.Type, baseSpec.Type), nonZeroOr(a.EveryMs, baseSpec.EveryMs), schedFirstNonEmpty(a.TimeOfDay, baseSpec.TimeOfDay), nonEmptySliceOr(a.Weekdays, baseSpec.Weekdays), schedFirstNonEmpty(a.RunAt, baseSpec.RunAt), a.DurationSeconds)
				}
				val, sverr := validateSessionScheduleSpec(baseSpec, row.Enabled, now)
				if sverr != nil {
					clientErr = sverr
					return nil
				}
				row.ScheduleType = val.scheduleType
				row.EveryMs = val.everyMs
				row.TimeOfDay = val.timeOfDay
				row.WeekdaysCSV = val.weekdaysCSV
				row.RunAt = val.runAt
				row.NextRunAt = val.nextRunAt
			} else if !row.Enabled {
				row.NextRunAt = nil
			}

			// Pausing (enabled=false with no other field modified) is always permitted under
			// Reads-below; active or modified schedules (including title
			// edits on paused recurring schedules) check edition.
			if row.Enabled || edited {
				minEd := sessionScheduleRequiredEdition(row.ScheduleType, row.BindCurrent, row.FreshSession)
				if !sessionMCPEditionCovers(minEd) {
					refusalStatus = http.StatusForbidden
					refusalBody = scheduleEditionRefusalBody(minEd)
					return nil
				}
			}

			if row.recurring() && (row.Enabled || triggerChanged) {
				if rulingErr != nil {
					return rulingErr
				}
				if kerr := agentScheduleKept(ruling, row, row.Enabled); kerr != nil {
					return kerr
				}
				if ruling != nil && row.Enabled && (!wasEnabled || !wasRecurring) {
					if rerr := ruling.Room(callCtx, sc, row.asSchedule(), false); rerr != nil {
						return rerr
					}
				}
			}

			if !wasEnabled && row.Enabled {
				existing, lerr := listAllSessionScheduleRecords(callCtx, repo,
					model.Filter{Column: orchestrationschema.ColSsOwnerUserID, Op: model.OpEq, Value: launcher.UserID.String()})
				if lerr != nil {
					return lerr
				}
				activeCount := 0
				for _, er := range existing {
					erRow := sessionScheduleFromRecord(er)
					if erRow.ID != row.ID && erRow.Enabled {
						activeCount++
					}
				}
				if activeCount >= capPerUser {
					refusalStatus = http.StatusConflict
					refusalBody = map[string]any{
						"error": map[string]string{
							"code":    "schedule_limit_exceeded",
							"message": fmt.Sprintf("Per-account active session schedule limit (%d) reached.", capPerUser),
						},
					}
					return nil
				}
			}

			// What it changes, and the pause of a schedule another session made, may be the
			// person's to approve. Pausing its own asks nobody: that starts nothing.
			act = scheduleChanges
			if !row.Enabled && !edited {
				act = schedulePauses
			}
			if (row.SessionRun != session.SessionRunRef || !act.stops && row.startsElsewhere(folderRef)) &&
				(approved == nil || !reflect.DeepEqual(approved.terms(), row.terms())) {
				waiting = &row
				return nil
			}

			row.CredID = boundQC.ID
			row.CredKind = boundQC.Kind
			row.CredVersion = boundQC.Version
			row.CredSeal = boundQC.Seal

			saved, uerr := repo.Update(callCtx, row.toRecord())
			if uerr != nil {
				return uerr
			}
			updated = sessionScheduleFromRecord(saved)
			_, aerr := sc.Audit().Append(callCtx, model.AuditDraft{
				Actor:      launcher.Actor(),
				ActorKind:  launcher.ActorKind(),
				Action:     "orchestration.session_schedule.updated",
				TargetKind: orchestrationschema.SessionScheduleKind,
				TargetID:   updated.ID,
				Meta: map[string]any{
					"workspace_id":  workspace.String(),
					"schedule_type": updated.ScheduleType,
					"enabled":       updated.Enabled,
					"next_run_at":   updated.dto().NextRunAt,
				},
			})
			return aerr
		}
		err = e.store.Mutate(callCtx, tenant, change)
		if err == nil && waiting != nil {
			if aerr := e.askSchedule(callCtx, session, launcher, folderRef, tenant, act, *waiting); aerr != nil {
				writeAskRefusal(w, aerr)
				return nil
			}
			approved = waiting
			if err = e.store.Mutate(callCtx, tenant, change); err == nil && waiting != nil {
				writeScheduleChanged(w)
				return nil
			}
		}
		if clientErr != nil {
			return clientErr
		}
		if e.writeAgentScheduleRefusal(callCtx, w, tenant, launcher, schedID, "update", err) {
			return nil
		}
		if refusalStatus != 0 {
			writePRWatchJSON(w, refusalStatus, refusalBody)
			return nil
		}
		if err != nil {
			writePRWatchJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error": map[string]string{"code": "schedule_store_unavailable", "message": "Could not update session schedule."},
			})
			return nil
		}
		writePRWatchJSON(w, http.StatusOK, updated.dto())
		return nil

	case scheduleDeleteTool:
		var a sessionScheduleDeleteArgs
		if err := decodeStrictMCPArgs(raw, &a); err != nil {
			return err
		}
		schedID, perr := model.ParseID(strings.TrimSpace(a.ScheduledTaskID))
		if perr != nil || schedID.IsZero() {
			return errors.New("scheduled_task_id is not a valid schedule id")
		}
		asked, found, err := e.readSchedule(callCtx, tenant, launcher, workspace, schedID)
		if err == nil && found {
			if aerr := e.askSchedule(callCtx, session, launcher, folderRef, tenant, scheduleDeletes, asked); aerr != nil {
				writeAskRefusal(w, aerr)
				return nil
			}
		}
		deleted, changed := false, false
		if err == nil && found {
			err = e.store.Mutate(callCtx, tenant, func(sc store.Scope) error {
				repo, rerr := sc.Ext(orchestrationschema.SessionScheduleKind)
				if rerr != nil {
					return rerr
				}
				rec, gerr := repo.Get(callCtx, schedID)
				if errors.Is(gerr, store.ErrNotFound) {
					return nil
				}
				if gerr != nil {
					return gerr
				}
				row := sessionScheduleFromRecord(rec)
				if !reflect.DeepEqual(row.terms(), asked.terms()) {
					changed = true
					return nil
				}
				if derr := repo.Delete(callCtx, row.ID); derr != nil {
					return derr
				}
				deleted = true
				_, aerr := sc.Audit().Append(callCtx, model.AuditDraft{
					Actor:      launcher.Actor(),
					ActorKind:  launcher.ActorKind(),
					Action:     "orchestration.session_schedule.deleted",
					TargetKind: orchestrationschema.SessionScheduleKind,
					TargetID:   row.ID,
					Meta: map[string]any{
						"workspace_id":  workspace.String(),
						"schedule_type": row.ScheduleType,
						"session_run":   row.SessionRun,
					},
				})
				return aerr
			})
		}
		if err != nil {
			writePRWatchJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error": map[string]string{"code": "schedule_store_unavailable", "message": "Could not delete session schedule."},
			})
			return nil
		}
		if changed {
			writeScheduleChanged(w)
			return nil
		}
		if !deleted {
			writePRWatchJSON(w, http.StatusNotFound, map[string]any{
				"error": map[string]string{"code": "not_found", "message": "Scheduled task not found."},
			})
			return nil
		}
		writePRWatchJSON(w, http.StatusOK, map[string]any{"deleted": true, "scheduled_task_id": schedID.String()})
		return nil

	case scheduleRunNowTool:
		var a sessionScheduleRunNowArgs
		if err := decodeStrictMCPArgs(raw, &a); err != nil {
			return err
		}
		schedID, perr := model.ParseID(strings.TrimSpace(a.ScheduledTaskID))
		if perr != nil || schedID.IsZero() {
			return errors.New("scheduled_task_id is not a valid schedule id")
		}
		row, found, err := e.readSchedule(callCtx, tenant, launcher, workspace, schedID)
		if err != nil {
			writePRWatchJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error": map[string]string{"code": "schedule_store_unavailable", "message": "Could not read session schedule."},
			})
			return nil
		}
		if !found {
			writePRWatchJSON(w, http.StatusNotFound, map[string]any{
				"error": map[string]string{"code": "not_found", "message": "Scheduled task not found."},
			})
			return nil
		}
		minEd := sessionScheduleRequiredEdition(row.ScheduleType, row.BindCurrent, row.FreshSession)
		if !sessionMCPEditionCovers(minEd) {
			writeScheduleEditionRefusal(w, minEd)
			return nil
		}
		if aerr := e.askSchedule(callCtx, session, launcher, folderRef, tenant, scheduleRuns, row); aerr != nil {
			writeAskRefusal(w, aerr)
			return nil
		}
		// The person approved the schedule they read, which may have changed or gone while they did.
		read := row.terms()
		row, found, err = e.readSchedule(callCtx, tenant, launcher, workspace, schedID)
		if err != nil {
			writePRWatchJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error": map[string]string{"code": "schedule_store_unavailable", "message": "Could not read session schedule."},
			})
			return nil
		}
		if !found || !reflect.DeepEqual(row.terms(), read) {
			writeScheduleChanged(w)
			return nil
		}
		now = time.Now().UTC()
		stopped, serr := e.isSessionEmergencyStopped(callCtx, tenant, row.SessionRun)
		if serr != nil || stopped {
			writePRWatchJSON(w, http.StatusConflict, map[string]any{
				"error": map[string]string{"code": "emergency_stop_active", "message": "Session schedule execution is paused while emergency stop is active."},
			})
			return nil
		}
		runRef, ferr := e.fireSessionScheduleRow(callCtx, tenant, row, now, true)
		if e.writeAgentScheduleRefusal(callCtx, w, tenant, launcher, row.ID, "fire", ferr) {
			return nil
		}
		if ferr != nil {
			writePRWatchJSON(w, http.StatusConflict, map[string]any{
				"error": map[string]string{"code": "schedule_fire_failed", "message": ferr.Error()},
			})
			return nil
		}
		writePRWatchJSON(w, http.StatusOK, map[string]any{
			"started":           true,
			"scheduled_task_id": row.ID.String(),
			"run_ref":           runRef,
		})
		return nil
	}
	return errors.New("Unknown session schedule tool") //nolint:revive,staticcheck // error-strings, ST1005: a sentence shown to the user as written
}

func rRunAtStr(ts *model.Timestamp) string {
	if ts == nil {
		return ""
	}
	return ts.String()
}

func schedFirstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return strings.TrimSpace(a)
	}
	return b
}

func nonZeroOr(a, b int64) int64 {
	if a != 0 {
		return a
	}
	return b
}

func nonEmptySliceOr(a, b []int) []int {
	if len(a) > 0 {
		return a
	}
	return b
}

const sessionScheduleConflictRetries = 5

func (e *engine) mutateScheduleWithRetry(ctx context.Context, tenant model.TenantID, fn func(sc store.Scope) error) error {
	var err error
	for attempt := 0; attempt < sessionScheduleConflictRetries; attempt++ {
		err = e.store.Mutate(ctx, tenant, fn)
		if err == nil || !errors.Is(err, store.ErrConflict) {
			return err
		}
	}
	return err
}

func advanceScheduleNextRun(row *sessionScheduleRow, firedAt time.Time, manual bool) {
	if manual && !row.Enabled {
		return
	}
	switch row.ScheduleType {
	case "once":
		if !manual {
			row.Enabled = false
			row.NextRunAt = nil
		}
	case "interval":
		if row.Enabled && row.EveryMs >= sessionScheduleMinEveryMs {
			next := model.NewTimestamp(firedAt.UTC().Add(time.Duration(row.EveryMs) * time.Millisecond))
			row.NextRunAt = &next
		}
	case "fixed_time":
		if row.Enabled {
			hh, mm, _, err := parseTimeOfDayHHMM(row.TimeOfDay)
			if err == nil {
				next := model.NewTimestamp(computeNextFixedTimeUTC(firedAt, hh, mm, parseWeekdaysCSV(row.WeekdaysCSV)))
				row.NextRunAt = &next
			}
		}
	}
}

func advanceScheduleAfterFire(row *sessionScheduleRow, firedAt time.Time, runRef string, manual bool) {
	ts := model.NewTimestamp(firedAt.UTC())
	row.LastRunAt = &ts
	row.LastRunRef = runRef
	row.RunCount++
	row.PauseReason = ""
	advanceScheduleNextRun(row, firedAt, manual)
}

func formatScheduledTurnMessage(row sessionScheduleRow, firedAt time.Time) string {
	header := fmt.Sprintf("<scheduled_session_turn schedule_id=%q type=%q fired_at=%q>", row.ID.String(), row.ScheduleType, firedAt.UTC().Format(time.RFC3339))
	return header + "\n" + row.Prompt + "\n</scheduled_session_turn>"
}

func (e *engine) boundScheduleRunExists(ctx context.Context, tenant model.TenantID, row sessionScheduleRow) (bool, error) {
	if e.sessionDeliveryOverride != nil {
		return true, nil
	}
	if e.sessionsMod == nil || row.SessionRun == "" {
		return false, nil
	}
	_, err := e.sessionsMod.ReadRunLaunch(ctx, tenant, row.WorkspaceID, row.SessionRun)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// fireSessionScheduleRow executes one due or run-now schedule under its launcher's
// re-validated QueuedCredential ceiling and appends a signed audit event.
func (e *engine) fireSessionScheduleRow(ctx context.Context, tenant model.TenantID, row sessionScheduleRow, now time.Time, manual bool) (string, error) {
	minEd := sessionScheduleRequiredEdition(row.ScheduleType, row.BindCurrent, row.FreshSession)
	if !sessionMCPEditionCovers(minEd) {
		return "", fmt.Errorf("edition %s required", minEd)
	}
	fresh := !row.BindCurrent || row.FreshSession
	authRunID := row.SessionRun
	if fresh {
		authRunID = ""
	}
	launcherPrincipal, err := authorizeQueuedSessionLaunch(ctx, e.authr, e.authz, tenant, row.queuedCredential(), authRunID, row.WorkspaceID)
	if err != nil {
		if errors.Is(err, auth.ErrUnauthenticated) {
			_ = e.pauseSessionScheduleWithReason(ctx, tenant, row, "launcher_access_ended")
			return "", errors.New("launcher access has ended; schedule paused")
		}
		return "", err
	}

	if row.recurring() {
		if rerr := sessions.StartRefusal(e.checkAgentScheduleStart(ctx, tenant, row, now, manual)); rerr != nil {
			if !manual {
				e.auditAgentScheduleRefusal(ctx, tenant, launcherPrincipal, row.ID, "fire", rerr)
				e.settleRefusedAgentStart(ctx, tenant, row, now, rerr)
			}
			return "", rerr
		}
	}

	if !fresh {
		exists, eerr := e.boundScheduleRunExists(ctx, tenant, row)
		if eerr != nil {
			return "", eerr
		}
		if !exists {
			_ = e.pauseSessionScheduleWithReason(ctx, tenant, row, "run_deleted")
			return "", errors.New("bound session run no longer exists; schedule paused")
		}
	}

	targetRun := row.SessionRun
	payload := formatScheduledTurnMessage(row, now)
	cmdID := uuid.NewString()
	claimedDueSlot := false

	if fresh {
		// Advance/claim the due schedule slot BEFORE spawning a fresh session so a partial
		// delivery failure or concurrent sweep cannot spawn duplicate sessions on the next tick.
		if !manual {
			claimed := false
			if cerr := e.mutateScheduleWithRetry(ctx, tenant, func(sc store.Scope) error {
				repo, rerr := sc.Ext(orchestrationschema.SessionScheduleKind)
				if rerr != nil {
					return rerr
				}
				rec, gerr := repo.Get(ctx, row.ID)
				if errors.Is(gerr, store.ErrNotFound) {
					return nil
				}
				if gerr != nil {
					return gerr
				}
				cur := sessionScheduleFromRecord(rec)
				if !cur.Enabled || cur.NextRunAt == nil || cur.NextRunAt.Time().After(now) {
					return nil
				}
				advanceScheduleNextRun(&cur, now, false)
				cur.PauseReason = ""
				if _, uerr := repo.Update(ctx, cur.toRecord()); uerr != nil {
					return uerr
				}
				claimed = true
				return nil
			}); cerr != nil {
				return "", cerr
			}
			if !claimed {
				return "", errors.New("schedule is no longer due")
			}
			claimedDueSlot = true
		}
		launchedRef, lerr := e.launchScheduledFreshSession(ctx, tenant, row, launcherPrincipal)
		if errors.Is(lerr, errScheduleOriginUnreadable) {
			_ = e.pauseSessionScheduleWithReason(ctx, tenant, row, "run_deleted")
			return "", errors.New("the session that made this schedule no longer exists; schedule paused")
		}
		if lerr != nil {
			return "", lerr
		}
		targetRun = launchedRef
	}
	if derr := e.deliverOrWakeSessionRun(ctx, tenant, launcherPrincipal, targetRun, payload, cmdID); derr != nil {
		if !fresh && errors.Is(derr, errSessionRunNotFound) {
			_ = e.pauseSessionScheduleWithReason(ctx, tenant, row, "run_deleted")
			return "", errors.New("bound session run no longer exists; schedule paused")
		}
		if fresh && targetRun != "" {
			// Record the spawned run ref even when immediate delivery failed so operators can
			// inspect the created run and the claimed schedule will not spawn a duplicate.
			_ = e.mutateScheduleWithRetry(ctx, tenant, func(sc store.Scope) error {
				repo, rerr := sc.Ext(orchestrationschema.SessionScheduleKind)
				if rerr != nil {
					return rerr
				}
				rec, gerr := repo.Get(ctx, row.ID)
				if gerr != nil {
					return gerr
				}
				cur := sessionScheduleFromRecord(rec)
				ts := model.NewTimestamp(now.UTC())
				cur.LastRunAt = &ts
				cur.LastRunRef = targetRun
				cur.RunCount++
				_, uerr := repo.Update(ctx, cur.toRecord())
				return uerr
			})
		}
		return targetRun, derr
	}

	err = e.mutateScheduleWithRetry(ctx, tenant, func(sc store.Scope) error {
		repo, rerr := sc.Ext(orchestrationschema.SessionScheduleKind)
		if rerr != nil {
			return rerr
		}
		rec, gerr := repo.Get(ctx, row.ID)
		if errors.Is(gerr, store.ErrNotFound) {
			return nil
		}
		if gerr != nil {
			return gerr
		}
		cur := sessionScheduleFromRecord(rec)
		if claimedDueSlot {
			ts := model.NewTimestamp(now.UTC())
			cur.LastRunAt = &ts
			cur.LastRunRef = targetRun
			cur.RunCount++
			cur.PauseReason = ""
		} else {
			advanceScheduleAfterFire(&cur, now, targetRun, manual)
		}
		if _, uerr := repo.Update(ctx, cur.toRecord()); uerr != nil {
			return uerr
		}
		_, aerr := sc.Audit().Append(ctx, model.AuditDraft{
			Actor:      launcherPrincipal.Actor(),
			ActorKind:  launcherPrincipal.ActorKind(),
			Action:     "orchestration.session_schedule.fired",
			TargetKind: orchestrationschema.SessionScheduleKind,
			TargetID:   cur.ID,
			Meta: map[string]any{
				"workspace_id":  cur.WorkspaceID.String(),
				"schedule_type": cur.ScheduleType,
				"manual":        manual,
				"run_ref":       targetRun,
				"run_count":     cur.RunCount,
			},
		})
		return aerr
	})
	if err != nil {
		return targetRun, err
	}
	return targetRun, nil
}

func (e *engine) pauseSessionScheduleWithReason(ctx context.Context, tenant model.TenantID, row sessionScheduleRow, reason string) error {
	return e.mutateScheduleWithRetry(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(orchestrationschema.SessionScheduleKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, row.ID)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		cur := sessionScheduleFromRecord(rec)
		cur.Enabled = false
		cur.NextRunAt = nil
		cur.PauseReason = reason
		if _, err := repo.Update(ctx, cur.toRecord()); err != nil {
			return err
		}
		_, err = sc.Audit().Append(ctx, model.AuditDraft{
			Actor:      cur.OwnerActor,
			ActorKind:  cur.OwnerActorK,
			Action:     "orchestration.session_schedule.paused",
			TargetKind: orchestrationschema.SessionScheduleKind,
			TargetID:   cur.ID,
			Meta: map[string]any{
				"workspace_id": cur.WorkspaceID.String(),
				"reason":       reason,
			},
		})
		return err
	})
}

// errScheduleOriginUnreadable says the session that made a schedule of fresh sessions can no
// longer be read: what it may start cannot be known, so nothing is started.
var errScheduleOriginUnreadable = errors.New("the session that made this schedule cannot be read")

func (e *engine) launchScheduledFreshSession(ctx context.Context, tenant model.TenantID, row sessionScheduleRow, launcher auth.Principal) (string, error) {
	if e != nil && e.sessionLaunchOverride != nil {
		return e.sessionLaunchOverride(ctx, launcher, row.FolderRef)
	}
	if e == nil || e.api == nil {
		return "", errors.New("session API unavailable")
	}
	// The session that made the schedule starts the fresh one, as it would start it itself:
	// never wider than it is when the schedule fires, under its template only at the revision it
	// runs (sessions.AgentStartGrant.StartTerms), and the launch is held to that
	// (sessions.WithAgentStart). A session that can no longer be read starts nothing.
	if e.sessionsMod == nil || row.SessionRun == "" {
		return "", errScheduleOriginUnreadable
	}
	defaults, grant, err := e.sessionsMod.AgentScheduledStart(ctx, tenant, row.WorkspaceID, row.SessionRun)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return "", errScheduleOriginUnreadable
		}
		return "", err
	}
	mode, template, err := grant.StartTerms("")
	if err != nil {
		return "", err
	}
	grant.Ask.Tool, grant.Ask.Prompt = scheduleCreateTool, row.Prompt
	ctx = sessions.WithAgentStart(ctx, grant)
	createPayload := map[string]any{"permission_mode": mode}
	for key, value := range map[string]string{
		"provider_profile_ref": defaults.ProviderProfileRef, "workspace_ref": defaults.WorkspaceRef,
		"transport": defaults.Transport, "isolation": defaults.Isolation, "template_id": template,
		"model": defaults.Model, "effort": defaults.Effort,
	} {
		if value != "" {
			createPayload[key] = value
		}
	}
	if fr := strings.TrimSpace(row.FolderRef); fr != "" && fr != row.SessionRun && createPayload["workspace_ref"] == nil {
		createPayload["workspace_ref"] = fr
	}
	body, _ := json.Marshal(createPayload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "/v1/m/sessions/runs", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp := &sessionAPIResponse{header: make(http.Header)}
	e.api.ServeSessionWake(resp, req, launcher, tenant)
	// Accepted: the session waits for a person's approval, and keeps its prompt until then.
	if resp.status != http.StatusCreated && resp.status != http.StatusOK && resp.status != http.StatusAccepted {
		return "", fmt.Errorf("fresh session launch refused with status %d", resp.status)
	}
	var created struct {
		RunRef string `json:"run_ref"`
	}
	if err := json.Unmarshal(resp.body.Bytes(), &created); err != nil || created.RunRef == "" {
		return "", errors.New("fresh session launch returned no run_ref")
	}
	return created.RunRef, nil
}

// SweepDueSessionSchedules evaluates due enabled session schedules in tenant, pausing on
// S7 emergency stop without dropping due timers.
func (e *engine) SweepDueSessionSchedules(ctx context.Context, tenant model.TenantID, now time.Time) (int, error) {
	if !e.schedulesAvailable() {
		return 0, nil
	}
	stopped, err := e.isSessionEmergencyStopped(ctx, tenant, "")
	if err != nil || stopped {
		if stopped {
			e.markTenantSchedulesEmergencyPaused(ctx, tenant, now)
		}
		return 0, err
	}
	var due []sessionScheduleRow
	err = e.store.View(ctx, tenant, func(sc store.Scope) error {
		repo, rerr := sc.Ext(orchestrationschema.SessionScheduleKind)
		if rerr != nil {
			return rerr
		}
		recs, lerr := listAllSessionScheduleRecords(ctx, repo,
			model.Filter{Column: orchestrationschema.ColSsEnabled, Op: model.OpEq, Value: true})
		if lerr != nil {
			return lerr
		}
		for _, rec := range recs {
			row := sessionScheduleFromRecord(rec)
			if row.NextRunAt != nil && !row.NextRunAt.Time().After(now) {
				due = append(due, row)
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	fired := 0
	for _, row := range due {
		runStopped, serr := e.isSessionEmergencyStopped(ctx, tenant, row.SessionRun)
		if serr != nil || runStopped {
			_ = e.setSchedulePauseReason(ctx, tenant, row.ID, "emergency_stop")
			continue
		}
		if _, ferr := e.fireSessionScheduleRow(ctx, tenant, row, now, false); ferr == nil {
			fired++
		}
	}
	return fired, nil
}

func (e *engine) markTenantSchedulesEmergencyPaused(ctx context.Context, tenant model.TenantID, now time.Time) {
	_ = e.store.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(orchestrationschema.SessionScheduleKind)
		if err != nil {
			return err
		}
		recs, err := listAllSessionScheduleRecords(ctx, repo,
			model.Filter{Column: orchestrationschema.ColSsEnabled, Op: model.OpEq, Value: true})
		if err != nil {
			return err
		}
		for _, rec := range recs {
			row := sessionScheduleFromRecord(rec)
			if row.NextRunAt != nil && !row.NextRunAt.Time().After(now) && row.PauseReason != "emergency_stop" {
				row.PauseReason = "emergency_stop"
				_, _ = repo.Update(ctx, row.toRecord())
			}
		}
		return nil
	})
}

func (e *engine) setSchedulePauseReason(ctx context.Context, tenant model.TenantID, id model.ID, reason string) error {
	return e.store.Mutate(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(orchestrationschema.SessionScheduleKind)
		if err != nil {
			return err
		}
		rec, err := repo.Get(ctx, id)
		if err != nil {
			return err
		}
		row := sessionScheduleFromRecord(rec)
		if row.PauseReason == reason {
			return nil
		}
		row.PauseReason = reason
		_, err = repo.Update(ctx, row.toRecord())
		return err
	})
}

func registerSessionSchedulesPump(b *bootState) {
	if b.set.sessions == nil || b.rt == nil {
		return
	}
	if err := b.rt.SchedulePeriodic(sessionSchedulesJobName, 15*time.Second, false, func(ctx context.Context) error {
		if b.runtimeEngine == nil || !b.st.Leader().Active() {
			return nil
		}
		tenants, err := servedWorkTenants(ctx, b.st)
		if err != nil {
			return nil
		}
		now := time.Now().UTC()
		for _, tenant := range tenants {
			_, _ = b.runtimeEngine.SweepDueSessionSchedules(ctx, tenant, now)
		}
		return nil
	}); err != nil && b.log != nil {
		b.log.Warn("session-schedules: could not register due-schedule sweep on the runtime scheduler", "err", err)
	}
}
