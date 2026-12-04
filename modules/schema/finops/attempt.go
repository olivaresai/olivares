// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package finops

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// The two new owned entities.
const (
	// attemptKind is the metadata PARENT of one attempt. It carries no money: the
	// amounts live on the reservation children, and no read ever sums this table.
	AttemptKind model.Kind = "finops.attempt"
	// lifecycleScopeKind is the durable activation boundary — exactly one row per
	// business tenant, metadata only. It is not a lease, a cluster generation or a
	// global switch.
	LifecycleScopeKind model.Kind = "finops.lifecycle_scope"
)

// finops.attempt columns.
const (
	ColAttemptContractVersion = "contract_version"
	ColAttemptRef             = "attempt_ref"
	ColAttemptRequestRef      = "request_ref"
	ColAttemptHandle          = "handle"
	ColAttemptPhase           = "phase"
	ColAttemptBindingDigest   = "binding_digest"
	ColAttemptBinding         = "binding"
	ColAttemptTargets         = "targets"
	ColAttemptResvDigest      = "reservation_digest"
	ColAttemptEffectDigest    = "effect_digest"
	ColAttemptDispatchRef     = "dispatch_ref"
	ColAttemptAccountingAt    = "accounting_at"
	ColAttemptDispatchMarked  = "dispatch_marked_at"
	ColAttemptReviewAfter     = "review_after"
	ColAttemptSettledAt       = "settled_at"
	ColAttemptOwnerRef        = "owner_ref"
	ColAttemptOwnerEpoch      = "owner_epoch"
	ColAttemptOutcome         = "outcome"
	ColAttemptOutcomeDigest   = "outcome_digest"
	ColAttemptSettlementDgst  = "settlement_digest"
	ColAttemptSampleKey       = "sample_key"
	ColAttemptSampleID        = "sample_id"
	ColAttemptCostRecordID    = "cost_record_id"
	ColAttemptPublication     = "publication_state"
	ColAttemptResolutionEvid  = "resolution_evidence"
	ColAttemptLegacyHandles   = "legacy_handles"
	ColAttemptAccountingBasis = "accounting_basis"
)

// What the attempt and lifecycle-scope columns say about principals. A None
// reason cites the reader or validator lines that show its value names no
// account.
var (
	pdeclNoneAttemptID       = model.None("a row id parsed and checked by the attempt reader: attempt_reconcile.go:1034-1041, attempt_reconcile.go:1161-1174")
	pdeclNoneAttemptState    = model.None("a closed phase or publication state checked by the attempt reader: attempt_types.go:75-83, attempt_reconcile.go:1042-1046, attempt_reconcile.go:1115-1122")
	pdeclNoneAttemptDigest   = model.None("a 64-hex digest checked by validDigest and compared for integrity: attempt_types.go:343-357, attempt_reconcile.go:1055-1062, attempt_reconcile.go:1140-1160")
	pdeclNoneAttemptLater    = model.None("a later phase's value that no writer here sets; the reader only tests it for presence: attempt_schema.go:13-15, attempt_reconcile.go:1205, attempt_reconcile.go:1253-1258")
	pdeclNoneAttemptOwner    = model.None("an opaque recovery-owner label, bounded text the verified actor never comes from: attempt.go:57, attempt_types.go:959-962")
	pdeclNoneScopeState      = model.None("quiescing or active, checked by the scope reader: attempt_reconcile.go:194-197")
	pdeclNoneScopeActivation = model.None("a later cut's value that no writer sets and the scope reader never reads: attempt_schema.go:13-15, attempt_reconcile.go:190-260")
	pdeclNoneEvidenceRef     = model.None("an evidence reference's kind, opaque locator or digest, shape-checked only: attempt_types.go:475-516")
	pdeclNoneBindingField    = model.None("a status, attempt reference, entity id, route, adapter, estimate or digest field of a binding, checked for shape or against its entity rows only: attempt.go:281-283, attempt.go:319-344, attempt.go:360-373, attempt.go:382-423")
	pdeclNoneBindingCaller   = model.None("the subject's actor kind, credential, workspace, agent or session identity, checked as bounded text or ids and never resolved to an account: attempt.go:320-335, attempt.go:348-355")
	pdeclNoneAttribution     = model.None("an attribution dimension name, fact state or not-applicable rule, from closed sets or bounded text: attempt_types.go:128-133, attempt.go:286-317")
	pdeclNoneTarget          = model.None("a child id, policy id, kind, dimension, period, bound, action or digest the target planner sets: attempt.go:132, attempt.go:494-498, attempt.go:558-561")
	pdeclNoneImportCopy      = model.None("a digest, id, instant or reservation cell of the immutable import snapshot, compared for integrity only: attempt_reconcile.go:1175-1195, attempt_reconcile.go:1239")
	pdeclNoneBasisKind       = model.None("a closed accounting-basis kind: attempt_types.go:100-104, attempt_reconcile.go:1229-1238")
	pdeclNoneFrontier        = model.None("a digest, instant or handle of the frontier census, recomputed by the scope reader: attempt_reconcile.go:206-246, attempt_reconcile.go:2055")

	// pdeclEvidenceRefLeaves classifies every evidence reference, wherever a
	// document holds one.
	pdeclEvidenceRefLeaves = model.TypeLeaves(JSONEvidenceRef{}, pdeclLeaves(pdeclNoneEvidenceRef, "kind", "ref", "digest")...)

	// pdeclAttemptBinding declares an attempt's binding. Its subject is the
	// principal the attempt is admitted for: actor_ref is "user:<id>" or
	// "token:<id>", and user_id is the bare account id of a user actor
	// (attempt.go:345-350). The attribution values select which budgets and seat
	// limits apply to the attempt (attempt.go:485, attempt.go:536-538), so they
	// only narrow.
	pdeclAttemptBinding = model.Nested(JSONBinding{}, model.ClassAuthority, append(append(append(
		pdeclLeaves(pdeclNoneBindingField, "status", "request_ref", "predecessor_ref",
			"entities.provider_id", "entities.model_id", "entities.session_id", "entities.agent_id",
			"destination.profile_ref", "destination.profile_revision", "destination.provider_ref",
			"destination.model_ref", "destination.action", "destination.protocol", "destination.adapter_id",
			"destination.adapter_version", "destination.surface", "destination.inference_geo",
			"destination.credential_audience", "destination.auth_scheme", "destination.endpoint_digest",
			"destination.transport_digest", "destination.policy_id", "destination.policy_spec_digest",
			"destination.proxy_policy_digest", "destination.prepared_digest",
			"estimate.method", "estimate.revision", "estimate.price_digest"),
		pdeclLeaves(pdeclNoneBindingCaller, "subject.actor_kind", "subject.credential_id",
			"subject.agent_identity", "subject.session_identity", "subject.session_workspace_id",
			"subject.session_run_ref", "subject.untrusted_session_ref")...),
		pdeclLeaves(pdeclNoneAttribution, "attribution{key}", "attribution{}.state",
			"attribution{}.not_applicable_rule")...),
		model.Leaf("subject.actor_ref", model.Ref(model.EncodeUserRef, "")),
		model.Leaf("subject.user_id", model.Ref(model.EncodeUserID, "")),
		model.Leaf("attribution{}.values[]", model.Scan(model.ClassRestrict)),
		pdeclEvidenceRefLeaves)...)

	// pdeclAttemptTargets declares an attempt's target set. A seat-limit
	// target's scope key is the subject's actor_ref, and an actor-dimension
	// budget key must equal it (attempt.go:341, attempt.go:485, attempt.go:559).
	pdeclAttemptTargets = model.Nested([]JSONTarget(nil), model.ClassAuthority, append(
		pdeclLeaves(pdeclNoneTarget, "[].child_id", "[].policy_id", "[].policy_kind", "[].dimension",
			"[].period", "[].policy_spec_digest", "[].period_start", "[].period_end", "[].action"),
		model.Leaf("[].scope_key", model.Ref(model.EncodeUserRef, "")),
		model.Leaf("[].workspace_refs[]", pdeclBudgetKeyEvidence),
		pdeclEvidenceRefLeaves)...)

	// pdeclAttemptLegacy declares the immutable original of an imported hold. Its
	// child rows copy the reservation cells, including the scope key.
	pdeclAttemptLegacy = model.Nested([]JSONImportSnapshot(nil), model.ClassEvidence, append(
		pdeclLeaves(pdeclNoneImportCopy, "[].request_digest", "[].group_digest", "[].import_digest",
			"[].original_request.handle", "[].original_request.accounting_at",
			"[].original_request.children[].id", "[].original_request.review_after",
			"[].original_children[].id", "[].original_children[].policy_ref",
			"[].original_children[].policy_kind", "[].original_children[].dimension",
			"[].original_children[].period", "[].original_children[].period_start",
			"[].original_children[].state", "[].original_children[].handle",
			"[].original_children[].expires_at", "[].original_children[].settled_at"),
		model.Leaf("[].original_request.owner_ref", pdeclNoneAttemptOwner),
		model.Leaf("[].original_children[].dim_key", pdeclBudgetKeyEvidence),
		pdeclEvidenceRefLeaves)...)

	// pdeclAttemptBasis declares what an attempt's accounting instant means.
	pdeclAttemptBasis = model.Nested(JSONAccountingBasis{}, model.ClassEvidence,
		model.Leaf("kind", pdeclNoneBasisKind), pdeclEvidenceRefLeaves)

	// pdeclScopeFrontier declares the durable activation census.
	pdeclScopeFrontier = model.Nested(JSONFrontier{}, model.ClassEvidence, append(
		pdeclLeaves(pdeclNoneFrontier, "frontier_digest", "frontier_at", "pending_groups[].handle",
			"pending_groups[].group_digest", "pending_group_digest", "historical_terminal_digest"),
		pdeclEvidenceRefLeaves)...)
)

type JSONBinding struct {
	Status          string                         `json:"status"`
	RequestRef      string                         `json:"request_ref"`
	PredecessorRef  *string                        `json:"predecessor_ref,omitempty"`
	Subject         JSONSubject                    `json:"subject"`
	Entities        JSONEntities                   `json:"entities"`
	Destination     JSONDestination                `json:"destination"`
	Attribution     map[string]JSONAttributionFact `json:"attribution"`
	Estimate        JSONEstimate                   `json:"estimate"`
	ApplySeatLimits bool                           `json:"apply_seat_limits"`
	AuthorityRefs   []JSONEvidenceRef              `json:"authority_refs"`
}

type JSONDestination struct {
	ProfileRef         string  `json:"profile_ref"`
	ProfileRevision    string  `json:"profile_revision"`
	ProviderRef        string  `json:"provider_ref"`
	ModelRef           string  `json:"model_ref"`
	Action             string  `json:"action"`
	Protocol           string  `json:"protocol"`
	AdapterID          string  `json:"adapter_id"`
	AdapterVersion     string  `json:"adapter_version"`
	Surface            string  `json:"surface"`
	InferenceGeo       string  `json:"inference_geo"`
	CredentialAudience string  `json:"credential_audience"`
	AuthScheme         string  `json:"auth_scheme"`
	EndpointDigest     string  `json:"endpoint_digest"`
	TransportDigest    string  `json:"transport_digest"`
	PolicyID           string  `json:"policy_id"`
	PolicyVersion      JSONInt `json:"policy_version"`
	PolicySpecDigest   string  `json:"policy_spec_digest"`
	ProxyPolicyDigest  string  `json:"proxy_policy_digest"`
	PreparedDigest     string  `json:"prepared_digest"`
	PreparedBytes      JSONInt `json:"prepared_bytes"`
	MaxOutputTokens    JSONInt `json:"max_output_tokens"`
	MaxRequestBytes    JSONInt `json:"max_request_bytes"`
	MaxResponseBytes   JSONInt `json:"max_response_bytes"`
	TimeoutNanos       JSONInt `json:"timeout_nanos"`
}

// jsonInt is an int64 that travels as a decimal string.
type JSONInt int64

func (v *JSONInt) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("finops: integer field is not a decimal string: %w", err)
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return fmt.Errorf("finops: integer field %q is not a canonical int64", s)
	}
	// Round-trip check: "007", "+7" and " 7" all parse, and none of them is the
	// canonical form this codec writes. A value that does not re-render to the
	// bytes it arrived as was not written by this codec.
	if strconv.FormatInt(n, 10) != s {
		return fmt.Errorf("finops: integer field %q is not canonical decimal", s)
	}
	*v = JSONInt(n)
	return nil
}

func (v JSONInt) MarshalJSON() ([]byte, error) {
	return json.Marshal(strconv.FormatInt(int64(v), 10))
}

type JSONAttributionFact struct {
	State             string            `json:"state"`
	Values            []string          `json:"values"`
	Evidence          []JSONEvidenceRef `json:"evidence"`
	NotApplicableRule string            `json:"not_applicable_rule"`
}

// jsonEvidenceRef is the wire shape of an EvidenceRef.
type JSONEvidenceRef struct {
	Kind     string  `json:"kind"`
	Ref      string  `json:"ref"`
	Digest   string  `json:"digest"`
	AuditSeq JSONInt `json:"audit_seq"`
	Version  JSONInt `json:"version"`
}

type JSONEstimate struct {
	AmountMicroUSD   JSONInt           `json:"amount_micro_usd"`
	Method           string            `json:"method"`
	Revision         string            `json:"revision"`
	InputBound       *JSONInt          `json:"input_bound,omitempty"`
	OutputBound      *JSONInt          `json:"output_bound,omitempty"`
	RateRefs         []JSONEvidenceRef `json:"rate_refs"`
	PriceDigest      string            `json:"price_digest"`
	QualificationRef JSONEvidenceRef   `json:"qualification_ref"`
}

type JSONEntities struct {
	ProviderID string `json:"provider_id"`
	ModelID    string `json:"model_id"`
	SessionID  string `json:"session_id"`
	AgentID    string `json:"agent_id"`
}

type JSONSubject struct {
	ActorRef            string            `json:"actor_ref"`
	ActorKind           string            `json:"actor_kind"`
	UserID              string            `json:"user_id"`
	CredentialID        string            `json:"credential_id"`
	AgentIdentity       string            `json:"agent_identity"`
	SessionIdentity     string            `json:"session_identity"`
	SessionWorkspaceID  string            `json:"session_workspace_id"`
	SessionRunRef       string            `json:"session_run_ref"`
	SessionFence        JSONInt           `json:"session_fence"`
	DelegationRefs      []JSONEvidenceRef `json:"delegation_refs"`
	UntrustedSessionRef string            `json:"untrusted_session_ref"`
}

type JSONTarget struct {
	ChildID                string            `json:"child_id"`
	PolicyID               string            `json:"policy_id"`
	PolicyKind             string            `json:"policy_kind"`
	Dimension              string            `json:"dimension"`
	ScopeKey               string            `json:"scope_key"`
	Period                 string            `json:"period"`
	PolicyVersion          *JSONInt          `json:"policy_version,omitempty"`
	PolicySpecDigest       *string           `json:"policy_spec_digest,omitempty"`
	PeriodStart            string            `json:"period_start"`
	PeriodEnd              string            `json:"period_end"`
	HasPeriodBounds        bool              `json:"has_period_bounds"`
	LimitMicroUSD          *JSONInt          `json:"limit_micro_usd,omitempty"`
	StaticReservedMicroUSD *JSONInt          `json:"static_reserved_micro_usd,omitempty"`
	Action                 string            `json:"action"`
	Membership             []JSONEvidenceRef `json:"membership"`
	WorkspaceRefs          []string          `json:"workspace_refs,omitempty"`
}

// jsonImportSnapshot is the immutable original of one imported handle. The
// original child rows are stored as an ORDERED list of column/value string pairs
// rather than a free map: a model.Record round-tripped through encoding/json would
// come back with float64 amounts, which is precisely the corruption this codec
// exists to make impossible.
type JSONImportSnapshot struct {
	RequestDigest    string            `json:"request_digest"`
	GroupDigest      string            `json:"group_digest"`
	ImportDigest     string            `json:"import_digest"`
	OriginalRequest  JSONImportRequest `json:"original_request"`
	OriginalChildren []JSONChildRow    `json:"original_children"`
	FrontierRef      *JSONEvidenceRef  `json:"frontier_ref,omitempty"`
}

type JSONImportRequest struct {
	Handle             string             `json:"handle"`
	AccountingAt       *string            `json:"accounting_at,omitempty"`
	AccountingEvidence []JSONEvidenceRef  `json:"accounting_evidence"`
	Children           []JSONChildVersion `json:"children"`
	OwnerRef           string             `json:"owner_ref"`
	ReviewAfter        string             `json:"review_after"`
	Evidence           []JSONEvidenceRef  `json:"evidence"`
}

type JSONChildVersion struct {
	ID      string  `json:"id"`
	Version JSONInt `json:"version"`
}

// jsonChildRow is one original reservation row in the CLOSED column set of the
// reservation schema. Text cells travel as strings, integer cells as decimal
// strings, and an absent nullable cell is absent rather than empty.
type JSONChildRow struct {
	ID         string `json:"id"`
	PolicyRef  string `json:"policy_ref"`
	PolicyKind string `json:"policy_kind"`
	// Dimension is the ONE nullable text cell of the historical reservation row, and
	// it is a POINTER for that reason: the schema allows NULL, and NULL is not the
	// present empty string. Collapsing them (which the first cut did) makes an
	// absence the import never knew indistinguishable from a value the operator
	// deliberately configured, under the same group digest.
	Dimension   *string `json:"dimension,omitempty"`
	ScopeKey    string  `json:"dim_key"`
	Period      string  `json:"period"`
	PeriodStart string  `json:"period_start"`
	Seq         JSONInt `json:"seq"`
	Amount      JSONInt `json:"amount_micro_usd"`
	Actual      JSONInt `json:"actual_micro_usd"`
	State       string  `json:"state"`
	Handle      string  `json:"handle"`
	ExpiresAt   string  `json:"expires_at"`
	SettledAt   *string `json:"settled_at,omitempty"`
	Version     JSONInt `json:"version"`
}

type JSONAccountingBasis struct {
	Kind     string            `json:"kind"`
	Evidence []JSONEvidenceRef `json:"evidence"`
}

// jsonFrontier is the durable census.
type JSONFrontier struct {
	FrontierDigest           string                `json:"frontier_digest"`
	FrontierAt               string                `json:"frontier_at"`
	PendingGroups            []JSONPendingGroup    `json:"pending_groups"`
	PendingGroupCount        JSONInt               `json:"pending_group_count"`
	PendingGroupDigest       string                `json:"pending_group_digest"`
	HistoricalTerminalDigest string                `json:"historical_terminal_digest"`
	HistoricalTerminalCount  JSONInt               `json:"historical_terminal_count"`
	OriginalRequest          JSONActivationRequest `json:"original_request"`
	Evidence                 []JSONEvidenceRef     `json:"evidence"`
}

// jsonPendingGroup is one legacy handle group frozen in the frontier: its handle,
// the digest of its complete original rows and how many rows that digest covers.
// The rows themselves are NOT copied here — a second monetary ledger is exactly
// what the contract forbids — and the digest is what an import is checked against.
type JSONPendingGroup struct {
	Handle      string  `json:"handle"`
	GroupDigest string  `json:"group_digest"`
	ChildCount  JSONInt `json:"child_count"`
}

type JSONActivationRequest struct {
	ExpectedVersion JSONInt           `json:"expected_version"`
	Evidence        []JSONEvidenceRef `json:"evidence"`
}

// registerAttemptSchema declares the attempt parent and the lifecycle scope. It is
// called from RegisterSchema.
func registerAttemptSchema(reg store.ExtensionRegistry) error {
	if err := reg.Register(model.EntityDescriptor{
		Kind:  AttemptKind,
		Table: attemptTable,
		Fields: []model.FieldSpec{
			{Name: ColAttemptContractVersion, Kind: model.KindInt},
			{Name: ColAttemptRef, Kind: model.KindText, Principal: pdeclNoneAttemptRef},
			{Name: ColAttemptRequestRef, Kind: model.KindText, Principal: pdeclNoneAttemptRef},
			{Name: ColAttemptHandle, Kind: model.KindUUID, Principal: pdeclNoneAttemptID},
			{Name: ColAttemptPhase, Kind: model.KindText, Principal: pdeclNoneAttemptState},
			{Name: ColAttemptBindingDigest, Kind: model.KindText, Principal: pdeclNoneAttemptDigest},
			{Name: ColAttemptBinding, Kind: model.KindJSON, Principal: pdeclAttemptBinding},
			{Name: ColAttemptTargets, Kind: model.KindJSON, Principal: pdeclAttemptTargets},
			{Name: ColAttemptResvDigest, Kind: model.KindText, Principal: pdeclNoneAttemptDigest},
			// Everything below is a LATER phase's field. Declared now, NULL now: the
			// additive reconciliation can add a nullable column to a populated table
			// and cannot add a NOT NULL one, so declaring the complete shape here is
			// what keeps the settlement cut from needing a hand-authored migration
			// over money-bearing rows.
			{Name: ColAttemptEffectDigest, Kind: model.KindText, Nullable: true, Principal: pdeclNoneAttemptDigest},
			{Name: ColAttemptDispatchRef, Kind: model.KindText, Nullable: true, Principal: pdeclNoneAttemptLater},
			{Name: ColAttemptAccountingAt, Kind: model.KindTimestamp, Nullable: true},
			{Name: ColAttemptDispatchMarked, Kind: model.KindTimestamp, Nullable: true},
			{Name: ColAttemptReviewAfter, Kind: model.KindTimestamp},
			{Name: ColAttemptSettledAt, Kind: model.KindTimestamp, Nullable: true},
			{Name: ColAttemptOwnerRef, Kind: model.KindText, Principal: pdeclNoneAttemptOwner},
			{Name: ColAttemptOwnerEpoch, Kind: model.KindInt},
			{Name: ColAttemptOutcome, Kind: model.KindJSON, Nullable: true, Principal: pdeclNoneAttemptLater},
			{Name: ColAttemptOutcomeDigest, Kind: model.KindText, Nullable: true, Principal: pdeclNoneAttemptDigest},
			{Name: ColAttemptSettlementDgst, Kind: model.KindText, Nullable: true, Principal: pdeclNoneAttemptDigest},
			{Name: ColAttemptSampleKey, Kind: model.KindText, Nullable: true, Principal: pdeclNoneAttemptLater},
			{Name: ColAttemptSampleID, Kind: model.KindUUID, Nullable: true, Principal: pdeclNoneAttemptID},
			{Name: ColAttemptCostRecordID, Kind: model.KindUUID, Nullable: true, Principal: pdeclNoneAttemptID},
			{Name: ColAttemptPublication, Kind: model.KindText, Principal: pdeclNoneAttemptState},
			{Name: ColAttemptResolutionEvid, Kind: model.KindJSON, Nullable: true, Principal: pdeclNoneAttemptLater},
			{Name: ColAttemptLegacyHandles, Kind: model.KindJSON, Nullable: true, Principal: pdeclAttemptLegacy},
			{Name: ColAttemptAccountingBasis, Kind: model.KindJSON, Principal: pdeclAttemptBasis},
		},
		Indexes: []model.IndexSpec{
			{
				// The accounting identity. Tenant-leading.
				Name:    "finops_attempt_ref_uniq",
				Columns: []string{model.ColTenantID, ColAttemptRef},
				Unique:  true,
			},
			{
				// One reservation handle is owned by exactly ONE parent. This index is
				// what makes a second import of the same handle a database conflict
				// rather than a second obligation.
				Name:    "finops_attempt_handle_uniq",
				Columns: []string{model.ColTenantID, ColAttemptHandle},
				Unique:  true,
			},
			{
				Name:    "finops_attempt_due_idx",
				Columns: []string{model.ColTenantID, ColAttemptPhase, ColAttemptReviewAfter},
			},
		},
	}); err != nil {
		return err
	}

	return reg.Register(model.EntityDescriptor{
		Kind:  LifecycleScopeKind,
		Table: lifecycleScopeTable,
		Fields: []model.FieldSpec{
			{Name: ColScopeState, Kind: model.KindText, Principal: pdeclNoneScopeState},
			{Name: ColScopeFrontierAt, Kind: model.KindTimestamp},
			{Name: ColScopeActivated, Kind: model.KindTimestamp, Nullable: true},
			{Name: ColScopeFrontier, Kind: model.KindJSON, Principal: pdeclScopeFrontier},
			{Name: colScopeActivation, Kind: model.KindJSON, Nullable: true, Principal: pdeclNoneScopeActivation},
		},
		Indexes: []model.IndexSpec{{
			// EXACTLY ONE per tenant. The uniqueness is the whole mechanism: a second
			// Begin cannot create a second frontier beside the first.
			Name:    "finops_lifecycle_scope_tenant_uniq",
			Columns: []string{model.ColTenantID},
			Unique:  true,
		}},
	})
}

const (
	attemptTable        = "finops_attempt"
	lifecycleScopeTable = "finops_lifecycle_scope"
)

// finops.lifecycle_scope columns.
const (
	ColScopeState      = "state"
	ColScopeFrontierAt = "frontier_at"
	ColScopeActivated  = "activated_at"
	ColScopeFrontier   = "frontier"
	colScopeActivation = "activation_evidence"
)

// finops.budget_reservation ADDITIVE lifecycle linkage (both nullable; a legacy
// row keeps NULL in both and is read by the legacy branch).
const (
	ColResvAttemptRef       = "attempt_ref"
	ColResvLifecycleVersion = "lifecycle_version"
)
