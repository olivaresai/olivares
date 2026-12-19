// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type capturedCompletionNotice struct {
	tenant  model.TenantID
	summary ScheduleCompletionSummary
	body    string
}

type recordingScheduleDeliverer struct {
	mu      sync.Mutex
	notices []capturedCompletionNotice
}

func (r *recordingScheduleDeliverer) DeliverScheduleCompletion(_ context.Context, tenant model.TenantID, summary ScheduleCompletionSummary, body string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.notices = append(r.notices, capturedCompletionNotice{
		tenant:  tenant,
		summary: summary,
		body:    body,
	})
	return nil
}

// UT-04: Completed scheduled run posts summary notice to delivery_channel_id
// containing run ref & outcome with 0 secret canary bytes or raw transcript lines,
// and records sessions.schedule.delivered in the audit ledger.
func TestScheduleCompletionDeliversMinimalDataToK3Channel(t *testing.T) {
	ctx := context.Background()
	start := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	m, st, tenant, _, _ := setupScheduleWorkerEnv(t, start)
	ownerID := model.ID("user-delivery-ut04")
	actor := "user:" + ownerID.String()

	const (
		secretCanary     = "SECRET-CANARY-TOKEN-998172"
		transcriptCanary = "RAW-TRANSCRIPT-LINE-SHOULD-NEVER-APPEAR"
	)

	deliverer := &recordingScheduleDeliverer{}
	m.ScheduleCompletionDeliverer = deliverer
	m.ScheduleConsoleBaseURL = "https://console.example.test"

	sched, err := m.createSchedule(ctx, tenant, ownerID, actor, model.ActorUser, CreateScheduleInput{
		Name:              "daily-pr-digest",
		WorkspaceRef:      "ws-1",
		Driver:            "claude",
		Prompt:            "Summarize PRs using " + secretCanary + " and " + transcriptCanary,
		ScheduleKind:      ScheduleKindInterval,
		IntervalSeconds:   600,
		DeliveryChannelID: "ch-ops-digest",
	})
	if err != nil {
		t.Fatalf("create schedule: %v", err)
	}

	if err := m.DeliverScheduleCompletion(
		ctx, tenant, sched, "run-mission-42", "completed", 45*time.Second, 1200, 350,
	); err != nil {
		t.Fatalf("DeliverScheduleCompletion: %v", err)
	}

	deliverer.mu.Lock()
	notices := append([]capturedCompletionNotice(nil), deliverer.notices...)
	deliverer.mu.Unlock()

	if len(notices) != 1 {
		t.Fatalf("delivered notices = %d, want 1", len(notices))
	}
	got := notices[0]
	if got.summary.ChannelID != "ch-ops-digest" {
		t.Fatalf("channel_id = %q, want ch-ops-digest", got.summary.ChannelID)
	}
	if got.summary.TotalTokens != 1550 {
		t.Fatalf("total_tokens = %d, want 1550", got.summary.TotalTokens)
	}
	for _, wantSubstr := range []string{
		"daily-pr-digest",
		"run-mission-42",
		"completed",
		"45s",
		"tokens=1550",
		"https://console.example.test/sessions/run-mission-42",
	} {
		if !strings.Contains(got.body, wantSubstr) {
			t.Fatalf("notice body %q missing %q", got.body, wantSubstr)
		}
	}
	if strings.Contains(got.body, secretCanary) || strings.Contains(got.body, transcriptCanary) {
		t.Fatalf("notice body leaked secret or raw transcript: %q", got.body)
	}

	// Verify audit ledger recorded sessions.schedule.delivered with 0 canary bytes.
	actions := collectScheduleAuditActions(t, st, tenant)
	if !slices.Contains(actions, auditScheduleDelivered) {
		t.Fatalf("audit actions %v missing %q", actions, auditScheduleDelivered)
	}
	var auditLeaked bool
	err = st.View(ctx, tenant, func(sc store.Scope) error {
		return sc.Audit().Walk(ctx, 1, func(ev model.AuditEvent) error {
			if ev.Action != auditScheduleDelivered {
				return nil
			}
			raw, _ := json.Marshal(ev.Meta)
			s := string(raw)
			if strings.Contains(s, secretCanary) || strings.Contains(s, transcriptCanary) {
				auditLeaked = true
			}
			return nil
		})
	})
	if err != nil {
		t.Fatalf("walk audit: %v", err)
	}
	if auditLeaked {
		t.Fatalf("sessions.schedule.delivered audit metadata leaked secret or transcript canary")
	}
}

func TestScheduleCompletionNilDelivererEmitsNoAuditEvent(t *testing.T) {
	ctx := context.Background()
	start := time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC)
	m, st, tenant, _, _ := setupScheduleWorkerEnv(t, start)
	ownerID := model.ID("user-delivery-nil")
	actor := "user:" + ownerID.String()

	// Ensure deliverer is explicitly nil.
	m.ScheduleCompletionDeliverer = nil

	sched, err := m.createSchedule(ctx, tenant, ownerID, actor, model.ActorUser, CreateScheduleInput{
		Name:              "unwired-deliverer-job",
		WorkspaceRef:      "ws-1",
		Driver:            "claude",
		Prompt:            "Summarize workspace",
		ScheduleKind:      ScheduleKindInterval,
		IntervalSeconds:   600,
		DeliveryChannelID: "ch-ops-digest",
	})
	if err != nil {
		t.Fatalf("create schedule: %v", err)
	}

	if err := m.DeliverScheduleCompletion(
		ctx, tenant, sched, "run-nil-deliverer-1", "completed", 12*time.Second, 500, 100,
	); err != nil {
		t.Fatalf("DeliverScheduleCompletion with nil deliverer: %v", err)
	}

	actions := collectScheduleAuditActions(t, st, tenant)
	if slices.Contains(actions, auditScheduleDelivered) {
		t.Fatalf("nil deliverer unexpectedly emitted %q audit event (actions=%v)", auditScheduleDelivered, actions)
	}
}
