// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"log/slog"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/license/entitledrepo"
	"github.com/olivaresai/olivares/core/store"
)

// activationRefreshTick is the periodic cadence of the unified engine refresh loop.
// Every hour it checks whether `<dataDir>/activation-refresh.json` is due (`now >= refresh_after`
// or < 24h left on the local 72h CredentialV3 lease). Replaces the legacy root systemd timer across
// all deployment forms (deb/rpm, binary, Docker, Appliance, WSL).
const activationRefreshTick = time.Hour

// activationRefreshJitter spreads the passes of servers that started together (a fleet restarted
// at once, a host rebooted with its containers) so they do not reach the license service at once:
// the first pass waits 5 s plus up to this much, the hourly pass an hour give or take half of it.
var activationRefreshJitter = 10 * time.Minute

func jitter(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	n, err := rand.Int(rand.Reader, big.NewInt(int64(d)))
	if err != nil {
		return 0
	}
	return time.Duration(n.Int64())
}

// tick is the wait before the next hourly pass.
func tick() time.Duration {
	return activationRefreshTick - activationRefreshJitter/2 + jitter(activationRefreshJitter)
}

// activationRefreshLoop is the state of the engine's refresh loop between passes.
type activationRefreshLoop struct {
	refresher *activation.Refresher
	log       *slog.Logger
	failures  int
	// answered is set once the license service answered a renewal since this engine started.
	// Until then every pass asks the service whether this server still holds its lease, due or
	// not: the license may have moved to another server (activate --transfer) or ended while
	// this server was stopped, and the guide promises a renewal at each start.
	answered bool
	// others: the last pass left the renewal to the server the license was activated on.
	others bool
	// rang: this server asked its own root switch about the package channel of the ended activation.
	rang bool
}

// otherServerStep is what makes the license of several servers independent of the one it was activated on.
const otherServerStep = "so that any server on this data directory renews the license, give them all the same identity file (OLIVARES_INSTANCE_ID_FILE) and run `sudo olivares activate --transfer` once; if that server is gone for good, run it on this one before the license ends"

// pass runs one refresh and returns the wait before the next: never past the start of a renewal
// held for this server's clock, which the pass at that moment installs.
//
// A refresh that changed nothing here still reads the license again: the servers of a high
// availability deployment keep one data directory, any of them renews, installs or removes the
// license there, and nothing tells the others.
func (l *activationRefreshLoop) pass(ctx context.Context) time.Duration {
	passCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	res, err := l.refresher.RefreshOnce(passCtx, !l.answered, l.failures)
	reloaded := res.Outcome == activation.RefreshOutcomeRenewed || res.Outcome == activation.RefreshOutcomeRefused
	if !reloaded && l.refresher.OnReload != nil {
		l.refresher.OnReload(passCtx)
	}
	wait := l.after(res, err)
	if res.HoldStarts > 0 && res.HoldStarts < wait {
		wait = res.HoldStarts
	}
	return wait
}

func (l *activationRefreshLoop) after(res activation.RefreshResult, err error) time.Duration {
	log := l.log
	others := res.Reason == activation.OtherServer
	if others && !l.others && log != nil {
		log.Warn("license: it was activated on another server, which renews it for every server on this data directory while it runs; this server does not renew it",
			"next_step", otherServerStep)
	}
	l.others = others
	switch res.Outcome {
	case activation.RefreshOutcomeRenewed:
		l.failures, l.answered, l.rang = 0, true, false
		wait := tick()
		if log != nil {
			log.Info("license activation refreshed", "next_wait", wait.Round(time.Second).String())
		}
		return wait
	case activation.RefreshOutcomePending:
		l.failures, l.answered = 0, true
		if log != nil {
			log.Info("license renewed; this server's clock is behind the license service's, so the renewed license takes effect when this clock reaches its start, and the license in place keeps running until then",
				"takes_effect_in", res.NextWait.Round(time.Second).String())
		}
		return tick()
	case activation.RefreshOutcomeRefused:
		l.failures, l.answered = 0, true
		if log != nil {
			log.Warn("license activation ended: the license service refused the renewal; paid capabilities stopped (stored data remains readable)",
				"reason", res.Reason, "next_step", activation.RefusalNextStep(res.Reason))
		}
		return tick()
	case activation.RefreshOutcomeUnreachable:
		l.failures++
		wait := res.NextWait
		if wait <= 0 {
			wait = activationRefreshTick
		}
		if log != nil {
			log.Warn("license renewal did not complete; this server keeps its license and channel credential until its lease ends, and retries",
				"reason", res.Reason, "failures", l.failures, "retry_in", wait.String(), "err", err)
		}
		return wait
	default:
		l.failures = 0
		switch res.Reason {
		case "asked_recently":
			// The service answered moments before this start: ask it once that answer is old enough.
			return res.NextWait + jitter(time.Minute)
		case "activation_in_progress":
			// An activation of this server held the request lock: pass again once it is stored.
			wait := res.NextWait + jitter(time.Minute)
			if log != nil {
				log.Info("license renewal deferred: another activation or renewal of this server's license is in progress; retrying shortly",
					"retry_in", wait.Round(time.Second).String())
			}
			return wait
		case "not_due", activation.OtherServer:
			l.rang = false
		default:
			// Nothing to renew (no activation, or one the service ended): nothing to ask at start.
			l.answered = true
			if err := ringEndedActivation(l.refresher.DataDir, l.refresher.Shared && !l.rang); err != nil && log != nil {
				log.Warn("license: the package channel of an ended activation is still configured on this host", "err", err)
			}
			l.rang = true
		}
		return tick()
	}
}

// watchActivationRefresh runs the unified background license refresh loop
// inside `olivares serve` until ctx is canceled. It is OFF the shutdown path and
// never stops serving on transient errors.
func watchActivationRefresh(ctx context.Context, eng *engine, log *slog.Logger) {
	if eng == nil || eng.dataDir == "" || eng.licenseService == nil {
		return
	}
	finalizeBinaryOTASwitchStatus(eng.dataDir, thisEdition.name)
	loop := &activationRefreshLoop{refresher: newActivationRefresher(eng.dataDir, eng.licenseService.Reconcile), log: log}
	// Only servers that lead in turn on one database can keep one data directory.
	_, loop.refresher.Shared = eng.store.Leader().(store.LeadershipWatcher)

	// A server that takes over serves the license its data directory holds now, not the one it last read.
	leads, stop := leadershipChanges(eng.store.Leader())
	defer stop()

	// Startup pass (short delay so boot completes cleanly before any outbound call, spread over a
	// minute so servers that start together do not ask at once).
	timer := time.NewTimer(5*time.Second + jitter(time.Minute))
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			timer.Reset(loop.pass(ctx))
		case <-leads:
			if eng.store.Leader().Active() {
				eng.licenseService.Reconcile(ctx)
			}
		case <-activationRefreshWake:
			// Another writer stored the activation (`olivares activate`, then its reload; Settings ›
			// Edition): pass now, so a renewal it held is installed at its start, not an hour later.
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(loop.pass(ctx))
		}
	}
}

// ringEndedActivation rings license.changed while the package channel of an ended activation is still on, so the root
// switch turns it off or removes it: the credential in it is refused, and it makes every apt or zypper refresh of the
// host fail. The end itself rings too, but the units of 1.0.2 to 1.0.5 could miss that, and no renewal follows it. A
// channel that is off keeps its file, which this account may not be allowed to read: the switch says that it did its
// work with an idle status. That status may be another server's when several keep one data directory, and says nothing
// of the channel on this host: with others, this server's switch is asked all the same. A license file installed by
// hand keeps its channel: only a server without one is asked.
func ringEndedActivation(dataDir string, others bool) error {
	if _, err := os.Lstat(filepath.Join(dataDir, activation.LicenseFile)); !os.IsNotExist(err) {
		return nil
	}
	if st := activation.ReadEditionSwitchStatus(dataDir); !others && st != nil && st.Phase == activation.SwitchPhaseIdle {
		return nil
	}
	for _, path := range entitledChannelPaths(detectActivationPackageManager()) {
		if _, err := os.Lstat(path); err == nil {
			return touchLicenseChangedNotify(dataDir)
		}
	}
	return nil
}

// entitledChannelPaths are the package channel files of a package manager. Tests replace it.
var entitledChannelPaths = entitledrepo.ChannelPaths

// activationRefreshWake wakes the engine's refresh loop (wakeActivationRefresh).
var activationRefreshWake = make(chan struct{}, 1)

// wakeActivationRefresh asks the engine's refresh loop for a pass now; it never waits.
func wakeActivationRefresh() {
	select {
	case activationRefreshWake <- struct{}{}:
	default:
	}
}

// newActivationRefresher is the refresher of the key activation kept in dataDir: the service named by
// $OLIVARES_LICENSE_SERVICE, this server's fingerprint and license keys; reload applies a changed license.
func newActivationRefresher(dataDir string, reload func(context.Context)) *activation.Refresher {
	return &activation.Refresher{
		DataDir: dataDir,
		Client: func() (activation.RefreshClient, error) {
			base, err := activation.BaseURL(osGetenv)
			if err != nil {
				return nil, err
			}
			return activation.NewClient(base, version), nil
		},
		Fingerprint: func() (string, error) {
			fp, others, err := licenseIdentity(dataDir)
			if err == nil && others {
				err = activation.ErrOtherServer
			}
			return fp, err
		},
		TrustedKeys: func() []ed25519.PublicKey {
			return stage2VerificationKeys(dataDir)
		},
		OnReload: reload,
		OnTouchEvent: func(dir string) error {
			return notifyLicenseChanged(dir)
		},
		Key: activationKeyFromFile,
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

// activationKeyFromFile is the activation key OLIVARES_ACTIVATION_KEY_FILE holds, or "": a server
// given its key renews with it (activation.Refresher.Key).
func activationKeyFromFile() string {
	path := strings.TrimSpace(osGetenv(envActivationKeyFile))
	if path == "" {
		return ""
	}
	raw, err := readMountedSecret(path, 4<<10)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}
