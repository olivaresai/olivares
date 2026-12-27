// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/license/entitledrepo"
)

var _ api.LicenseKeyActivator = (*licenseService)(nil)

// isEditionSwitchPathEnabled reports whether `olivares-edition-switch.path` is active or enabled
// on this systemd package host. Tests may replace these hooks.
var (
	isEditionSwitchPathEnabled = func() bool {
		if _, err := os.Stat("/run/systemd/system"); err != nil {
			return false
		}
		if err := exec.Command("systemctl", "is-active", "--quiet", "olivares-edition-switch.path").Run(); err == nil {
			return true
		}
		return exec.Command("systemctl", "is-enabled", "--quiet", "olivares-edition-switch.path").Run() == nil
	}
	licenseActivationInstallKind = installKind
	touchLicenseChangedNotify    = notifyLicenseChanged
	runBinaryOTAUpgrade          = func(ctx context.Context, dataDir string) ([]byte, error) {
		// A container or a pod takes the licensed build of its image's version into the data volume.
		if kind := licenseActivationInstallKind(); kind == installContainer || kind == installKubernetes {
			var out bytes.Buffer
			_, err := fetchLicensedBuild(ctx, dataDir, liveActivationEdition(dataDir), version, &out)
			return out.Bytes(), err
		}
		exe, err := os.Executable()
		if err != nil {
			return nil, fmt.Errorf("could not locate binary: %w", err)
		}
		// #nosec G204 -- executes this binary (os.Executable) with fixed upgrade subcommand and configured data directory
		return exec.CommandContext(ctx, exe, "upgrade", "--edition", "business", "--yes", "--data-dir", dataDir).CombinedOutput()
	}
)

func (s *licenseService) editionSwitchAvailable() bool {
	if s.edition != "community" {
		return true
	}
	switch licenseActivationInstallKind() {
	case installPackage, installWSL:
		return detectActivationPackageManager() != "" && isEditionSwitchPathEnabled()
	case installAppliance:
		return true
	case installBinary, installContainer, installKubernetes:
		return s.restart != nil
	default:
		return false
	}
}

// populateStage2ActivationStatus fills the key activation's display fields on GET /v1/console/license.
func (s *licenseService) populateStage2ActivationStatus(out *api.LicenseStatus) {
	if s.dataDir == "" {
		return
	}
	out.EditionSwitchAvailable = s.editionSwitchAvailable()

	if st, ok, err := activation.ReadRefreshState(s.dataDir); err == nil && ok && st != nil {
		ka := &api.LicenseKeyActivation{
			Edition: st.Edition,
			State:   "active",
		}
		if st.State == activation.StateRefused {
			ka.State = "stopped"
			ka.Reason = st.Reason
			if ka.Reason == "" {
				ka.Reason = "license_inactive"
			}
		} else if s.edition == "community" {
			ka.State = "unfinished"
			ka.Command, ka.Reason = unfinishedActivationStep(licenseActivationInstallKind(), s.dataDir, out.LicensedEdition)
		}
		if !st.RefreshAfter.IsZero() {
			t := st.RefreshAfter.UTC()
			ka.NextRefresh = &t
		}
		if !st.LastRefresh.IsZero() {
			t := st.LastRefresh.UTC()
			ka.LastRefresh = &t
		}
		ka.RefreshFailing = st.LastError != ""
		// A clock off from the license service's or an unreadable lock file is the person's to fix:
		// Settings › Edition shows the sentence that says what is wrong and what to do.
		// Check live lock files first so a stale transient error never masks an unreadable lock.
		if diag := activation.CheckLockFiles(s.dataDir); diag != "" {
			ka.RefreshFailing = true
			if out.RenewalDiagnostic == "" {
				out.RenewalDiagnostic = diag
			}
		}
		if saysWhatToDo(st.LastError) && out.RenewalDiagnostic == "" {
			out.RenewalDiagnostic = st.LastErrorDetail
		}
		if held := activation.HeldSentence(st, time.Now().UTC()); held != "" && out.RenewalDiagnostic == "" {
			out.RenewalDiagnostic = held
		}
		out.KeyActivation = ka
	}

	// Once the activation stopped, a switch that failed (to end the package channel) is still the person's to see. One
	// that finished before says «Licensed package active», and one the console asked for on Olivares AI Server says
	// «Switching …» until another status is written: neither is true any more, so neither is told.
	stopped := out.KeyActivation != nil && out.KeyActivation.State == "stopped"
	if sw := readEditionSwitchStatus(s.dataDir); sw != nil && (!stopped || sw.Phase == activation.SwitchPhaseFailed) {
		dto := &api.EditionSwitchStatusDTO{
			Phase:     sw.Phase,
			Edition:   sw.Edition,
			Message:   sw.Message,
			ErrorCode: sw.ErrorCode,
		}
		if !sw.UpdatedAt.IsZero() {
			t := sw.UpdatedAt.UTC()
			dto.UpdatedAt = &t
		}
		out.EditionSwitchStatus = dto
	}

	out.EntitledChannel = entitledChannelStatus(s.dataDir)
}

// entitledChannelStatus is the entitled package channel's recorded state, for the console and `olivares license status`.
// Command and Then are derived from the validated Action by entitledrepo.ReadChannelState, never trusted from disk.
// A record that cannot be read is said as such, with the place to look.
func entitledChannelStatus(dataDir string) *api.EntitledChannelStatus {
	st, err := entitledrepo.ReadChannelState(dataDir)
	if err != nil {
		return &api.EntitledChannelStatus{
			State:   entitledrepo.ChannelUnreadable,
			Action:  entitledrepo.ChannelActionInspect,
			Reason:  "the entitled channel's recorded state cannot be read: " + err.Error(),
			Command: entitledrepo.InspectCommand,
			Then:    entitledrepo.InspectThen,
		}
	}
	if st == nil {
		return nil
	}
	since, checked := st.Since.UTC(), st.CheckedAt.UTC()
	return &api.EntitledChannelStatus{
		State: st.State, Action: st.Action, Since: &since, CheckedAt: &checked,
		Reason: st.Reason, Command: st.Command, Then: st.Then,
	}
}

// keyActivationNotInEffect is LicenseKeyActivation.Reason while the activation is unfinished and its license is not in
// effect (expired, removed or replaced): the next step is to activate again with the key.
const keyActivationNotInEffect = "license_not_in_effect"

// unfinishedActivationStep is the console's next step for an activation whose switch has not completed: the command
// `license status` prints under edition_switch for this server (switchStepFor, the one builder), or, while the license
// is not in effect, `olivares activate`, which then asks for the key. The stored activation decides, not only the
// license this engine holds: after `sudo olivares activate` on the server, the running Community engine has not
// loaded the license that command wrote until it reloads, and that activation still finishes with no key.
func unfinishedActivationStep(kind, dataDir, licensedEdition string) (command, reason string) {
	to := commercialEdition(api.LicenseDisplayInfo{LicensedEdition: licensedEdition})
	if to == "" {
		if _, stored, ok := storedActivationToFinish(dataDir); ok {
			to = stored
		}
	}
	if to != "" {
		return withEdition(switchStepFor(kind, dataDir), to).Command, ""
	}
	if s, ok := keyActivationStep(kind, dataDir); ok {
		return s.Command, keyActivationNotInEffect
	}
	return "olivares activate", keyActivationNotInEffect
}

// keyActivationOf is the key activation that renews the license lic read from src on the server
// whose data directory is dataDir: the activation's refresh state when lic is the credential it
// installed (license.key in that directory, deployment = its instance) and the activation runs;
// nil otherwise. The engine's refresh loop renews exactly that license.
func keyActivationOf(lic license.Verified, src licenseSource, dataDir string) *activation.RefreshState {
	if !lic.IsCredentialV3() || dataDir == "" || src.Kind != licenseSourceDataDir || src.Path != licenseDataDirPath(dataDir) {
		return nil
	}
	st, ok, err := activation.ReadRefreshState(dataDir)
	if err != nil || !ok || st.State != activation.StateActive || st.InstanceID != lic.Credential.Deployment {
		return nil
	}
	return st
}

// keyActivationTerm puts the paid term of a license a key activation renews where the license's
// own dates would go: that license ends with its lease, so its end is never the term's end. The
// term's end is what the license service reported (paid_through), or nothing when it reported none.
// It is shown only while the license is valid or in grace: once the lease ended unrenewed (an
// outage longer than the lease), «Expired» beside a term a month ahead would say two things.
func keyActivationTerm(st *activation.RefreshState, status string, expiresAt, paidThrough **time.Time) {
	if st == nil {
		return
	}
	*expiresAt, *paidThrough = nil, nil
	if status != string(license.StatusValid) && status != string(license.StatusGrace) {
		return
	}
	if !st.PaidThrough.IsZero() {
		t := st.PaidThrough.UTC()
		*expiresAt, *paidThrough = &t, &t
	}
}

// readInstalledLicense is <dataDir>/license.key verified against this server's license keys.
func readInstalledLicense(dataDir string) (license.Verified, error) {
	raw, err := os.ReadFile(licenseDataDirPath(dataDir))
	if err != nil {
		return license.Verified{}, err
	}
	blob := strings.TrimSpace(string(raw))
	verr := errors.New("no license key verifies it")
	for _, pub := range stage2VerificationKeys(dataDir) {
		v, err := license.VerifyEnvelope(blob, pub)
		if err == nil {
			return v, nil
		}
		verr = err
	}
	return license.Verified{}, verr
}

// keyActivationReport is this server's key activation (`olivares activate`) as `license status`
// shows it: nil when the server holds none. A renewal that did not complete says why and that the
// license stays; an activation the license service ended says with which refusal and what to do.
func keyActivationReport(dataDir string) map[string]any {
	st, ok, err := activation.ReadRefreshState(dataDir)
	if errors.Is(err, fs.ErrPermission) {
		return nil // another account's data directory: the license source above already says so
	}
	if err != nil {
		return map[string]any{"state": "unreadable", "message": err.Error()}
	}
	if !ok || st == nil {
		return nil
	}
	out := map[string]any{"edition": st.Edition, "instance_id": st.InstanceID}
	if !st.LastRefresh.IsZero() {
		out["last_refresh"] = st.LastRefresh.UTC()
	}
	if st.State == activation.StateRefused {
		out["state"] = "stopped"
		out["reason"] = st.Reason
		msg := fmt.Sprintf("The license service refused the renewal (%s): this server's license and package channel credential were removed and paid features stopped; stored data stays readable.", st.Reason)
		if next := activation.RefusalNextStep(st.Reason); next != "" {
			msg += " " + next
		}
		out["message"] = msg
		return out
	}
	out["state"] = "active"
	out["renewed_by"] = license.RenewedByService
	if !st.RefreshAfter.IsZero() {
		out["next_refresh"] = st.RefreshAfter.UTC()
	}
	// The license this activation installed ends with its lease; the paid term is what the license
	// service reported, or unknown.
	if lic, err := readInstalledLicense(dataDir); err == nil && lic.IsCredentialV3() && lic.Credential.Deployment == st.InstanceID {
		if end := lic.Term(); !end.IsZero() {
			out["lease_until"] = end.UTC()
		}
	}
	if st.PaidThrough.IsZero() {
		out["paid_through"] = "unknown: the license service did not report the end of the paid term"
	} else {
		out["paid_through"] = st.PaidThrough.UTC()
	}
	lockDiag := activation.CheckLockFiles(dataDir)
	switch {
	case lockDiag != "" && st.LastError != "persist_failed":
		// Prioritize a live unreadable lock file over a stale prior transient error such as
		// "unreachable" (which cannot be overwritten when both lock files are unreadable).
		out["refresh_failing"] = true
		out["last_error"] = "persist_failed"
		out["message"] = lockDiag
	case st.LastError != "":
		out["refresh_failing"] = true
		out["last_error"] = st.LastError
		detail := st.LastErrorDetail
		if detail == "" {
			detail = st.LastError
		}
		out["message"] = "The last license renewal did not complete (" + detail + "). This server keeps its license and retries; it is not a refusal."
		if saysWhatToDo(st.LastError) {
			out["message"] = detail
		}
	case lockDiag != "":
		out["refresh_failing"] = true
		out["last_error"] = "persist_failed"
		out["message"] = lockDiag
	}
	// A renewal held for this server's clock: when it takes effect, and why it waits.
	if now := time.Now().UTC(); !activation.NextHeldStart(st, now).IsZero() {
		out["renewal_takes_effect_at"] = activation.NextHeldStart(st, now)
		if st.LastError == "" && lockDiag == "" {
			out["message"] = activation.HeldSentence(st, now)
		}
	}
	return out
}

// activationSleep waits d or until ctx ends; tests replace it.
var activationSleep = func(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// storeActivation stores the license service's 200 answer to an activation of this server, known to it
// as fp (activation.Accept): the refresh token the service rotated to first, then the license as this
// server's clock allows. It takes no context: once the answer is read, nothing interrupts its storing.
func storeActivation(dir string, act activation.Activation, fp string, keys []ed25519.PublicKey, kind string, now time.Time) (activation.Accepted, error) {
	return activation.Accept(dir, keys, activation.Answer{
		Server:            activation.ServerID(fp),
		InstanceID:        act.InstanceID,
		RefreshToken:      act.RefreshToken,
		License:           act.License,
		ChannelCredential: strings.TrimSpace(act.PackageCredential.Password),
		RefreshAfter:      act.RefreshAfter,
		PaidThrough:       act.PaidThrough,
		Edition:           act.Edition,
	}, nil, kind, now)
}

// confirmTimeout bounds the renewal that follows an activation attempt (confirmToken).
const confirmTimeout = 30 * time.Second

// confirmToken renews once, at once, with the refresh token stored in dir (activation.Refresher.
// Confirm), after an activation attempt that reached the license service, whatever its outcome:
// the service then knows which token this server kept. The caller holds the request lock and has
// stored what it could of the answer; base is the service the activation asked. Neither a cut
// request nor Ctrl-C stops it; confirmTimeout bounds it. A renewal that does not complete goes to
// the log only and is left to the engine's schedule; a final refusal ended this server's
// activation as any renewal's refusal does, and rings license.changed. Otherwise the activation
// rings it as before, after this renewal: the package switch it starts must not see it first.
func confirmToken(ctx context.Context, dir, base string, mayBeSuperseded bool, reload func(context.Context), log *slog.Logger) activation.RefreshResult {
	defer activateStep(ctx, "confirmed")
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), confirmTimeout)
	defer cancel()
	r := newActivationRefresher(dir, reload)
	// The service the activation asked, never another one.
	r.Client = func() (activation.RefreshClient, error) { return activation.NewClient(base, version), nil }
	r.Now = activateNow
	r.OnTouchEvent = func(string) error { return nil }
	res, err := r.Confirm(ctx, mayBeSuperseded)
	if res.Outcome == activation.RefreshOutcomeRefused {
		if st, ok, _ := activation.ReadRefreshState(dir); !ok || st.State != activation.StateRefused {
			// The refusal could not be stored: this server's activation is as it was, and the
			// engine's next renewal hears the refusal again.
			log.Warn("license: the license service refused the renewal that followed an activation, and this server could not store the refusal",
				"reason", res.Reason, "err", err)
			return activation.RefreshResult{Outcome: activation.RefreshOutcomeUnreachable, Reason: "persist_failed"}
		}
	}
	switch res.Outcome {
	case activation.RefreshOutcomeRefused:
		if err := notifyLicenseChanged(dir); err != nil {
			log.Warn("license: could not ring license.changed after the refusal", "err", err)
		}
		log.Warn("license activation ended: the license service refused the renewal that followed an activation; paid capabilities stopped (stored data remains readable)",
			"reason", res.Reason, "next_step", activation.RefusalNextStep(res.Reason))
	case activation.RefreshOutcomeNotAccepted:
		log.Warn("license: the license service no longer accepts the refresh token this server holds (the activation's answer was not stored or not received whole); nothing was changed: activate again before the next renewal",
			"reason", res.Reason)
	case activation.RefreshOutcomeUnreachable:
		log.Warn("license: the renewal that follows an activation did not complete; the engine renews on its schedule",
			"reason", res.Reason, "err", err)
	default:
		log.Debug("license: renewed after an activation", "outcome", string(res.Outcome), "reason", res.Reason)
	}
	return res
}

// refusedAfterActivation says that the renewal following an activation attempt was refused as final
// (confirmToken): what the license service ended, and what the owner does next.
func refusedAfterActivation(code string) string {
	return fmt.Sprintf("This server then renewed with the activation it holds, and the license service refused it (%s): this server's license was removed and paid capabilities stopped; stored data stays readable. %s", code, activation.RefusalNextStep(code))
}

// notAcceptedSentence says, after an activation whose answer this server could not store or did not
// receive whole, that the license service no longer accepts the activation this server holds
// (RefreshOutcomeNotAccepted), what to do, and until when paid capabilities continue: until the
// next renewal, which refresh_after in dir gives, or the engine's next start.
func notAcceptedSentence(dir, again string) string {
	when := ""
	if st, ok, _ := activation.ReadRefreshState(dir); ok && !st.RefreshAfter.IsZero() {
		when = ", due at " + st.RefreshAfter.UTC().Format(time.RFC3339) + " by this server's clock"
	}
	return fmt.Sprintf("The license service no longer accepts the activation this server holds: activate again now with %s. Paid capabilities continue until this server's next renewal%s (or the engine's next start, if sooner), and stop then if this server has not been activated again.", again, when)
}

// holdsActivation reports whether the activation stored in dir is instance.
func holdsActivation(dir, instance string) bool {
	st, ok, err := activation.ReadRefreshState(dir)
	return err == nil && ok && st.InstanceID == instance
}

// activationLicense is the license in dir when it is a license of activation instance valid at now.
func activationLicense(dir string, keys []ed25519.PublicKey, instance string, now time.Time) (license.Verified, bool) {
	raw, err := os.ReadFile(licenseDataDirPath(dir))
	if err != nil {
		return license.Verified{}, false
	}
	for _, pub := range keys {
		v, err := license.VerifyEnvelope(strings.TrimSpace(string(raw)), pub)
		if err != nil {
			continue
		}
		st := v.Status(now)
		ok := (st == license.StatusValid || st == license.StatusGrace) &&
			(!v.IsCredentialV3() || v.Credential.Deployment == "" || v.Credential.Deployment == instance)
		return v, ok
	}
	return license.Verified{}, false
}

// readChannelCredential is the channel credential in dir ("" when none).
func readChannelCredential(dir string) string {
	tok, _, _ := activation.ReadChannelCredential(dir)
	return tok
}

// clockOff reports whether a renewal did not complete because this server's clock is off from the
// license service's (see activation.Refresher).
func clockOff(code string) bool { return code == "clock_behind" || code == "clock_ahead" }

// saysWhatToDo reports whether what the last renewal met is the person's to fix, so that its detail is
// the whole message: a clock off from the license service's, a file of the activation this server cannot
// read or write, a license activated on another server that has not renewed it.
func saysWhatToDo(code string) bool {
	return clockOff(code) || code == "persist_failed" || code == activation.OtherServer
}

// ActivateLicenseKey implements POST /v1/console/license/activate.
// Never stores the raw OAI-... activation key on disk.
func (s *licenseService) ActivateLicenseKey(ctx context.Context, rawKey string, transfer bool) (out api.LicenseKeyActivationResult, retErr error) {
	// Only an explicit --license flag outranks a key activation in resolveLicense;
	// OLIVARES_LICENSE_PATH and OLIVARES_LICENSE seed an unactivated server and are superseded
	// once activated.
	if s.explicitPath != "" {
		return api.LicenseKeyActivationResult{}, fmt.Errorf("%w: managed by %s", api.ErrLicenseManagedExternally, licenseSourceFlag)
	}
	key := strings.TrimSpace(rawKey)
	if key == "" {
		return api.LicenseKeyActivationResult{
			Result:  "invalid_key",
			Message: "Enter an activation key from your license email or customer portal.",
		}, nil
	}
	if !activation.KeyShape(key) {
		return api.LicenseKeyActivationResult{Result: "invalid_key", Message: notAKeySentence}, nil
	}

	kind := licenseActivationInstallKind()
	// Fail fast on a data volume the licensed build cannot run from, before contacting the license
	// service, so such a container/pod never claims a remote slot or burns a transfer quota.
	if s.edition == "community" && (kind == installContainer || kind == installKubernetes || kind == installBinary) {
		if err := probeVolumeExec(s.dataDir); err != nil {
			msg := fmt.Sprintf("%v. Nothing was changed on this server.", licensedBuildVolumeRefusal(err))
			if kind == installBinary {
				msg = fmt.Sprintf("%v. Nothing was sent and nothing was changed.", err)
			}
			return api.LicenseKeyActivationResult{
				Result:    "unreachable",
				Message:   msg,
				ErrorCode: otaVolumeCode(err, errOTAVolumeUnchecked.Error()),
			}, nil
		}
	}

	base, err := activation.BaseURL(s.getenv)
	if err != nil {
		return api.LicenseKeyActivationResult{
			Result:  "unreachable",
			Message: err.Error(),
		}, nil
	}
	host, _ := osHostname()

	// From the request until its answer is stored, no other activation, renewal or license change
	// of this data directory runs (activation.Serialize): `sudo olivares activate` or another
	// administrator activating at the same moment waits, or this one does.
	waited := false
	defer func() {
		if waited && retErr == nil && out.Message != "" {
			out.Message = "This activation waited for another activation or renewal of this server's license to finish. " + out.Message
		}
	}()
	release, err := activation.Serialize(ctx, s.dataDir, func() {
		waited = true
		if s.log != nil {
			s.log.Info("license: another activation or renewal of this server's license is in progress; this activation waits for it to finish")
		}
		activateStep(ctx, "queued")
	})
	if err != nil {
		if ctx.Err() != nil {
			return api.LicenseKeyActivationResult{}, ctx.Err()
		}
		if errors.Is(err, activation.ErrActivationInProgress) {
			return api.LicenseKeyActivationResult{
				Result:    "unreachable",
				ErrorCode: "activation_in_progress",
				Message:   fmt.Sprintf("Another activation or renewal of this server's license has been in progress for more than %s. Nothing was sent and nothing was changed; activate again once it has finished.", activation.AboutDuration(activation.RequestWait)),
			}, nil
		}
		if s.log != nil {
			s.log.Error("license: could not take activation lock", "err", err)
		}
		return api.LicenseKeyActivationResult{
			Result:    "unreachable",
			ErrorCode: "activation_lock_failed",
			Message:   fmt.Sprintf("Could not take this server's activation lock (%v). Nothing was sent and nothing was changed.", err),
		}, nil
	}
	defer release()
	// Compute the fallback fingerprint under the request lock so two concurrent first activations
	// on a container without /etc/machine-id never write two different fingerprints.
	fp, err := activationIdentity(s.dataDir, transfer)
	if err != nil {
		return api.LicenseKeyActivationResult{}, err
	}
	client := activation.NewClient(base, version)
	act, err := client.Activate(ctx, activation.ActivateRequest{
		Key:         key,
		Fingerprint: fp,
		Hostname:    host,
		Version:     version,
		Transfer:    transfer,
	})
	if err != nil {
		// The attempt may have reached the service, which may have rotated the token: renew once
		// with the token this server holds, so that the service learns which one it kept.
		// An answer not received whole may have rotated the token away at the service.
		var confirmed activation.RefreshResult
		if activation.Sent(err) {
			lost := errors.Is(err, activation.ErrUnreachable) || errors.Is(err, activation.ErrUnexpectedAnswer)
			confirmed = confirmToken(ctx, s.dataDir, base, lost, nil, s.log)
		}
		release()
		if confirmed.Outcome == activation.RefreshOutcomeRefused || confirmed.Outcome == activation.RefreshOutcomeRenewed || confirmed.Outcome == activation.RefreshOutcomePending {
			s.Reconcile(ctx)
		}
		again := "the same key here or `sudo olivares activate` on the server"
		// then is what followed on this server: nothing, unless that renewal was refused.
		then := func(msg string) string {
			switch confirmed.Outcome {
			case activation.RefreshOutcomeRefused:
				return msg + " " + refusedAfterActivation(confirmed.Reason)
			case activation.RefreshOutcomeNotAccepted:
				return msg + " " + notAcceptedSentence(s.dataDir, again)
			}
			return msg
		}
		unchanged := func(msg string) string {
			if confirmed.Outcome == activation.RefreshOutcomeRefused {
				return refusedAfterActivation(confirmed.Reason)
			}
			return then(msg)
		}
		switch {
		case errors.Is(err, activation.ErrInvalidKey):
			return api.LicenseKeyActivationResult{
				Result:  "invalid_key",
				Message: then("That activation key was not recognized or is no longer active."),
			}, nil
		case errors.Is(err, activation.ErrActivationLimit):
			return api.LicenseKeyActivationResult{
				Result:  "in_use",
				Message: then("This license is already active on another server. Transfer it to this server or deactivate the other server first."),
				Command: "sudo olivares activate --transfer",
			}, nil
		case errors.Is(err, activation.ErrTransferLimit):
			return api.LicenseKeyActivationResult{
				Result:  "transfer_limit",
				Message: then("This license has reached its transfer limit (3 transfers per 30 days)."),
			}, nil
		case errors.Is(err, activation.ErrBadRequest):
			return api.LicenseKeyActivationResult{
				Result:  "invalid_key",
				Message: then(fmt.Sprintf("The license service refused the request as malformed (%v).", err)),
			}, nil
		case errors.Is(err, activation.ErrUnexpectedAnswer):
			return api.LicenseKeyActivationResult{
				Result:  "unreachable",
				Message: fmt.Sprintf("The license service at %s gave an answer this version does not know (%v). %s", base, err, unchanged("Nothing was changed; try again later.")),
			}, nil
		case errors.Is(err, activation.ErrUnreachable):
			return api.LicenseKeyActivationResult{
				Result:  "unreachable",
				Message: fmt.Sprintf("Could not reach the license service at %s. %s", base, unchanged("Nothing was changed on this server."+lostAnswer(s.dataDir, err, confirmed, again)+lostFirstAnswer(s.dataDir, err, again, licensePortalURL(base)))),
			}, nil
		default:
			return api.LicenseKeyActivationResult{
				Result:  "unreachable",
				Message: then(err.Error()),
			}, nil
		}
	}

	// The answer is read: its refresh token is stored first (the service rotated to it when it
	// answered), then the license as this server's clock allows. Nothing here waits, so a request
	// the browser or a proxy cuts loses nothing: the engine installs a held license at its start.
	activateStep(ctx, "answered")
	keys := stage2VerificationKeys(s.dataDir)
	acc, writeErr := storeActivation(s.dataDir, act, fp, keys, kind, time.Now().UTC())
	activateStep(ctx, "stored")
	// Then one renewal with the token this server holds now, stored or not, under the same lock.
	// An answer not stored leaves the token the service may have rotated away. Reconcile runs
	// after release so we never take reconcileMu or enterprise lease locks under request lock.
	confirmed := confirmToken(ctx, s.dataDir, base, writeErr != nil, nil, s.log)
	// An activation this server could not keep is given back, as `olivares activate` does.
	const againHere = "the activation with the same key here or `sudo olivares activate` on the server"
	var given string
	if writeErr != nil || acc.Outcome == activation.AcceptUntrusted {
		given = releaseUnkept(ctx, client, s.dataDir, key, act.InstanceID, fp, againHere, licensePortalURL(base))
	}
	release()
	if confirmed.Outcome == activation.RefreshOutcomeRefused {
		s.Reconcile(ctx)
	}
	refusedThen := ""
	if confirmed.Outcome == activation.RefreshOutcomeRefused {
		refusedThen = " " + refusedAfterActivation(confirmed.Reason)
	}
	if writeErr != nil {
		if confirmed.Outcome == activation.RefreshOutcomeNotAccepted {
			refusedThen = " " + notAcceptedSentence(s.dataDir, "the same key here or `sudo olivares activate` on the server")
		}
		// The service rotated this server's refresh token when it answered, and the answer could
		// not be stored: the next answer must be, and only an activation asks for one. The path and
		// the file system's words stay in the engine's journal.
		if s.log != nil {
			s.log.Error("license: the license service activated this server, but storing its answer failed; activate again", "err", writeErr)
		}
		if given != "" {
			return api.LicenseKeyActivationResult{
				Result:     "unreachable",
				ErrorCode:  "activation_not_stored",
				InstanceID: act.InstanceID,
				Message:    "The license service activated this server, but this server could not store its answer (see the engine's journal). " + given,
			}, nil
		}
		return api.LicenseKeyActivationResult{
			Result:     "unreachable",
			ErrorCode:  "activation_not_stored",
			InstanceID: act.InstanceID,
			Message:    "The license service activated this server, but this server could not store its answer (see the engine's journal). Activate again now with the same key here or `sudo olivares activate` on the server: the license service keeps this server's activation and answers again." + refusedThen,
		}, nil
	}
	if refusedThen != "" {
		return api.LicenseKeyActivationResult{
			Result:     "unreachable",
			InstanceID: act.InstanceID,
			Message:    "The license service activated this server, and this server stored the activation." + refusedThen,
		}, nil
	}
	now := time.Now().UTC()
	switch acc.Outcome {
	case activation.AcceptUntrusted:
		msg := "The license returned by the license service failed signature verification against this build's key, so this server did not store it. " + given
		if holdsActivation(s.dataDir, act.InstanceID) {
			msg = "The license returned by the license service failed signature verification against this build's key. This server keeps the license it has; its activation with the license service is stored and renews it."
		}
		return api.LicenseKeyActivationResult{Result: "unreachable", Message: msg}, nil
	case activation.AcceptClockAhead, activation.AcceptHeld:
		wakeActivationRefresh()
		s.Reconcile(ctx)
		statusAfter, _ := s.LicenseStatus(ctx)
		msg := acc.Detail
		if acc.Outcome == activation.AcceptHeld {
			st, _, _ := activation.ReadRefreshState(s.dataDir)
			msg = activation.HeldSentence(st, now)
		}
		return api.LicenseKeyActivationResult{
			Result:                 "activated",
			Message:                "The license service activated this server, and this server stored the activation. " + msg,
			Edition:                strings.ToLower(strings.TrimSpace(act.Edition)),
			InstanceID:             act.InstanceID,
			Finished:               false,
			EditionSwitchAvailable: s.editionSwitchAvailable(),
			ErrorCode:              map[activation.AcceptOutcome]string{activation.AcceptHeld: "license_starts_later", activation.AcceptClockAhead: "clock_ahead"}[acc.Outcome],
			License:                &statusAfter,
		}, nil
	}
	verified, ok := activationLicense(s.dataDir, keys, act.InstanceID, now)
	if !ok {
		return api.LicenseKeyActivationResult{
			Result:  "unreachable",
			Message: "The license service activated this server, but the license in place is not valid at this server's clock. Run `sudo olivares license status` on the server to see why.",
		}, nil
	}
	entitledEd := strings.ToLower(strings.TrimSpace(verified.Edition(verified.Status(now))))
	if entitledEd == "" || entitledEd == license.EditionCommunity {
		entitledEd = strings.ToLower(strings.TrimSpace(act.Edition))
	}

	// Hot-apply the new license immediately.
	s.Reconcile(ctx)
	statusAfter, _ := s.LicenseStatus(ctx)

	// Already on a paid build? Notify channel sync listener and finish immediately.
	if s.edition != "community" {
		if err := touchLicenseChangedNotify(s.dataDir); err != nil {
			return api.LicenseKeyActivationResult{}, err
		}
		return api.LicenseKeyActivationResult{
			Result:                 "activated",
			Message:                fmt.Sprintf("%s is now active on this server.", editionTitle(entitledEd)),
			Edition:                entitledEd,
			InstanceID:             act.InstanceID,
			Finished:               true,
			EditionSwitchAvailable: true,
			License:                &statusAfter,
		}, nil
	}

	refreshState, _, _ := activation.ReadRefreshState(s.dataDir)
	switch kind {
	case installPackage, installWSL:
		if detectActivationPackageManager() != "" && isEditionSwitchPathEnabled() {
			// Ensure public/ exists as the unprivileged engine (never from root),
			// write initial status BEFORE ringing license.changed, which olivares-edition-switch.path watches.
			_ = os.Mkdir(filepath.Join(s.dataDir, activation.PublicSubdir), 0o755)
			_ = activation.WriteEditionSwitchStatus(s.dataDir, activation.EditionSwitchStatus{
				Phase:     activation.SwitchPhaseChecking,
				Edition:   entitledEd,
				UpdatedAt: now,
				Message:   "Starting package switch to " + editionTitle(entitledEd) + "...",
			})
			if err := touchLicenseChangedNotify(s.dataDir); err == nil {
				statusAfter, _ = s.LicenseStatus(ctx)
				return api.LicenseKeyActivationResult{
					Result:                 "activated",
					Message:                fmt.Sprintf("Switching this server to %s...", editionTitle(entitledEd)),
					Edition:                entitledEd,
					InstanceID:             act.InstanceID,
					Finished:               false,
					Switching:              true,
					EditionSwitchAvailable: true,
					License:                &statusAfter,
				}, nil
			}
		}
		_ = touchLicenseChangedNotify(s.dataDir)
		step, _ := keyActivationStepFrom(kind, refreshState, nil)
		return api.LicenseKeyActivationResult{
			Result:                 "activated",
			Message:                fmt.Sprintf("License activated for %s. Run the command below on the server to switch packages.", editionTitle(entitledEd)),
			Edition:                entitledEd,
			InstanceID:             act.InstanceID,
			Finished:               false,
			Switching:              false,
			EditionSwitchAvailable: false,
			Command:                step.Command,
			License:                &statusAfter,
		}, nil

	case installAppliance:
		// Write initial status BEFORE touching license.changed so olivares-entitled-repo.path cannot race with it.
		_ = os.Mkdir(filepath.Join(s.dataDir, activation.PublicSubdir), 0o755)
		_ = activation.WriteEditionSwitchStatus(s.dataDir, activation.EditionSwitchStatus{
			Phase:     activation.SwitchPhaseChecking,
			Edition:   entitledEd,
			UpdatedAt: now,
			Message:   "Switching Olivares AI Server to " + editionTitle(entitledEd) + "...",
		})
		if err := touchLicenseChangedNotify(s.dataDir); err != nil {
			return api.LicenseKeyActivationResult{}, err
		}
		statusAfter, _ = s.LicenseStatus(ctx)
		return api.LicenseKeyActivationResult{
			Result:                 "activated",
			Message:                fmt.Sprintf("Switching Olivares AI Server to %s...", editionTitle(entitledEd)),
			Edition:                entitledEd,
			InstanceID:             act.InstanceID,
			Finished:               false,
			Switching:              true,
			EditionSwitchAvailable: true,
			License:                &statusAfter,
		}, nil

	case installBinary, installContainer, installKubernetes:
		if err := touchLicenseChangedNotify(s.dataDir); err != nil {
			return api.LicenseKeyActivationResult{}, err
		}
		if err := probeVolumeExec(s.dataDir); err != nil {
			cmdHint := ""
			if kind == installBinary {
				cmdHint = "olivares upgrade --edition business --yes"
			}
			// The probe's own reason, with its own remedy: a noexec mount, a directory the
			// probe refuses (a symbolic link, writable by others, another account's), or a
			// volume it could not look at.
			code, message := activationProbeOutcome(err)
			return api.LicenseKeyActivationResult{
				Result:                 "activated",
				Message:                message,
				Edition:                entitledEd,
				InstanceID:             act.InstanceID,
				Finished:               false,
				Switching:              false,
				EditionSwitchAvailable: false,
				ErrorCode:              code,
				Command:                cmdHint,
				License:                &statusAfter,
			}, nil
		}
		// A container or a pod whose image has no licensed build to take now keeps the activation and
		// says so, with the words of `olivares activate`; the server looks for the build by itself.
		if kind != installBinary && s.edition == "community" {
			if err := licensedBuildOffered(ctx, s.dataDir, entitledEd); err != nil {
				writeLicensedBuildStatus(s.dataDir, activation.SwitchPhaseChecking, entitledEd,
					licensedBuildPendingMessage(entitledEd, version, appliedLicensedVersion(s.dataDir), err), "licensed_build_pending")
				wakeLicensedBuildWatch()
				statusAfter, _ = s.LicenseStatus(ctx)
				return api.LicenseKeyActivationResult{
					Result:     "activated",
					Message:    licensedBuildKeptMessage(err),
					Edition:    entitledEd,
					InstanceID: act.InstanceID,
					ErrorCode:  "licensed_build_unavailable",
					License:    &statusAfter,
				}, nil
			}
		}
		if s.restart != nil {
			_ = os.Mkdir(filepath.Join(s.dataDir, activation.PublicSubdir), 0o755)
			_ = activation.WriteEditionSwitchStatus(s.dataDir, activation.EditionSwitchStatus{
				Phase:     activation.SwitchPhaseInstalling,
				Edition:   entitledEd,
				UpdatedAt: now,
				Message:   "Downloading verified " + editionTitle(entitledEd) + " binary...",
			})
			go s.runStage2BinaryOTA(entitledEd)
			statusAfter, _ = s.LicenseStatus(ctx)
			return api.LicenseKeyActivationResult{
				Result:                 "activated",
				Message:                fmt.Sprintf("Downloading verified %s build and restarting...", editionTitle(entitledEd)),
				Edition:                entitledEd,
				InstanceID:             act.InstanceID,
				Finished:               false,
				Switching:              true,
				EditionSwitchAvailable: true,
				License:                &statusAfter,
			}, nil
		}
		return api.LicenseKeyActivationResult{
			Result:                 "activated",
			Message:                fmt.Sprintf("License activated for %s. Run `olivares upgrade --edition business --yes` to finish switching.", editionTitle(entitledEd)),
			Edition:                entitledEd,
			InstanceID:             act.InstanceID,
			Finished:               false,
			EditionSwitchAvailable: false,
			Command:                "olivares upgrade --edition business --yes",
			License:                &statusAfter,
		}, nil

	default:
		if err := touchLicenseChangedNotify(s.dataDir); err != nil {
			return api.LicenseKeyActivationResult{}, err
		}
		if step, ok := keyActivationStepFrom(kind, refreshState, nil); ok {
			// This process could not ask the package manager who owns its binary (confined by SELinux, it may not run
			// rpm): the switch is the server's, and license.changed has asked its path unit to run it.
			return api.LicenseKeyActivationResult{
				Result:                 "activated",
				Message:                fmt.Sprintf("License activated for %s. If the switch to its package does not complete, run the command below on the server.", editionTitle(entitledEd)),
				Edition:                entitledEd,
				InstanceID:             act.InstanceID,
				Finished:               false,
				EditionSwitchAvailable: false,
				Command:                step.Command,
				License:                &statusAfter,
			}, nil
		}
		return api.LicenseKeyActivationResult{
			Result:                 "activated",
			Message:                fmt.Sprintf("License activated for %s. Update your deployment image to run the licensed build.", editionTitle(entitledEd)),
			Edition:                entitledEd,
			InstanceID:             act.InstanceID,
			Finished:               false,
			EditionSwitchAvailable: false,
			License:                &statusAfter,
		}, nil
	}
}

// runStage2BinaryOTA performs verified binary download from /connect/v2/download/ and triggers
// in-place graceful restart (`syscall.Exec` via selfRestart) for binary & standalone `docker run`.
func (s *licenseService) runStage2BinaryOTA(entitledEd string) {
	writeStatus := func(phase, msg, code string) {
		_ = activation.WriteEditionSwitchStatus(s.dataDir, activation.EditionSwitchStatus{
			Phase:     phase,
			Edition:   entitledEd,
			UpdatedAt: time.Now().UTC(),
			Message:   msg,
			ErrorCode: code,
		})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	out, err := runBinaryOTAUpgrade(ctx, s.dataDir)
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		if len(msg) > 240 {
			msg = msg[:240]
		}
		writeStatus(activation.SwitchPhaseFailed, "Binary switch failed: "+msg, "ota_failed")
		return
	}
	writeStatus(activation.SwitchPhaseRestarting, "Restarting on "+editionTitle(entitledEd)+"...", "")
	if err := s.restart("edition switch to " + entitledEd); err != nil {
		writeStatus(activation.SwitchPhaseFailed, "Restart failed: "+err.Error(), "restart_failed")
		return
	}
	// Leave phase="restarting" on disk while the old Community process drains and execs the paid binary.
	// The newly started paid binary finalizes status on boot (finalizeBinaryOTASwitchStatus), and the
	// Web Console polling transitions to done once GET /v1/console/license reports edition !== "community".
}

// finalizeBinaryOTASwitchStatus transitions a binary/container OTA status from "restarting"
// to "done" once the newly exec'd paid binary has booted. Package installs leave status
// finalization exclusively to root olivares-edition-switch.service.
func finalizeBinaryOTASwitchStatus(dataDir, runningEdition string) {
	if dataDir == "" || runningEdition == "" || runningEdition == "community" {
		return
	}
	kind := licenseActivationInstallKind()
	if kind != installBinary && kind != installContainer && kind != installKubernetes {
		return
	}
	sw := readEditionSwitchStatus(dataDir)
	if sw == nil || sw.Phase != activation.SwitchPhaseRestarting {
		return
	}
	ed := strings.TrimSpace(sw.Edition)
	if ed == "" {
		ed = runningEdition
	}
	_ = activation.WriteEditionSwitchStatus(dataDir, activation.EditionSwitchStatus{
		Phase:     activation.SwitchPhaseDone,
		Edition:   ed,
		UpdatedAt: time.Now().UTC(),
		Message:   editionTitle(ed) + " is active on this server.",
	})
}

// readEditionSwitchStatus reads `<dataDir>/public/edition-switch.status` without
// opening `<dataDir>/public` as a readable directory descriptor. Under SELinux
// enforcing (`olivares_t`), the engine has `{ getattr search }` on
// `olivares_engine_public_t:dir` and `{ getattr open read }` on regular files
// inside it, but not `dir { read }`; opening `public/` with `os.Root.OpenRoot`
// (`O_RDONLY|O_DIRECTORY`) fails with EACCES. Refuses symlinked `public/` or
// symlinked/non-regular status files (`Lstat` + `O_NOFOLLOW` + `f.Stat` +
// `SameFile`).
func readEditionSwitchStatus(dataDir string) *activation.EditionSwitchStatus {
	if dataDir == "" {
		return nil
	}
	pubDir := filepath.Join(dataDir, activation.PublicSubdir)
	pubInfo, err := os.Lstat(pubDir)
	if err != nil || !pubInfo.IsDir() {
		return nil
	}
	statusPath := filepath.Join(pubDir, activation.EditionSwitchStatusFile)
	linfo, err := os.Lstat(statusPath)
	if err != nil || !linfo.Mode().IsRegular() {
		return nil
	}
	f, err := os.OpenFile(statusPath, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) //nolint:gosec // fixed filename under <dataDir>/public
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	finfo, err := f.Stat()
	if err != nil || !finfo.Mode().IsRegular() || !os.SameFile(linfo, finfo) {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return nil
	}
	var st activation.EditionSwitchStatus
	if err := json.Unmarshal(b, &st); err != nil || st.Phase == "" {
		return nil
	}
	return &st
}
