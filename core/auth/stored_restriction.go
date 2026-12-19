// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import "errors"

// Stored controls a build may not enforce.
//
// A control an administrator stored under Olivares AI Business lives in the open-core store
// and survives a package swap or a restore onto another build. A build that cannot enforce it
// refuses what it governs, to everyone but the administrators, until an administrator lifts it
// (modules/sessions stored_controls.go) or the edition is installed. These are the controls,
// their refusal and the error every enforcement point answers, so the API maps them in one
// place: 403 stored_restriction, with the refusal as its message.
const (
	// ControlLoginPosture is the deployment's stored login posture: single sign-on required,
	// or a network allow-list (login_posture_lift.go). Its refusal is login_enforcement_unavailable.
	ControlLoginPosture = "login-posture"
	// ControlManagedSCIM is an organization's managed SCIM target: the directory a person's
	// disablement and removal are pushed to.
	ControlManagedSCIM = "managed-scim"
	// ControlToolPins is an organization's pinned MCP tool definitions.
	ControlToolPins = "tool-pins"
	// ControlDepartmentPolicies is an organization's approval policies and DLP rulesets
	// assigned to a department, a group, a role or a person.
	ControlDepartmentPolicies = "department-policies"
	// ControlRecording is an organization's required recording of privileged sessions.
	ControlRecording = "recording"
	// ControlDecoys is the deployment's decoy credentials.
	ControlDecoys = "decoys"
)

// StoredControlKeys is every stored control, in the order the routes, the CLI and the console
// list them.
var StoredControlKeys = []string{
	ControlLoginPosture, ControlManagedSCIM, ControlToolPins, ControlDepartmentPolicies, ControlRecording, ControlDecoys,
}

// StoredRestrictionRefusal is what a build that cannot enforce control answers while it is in
// force: what is stored, why this build cannot honor it, and the two ways out.
func StoredRestrictionRefusal(control string) string {
	switch control {
	case ControlLoginPosture:
		return "Sign-in is open only to administrators: this server stores a login posture (single sign-on or a network allow-list) that this build cannot enforce. Install Olivares AI Business, or an administrator lifts the stored posture (olivares governance restrictions lift login-posture)."
	case ControlManagedSCIM:
		return "This organization stores a managed SCIM target, and this build cannot push to it: disabling or removing a person here would leave their access at the target alive. Install Olivares AI Business, or an administrator lifts the managed SCIM target (olivares governance restrictions lift managed-scim)."
	case ControlToolPins:
		return "This tool's definition no longer matches the definition this organization pinned, and this build cannot review or re-pin it. Install Olivares AI Business, or an administrator lifts the stored tool pins (olivares governance restrictions lift tool-pins --yes)."
	case ControlDepartmentPolicies:
		return "An approval policy or DLP ruleset this organization assigned to a department, group, role or person applies to you, and this build cannot select it. Install Olivares AI Business, or an administrator lifts the assigned policies (olivares governance restrictions lift department-policies)."
	case ControlRecording:
		return "This organization requires recording here, and this build cannot record. Install Olivares AI Business, or an administrator lifts the required recording (olivares governance restrictions lift recording)."
	case ControlDecoys:
		return "This server is configured with decoy credentials (OLIVARES_DECOY_CREDENTIALS_CONFIG), and this build plants none and watches for none. Install Olivares AI Business, or a superadmin lifts it (olivares governance restrictions lift decoys)."
	}
	return ""
}

// ErrStoredRestriction is matched by every StoredRestrictionError.
//
//nolint:revive,staticcheck // user-facing refusal sentence rendered directly to operators
var ErrStoredRestriction = errors.New("A control this server stores refuses this, and this build cannot enforce it. Install Olivares AI Business, or an administrator lifts it (olivares governance restrictions show names it).")

// StoredRestrictionError refuses what an in-force stored control governs.
type StoredRestrictionError struct {
	// Control is one of StoredControlKeys.
	Control string
}

func (e StoredRestrictionError) Error() string { return StoredRestrictionRefusal(e.Control) }

// Is matches ErrStoredRestriction.
func (e StoredRestrictionError) Is(target error) bool { return target == ErrStoredRestriction }

// ClientMessage is the refusal, for the API's error body.
func (e StoredRestrictionError) ClientMessage() string { return StoredRestrictionRefusal(e.Control) }
