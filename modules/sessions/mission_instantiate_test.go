// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func seedMissionTemplateForTest(t *testing.T, st store.Store, tenant model.TenantID, name, desc string, body tplBody) templateDTO {
	t.Helper()
	rawBody, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal template body: %v", err)
	}
	var dto templateDTO
	err = st.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(templateKind)
		if err != nil {
			return err
		}
		rec, err := repo.Create(context.Background(), model.Record{
			colTplName:        name,
			colTplDescription: desc,
			colTplAuthor:      "system",
			colTplBuiltin:     true,
			colTplBody:        string(rawBody),
		})
		if err != nil {
			return err
		}
		dto = toTemplateDTO(rec)
		return nil
	})
	if err != nil {
		t.Fatalf("seed mission template: %v", err)
	}
	return dto
}

func testBoolPtr(v bool) *bool { return &v }

// UT-01: Attempting to instantiate Nightly Dependency & Security Audit with
// permission_mode "bypassPermissions", max_fires_per_day 100,
// max_session_duration_minutes 90, or read_only_enforced false returns 422 and
// creates 0 schedule rows; post-creation PATCH cannot relax template restrictions.
func TestMissionTemplateInstantiateCannotRelaxPolicy(t *testing.T) {
	ctx := context.Background()
	start := time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC)
	m, st, tenant, _, _ := setupScheduleWorkerEnv(t, start)
	ownerID := model.ID("user-mission-ut01")
	actor := "user:" + ownerID.String()

	tpl := seedMissionTemplateForTest(t, st, tenant,
		"Mission: Nightly Dependency & Security Audit",
		"Proactive read-only mission that audits dependencies and security posture nightly.",
		tplBody{
			Policies: &tplPolicies{
				RequireReadOnlyFolders:    true,
				DLPMode:                   dlpLabel,
				MaxSessionDurationMinutes: 30,
				AllowedTools:              []string{"Read", "Bash"},
				RecordIO:                  testBoolPtr(true),
			},
			Settings: &tplSettings{PermissionMode: permModeDontAsk},
			Mission: &tplMission{
				DefaultPrompt:     "Audit workspace dependencies and summarize security findings.",
				SuggestedCron:     "0 2 * * *",
				SuggestedTimezone: "UTC",
				OverlapPolicy:     ScheduleOverlapSkip,
				MaxTurns:          30,
				MaxFiresPerDay:    2,
				MaxConcurrentRuns: 1,
				MaxCostMicroUSD:   500_000,
				DeliveryMode:      MissionDeliveryChannelSummary,
				ReadOnlyEnforced:  true,
			},
		},
	)

	cases := []struct {
		name string
		in   InstantiateScheduleInput
	}{
		{
			name: "bypassPermissions_rejected",
			in: InstantiateScheduleInput{
				Name:           "audit-bypass",
				WorkspaceRef:   "ws-1",
				Driver:         "claude",
				PermissionMode: "bypassPermissions",
			},
		},
		{
			name: "max_fires_per_day_exceeds_ceiling",
			in: InstantiateScheduleInput{
				Name:           "audit-too-frequent",
				WorkspaceRef:   "ws-1",
				Driver:         "claude",
				MaxFiresPerDay: 100,
			},
		},
		{
			name: "max_session_duration_exceeds_ceiling",
			in: InstantiateScheduleInput{
				Name:                      "audit-too-long",
				WorkspaceRef:              "ws-1",
				Driver:                    "claude",
				MaxSessionDurationMinutes: 90,
			},
		},
		{
			name: "disable_read_only_enforced_rejected",
			in: InstantiateScheduleInput{
				Name:             "audit-writable",
				WorkspaceRef:     "ws-1",
				Driver:           "claude",
				ReadOnlyEnforced: testBoolPtr(false),
			},
		},
		{
			name: "edits_and_commands_on_readonly_rejected",
			in: InstantiateScheduleInput{
				Name:           "audit-edits-and-commands",
				WorkspaceRef:   "ws-1",
				Driver:         "claude",
				PermissionMode: "edits-and-commands",
			},
		},
		{
			name: "max_concurrent_runs_exceeds_ceiling",
			in: InstantiateScheduleInput{
				Name:              "audit-too-concurrent",
				WorkspaceRef:      "ws-1",
				Driver:            "claude",
				MaxConcurrentRuns: 5,
			},
		},
		{
			name: "max_cost_micro_usd_exceeds_ceiling",
			in: InstantiateScheduleInput{
				Name:            "audit-too-expensive",
				WorkspaceRef:    "ws-1",
				Driver:          "claude",
				MaxCostMicroUSD: 9_000_000,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := m.instantiateScheduleFromTemplate(ctx, tenant, ownerID, actor, model.ActorUser, tpl, tc.in)
			var re *runErr
			if !errors.As(err, &re) || re.status != http.StatusUnprocessableEntity {
				t.Fatalf("instantiate %s err = %v, want 422 runErr", tc.name, err)
			}
		})
	}

	// Verify 0 schedule rows were created by all rejected attempts.
	existing, _, err := m.listSchedules(ctx, tenant, ownerID, false, model.Query{})
	if err != nil {
		t.Fatalf("listSchedules: %v", err)
	}
	if len(existing) != 0 {
		t.Fatalf("expected 0 schedule rows after rejected instantiations, got %d", len(existing))
	}

	// Agent identity is rejected 403 on handleInstantiateSchedule.
	agentReqBody, _ := json.Marshal(InstantiateScheduleInput{
		Name:         "agent-attempt",
		WorkspaceRef: "ws-1",
		Driver:       "claude",
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/m/sessions/templates/"+tpl.ID+"/instantiate-schedule", bytes.NewReader(agentReqBody))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", tpl.ID)
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
	rec := httptest.NewRecorder()
	m.handleInstantiateSchedule(rec, req, api.ModuleContext{
		Tenant: tenant,
		Principal: auth.Principal{
			Kind:          auth.KindUser,
			UserID:        ownerID,
			AgentIdentity: "agent-1",
		},
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("agent instantiate status = %d, want 403", rec.Code)
	}

	// Valid instantiation inherits template defaults and pins template_ref.
	created, err := m.instantiateScheduleFromTemplate(ctx, tenant, ownerID, actor, model.ActorUser, tpl, InstantiateScheduleInput{
		Name:              "nightly-audit",
		WorkspaceRef:      "ws-1",
		Driver:            "claude",
		DeliveryChannelID: "ch-security",
	})
	if err != nil {
		t.Fatalf("valid instantiate: %v", err)
	}
	if created.TemplateRef != tpl.ID {
		t.Fatalf("template_ref = %q, want %q", created.TemplateRef, tpl.ID)
	}
	if created.CronExpr != "0 2 * * *" || created.PermissionMode != permModeDontAsk {
		t.Fatalf("unexpected inherited fields: cron=%q perm=%q", created.CronExpr, created.PermissionMode)
	}

	// Post-creation PATCH cannot relax permission_mode or detach template_ref.
	bypass := "bypassPermissions"
	_, err = m.updateSchedule(ctx, tenant, created.ID, actor, model.ActorUser, UpdateScheduleInput{
		PermissionMode: &bypass,
	})
	var re *runErr
	if !errors.As(err, &re) || re.status != http.StatusUnprocessableEntity {
		t.Fatalf("PATCH relaxing permission_mode err = %v, want 422", err)
	}

	emptyTpl := ""
	_, err = m.updateSchedule(ctx, tenant, created.ID, actor, model.ActorUser, UpdateScheduleInput{
		TemplateRef: &emptyTpl,
	})
	if !errors.As(err, &re) || re.status != http.StatusUnprocessableEntity {
		t.Fatalf("PATCH detaching template_ref err = %v, want 422", err)
	}

	editsCmd := "edits-and-commands"
	_, err = m.updateSchedule(ctx, tenant, created.ID, actor, model.ActorUser, UpdateScheduleInput{
		PermissionMode: &editsCmd,
	})
	if !errors.As(err, &re) || re.status != http.StatusUnprocessableEntity {
		t.Fatalf("PATCH setting edits-and-commands on read-only template err = %v, want 422", err)
	}

	// Narrower overrides persist canonical engine permission mode and stricter caps.
	narrowed, err := m.instantiateScheduleFromTemplate(ctx, tenant, ownerID, actor, model.ActorUser, tpl, InstantiateScheduleInput{
		Name:                      "nightly-audit-narrow",
		WorkspaceRef:              "ws-1",
		Driver:                    "claude",
		PermissionMode:            "read-only",
		MaxFiresPerDay:            1,
		MaxSessionDurationMinutes: 10,
		MaxConcurrentRuns:         1,
		MaxCostMicroUSD:           250_000,
	})
	if err != nil {
		t.Fatalf("narrowed instantiate: %v", err)
	}
	if narrowed.PermissionMode != "plan" {
		t.Fatalf("narrowed permission_mode = %q, want canonical %q", narrowed.PermissionMode, "plan")
	}
	if narrowed.MaxFiresPerDay != 1 || narrowed.MaxSessionDurationMinutes != 10 ||
		narrowed.MaxConcurrentRuns != 1 || narrowed.MaxCostMicroUSD != 250_000 {
		t.Fatalf("narrowed caps = (%d, %d, %d, %d), want (1, 10, 1, 250000)",
			narrowed.MaxFiresPerDay, narrowed.MaxSessionDurationMinutes,
			narrowed.MaxConcurrentRuns, narrowed.MaxCostMicroUSD)
	}
}

func TestDirectCreateScheduleEnforcesTemplateLockAndUnknownTplModeFailsClosed(t *testing.T) {
	ctx := context.Background()
	start := time.Date(2026, 12, 15, 8, 30, 0, 0, time.UTC)
	m, st, tenant, _, _ := setupScheduleWorkerEnv(t, start)
	ownerID := model.ID("user-mission-direct-lock")
	actor := "user:" + ownerID.String()

	roTpl := seedMissionTemplateForTest(t, st, tenant,
		"Mission: Read-Only Lock Check",
		"Read-only mission template.",
		tplBody{
			Policies: &tplPolicies{
				MaxSessionDurationMinutes: 20,
				AllowedTools:              []string{"Read"},
			},
			Settings: &tplSettings{PermissionMode: permModeDontAsk},
			Mission: &tplMission{
				DefaultPrompt:     "Inspect workspace",
				SuggestedCron:     "0 8 * * 1,2,3,4,5",
				MaxFiresPerDay:    2,
				MaxConcurrentRuns: 1,
				MaxCostMicroUSD:   100_000,
				ReadOnlyEnforced:  true,
			},
		},
	)

	// Direct POST /schedules with bypassPermissions or edits-and-commands or caps
	// exceeding template ceilings must fail closed with 422.
	for _, tc := range []struct {
		name string
		in   CreateScheduleInput
	}{
		{
			name: "direct_bypass_rejected",
			in: CreateScheduleInput{
				Name:            "direct-bypass",
				WorkspaceRef:    "ws-1",
				Driver:          "claude",
				TemplateRef:     roTpl.ID,
				Prompt:          "Inspect",
				PermissionMode:  "bypassPermissions",
				ScheduleKind:    ScheduleKindInterval,
				IntervalSeconds: 600,
			},
		},
		{
			name: "direct_edits_and_commands_rejected",
			in: CreateScheduleInput{
				Name:            "direct-edits-cmd",
				WorkspaceRef:    "ws-1",
				Driver:          "claude",
				TemplateRef:     roTpl.ID,
				Prompt:          "Inspect",
				PermissionMode:  "edits-and-commands",
				ScheduleKind:    ScheduleKindInterval,
				IntervalSeconds: 600,
			},
		},
		{
			name: "direct_max_fires_above_template_rejected",
			in: CreateScheduleInput{
				Name:            "direct-fires-high",
				WorkspaceRef:    "ws-1",
				Driver:          "claude",
				TemplateRef:     roTpl.ID,
				Prompt:          "Inspect",
				PermissionMode:  "plan",
				ScheduleKind:    ScheduleKindInterval,
				IntervalSeconds: 600,
				MaxFiresPerDay:  10,
			},
		},
		{
			name: "direct_missing_template_rejected",
			in: CreateScheduleInput{
				Name:            "direct-missing-tpl",
				WorkspaceRef:    "ws-1",
				Driver:          "claude",
				TemplateRef:     "tpl-does-not-exist",
				Prompt:          "Inspect",
				PermissionMode:  "plan",
				ScheduleKind:    ScheduleKindInterval,
				IntervalSeconds: 600,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := m.createSchedule(ctx, tenant, ownerID, actor, model.ActorUser, tc.in)
			var re *runErr
			if !errors.As(err, &re) || re.status != http.StatusUnprocessableEntity {
				t.Fatalf("createSchedule %s err = %v, want 422 runErr", tc.name, err)
			}
		})
	}

	// HTTP POST /v1/m/sessions/schedules also returns 422 on template bypass.
	rawReq, _ := json.Marshal(CreateScheduleInput{
		Name:            "http-direct-bypass",
		WorkspaceRef:    "ws-1",
		Driver:          "claude",
		TemplateRef:     roTpl.ID,
		Prompt:          "Inspect",
		PermissionMode:  "edits-and-commands",
		ScheduleKind:    ScheduleKindInterval,
		IntervalSeconds: 600,
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/m/sessions/schedules", bytes.NewReader(rawReq))
	rec := httptest.NewRecorder()
	m.handleCreateSchedule(rec, req, api.ModuleContext{
		Tenant:    tenant,
		Principal: auth.Principal{Kind: auth.KindUser, UserID: ownerID},
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("POST /schedules bypass status = %d %s, want 422", rec.Code, rec.Body.String())
	}

	// Template declaring an unknown settings.permission_mode fails closed with 422.
	badTpl := seedMissionTemplateForTest(t, st, tenant,
		"Mission: Unknown Mode Template",
		"Template with unrecognized permission_mode.",
		tplBody{
			Settings: &tplSettings{PermissionMode: "unrecognizedMode"},
			Mission: &tplMission{
				DefaultPrompt: "Inspect",
				SuggestedCron: "0 8 * * 1,2,3,4,5",
			},
		},
	)
	_, err := m.instantiateScheduleFromTemplate(ctx, tenant, ownerID, actor, model.ActorUser, badTpl, InstantiateScheduleInput{
		Name:           "unknown-tpl-mode",
		WorkspaceRef:   "ws-1",
		Driver:         "claude",
		PermissionMode: "plan",
	})
	var re *runErr
	if !errors.As(err, &re) || re.status != http.StatusUnprocessableEntity {
		t.Fatalf("instantiate with unknown template permission_mode err = %v, want 422", err)
	}
}
