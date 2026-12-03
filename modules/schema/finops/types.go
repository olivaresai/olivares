// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package finops

// Digest is a SHA-256 in exactly 64 lowercase hex characters.
type Digest string

// Name is the module's globally unique identifier (the runtime registry key).
const Name = "olivares.finops"

// knownPhase reports whether p is in the closed vocabulary at all. An unknown
// phase is corruption or a writer this binary does not have; either way it is an
// integrity fault, never "not held".
func KnownPhase(p AttemptPhase) bool {
	switch p {
	case PhasePrepared, PhaseDispatchPossible, PhaseOutcomeUnknown, PhaseUsageKnown,
		PhaseCostReady, PhaseSettled, phaseReleased, phaseExpired:
		return true
	}
	return false
}

// The phase vocabulary. Writers produce outcome_unknown (import) and prepared (T0);
// the rest are declared because the readers must classify a row they did not write
// rather than guess at it.
const (
	PhasePrepared         AttemptPhase = "prepared"
	PhaseDispatchPossible AttemptPhase = "dispatch_possible"
	PhaseOutcomeUnknown   AttemptPhase = "outcome_unknown"
	PhaseUsageKnown       AttemptPhase = "usage_known"
	PhaseCostReady        AttemptPhase = "cost_ready"
	PhaseSettled          AttemptPhase = "settled"
	phaseReleased         AttemptPhase = "released"
	phaseExpired          AttemptPhase = "expired"
)

// AttemptPhase is the parent's lifecycle phase (contract enums.phase).
type AttemptPhase string

// heldPhase reports whether a phase still holds its reservation children, i.e.
// whether its targets are money the tenant has not been released from
// (contract enums.held_phases). Terminal phases hold nothing.
func HeldPhase(p AttemptPhase) bool {
	switch p {
	case PhasePrepared, PhaseDispatchPossible, PhaseOutcomeUnknown, PhaseUsageKnown, PhaseCostReady:
		return true
	}
	return false
}

// listCap bounds an internal List page; it matches the store's own maximum.
const ListCap = 1000
