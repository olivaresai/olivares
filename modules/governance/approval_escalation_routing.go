// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/event"
	sdkmodel "github.com/olivaresai/olivares/sdk/model"
)

// Bounds and defaults for multi-stage approval escalation routing and the
// opt-in background sweep runner.
const (
	maxEscalationRoutes = 128
	maxEscalationStages = 8

	// AuditActionApprovalEscalationRouted is recorded in the tenant audit ledger
	// whenever a pending approval advances to a fallback approver group.
	AuditActionApprovalEscalationRouted = "governance.approval.escalation_routed"
	// AuditActionApprovalEscalationBlocked is recorded in the tenant audit ledger
	// when a pending approval escalation fails closed because the target group
	// has no eligible active, authorized, non-self approver in the tenant.
	AuditActionApprovalEscalationBlocked = "governance.approval.escalation_blocked"

	defaultBackgroundSweepInterval   = 30 * time.Second
	defaultBackgroundSweepTimeout    = 15 * time.Second
	defaultBackgroundSweepMaxTenants = 100
)

// Sentinel errors returned by escalation policy validation and the background
// sweep runner.
var (
	// ErrInvalidEscalationPolicy indicates a malformed or out-of-bounds routing policy.
	ErrInvalidEscalationPolicy = errors.New("governance: invalid approval escalation routing policy")
	// ErrEscalationPolicyCycle indicates a self-loop, repeated group, or directed
	// cycle in the approval escalation routing graph.
	ErrEscalationPolicyCycle = errors.New("governance: approval escalation routing cycle detected")
	// ErrInvalidSweepRunnerConfig indicates an invalid background sweep configuration.
	ErrInvalidSweepRunnerConfig = errors.New("governance: invalid background sweep runner configuration")
	// ErrSweepRunnerAlreadyRunning is returned when Start is called on a running runner.
	ErrSweepRunnerAlreadyRunning = errors.New("governance: background sweep runner already running")
)

var closedSweepDone = func() chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}()

// EscalationPolicyError describes a specific validation failure in an
// ApprovalEscalationPolicy. Unwrap always matches ErrInvalidEscalationPolicy,
// and also matches ErrEscalationPolicyCycle for cycle failures.
type EscalationPolicyError struct {
	RouteIndex int
	StageIndex int
	Sentinel   error
	Message    string
}

func (e *EscalationPolicyError) Error() string {
	switch {
	case e.RouteIndex >= 0 && e.StageIndex >= 0:
		return fmt.Sprintf("escalation policy route[%d].stage[%d]: %s", e.RouteIndex, e.StageIndex, e.Message)
	case e.RouteIndex >= 0:
		return fmt.Sprintf("escalation policy route[%d]: %s", e.RouteIndex, e.Message)
	default:
		return "escalation policy: " + e.Message
	}
}

func (e *EscalationPolicyError) Unwrap() []error {
	if e.Sentinel != nil && !errors.Is(e.Sentinel, ErrInvalidEscalationPolicy) {
		return []error{ErrInvalidEscalationPolicy, e.Sentinel}
	}
	return []error{ErrInvalidEscalationPolicy}
}

func policyErr(routeIdx, stageIdx int, sentinel error, msg string) error {
	return &EscalationPolicyError{
		RouteIndex: routeIdx,
		StageIndex: stageIdx,
		Sentinel:   sentinel,
		Message:    msg,
	}
}

// ApprovalEscalationOutcome classifies the result of evaluating an approval
// against an escalation routing policy at a given instant.
type ApprovalEscalationOutcome string

const (
	// EscalationOutcomeTerminal means the approval is no longer pending.
	EscalationOutcomeTerminal ApprovalEscalationOutcome = "terminal"
	// EscalationOutcomeExpired means a pending approval has reached or passed its
	// expiry deadline; expiry always takes precedence over escalation.
	EscalationOutcomeExpired ApprovalEscalationOutcome = "expired"
	// EscalationOutcomeNoRoute means no routing rule matches the approval's
	// (risk tier, primary group, action) tuple.
	EscalationOutcomeNoRoute ApprovalEscalationOutcome = "no_route"
	// EscalationOutcomeWithinWindow means the approval is still within its first
	// escalation window and remains with its primary approver group.
	EscalationOutcomeWithinWindow ApprovalEscalationOutcome = "within_window"
	// EscalationOutcomeEscalated means the approval crossed into a new escalation
	// stage and should be routed to TargetGroup with structured audit metadata.
	EscalationOutcomeEscalated ApprovalEscalationOutcome = "escalated"
	// EscalationOutcomeAlreadyEscalated means the approval was already escalated
	// to at least the currently applicable stage (idempotent no-op).
	EscalationOutcomeAlreadyEscalated ApprovalEscalationOutcome = "already_escalated"
)

// ApprovalEscalationStage defines one step in a deterministic multi-stage
// fallback approver chain. After is the cumulative duration from the approval's
// escalation anchor after which an undecided pending approval routes to
// TargetGroup. Stages within a route must have strictly increasing After values.
type ApprovalEscalationStage struct {
	// Name is a short label for this stage (defaults to "stage-1", "stage-2", ...).
	Name string `json:"name,omitempty"`
	// After is the positive cumulative escalation window before routing to TargetGroup.
	After time.Duration `json:"after"`
	// TargetGroup is the secondary approver group or fallback target for this stage.
	TargetGroup string `json:"target_group"`
	// Severity optionally overrides the finding severity emitted on transition.
	// Defaults to critical for critical risk-tier routes and high otherwise.
	Severity sdkmodel.Severity `json:"severity,omitempty"`
	// IsFallback marks a stage as a terminal fallback target.
	IsFallback bool `json:"is_fallback,omitempty"`
}

// ApprovalEscalationRoute maps a risk tier and primary approver group (and
// optionally an exact governed action) to an ordered multi-stage fallback chain.
type ApprovalEscalationRoute struct {
	// RiskTier selects the governed action risk tier (low, medium, high, critical).
	// Empty matches any risk tier when no tier-specific route applies.
	RiskTier ActionRiskTier `json:"risk_tier,omitempty"`
	// PrimaryGroup is the initial approver group responsible before escalation.
	PrimaryGroup string `json:"primary_group"`
	// Action optionally narrows this route to one exact governed action.
	Action string `json:"action,omitempty"`
	// Stages is the ordered escalation sequence (at least one stage).
	Stages []ApprovalEscalationStage `json:"stages"`
	// FallbackTarget is an optional terminal fallback approver group or target.
	// When FallbackAfter is positive, FallbackTarget acts as an additional final
	// stage at FallbackAfter; when FallbackAfter is zero, it is carried as the
	// route's overflow fallback target metadata on the final stage.
	FallbackTarget string `json:"fallback_target,omitempty"`
	// FallbackAfter optionally defines the cumulative window at which escalation
	// advances past the last stage to FallbackTarget.
	FallbackAfter time.Duration `json:"fallback_after,omitempty"`
}

// ApprovalEscalationPolicy holds a deterministic set of multi-stage approval
// escalation routes.
type ApprovalEscalationPolicy struct {
	Routes []ApprovalEscalationRoute `json:"routes"`
}

type routeLookupKey struct {
	tier    ActionRiskTier
	primary string
	action  string
}

// Validate checks that the policy has valid risk tiers, non-empty bounded group
// identifiers, strictly increasing positive escalation windows, unique route
// selectors, and an acyclic approver handoff graph.
func (p ApprovalEscalationPolicy) Validate() error {
	_, err := p.Canonicalize()
	return err
}

// Canonicalize validates p and returns a normalized deep copy suitable for
// deterministic evaluation.
func (p ApprovalEscalationPolicy) Canonicalize() (ApprovalEscalationPolicy, error) {
	if len(p.Routes) == 0 {
		return ApprovalEscalationPolicy{}, policyErr(-1, -1, ErrInvalidEscalationPolicy, "at least one escalation route is required")
	}
	if len(p.Routes) > maxEscalationRoutes {
		return ApprovalEscalationPolicy{}, policyErr(-1, -1, ErrInvalidEscalationPolicy, fmt.Sprintf("too many routes (max %d)", maxEscalationRoutes))
	}

	maxWindow := time.Duration(maxSeconds) * time.Second
	out := ApprovalEscalationPolicy{
		Routes: make([]ApprovalEscalationRoute, 0, len(p.Routes)),
	}
	seenKeys := make(map[routeLookupKey]int, len(p.Routes))
	// Directed handoff graph across all routes (lowercased group names) for
	// deterministic cycle detection.
	edges := make(map[string]map[string]struct{})
	addEdge := func(from, to string) {
		u := strings.ToLower(from)
		v := strings.ToLower(to)
		if edges[u] == nil {
			edges[u] = make(map[string]struct{})
		}
		edges[u][v] = struct{}{}
	}

	for i, raw := range p.Routes {
		tier := ActionRiskTier(strings.ToLower(strings.TrimSpace(string(raw.RiskTier))))
		if tier != "" && !validRiskTier(string(tier)) {
			return ApprovalEscalationPolicy{}, policyErr(i, -1, ErrInvalidEscalationPolicy, "risk_tier must be one of low, medium, high, critical")
		}
		primary, err := validateEscalationIdentifier(raw.PrimaryGroup, "primary_group", i, -1)
		if err != nil {
			return ApprovalEscalationPolicy{}, err
		}
		action := strings.TrimSpace(raw.Action)
		if action != "" {
			if len(action) > maxMatchLen {
				return ApprovalEscalationPolicy{}, policyErr(i, -1, ErrInvalidEscalationPolicy, "action identifier too long")
			}
			if containsInlineCredential(action) {
				return ApprovalEscalationPolicy{}, policyErr(i, -1, ErrInvalidEscalationPolicy, "action identifier must not contain a credential")
			}
		}
		key := routeLookupKey{
			tier:    tier,
			primary: strings.ToLower(primary),
			action:  strings.ToLower(action),
		}
		if prevIdx, dup := seenKeys[key]; dup {
			return ApprovalEscalationPolicy{}, policyErr(i, -1, ErrInvalidEscalationPolicy, fmt.Sprintf("duplicate route selector already defined at route[%d]", prevIdx))
		}
		seenKeys[key] = i

		if len(raw.Stages) == 0 {
			return ApprovalEscalationPolicy{}, policyErr(i, -1, ErrInvalidEscalationPolicy, "at least one escalation stage is required")
		}
		if len(raw.Stages) > maxEscalationStages {
			return ApprovalEscalationPolicy{}, policyErr(i, -1, ErrInvalidEscalationPolicy, fmt.Sprintf("too many stages (max %d)", maxEscalationStages))
		}

		defaultSev := sdkmodel.SeverityHigh
		if tier == RiskTierCritical {
			defaultSev = sdkmodel.SeverityCritical
		}

		seenGroups := map[string]struct{}{
			strings.ToLower(primary): {},
		}
		prevAfter := time.Duration(0)
		prevGroup := primary
		stages := make([]ApprovalEscalationStage, 0, len(raw.Stages))

		for j, st := range raw.Stages {
			target, err := validateEscalationIdentifier(st.TargetGroup, "target_group", i, j)
			if err != nil {
				return ApprovalEscalationPolicy{}, err
			}
			name := strings.TrimSpace(st.Name)
			if name == "" {
				name = fmt.Sprintf("stage-%d", j+1)
			} else {
				if len(name) > maxMatchLen {
					return ApprovalEscalationPolicy{}, policyErr(i, j, ErrInvalidEscalationPolicy, "stage name too long")
				}
				if containsInlineCredential(name) {
					return ApprovalEscalationPolicy{}, policyErr(i, j, ErrInvalidEscalationPolicy, "stage name must not contain a credential")
				}
			}
			if st.After <= 0 || st.After > maxWindow {
				return ApprovalEscalationPolicy{}, policyErr(i, j, ErrInvalidEscalationPolicy, "escalation window must be positive and at most one year")
			}
			if st.After <= prevAfter {
				return ApprovalEscalationPolicy{}, policyErr(i, j, ErrInvalidEscalationPolicy, "stage escalation windows must be strictly increasing")
			}
			sev := st.Severity
			if sev == "" {
				sev = defaultSev
			} else if !sev.Valid() {
				return ApprovalEscalationPolicy{}, policyErr(i, j, ErrInvalidEscalationPolicy, "invalid finding severity")
			}

			targetKey := strings.ToLower(target)
			if _, exists := seenGroups[targetKey]; exists {
				return ApprovalEscalationPolicy{}, policyErr(i, j, ErrEscalationPolicyCycle, fmt.Sprintf("target_group %q creates a cycle or duplicate hop in route", target))
			}
			seenGroups[targetKey] = struct{}{}
			addEdge(prevGroup, target)

			stages = append(stages, ApprovalEscalationStage{
				Name:        name,
				After:       st.After,
				TargetGroup: target,
				Severity:    sev,
				IsFallback:  st.IsFallback,
			})
			prevAfter = st.After
			prevGroup = target
		}

		fallbackTarget := strings.TrimSpace(raw.FallbackTarget)
		if raw.FallbackAfter < 0 || raw.FallbackAfter > maxWindow {
			return ApprovalEscalationPolicy{}, policyErr(i, -1, ErrInvalidEscalationPolicy, "fallback_after must be between 0 and one year")
		}
		if raw.FallbackAfter > 0 && fallbackTarget == "" {
			return ApprovalEscalationPolicy{}, policyErr(i, -1, ErrInvalidEscalationPolicy, "fallback_target is required when fallback_after is set")
		}
		if fallbackTarget != "" {
			var err error
			fallbackTarget, err = validateEscalationIdentifier(fallbackTarget, "fallback_target", i, -1)
			if err != nil {
				return ApprovalEscalationPolicy{}, err
			}
			fbKey := strings.ToLower(fallbackTarget)
			if _, exists := seenGroups[fbKey]; exists {
				return ApprovalEscalationPolicy{}, policyErr(i, -1, ErrEscalationPolicyCycle, fmt.Sprintf("fallback_target %q creates a cycle or duplicates an existing group in route", fallbackTarget))
			}
			if raw.FallbackAfter > 0 {
				if raw.FallbackAfter <= prevAfter {
					return ApprovalEscalationPolicy{}, policyErr(i, -1, ErrInvalidEscalationPolicy, "fallback_after must be strictly greater than the final stage window")
				}
				if len(stages)+1 > maxEscalationStages {
					return ApprovalEscalationPolicy{}, policyErr(i, -1, ErrInvalidEscalationPolicy, fmt.Sprintf("total stages including fallback exceeds max %d", maxEscalationStages))
				}
			}
			addEdge(prevGroup, fallbackTarget)
		}

		out.Routes = append(out.Routes, ApprovalEscalationRoute{
			RiskTier:       tier,
			PrimaryGroup:   primary,
			Action:         action,
			Stages:         stages,
			FallbackTarget: fallbackTarget,
			FallbackAfter:  raw.FallbackAfter,
		})
	}

	if u, v, hasCycle := detectEscalationGraphCycle(edges); hasCycle {
		return ApprovalEscalationPolicy{}, policyErr(-1, -1, ErrEscalationPolicyCycle, fmt.Sprintf("directed escalation cycle detected across routes (%q -> %q)", u, v))
	}

	return out, nil
}

func validateEscalationIdentifier(raw, field string, routeIdx, stageIdx int) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", policyErr(routeIdx, stageIdx, ErrInvalidEscalationPolicy, field+" is required")
	}
	if len(v) > maxMatchLen {
		return "", policyErr(routeIdx, stageIdx, ErrInvalidEscalationPolicy, field+" too long")
	}
	if containsInlineCredential(v) {
		return "", policyErr(routeIdx, stageIdx, ErrInvalidEscalationPolicy, field+" must not contain a credential")
	}
	return v, nil
}

// detectEscalationGraphCycle runs a deterministic three-color DFS over the
// directed escalation handoff graph. Convergent DAGs (multiple primary groups
// sharing a secondary or fallback group) are valid; any cycle is rejected.
func detectEscalationGraphCycle(edges map[string]map[string]struct{}) (string, string, bool) {
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	nodes := make([]string, 0, len(edges))
	for u := range edges {
		nodes = append(nodes, u)
	}
	slices.Sort(nodes)

	color := make(map[string]int, len(nodes))
	var dfs func(u string) (string, string, bool)
	dfs = func(u string) (string, string, bool) {
		color[u] = visiting
		nbrMap := edges[u]
		if len(nbrMap) > 0 {
			nbrs := make([]string, 0, len(nbrMap))
			for v := range nbrMap {
				nbrs = append(nbrs, v)
			}
			slices.Sort(nbrs)
			for _, v := range nbrs {
				switch color[v] {
				case visiting:
					return u, v, true
				case unvisited:
					if cu, cv, cyc := dfs(v); cyc {
						return cu, cv, true
					}
				}
			}
		}
		color[u] = visited
		return "", "", false
	}

	for _, u := range nodes {
		if color[u] == unvisited {
			if cu, cv, cyc := dfs(u); cyc {
				return cu, cv, true
			}
		}
	}
	return "", "", false
}

// compiledEscalationRoute pairs a canonical route with its complete effective
// stage list (including FallbackTarget when FallbackAfter is positive).
type compiledEscalationRoute struct {
	route  ApprovalEscalationRoute
	stages []ApprovalEscalationStage
}

// ApprovalEscalationEvaluator deterministically evaluates pending approvals
// against a validated ApprovalEscalationPolicy. It is immutable and safe for
// concurrent use.
type ApprovalEscalationEvaluator struct {
	policy ApprovalEscalationPolicy
	index  map[routeLookupKey]compiledEscalationRoute
}

// NewApprovalEscalationEvaluator validates policy and returns a deterministic
// evaluator ready for concurrent reads.
func NewApprovalEscalationEvaluator(policy ApprovalEscalationPolicy) (*ApprovalEscalationEvaluator, error) {
	canon, err := policy.Canonicalize()
	if err != nil {
		return nil, err
	}
	idx := make(map[routeLookupKey]compiledEscalationRoute, len(canon.Routes))
	for _, r := range canon.Routes {
		stages := make([]ApprovalEscalationStage, len(r.Stages), len(r.Stages)+1)
		copy(stages, r.Stages)
		if r.FallbackTarget != "" && r.FallbackAfter > 0 {
			sev := sdkmodel.SeverityHigh
			if r.RiskTier == RiskTierCritical {
				sev = sdkmodel.SeverityCritical
			} else if len(stages) > 0 && stages[len(stages)-1].Severity != "" {
				sev = stages[len(stages)-1].Severity
			}
			stages = append(stages, ApprovalEscalationStage{
				Name:        "fallback",
				After:       r.FallbackAfter,
				TargetGroup: r.FallbackTarget,
				Severity:    sev,
				IsFallback:  true,
			})
		}
		key := routeLookupKey{
			tier:    r.RiskTier,
			primary: strings.ToLower(r.PrimaryGroup),
			action:  strings.ToLower(r.Action),
		}
		idx[key] = compiledEscalationRoute{
			route:  r,
			stages: stages,
		}
	}
	return &ApprovalEscalationEvaluator{
		policy: canon,
		index:  idx,
	}, nil
}

// Policy returns a defensive copy of the canonical escalation policy.
func (e *ApprovalEscalationEvaluator) Policy() ApprovalEscalationPolicy {
	if e == nil {
		return ApprovalEscalationPolicy{}
	}
	out := ApprovalEscalationPolicy{
		Routes: make([]ApprovalEscalationRoute, len(e.policy.Routes)),
	}
	for i, r := range e.policy.Routes {
		cp := r
		cp.Stages = append([]ApprovalEscalationStage(nil), r.Stages...)
		out.Routes[i] = cp
	}
	return out
}

// ResolveRoute finds the most specific route matching (tier, primaryGroup, action).
// Precedence order:
//  1. Exact (tier, primaryGroup, action)
//  2. Tier-scoped (tier, primaryGroup, "")
//  3. Action-scoped ("", primaryGroup, action)
//  4. Wildcard tier ("", primaryGroup, "")
func (e *ApprovalEscalationEvaluator) ResolveRoute(tier ActionRiskTier, primaryGroup, action string) (ApprovalEscalationRoute, bool) {
	c, ok := e.resolveCompiled(tier, primaryGroup, action)
	if !ok {
		return ApprovalEscalationRoute{}, false
	}
	cp := c.route
	cp.Stages = append([]ApprovalEscalationStage(nil), c.route.Stages...)
	return cp, true
}

func (e *ApprovalEscalationEvaluator) resolveCompiled(tier ActionRiskTier, primaryGroup, action string) (compiledEscalationRoute, bool) {
	if e == nil {
		return compiledEscalationRoute{}, false
	}
	primary := strings.ToLower(strings.TrimSpace(primaryGroup))
	if primary == "" {
		return compiledEscalationRoute{}, false
	}
	normTier := ActionRiskTier(strings.ToLower(strings.TrimSpace(string(tier))))
	normAction := strings.ToLower(strings.TrimSpace(action))

	candidates := make([]routeLookupKey, 0, 4)
	if normTier != "" && normAction != "" {
		candidates = append(candidates, routeLookupKey{tier: normTier, primary: primary, action: normAction})
	}
	if normTier != "" {
		candidates = append(candidates, routeLookupKey{tier: normTier, primary: primary})
	}
	if normAction != "" {
		candidates = append(candidates, routeLookupKey{primary: primary, action: normAction})
	}
	candidates = append(candidates, routeLookupKey{primary: primary})

	for _, key := range candidates {
		if c, ok := e.index[key]; ok {
			return c, true
		}
	}
	return compiledEscalationRoute{}, false
}

// ApprovalEscalationInput carries the immutable facts of an approval request
// evaluated against an ApprovalEscalationEvaluator.
type ApprovalEscalationInput struct {
	ApprovalID         string
	Action             string
	Status             string
	RiskTier           ActionRiskTier
	PrimaryGroup       string
	CreatedAt          model.Timestamp
	EscalateAt         model.Timestamp
	ExpiresAt          model.Timestamp
	EscalatedAt        model.Timestamp
	LastEscalatedStage int
}

// ApprovalEscalationState is the deterministic result of evaluating an approval
// against a multi-stage escalation routing policy.
type ApprovalEscalationState struct {
	Outcome          ApprovalEscalationOutcome `json:"outcome"`
	ShouldEscalate   bool                      `json:"should_escalate"`
	ShouldExpire     bool                      `json:"should_expire"`
	EffectiveStatus  string                    `json:"effective_status"`
	ApprovalID       string                    `json:"approval_id,omitempty"`
	Action           string                    `json:"action,omitempty"`
	RiskTier         ActionRiskTier            `json:"risk_tier,omitempty"`
	PrimaryGroup     string                    `json:"primary_group,omitempty"`
	FromGroup        string                    `json:"from_group,omitempty"`
	TargetGroup      string                    `json:"target_group,omitempty"`
	FallbackTarget   string                    `json:"fallback_target,omitempty"`
	Stage            int                       `json:"stage"`
	PriorStage       int                       `json:"prior_stage"`
	TotalStages      int                       `json:"total_stages"`
	StageName        string                    `json:"stage_name,omitempty"`
	IsTerminalStage  bool                      `json:"terminal_stage,omitempty"`
	IsFallback       bool                      `json:"fallback,omitempty"`
	Severity         sdkmodel.Severity         `json:"severity,omitempty"`
	EscalatedAt      string                    `json:"escalated_at,omitempty"`
	NextEscalationAt string                    `json:"next_escalation_at,omitempty"`
}

// AuditMeta renders minimal-data, non-sensitive structured metadata suitable
// for recording on the tenant audit ledger when an escalation transition fires.
func (s ApprovalEscalationState) AuditMeta() map[string]any {
	meta := map[string]any{
		"outcome":        string(s.Outcome),
		"action":         s.Action,
		"risk_tier":      string(s.RiskTier),
		"primary_group":  s.PrimaryGroup,
		"from_group":     s.FromGroup,
		"target_group":   s.TargetGroup,
		"stage":          s.Stage,
		"prior_stage":    s.PriorStage,
		"total_stages":   s.TotalStages,
		"stage_name":     s.StageName,
		"terminal_stage": s.IsTerminalStage,
		"fallback":       s.IsFallback,
	}
	if s.FallbackTarget != "" {
		meta["fallback_target"] = s.FallbackTarget
	}
	if s.EscalatedAt != "" {
		meta["escalated_at"] = s.EscalatedAt
	}
	if s.NextEscalationAt != "" {
		meta["next_escalation_at"] = s.NextEscalationAt
	}
	return meta
}

// Evaluate computes the deterministic escalation state of in at instant now.
//
// Precedence invariants:
//  1. Non-pending approvals are terminal and never escalate.
//  2. Expiry takes precedence over escalation: a pending approval at or past
//     ExpiresAt transitions to expired and never escalates.
//  3. Escalation is idempotent: once escalated to a stage (recorded via
//     LastEscalatedStage and/or EscalatedAt), re-evaluation before the next
//     stage window never double-escalates.
func (e *ApprovalEscalationEvaluator) Evaluate(in ApprovalEscalationInput, now model.Timestamp) ApprovalEscalationState {
	status := strings.ToLower(strings.TrimSpace(in.Status))
	if status == "" {
		status = statusPending
	}
	tier := ActionRiskTier(strings.ToLower(strings.TrimSpace(string(in.RiskTier))))
	if tier == "" && strings.TrimSpace(in.Action) != "" {
		tier = defaultActionRiskTier(in.Action)
	}

	base := ApprovalEscalationState{
		ApprovalID:      strings.TrimSpace(in.ApprovalID),
		Action:          strings.TrimSpace(in.Action),
		RiskTier:        tier,
		PrimaryGroup:    strings.TrimSpace(in.PrimaryGroup),
		EffectiveStatus: status,
	}

	// 1. Terminal approvals never escalate or re-expire.
	if status != statusPending {
		base.Outcome = EscalationOutcomeTerminal
		return base
	}

	// 2. Expiry strictly takes precedence over escalation.
	if !in.ExpiresAt.IsZero() && !now.Before(in.ExpiresAt) {
		base.Outcome = EscalationOutcomeExpired
		base.ShouldExpire = true
		base.EffectiveStatus = statusExpired
		return base
	}

	// 3. Route selection.
	compiled, ok := e.resolveCompiled(tier, in.PrimaryGroup, in.Action)
	if !ok {
		base.Outcome = EscalationOutcomeNoRoute
		return base
	}
	stages := compiled.stages
	base.PrimaryGroup = compiled.route.PrimaryGroup
	base.FallbackTarget = compiled.route.FallbackTarget
	base.TotalStages = len(stages)

	// 4. Determine the escalation anchor instant.
	anchor, ok := escalationAnchor(in, stages[0].After)
	if !ok {
		base.Outcome = EscalationOutcomeWithinWindow
		base.TargetGroup = compiled.route.PrimaryGroup
		return base
	}

	targetStage := stageReachedAt(stages, anchor, now.Time())
	nextAt := nextEscalationTimestamp(stages, anchor, targetStage, in.ExpiresAt)

	// 5. Not yet past the first escalation window.
	if targetStage == 0 {
		base.Outcome = EscalationOutcomeWithinWindow
		base.TargetGroup = compiled.route.PrimaryGroup
		base.NextEscalationAt = nextAt
		return base
	}

	// 6. Compute prior escalated stage from explicit stage counter and/or persisted
	// escalated_at timestamp so repeated evaluations never double-escalate.
	priorStage := max(in.LastEscalatedStage, 0)
	if !in.EscalatedAt.IsZero() {
		atPrior := stageReachedAt(stages, anchor, in.EscalatedAt.Time())
		if atPrior < 1 {
			atPrior = 1
		}
		if atPrior > priorStage {
			priorStage = atPrior
		}
	}
	if priorStage > len(stages) {
		priorStage = len(stages)
	}

	if targetStage <= priorStage {
		active := stages[priorStage-1]
		base.Outcome = EscalationOutcomeAlreadyEscalated
		base.Stage = priorStage
		base.PriorStage = priorStage
		base.StageName = active.Name
		base.TargetGroup = active.TargetGroup
		base.IsTerminalStage = priorStage == len(stages)
		base.IsFallback = active.IsFallback
		base.Severity = active.Severity
		if !in.EscalatedAt.IsZero() {
			base.EscalatedAt = in.EscalatedAt.String()
		}
		base.NextEscalationAt = nextEscalationTimestamp(stages, anchor, priorStage, in.ExpiresAt)
		return base
	}

	// 7. Advance deterministically to targetStage.
	fromGroup := compiled.route.PrimaryGroup
	if priorStage > 0 {
		fromGroup = stages[priorStage-1].TargetGroup
	}
	active := stages[targetStage-1]
	base.Outcome = EscalationOutcomeEscalated
	base.ShouldEscalate = true
	base.Stage = targetStage
	base.PriorStage = priorStage
	base.StageName = active.Name
	base.FromGroup = fromGroup
	base.TargetGroup = active.TargetGroup
	base.IsTerminalStage = targetStage == len(stages)
	base.IsFallback = active.IsFallback
	base.Severity = active.Severity
	base.EscalatedAt = now.String()
	base.NextEscalationAt = nextAt
	return base
}

func escalationAnchor(in ApprovalEscalationInput, firstWindow time.Duration) (time.Time, bool) {
	if !in.CreatedAt.IsZero() {
		return in.CreatedAt.Time(), true
	}
	if !in.EscalateAt.IsZero() {
		return in.EscalateAt.Time().Add(-firstWindow), true
	}
	return time.Time{}, false
}

func stageReachedAt(stages []ApprovalEscalationStage, anchor, at time.Time) int {
	elapsed := at.Sub(anchor)
	if elapsed <= 0 {
		return 0
	}
	reached := 0
	for i, st := range stages {
		if elapsed >= st.After {
			reached = i + 1
		} else {
			break
		}
	}
	return reached
}

func nextEscalationTimestamp(stages []ApprovalEscalationStage, anchor time.Time, currentStage int, expiresAt model.Timestamp) string {
	if currentStage < 0 || currentStage >= len(stages) {
		return ""
	}
	next := model.NewTimestamp(anchor.Add(stages[currentStage].After))
	if !expiresAt.IsZero() && !next.Before(expiresAt) {
		return ""
	}
	return next.String()
}

// ApprovalEscalationSweepOptions configures a tenant-scoped approval sweep that
// applies deterministic multi-stage fallback routing before optionally invoking
// auxiliary sweeps (break-glass and scoped-grant expiry).
type ApprovalEscalationSweepOptions struct {
	// Evaluator computes deterministic multi-stage fallback approver routing.
	// When nil, pending approvals use the record's escalate_at window while
	// preserving expiry precedence over escalation.
	Evaluator *ApprovalEscalationEvaluator
	// PrimaryGroupFor resolves the primary approver group for a pending approval
	// record and its live risk tier. When nil or returning "", DefaultPrimaryGroup
	// is used.
	PrimaryGroupFor func(rec model.Record, tier ActionRiskTier) string
	// DefaultPrimaryGroup supplies the primary approver group when PrimaryGroupFor
	// is nil or returns an empty string.
	DefaultPrimaryGroup string
	// IncludeAuxiliarySweeps, when true, also invokes the existing sweep handler
	// safely so break-glass expiry and scoped-grant expiry run in the same pass.
	IncludeAuxiliarySweeps bool
	// ValidateTarget optionally validates whether targetGroup is an eligible
	// escalation target for rec within tenant. Returning (false, nil) fails closed
	// and blocks escalation without updating escalated_at; returning an error
	// aborts the sweep batch.
	ValidateTarget func(ctx context.Context, tenant model.TenantID, targetGroup string, rec model.Record) (bool, error)
	// EnforceTargetEligibility, when true, requires live target eligibility
	// verification (via ValidateTarget or the module's approval authenticator and
	// authorizer) and fails closed if neither is available.
	EnforceTargetEligibility bool
}

// ApprovalEscalationSweepReport summarizes one bounded tenant-scoped approval
// escalation sweep.
type ApprovalEscalationSweepReport struct {
	Scanned           int                       `json:"scanned"`
	Escalated         int                       `json:"escalated"`
	Blocked           int                       `json:"blocked,omitempty"`
	Expired           int                       `json:"expired"`
	More              bool                      `json:"more"`
	BreakGlassExpired int                       `json:"breakglass_expired,omitempty"`
	GrantsExpired     int                       `json:"grants_expired,omitempty"`
	GrantReminders    int                       `json:"grant_reminders,omitempty"`
	Transitions       []ApprovalEscalationState `json:"transitions,omitempty"`
}

type escalationBlockKey struct {
	tenant      model.TenantID
	approvalID  string
	stage       int
	targetGroup string
}

type tenantEscalationEligibility struct {
	tenant        model.TenantID
	groupIDByName map[string][]string
	holders       []auth.Principal
}

func (m *Module) loadTenantEscalationEligibility(ctx context.Context, tenant model.TenantID) (*tenantEscalationEligibility, error) {
	if m.approvalAuthenticator == nil || m.approvalAuthorizer == nil {
		return nil, nil
	}
	checkCtx := auth.WithAuthorizationRecording(ctx, nil)
	population, err := m.approvalAuthenticator.TenantPrincipals(checkCtx, tenant, auth.AAL3)
	if err != nil {
		return nil, err
	}
	groups, err := m.approvalAuthenticator.SCIMListGroups(checkCtx, tenant)
	if err != nil {
		return nil, err
	}
	byName := make(map[string][]string, len(groups))
	for _, g := range groups {
		id := g.Group.ID.String()
		nameKey := strings.ToLower(strings.TrimSpace(g.Group.DisplayName))
		if nameKey != "" {
			byName[nameKey] = append(byName[nameKey], id)
		}
	}
	holders := make([]auth.Principal, 0, len(population))
	for _, p := range population {
		if p.Kind != auth.KindUser || p.UserID.IsZero() {
			continue
		}
		req := auth.Request{
			Principal:  p,
			Tenant:     tenant,
			Permission: permApprovalAdmin,
			Resource:   auth.ResourceFor(permApprovalAdmin),
			Purpose:    sdk.PurposeCurrentWhatIf,
		}
		if m.approvalAuthorizer.Authorize(checkCtx, req).Allow {
			holders = append(holders, p)
		}
	}
	return &tenantEscalationEligibility{
		tenant:        tenant,
		groupIDByName: byName,
		holders:       holders,
	}, nil
}

// hasEligibleApprover reports whether targetGroup resolves within this tenant to
// at least one active, permApprovalAdmin-authorized human principal who can
// decide rec without violating separation of duty or self-approval rules.
func (e *tenantEscalationEligibility) hasEligibleApprover(targetGroup string, rec model.Record, pols []model.Policy) bool {
	if e == nil {
		return false
	}
	target := strings.TrimSpace(targetGroup)
	if target == "" {
		return false
	}
	wantIDs := make(map[string]struct{}, 2)
	if parsed, err := model.ParseID(target); err == nil && !parsed.IsZero() {
		wantIDs[parsed.String()] = struct{}{}
	}
	for _, id := range e.groupIDByName[strings.ToLower(target)] {
		wantIDs[id] = struct{}{}
	}
	if len(wantIDs) == 0 {
		return false
	}
	launcher := rec.String(colLaunchedBy)
	needOtherThanLauncher := launcher != "" && requiresOtherThanLauncher(pols, rec.String(colAction), rec.String(colSubjectKind), rec.String(colChangeClass))
	for _, p := range e.holders {
		inGroup := false
		for _, gid := range p.GroupsIn(e.tenant) {
			if _, ok := wantIDs[gid]; ok {
				inGroup = true
				break
			}
		}
		if !inGroup {
			continue
		}
		if askDeciderRefusal(rec, signedInPerson(p)) != "" {
			continue
		}
		deciderRef := auth.PersonRef{User: p.UserID.String(), Actor: p.Actor()}
		if separationOfDutyRefusal(rec, deciderRef, pols) != "" {
			continue
		}
		if needOtherThanLauncher {
			if distinct, _ := auth.TwoDistinctPeople(auth.PersonRefFromActor(launcher), deciderRef, auth.AcceptWhenUndetermined); !distinct {
				continue
			}
		}
		return true
	}
	return false
}

func (m *Module) lockTenantSweep(tenant model.TenantID) func() {
	v, _ := m.sweepLocks.LoadOrStore(tenant, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// SweepTenant safely invokes the existing tenant-scoped sweep logic in sweep.go
// without requiring an HTTP request from the caller.
func (m *Module) SweepTenant(ctx context.Context, tenant model.TenantID) (ApprovalEscalationSweepReport, error) {
	if m == nil || m.data == nil {
		return ApprovalEscalationSweepReport{}, errors.New("governance: approval sweep requires module data")
	}
	if tenant.IsZero() || tenant.IsSystem() {
		return ApprovalEscalationSweepReport{}, errors.New("governance: approval sweep requires a business tenant")
	}
	rep, err := m.invokeExistingSweep(ctx, tenant)
	if err != nil {
		return ApprovalEscalationSweepReport{}, err
	}
	return ApprovalEscalationSweepReport{
		Scanned:           rep.Scanned,
		Escalated:         rep.Escalated,
		Expired:           rep.Expired,
		More:              rep.More,
		BreakGlassExpired: rep.BreakGlassExpired,
		GrantsExpired:     rep.GrantsExpired,
		GrantReminders:    rep.GrantReminders,
	}, nil
}

// SweepApprovalsWithRouting materializes approval expiry and multi-stage
// fallback escalation for one business tenant using bounded transactions.
//
// Expiry always takes precedence over escalation: an approval past expires_at
// transitions directly to expired and never escalates. Escalation updates
// escalated_at and appends structured audit metadata inside the transaction;
// findings and resolution events are emitted only after each batch commits.
func (m *Module) SweepApprovalsWithRouting(ctx context.Context, tenant model.TenantID, opts ApprovalEscalationSweepOptions) (ApprovalEscalationSweepReport, error) {
	var report ApprovalEscalationSweepReport
	if m == nil || m.data == nil {
		return report, errors.New("governance: approval sweep requires module data")
	}
	if tenant.IsZero() || tenant.IsSystem() {
		return report, errors.New("governance: approval sweep requires a business tenant")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	op, err := auth.NewSystemOperator("governance:approval-escalation-sweep", "governed approval escalation routing sweep")
	if err != nil {
		return report, err
	}
	mc := api.ModuleContext{
		Tenant:    tenant,
		Principal: op,
		Data:      tenantScopedData{data: m.data, tenant: tenant},
	}
	return m.sweepApprovalsWithRouting(ctx, tenant, mc, opts)
}

func (m *Module) sweepApprovalsWithRouting(ctx context.Context, tenant model.TenantID, mc api.ModuleContext, opts ApprovalEscalationSweepOptions) (ApprovalEscalationSweepReport, error) {
	var report ApprovalEscalationSweepReport
	if m == nil || m.data == nil {
		return report, errors.New("governance: approval sweep requires module data")
	}
	if tenant.IsZero() || tenant.IsSystem() {
		return report, errors.New("governance: approval sweep requires a business tenant")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	unlock := m.lockTenantSweep(tenant)
	defer unlock()

	// Load tenant-scoped active authorized approvers outside the write transaction
	// so escalation target verification never nests AuthView inside Mutate.
	var eligibility *tenantEscalationEligibility
	if opts.Evaluator != nil && opts.ValidateTarget == nil {
		var err error
		eligibility, err = m.loadTenantEscalationEligibility(ctx, tenant)
		if err != nil {
			return report, err
		}
	}

	type routedFinding struct {
		base   pendingFinding
		routed *ApprovalEscalationState
	}

	cursor := ""
	for it := 0; it < maxSweepIterations; it++ {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		var (
			batch             []routedFinding
			resolutions       []approvalDTO
			transitions       []ApprovalEscalationState
			pendingBlocked    []escalationBlockKey
			pendingBlockedSet map[escalationBlockKey]struct{}
			nextCur           string
			more              bool
			batchN            int
			escN              int
			routedN           int
			blockedN          int
			expN              int
		)
		err := m.data.Mutate(ctx, tenant, func(sc store.Scope) error {
			pendingBlocked = pendingBlocked[:0]
			pendingBlockedSet = nil
			repo, err := sc.Ext(approvalKind)
			if err != nil {
				return err
			}
			q := model.Query{
				Filters: []model.Filter{eq(colStatus, statusPending)},
				Limit:   maxSweepBatch,
				Cursor:  cursor,
			}
			recs, page, err := repo.List(ctx, q)
			if err != nil {
				return err
			}
			now := m.clock.Now()
			pols, err := loadApprovalPolicies(ctx, sc)
			if err != nil {
				return err
			}
			for _, rec := range recs {
				recPols, err := m.approvalPolicyLookup(ctx, sc, pols)(rec)
				if err != nil {
					return err
				}
				tier := liveRiskTier(recPols, rec)
				batchN++

				// Expiry strictly takes precedence over escalation.
				if exp, ok := tsValue(rec, colExpiresAt); ok && !now.Before(exp) {
					rec[colStatus] = statusExpired
					rec[colDecidedAt] = now.String()
					updated, err := repo.Update(ctx, rec)
					if err != nil {
						if isConflict(err) {
							continue
						}
						return err
					}
					id := updated.String(model.ColID)
					action := updated.String(colAction)
					batch = append(batch, routedFinding{
						base: pendingFinding{
							kind:     findingExpired,
							approval: id,
							action:   action,
							severity: sdkmodel.SeverityMedium,
						},
					})
					resolutions = append(resolutions, toApprovalDTO(updated, now, tier))
					expN++
					continue
				}

				// Evaluate multi-stage escalation routing when an evaluator is supplied.
				if opts.Evaluator != nil {
					primaryGroup := ""
					if opts.PrimaryGroupFor != nil {
						primaryGroup = strings.TrimSpace(opts.PrimaryGroupFor(rec, tier))
					}
					if primaryGroup == "" {
						primaryGroup = strings.TrimSpace(opts.DefaultPrimaryGroup)
					}
					createdAt, _ := tsValue(rec, model.ColCreatedAt)
					escalateAt, _ := tsValue(rec, colEscalateAt)
					expiresAt, _ := tsValue(rec, colExpiresAt)
					escalatedAt, _ := tsValue(rec, colEscalatedAt)

					state := opts.Evaluator.Evaluate(ApprovalEscalationInput{
						ApprovalID:   rec.String(model.ColID),
						Action:       rec.String(colAction),
						Status:       rec.String(colStatus),
						RiskTier:     tier,
						PrimaryGroup: primaryGroup,
						CreatedAt:    createdAt,
						EscalateAt:   escalateAt,
						ExpiresAt:    expiresAt,
						EscalatedAt:  escalatedAt,
					}, now)

					if state.ShouldEscalate {
						eligible := true
						blockReason := ""
						switch {
						case opts.ValidateTarget != nil:
							ok, err := opts.ValidateTarget(ctx, tenant, state.TargetGroup, rec)
							if err != nil {
								return err
							}
							if !ok {
								eligible = false
								blockReason = "target_ineligible"
							}
						case eligibility != nil:
							if !eligibility.hasEligibleApprover(state.TargetGroup, rec, recPols) {
								eligible = false
								blockReason = "no_eligible_approver"
							}
						case opts.EnforceTargetEligibility:
							eligible = false
							blockReason = "eligibility_verifier_unavailable"
						}
						if !eligible {
							blockedN++
							id := rec.String(model.ColID)
							key := escalationBlockKey{
								tenant:      tenant,
								approvalID:  id,
								stage:       state.Stage,
								targetGroup: strings.ToLower(state.TargetGroup),
							}
							_, alreadySeen := m.escalationBlocked.Load(key)
							_, seenInTx := pendingBlockedSet[key]
							if !alreadySeen && !seenInTx {
								meta := state.AuditMeta()
								meta["outcome"] = "blocked"
								meta["reason"] = blockReason
								if err := auditEvent(ctx, sc, mc, AuditActionApprovalEscalationBlocked, approvalKind, model.ID(id), meta); err != nil {
									return err
								}
								if pendingBlockedSet == nil {
									pendingBlockedSet = make(map[escalationBlockKey]struct{})
								}
								pendingBlockedSet[key] = struct{}{}
								pendingBlocked = append(pendingBlocked, key)
							}
							continue
						}

						rec[colEscalatedAt] = now.String()
						updated, err := repo.Update(ctx, rec)
						if err != nil {
							if isConflict(err) {
								continue
							}
							return err
						}
						id := updated.String(model.ColID)
						action := updated.String(colAction)
						state.ApprovalID = id
						if err := auditEvent(ctx, sc, mc, AuditActionApprovalEscalationRouted, approvalKind, model.ID(id), state.AuditMeta()); err != nil {
							return err
						}
						stCopy := state
						batch = append(batch, routedFinding{
							base: pendingFinding{
								kind:     findingEscalated,
								approval: id,
								action:   action,
								severity: state.Severity,
							},
							routed: &stCopy,
						})
						transitions = append(transitions, state)
						escN++
						routedN++
						continue
					}
					if state.Outcome != EscalationOutcomeNoRoute {
						continue
					}
				}

				// Standard single-shot escalation when no route matches or no evaluator is set.
				if esc, ok := tsValue(rec, colEscalateAt); ok && !now.Before(esc) && rec.String(colEscalatedAt) == "" {
					rec[colEscalatedAt] = now.String()
					updated, err := repo.Update(ctx, rec)
					if err != nil {
						if isConflict(err) {
							continue
						}
						return err
					}
					id := updated.String(model.ColID)
					action := updated.String(colAction)
					batch = append(batch, routedFinding{
						base: pendingFinding{
							kind:     findingEscalated,
							approval: id,
							action:   action,
							severity: sdkmodel.SeverityHigh,
						},
					})
					escN++
				}
			}
			nextCur, more = page.Cursor, page.HasMore
			if batchN > 0 {
				meta := map[string]any{
					"scanned":   batchN,
					"escalated": escN,
					"routed":    routedN,
					"expired":   expN,
				}
				if blockedN > 0 {
					meta["blocked"] = blockedN
				}
				return auditEvent(ctx, sc, mc, "governance.approval.sweep", approvalKind, "", meta)
			}
			return nil
		})
		if err != nil {
			return report, err
		}

		// Record blocked-escalation dedup keys strictly after the batch transaction commits.
		for _, key := range pendingBlocked {
			m.escalationBlocked.Store(key, struct{}{})
		}

		// Emit findings and resolutions strictly after the batch transaction commits.
		for _, item := range batch {
			if item.routed != nil {
				m.emitRoutedEscalationFinding(ctx, tenant, *item.routed)
			} else {
				m.emitApprovalFinding(ctx, tenant, item.base)
			}
		}
		for _, out := range resolutions {
			m.emitApprovalResolved(ctx, tenant, out)
		}

		report.Scanned += batchN
		report.Escalated += escN
		report.Blocked += blockedN
		report.Expired += expN
		report.Transitions = append(report.Transitions, transitions...)

		if !more || nextCur == "" {
			report.More = false
			break
		}
		cursor = nextCur
		if it == maxSweepIterations-1 {
			report.More = true
		}
	}

	if opts.IncludeAuxiliarySweeps {
		bgExpired, grantReport, err := m.sweepAuxiliary(ctx, tenant, mc)
		if err != nil {
			return report, err
		}
		report.BreakGlassExpired = bgExpired
		report.GrantsExpired = grantReport.Expired
		report.GrantReminders = grantReport.Reminders
	}

	return report, nil
}

// sweepAuxiliary runs the non-approval sweep passes (break-glass expiry and
// scoped-grant expiry) without re-evaluating approvals under non-routed rules.
func (m *Module) sweepAuxiliary(ctx context.Context, tenant model.TenantID, mc api.ModuleContext) (int, GrantExpiryReport, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "/approvals/sweep", nil)
	if err != nil {
		return 0, GrantExpiryReport{}, err
	}
	rec := &sweepResponseRecorder{}
	bgExpired, err := m.sweepBreakGlass(rec, req, mc)
	if err != nil {
		return 0, GrantExpiryReport{}, err
	}
	grantReport, err := m.SweepGrantExpiry(ctx, tenant)
	if err != nil {
		return bgExpired, GrantExpiryReport{}, err
	}
	return bgExpired, grantReport, nil
}

// emitRoutedEscalationFinding publishes a minimal-data escalation finding whose
// detail hash incorporates the deterministic routing transition (stage and
// target group) while preserving the fixed non-sensitive finding title template.
func (m *Module) emitRoutedEscalationFinding(ctx context.Context, tenant model.TenantID, state ApprovalEscalationState) {
	if m.host == nil {
		return
	}
	sev := state.Severity
	if !sev.Valid() {
		sev = sdkmodel.SeverityHigh
	}
	preimage := fmt.Sprintf("%s|%s|%s|stage=%d|target=%s|fallback=%s",
		findingEscalated, state.ApprovalID, state.Action, state.Stage, state.TargetGroup, state.FallbackTarget)
	sum := sha256.Sum256([]byte(preimage))
	finding := sdkmodel.FindingReport{
		Kind:        findingEscalated,
		Severity:    sev,
		SubjectKind: "approval",
		SubjectRef:  state.ApprovalID,
		Title:       "Approval request escalated — routed to fallback approver group",
		DetailHash:  hex.EncodeToString(sum[:]),
		OccurredAt:  m.clock.Now().Time(),
	}
	if err := m.host.Publish(ctx, event.FromObservation(tenant.String(), Name, finding)); err != nil {
		m.debugf("governance: emit routed escalation finding failed", "err", err)
	}
}

// invokeExistingSweep calls handleSweep in sweep.go safely without an external
// HTTP transport, reusing the exact production sweep, break-glass expiry, and
// scoped-grant expiry logic.
func (m *Module) invokeExistingSweep(ctx context.Context, tenant model.TenantID) (sweepReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	op, err := auth.NewSystemOperator("governance:background-sweep", "scheduled approval sweep")
	if err != nil {
		return sweepReport{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "/approvals/sweep", nil)
	if err != nil {
		return sweepReport{}, err
	}
	mc := api.ModuleContext{
		Tenant:    tenant,
		Principal: op,
		Data:      tenantScopedData{data: m.data, tenant: tenant},
	}
	rec := &sweepResponseRecorder{}
	m.handleSweep(rec, req, mc)
	status := rec.code
	if status == 0 {
		status = http.StatusOK
	}
	if status != http.StatusOK {
		return sweepReport{}, fmt.Errorf("governance: tenant sweep failed with status %d", status)
	}
	var report sweepReport
	if err := json.Unmarshal(rec.body.Bytes(), &report); err != nil {
		return sweepReport{}, fmt.Errorf("governance: decode sweep report: %w", err)
	}
	return report, nil
}

type tenantScopedData struct {
	data   api.ModuleData
	tenant model.TenantID
}

var _ api.ScopedData = tenantScopedData{}

func (d tenantScopedData) View(ctx context.Context, fn func(store.Scope) error) error {
	return d.data.View(ctx, d.tenant, fn)
}

func (d tenantScopedData) Mutate(ctx context.Context, fn func(store.Scope) error) error {
	return d.data.Mutate(ctx, d.tenant, fn)
}

func (d tenantScopedData) Export(context.Context, func(store.ExportScope) error) error {
	return errors.New("governance: export is not supported in tenant sweep scope")
}

type sweepResponseRecorder struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

var _ http.ResponseWriter = (*sweepResponseRecorder)(nil)

func (r *sweepResponseRecorder) Header() http.Header {
	if r.header == nil {
		r.header = make(http.Header)
	}
	return r.header
}

func (r *sweepResponseRecorder) Write(p []byte) (int, error) {
	if r.code == 0 {
		r.code = http.StatusOK
	}
	return r.body.Write(p)
}

func (r *sweepResponseRecorder) WriteHeader(statusCode int) {
	r.code = statusCode
}

// BackgroundSweepConfig configures an opt-in, bounded background approval sweep
// runner. The caller must explicitly supply Tenants; the governance module
// never enumerates tenants on its own.
type BackgroundSweepConfig struct {
	// Interval is the cadence between sweep ticks. Defaults to 30s when zero.
	Interval time.Duration
	// PerTenantTimeout bounds each per-tenant sweep call. Defaults to 15s when zero.
	PerTenantTimeout time.Duration
	// MaxTenantsPerTick caps the number of distinct business tenants swept per
	// tick. Defaults to 100 when zero.
	MaxTenantsPerTick int
	// MaxTicks optionally stops the runner automatically after this many completed
	// ticks. Zero runs until Stop is called or the parent context is canceled.
	MaxTicks int
	// RunImmediately executes one bounded tick before waiting for the first
	// Interval tick.
	RunImmediately bool
	// Tenants returns the explicit tenant IDs to sweep on each tick. Required.
	Tenants func(ctx context.Context) ([]model.TenantID, error)
	// SweepTenant optionally overrides the per-tenant sweep invocation. When nil,
	// the runner invokes Module.SweepApprovalsWithRouting (when RoutingOptions.Evaluator
	// is non-nil) or Module.SweepTenant (the existing sweep.go logic).
	SweepTenant func(ctx context.Context, tenant model.TenantID) (ApprovalEscalationSweepReport, error)
	// RoutingOptions configures optional multi-stage escalation routing when
	// SweepTenant is nil and Evaluator is non-nil.
	RoutingOptions ApprovalEscalationSweepOptions
	// OnTickError is optionally invoked when listing tenants or sweeping a tenant
	// fails or recovers from a panic. Called outside runner locks.
	OnTickError func(tenant model.TenantID, err error)
	// OnTickComplete is optionally invoked after each tick finishes. Called outside
	// runner locks after runner stats are updated.
	OnTickComplete func(summary BackgroundSweepTickSummary)
	// Logger optionally receives warning logs on errors and recovered panics.
	Logger *slog.Logger
}

// BackgroundSweepTickSummary reports the bounded outcome of one sweep tick.
type BackgroundSweepTickSummary struct {
	Tick             int64
	TenantsListed    int
	TenantsSwept     int
	TenantsTruncated bool
	Scanned          int
	Escalated        int
	Expired          int
	Errors           int
	Panics           int
	Duration         time.Duration
}

// BackgroundSweepStats aggregates lifetime counters across all ticks of a
// BackgroundSweepRunner.
type BackgroundSweepStats struct {
	Ticks        int64
	TenantsSwept int64
	Scanned      int64
	Escalated    int64
	Expired      int64
	Errors       int64
	Panics       int64
}

// BackgroundSweepRunner is an opt-in, bounded background helper that executes
// per-tenant approval sweeps with graceful context cancellation and panic
// recovery. It is safe for concurrent use.
type BackgroundSweepRunner struct {
	mod *Module
	cfg BackgroundSweepConfig

	sweepMu    sync.Mutex
	mu         sync.Mutex
	running    bool
	cancel     context.CancelFunc
	done       chan struct{}
	nextOffset int
	stats      BackgroundSweepStats
}

// NewBackgroundSweepRunner validates cfg and constructs an idle
// BackgroundSweepRunner. Call Start to launch the background loop, or RunOnce
// to run a single bounded tick synchronously.
func NewBackgroundSweepRunner(m *Module, cfg BackgroundSweepConfig) (*BackgroundSweepRunner, error) {
	if cfg.Tenants == nil {
		return nil, fmt.Errorf("%w: Tenants provider is required", ErrInvalidSweepRunnerConfig)
	}
	if cfg.SweepTenant == nil && m == nil {
		return nil, fmt.Errorf("%w: governance module or SweepTenant callback is required", ErrInvalidSweepRunnerConfig)
	}
	if cfg.Interval < 0 {
		return nil, fmt.Errorf("%w: Interval must not be negative", ErrInvalidSweepRunnerConfig)
	}
	if cfg.PerTenantTimeout < 0 {
		return nil, fmt.Errorf("%w: PerTenantTimeout must not be negative", ErrInvalidSweepRunnerConfig)
	}
	if cfg.MaxTenantsPerTick < 0 {
		return nil, fmt.Errorf("%w: MaxTenantsPerTick must not be negative", ErrInvalidSweepRunnerConfig)
	}
	if cfg.MaxTicks < 0 {
		return nil, fmt.Errorf("%w: MaxTicks must not be negative", ErrInvalidSweepRunnerConfig)
	}
	if cfg.Interval == 0 {
		cfg.Interval = defaultBackgroundSweepInterval
	}
	if cfg.PerTenantTimeout == 0 {
		cfg.PerTenantTimeout = defaultBackgroundSweepTimeout
	}
	if cfg.MaxTenantsPerTick == 0 {
		cfg.MaxTenantsPerTick = defaultBackgroundSweepMaxTenants
	}
	if cfg.Logger == nil && m != nil {
		cfg.Logger = m.log
	}
	return &BackgroundSweepRunner{
		mod: m,
		cfg: cfg,
	}, nil
}

// Start launches the single bounded background sweep goroutine tied to ctx.
// Canceling ctx or calling Stop halts the runner gracefully after any in-flight
// tenant sweep completes or observes cancellation.
func (r *BackgroundSweepRunner) Start(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	r.mu.Lock()
	if r.running {
		r.mu.Unlock()
		return ErrSweepRunnerAlreadyRunning
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	r.running = true
	r.cancel = cancel
	r.done = done
	r.mu.Unlock()

	go r.loop(runCtx, cancel, done)
	return nil
}

// Stop cancels the background sweep runner and waits for its loop to exit or
// until ctx expires. Stop is safe to call multiple times or on an idle runner.
func (r *BackgroundSweepRunner) Stop(ctx context.Context) error {
	r.mu.Lock()
	cancel := r.cancel
	done := r.done
	r.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done == nil {
		return nil
	}
	if ctx == nil {
		<-done
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Done returns a channel that is closed when the active run exits, or an
// already-closed channel if the runner has never been started.
func (r *BackgroundSweepRunner) Done() <-chan struct{} {
	r.mu.Lock()
	done := r.done
	r.mu.Unlock()
	if done == nil {
		return closedSweepDone
	}
	return done
}

// Running reports whether the background sweep loop is currently active.
func (r *BackgroundSweepRunner) Running() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.running
}

// Stats returns a snapshot of the runner's accumulated counters.
func (r *BackgroundSweepRunner) Stats() BackgroundSweepStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats
}

// RunOnce executes a single bounded sweep tick synchronously with per-tenant
// timeouts and panic recovery.
func (r *BackgroundSweepRunner) RunOnce(ctx context.Context) BackgroundSweepTickSummary {
	if ctx == nil {
		ctx = context.Background()
	}
	return r.runTick(ctx)
}

func (r *BackgroundSweepRunner) loop(ctx context.Context, cancel context.CancelFunc, done chan struct{}) {
	defer func() {
		cancel()
		r.mu.Lock()
		r.running = false
		r.cancel = nil
		r.mu.Unlock()
		close(done)
	}()

	completed := 0
	if r.cfg.RunImmediately {
		if ctx.Err() != nil {
			return
		}
		r.runTick(ctx)
		completed++
		if r.cfg.MaxTicks > 0 && completed >= r.cfg.MaxTicks {
			return
		}
	}

	ticker := time.NewTicker(r.cfg.Interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if ctx.Err() != nil {
				return
			}
			r.runTick(ctx)
			completed++
			if r.cfg.MaxTicks > 0 && completed >= r.cfg.MaxTicks {
				return
			}
		}
	}
}

func (r *BackgroundSweepRunner) runTick(ctx context.Context) BackgroundSweepTickSummary {
	r.sweepMu.Lock()
	defer r.sweepMu.Unlock()

	started := time.Now()
	var summary BackgroundSweepTickSummary

	tenants, panicked, err := r.safeListTenants(ctx)
	if panicked {
		summary.Panics++
	}
	if err != nil {
		summary.Errors++
		r.recordTickStats(&summary, started)
		r.notifyError("", err)
		r.notifyComplete(summary)
		return summary
	}

	filtered := make([]model.TenantID, 0, len(tenants))
	seen := make(map[model.TenantID]struct{}, len(tenants))
	for _, t := range tenants {
		if t.IsZero() || t.IsSystem() {
			continue
		}
		if _, dup := seen[t]; dup {
			continue
		}
		seen[t] = struct{}{}
		filtered = append(filtered, t)
	}
	summary.TenantsListed = len(filtered)
	if len(filtered) > r.cfg.MaxTenantsPerTick {
		limit := r.cfg.MaxTenantsPerTick
		r.mu.Lock()
		start := r.nextOffset % len(filtered)
		r.nextOffset = (start + limit) % len(filtered)
		r.mu.Unlock()
		window := make([]model.TenantID, 0, limit)
		for i := 0; i < limit; i++ {
			window = append(window, filtered[(start+i)%len(filtered)])
		}
		filtered = window
		summary.TenantsTruncated = true
	} else {
		r.mu.Lock()
		r.nextOffset = 0
		r.mu.Unlock()
	}

	for _, tenant := range filtered {
		if ctx.Err() != nil {
			break
		}
		rep, sweptPanic, sweepErr := r.safeSweepTenant(ctx, tenant)
		if sweptPanic {
			summary.Panics++
		}
		if sweepErr != nil {
			summary.Errors++
			r.notifyError(tenant, sweepErr)
			continue
		}
		summary.TenantsSwept++
		summary.Scanned += rep.Scanned
		summary.Escalated += rep.Escalated
		summary.Expired += rep.Expired
	}

	r.recordTickStats(&summary, started)
	r.notifyComplete(summary)
	return summary
}

func (r *BackgroundSweepRunner) safeListTenants(ctx context.Context) (tenants []model.TenantID, panicked bool, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			panicked = true
			err = fmt.Errorf("governance: background sweep tenant listing panic recovered: %v", rec)
			if r.cfg.Logger != nil {
				r.cfg.Logger.Warn("governance: background sweep tenant listing panic recovered", "panic", rec)
			}
		}
	}()
	tCtx, cancel := context.WithTimeout(ctx, r.cfg.PerTenantTimeout)
	defer cancel()
	tenants, err = r.cfg.Tenants(tCtx)
	return tenants, false, err
}

func (r *BackgroundSweepRunner) safeSweepTenant(ctx context.Context, tenant model.TenantID) (report ApprovalEscalationSweepReport, panicked bool, err error) {
	tCtx, cancel := context.WithTimeout(ctx, r.cfg.PerTenantTimeout)
	defer cancel()
	defer func() {
		if rec := recover(); rec != nil {
			panicked = true
			err = fmt.Errorf("governance: background sweep panic recovered for tenant %s: %v", tenant, rec)
			if r.cfg.Logger != nil {
				r.cfg.Logger.Warn("governance: background sweep panic recovered", "tenant", tenant.String(), "panic", rec)
			}
		}
	}()

	switch {
	case r.cfg.SweepTenant != nil:
		report, err = r.cfg.SweepTenant(tCtx, tenant)
	default:
		report, err = r.mod.SweepApprovalsWithRouting(tCtx, tenant, r.cfg.RoutingOptions)
	}
	return report, false, err
}

func (r *BackgroundSweepRunner) recordTickStats(summary *BackgroundSweepTickSummary, started time.Time) {
	summary.Duration = time.Since(started)
	r.mu.Lock()
	r.stats.Ticks++
	summary.Tick = r.stats.Ticks
	r.stats.TenantsSwept += int64(summary.TenantsSwept)
	r.stats.Scanned += int64(summary.Scanned)
	r.stats.Escalated += int64(summary.Escalated)
	r.stats.Expired += int64(summary.Expired)
	r.stats.Errors += int64(summary.Errors)
	r.stats.Panics += int64(summary.Panics)
	r.mu.Unlock()
}

func (r *BackgroundSweepRunner) notifyError(tenant model.TenantID, err error) {
	if r.cfg.OnTickError != nil {
		r.cfg.OnTickError(tenant, err)
	}
}

func (r *BackgroundSweepRunner) notifyComplete(summary BackgroundSweepTickSummary) {
	if r.cfg.OnTickComplete != nil {
		r.cfg.OnTickComplete(summary)
	}
}
