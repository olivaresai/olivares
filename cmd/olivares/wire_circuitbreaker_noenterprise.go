// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"context"
	"log/slog"

	"github.com/olivaresai/olivares/cmd/olivares/internal/pepkit"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/eventbus"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk/event"
)

// circuitBreakerState is the state of a circuit breaker for one subject.
type circuitBreakerState = pepkit.CircuitBreakerState

// circuitBreakerEngine is the composition-root port type; Community leaves it nil.
type circuitBreakerEngine interface {
	State(ctx context.Context, tenant model.TenantID, subject string) (circuitBreakerState, error)
	OnFinding(ctx context.Context, e event.Event) error
}

const (
	cbRuleKind   = "governance.cb_rule"
	cbRuleTable  = "governance_cb_rule"
	cbStateKind  = "governance.cb_state"
	cbStateTable = "governance_cb_state"
)

// registerCircuitBreakerSchema registers the breaker's two ext entities in Community
// so both editions describe identical schema parity tables.
func registerCircuitBreakerSchema(reg store.ExtensionRegistry) error {
	rule := thisEdition.circuitBreakerDeclarations()
	if err := reg.Register(model.EntityDescriptor{
		Kind:  cbRuleKind,
		Table: cbRuleTable,
		Fields: []model.FieldSpec{
			{Name: "name", Kind: model.KindText, Indexed: true, Principal: rule.Config},
			{Name: "enabled", Kind: model.KindBool, Indexed: true},
			{Name: "agent_tier", Kind: model.KindText, Nullable: true, Principal: rule.Tier},
			{Name: "trigger_kind", Kind: model.KindText, Principal: rule.Config},
			{Name: "match_kinds", Kind: model.KindText, Nullable: true, Principal: rule.Config},
			{Name: "min_severity", Kind: model.KindText, Principal: rule.Config},
			{Name: "threshold", Kind: model.KindInt},
			{Name: "window_seconds", Kind: model.KindInt},
			{Name: "response", Kind: model.KindText, Principal: rule.Config},
			{Name: "cooldown_seconds", Kind: model.KindInt, Nullable: true},
			{Name: "escalation_trips", Kind: model.KindInt, Nullable: true},
			{Name: "created_by", Kind: model.KindText, Principal: rule.Author},
			{Name: "note", Kind: model.KindText, Nullable: true, Principal: rule.Config},
		},
		Indexes: []model.IndexSpec{{
			Name:    "governance_cb_rule_uniq",
			Columns: []string{model.ColTenantID, "name"},
			Unique:  true,
		}},
	}); err != nil {
		return err
	}
	return reg.Register(model.EntityDescriptor{
		Kind:  cbStateKind,
		Table: cbStateTable,
		Fields: []model.FieldSpec{
			{Name: "rule_id", Kind: model.KindUUID, Indexed: true,
				Principal: model.None("the rule that tripped, surfaced as the state's rule reference: cmd/olivares/internal/pepkit/ports.go:43")},
			{Name: "agent_ref", Kind: model.KindText, Indexed: true,
				Principal: model.None("the agent the breaker state is kept for, or the session no agent runs: core/auth/suspension.go:18, modules/governance/agentrisk.go:513")},
			{Name: "state", Kind: model.KindText, Indexed: true,
				Principal: model.None("closed, open or half_open: cmd/olivares/internal/pepkit/ports.go:42, cmd/olivares/internal/pepkit/circuitbreaker.go:31")},
			{Name: "trip_count", Kind: model.KindInt},
			{Name: "current_count", Kind: model.KindInt},
			{Name: "window_start", Kind: model.KindTimestamp, Nullable: true},
			{Name: "tripped_at", Kind: model.KindTimestamp, Nullable: true},
			{Name: "resets_at", Kind: model.KindTimestamp, Nullable: true},
			{Name: "killswitch_id", Kind: model.KindUUID, Nullable: true,
				Principal: model.None("the kill switch a breaker escalated to: modules/governance/killswitch.go:69")},
		},
		Indexes: []model.IndexSpec{{
			Name:    "governance_cb_state_uniq",
			Columns: []string{model.ColTenantID, "rule_id", "agent_ref"},
			Unique:  true,
		}},
	})
}

// circuitBreakerRuleDecls declares what the breaker rule table's text columns say about principals.
type circuitBreakerRuleDecls struct {
	Config *model.ColumnDecl
	Tier   *model.ColumnDecl
	Author *model.ColumnDecl
}

type agentTierReader interface {
	AgentEffectiveTier(ctx context.Context, tenant model.TenantID, agentRef string) (string, error)
}

func subscribeCircuitBreaker(_ circuitBreakerEngine, _ eventbus.Bus, _ *slog.Logger) {}

type circuitBreakerDeps struct {
	Data         api.ModuleData
	Gov          agentTierReader
	SessionAgent func(ctx context.Context, tenant model.TenantID, sessionRef string) (agentRef string, known bool, err error)
	Tenants      func(context.Context) ([]model.TenantID, error)
	OnTrip       func(tenant model.TenantID, agentRef, resetsAt string)
}
