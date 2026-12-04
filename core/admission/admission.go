// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package admission is the contract of the spend admission that a session launch, the model
// gateway and a scheduled job ask before they act: the request, its reservation, the budget
// and spend-limit decisions and their reasons. It holds data only. The budgets and spend limits
// that answer it are the FinOps module's (modules/finops, EDITIONS U3 and U5), which the
// Community build does not carry: there the callers hold no admission and nothing denies.
package admission

import (
	"errors"
	"strings"
)

// The scopes a caller admits under. Each can choose its own unreachable posture.
const (
	AdmissionScopeSessionLaunch = "session_launch"
	AdmissionScopeModelGateway  = "model_gateway"
	AdmissionScopeScheduledJob  = "scheduled_job"
)

const (
	// UnreachableDeny is the default: an admission that cannot be established is
	// refused. An empty Unreachable on AdmissionRequest means this value.
	UnreachableDeny UnreachablePosture = "deny"
	// UnreachableAllow is the explicit opt-in to admitting, with no hold, when the
	// admission cannot be established. It is never the default.
	UnreachableAllow UnreachablePosture = "allow"
)

// ReasonStoreUnreachable is the money-free reason of a deny-closed refusal: the store
// could not be read, or the key's state could not be established safely. Callers and
// the operator documentation match this string.
const ReasonStoreUnreachable = "budget store unreachable (deny-closed)"

// ReasonAdmissionIntegrity is the reason of a refusal whose key leads to an admission
// row no writer stores: a slot that is not a hold identity, or a hold that another row
// names too. The store was read, so the unreachable posture does not apply: the key is
// refused in every posture, with nothing written, until the row is repaired.
const ReasonAdmissionIntegrity = "admission row failed its integrity check (refused)"

// ErrAdmissionConflict is an idempotency key reused with a different payload.
var ErrAdmissionConflict = errors.New("finops: admission idempotency key reused with a different payload")

// UnreachablePosture is how Reserve answers when the admission cannot be established.
// The zero value and "deny" are the same: refuse.
type UnreachablePosture string

// ParseUnreachablePosture maps operator input. Empty is deny, and so is an unknown
// value: a typo must not weaken the gate.
func ParseUnreachablePosture(s string) UnreachablePosture {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "deny":
		return UnreachableDeny
	case "allow":
		return UnreachableAllow
	default:
		return UnreachableDeny
	}
}

// AdmissionRequest is the input to Reserve.
type AdmissionRequest struct { //nolint:revive // exported: Reserve's input in 35 files of core and modules; the rename is churn with no change of meaning
	// Scope is one of the three named caller surfaces. Required.
	Scope string
	// Dims is the provider-neutral attribution the budgets match on.
	Dims SpendDims
	// ActorRef, when set, also holds against that actor's spend limits.
	ActorRef string
	// Groups are directory group ids for spend-limit resolution.
	Groups []string
	// EstimateMicroUSD is the amount to hold. Zero HOLDS NOTHING: every enforcing
	// target is still evaluated, and a cap spent to or past its limit refuses, but no
	// ledger row is inserted and no handle is issued, so an admission of zero is
	// evaluated afresh on every call instead of being replayed.
	EstimateMicroUSD int64
	// IdempotencyKey is required, and it is bound to tenant, scope and the canonical
	// payload. A retry of the same call inside the replay window is answered with the
	// hold the call took, and a committed call with the hold it was charged under;
	// every other request carrying the key is evaluated against the ledger as it
	// stands. The same key with a different payload is ErrAdmissionConflict.
	IdempotencyKey string
	// Unreachable is deny by default. Set allow only when the operator has chosen
	// availability over evidence for this scope.
	Unreachable UnreachablePosture
}

// Reservation is the outcome of Reserve.
type Reservation struct {
	Allowed bool `json:"allowed"`
	// Handle is the hold identity to settle with Commit or Release; empty when the
	// admission holds nothing.
	Handle           string `json:"handle,omitempty"`
	Action           string `json:"action,omitempty"`
	BudgetID         string `json:"budget_id,omitempty"`
	BudgetName       string `json:"budget_name,omitempty"`
	Reason           string `json:"reason,omitempty"`
	EstimateMicroUSD int64  `json:"estimate_micro_usd,omitempty"`
	Replayed         bool   `json:"replayed,omitempty"`
	// SpendLimit says the refusal came from a per-seat spend limit and not from a
	// pooled budget: the two are different things to the operator who acts on them.
	SpendLimit bool `json:"spend_limit,omitempty"`
}

// ErrInvalidAdmission is admission input that cannot be acted on, and nothing is read
// or written for it. It is returned for a handle that is not a hold identity: neither
// empty nor the canonical text of a non-zero UUID. Reserve returns it for a request it
// cannot evaluate: an unknown scope, an empty or oversized idempotency key, or a
// negative estimate. Commit returns it for a negative actual amount.
var ErrInvalidAdmission = errors.New("finops: invalid admission request")

// SpendDims is the attribution of a prospective request, used by the pre-flight
// budget check. It is the public, provider-neutral subset of the cost dimensions an
// actuation seam (modelrouter / orchestration HITL gate) knows BEFORE a call.
//
// It crosses the wire inside the admission reserve document, so every field carries the
// snake_case name the other FinOps documents use; without the tags this one object would
// publish Go's field names in the schema and the client SDKs.
type SpendDims struct {
	ProviderRef string `json:"provider_ref,omitempty"`
	ModelRef    string `json:"model_ref,omitempty"`
	AgentRef    string `json:"agent_ref,omitempty"`
	SessionRef  string `json:"session_ref,omitempty"`
	Team        string `json:"team,omitempty"`
	Project     string `json:"project,omitempty"`

	WorkspaceRef  string `json:"workspace_ref,omitempty"`
	APIKeyRef     string `json:"api_key_ref,omitempty"`
	ServiceTier   string `json:"service_tier,omitempty"`
	ContextWindow string `json:"context_window,omitempty"`

	InferenceGeo string `json:"inference_geo,omitempty"`
	Gateway      string `json:"gateway,omitempty"`
	CostType     string `json:"cost_type,omitempty"`
	// IdentityRef is the FIRM roster identity (NHI/SPIFFE) the request runs as,
	// if the seam already knows it. Usually empty: the actuation seams carry only the
	// AgentRef (a free-text ref), so CheckBudget resolves the firm identity itself from
	// AgentRef/APIKeyRef/Actor when an identity-scoped budget exists — the seam stays
	// money-free and unchanged.
	IdentityRef string `json:"identity_ref,omitempty"`
	// RoutineRef is the Claude Code Routine (trigger) ref that originated the
	// spend. Populated by the orchestration seam when a scheduled/routine fire carries
	// a trigger id. Enables per-routine enforcing budgets (Denial-of-Wallet for
	// autonomous periodic agents).
	RoutineRef string `json:"routine_ref,omitempty"`
	// CostCenterRef is the accounting cost center code the request is
	// attributed to, if the seam already knows it. Usually empty at pre-flight:
	// CheckBudget resolves the CC from the mapping rules when a CC-scoped budget
	// exists and the seam did not supply it.
	CostCenterRef string `json:"cost_center_ref,omitempty"`
	// UserGroupRefs are directory group ids the acting user is a member of in the
	// tenant (the same identifiers auth.Principal.GroupsIn returns). FinOps cannot
	// resolve these from SpendDims because the seam deliberately carries no user id.
	UserGroupRefs []string `json:"user_group_refs,omitempty"`
	// AgentGroupRefs are agent-group slugs the acting agent belongs to. Seams may
	// supply them, but CheckBudget resolves them from AgentRef only when an enforcing
	// agent_group budget exists.
	AgentGroupRefs []string `json:"agent_group_refs,omitempty"`
}

// BudgetCheck is the pre-flight decision: whether a prospective request is within
// the budgets that scope it, and if not, the most restrictive enforcing action.
type BudgetCheck struct {
	Allowed       bool   `json:"allowed"`
	Action        string `json:"action,omitempty"` // "" when allowed; else throttle|block
	BudgetID      string `json:"budget_id,omitempty"`
	BudgetName    string `json:"budget_name,omitempty"`
	SpendMicroUSD int64  `json:"spend_micro_usd,omitempty"`
	LimitMicroUSD int64  `json:"limit_micro_usd,omitempty"`
	Reason        string `json:"reason,omitempty"`
}

// SpendLimitCheck is the per-seat pre-flight result.
type SpendLimitCheck struct {
	Allowed       bool
	Period        string
	SpendLimitID  string
	SpendMicroUSD int64
	LimitMicroUSD int64
}

// SessionBudgetSubject names one session whose budget limit a console wants to show:
// Key is the caller's own handle for the answer, SessionRef the session's canonical
// id and AgentRef the agent identity that drove it.
type SessionBudgetSubject struct {
	Key        string
	SessionRef string
	AgentRef   string
}

// SessionBudget is the limit of the most restrictive enabled budget scoped to one
// session or to its agent identity.
type SessionBudget struct {
	LimitMicroUSD int64
	Period        string
}
