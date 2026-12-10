// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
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
	touchEditionSwitchRequest    = activation.TouchEditionSwitchRequest
	touchLicenseChangedNotify    = notifyLicenseChanged
	runBinaryOTAUpgrade          = func(ctx context.Context, dataDir string) ([]byte, error) {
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
	case installBinary, installContainer:
		return s.restart != nil
	default:
		return false
	}
}

// populateStage2ActivationStatus fills Stage 2 display fields on GET /v1/console/license.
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
		out.KeyActivation = ka
	}

	if sw := activation.ReadEditionSwitchStatus(s.dataDir); sw != nil {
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
}

// ActivateLicenseKey implements POST /v1/console/license/activate (STAGE2-SPEC §5.3).
// Never stores the raw OAI-... activation key on disk (SP-4).
func (s *licenseService) ActivateLicenseKey(ctx context.Context, rawKey string, transfer bool) (api.LicenseKeyActivationResult, error) {
	if kind, _, present := licenseOverridePresent(s.explicitPath, s.getenv); present {
		return api.LicenseKeyActivationResult{}, fmt.Errorf("%w: managed by %s", api.ErrLicenseManagedExternally, kind)
	}
	key := strings.TrimSpace(rawKey)
	if key == "" {
		return api.LicenseKeyActivationResult{
			Result:  "invalid_key",
			Message: "Enter an activation key from your license email or customer portal.",
		}, nil
	}

	base, err := activation.BaseURL(s.getenv)
	if err != nil {
		return api.LicenseKeyActivationResult{
			Result:  "unreachable",
			Message: err.Error(),
		}, nil
	}
	fp, err := activation.Fingerprint(func() (string, error) { return instanceFingerprintFile(s.dataDir) })
	if err != nil {
		return api.LicenseKeyActivationResult{}, err
	}
	host, _ := osHostname()

	client := activation.NewClient(base, version)
	act, err := client.Activate(ctx, activation.ActivateRequest{
		Key:         key,
		Fingerprint: fp,
		Hostname:    host,
		Version:     version,
		Transfer:    transfer,
	})
	if err != nil {
		switch {
		case errors.Is(err, activation.ErrInvalidKey):
			return api.LicenseKeyActivationResult{
				Result:  "invalid_key",
				Message: "That activation key was not recognized or is no longer active.",
			}, nil
		case errors.Is(err, activation.ErrActivationLimit):
			return api.LicenseKeyActivationResult{
				Result:  "in_use",
				Message: "This license is already active on another server. Transfer it to this server or deactivate the other server first.",
				Command: "sudo olivares activate --transfer",
			}, nil
		case errors.Is(err, activation.ErrTransferLimit):
			return api.LicenseKeyActivationResult{
				Result:  "transfer_limit",
				Message: "This license has reached its transfer limit (3 transfers per 30 days).",
			}, nil
		case errors.Is(err, activation.ErrUnreachable):
			return api.LicenseKeyActivationResult{
				Result:  "unreachable",
				Message: fmt.Sprintf("Could not reach the license service at %s. Try again when online.", base),
			}, nil
		default:
			return api.LicenseKeyActivationResult{
				Result:  "unreachable",
				Message: err.Error(),
			}, nil
		}
	}

	// Verify signed CredentialV3 + compact och2 channel token BEFORE persisting anything.
	now := time.Now().UTC()
	keys := stage2VerificationKeys(s.dataDir)
	var verified license.Verified
	verifiedOK := false
	for _, pub := range keys {
		v, vErr := license.VerifyEnvelope(strings.TrimSpace(act.License), pub)
		if vErr == nil {
			verified = v
			verifiedOK = true
			break
		}
	}
	if !verifiedOK {
		return api.LicenseKeyActivationResult{
			Result:  "unreachable",
			Message: "The license returned by the license service failed signature verification against this build's key.",
		}, nil
	}
	if _, err := activation.VerifyChannelToken(act.PackageCredential.Password, keys, now); err != nil {
		return api.LicenseKeyActivationResult{
			Result:  "unreachable",
			Message: fmt.Sprintf("The channel credential returned by the license service failed verification: %v", err),
		}, nil
	}
	entitledEd := strings.ToLower(strings.TrimSpace(verified.Edition(verified.Status(now))))
	if entitledEd == "" || entitledEd == license.EditionCommunity {
		entitledEd = strings.ToLower(strings.TrimSpace(act.Edition))
	}

	refreshAfter := act.RefreshAfter
	if refreshAfter.IsZero() {
		refreshAfter = now.Add(12 * time.Hour)
	}
	kind := licenseActivationInstallKind()
	refreshState := &activation.RefreshState{
		InstanceID:   act.InstanceID,
		RefreshToken: act.RefreshToken,
		RefreshAfter: refreshAfter.UTC(),
		Edition:      entitledEd,
		State:        activation.StateActive,
		Install:      kind,
		ActivatedAt:  now,
		LastRefresh:  now,
	}

	// Persist ONLY license.key, channel-credential.tok, and activation-refresh.json (mode 0600, ZERO OAI- key).
	// Do not ring any path-unit doorbell yet: we write initial edition-switch.status before triggering a switch
	// so the root switcher cannot race with or get clobbered by status initialization, and we fire at most one trigger.
	s.reconcileMu.Lock()
	writeErr := func() error {
		if err := writeKeyFile(licenseDataDirPath(s.dataDir), []byte(strings.TrimSpace(act.License)+"\n"), 0o600, true, "installed license"); err != nil {
			return err
		}
		if err := writeKeyFile(filepath.Join(s.dataDir, activation.ChannelCredentialFile), []byte(strings.TrimSpace(act.PackageCredential.Password)+"\n"), 0o600, true, "channel credential"); err != nil {
			return err
		}
		return activation.WriteRefreshState(s.dataDir, refreshState)
	}()
	s.reconcileMu.Unlock()
	if writeErr != nil {
		return api.LicenseKeyActivationResult{}, writeErr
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

	switch kind {
	case installPackage, installWSL:
		if detectActivationPackageManager() != "" && isEditionSwitchPathEnabled() {
			// Ensure public/ exists as the unprivileged engine (never from root, SP-7),
			// write initial status BEFORE ringing the single edition-switch.request doorbell.
			_ = os.Mkdir(filepath.Join(s.dataDir, activation.PublicSubdir), 0o755)
			_ = activation.WriteEditionSwitchStatus(s.dataDir, activation.EditionSwitchStatus{
				Phase:     activation.SwitchPhaseChecking,
				Edition:   entitledEd,
				UpdatedAt: now,
				Message:   "Starting package switch to " + editionTitle(entitledEd) + "...",
			})
			if err := touchEditionSwitchRequest(s.dataDir, now); err == nil {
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
		return api.LicenseKeyActivationResult{
			Result:                 "activated",
			Message:                fmt.Sprintf("License activated for %s. Run the command below on the server to switch packages.", editionTitle(entitledEd)),
			Edition:                entitledEd,
			InstanceID:             act.InstanceID,
			Finished:               false,
			Switching:              false,
			EditionSwitchAvailable: false,
			Command:                "sudo olivares edition-switch",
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

	case installBinary, installContainer:
		if err := touchLicenseChangedNotify(s.dataDir); err != nil {
			return api.LicenseKeyActivationResult{}, err
		}
		if err := probeVolumeExec(s.dataDir); err != nil {
			cmdHint := "docker compose -f deploy/compose/docker-compose.yml pull && docker compose -f deploy/compose/docker-compose.yml up -d"
			if kind == installBinary {
				cmdHint = "olivares upgrade --edition business --yes"
			}
			return api.LicenseKeyActivationResult{
				Result:                 "activated",
				Message:                "License activated, but the data volume is mounted noexec so in-place binary switch cannot execute. Remount without noexec or switch container image.",
				Edition:                entitledEd,
				InstanceID:             act.InstanceID,
				Finished:               false,
				Switching:              false,
				EditionSwitchAvailable: false,
				ErrorCode:              errOTAVolumeNoexec.Error(),
				Command:                cmdHint,
				License:                &statusAfter,
			}, nil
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
// in-place graceful restart (`syscall.Exec` via selfRestart) for binary & standalone `docker run` (#S2-F4).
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
	if kind != installBinary && kind != installContainer {
		return
	}
	sw := activation.ReadEditionSwitchStatus(dataDir)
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
