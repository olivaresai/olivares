// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

func TestApprovalEscalationPolicyValidation(t *testing.T) {
	cases := []struct {
		name      string
		policy    governance.ApprovalEscalationPolicy
		wantErr   error
		wantCycle bool
	}{
		{
			name: "valid single stage policy",
			policy: governance.ApprovalEscalationPolicy{
				Routes: []governance.ApprovalEscalationRoute{
					{
						RiskTier:     governance.RiskTierHigh,
						PrimaryGroup: "platform-oncall",
						Stages: []governance.ApprovalEscalationStage{
							{After: 15 * time.Minute, TargetGroup: "security-leads"},
						},
					},
				},
			},
		},
		{
			name: "valid multi stage policy with timed fallback target",
			policy: governance.ApprovalEscalationPolicy{
				Routes: []governance.ApprovalEscalationRoute{
					{
						RiskTier:     governance.RiskTierCritical,
						PrimaryGroup: "platform-oncall",
						Action:       "deploy.apply",
						Stages: []governance.ApprovalEscalationStage{
							{Name: "secondary", After: 10 * time.Minute, TargetGroup: "security-leads"},
							{Name: "executive", After: 20 * time.Minute, TargetGroup: "vp-engineering"},
						},
						FallbackTarget: "breakglass-committee",
						FallbackAfter:  30 * time.Minute,
					},
				},
			},
		},
		{
			name: "valid multi stage policy with metadata fallback target",
			policy: governance.ApprovalEscalationPolicy{
				Routes: []governance.ApprovalEscalationRoute{
					{
						RiskTier:     governance.RiskTierMedium,
						PrimaryGroup: "app-owners",
						Stages: []governance.ApprovalEscalationStage{
							{After: 5 * time.Minute, TargetGroup: "eng-managers"},
						},
						FallbackTarget: "oncall-directors",
					},
				},
			},
		},
		{
			name: "valid convergent DAG sharing secondary and fallback groups",
			policy: governance.ApprovalEscalationPolicy{
				Routes: []governance.ApprovalEscalationRoute{
					{
						RiskTier:     governance.RiskTierHigh,
						PrimaryGroup: "team-alpha",
						Stages: []governance.ApprovalEscalationStage{
							{After: 10 * time.Minute, TargetGroup: "security-leads"},
						},
						FallbackTarget: "oncall-directors",
						FallbackAfter:  30 * time.Minute,
					},
					{
						RiskTier:     governance.RiskTierHigh,
						PrimaryGroup: "team-beta",
						Stages: []governance.ApprovalEscalationStage{
							{After: 15 * time.Minute, TargetGroup: "security-leads"},
						},
						FallbackTarget: "oncall-directors",
						FallbackAfter:  45 * time.Minute,
					},
				},
			},
		},
		{
			name:    "reject empty routes",
			policy:  governance.ApprovalEscalationPolicy{},
			wantErr: governance.ErrInvalidEscalationPolicy,
		},
		{
			name: "reject blank primary group",
			policy: governance.ApprovalEscalationPolicy{
				Routes: []governance.ApprovalEscalationRoute{
					{
						RiskTier:     governance.RiskTierHigh,
						PrimaryGroup: "   ",
						Stages: []governance.ApprovalEscalationStage{
							{After: 10 * time.Minute, TargetGroup: "security-leads"},
						},
					},
				},
			},
			wantErr: governance.ErrInvalidEscalationPolicy,
		},
		{
			name: "reject empty stages",
			policy: governance.ApprovalEscalationPolicy{
				Routes: []governance.ApprovalEscalationRoute{
					{
						RiskTier:     governance.RiskTierHigh,
						PrimaryGroup: "platform-oncall",
					},
				},
			},
			wantErr: governance.ErrInvalidEscalationPolicy,
		},
		{
			name: "reject empty target group",
			policy: governance.ApprovalEscalationPolicy{
				Routes: []governance.ApprovalEscalationRoute{
					{
						RiskTier:     governance.RiskTierHigh,
						PrimaryGroup: "platform-oncall",
						Stages: []governance.ApprovalEscalationStage{
							{After: 10 * time.Minute, TargetGroup: ""},
						},
					},
				},
			},
			wantErr: governance.ErrInvalidEscalationPolicy,
		},
		{
			name: "reject zero escalation window",
			policy: governance.ApprovalEscalationPolicy{
				Routes: []governance.ApprovalEscalationRoute{
					{
						RiskTier:     governance.RiskTierHigh,
						PrimaryGroup: "platform-oncall",
						Stages: []governance.ApprovalEscalationStage{
							{After: 0, TargetGroup: "security-leads"},
						},
					},
				},
			},
			wantErr: governance.ErrInvalidEscalationPolicy,
		},
		{
			name: "reject negative escalation window",
			policy: governance.ApprovalEscalationPolicy{
				Routes: []governance.ApprovalEscalationRoute{
					{
						RiskTier:     governance.RiskTierHigh,
						PrimaryGroup: "platform-oncall",
						Stages: []governance.ApprovalEscalationStage{
							{After: -5 * time.Second, TargetGroup: "security-leads"},
						},
					},
				},
			},
			wantErr: governance.ErrInvalidEscalationPolicy,
		},
		{
			name: "reject non-increasing stage windows",
			policy: governance.ApprovalEscalationPolicy{
				Routes: []governance.ApprovalEscalationRoute{
					{
						RiskTier:     governance.RiskTierHigh,
						PrimaryGroup: "platform-oncall",
						Stages: []governance.ApprovalEscalationStage{
							{After: 20 * time.Minute, TargetGroup: "security-leads"},
							{After: 20 * time.Minute, TargetGroup: "vp-engineering"},
						},
					},
				},
			},
			wantErr: governance.ErrInvalidEscalationPolicy,
		},
		{
			name: "reject window exceeding one year",
			policy: governance.ApprovalEscalationPolicy{
				Routes: []governance.ApprovalEscalationRoute{
					{
						RiskTier:     governance.RiskTierLow,
						PrimaryGroup: "platform-oncall",
						Stages: []governance.ApprovalEscalationStage{
							{After: 366 * 24 * time.Hour, TargetGroup: "security-leads"},
						},
					},
				},
			},
			wantErr: governance.ErrInvalidEscalationPolicy,
		},
		{
			name: "reject invalid risk tier",
			policy: governance.ApprovalEscalationPolicy{
				Routes: []governance.ApprovalEscalationRoute{
					{
						RiskTier:     governance.ActionRiskTier("extreme"),
						PrimaryGroup: "platform-oncall",
						Stages: []governance.ApprovalEscalationStage{
							{After: 10 * time.Minute, TargetGroup: "security-leads"},
						},
					},
				},
			},
			wantErr: governance.ErrInvalidEscalationPolicy,
		},
		{
			name: "reject invalid severity",
			policy: governance.ApprovalEscalationPolicy{
				Routes: []governance.ApprovalEscalationRoute{
					{
						RiskTier:     governance.RiskTierHigh,
						PrimaryGroup: "platform-oncall",
						Stages: []governance.ApprovalEscalationStage{
							{After: 10 * time.Minute, TargetGroup: "security-leads", Severity: sdkmodel.Severity("urgent")},
						},
					},
				},
			},
			wantErr: governance.ErrInvalidEscalationPolicy,
		},
		{
			name: "reject fallback_after without fallback_target",
			policy: governance.ApprovalEscalationPolicy{
				Routes: []governance.ApprovalEscalationRoute{
					{
						RiskTier:     governance.RiskTierHigh,
						PrimaryGroup: "platform-oncall",
						Stages: []governance.ApprovalEscalationStage{
							{After: 10 * time.Minute, TargetGroup: "security-leads"},
						},
						FallbackAfter: 20 * time.Minute,
					},
				},
			},
			wantErr: governance.ErrInvalidEscalationPolicy,
		},
		{
			name: "reject fallback_after not greater than final stage",
			policy: governance.ApprovalEscalationPolicy{
				Routes: []governance.ApprovalEscalationRoute{
					{
						RiskTier:     governance.RiskTierHigh,
						PrimaryGroup: "platform-oncall",
						Stages: []governance.ApprovalEscalationStage{
							{After: 20 * time.Minute, TargetGroup: "security-leads"},
						},
						FallbackTarget: "oncall-directors",
						FallbackAfter:  15 * time.Minute,
					},
				},
			},
			wantErr: governance.ErrInvalidEscalationPolicy,
		},
		{
			name: "reject duplicate route selectors",
			policy: governance.ApprovalEscalationPolicy{
				Routes: []governance.ApprovalEscalationRoute{
					{
						RiskTier:     governance.RiskTierHigh,
						PrimaryGroup: "platform-oncall",
						Stages:       []governance.ApprovalEscalationStage{{After: 10 * time.Minute, TargetGroup: "security-leads"}},
					},
					{
						RiskTier:     governance.RiskTierHigh,
						PrimaryGroup: "PLATFORM-ONCALL",
						Stages:       []governance.ApprovalEscalationStage{{After: 15 * time.Minute, TargetGroup: "vp-engineering"}},
					},
				},
			},
			wantErr: governance.ErrInvalidEscalationPolicy,
		},
		{
			name: "reject inline credential in group identifier",
			policy: governance.ApprovalEscalationPolicy{
				Routes: []governance.ApprovalEscalationRoute{
					{
						RiskTier:     governance.RiskTierHigh,
						PrimaryGroup: "platform-oncall",
						Stages: []governance.ApprovalEscalationStage{
							{After: 10 * time.Minute, TargetGroup: "group-token=secret-value"},
						},
					},
				},
			},
			wantErr: governance.ErrInvalidEscalationPolicy,
		},
		{
			name: "reject self-loop primary to primary",
			policy: governance.ApprovalEscalationPolicy{
				Routes: []governance.ApprovalEscalationRoute{
					{
						RiskTier:     governance.RiskTierHigh,
						PrimaryGroup: "platform-oncall",
						Stages: []governance.ApprovalEscalationStage{
							{After: 10 * time.Minute, TargetGroup: "platform-oncall"},
						},
					},
				},
			},
			wantErr:   governance.ErrInvalidEscalationPolicy,
			wantCycle: true,
		},
		{
			name: "reject intra-route cycle back to primary",
			policy: governance.ApprovalEscalationPolicy{
				Routes: []governance.ApprovalEscalationRoute{
					{
						RiskTier:     governance.RiskTierHigh,
						PrimaryGroup: "platform-oncall",
						Stages: []governance.ApprovalEscalationStage{
							{After: 10 * time.Minute, TargetGroup: "security-leads"},
							{After: 20 * time.Minute, TargetGroup: "Platform-Oncall"},
						},
					},
				},
			},
			wantErr:   governance.ErrInvalidEscalationPolicy,
			wantCycle: true,
		},
		{
			name: "reject duplicate stage target within route",
			policy: governance.ApprovalEscalationPolicy{
				Routes: []governance.ApprovalEscalationRoute{
					{
						RiskTier:     governance.RiskTierHigh,
						PrimaryGroup: "platform-oncall",
						Stages: []governance.ApprovalEscalationStage{
							{After: 10 * time.Minute, TargetGroup: "security-leads"},
							{After: 20 * time.Minute, TargetGroup: "security-leads"},
						},
					},
				},
			},
			wantErr:   governance.ErrInvalidEscalationPolicy,
			wantCycle: true,
		},
		{
			name: "reject fallback target cycling to primary",
			policy: governance.ApprovalEscalationPolicy{
				Routes: []governance.ApprovalEscalationRoute{
					{
						RiskTier:     governance.RiskTierHigh,
						PrimaryGroup: "platform-oncall",
						Stages: []governance.ApprovalEscalationStage{
							{After: 10 * time.Minute, TargetGroup: "security-leads"},
						},
						FallbackTarget: "platform-oncall",
						FallbackAfter:  20 * time.Minute,
					},
				},
			},
			wantErr:   governance.ErrInvalidEscalationPolicy,
			wantCycle: true,
		},
		{
			name: "reject cross-route two-node cycle",
			policy: governance.ApprovalEscalationPolicy{
				Routes: []governance.ApprovalEscalationRoute{
					{
						RiskTier:     governance.RiskTierHigh,
						PrimaryGroup: "group-alpha",
						Stages:       []governance.ApprovalEscalationStage{{After: 10 * time.Minute, TargetGroup: "group-beta"}},
					},
					{
						RiskTier:     governance.RiskTierHigh,
						PrimaryGroup: "group-beta",
						Stages:       []governance.ApprovalEscalationStage{{After: 10 * time.Minute, TargetGroup: "group-alpha"}},
					},
				},
			},
			wantErr:   governance.ErrInvalidEscalationPolicy,
			wantCycle: true,
		},
		{
			name: "reject cross-route three-node cycle",
			policy: governance.ApprovalEscalationPolicy{
				Routes: []governance.ApprovalEscalationRoute{
					{
						RiskTier:     governance.RiskTierHigh,
						PrimaryGroup: "group-a",
						Stages:       []governance.ApprovalEscalationStage{{After: 5 * time.Minute, TargetGroup: "group-b"}},
					},
					{
						RiskTier:     governance.RiskTierMedium,
						PrimaryGroup: "group-b",
						Stages:       []governance.ApprovalEscalationStage{{After: 5 * time.Minute, TargetGroup: "group-c"}},
					},
					{
						RiskTier:     governance.RiskTierLow,
						PrimaryGroup: "group-c",
						Stages:       []governance.ApprovalEscalationStage{{After: 5 * time.Minute, TargetGroup: "group-a"}},
					},
				},
			},
			wantErr:   governance.ErrInvalidEscalationPolicy,
			wantCycle: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eval, err := governance.NewApprovalEscalationEvaluator(tc.policy)
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if eval == nil {
					t.Fatal("expected non-nil evaluator")
				}
				// Canonicalization must be idempotent.
				canon1, err := tc.policy.Canonicalize()
				if err != nil {
					t.Fatalf("first Canonicalize failed: %v", err)
				}
				if _, err := canon1.Canonicalize(); err != nil {
					t.Fatalf("second Canonicalize failed: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error %v, got nil", tc.wantErr)
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("error %q does not match %v", err, tc.wantErr)
			}
			if tc.wantCycle && !errors.Is(err, governance.ErrEscalationPolicyCycle) {
				t.Fatalf("error %q does not match ErrEscalationPolicyCycle", err)
			}
			var polErr *governance.EscalationPolicyError
			if !errors.As(err, &polErr) {
				t.Fatalf("expected *EscalationPolicyError, got %T", err)
			}
		})
	}
}

func TestApprovalEscalationStageTransitionsAndFallbackRouting(t *testing.T) {
	policy := governance.ApprovalEscalationPolicy{
		Routes: []governance.ApprovalEscalationRoute{
			{
				RiskTier:     governance.RiskTierCritical,
				PrimaryGroup: "platform-oncall",
				Action:       "deploy.apply",
				Stages: []governance.ApprovalEscalationStage{
					{Name: "sec-review", After: 10 * time.Minute, TargetGroup: "security-leads"},
					{Name: "exec-review", After: 20 * time.Minute, TargetGroup: "vp-engineering"},
				},
				FallbackTarget: "breakglass-committee",
				FallbackAfter:  30 * time.Minute,
			},
			{
				RiskTier:     governance.RiskTierHigh,
				PrimaryGroup: "platform-oncall",
				Stages: []governance.ApprovalEscalationStage{
					{Name: "secondary", After: 15 * time.Minute, TargetGroup: "sre-leads"},
				},
				FallbackTarget: "oncall-directors",
			},
			{
				PrimaryGroup: "platform-oncall",
				Stages: []governance.ApprovalEscalationStage{
					{Name: "default-secondary", After: 25 * time.Minute, TargetGroup: "eng-managers"},
				},
			},
		},
	}

	eval, err := governance.NewApprovalEscalationEvaluator(policy)
	if err != nil {
		t.Fatalf("NewApprovalEscalationEvaluator: %v", err)
	}

	t0 := model.NewTimestamp(baseTime)
	exp := model.NewTimestamp(baseTime.Add(2 * time.Hour))

	cases := []struct {
		name           string
		in             governance.ApprovalEscalationInput
		now            model.Timestamp
		wantOutcome    governance.ApprovalEscalationOutcome
		wantEscalate   bool
		wantStage      int
		wantPriorStage int
		wantFrom       string
		wantTarget     string
		wantFallback   bool
		wantTerminal   bool
		wantNext       string
		wantSeverity   sdkmodel.Severity
	}{
		{
			name: "within first escalation window",
			in: governance.ApprovalEscalationInput{
				ApprovalID:   "appr-1",
				Action:       "deploy.apply",
				Status:       "pending",
				RiskTier:     governance.RiskTierCritical,
				PrimaryGroup: "platform-oncall",
				CreatedAt:    t0,
				ExpiresAt:    exp,
			},
			now:          model.NewTimestamp(baseTime.Add(9*time.Minute + 59*time.Second)),
			wantOutcome:  governance.EscalationOutcomeWithinWindow,
			wantEscalate: false,
			wantStage:    0,
			wantTarget:   "platform-oncall",
			wantNext:     model.NewTimestamp(baseTime.Add(10 * time.Minute)).String(),
		},
		{
			name: "exact stage 1 boundary transitions from primary to secondary",
			in: governance.ApprovalEscalationInput{
				ApprovalID:   "appr-2",
				Action:       "deploy.apply",
				Status:       "pending",
				RiskTier:     governance.RiskTierCritical,
				PrimaryGroup: "platform-oncall",
				CreatedAt:    t0,
				ExpiresAt:    exp,
			},
			now:            model.NewTimestamp(baseTime.Add(10 * time.Minute)),
			wantOutcome:    governance.EscalationOutcomeEscalated,
			wantEscalate:   true,
			wantStage:      1,
			wantPriorStage: 0,
			wantFrom:       "platform-oncall",
			wantTarget:     "security-leads",
			wantFallback:   false,
			wantTerminal:   false,
			wantNext:       model.NewTimestamp(baseTime.Add(20 * time.Minute)).String(),
			wantSeverity:   sdkmodel.SeverityCritical,
		},
		{
			name: "stage 1 advances to stage 2",
			in: governance.ApprovalEscalationInput{
				ApprovalID:         "appr-3",
				Action:             "deploy.apply",
				Status:             "pending",
				RiskTier:           governance.RiskTierCritical,
				PrimaryGroup:       "platform-oncall",
				CreatedAt:          t0,
				ExpiresAt:          exp,
				EscalatedAt:        model.NewTimestamp(baseTime.Add(10 * time.Minute)),
				LastEscalatedStage: 1,
			},
			now:            model.NewTimestamp(baseTime.Add(21 * time.Minute)),
			wantOutcome:    governance.EscalationOutcomeEscalated,
			wantEscalate:   true,
			wantStage:      2,
			wantPriorStage: 1,
			wantFrom:       "security-leads",
			wantTarget:     "vp-engineering",
			wantFallback:   false,
			wantTerminal:   false,
			wantNext:       model.NewTimestamp(baseTime.Add(30 * time.Minute)).String(),
			wantSeverity:   sdkmodel.SeverityCritical,
		},
		{
			name: "stage 2 advances to timed fallback target",
			in: governance.ApprovalEscalationInput{
				ApprovalID:         "appr-4",
				Action:             "deploy.apply",
				Status:             "pending",
				RiskTier:           governance.RiskTierCritical,
				PrimaryGroup:       "platform-oncall",
				CreatedAt:          t0,
				ExpiresAt:          exp,
				EscalatedAt:        model.NewTimestamp(baseTime.Add(21 * time.Minute)),
				LastEscalatedStage: 2,
			},
			now:            model.NewTimestamp(baseTime.Add(35 * time.Minute)),
			wantOutcome:    governance.EscalationOutcomeEscalated,
			wantEscalate:   true,
			wantStage:      3,
			wantPriorStage: 2,
			wantFrom:       "vp-engineering",
			wantTarget:     "breakglass-committee",
			wantFallback:   true,
			wantTerminal:   true,
			wantNext:       "",
			wantSeverity:   sdkmodel.SeverityCritical,
		},
		{
			name: "delayed sweep jumps directly from primary to stage 2",
			in: governance.ApprovalEscalationInput{
				ApprovalID:   "appr-5",
				Action:       "deploy.apply",
				Status:       "pending",
				RiskTier:     governance.RiskTierCritical,
				PrimaryGroup: "platform-oncall",
				CreatedAt:    t0,
				ExpiresAt:    exp,
			},
			now:            model.NewTimestamp(baseTime.Add(25 * time.Minute)),
			wantOutcome:    governance.EscalationOutcomeEscalated,
			wantEscalate:   true,
			wantStage:      2,
			wantPriorStage: 0,
			wantFrom:       "platform-oncall",
			wantTarget:     "vp-engineering",
			wantFallback:   false,
			wantTerminal:   false,
			wantNext:       model.NewTimestamp(baseTime.Add(30 * time.Minute)).String(),
			wantSeverity:   sdkmodel.SeverityCritical,
		},
		{
			name: "tier-scoped route wins over wildcard when action is different",
			in: governance.ApprovalEscalationInput{
				ApprovalID:   "appr-6",
				Action:       "mcp.tool.call",
				Status:       "pending",
				PrimaryGroup: "platform-oncall",
				CreatedAt:    t0,
				ExpiresAt:    exp,
			},
			now:            model.NewTimestamp(baseTime.Add(16 * time.Minute)),
			wantOutcome:    governance.EscalationOutcomeEscalated,
			wantEscalate:   true,
			wantStage:      1,
			wantPriorStage: 0,
			wantFrom:       "platform-oncall",
			wantTarget:     "sre-leads",
			wantFallback:   false,
			wantTerminal:   true,
			wantNext:       "",
			wantSeverity:   sdkmodel.SeverityHigh,
		},
		{
			name: "wildcard tier route handles low risk tier",
			in: governance.ApprovalEscalationInput{
				ApprovalID:   "appr-7",
				Action:       "docs.publish",
				Status:       "pending",
				RiskTier:     governance.RiskTierLow,
				PrimaryGroup: "platform-oncall",
				CreatedAt:    t0,
				ExpiresAt:    exp,
			},
			now:            model.NewTimestamp(baseTime.Add(26 * time.Minute)),
			wantOutcome:    governance.EscalationOutcomeEscalated,
			wantEscalate:   true,
			wantStage:      1,
			wantPriorStage: 0,
			wantFrom:       "platform-oncall",
			wantTarget:     "eng-managers",
			wantTerminal:   true,
			wantSeverity:   sdkmodel.SeverityHigh,
		},
		{
			name: "escalate_at anchor works when created_at is absent",
			in: governance.ApprovalEscalationInput{
				ApprovalID:   "appr-8",
				Action:       "mcp.tool.call",
				Status:       "pending",
				RiskTier:     governance.RiskTierHigh,
				PrimaryGroup: "platform-oncall",
				EscalateAt:   model.NewTimestamp(baseTime.Add(15 * time.Minute)),
				ExpiresAt:    exp,
			},
			now:            model.NewTimestamp(baseTime.Add(15 * time.Minute)),
			wantOutcome:    governance.EscalationOutcomeEscalated,
			wantEscalate:   true,
			wantStage:      1,
			wantPriorStage: 0,
			wantFrom:       "platform-oncall",
			wantTarget:     "sre-leads",
			wantTerminal:   true,
			wantSeverity:   sdkmodel.SeverityHigh,
		},
		{
			name: "unmatched primary group returns no_route",
			in: governance.ApprovalEscalationInput{
				ApprovalID:   "appr-9",
				Action:       "deploy.apply",
				Status:       "pending",
				RiskTier:     governance.RiskTierCritical,
				PrimaryGroup: "unconfigured-group",
				CreatedAt:    t0,
				ExpiresAt:    exp,
			},
			now:          model.NewTimestamp(baseTime.Add(40 * time.Minute)),
			wantOutcome:  governance.EscalationOutcomeNoRoute,
			wantEscalate: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := eval.Evaluate(tc.in, tc.now)
			if got.Outcome != tc.wantOutcome {
				t.Fatalf("Outcome = %q, want %q", got.Outcome, tc.wantOutcome)
			}
			if got.ShouldEscalate != tc.wantEscalate {
				t.Fatalf("ShouldEscalate = %v, want %v", got.ShouldEscalate, tc.wantEscalate)
			}
			if got.Stage != tc.wantStage {
				t.Fatalf("Stage = %d, want %d", got.Stage, tc.wantStage)
			}
			if got.PriorStage != tc.wantPriorStage {
				t.Fatalf("PriorStage = %d, want %d", got.PriorStage, tc.wantPriorStage)
			}
			if got.FromGroup != tc.wantFrom {
				t.Fatalf("FromGroup = %q, want %q", got.FromGroup, tc.wantFrom)
			}
			if got.TargetGroup != tc.wantTarget {
				t.Fatalf("TargetGroup = %q, want %q", got.TargetGroup, tc.wantTarget)
			}
			if got.IsFallback != tc.wantFallback {
				t.Fatalf("IsFallback = %v, want %v", got.IsFallback, tc.wantFallback)
			}
			if got.IsTerminalStage != tc.wantTerminal {
				t.Fatalf("IsTerminalStage = %v, want %v", got.IsTerminalStage, tc.wantTerminal)
			}
			if got.NextEscalationAt != tc.wantNext {
				t.Fatalf("NextEscalationAt = %q, want %q", got.NextEscalationAt, tc.wantNext)
			}
			if tc.wantSeverity != "" && got.Severity != tc.wantSeverity {
				t.Fatalf("Severity = %q, want %q", got.Severity, tc.wantSeverity)
			}
			if got.ShouldEscalate {
				meta := got.AuditMeta()
				if meta["target_group"] != tc.wantTarget || meta["from_group"] != tc.wantFrom || meta["stage"] != tc.wantStage {
					t.Fatalf("unexpected AuditMeta = %+v", meta)
				}
				if meta["escalated_at"] != tc.now.String() {
					t.Fatalf("AuditMeta escalated_at = %v, want %s", meta["escalated_at"], tc.now.String())
				}
			}
		})
	}
}

func TestApprovalEscalationIdempotency(t *testing.T) {
	eval, err := governance.NewApprovalEscalationEvaluator(governance.ApprovalEscalationPolicy{
		Routes: []governance.ApprovalEscalationRoute{
			{
				RiskTier:     governance.RiskTierHigh,
				PrimaryGroup: "platform-oncall",
				Stages: []governance.ApprovalEscalationStage{
					{Name: "tier2", After: 10 * time.Minute, TargetGroup: "security-leads"},
					{Name: "tier3", After: 20 * time.Minute, TargetGroup: "vp-engineering"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("NewApprovalEscalationEvaluator: %v", err)
	}

	t0 := model.NewTimestamp(baseTime)
	exp := model.NewTimestamp(baseTime.Add(2 * time.Hour))

	cases := []struct {
		name        string
		in          governance.ApprovalEscalationInput
		now         model.Timestamp
		wantOutcome governance.ApprovalEscalationOutcome
		wantStage   int
		wantTarget  string
	}{
		{
			name: "already escalated at same stage via LastEscalatedStage",
			in: governance.ApprovalEscalationInput{
				ApprovalID:         "appr-idem-1",
				Action:             "deploy",
				Status:             "pending",
				RiskTier:           governance.RiskTierHigh,
				PrimaryGroup:       "platform-oncall",
				CreatedAt:          t0,
				ExpiresAt:          exp,
				EscalatedAt:        model.NewTimestamp(baseTime.Add(11 * time.Minute)),
				LastEscalatedStage: 1,
			},
			now:         model.NewTimestamp(baseTime.Add(15 * time.Minute)),
			wantOutcome: governance.EscalationOutcomeAlreadyEscalated,
			wantStage:   1,
			wantTarget:  "security-leads",
		},
		{
			name: "already escalated inferred solely from persisted EscalatedAt",
			in: governance.ApprovalEscalationInput{
				ApprovalID:   "appr-idem-2",
				Action:       "deploy",
				Status:       "pending",
				RiskTier:     governance.RiskTierHigh,
				PrimaryGroup: "platform-oncall",
				CreatedAt:    t0,
				ExpiresAt:    exp,
				EscalatedAt:  model.NewTimestamp(baseTime.Add(12 * time.Minute)),
			},
			now:         model.NewTimestamp(baseTime.Add(19 * time.Minute)),
			wantOutcome: governance.EscalationOutcomeAlreadyEscalated,
			wantStage:   1,
			wantTarget:  "security-leads",
		},
		{
			name: "legacy EscalatedAt stamped before stage 1 still prevents double-escalation",
			in: governance.ApprovalEscalationInput{
				ApprovalID:   "appr-idem-3",
				Action:       "deploy",
				Status:       "pending",
				RiskTier:     governance.RiskTierHigh,
				PrimaryGroup: "platform-oncall",
				CreatedAt:    t0,
				ExpiresAt:    exp,
				EscalatedAt:  model.NewTimestamp(baseTime.Add(5 * time.Minute)),
			},
			now:         model.NewTimestamp(baseTime.Add(15 * time.Minute)),
			wantOutcome: governance.EscalationOutcomeAlreadyEscalated,
			wantStage:   1,
			wantTarget:  "security-leads",
		},
		{
			name: "already at terminal stage never double-escalates",
			in: governance.ApprovalEscalationInput{
				ApprovalID:   "appr-idem-4",
				Action:       "deploy",
				Status:       "pending",
				RiskTier:     governance.RiskTierHigh,
				PrimaryGroup: "platform-oncall",
				CreatedAt:    t0,
				ExpiresAt:    exp,
				EscalatedAt:  model.NewTimestamp(baseTime.Add(22 * time.Minute)),
			},
			now:         model.NewTimestamp(baseTime.Add(60 * time.Minute)),
			wantOutcome: governance.EscalationOutcomeAlreadyEscalated,
			wantStage:   2,
			wantTarget:  "vp-engineering",
		},
		{
			name: "approved request is terminal and never escalates",
			in: governance.ApprovalEscalationInput{
				ApprovalID:   "appr-term-1",
				Action:       "deploy",
				Status:       "approved",
				RiskTier:     governance.RiskTierHigh,
				PrimaryGroup: "platform-oncall",
				CreatedAt:    t0,
				ExpiresAt:    exp,
			},
			now:         model.NewTimestamp(baseTime.Add(30 * time.Minute)),
			wantOutcome: governance.EscalationOutcomeTerminal,
		},
		{
			name: "rejected request is terminal and never escalates",
			in: governance.ApprovalEscalationInput{
				ApprovalID:   "appr-term-2",
				Action:       "deploy",
				Status:       "rejected",
				RiskTier:     governance.RiskTierHigh,
				PrimaryGroup: "platform-oncall",
				CreatedAt:    t0,
				ExpiresAt:    exp,
			},
			now:         model.NewTimestamp(baseTime.Add(30 * time.Minute)),
			wantOutcome: governance.EscalationOutcomeTerminal,
		},
		{
			name: "canceled request is terminal and never escalates",
			in: governance.ApprovalEscalationInput{
				ApprovalID:   "appr-term-3",
				Action:       "deploy",
				Status:       "canceled",
				RiskTier:     governance.RiskTierHigh,
				PrimaryGroup: "platform-oncall",
				CreatedAt:    t0,
				ExpiresAt:    exp,
			},
			now:         model.NewTimestamp(baseTime.Add(30 * time.Minute)),
			wantOutcome: governance.EscalationOutcomeTerminal,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := eval.Evaluate(tc.in, tc.now)
			if got.Outcome != tc.wantOutcome {
				t.Fatalf("Outcome = %q, want %q", got.Outcome, tc.wantOutcome)
			}
			if got.ShouldEscalate {
				t.Fatalf("ShouldEscalate = true, want false (idempotent/terminal)")
			}
			if got.Stage != tc.wantStage {
				t.Fatalf("Stage = %d, want %d", got.Stage, tc.wantStage)
			}
			if got.TargetGroup != tc.wantTarget {
				t.Fatalf("TargetGroup = %q, want %q", got.TargetGroup, tc.wantTarget)
			}
		})
	}
}

func TestApprovalEscalationExpiryPrecedence(t *testing.T) {
	eval, err := governance.NewApprovalEscalationEvaluator(governance.ApprovalEscalationPolicy{
		Routes: []governance.ApprovalEscalationRoute{
			{
				RiskTier:     governance.RiskTierCritical,
				PrimaryGroup: "platform-oncall",
				Stages: []governance.ApprovalEscalationStage{
					{Name: "tier2", After: 10 * time.Minute, TargetGroup: "security-leads"},
					{Name: "tier3", After: 20 * time.Minute, TargetGroup: "vp-engineering"},
				},
				FallbackTarget: "breakglass-committee",
				FallbackAfter:  30 * time.Minute,
			},
		},
	})
	if err != nil {
		t.Fatalf("NewApprovalEscalationEvaluator: %v", err)
	}

	t0 := model.NewTimestamp(baseTime)

	cases := []struct {
		name          string
		in            governance.ApprovalEscalationInput
		now           model.Timestamp
		wantOutcome   governance.ApprovalEscalationOutcome
		wantExpire    bool
		wantEscalate  bool
		wantNext      string
		wantEffStatus string
		wantTarget    string
		wantStage     int
	}{
		{
			name: "at exact expiry boundary expiry wins over un-escalated stages",
			in: governance.ApprovalEscalationInput{
				ApprovalID:   "appr-exp-1",
				Action:       "deploy.apply",
				Status:       "pending",
				RiskTier:     governance.RiskTierCritical,
				PrimaryGroup: "platform-oncall",
				CreatedAt:    t0,
				ExpiresAt:    model.NewTimestamp(baseTime.Add(30 * time.Minute)),
			},
			now:           model.NewTimestamp(baseTime.Add(30 * time.Minute)),
			wantOutcome:   governance.EscalationOutcomeExpired,
			wantExpire:    true,
			wantEscalate:  false,
			wantEffStatus: "expired",
		},
		{
			name: "past expiry boundary expiry wins even when already escalated earlier",
			in: governance.ApprovalEscalationInput{
				ApprovalID:         "appr-exp-2",
				Action:             "deploy.apply",
				Status:             "pending",
				RiskTier:           governance.RiskTierCritical,
				PrimaryGroup:       "platform-oncall",
				CreatedAt:          t0,
				EscalatedAt:        model.NewTimestamp(baseTime.Add(11 * time.Minute)),
				LastEscalatedStage: 1,
				ExpiresAt:          model.NewTimestamp(baseTime.Add(25 * time.Minute)),
			},
			now:           model.NewTimestamp(baseTime.Add(40 * time.Minute)),
			wantOutcome:   governance.EscalationOutcomeExpired,
			wantExpire:    true,
			wantEscalate:  false,
			wantEffStatus: "expired",
		},
		{
			name: "escalates stage 1 before expiry and omits next escalation at or after expiry",
			in: governance.ApprovalEscalationInput{
				ApprovalID:   "appr-exp-3",
				Action:       "deploy.apply",
				Status:       "pending",
				RiskTier:     governance.RiskTierCritical,
				PrimaryGroup: "platform-oncall",
				CreatedAt:    t0,
				ExpiresAt:    model.NewTimestamp(baseTime.Add(20 * time.Minute)),
			},
			now:           model.NewTimestamp(baseTime.Add(12 * time.Minute)),
			wantOutcome:   governance.EscalationOutcomeEscalated,
			wantExpire:    false,
			wantEscalate:  true,
			wantEffStatus: "pending",
			wantTarget:    "security-leads",
			wantStage:     1,
			wantNext:      "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := eval.Evaluate(tc.in, tc.now)
			if got.Outcome != tc.wantOutcome {
				t.Fatalf("Outcome = %q, want %q", got.Outcome, tc.wantOutcome)
			}
			if got.ShouldExpire != tc.wantExpire {
				t.Fatalf("ShouldExpire = %v, want %v", got.ShouldExpire, tc.wantExpire)
			}
			if got.ShouldEscalate != tc.wantEscalate {
				t.Fatalf("ShouldEscalate = %v, want %v", got.ShouldEscalate, tc.wantEscalate)
			}
			if got.EffectiveStatus != tc.wantEffStatus {
				t.Fatalf("EffectiveStatus = %q, want %q", got.EffectiveStatus, tc.wantEffStatus)
			}
			if got.TargetGroup != tc.wantTarget {
				t.Fatalf("TargetGroup = %q, want %q", got.TargetGroup, tc.wantTarget)
			}
			if got.Stage != tc.wantStage {
				t.Fatalf("Stage = %d, want %d", got.Stage, tc.wantStage)
			}
			if got.NextEscalationAt != tc.wantNext {
				t.Fatalf("NextEscalationAt = %q, want %q", got.NextEscalationAt, tc.wantNext)
			}
		})
	}
}

func TestSweepApprovalsWithRoutingEndToEnd(t *testing.T) {
	h := newHarnessWith(t, harnessOpts{storeSharesClock: true})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme-routing")
	_, editor := h.roleUser(admin, tenant, "ed@x.io", "editor")

	created := h.createApproval(editor, tenant, map[string]any{
		"action":              "deploy",
		"subject_kind":        "deployment",
		"subject_ref":         "prod-eu",
		"escalate_in_seconds": 30,
		"expires_in_seconds":  120,
	})
	if created.code != http.StatusCreated {
		t.Fatalf("create approval = %d %s", created.code, created.raw)
	}
	approvalID := created.body["id"].(string)

	eval, err := governance.NewApprovalEscalationEvaluator(governance.ApprovalEscalationPolicy{
		Routes: []governance.ApprovalEscalationRoute{
			{
				RiskTier:     governance.RiskTierHigh,
				PrimaryGroup: "platform-oncall",
				Stages: []governance.ApprovalEscalationStage{
					{Name: "secondary", After: 30 * time.Second, TargetGroup: "security-leads"},
				},
				FallbackTarget: "oncall-directors",
				FallbackAfter:  60 * time.Second,
			},
		},
	})
	if err != nil {
		t.Fatalf("NewApprovalEscalationEvaluator: %v", err)
	}

	opts := governance.ApprovalEscalationSweepOptions{
		Evaluator:              eval,
		DefaultPrimaryGroup:    "platform-oncall",
		IncludeAuxiliarySweeps: true,
	}

	// Before first window: no escalation, no expiry.
	h.clk.advance(10 * time.Second)
	rep, err := h.gov.SweepApprovalsWithRouting(context.Background(), tenant, opts)
	if err != nil {
		t.Fatalf("sweep 1: %v", err)
	}
	if rep.Scanned != 1 || rep.Escalated != 0 || rep.Expired != 0 || len(rep.Transitions) != 0 {
		t.Fatalf("sweep 1 unexpected report: %+v", rep)
	}

	// Cross Stage 1 at +31s.
	h.clk.advance(21 * time.Second)
	rep, err = h.gov.SweepApprovalsWithRouting(context.Background(), tenant, opts)
	if err != nil {
		t.Fatalf("sweep 2: %v", err)
	}
	if rep.Escalated != 1 || rep.Expired != 0 || len(rep.Transitions) != 1 {
		t.Fatalf("sweep 2 unexpected report: %+v", rep)
	}
	if tr := rep.Transitions[0]; tr.Stage != 1 || tr.FromGroup != "platform-oncall" || tr.TargetGroup != "security-leads" || tr.IsFallback {
		t.Fatalf("sweep 2 transition = %+v", tr)
	}

	// Repeat sweep at +40s: idempotent, never double-escalates.
	h.clk.advance(9 * time.Second)
	rep, err = h.gov.SweepApprovalsWithRouting(context.Background(), tenant, opts)
	if err != nil {
		t.Fatalf("sweep 3: %v", err)
	}
	if rep.Escalated != 0 || rep.Expired != 0 || len(rep.Transitions) != 0 {
		t.Fatalf("sweep 3 must be idempotent, got %+v", rep)
	}

	// Cross Stage 2 (fallback) at +65s.
	h.clk.advance(25 * time.Second)
	rep, err = h.gov.SweepApprovalsWithRouting(context.Background(), tenant, opts)
	if err != nil {
		t.Fatalf("sweep 4: %v", err)
	}
	if rep.Escalated != 1 || rep.Expired != 0 || len(rep.Transitions) != 1 {
		t.Fatalf("sweep 4 unexpected report: %+v", rep)
	}
	if tr := rep.Transitions[0]; tr.Stage != 2 || tr.PriorStage != 1 || tr.FromGroup != "security-leads" || tr.TargetGroup != "oncall-directors" || !tr.IsFallback || !tr.IsTerminalStage {
		t.Fatalf("sweep 4 transition = %+v", tr)
	}

	// Repeat sweep at +75s: still idempotent at terminal stage.
	h.clk.advance(10 * time.Second)
	rep, err = h.gov.SweepApprovalsWithRouting(context.Background(), tenant, opts)
	if err != nil {
		t.Fatalf("sweep 5: %v", err)
	}
	if rep.Escalated != 0 || rep.Expired != 0 || len(rep.Transitions) != 0 {
		t.Fatalf("sweep 5 must be idempotent, got %+v", rep)
	}

	// Cross expiry at +125s: expires cleanly and leaves pending set.
	h.clk.advance(50 * time.Second)
	rep, err = h.gov.SweepApprovalsWithRouting(context.Background(), tenant, opts)
	if err != nil {
		t.Fatalf("sweep 6: %v", err)
	}
	if rep.Escalated != 0 || rep.Expired != 1 || len(rep.Transitions) != 0 {
		t.Fatalf("sweep 6 expected expiry only, got %+v", rep)
	}

	// Verify structured audit metadata recorded in the tenant ledger.
	var routedEvents []map[string]any
	if err := h.st.View(context.Background(), tenant, func(sc store.Scope) error {
		walker, ok := sc.Audit().(store.CanonicalWalker)
		if !ok {
			t.Fatal("audit store does not support CanonicalWalker")
		}
		return walker.WalkCanonical(context.Background(), 1, func(e model.AuditEvent, canonical string, _ []byte) error {
			if e.Action != governance.AuditActionApprovalEscalationRouted || e.TargetID.String() != approvalID {
				return nil
			}
			var meta map[string]any
			if err := json.Unmarshal([]byte(canonical), &meta); err != nil {
				return err
			}
			routedEvents = append(routedEvents, meta)
			return nil
		})
	}); err != nil {
		t.Fatalf("walk canonical audit: %v", err)
	}
	if len(routedEvents) != 2 {
		t.Fatalf("expected 2 routed escalation audit events, got %d (%+v)", len(routedEvents), routedEvents)
	}
	if routedEvents[0]["target_group"] != "security-leads" || routedEvents[0]["stage"] != float64(1) {
		t.Fatalf("stage 1 audit meta = %+v", routedEvents[0])
	}
	if routedEvents[1]["target_group"] != "oncall-directors" || routedEvents[1]["stage"] != float64(2) || routedEvents[1]["fallback"] != true {
		t.Fatalf("stage 2 audit meta = %+v", routedEvents[1])
	}

	// Verify emitted findings: 2 escalations + 1 expiry.
	escFindings, expFindings := 0, 0
	for _, f := range h.host.findings() {
		switch f.Kind {
		case "governance_approval_escalated":
			escFindings++
		case "governance_approval_expired":
			expFindings++
		}
	}
	if escFindings != 2 || expFindings != 1 {
		t.Fatalf("findings count = (escalated=%d, expired=%d), want (2, 1)", escFindings, expFindings)
	}
}

func TestSweepApprovalsWithRoutingExpiryPrecedenceEndToEnd(t *testing.T) {
	h := newHarnessWith(t, harnessOpts{storeSharesClock: true})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme-expiry-first")
	_, editor := h.roleUser(admin, tenant, "ed@x.io", "editor")

	created := h.createApproval(editor, tenant, map[string]any{
		"action":              "deploy",
		"subject_kind":        "deployment",
		"subject_ref":         "prod-us",
		"escalate_in_seconds": 30,
		"expires_in_seconds":  60,
	})
	if created.code != http.StatusCreated {
		t.Fatalf("create approval = %d %s", created.code, created.raw)
	}
	approvalID := created.body["id"].(string)

	eval, err := governance.NewApprovalEscalationEvaluator(governance.ApprovalEscalationPolicy{
		Routes: []governance.ApprovalEscalationRoute{
			{
				RiskTier:     governance.RiskTierHigh,
				PrimaryGroup: "platform-oncall",
				Stages: []governance.ApprovalEscalationStage{
					{After: 30 * time.Second, TargetGroup: "security-leads"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("NewApprovalEscalationEvaluator: %v", err)
	}

	// Jump straight past both escalation (30s) and expiry (60s).
	h.clk.advance(65 * time.Second)

	rep, err := h.gov.SweepApprovalsWithRouting(context.Background(), tenant, governance.ApprovalEscalationSweepOptions{
		Evaluator:           eval,
		DefaultPrimaryGroup: "platform-oncall",
	})
	if err != nil {
		t.Fatalf("SweepApprovalsWithRouting: %v", err)
	}
	if rep.Expired != 1 || rep.Escalated != 0 || len(rep.Transitions) != 0 {
		t.Fatalf("expiry must take precedence over escalation, got %+v", rep)
	}

	// Confirm zero escalation findings and zero routed escalation audit events.
	for _, f := range h.host.findings() {
		if f.Kind == "governance_approval_escalated" {
			t.Fatalf("expired approval must not emit escalation finding: %+v", f)
		}
	}
	for _, act := range h.auditActions(tenant) {
		if act == governance.AuditActionApprovalEscalationRouted {
			t.Fatalf("expired approval must not record %s audit event", governance.AuditActionApprovalEscalationRouted)
		}
	}

	// Confirm the approval reads as expired and never escalated.
	got := h.do("GET", govPath+"/approvals/"+approvalID, admin, nil, tenantHdr(tenant))
	if got.code != http.StatusOK || got.body["status"] != "expired" || got.body["escalated"] != false {
		t.Fatalf("approval state = %d %s", got.code, got.raw)
	}
}

func TestBackgroundSweepRunnerConfigValidation(t *testing.T) {
	noopTenants := func(context.Context) ([]model.TenantID, error) { return nil, nil }
	noopSweep := func(context.Context, model.TenantID) (governance.ApprovalEscalationSweepReport, error) {
		return governance.ApprovalEscalationSweepReport{}, nil
	}

	cases := []struct {
		name string
		mod  *governance.Module
		cfg  governance.BackgroundSweepConfig
	}{
		{
			name: "missing Tenants provider",
			cfg:  governance.BackgroundSweepConfig{SweepTenant: noopSweep},
		},
		{
			name: "missing both module and SweepTenant",
			cfg:  governance.BackgroundSweepConfig{Tenants: noopTenants},
		},
		{
			name: "negative interval",
			cfg:  governance.BackgroundSweepConfig{Tenants: noopTenants, SweepTenant: noopSweep, Interval: -time.Second},
		},
		{
			name: "negative per-tenant timeout",
			cfg:  governance.BackgroundSweepConfig{Tenants: noopTenants, SweepTenant: noopSweep, PerTenantTimeout: -time.Second},
		},
		{
			name: "negative max tenants per tick",
			cfg:  governance.BackgroundSweepConfig{Tenants: noopTenants, SweepTenant: noopSweep, MaxTenantsPerTick: -1},
		},
		{
			name: "negative max ticks",
			cfg:  governance.BackgroundSweepConfig{Tenants: noopTenants, SweepTenant: noopSweep, MaxTicks: -1},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := governance.NewBackgroundSweepRunner(tc.mod, tc.cfg)
			if !errors.Is(err, governance.ErrInvalidSweepRunnerConfig) {
				t.Fatalf("err = %v, want ErrInvalidSweepRunnerConfig", err)
			}
		})
	}
}

func TestBackgroundSweepRunnerGracefulStopAndBounds(t *testing.T) {
	t1 := model.NewTenantID()
	t2 := model.NewTenantID()
	t3 := model.NewTenantID()

	var (
		mu          sync.Mutex
		sweptOrder  []model.TenantID
		tickCount   atomic.Int64
		firstTickCh = make(chan struct{})
	)
	var closeOnce sync.Once

	runner, err := governance.NewBackgroundSweepRunner(nil, governance.BackgroundSweepConfig{
		Interval:          10 * time.Millisecond,
		PerTenantTimeout:  time.Second,
		MaxTenantsPerTick: 2,
		RunImmediately:    true,
		Tenants: func(context.Context) ([]model.TenantID, error) {
			// Includes zero, system, duplicate, and > MaxTenantsPerTick tenants.
			return []model.TenantID{"", model.SystemTenantID, t1, t1, t2, t3}, nil
		},
		SweepTenant: func(ctx context.Context, tenant model.TenantID) (governance.ApprovalEscalationSweepReport, error) {
			mu.Lock()
			sweptOrder = append(sweptOrder, tenant)
			mu.Unlock()
			return governance.ApprovalEscalationSweepReport{Scanned: 1, Escalated: 1}, nil
		},
		OnTickComplete: func(summary governance.BackgroundSweepTickSummary) {
			tickCount.Add(1)
			if !summary.TenantsTruncated || summary.TenantsListed != 3 || summary.TenantsSwept != 2 {
				t.Errorf("unexpected bounded tick summary: %+v", summary)
			}
			closeOnce.Do(func() { close(firstTickCh) })
		},
	})
	if err != nil {
		t.Fatalf("NewBackgroundSweepRunner: %v", err)
	}

	// Stopping an idle runner is a safe no-op.
	if err := runner.Stop(context.Background()); err != nil {
		t.Fatalf("idle Stop: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := runner.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := runner.Start(ctx); !errors.Is(err, governance.ErrSweepRunnerAlreadyRunning) {
		t.Fatalf("duplicate Start = %v, want ErrSweepRunnerAlreadyRunning", err)
	}

	select {
	case <-firstTickCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial background sweep tick")
	}

	stopCtx, stopCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer stopCancel()
	if err := runner.Stop(stopCtx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if runner.Running() {
		t.Fatal("runner must report Running() == false after Stop")
	}
	// Second Stop is idempotent.
	if err := runner.Stop(stopCtx); err != nil {
		t.Fatalf("second Stop: %v", err)
	}

	stats := runner.Stats()
	if tickCount.Load() < 1 || stats.Ticks < 1 || stats.TenantsSwept < 2 || stats.Escalated < 2 || stats.Errors != 0 || stats.Panics != 0 {
		t.Fatalf("unexpected stats after Stop (tickCount=%d): %+v", tickCount.Load(), stats)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(sweptOrder) < 2 || sweptOrder[0] != t1 || sweptOrder[1] != t2 {
		t.Fatalf("first tick swept = %v, want prefix [%s %s]", sweptOrder, t1, t2)
	}
	for _, seen := range sweptOrder {
		if seen.IsZero() || seen.IsSystem() {
			t.Fatalf("bounded runner must never sweep zero/system tenant %q", seen)
		}
	}
}

func TestBackgroundSweepRunnerContextCancellationAndMaxTicks(t *testing.T) {
	t1 := model.NewTenantID()

	// Part 1: MaxTicks automatically terminates the loop cleanly.
	runner, err := governance.NewBackgroundSweepRunner(nil, governance.BackgroundSweepConfig{
		Interval:       5 * time.Millisecond,
		MaxTicks:       2,
		RunImmediately: true,
		Tenants:        func(context.Context) ([]model.TenantID, error) { return []model.TenantID{t1}, nil },
		SweepTenant: func(context.Context, model.TenantID) (governance.ApprovalEscalationSweepReport, error) {
			return governance.ApprovalEscalationSweepReport{Scanned: 1}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewBackgroundSweepRunner: %v", err)
	}
	if err := runner.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	select {
	case <-runner.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for MaxTicks auto-stop")
	}
	if got := runner.Stats().Ticks; got != 2 {
		t.Fatalf("Ticks = %d, want 2", got)
	}

	// Part 2: Canceling parent context stops an in-flight sweep gracefully.
	inSweep := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	var closeInSweep sync.Once
	runner2, err := governance.NewBackgroundSweepRunner(nil, governance.BackgroundSweepConfig{
		Interval:         time.Hour,
		PerTenantTimeout: 5 * time.Second,
		RunImmediately:   true,
		Tenants:          func(context.Context) ([]model.TenantID, error) { return []model.TenantID{t1}, nil },
		SweepTenant: func(sweepCtx context.Context, _ model.TenantID) (governance.ApprovalEscalationSweepReport, error) {
			closeInSweep.Do(func() { close(inSweep) })
			<-sweepCtx.Done()
			return governance.ApprovalEscalationSweepReport{}, sweepCtx.Err()
		},
	})
	if err != nil {
		t.Fatalf("NewBackgroundSweepRunner 2: %v", err)
	}
	if err := runner2.Start(ctx); err != nil {
		t.Fatalf("Start 2: %v", err)
	}
	select {
	case <-inSweep:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for in-flight sweep to start")
	}
	cancel()
	select {
	case <-runner2.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("runner did not exit promptly after parent context cancellation")
	}
}

func TestBackgroundSweepRunnerPanicRecoveryAndExistingSweep(t *testing.T) {
	// Part 1: Panic in one tenant sweep is recovered and subsequent tenants still run.
	tBad := model.NewTenantID()
	tGood := model.NewTenantID()
	var errMu sync.Mutex
	var recordedErrs []error

	runner, err := governance.NewBackgroundSweepRunner(nil, governance.BackgroundSweepConfig{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Tenants: func(context.Context) ([]model.TenantID, error) {
			return []model.TenantID{tBad, tGood}, nil
		},
		SweepTenant: func(_ context.Context, tenant model.TenantID) (governance.ApprovalEscalationSweepReport, error) {
			if tenant == tBad {
				panic("simulated tenant sweep failure")
			}
			return governance.ApprovalEscalationSweepReport{Scanned: 2, Escalated: 1}, nil
		},
		OnTickError: func(_ model.TenantID, err error) {
			errMu.Lock()
			recordedErrs = append(recordedErrs, err)
			errMu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("NewBackgroundSweepRunner: %v", err)
	}

	summary := runner.RunOnce(context.Background())
	if summary.Panics != 1 || summary.Errors != 1 || summary.TenantsSwept != 1 || summary.Escalated != 1 {
		t.Fatalf("unexpected panic-recovery summary: %+v", summary)
	}
	errMu.Lock()
	if len(recordedErrs) != 1 || !strings.Contains(recordedErrs[0].Error(), "panic recovered") {
		errMu.Unlock()
		t.Fatalf("unexpected recorded errors: %+v", recordedErrs)
	}
	errMu.Unlock()

	// Part 2: Panic in Tenants provider is recovered cleanly.
	panicLister, err := governance.NewBackgroundSweepRunner(nil, governance.BackgroundSweepConfig{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Tenants: func(context.Context) ([]model.TenantID, error) {
			panic("simulated tenant catalog failure")
		},
		SweepTenant: func(context.Context, model.TenantID) (governance.ApprovalEscalationSweepReport, error) {
			return governance.ApprovalEscalationSweepReport{}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewBackgroundSweepRunner panicLister: %v", err)
	}
	listSummary := panicLister.RunOnce(context.Background())
	if listSummary.Panics != 1 || listSummary.Errors != 1 || listSummary.TenantsSwept != 0 {
		t.Fatalf("unexpected panic-lister summary: %+v", listSummary)
	}

	// Part 3: Default runner path invokes the existing sweep.go logic safely.
	h := newHarnessWith(t, harnessOpts{storeSharesClock: true})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme-bg-sweep")
	_, editor := h.roleUser(admin, tenant, "ed@x.io", "editor")

	r := h.createApproval(editor, tenant, map[string]any{
		"action":              "deploy",
		"escalate_in_seconds": 30,
		"expires_in_seconds":  120,
	})
	if r.code != http.StatusCreated {
		t.Fatalf("create approval = %d %s", r.code, r.raw)
	}

	h.clk.advance(35 * time.Second)
	modRunner, err := governance.NewBackgroundSweepRunner(h.gov, governance.BackgroundSweepConfig{
		Interval:       5 * time.Millisecond,
		MaxTicks:       2,
		RunImmediately: true,
		Tenants: func(context.Context) ([]model.TenantID, error) {
			return []model.TenantID{tenant}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewBackgroundSweepRunner (module): %v", err)
	}
	if err := modRunner.Start(context.Background()); err != nil {
		t.Fatalf("Start (module): %v", err)
	}
	select {
	case <-modRunner.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for module background sweep runner")
	}
	modStats := modRunner.Stats()
	if modStats.Ticks != 2 || modStats.Errors != 0 || modStats.Panics != 0 || modStats.Escalated != 1 {
		t.Fatalf("module runner stats = %+v, want Ticks=2 Errors=0 Panics=0 Escalated=1", modStats)
	}
}

func TestSweepApprovalsWithRoutingTargetEligibilityFailClosed(t *testing.T) {
	h := newHarnessWith(t, harnessOpts{storeSharesClock: true})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme-esc-block")
	_, editor := h.roleUser(admin, tenant, "ed@x.io", "editor")

	r := h.createApproval(editor, tenant, map[string]any{
		"action":             "deploy",
		"expires_in_seconds": 180,
	})
	if r.code != http.StatusCreated {
		t.Fatalf("create approval = %d %s", r.code, r.raw)
	}
	approvalID := r.body["id"].(string)

	eval, err := governance.NewApprovalEscalationEvaluator(governance.ApprovalEscalationPolicy{
		Routes: []governance.ApprovalEscalationRoute{
			{
				PrimaryGroup: "primary-ops",
				Stages: []governance.ApprovalEscalationStage{
					{Name: "secondary", After: 30 * time.Second, TargetGroup: "disabled-or-unauthorized-group"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("NewApprovalEscalationEvaluator: %v", err)
	}

	h.clk.advance(40 * time.Second)

	// 1. ValidateTarget returns false -> fail closed, zero escalations, one blocked audit entry.
	opts := governance.ApprovalEscalationSweepOptions{
		Evaluator:           eval,
		DefaultPrimaryGroup: "primary-ops",
		ValidateTarget: func(_ context.Context, gotTenant model.TenantID, targetGroup string, _ model.Record) (bool, error) {
			if gotTenant != tenant {
				t.Fatalf("ValidateTarget tenant = %s, want %s", gotTenant, tenant)
			}
			if targetGroup != "disabled-or-unauthorized-group" {
				t.Fatalf("ValidateTarget group = %q", targetGroup)
			}
			return false, nil
		},
	}
	rep, err := h.gov.SweepApprovalsWithRouting(context.Background(), tenant, opts)
	if err != nil {
		t.Fatalf("sweep 1: %v", err)
	}
	if rep.Escalated != 0 || rep.Blocked != 1 || len(rep.Transitions) != 0 {
		t.Fatalf("sweep 1 = %+v, want Escalated=0 Blocked=1 Transitions=0", rep)
	}

	// 2. Second sweep still fails closed without spamming duplicate blocked audit entries.
	rep2, err := h.gov.SweepApprovalsWithRouting(context.Background(), tenant, opts)
	if err != nil {
		t.Fatalf("sweep 2: %v", err)
	}
	if rep2.Escalated != 0 || rep2.Blocked != 1 {
		t.Fatalf("sweep 2 = %+v, want Escalated=0 Blocked=1", rep2)
	}

	// 3. EnforceTargetEligibility without authenticator/authorizer also fails closed.
	rep3, err := h.gov.SweepApprovalsWithRouting(context.Background(), tenant, governance.ApprovalEscalationSweepOptions{
		Evaluator:                eval,
		DefaultPrimaryGroup:      "primary-ops",
		EnforceTargetEligibility: true,
	})
	if err != nil {
		t.Fatalf("sweep 3: %v", err)
	}
	if rep3.Escalated != 0 || rep3.Blocked != 1 {
		t.Fatalf("sweep 3 = %+v, want Escalated=0 Blocked=1", rep3)
	}

	// Verify exactly one tamper-evident governance.approval.escalation_blocked audit event was recorded.
	blockedCount := 0
	if err := h.st.View(context.Background(), tenant, func(sc store.Scope) error {
		walker, ok := sc.Audit().(store.CanonicalWalker)
		if !ok {
			t.Fatal("audit store does not support CanonicalWalker")
		}
		return walker.WalkCanonical(context.Background(), 1, func(e model.AuditEvent, _ string, _ []byte) error {
			if e.Action == governance.AuditActionApprovalEscalationBlocked && e.TargetID.String() == approvalID {
				blockedCount++
			}
			return nil
		})
	}); err != nil {
		t.Fatalf("walk canonical audit: %v", err)
	}
	if blockedCount != 1 {
		t.Fatalf("blocked audit events = %d, want 1", blockedCount)
	}
}

func TestSweepApprovalsWithRoutingBlockedRollbackDoesNotPoisonDedup(t *testing.T) {
	h := newHarnessWith(t, harnessOpts{storeSharesClock: true})
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme-esc-rollback")
	_, editor := h.roleUser(admin, tenant, "ed@x.io", "editor")

	r1 := h.createApproval(editor, tenant, map[string]any{
		"action":             "deploy-a",
		"expires_in_seconds": 180,
	})
	if r1.code != http.StatusCreated {
		t.Fatalf("create approval 1 = %d %s", r1.code, r1.raw)
	}
	r2 := h.createApproval(editor, tenant, map[string]any{
		"action":             "deploy-b",
		"expires_in_seconds": 180,
	})
	if r2.code != http.StatusCreated {
		t.Fatalf("create approval 2 = %d %s", r2.code, r2.raw)
	}
	id1 := r1.body["id"].(string)
	id2 := r2.body["id"].(string)

	eval, err := governance.NewApprovalEscalationEvaluator(governance.ApprovalEscalationPolicy{
		Routes: []governance.ApprovalEscalationRoute{
			{
				PrimaryGroup: "primary-ops",
				Stages: []governance.ApprovalEscalationStage{
					{Name: "secondary", After: 30 * time.Second, TargetGroup: "ineligible-group"},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("NewApprovalEscalationEvaluator: %v", err)
	}

	h.clk.advance(40 * time.Second)

	// First sweep: first approval is ineligible (would append blocked audit), second
	// approval returns an error that aborts and rolls back the entire Mutate transaction.
	calls := 0
	failOnSecond := true
	opts := governance.ApprovalEscalationSweepOptions{
		Evaluator:           eval,
		DefaultPrimaryGroup: "primary-ops",
		ValidateTarget: func(_ context.Context, _ model.TenantID, _ string, _ model.Record) (bool, error) {
			calls++
			if failOnSecond && calls == 2 {
				return false, errors.New("simulated mutate rollback")
			}
			return false, nil
		},
	}
	if _, err := h.gov.SweepApprovalsWithRouting(context.Background(), tenant, opts); err == nil {
		t.Fatal("expected first sweep to fail and roll back transaction")
	}

	// Second sweep succeeds cleanly; rolled-back first sweep must NOT have poisoned
	// the in-memory dedup map, so both approvals must emit blocked audit entries.
	failOnSecond = false
	rep, err := h.gov.SweepApprovalsWithRouting(context.Background(), tenant, opts)
	if err != nil {
		t.Fatalf("second sweep: %v", err)
	}
	if rep.Escalated != 0 || rep.Blocked != 2 {
		t.Fatalf("second sweep = %+v, want Escalated=0 Blocked=2", rep)
	}

	seenIDs := make(map[string]int)
	if err := h.st.View(context.Background(), tenant, func(sc store.Scope) error {
		walker, ok := sc.Audit().(store.CanonicalWalker)
		if !ok {
			t.Fatal("audit store does not support CanonicalWalker")
		}
		return walker.WalkCanonical(context.Background(), 1, func(e model.AuditEvent, _ string, _ []byte) error {
			if e.Action == governance.AuditActionApprovalEscalationBlocked {
				seenIDs[e.TargetID.String()]++
			}
			return nil
		})
	}); err != nil {
		t.Fatalf("walk canonical audit: %v", err)
	}
	if seenIDs[id1] != 1 || seenIDs[id2] != 1 {
		t.Fatalf("blocked audit counts = %v, want %s:1 and %s:1", seenIDs, id1, id2)
	}
}

func TestDefaultSweepExpiresWithoutEscalating(t *testing.T) {
	// Part 1: BackgroundSweepRunner default path (nil Evaluator, nil SweepTenant)
	// expires an already-expired approval without escalating it.
	h := newHarnessWith(t, harnessOpts{storeSharesClock: true})
	admin := h.adminLogin()
	tenantRunner := h.createOrg(admin, "acme-default-runner-exp")
	_, editorRunner := h.roleUser(admin, tenantRunner, "ed1@x.io", "editor")

	r := h.createApproval(editorRunner, tenantRunner, map[string]any{
		"action":              "deploy",
		"escalate_in_seconds": 30,
		"expires_in_seconds":  60,
	})
	if r.code != http.StatusCreated {
		t.Fatalf("create approval (runner) = %d %s", r.code, r.raw)
	}

	// Part 2: Direct HTTP handleSweep without Evaluator also expires without escalating.
	tenantHTTP := h.createOrg(admin, "acme-default-http-exp")
	_, editorHTTP := h.roleUser(admin, tenantHTTP, "ed2@x.io", "editor")

	r2 := h.createApproval(editorHTTP, tenantHTTP, map[string]any{
		"action":              "deploy",
		"escalate_in_seconds": 30,
		"expires_in_seconds":  60,
	})
	if r2.code != http.StatusCreated {
		t.Fatalf("create approval (http) = %d %s", r2.code, r2.raw)
	}

	// Advance past BOTH escalate_at (30s) and expires_at (60s).
	h.clk.advance(65 * time.Second)

	runner, err := governance.NewBackgroundSweepRunner(h.gov, governance.BackgroundSweepConfig{
		Tenants: func(context.Context) ([]model.TenantID, error) {
			return []model.TenantID{tenantRunner}, nil
		},
		RoutingOptions: governance.ApprovalEscalationSweepOptions{
			IncludeAuxiliarySweeps: true,
		},
	})
	if err != nil {
		t.Fatalf("NewBackgroundSweepRunner: %v", err)
	}
	summary := runner.RunOnce(context.Background())
	if summary.Errors != 0 || summary.Expired != 1 || summary.Escalated != 0 {
		t.Fatalf("default runner summary = %+v, want Errors=0 Expired=1 Escalated=0", summary)
	}

	rr := h.do("POST", govPath+"/approvals/sweep", admin, nil, tenantHdr(tenantHTTP))
	if rr.code != http.StatusOK {
		t.Fatalf("HTTP sweep = %d %s", rr.code, rr.raw)
	}
	if rr.body["expired"].(float64) != 1 || rr.body["escalated"].(float64) != 0 {
		t.Fatalf("HTTP sweep body = %s, want expired=1 escalated=0", rr.raw)
	}

	for _, f := range h.host.findings() {
		if f.Kind == "governance_approval_escalated" {
			t.Fatalf("expired approval must never emit escalation finding, got %+v", f)
		}
	}
}

func TestBackgroundSweepRunnerRotatesMoreThan100TenantsAcrossTicks(t *testing.T) {
	const totalTenants = 135
	allTenants := make([]model.TenantID, totalTenants)
	for i := range allTenants {
		allTenants[i] = model.NewTenantID()
	}

	var (
		mu       sync.Mutex
		perTick  [][]model.TenantID
		curBatch []model.TenantID
	)
	runner, err := governance.NewBackgroundSweepRunner(nil, governance.BackgroundSweepConfig{
		// Leave MaxTenantsPerTick unset to exercise the default 100-tenant cap.
		Tenants: func(context.Context) ([]model.TenantID, error) {
			return allTenants, nil
		},
		SweepTenant: func(_ context.Context, tenant model.TenantID) (governance.ApprovalEscalationSweepReport, error) {
			mu.Lock()
			curBatch = append(curBatch, tenant)
			mu.Unlock()
			return governance.ApprovalEscalationSweepReport{Scanned: 1}, nil
		},
		OnTickComplete: func(governance.BackgroundSweepTickSummary) {
			mu.Lock()
			batchCopy := make([]model.TenantID, len(curBatch))
			copy(batchCopy, curBatch)
			perTick = append(perTick, batchCopy)
			curBatch = nil
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("NewBackgroundSweepRunner: %v", err)
	}

	s1 := runner.RunOnce(context.Background())
	if s1.TenantsListed != totalTenants || s1.TenantsSwept != 100 || !s1.TenantsTruncated {
		t.Fatalf("tick 1 summary = %+v, want Listed=%d Swept=100 Truncated=true", s1, totalTenants)
	}
	s2 := runner.RunOnce(context.Background())
	if s2.TenantsListed != totalTenants || s2.TenantsSwept != 100 || !s2.TenantsTruncated {
		t.Fatalf("tick 2 summary = %+v, want Listed=%d Swept=100 Truncated=true", s2, totalTenants)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(perTick) != 2 {
		t.Fatalf("recorded ticks = %d, want 2", len(perTick))
	}
	// Tick 2 must start at tenant index 100 and wrap around to index 0.
	if perTick[1][0] != allTenants[100] || perTick[1][34] != allTenants[134] || perTick[1][35] != allTenants[0] {
		t.Fatalf("tick 2 did not rotate and wrap around cleanly: first=%s idx34=%s idx35=%s",
			perTick[1][0], perTick[1][34], perTick[1][35])
	}
	seen := make(map[model.TenantID]int, totalTenants)
	for _, batch := range perTick {
		for _, id := range batch {
			seen[id]++
		}
	}
	if len(seen) != totalTenants {
		t.Fatalf("distinct tenants swept across 2 ticks = %d, want %d (no starvation past tenant 100)", len(seen), totalTenants)
	}
}
