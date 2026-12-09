// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/ed25519"
	"log/slog"
	"time"

	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
)

// activationRefreshTick is the periodic cadence of the unified engine refresh loop
// (STAGE2-SPEC §5.4 #4, B4). It checks once at startup and every hour whether
// `<dataDir>/activation-refresh.json` is due (`now >= refresh_after` or < 24h left
// on the local 72h CredentialV3 lease). Replaces the legacy root systemd timer across
// all deployment forms (deb/rpm, binary, Docker, Appliance, WSL).
const activationRefreshTick = time.Hour

// watchActivationRefresh runs the unified Stage 2 background license refresh loop
// inside `olivares serve` until ctx is canceled. It is OFF the shutdown path and
// never stops serving on transient errors.
func watchActivationRefresh(ctx context.Context, eng *engine, log *slog.Logger) {
	if eng == nil || eng.dataDir == "" || eng.licenseService == nil {
		return
	}
	finalizeBinaryOTASwitchStatus(eng.dataDir, thisEdition.name)
	refresher := &activation.Refresher{
		DataDir: eng.dataDir,
		Client: func() (activation.RefreshClient, error) {
			base, err := activation.BaseURL(osGetenv)
			if err != nil {
				return nil, err
			}
			return activation.NewClient(base, version), nil
		},
		Fingerprint: func() (string, error) {
			return activation.Fingerprint(func() (string, error) { return instanceFingerprintFile(eng.dataDir) })
		},
		TrustedKeys: func() []ed25519.PublicKey {
			return stage2VerificationKeys(eng.dataDir)
		},
		OnReload: func(rctx context.Context) {
			eng.licenseService.Reconcile(rctx)
		},
		OnTouchEvent: func(dir string) error {
			return notifyLicenseChanged(dir)
		},
	}

	failures := 0
	runPass := func() time.Duration {
		passCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		res, err := refresher.RefreshOnce(passCtx, false, failures)
		switch res.Outcome {
		case activation.RefreshOutcomeRenewed:
			failures = 0
			if log != nil {
				log.Info("license activation refreshed", "next_wait", activationRefreshTick.String())
			}
			return activationRefreshTick
		case activation.RefreshOutcomeRefused:
			failures = 0
			if log != nil {
				log.Warn("license activation refused by license service; paid capabilities stopped (stored data remains readable)",
					"reason", res.Reason)
			}
			return activationRefreshTick
		case activation.RefreshOutcomeUnreachable:
			failures++
			wait := res.NextWait
			if wait <= 0 {
				wait = activationRefreshTick
			}
			if log != nil {
				log.Warn("license activation refresh unreachable; keeping valid local lease",
					"failures", failures, "retry_in", wait.String(), "err", err)
			}
			return wait
		default:
			failures = 0
			return activationRefreshTick
		}
	}

	// Startup pass (short delay so boot completes cleanly before any outbound call).
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			next := runPass()
			timer.Reset(next)
		}
	}
}

// stage2VerificationKeys returns the compiled-in release key plus any explicit trust
// keyring configured for the deployment (dev/staging/sandbox test runs).
func stage2VerificationKeys(dataDir string) []ed25519.PublicKey {
	var keys []ed25519.PublicKey
	if k := license.DefaultPublicKey(); len(k) == ed25519.PublicKeySize {
		keys = append(keys, k)
	}
	if kr, err := licenseKeyringForDataDir(dataDir); err == nil {
		for _, entry := range kr.Keys() {
			if entry.State == license.KeyStateCurrent && len(entry.PublicKey) == ed25519.PublicKeySize {
				keys = append(keys, entry.PublicKey)
			}
		}
	}
	return keys
}
