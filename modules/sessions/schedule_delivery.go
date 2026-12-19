// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// ScheduleCompletionSummary carries the minimal-data fields delivered to a
// schedule's K3 delivery_channel_id when a scheduled run finishes. It never
// carries raw transcript lines, prompts, tool output, or secrets.
type ScheduleCompletionSummary struct {
	ScheduleID   model.ID      `json:"schedule_id"`
	ScheduleName string        `json:"schedule_name"`
	RunRef       string        `json:"run_ref"`
	Outcome      string        `json:"outcome"`
	Duration     time.Duration `json:"duration"`
	InputTokens  int64         `json:"input_tokens"`
	OutputTokens int64         `json:"output_tokens"`
	TotalTokens  int64         `json:"total_tokens"`
	ConsoleLink  string        `json:"console_link"`
	ChannelID    string        `json:"delivery_channel_id"`
	OwnerUserID  model.ID      `json:"owner_user_id"`
}

// ScheduleCompletionDeliverer delivers a formatted minimal-data completion
// notice to the schedule's configured K3 channel.
type ScheduleCompletionDeliverer interface {
	DeliverScheduleCompletion(ctx context.Context, tenant model.TenantID, summary ScheduleCompletionSummary, body string) error
}

// sanitizeSummaryToken strips control characters and collapses whitespace so
// notice fields stay single-line and bounded.
func sanitizeSummaryToken(s string, maxBytes int) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		if unicode.IsControl(r) {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	out := strings.Join(strings.Fields(b.String()), " ")
	if maxBytes > 0 && len(out) > maxBytes {
		out = out[:maxBytes]
	}
	return out
}

func buildScheduleConsoleLink(baseURL, runRef string) string {
	ref := sanitizeSummaryToken(runRef, 128)
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return "/sessions/" + ref
	}
	return base + "/sessions/" + ref
}

// FormatScheduleCompletionNotice formats a minimal-data completion notice
// containing only schedule name, run ref, terminal outcome, duration, total
// token count, and console deep-link.
func FormatScheduleCompletionNotice(s ScheduleCompletionSummary) string {
	name := sanitizeSummaryToken(s.ScheduleName, maxScheduleNameBytes)
	runRef := sanitizeSummaryToken(s.RunRef, 128)
	outcome := sanitizeSummaryToken(s.Outcome, 32)
	link := sanitizeSummaryToken(s.ConsoleLink, 256)
	dur := s.Duration.Truncate(time.Second)
	if dur < 0 {
		dur = 0
	}
	return fmt.Sprintf(
		"Scheduled mission %q finished: outcome=%s run=%s duration=%s tokens=%d console=%s",
		name, outcome, runRef, dur.String(), s.TotalTokens, link,
	)
}

// DeliverScheduleCompletion posts a minimal-data completion notice for a
// finished scheduled run to sched.DeliveryChannelID and records the
// sessions.schedule.delivered audit event.
func (m *Module) DeliverScheduleCompletion(
	ctx context.Context,
	tenant model.TenantID,
	sched Schedule,
	runRef, outcome string,
	duration time.Duration,
	inputTokens, outputTokens int64,
) error {
	channelID := strings.TrimSpace(sched.DeliveryChannelID)
	if channelID == "" {
		return nil
	}
	if m == nil || m.Dependencies == nil || m.ScheduleCompletionDeliverer == nil {
		return nil
	}
	if inputTokens < 0 {
		inputTokens = 0
	}
	if outputTokens < 0 {
		outputTokens = 0
	}
	baseURL := m.ScheduleConsoleBaseURL
	summary := ScheduleCompletionSummary{
		ScheduleID:   sched.ID,
		ScheduleName: sched.Name,
		RunRef:       runRef,
		Outcome:      outcome,
		Duration:     duration,
		InputTokens:  inputTokens,
		OutputTokens: outputTokens,
		TotalTokens:  inputTokens + outputTokens,
		ConsoleLink:  buildScheduleConsoleLink(baseURL, runRef),
		ChannelID:    channelID,
		OwnerUserID:  sched.OwnerUserID,
	}
	body := FormatScheduleCompletionNotice(summary)

	if err := m.ScheduleCompletionDeliverer.DeliverScheduleCompletion(ctx, tenant, summary, body); err != nil {
		return err
	}

	if m.Data == nil {
		return nil
	}
	return m.Data.Mutate(ctx, tenant, func(sc store.Scope) error {
		return appendScheduleAudit(ctx, sc, model.ActorSystem, model.ActorSystem, auditScheduleDelivered, sched.ID, map[string]any{
			"name":                sanitizeSummaryToken(sched.Name, maxScheduleNameBytes),
			"owner_user_id":       sched.OwnerUserID.String(),
			"run_ref":             summary.RunRef,
			"delivery_channel_id": summary.ChannelID,
			"outcome":             summary.Outcome,
			"duration_ms":         summary.Duration.Milliseconds(),
			"input_tokens":        summary.InputTokens,
			"output_tokens":       summary.OutputTokens,
			"total_tokens":        summary.TotalTokens,
			"console_link":        summary.ConsoleLink,
		})
	})
}

// notifyScheduledRunSettled inspects a newly settled run row and, when it was
// launched by a schedule with a delivery_channel_id, delivers its minimal-data
// completion summary.
func (m *Module) notifyScheduledRunSettled(ctx context.Context, tenant model.TenantID, settled model.Record) {
	if m == nil || m.Data == nil {
		return
	}
	runRef := strings.TrimSpace(settled.String(colRunRef))
	if runRef == "" {
		return
	}
	var schedID model.ID
	err := m.Data.View(ctx, tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(scheduleRunKind)
		if err != nil {
			return err
		}
		recs, _, err := repo.List(ctx, model.Query{
			Limit:   1,
			Filters: []model.Filter{eq(colSchedRunRunRef, runRef)},
		})
		if err != nil || len(recs) == 0 {
			return err
		}
		schedID = model.ID(recs[0].String(colSchedRunScheduleID))
		return nil
	})
	if err != nil || schedID.IsZero() {
		return
	}
	sched, err := m.getSchedule(ctx, tenant, schedID)
	if err != nil || strings.TrimSpace(sched.DeliveryChannelID) == "" {
		return
	}

	outcome := "completed"
	state := settled.String(colState)
	if state == stateFailed {
		outcome = "failed"
	} else if state == stateStopped && settled.Int(colExitCode) != 0 {
		outcome = "stopped"
	}
	var dur time.Duration
	createdAt, cerr := time.Parse(time.RFC3339Nano, settled.String(model.ColCreatedAt))
	stoppedAt, serr := time.Parse(time.RFC3339Nano, settled.String(colStoppedAt))
	if cerr == nil && serr == nil && stoppedAt.After(createdAt) {
		dur = stoppedAt.Sub(createdAt)
	}
	if derr := m.DeliverScheduleCompletion(
		ctx, tenant, sched, runRef, outcome, dur,
		settled.Int(colRunInputTokens), settled.Int(colRunOutputTokens),
	); derr != nil {
		m.warnf("sessions: scheduled run completion delivery failed",
			"schedule_id", sched.ID.String(), "run_ref", runRef, "err", redactErr(derr))
	}
}
