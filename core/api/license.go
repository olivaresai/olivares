// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api

import (
	"context"
	"errors"
	"time"

	"github.com/olivaresai/olivares/core/license"
)

// LicenseService is the LIVE edition/license surface: install, observe and
// HOT-APPLY a commercial license without a restart. The engine implements it; the
// console/CLI drive it through the superadmin-gated /v1/console/license endpoints.
//
// OPEN-CORE INVARIANT (LICENSING.md). This is pure EDITION plumbing. The open binary
// wires it to persist, display and hot-apply the license artifact, but it NEVER
// gates a feature, degrades a request or blocks a boot on a license check — the
// consumer of an attested claim is the closed enterprise build's add-on entitlement.
// Installing a license in the community build verifies and stores it (so an in-place
// swap to the enterprise binary already has it), but does NOT change this build's
// behavior. Attestation-only is preserved end to end.
//
// B10 (2026-07-27): user accounts are never part of that entitlement. Self-hosted
// users are unlimited in every tier, so no install, expiry or removal on this
// surface can reduce the accounts a deployment may run (core/auth/seatcap.go).
type LicenseService interface {
	// LicenseStatus reports the live edition/license for display, including the live
	// ACTIVE-USER usage so the console can render entitlements / usage / expiry.
	LicenseStatus(ctx context.Context) (LicenseStatus, error)
	// InstallLicense verifies, persists to the canonical data-dir path and HOT-APPLIES
	// a license (no restart). It refuses a blob that does not verify
	// (ErrLicenseInvalid) and refuses entirely when a higher-precedence boot override
	// is active (ErrLicenseManagedExternally). acknowledge is accepted and INERT since
	// B10: no license entitles fewer user accounts, so there is no seat downgrade to
	// acknowledge (ErrLicenseDowngrade is retained but no longer returned).
	InstallLicense(ctx context.Context, blob string, acknowledge bool) (LicenseStatus, error)
	// UninstallLicense removes the persisted license and hot-reverts to the community
	// edition, refusing under an external override. Removal costs no user account
	// (B10), so acknowledge is accepted and inert here too.
	UninstallLicense(ctx context.Context, acknowledge bool) (LicenseStatus, error)
	// LicenseDisplay is the CHEAP (no DB) live status + attested display labels for the
	// unauthenticated server-info surface — it must not count users or touch user tables.
	// The plan / support-tier labels are display-only attestations (never gates).
	LicenseDisplay() LicenseDisplayInfo
	// Reconcile re-resolves the license by precedence and hot-applies it, with no
	// restart. It is the license half of the runtime reload (folded into POST
	// /v1/console/runtime/reload and SIGHUP alongside the source reconcile), so a
	// file-based `license install` + reload applies live. It never fails the caller.
	Reconcile(ctx context.Context)
}

// LicenseDisplayInfo is the cheap, no-DB license view for the unauthenticated
// server-info surface: the lifecycle status, the licensee, and the attested
// display-only commercial labels (plan and support tier). Every field is
// informational — none gates, degrades or blocks anything (LICENSING.md). Plan and
// SupportTier are populated only when the signature verified (an invalid/absent
// license leaves them empty, never a fabricated value).
type LicenseDisplayInfo struct {
	Status      string
	Licensee    string
	Plan        string
	SupportTier string
	// SupportProfile is the signed v3 product tier, distinct from support relationship.
	SupportProfile string
	// LicensedEdition is the edition the live license entitles (license.Verified.Edition):
	// community without one, "" for a product this build does not know.
	LicensedEdition                                string
	ExpiresAt, PaidThrough, LeaseUntil, GraceUntil *time.Time
	// RenewedBy is LicenseStatus.RenewedBy, for the banner every administrator reads: how the next
	// term reaches this server. Display only; empty says nothing.
	RenewedBy string
}

// VerifiedLicenseDisplay projects only signed display facts. The caller supplies the
// lifecycle status because revocation can override the verified document's own status.
func VerifiedLicenseDisplay(v license.Verified, status string) LicenseDisplayInfo {
	out := LicenseDisplayInfo{Status: status, Licensee: v.Licensee(), Plan: v.Plan(), SupportTier: v.SupportTier(), SupportProfile: v.SupportProfile(), LicensedEdition: v.Edition(license.Status(status))}
	term := v.Term()
	if !term.IsZero() {
		out.ExpiresAt = &term
		if end := v.RightEnds(); end.After(term) {
			out.GraceUntil = &end
		}
	}
	if v.IsCredentialV3() {
		if base, ok := v.Credential.BaseGrant(); ok {
			if t := base.PaidThrough; !t.IsZero() {
				out.PaidThrough = &t
			}
			if base.Phase == license.PhaseRefundWindow || base.Phase == license.PhasePromotionHold {
				if t := base.LeaseUntil; !t.IsZero() {
					out.LeaseUntil = &t
				}
			}
		}
	}
	return out
}

// LicenseStatus is the rendered edition/license view returned to the console/CLI.
type LicenseStatus struct {
	// Edition is the BUILD edition — f(build tag), independent of the license:
	// "community" (the default AGPL binary) or "enterprise" (the -tags enterprise
	// superset). It is precisely what a restart-free hot-apply CANNOT change; only a
	// binary swap does (the one reboot in the Grafana in-place model).
	Edition string `json:"edition"`
	// LicensedEdition is the edition the live license entitles: community | engineer | business |
	// enterprise; absent for a product this build does not know. A Community build stays Community
	// whatever it says.
	LicensedEdition string `json:"licensed_edition,omitempty"`
	// LicenseEdition is the edition the installed license names, whatever its state
	// (license.Verified.NamedEdition): Business for a Business license that expired, while
	// LicensedEdition, what it entitles now, is community. Absent with no license that verifies
	// and for a product this build does not know.
	LicenseEdition string `json:"license_edition,omitempty"`
	// HotApply is true when this engine applies a license change without a restart
	// (always true here — the holder is live). Display honesty for the upgrade UX.
	HotApply bool `json:"hot_apply"`
	// Status is the license lifecycle: none | invalid | valid | expired | perpetual.
	Status string `json:"status"`
	// RenewalDiagnostic explains a credential renewal failure and its next step.
	// It contains no credential or transport details and grants no rights.
	RenewalDiagnostic string `json:"renewal_diagnostic,omitempty"`
	// Source is the provenance: none | flag | env-path | env-inline | data-dir.
	Source string `json:"source"`
	// SourcePath is the file path when the source is a file (flag/env-path/data-dir).
	SourcePath string `json:"source_path,omitempty"`
	// ManagedExternally is true when a boot override (--license / OLIVARES_LICENSE
	// [_PATH]) outranks the data-dir file, so the console/CLI install is refused (the
	// license is managed out-of-band — e.g. a Kubernetes secret mount).
	ManagedExternally bool `json:"managed_externally"`

	// The attested, DISPLAY-ONLY claims (present when verified — valid/expired/perpetual).
	// LicenseFingerprint is lowercase SHA256 of the signed source after strings.TrimSpace
	// removes leading/trailing whitespace. Interior bytes are unchanged: no payload
	// decoding or reserialization. Omitted for absent/unverified material; not an issuer key.
	LicenseFingerprint string `json:"license_fingerprint,omitempty"`
	Licensee           string `json:"licensee,omitempty"`
	Plan               string `json:"plan,omitempty"`
	SupportTier        string `json:"support_tier,omitempty"` // attested support relationship (display-only; never gates — SUPPORT.md)
	// SupportProfile is the signed v3 product profile, not the legacy support relationship.
	SupportProfile string   `json:"support_profile,omitempty"`
	Features       []string `json:"features,omitempty"`
	// Addons are the ids of the business capability families (regulated, ai-runtime-security,
	// compliance-packs, identity-scale) the license holds as add-on grants that still run, in the
	// canon's order. Present only while the license status is valid, and a grant counts only until
	// its own end: absent for an expired license, for a family whose line ended, for a base line
	// alone and for a flat license (its feature tags are informational, never a grant). A Community
	// build stays Community whatever it says: the families run in the Business build. Display only.
	Addons   []string   `json:"addons,omitempty"`
	IssuedAt *time.Time `json:"issued_at,omitempty"`
	// ExpiresAt is the end of the base line's term before any grace: its effective boundary while
	// provisional, its paid_through otherwise. While the base line is provisional that is the
	// short lease, not the paid term, so a console must not present it as the license expiry.
	// Any signed renewal grace is named separately by GraceUntil.
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// PaidThrough is the end of the term the buyer paid for (the date the license email states).
	// Present for a v3 credential only; a flat license's ExpiresAt already is its term.
	PaidThrough *time.Time `json:"paid_through,omitempty"`
	// GraceUntil is the issuer-attested post-term boundary; absent means no additional grace.
	GraceUntil *time.Time `json:"grace_until,omitempty"`
	// LeaseUntil is the end of the provisional lease of the base line, present only while the base
	// line is provisional (refund window or promotion hold). Absent once the term starts.
	LeaseUntil *time.Time `json:"lease_until,omitempty"`
	// Activation is "not_activated" when the license is valid but opens its edition only on the
	// server it is activated on, and this server holds no activation for it; ActivationCommand is
	// then the one command that activates it. Both are absent otherwise.
	Activation        string `json:"activation,omitempty"`
	ActivationCommand string `json:"activation_command,omitempty"`
	// Renewal is "failing" from the first failed renewal of the instance lease of a license
	// activated on this server while the lease still runs, "refused" when the license service
	// answered and refused the renewal (the edition is then refused with license_renewal_refused
	// once the lease is gone), and "not_renewed" once the lease ended unrenewed (the edition is
	// then refused with license_not_renewed). RenewalWarning is the sentence to show, with the
	// hours left while a lease runs; InstanceLeaseUntil is when the lease ends (or ended), absent
	// when none runs. All three are absent when renewals succeed.
	Renewal            string     `json:"renewal,omitempty"`
	RenewalWarning     string     `json:"renewal_warning,omitempty"`
	InstanceLeaseUntil *time.Time `json:"instance_lease_until,omitempty"`
	// RenewedBy is how the next paid term of a valid license reaches this server
	// (license.RenewedByService: this server renews it itself, nothing to do;
	// license.RenewedByFile: nothing here renews it, so the next term is a new license file to
	// install before expires_at). RenewalNote is the sentence `license status` prints for it.
	// Both are absent when there is nothing true to say. Display only; they gate nothing.
	RenewedBy   string `json:"renewed_by,omitempty"`
	RenewalNote string `json:"renewal_note,omitempty"`
	// ActiveOnThisServer is true while an instance lease of the valid license runs on this server;
	// the license card then says «Active on this server». Absent offline, with no lease holder in
	// the build, and once the lease ended. A license is active on one server at a time, and no field
	// counts servers or instances. Display only; it grants nothing.
	ActiveOnThisServer bool `json:"active_on_this_server,omitempty"`
	// KeyActivation is this server's key activation state (`olivares activate` / console
	// 1-click switch). Display only; it grants nothing.
	KeyActivation *LicenseKeyActivation `json:"key_activation,omitempty"`
	// EditionSwitchStatus is the live progress of an in-flight or recently finished
	// root package switch or binary OTA switch (`<dataDir>/public/edition-switch-status.json`).
	EditionSwitchStatus *EditionSwitchStatusDTO `json:"edition_switch_status,omitempty"`
	// EditionSwitchAvailable reports whether 1-click edition switching is active on this server
	// (e.g. `olivares-edition-switch.path` enabled on a package install, or binary/container OTA).
	EditionSwitchAvailable bool `json:"edition_switch_available,omitempty"`
	// EntitledChannel is what the Olivares AI Server's entitled package channel last answered when it could not be read
	// or renewed (`<dataDir>/public/entitled-channel.status`, written by the appliance's channel helper): since when, the
	// reason, and the one command to run on the server. Absent while the channel is read, and on a server that has no
	// entitled channel. Display only; it grants nothing.
	EntitledChannel *EntitledChannelStatus `json:"entitled_channel,omitempty"`

	// SeatLimit, SeatLimited, ActiveUsers and ActiveUsersCapped counted people. No edition limits
	// the number of users, so no build fills them and they are omitted from
	// the answer. The fields stay so a Go caller that names them still compiles.
	//
	// Deprecated: always zero, never sent. A client that read seat_limited as «limited» or
	// seat_limit as a quota now finds neither, which means unlimited.
	SeatLimit         int  `json:"seat_limit,omitempty"`
	SeatLimited       bool `json:"seat_limited,omitempty"`
	ActiveUsers       int  `json:"active_users,omitempty"`
	ActiveUsersCapped bool `json:"active_users_capped,omitempty"`
}

// LicenseKeyActivation is the state of an activation with a license key.
type LicenseKeyActivation struct {
	Edition        string     `json:"edition"`
	State          string     `json:"state"`
	Reason         string     `json:"reason,omitempty"`
	NextRefresh    *time.Time `json:"next_refresh,omitempty"`
	LastRefresh    *time.Time `json:"last_refresh,omitempty"`
	RefreshFailing bool       `json:"refresh_failing,omitempty"`
	// Command is the one next step while State is unfinished: the command `olivares license status` prints under
	// edition_switch.command for this server, built by the same code. Absent in the other states.
	Command string `json:"command,omitempty"`
}

// EditionSwitchStatusDTO is the live status of a package or OTA edition switch.
type EditionSwitchStatusDTO struct {
	Phase     string     `json:"phase"`
	Edition   string     `json:"edition,omitempty"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
	Message   string     `json:"message,omitempty"`
	ErrorCode string     `json:"error_code,omitempty"`
}

// EntitledChannelStatus is the state of an entitled package channel that cannot be read or renewed.
type EntitledChannelStatus struct {
	// State is not_renewed (the licensing service gave no new download credential) or unreadable (dnf could not read the
	// channel with the credential it holds).
	State string `json:"state"`
	// Action classifies the derived remediation step (retry, bind, way_back, or inspect).
	Action    string     `json:"action,omitempty"`
	Since     *time.Time `json:"since,omitempty"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
	Reason    string     `json:"reason,omitempty"`
	Command   string     `json:"command"`
	Then      string     `json:"then,omitempty"`
}

// LicenseKeyActivationResult is the answer of POST /v1/console/license/activate.
type LicenseKeyActivationResult struct {
	Result                 string         `json:"result"`
	Message                string         `json:"message"`
	Edition                string         `json:"edition,omitempty"`
	InstanceID             string         `json:"-"`
	Finished               bool           `json:"finished"`
	Switching              bool           `json:"switching,omitempty"`
	EditionSwitchAvailable bool           `json:"edition_switch_available,omitempty"`
	Command                string         `json:"command,omitempty"`
	ErrorCode              string         `json:"error_code,omitempty"`
	License                *LicenseStatus `json:"license,omitempty"`
}

// LicenseKeyActivator is optionally implemented by a LicenseService that supports
// one-field key activation and 1-click edition switching (`POST /v1/console/license/activate`).
type LicenseKeyActivator interface {
	ActivateLicenseKey(ctx context.Context, key string, transfer bool) (LicenseKeyActivationResult, error)
}

// License service errors. NONE is an authorization control — they are edition/UX
// signals mapped to honest HTTP codes in statusFor (errors.go).
var (
	// ErrLicenseUnavailable is returned when no license service is wired (an embedder/
	// test that did not opt in). 501, like the source roster.
	ErrLicenseUnavailable = errors.New("api: license service unavailable")
	// ErrLicenseDowngrade WAS returned when the license being installed (or the
	// removal) entitled fewer seats than were currently ACTIVE and acknowledge was not
	// set. 409. Since B10 no license entitles fewer user accounts, so nothing returns
	// it; the error and its wire code are retained (never deleted) so clients that
	// still handle the acknowledge round-trip keep compiling and behaving.
	ErrLicenseDowngrade = errors.New("api: license_downgrade_requires_acknowledge")
	// ErrLicenseManagedExternally is returned when a higher-precedence boot override
	// (--license / OLIVARES_LICENSE[_PATH]) is active, so a console/CLI install to the
	// data-dir would be shadowed. 409, with a message naming the override.
	ErrLicenseManagedExternally = errors.New("api: license_managed_externally")
	// ErrLicenseInvalid is returned when a blob to install does not verify against the
	// build's embedded key. 400 — a paste/format error, refused before it is persisted.
	ErrLicenseInvalid = errors.New("api: license blob does not verify against this build's key")
)
