// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/license"
)

// licenseService is the engine-side half of the in-place edition system: it
// implements api.LicenseService over the live licenseHolder, the canonical data-dir
// file and the authenticator's usage accessors. It persists, observes and HOT-APPLIES
// a license (reusing the holder's swap) and refuses an install a higher-precedence
// boot override would shadow.
//
// OPEN-CORE (LICENSING.md): it NEVER gates a feature on the license. In the community
// build the install simply persists + displays the attestation (so an in-place swap
// to the enterprise binary already has it). The build edition is f(build tag),
// reported for display and explicitly NOT changeable by a hot-apply (only a binary
// swap does).
//
// B10 (2026-07-27): user accounts are unlimited in every self-hosted tier, so the
// license never carries a seat consequence here — no install, expiry or removal can
// reduce the accounts a deployment may run. The downgrade-acknowledge seam is kept
// wired but inert (checkDowngrade).
type licenseService struct {
	holder       *licenseHolder
	authr        *auth.Authenticator
	dataDir      string
	explicitPath string // the --license flag value, for override detection
	getenv       func(string) string
	edition      string // build edition: "community" | "enterprise"
	log          *slog.Logger

	// reconcileMu serializes the file read-modify-write across install/uninstall/
	// reconcile. The holder has its own lock for the in-memory swap; this guards the
	// on-disk file so two concurrent writers cannot interleave.
	reconcileMu sync.Mutex

	// afterApply, when set, is told the edition the live license entitles after every swap
	// (install, removal, reload). It gates nothing; boot sets it so the module selection can
	// follow a license applied to an installation still on its default selection.
	afterApply func(ctx context.Context, licensed string)
	// lastLicensed is the edition the license entitled at the last swap; afterApply is told
	// only when it changes. What was already in effect at a start is the start's to follow
	// (moduleReconcile.licensed).
	lastLicensed string
	// restart asks a serving engine to drain and re-exec itself after a binary/container OTA switch.
	restart func(reason string) error
}

func newLicenseService(holder *licenseHolder, authr *auth.Authenticator, dataDir, explicitPath string, getenv func(string) string, edition string, log *slog.Logger) *licenseService {
	s := &licenseService{
		holder: holder, authr: authr, dataDir: dataDir, explicitPath: explicitPath,
		getenv: getenv, edition: edition, log: log,
		lastLicensed: license.EditionCommunity,
	}
	if holder != nil {
		s.lastLicensed = licensedEditionOf(holder.display())
	}
	return s
}

var _ api.LicenseService = (*licenseService)(nil)

// LicenseDisplay is the cheap, no-DB live view for the unauthenticated server-info:
// the lifecycle status, licensee, and the attested display-only labels (plan, support
// tier). The labels come from the VERIFIED claims only — an invalid/absent license
// leaves them empty (docs/SECURITY-HARDENING.md: unknown is never reported as a concrete value). It
// gates nothing.
func (s *licenseService) LicenseDisplay() api.LicenseDisplayInfo {
	d := s.holder.display()
	info := api.LicenseDisplayInfo{Status: d.status, Licensee: d.licensee, LicensedEdition: d.edition()}
	if d.verified {
		info = api.VerifiedLicenseDisplay(d.lic, d.status)
		keyActivationTerm(keyActivationOf(d.lic, d.source, s.dataDir), d.status, &info.ExpiresAt, &info.PaidThrough)
		info.RenewedBy = licenseRenewedBy(d.lic, d.status, d.source, s.dataDir)
	}
	return info
}

// edition is the edition the live license entitles, read at the status the holder reported:
// Community when no license verified.
func (d licenseDisplay) edition() string {
	if !d.verified {
		return license.EditionCommunity
	}
	return d.lic.Edition(license.Status(d.status))
}

// licenseActivation is "not_activated" when the valid license lic opens its edition only on a
// server it is activated on and dataDir holds no activation for it, else "".
func licenseActivation(lic license.Verified, status, dataDir string) string {
	if status != string(license.StatusValid) || thisEdition.licenseNotActivated == nil || !thisEdition.licenseNotActivated(lic, dataDir) {
		return ""
	}
	return "not_activated"
}

// leaseRenewalPort is the build's lease renewal report: licenseLeaseRenewal when it is filled,
// else licenseRenewal with no endedAt, else nil.
func leaseRenewalPort() func(license.Verified, string) (string, time.Time, string, time.Time) {
	if renewal := thisEdition.licenseLeaseRenewal; renewal != nil {
		return renewal
	}
	renewal := thisEdition.licenseRenewal
	if renewal == nil {
		return nil
	}
	return func(lic license.Verified, dataDir string) (string, time.Time, string, time.Time) {
		state, end, reason := renewal(lic, dataDir)
		return state, end, reason, time.Time{}
	}
}

// licenseRenewalDetail is licenseRenewal plus endedAt, the instant a refusal stopped covering
// this server (zero when no refusal ended the lease or the record does not say).
func licenseRenewalDetail(lic license.Verified, status, dataDir string) (state, warning string, until *time.Time, endedAt time.Time) {
	renewal := leaseRenewalPort()
	if (status != string(license.StatusValid) && status != string(license.StatusGrace)) || renewal == nil {
		return "", "", nil, time.Time{}
	}
	state, end, reason, endedAt := renewal(lic, dataDir)
	if state == "" {
		return "", "", nil, time.Time{}
	}
	if !end.IsZero() {
		until = &end
	}
	warning = license.RenewalWarning(state, time.Until(end), reason)
	if state == license.RenewalRefused && until == nil {
		warning += "; "
		if !endedAt.IsZero() {
			warning += "since " + endedAt.UTC().Format(time.RFC3339) + " "
		}
		warning += license.LeaseEndedNext
	}
	return state, warning, until, endedAt
}

// licenseRenewal is the renewal state of the instance lease of the valid or grace license lic on
// the server whose data directory is dataDir, its warning sentence and when the lease ends (nil
// when no lease runs and none ended): all empty when there is no state to report.
func licenseRenewal(lic license.Verified, status, dataDir string) (state, warning string, until *time.Time) {
	state, warning, until, _ = licenseRenewalDetail(lic, status, dataDir)
	return state, warning, until
}

// leaseEnded reports whether the instance lease of the valid license lic ended on the server whose
// data directory is dataDir: the license service refused its renewal and ended it, or it ran out
// unrenewed. The license then no longer covers this server, whatever its own term says, so nothing
// says it renews by itself.
func leaseEnded(lic license.Verified, status, dataDir string) bool {
	state, _, until := licenseRenewal(lic, status, dataDir)
	return state == license.RenewalNotRenewed || (state == license.RenewalRefused && until == nil)
}

// licenseAddonFamilies are the business capability families the verified license holds as add-on
// grants (product self_hosted.business.addons.<family>) that still run at now, in the canon's
// order: a grant counts only while its EffectiveBoundary is after now, so a line that ended is not
// listed. nil for a base line alone and for a flat license, whose feature tags are not grants. An
// id outside the four families is never listed (C03-03: do not invent a fifth).
func licenseAddonFamilies(lic license.Verified, now time.Time) []string {
	held := map[string]bool{}
	for _, g := range lic.Grants() {
		if g.Kind != license.GrantKindAddon || !now.Before(g.EffectiveBoundary()) {
			continue
		}
		if family, ok := strings.CutPrefix(g.ProductID, addonProductPrefix); ok && isFusedCanonAddonID(family) {
			held[family] = true
		}
	}
	var out []string
	for _, family := range fusedCanonAddonIDs {
		if held[family] {
			out = append(out, family)
		}
	}
	return out
}

// addonProductPrefix is the product id every business add-on grant starts with
// (PRICING-CANON.md, commercial/pack-composition.json).
const addonProductPrefix = "self_hosted.business.addons."

// licenseRenewedBy is how the next paid term of the license lic, at lifecycle status status and
// read from src, reaches the server whose data directory is dataDir:
//
//   - license.RenewedByService when this server renews it itself: the license a running key
//     activation installed (`olivares activate`; the engine's refresh loop renews it, in every
//     build), or, in the commercial build, a v3 credential installed at <dataDir>/license.key
//     whose deployment the directory's connect binding holds active (its credential renewal
//     worker, renewCredential and renewsDeployment). An activated instance-lease license is one
//     of them.
//   - license.RenewedByFile when nothing on this server renews it: the installed file ends at its
//     own end and the next term is a new license file, installed before then.
//   - "" when there is nothing true to say: no valid or grace term with an end, an instance-lease
//     license not renewed here (its activation or its lease's renewal state is the next step,
//     never a file), or a connect record this server cannot read.
//
// It reads the connect record only for a license the commercial build could renew. It decides
// nothing: it is display, like the dates beside it.
func licenseRenewedBy(lic license.Verified, status string, src licenseSource, dataDir string) string {
	if status != string(license.StatusValid) && status != string(license.StatusGrace) {
		return ""
	}
	if lic.Term().IsZero() || leaseEnded(lic, status, dataDir) {
		return ""
	}
	if keyActivationOf(lic, src, dataDir) != nil {
		return license.RenewedByService
	}
	if thisEdition.name != "community" && lic.IsCredentialV3() && dataDir != "" &&
		src.Kind == licenseSourceDataDir && src.Path == licenseDataDirPath(dataDir) {
		st, err := readConnectState(connectDir(dataDir))
		if err != nil {
			return ""
		}
		if st != nil && st.Binding != nil && st.Binding.Status == "active" && st.Binding.DeploymentID == lic.Credential.Deployment {
			return license.RenewedByService
		}
	}
	if lic.IsCredentialV3() && lic.Credential.ClockPolicy == license.InstanceLeasePolicy {
		return ""
	}
	return license.RenewedByFile
}

// licenseActiveHere reports whether an instance lease of the valid license lic runs on the server
// whose data directory is dataDir: false when the edition has no lease holder, none runs, or the
// lease ended unrenewed (renewal being license.RenewalNotRenewed). A license is active on one
// server at a time, and nothing here counts servers.
func licenseActiveHere(lic license.Verified, status, renewal, dataDir string) bool {
	if (status != string(license.StatusValid) && status != string(license.StatusGrace)) || renewal == license.RenewalNotRenewed || thisEdition.licenseActiveHere == nil {
		return false
	}
	return thisEdition.licenseActiveHere(lic, dataDir)
}

// LicenseStatus renders the live edition/license view. It counts no people.
func (s *licenseService) LicenseStatus(ctx context.Context) (api.LicenseStatus, error) {
	return s.statusFor(ctx, s.holder.display())
}

// statusFor builds the API DTO from a holder display and boot-override detection. It reads
// no account: the answer carries no count of people, so no seat limit and no active users.
func (s *licenseService) statusFor(ctx context.Context, d licenseDisplay) (api.LicenseStatus, error) {
	out := api.LicenseStatus{
		Edition:           s.edition,
		LicensedEdition:   d.edition(),
		HotApply:          true,
		Status:            d.status,
		RenewalDiagnostic: licenseRenewalDiagnostic(s.holder),
		Source:            d.source.Kind,
		SourcePath:        d.source.Path,
	}
	if _, _, present := licenseOverridePresent(s.explicitPath, s.getenv); present {
		out.ManagedExternally = true
	}
	if d.verified {
		out.LicenseFingerprint = fmt.Sprintf("%x", sha256.Sum256([]byte(strings.TrimSpace(d.source.Blob))))
		// The attested fields are populated ONLY when the signature verified — an
		// unverifiable (invalid) blob has UNKNOWN entitlements, never a concrete 0 the
		// UI would render as "unlimited" (docs/SECURITY-HARDENING.md: unknown is never reported as off).
		out.LicenseEdition = d.lic.NamedEdition()
		out.Licensee = d.lic.Licensee()
		out.Plan = d.lic.Plan()
		out.SupportTier = d.lic.SupportTier()
		out.SupportProfile = d.lic.SupportProfile()
		out.Features = d.lic.Features()
		// An activation is a line that runs: only a valid license lists families, and only its
		// running add-on lines (a lapsed license, or a line that ended, activates nothing).
		if d.status == string(license.StatusValid) {
			out.Addons = licenseAddonFamilies(d.lic, s.holder.clock())
		}
		if t := d.lic.IssuedAt(); !t.IsZero() {
			out.IssuedAt = &t
		}
		facts := api.VerifiedLicenseDisplay(d.lic, d.status)
		out.ExpiresAt, out.PaidThrough = facts.ExpiresAt, facts.PaidThrough
		out.LeaseUntil, out.GraceUntil = facts.LeaseUntil, facts.GraceUntil
		keyActivationTerm(keyActivationOf(d.lic, d.source, s.dataDir), d.status, &out.ExpiresAt, &out.PaidThrough)
		if out.Activation = licenseActivation(d.lic, d.status, s.dataDir); out.Activation != "" {
			out.ActivationCommand = license.ActivationCommand
		}
		out.Renewal, out.RenewalWarning, out.InstanceLeaseUntil = licenseRenewal(d.lic, d.status, s.dataDir)
		if out.RenewedBy = licenseRenewedBy(d.lic, d.status, d.source, s.dataDir); out.RenewedBy != "" {
			if out.Renewal != license.RenewalRefused { // «nothing to do» is not true of a refused renewal
				out.RenewalNote = license.RenewedByNote(out.RenewedBy, d.lic.Term())
			}
		}
		if out.Renewal != license.RenewalRefused || out.InstanceLeaseUntil != nil {
			out.ActiveOnThisServer = licenseActiveHere(d.lic, d.status, out.Renewal, s.dataDir)
		}
	}
	s.populateStage2ActivationStatus(&out)
	return out, nil
}

// InstallLicense verifies, persists to the canonical data-dir file and hot-applies a
// license. It refuses an unverifiable blob (before persisting) and any install while a
// boot override is active. The acknowledge flag is accepted and inert (checkDowngrade):
// no license can reduce the accounts a deployment may run.
func (s *licenseService) InstallLicense(ctx context.Context, blob string, acknowledge bool) (api.LicenseStatus, error) {
	// Release the request lock before taking reconcileMu (and any enterprise instance-lease
	// lock Reconcile takes), keeping a strict lock order across dev and enterprise.
	release, err := holdLicenseChange(ctx, s.dataDir, s.logWaiting)
	if err != nil {
		return api.LicenseStatus{}, fmt.Errorf("write the installed license: %w", err)
	}
	defer release()

	blob = strings.TrimSpace(blob)
	if kind, detail, present := licenseOverridePresent(s.explicitPath, s.getenv); present {
		return api.LicenseStatus{}, auth.ClientErrorf(api.ErrLicenseManagedExternally, "a %s license override (%s) is active; edit that source instead of installing to the data dir", kind, detail)
	}
	// Verify against the data directory's license trust keyring BEFORE persisting — refuse a
	// malformed, untrusted or fenced blob so we never store garbage. This is NOT a gate: a
	// VALID-but-expired blob installs fine (it just reports "expired" and lifts nothing). It only
	// rejects a structurally/cryptographically bad blob (a paste/format error) or one this
	// deployment's trust refuses, leaving the installed license untouched.
	kr, terr := licenseKeyringForDataDir(s.dataDir)
	if terr != nil {
		return api.LicenseStatus{}, licenseInvalid(terr)
	}
	if kr.Len() == 0 {
		return api.LicenseStatus{}, fmt.Errorf("%w (this build embeds no verification key and the data directory configures none: %s)", api.ErrLicenseInvalid, license.KeyOrigin())
	}
	v, err := kr.Verify(blob, s.holder.clock())
	if err != nil {
		// Both chains stay routable: api.ErrLicenseInvalid for the HTTP mapping, the keyring
		// refusal for a caller that has to say which trust rule refused.
		return api.LicenseStatus{}, licenseInvalid(err)
	}
	newOK := v.Status(s.holder.clock()) != license.StatusExpired
	// checkDowngrade takes the flat claim set and is INERT in every build since B10 (no license
	// can reduce the accounts a deployment may run). A v3 credential therefore passes its own
	// zero value: there is nothing to compare and nothing that could refuse.
	if err := s.checkDowngrade(ctx, v.Claims, newOK, acknowledge); err != nil {
		return api.LicenseStatus{}, err
	}
	if err := s.writeLicenseFile(blob); err != nil {
		return api.LicenseStatus{}, err
	}
	release()
	s.reconcileMu.Lock()
	defer s.reconcileMu.Unlock()
	return s.reconcileLocked(ctx)
}

// licenseInvalid is api.ErrLicenseInvalid over err, the keyring's refusal with its remedy.
// The chain and the text keep err, for a caller that says which trust rule refused; the API
// answers the sentinel and the remedy only, because err can name a file of the
// data directory.
func licenseInvalid(err error) error {
	public := api.ErrLicenseInvalid.Error()
	if action := licenseTrustAction(err); action != "" {
		public += " — " + action
	}
	return &licenseRefusal{err: fmt.Errorf("%w: %w", api.ErrLicenseInvalid, withLicenseTrustAction(err)), public: public}
}

type licenseRefusal struct {
	err    error
	public string
}

func (e *licenseRefusal) Error() string         { return e.err.Error() }
func (e *licenseRefusal) Unwrap() error         { return e.err }
func (e *licenseRefusal) ClientMessage() string { return e.public }

// UninstallLicense removes the persisted license and hot-reverts to the community
// edition, and refuses under a boot override. Removal costs the deployment NO user
// accounts (B10 removed the drop to the community cap), so the acknowledge flag is
// accepted and inert; existing accounts and data are untouched either way.
func (s *licenseService) UninstallLicense(ctx context.Context, acknowledge bool) (api.LicenseStatus, error) {
	release, err := holdLicenseChange(ctx, s.dataDir, s.logWaiting)
	if err != nil {
		return api.LicenseStatus{}, fmt.Errorf("remove the installed license: %w", err)
	}
	defer release()

	if kind, detail, present := licenseOverridePresent(s.explicitPath, s.getenv); present {
		return api.LicenseStatus{}, auth.ClientErrorf(api.ErrLicenseManagedExternally, "a %s license override (%s) is active; edit that source instead", kind, detail)
	}
	// The retained (inert) downgrade seam — removal never costs a seat since B10.
	if err := s.checkDowngrade(ctx, license.Claims{}, false, acknowledge); err != nil {
		return api.LicenseStatus{}, err
	}
	if err := writeInstalledLicense(s.dataDir, ""); err != nil {
		return api.LicenseStatus{}, fmt.Errorf("remove the installed license: %w", err)
	}
	if err := notifyLicenseChanged(s.dataDir); err != nil {
		return api.LicenseStatus{}, err
	}
	release()
	s.reconcileMu.Lock()
	defer s.reconcileMu.Unlock()
	return s.reconcileLocked(ctx)
}

// checkDowngrade is the retained downgrade-acknowledge seam, and since B10 it is an
// unconditional no-op that returns nil.
//
// It used to compare the entitlement a change left in force against the LIVE active
// estate and refuse (api.ErrLicenseDowngrade) unless acknowledge was set — where the
// entitlement of an expired/absent license was auth.CommunitySeatLimit, i.e. the
// downgrade-to-3 that the commercial decision removed ("retire the downgrade to 3").
// Self-hosted accounts are unlimited in every tier and
// under every commercial state, so installing, replacing, letting lapse or REMOVING a
// license can no longer reduce the number of accounts a deployment may run. There is
// therefore nothing to warn about and nothing to acknowledge: the guard would have to
// invent a limit to fire, and a warning that "new active accounts will be capped"
// would be false.
//
// The seam (this function, the acknowledge parameters on Install/Uninstall, the
// api.ErrLicenseDowngrade code and the console's acknowledge step) is kept wired and
// inert on purpose: only the limit was removed, not the mechanism, and a future
// NON-seat downgrade signal (e.g. add-on lines a shorter license would not carry)
// would land here instead of being re-invented. Seats will never be that signal.
func (s *licenseService) checkDowngrade(_ context.Context, _ license.Claims, _, _ bool) error {
	return nil
}

// Reconcile re-resolves the license by precedence (flag > env > data-dir) and hot-
// applies it. It is what the SIGHUP handler and POST /v1/console/runtime/reload call
// (alongside the source reload), so a file-based `license install` + reload applies
// WITHOUT a restart and an externally-rotated override file is picked up. It never
// fails the caller: an unreadable configured source logs and keeps the live license
// blob, which is verified again under the license trust as it is now.
func (s *licenseService) Reconcile(ctx context.Context) {
	s.reconcileMu.Lock()
	defer s.reconcileMu.Unlock()
	_, _ = s.reconcileLocked(ctx)
}

// reEvaluate re-derives the status of the unchanged live license (the expiry monitor)
// and logs a valid→expired transition once. It changes no file and takes no DB read.
func (s *licenseService) reEvaluate() licenseDisplay { return s.holder.reEvaluate() }

func (s *licenseService) reconcileLocked(ctx context.Context) (api.LicenseStatus, error) {
	// The keyring is re-read on EVERY reconcile, before the license source and whatever that read
	// returns, and applied in the same swap. An unusable trust document is NOT answered by keeping
	// the previous keyring: the change an operator was making may be a revocation, so every license
	// reads invalid, with the reason, until it is repaired — the same answer boot gives. An absent
	// document is not an error: the build's embedded key alone is the trust.
	kr, terr := licenseKeyringForDataDir(s.dataDir)
	if terr != nil {
		s.log.Warn("license: the license trust document could not be used; every license reads invalid until it is repaired", "err", terr)
	}
	src, err := resolveLicense(s.explicitPath, s.dataDir, s.getenv)
	if err != nil {
		// A configured source that cannot be read keeps the live license BLOB: a failed read is not
		// a removal. It does not keep the live TRUST: the blob is verified again under the keyring
		// just read, so a revocation, an epoch fence or an unusable document applies to it now.
		s.log.Warn("license: reconcile could not read the configured source; keeping the current license, verified under the current license trust", "err", err)
		src, _, _ = s.holder.snapshot()
	}
	d := s.holder.apply(src, kr, terr)
	if now := licensedEditionOf(d); s.afterApply != nil && now != s.lastLicensed {
		s.lastLicensed = now
		s.afterApply(ctx, now)
	} else {
		s.lastLicensed = now
	}
	return s.statusFor(ctx, d)
}

// writeLicenseFile persists the blob to the canonical data-dir path with 0600 (a
// license is public, but a tight mode matches the other data-dir artifacts and keeps
// the file owner-only), atomically and under the activation's lock; the caller holds
// holdLicenseChange. A trailing newline keeps the file shell-friendly.
func (s *licenseService) writeLicenseFile(blob string) error {
	if err := writeInstalledLicense(s.dataDir, blob); err != nil {
		return fmt.Errorf("write the installed license: %w", err)
	}
	return notifyLicenseChanged(s.dataDir)
}

// logWaiting records in the engine's journal that a license change waits for an activation or a
// renewal of this server's license.
func (s *licenseService) logWaiting() {
	if s.log != nil {
		s.log.Info("license: another activation or renewal of this server's license is in progress; this license change waits for it to finish")
	}
}
