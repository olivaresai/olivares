// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package finops

// alertEvidenceComponent is one input. Rows/Pages are READ DIAGNOSTICS: they say
// how much was seen, never how much was owed.
type AlertEvidenceComponent struct {
	State  string   `json:"state"`
	Value  *string  `json:"value_micro_usd"`
	Causes []string `json:"causes,omitempty"`
	Rows   int      `json:"rows_read,omitempty"`
	Pages  int      `json:"pages_read,omitempty"`
}

// alertEvidenceEnvelope is the stored evidence. Field order is the serialization
// order: encoding/json writes struct fields in declaration order and this type
// contains NO maps, so its bytes are deterministic — which is what makes the digest
// reproducible without a bespoke canonicalizer.
type AlertEvidenceEnvelope struct {
	SchemaVersion int    `json:"schema_version"`
	DigestVersion int    `json:"digest_version"`
	AlertID       string `json:"alert_id"`
	TenantID      string `json:"tenant_id"`
	BudgetID      string `json:"budget_id"`

	Policy AlertEvidencePolicy `json:"policy"`
	Amount AlertEvidenceAmount `json:"amount"`

	Components AlertEvidenceComponents `json:"components"`
	Decision   AlertEvidenceDecision   `json:"decision"`
	Context    AlertEvidenceContext    `json:"context"`
	Legacy     AlertEvidenceLegacy     `json:"legacy"`
}

// alertEvidenceComponents describes each input separately, with its own state. A
// component that was not established carries no value.
type AlertEvidenceComponents struct {
	Cost    AlertEvidenceComponent `json:"cost"`
	Static  AlertEvidenceComponent `json:"static_reservation"`
	Dynamic AlertEvidenceComponent `json:"dynamic_reservation"`
}

// alertEvidenceLegacy classifies the number written into the historical column, so
// a reader can tell an exact amount from a bound and from a projection that is not
// available at all.
type AlertEvidenceLegacy struct {
	ValueKind     string `json:"value_kind"`
	SpendMicroUSD int64  `json:"spend_micro_usd"`
	Note          string `json:"note,omitempty"`
}

// alertEvidencePolicy is the policy AS READ for this evaluation: its identity, its
// version and the financial fields that were actually used. Policy.Spec is not
// copied wholesale — an envelope is evidence, not a place to park configuration or
// anything an operator may later put in that map.
type AlertEvidencePolicy struct {
	ID               string `json:"id"`
	Version          int64  `json:"version"`
	Name             string `json:"name"`
	Dimension        string `json:"dimension"`
	Key              string `json:"key"`
	Period           string `json:"period"`
	Currency         string `json:"currency"`
	Action           string `json:"action"`
	LimitMicroUSD    string `json:"limit_micro_usd"`
	ReservedMicroUSD string `json:"reserved_micro_usd,omitempty"`
	ConfigFault      string `json:"config_fault,omitempty"`
}

// alertEvidenceContext records what the read actually covered and when.
type AlertEvidenceContext struct {
	WindowStart string `json:"window_start,omitempty"`
	WindowEnd   string `json:"window_end,omitempty"`
	// WindowBounds names the interval convention rather than leaving a reader to
	// assume one.
	WindowBounds  string `json:"window_bounds"`
	Provenance    string `json:"provenance_filter"`
	ScopeResolved bool   `json:"scope_resolved"`
	ScopeColumn   string `json:"scope_column,omitempty"`
	ScopeValue    string `json:"scope_value,omitempty"`
	// ScopeValues is present only for a department subtree and for a provider whose spend
	// is recorded under more than one name. ScopeValue keeps the authored anchor; this
	// sorted set records the exact predicate read. A directory group's budget names the group
	// in ScopeValue and never its people.
	ScopeValues []string `json:"scope_values,omitempty"`
	// ScopeTokens is present only when the subject is a person or a group of people:
	// the read also took what their API tokens spent, whose rows name the person. An
	// envelope without it read the scope column alone.
	ScopeTokens bool   `json:"scope_tokens,omitempty"`
	EvaluatedAt string `json:"evaluated_at"`
	SampleAt    string `json:"sample_occurred_at"`
	// ReadConsistency states exactly what the enumeration can and cannot promise. It
	// is not a claim of a transactional snapshot.
	ReadConsistency string `json:"read_consistency"`
}

// alertEvidenceAmount is the classified effective consumption. Value is null when
// the class is unknown: there is no number, and none is invented.
type AlertEvidenceAmount struct {
	Class    string   `json:"class"`
	Value    *string  `json:"value_micro_usd"`
	Currency string   `json:"currency"`
	Causes   []string `json:"causes,omitempty"`
}

// alertEvidenceDecision is the crossing itself, kept apart from the amount: a
// proven crossing under a lower bound is a real crossing.
type AlertEvidenceDecision struct {
	Result string `json:"result"`
	// Threshold is the normalized decimal of the configured value, and Target is the
	// exact product with the limit — as a decimal when one terminates within the
	// helper's printable bound, and always as the exact rational num/den so no
	// reader has to trust a rounded figure.
	Threshold         string   `json:"threshold"`
	TargetMicroUSD    string   `json:"target_micro_usd,omitempty"`
	TargetNumerator   string   `json:"target_numerator"`
	TargetDenominator string   `json:"target_denominator"`
	LegacyPct         int      `json:"legacy_threshold_pct"`
	Causes            []string `json:"causes,omitempty"`
}
