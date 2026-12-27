// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/activationtest"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/license/editionswitch"
	"github.com/olivaresai/olivares/core/license/entitledrepo"
)

// skewChannel is a root file system holding the entitled DNF channel, as after the switch to the
// paid package, and the root switcher that the license.changed path unit runs over it.
type skewChannel struct {
	t       *testing.T
	root    string
	dataDir string
	now     func() time.Time
}

func newSkewChannel(t *testing.T, dataDir string, now func() time.Time) *skewChannel {
	t.Helper()
	c := &skewChannel{t: t, root: t.TempDir(), dataDir: dataDir, now: now}
	for _, p := range entitledrepo.ChannelPaths(entitledrepo.ManagerDNF) {
		f := filepath.Join(c.root, strings.TrimPrefix(p, "/"))
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("[olivares-entitled-stable]\nenabled=1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

// run is one pass of the root switcher at this server's clock.
func (c *skewChannel) run() activation.EditionSwitchStatus {
	pub := license.DevPrivateKey().Public().(ed25519.PublicKey)
	res, _ := editionswitch.Run(context.Background(), editionswitch.Config{
		DataDir: c.dataDir, RootFS: c.root, LockPath: filepath.Join(c.root, "switch.lock"),
		EtcTrustPath: filepath.Join(c.root, "etc/olivares/license-trust.json"), ServiceEnvPath: filepath.Join(c.root, "etc/olivares/license-service.env"),
		EUID: func() int { return 0 }, Now: c.now,
		Sleep: func(context.Context, time.Duration) error {
			c.t.Error("the switcher waited for a license a renewal installed")
			return nil
		},
		EmbeddedKeys:    func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} },
		DetectManager:   func() string { return entitledrepo.ManagerDNF },
		IsPaidInstalled: func(context.Context, string) (bool, error) { return true, nil },
	})
	return res.Status
}

// present says that every channel file is there and on.
func (c *skewChannel) present() bool {
	for _, p := range entitledrepo.ChannelPaths(entitledrepo.ManagerDNF) {
		if b, err := os.ReadFile(filepath.Join(c.root, strings.TrimPrefix(p, "/"))); err != nil || !strings.Contains(string(b), "enabled=1\n") {
			return false
		}
	}
	return true
}

// A server whose clock runs behind or ahead of the license service's, by a second to more than a
// day, renews its key activation for days without ever holding a license that is not valid at its
// clock once its first license took effect, and the root switcher that each renewal wakes never
// removes the entitled channel. The activation itself is made with the clock already off: a license
// that starts after this clock is held and the engine installs it at its start. While a renewal is
// held, `license status` and Settings › Edition say how far behind the clock is and when it takes
// effect. (Beyond a day off, the channel credential is past its end at this clock whenever the
// switcher looks: it keeps the channel and says so; the license and the edition hold.)
func TestAServerNeverLosesItsEditionToItsClock(t *testing.T) {
	origSleep := activationSleep
	t.Cleanup(func() { activationSleep = origSleep })
	origNow := activateNow
	t.Cleanup(func() { activateNow = origNow })
	activationSleep = func(_ context.Context, d time.Duration) error {
		activateNow = func() time.Time { return time.Now().Add(d) }
		return nil
	}
	var rows []time.Duration
	for _, d := range []time.Duration{time.Second, 2 * time.Second, 30 * time.Second, 4 * time.Minute, activation.ClockSkew, 6 * time.Minute, time.Hour, 7 * time.Hour, 25 * time.Hour} {
		rows = append(rows, d, -d)
	}
	rows = append(rows, 0)
	for _, behind := range rows {
		t.Run(fmt.Sprint(behind), func(t *testing.T) {
			activateNow = origNow
			// This server's clock (local) runs `behind` behind the service's (svc) from the start.
			base := time.Now().UTC().Truncate(time.Second)
			svc := &renewalLeaseClock{now: base.Add(behind)}
			local := &renewalLeaseClock{now: base}
			leaseStandIn(t, svc)
			dir := answersDataDir(t)
			out, err := runLicenseCmd(t, false, false, dir, answersKey)
			if err != nil && exitcode.From(err) != exitcode.Degraded {
				t.Fatalf("activate: %v\n%s", err, out)
			}
			advance := func(d time.Duration) { svc.Add(d); local.Add(d) }

			channel := newSkewChannel(t, dir, local.Now)
			loop := leaseLoop(dir, local)
			farOff := behind >= 24*time.Hour || behind <= -24*time.Hour
			rings := 0
			loop.refresher.OnTouchEvent = func(string) error {
				rings++
				st := channel.run()
				if st.Phase != activation.SwitchPhaseDone && (!farOff || st.ErrorCode != "channel_credential_invalid") {
					t.Errorf("at %s the switcher answered %+v", local.Now().Format(time.RFC3339), st)
				}
				return nil
			}
			renewals := 0
			loop.refresher.OnReload = func(context.Context) { renewals++ }

			tookEffect, saidHeld := false, false
			for elapsed := time.Duration(0); elapsed < 85*time.Hour; {
				wait := loop.pass(context.Background())
				_, valid := installedLease(t, dir, local.Now())
				if !channel.present() {
					t.Fatalf("after %v the entitled channel is gone", elapsed)
				}
				tookEffect = tookEffect || valid
				if tookEffect && !valid {
					t.Fatalf("after %v (clock %v behind) this server holds no license valid at its clock", elapsed, behind)
				}
				if tookEffect {
					if lic, err := readInstalledLicense(dir); err != nil || lic.Edition(lic.Status(local.Now())) != license.EditionBusiness {
						t.Fatalf("after %v this server does not run Business (%v)", elapsed, err)
					}
				}
				if behind > activation.ClockSkew && heldRenewals(dir) > 0 && !saidHeld {
					saidHeld = true
					report := keyActivationReport(dir)
					msg, _ := report["message"].(string)
					if report["renewal_takes_effect_at"] == nil || !strings.Contains(msg, "behind the license service's") || !strings.Contains(msg, "timedatectl set-ntp true") {
						t.Fatalf("license status says %v", report)
					}
					svc, _ := newDirLicenseService(t, dir)
					ls, err := svc.LicenseStatus(context.Background())
					if err != nil || !strings.Contains(ls.RenewalDiagnostic, "takes effect at") {
						t.Fatalf("Settings › Edition says %q (%v)", ls.RenewalDiagnostic, err)
					}
				}
				advance(wait)
				elapsed += wait
			}
			if !tookEffect {
				t.Fatal("the license never took effect")
			}
			if behind > activation.ClockSkew && !saidHeld {
				t.Fatal("no renewal was ever held for this clock")
			}
			minRenewals := 6
			if behind >= 24*time.Hour {
				minRenewals = 5 // the first license takes effect a day after the activation
			}
			if renewals < minRenewals || (!farOff && rings < 2) {
				t.Fatalf("in 85 hours: %d renewals, %d rings", renewals, rings)
			}
		})
	}
}

// After an outage longer than the lease, the license is expired here: Settings › Edition and
// server-info no longer show the paid term as its Expires date beside «Expired».
func TestAnExpiredKeyActivationShowsNoPaidTermAsItsExpiry(t *testing.T) {
	clock := &renewalLeaseClock{now: time.Now().UTC().Truncate(time.Second)}
	s := leaseStandIn(t, clock)
	dir := answersDataDir(t)
	if out, err := runLicenseCmd(t, false, false, dir, answersKey); err != nil {
		t.Fatalf("activate: %v\n%s", err, out)
	}
	s.Set(func(s *activationtest.Service) { s.Down = true })
	svc, holder := newDirLicenseService(t, dir)
	holder.clock = func() time.Time { return clock.Now().Add(80 * time.Hour) }
	st, err := svc.LicenseStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.Status != string(license.StatusExpired) || st.ExpiresAt != nil || st.PaidThrough != nil {
		t.Fatalf("status %s expires_at %v paid_through %v; want expired with no paid term shown", st.Status, st.ExpiresAt, st.PaidThrough)
	}
	if disp := svc.LicenseDisplay(); disp.ExpiresAt != nil || disp.PaidThrough != nil {
		t.Fatalf("server-info expires_at %v paid_through %v", disp.ExpiresAt, disp.PaidThrough)
	}
}
