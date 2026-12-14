// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package license

import (
	"errors"
	"fmt"
	"time"
)

// ErrAddonRequiresLicense is the STABLE, wire-visible refusal of a commercial add-on
// operation. It is the open-core half of the AddonGate contract: the CLOSED enterprise
// build decides (it is the only build that consumes an attested entitlement), and this sentinel lets
// the open binary's error mappers turn that
// decision into one status code and one code string instead of a generic 500.
//
// THE SEAM, and why it is shaped this way. The enterprise overlay lives in a separate
// repository and cannot export a type the open binary matches on; the open binary must not
// grow a dependency on the overlay either. So the sentinel lives HERE, in the open core,
// exactly as core/auth.ErrMultiIDPRequiresEnterprise does for the second-IdP line — a
// sentinel defined open, returned closed. The enterprise gate wraps this error; every open
// mapper matches it with errors.Is.
//
// IT GATES NOTHING BY ITSELF. No open-core path constructs it: the open build has no add-on
// to refuse, so this file is inert there, in the same way core/auth keeps
// ErrUserCapRequiresEnterprise mapped to its own 403 after B10 made it unreachable. Wiring a
// code is not wiring a control.
var ErrAddonRequiresLicense = errors.New("license: addon_requires_license")

// ErrNotActivated is the refusal of a valid license that opens its edition only on the one
// server it is activated on, on a server that holds no activation for it. It is told apart
// from "not licensed" because the person already bought the edition: the next step is the
// activation, not a purchase. Like ErrAddonRequiresLicense it is defined open and returned
// by the closed build; the open build never constructs it.
var ErrNotActivated = errors.New("license: valid, not activated on this server")

// ActivationCommand is the one command that activates a license on the server it runs for.
// The identifiers are the ones the customer portal shows for the purchase.
const ActivationCommand = "olivares license connect start --data-dir <data directory> --business-id <id> --holder-id <id> --license-id <id>"

// NotActivatedSentence is what a person reads wherever ErrNotActivated answers.
const NotActivatedSentence = "The license installed on this server is valid but not activated on this server. " +
	"Activate it with: " + ActivationCommand + " (the identifiers your customer portal shows), " +
	"then run the same command again once the purchase owner approves."

// ErrNotRenewed is the refusal of a valid license activated on this server whose instance lease
// ended without a renewal: the server could not reach the license service. The next step is to
// connect the server, not a purchase or an activation. Defined open, returned by the closed build.
var ErrNotRenewed = errors.New("license: not renewed on this server")

// NotRenewedSentence is what a person reads wherever ErrNotRenewed answers.
const NotRenewedSentence = "license not renewed: connect this server to renew"

// ErrRenewalRefused is the refusal of a valid license activated on this server whose lease the
// license service answered and refused to renew (this server is no longer the one it is activated
// on, another server holds the lease, the license no longer covers it). The server is connected, so
// its next step is not to connect it: the reason is on the license card and in `license status`.
// Defined open, returned by the closed build.
var ErrRenewalRefused = errors.New("license: renewal refused by the license service")

// RenewalRefusedSentence is what a person reads wherever ErrRenewalRefused answers.
const RenewalRefusedSentence = "license renewal refused by the license service: run olivares license status for the reason"

// LeaseEndedNext is what the license card and `license status` add to a refusal that ended this
// server's lease: what stopped, what still works, and where to look.
const LeaseEndedNext = "paid features are stopped on this server and everything stored stays readable; check the subscription in your customer portal"

// Renewal states of an activated instance lease, as the license card and `license status` name them.
const (
	// RenewalFailing: a renewal failed and the lease is still running.
	RenewalFailing = "failing"
	// RenewalRefused: the license service answered and refused the renewal. The lease may still be
	// running (its end is then given), or the service's refusal ended it (ErrRenewalRefused).
	RenewalRefused = "refused"
	// RenewalNotRenewed: the lease ended without a renewal and no service refused it; the edition
	// is refused (ErrNotRenewed).
	RenewalNotRenewed = "not_renewed"
)

// renewalRefusals is what a person reads for each refusal code the license service answers a lease
// renewal with. The codes are the connect-v1 vocabulary (core/license/connectv1), which the engine
// already restricts to its known codes; any other code gets no reason.
var renewalRefusals = map[string]string{
	"binding_denied":     "this server is no longer the one this license is activated on",
	"authority_denied":   "the license no longer covers this server",
	"operation_conflict": "another server holds the lease of this license",
	"proof_invalid":      "the license service did not accept this server's proof of identity",
	"proof_required":     "the license service did not accept this server's proof of identity",
}

// RenewalWarning is the sentence the license card and `license status` show for a renewal state,
// with the hours left until the lease ends (rounded up) while it is still running (left > 0).
// reason is the license service's refusal code, for RenewalRefused. "" for no state.
func RenewalWarning(state string, left time.Duration, reason string) string {
	hoursLeft := func() string {
		hours := int((left + time.Hour - 1) / time.Hour)
		unit := "hours"
		if hours == 1 {
			unit = "hour"
		}
		return fmt.Sprintf("%d %s left", hours, unit)
	}
	switch state {
	case RenewalFailing:
		return "license renewal failed: " + hoursLeft() + "; connect this server to renew"
	case RenewalRefused:
		sentence := "license renewal refused by the license service"
		if why := renewalRefusals[reason]; why != "" {
			sentence += ": " + why
		}
		if left > 0 {
			sentence += "; " + hoursLeft()
		}
		return sentence
	case RenewalNotRenewed:
		return NotRenewedSentence
	}
	return ""
}

// InstanceLeasePolicy is the signed clock_policy of a credential that opens its edition only on
// the server it is activated on, under an instance lease the license service renews (the
// Worker's INSTANCE_LEASE_POLICY). Such a license is never renewed by installing a file: its next
// step is an activation, or the renewal state of its lease.
const InstanceLeasePolicy = "instance-lease-v1"

// How the next paid term of a valid license reaches this server, as server-info, the license card
// and `license status` name it (renewed_by).
const (
	// RenewedByService: this server renews the license itself with the license service. A renewed
	// term arrives with no new file, no reinstall and no restart: there is nothing to do.
	RenewedByService = "service"
	// RenewedByFile: nothing on this server renews the license. The installed file ends at its own
	// end; the next term is a new license file, installed before that date.
	RenewedByFile = "file"
)

// RenewedByNote is the sentence `license status` prints for renewed_by, with end the instant the
// installed license stops (its effective term); "" for any other value.
func RenewedByNote(renewedBy string, end time.Time) string {
	switch renewedBy {
	case RenewedByService:
		return "this server renews this license itself with the license service: nothing to do"
	case RenewedByFile:
		return "nothing on this server renews this license: install the license file for the next term before " +
			end.UTC().Format(time.RFC3339) + " (olivares license install; no restart is needed)"
	}
	return ""
}

// AddonRequiredError is the refusal WITH its subject: which add-on, and which operation.
// The contract is a stable error PER OPERATION — "denied" without naming what was denied
// sends an operator to the wrong place — so the gate raises this and the mappers render it.
//
// Addon and Operation are identifiers the deployment already knows (a catalog add-on id
// and the operation being attempted). They are safe to put on the wire: they describe the
// caller's own request, and they leak nothing about other tenants or about internals.
type AddonRequiredError struct {
	// Addon is the catalog add-on id the operation needs, e.g. "compliance-packs".
	Addon string
	// Operation is the operation refused, e.g. "compliance.depth.export".
	Operation string
	// Edition is the edition that includes the add-on: EditionEngineer, EditionBusiness or
	// EditionEnterprise. Empty is Business, the edition every add-on family is included in.
	Edition string
}

// RequiredEdition is the edition that includes the refused add-on: Edition, or Business when
// the gate named none.
func (e *AddonRequiredError) RequiredEdition() string {
	if e.Edition == "" {
		return EditionBusiness
	}
	return e.Edition
}

func (e *AddonRequiredError) Error() string {
	switch {
	case e.Addon != "" && e.Operation != "":
		return fmt.Sprintf("license: addon_requires_license: %q requires the %q add-on", e.Operation, e.Addon)
	case e.Addon != "":
		return fmt.Sprintf("license: addon_requires_license: requires the %q add-on", e.Addon)
	default:
		return ErrAddonRequiresLicense.Error()
	}
}

// Unwrap makes errors.Is(err, ErrAddonRequiresLicense) true for every refusal, however it
// was constructed, so a mapper never has to know which shape it received.
func (e *AddonRequiredError) Unwrap() error { return ErrAddonRequiresLicense }

// ClientMessage is Error: the add-on and the operation describe the caller's own request
// (see the type), so the API answers the refusal with them.
func (e *AddonRequiredError) ClientMessage() string { return e.Error() }

// AddonRequired builds the refusal. Its production callers are in the closed
// build, by design: enterprise/addongate's NotEntitled.Unwrap and the
// cmd-overlay enable-module refusal, both in the Business overlay. A sweep of
// this repository alone finds no caller — the open tree maps the refusal
// (core/api, the MCP gateway); it never raises one.
func AddonRequired(addon, operation string) error {
	return &AddonRequiredError{Addon: addon, Operation: operation}
}

// AddonRequiredIn is AddonRequired for a gate that knows the edition including the add-on
// (EditionEngineer, EditionBusiness or EditionEnterprise): the refusal names it.
func AddonRequiredIn(edition, addon, operation string) error {
	return &AddonRequiredError{Addon: addon, Operation: operation, Edition: edition}
}

// AddonRefusal reports whether err is an add-on entitlement refusal and, if so, the add-on
// and operation it named (either may be empty). It is the one accessor the mappers use, so
// the errors.As dance lives in a single place.
func AddonRefusal(err error) (addon, operation string, ok bool) {
	if !errors.Is(err, ErrAddonRequiresLicense) {
		return "", "", false
	}
	var are *AddonRequiredError
	if errors.As(err, &are) {
		return are.Addon, are.Operation, true
	}
	return "", "", true
}
