// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/activationtest"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
)

// renewalLeaseClock is the time a renewal walk runs on: the stand-in signs with it and the refresher
// reads it, so days of renewals pass in a test.
type renewalLeaseClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *renewalLeaseClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *renewalLeaseClock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// leaseStandIn is the stand-in signing, as the license service does, a 72-hour lease renewed
// every 12 hours, on clock, reporting a paid term of 30 days.
func leaseStandIn(t *testing.T, clock *renewalLeaseClock) *activationtest.Service {
	t.Helper()
	s := answersStandIn(t)
	s.Set(func(s *activationtest.Service) {
		s.Now = clock.Now
		s.Term = 72 * time.Hour
		s.RefreshAfter = 12 * time.Hour
		s.PaidThrough = clock.Now().Add(30 * 24 * time.Hour)
	})
	return s
}

// leaseLoop is the engine's refresh loop on dataDir at clock, as a fresh start makes it.
func leaseLoop(dataDir string, clock *renewalLeaseClock) *activationRefreshLoop {
	r := newActivationRefresher(dataDir, nil)
	r.Now = clock.Now
	return &activationRefreshLoop{refresher: r}
}

// installedLease is the license in dataDir and whether it covers this server at now.
func installedLease(t *testing.T, dataDir string, now time.Time) (string, bool) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dataDir, licenseFileName))
	if err != nil {
		return "", false
	}
	lic, err := readInstalledLicense(dataDir)
	if err != nil {
		t.Fatalf("the installed license does not verify: %v", err)
	}
	return strings.TrimSpace(string(raw)), lic.Status(now) == license.StatusValid
}

// An activated server renews its license by itself, again and again past the first lease's end,
// across a restart; with the service out of reach it keeps the license until the lease's real
// end and says so, and it renews again once the service is back.
func TestAKeyActivationRenewsItselfPastItsLease(t *testing.T) {
	clock := &renewalLeaseClock{now: time.Now().UTC().Truncate(time.Second)}
	s := leaseStandIn(t, clock)
	dir := answersDataDir(t)
	if out, err := runLicenseCmd(t, false, false, dir, answersKey); err != nil {
		t.Fatalf("activate: %v\n%s", err, out)
	}
	start := clock.Now()
	firstLeaseEnd := start.Add(72 * time.Hour)
	lic, valid := installedLease(t, dir, start)
	if !valid {
		t.Fatal("the activated license is not valid")
	}

	ctx := context.Background()
	renewals := 0
	run := func(loop *activationRefreshLoop, until time.Time) *activationRefreshLoop {
		t.Helper()
		for clock.Now().Before(until) {
			wait := loop.pass(ctx)
			now, ok := installedLease(t, dir, clock.Now())
			if !ok {
				t.Fatalf("at %s (+%s) the license does not cover this server", clock.Now(), clock.Now().Sub(start))
			}
			if now != lic {
				renewals++
				lic = now
			}
			clock.Add(wait)
		}
		return loop
	}

	// Two days, then a restart, then three more: six days, twice the first lease.
	run(leaseLoop(dir, clock), start.Add(48*time.Hour))
	beforeRestart := renewals
	restarted := leaseLoop(dir, clock)
	_ = restarted.pass(ctx) // the first pass after a start asks the service, due or not
	if l, _ := installedLease(t, dir, clock.Now()); l == lic {
		t.Fatal("the first pass after a restart did not renew")
	}
	lic, _ = installedLease(t, dir, clock.Now())
	renewals++
	run(restarted, start.Add(6*24*time.Hour))
	if clock.Now().Before(firstLeaseEnd.Add(72*time.Hour)) || renewals < 10 || beforeRestart < 3 {
		t.Fatalf("renewals = %d (%d before the restart) by %s: want a renewal every 12 hours", renewals, beforeRestart, clock.Now().Sub(start))
	}

	// The service goes out of reach right after a renewal: the license stays until its lease ends.
	loop := leaseLoop(dir, clock)
	_ = loop.pass(ctx)
	lastRenewal := clock.Now()
	lic, _ = installedLease(t, dir, lastRenewal)
	s.Set(func(s *activationtest.Service) { s.Down = true })
	// The lease of the license in place: signed at the service's clock, to the second.
	installed, err := readInstalledLicense(dir)
	if err != nil {
		t.Fatal(err)
	}
	leaseEnd := installed.Term()
	if leaseEnd.Before(lastRenewal.Add(71 * time.Hour)) {
		t.Fatalf("the license in place ends %s, more than an hour before 72 hours after %s", leaseEnd, lastRenewal)
	}
	for clock.Now().Before(leaseEnd.Add(-time.Hour)) {
		clock.Add(loop.pass(ctx))
		got, valid := installedLease(t, dir, clock.Now())
		if got != lic {
			t.Fatal("the license changed while the service was out of reach")
		}
		if !valid && clock.Now().Before(leaseEnd) {
			t.Fatalf("the license stopped covering this server at %s, before its lease's end %s", clock.Now(), leaseEnd)
		}
	}
	report := keyActivationReport(dir)
	msg, _ := report["message"].(string)
	if report["refresh_failing"] != true || report["last_error"] != "unreachable" || !strings.Contains(msg, "keeps its license") {
		t.Fatalf("while the service is out of reach, license status says %v", report)
	}
	if lease, _ := report["lease_until"].(time.Time); !lease.Equal(leaseEnd) {
		t.Fatalf("license status lease_until = %v, want the lease's real end %s", report["lease_until"], leaseEnd)
	}
	clock.Add(2 * time.Hour) // past the lease's end: the edition stops, the license file stays
	if _, valid := installedLease(t, dir, clock.Now()); valid {
		t.Fatal("the license still covers this server past its lease's end")
	}

	// The service is back: the next pass (at most an hour later) renews.
	s.Set(func(s *activationtest.Service) { s.Down = false })
	clock.Add(loop.pass(ctx))
	clock.Add(loop.pass(ctx))
	if _, valid := installedLease(t, dir, clock.Now()); !valid {
		t.Fatal("the server did not renew once the service was back")
	}
	if report := keyActivationReport(dir); report["refresh_failing"] != nil {
		t.Fatalf("after the recovery license status still says the renewal fails: %v", report)
	}
}

// transferAway moves the license to a server elsewhere, as `activate --transfer` there does.
func transferAway(t *testing.T) {
	t.Helper()
	body := `{"key":"` + answersKey + `","fingerprint":"` + strings.Repeat("c", 64) + `","transfer":true}`
	resp, err := http.Post(os.Getenv(activation.EnvBaseURL)+"/connect/v2/activate", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("transfer from another server = %d", resp.StatusCode)
	}
}

// The servers of a high availability deployment keep one data directory and one license in it. The
// first to pass once a renewal is due renews it for all: every other one serves the renewed license
// too, past the end of the lease it read before, and leaves the paid edition with it.
func TestServersOnOneDataDirectoryServeTheLicenseAnyOfThemRenews(t *testing.T) {
	clock := &renewalLeaseClock{now: time.Now().UTC().Truncate(time.Second)}
	leaseStandIn(t, clock)
	dir := answersDataDir(t)
	if out, err := runLicenseCmd(t, false, false, dir, answersKey); err != nil {
		t.Fatalf("activate: %v\n%s", err, out)
	}
	ctx := context.Background()
	// live is the license a server read last, as its license service keeps it.
	type server struct {
		name string
		loop *activationRefreshLoop
		live *license.Verified
	}
	start := func(name string) *server {
		s := &server{name: name, loop: leaseLoop(dir, clock)}
		s.loop.refresher.OnReload = func(context.Context) {
			s.live = nil
			if lic, err := readInstalledLicense(dir); err == nil {
				s.live = &lic
			}
		}
		s.loop.refresher.OnReload(ctx)
		return s
	}
	// The first one passes first every hour, so every renewal after both have started is its own.
	servers := []*server{start("first"), start("second")}
	for hour := 1; hour <= 6*24; hour++ {
		clock.Add(time.Hour)
		for _, s := range servers {
			_ = s.loop.pass(ctx)
			if s.live == nil || s.live.Status(clock.Now()) != license.StatusValid {
				t.Fatalf("%d hours on, the %s server serves no valid license while the data directory holds one", hour, s.name)
			}
		}
	}

	transferAway(t)
	for hour := 1; hour <= 13; hour++ {
		clock.Add(time.Hour)
		for _, s := range servers {
			_ = s.loop.pass(ctx)
		}
	}
	for _, s := range servers {
		if s.live != nil {
			t.Errorf("the license moved to another server 13 hours ago and the %s server still serves it", s.name)
		}
	}
}

// After `activate --transfer` to another server, the server the license left leaves the paid
// edition at its next start, or at its next due renewal while it keeps running; a service out of
// reach at start, or an answer that is not a final refusal, keeps the license.
func TestTheServerALicenseLeftLeavesThePaidEdition(t *testing.T) {
	setup := func(t *testing.T) (*activationtest.Service, *renewalLeaseClock, string) {
		t.Helper()
		clock := &renewalLeaseClock{now: time.Now().UTC().Truncate(time.Second)}
		s := leaseStandIn(t, clock)
		dir := answersDataDir(t)
		if out, err := runLicenseCmd(t, false, false, dir, answersKey); err != nil {
			t.Fatalf("activate: %v\n%s", err, out)
		}
		return s, clock, dir
	}
	ctx := context.Background()

	t.Run("at its next start, an hour later", func(t *testing.T) {
		_, clock, dir := setup(t)
		transferAway(t)
		clock.Add(time.Hour) // not due: the old loop would wait 11 more hours
		_ = leaseLoop(dir, clock).pass(ctx)
		if _, err := os.Stat(filepath.Join(dir, licenseFileName)); !os.IsNotExist(err) {
			t.Fatalf("the license is still installed after a start that asked the service (%v)", err)
		}
		if r := keyActivationReport(dir); r["state"] != "stopped" || r["reason"] != "instance_deactivated" {
			t.Fatalf("license status = %v", r)
		}
	})

	t.Run("while it keeps running, at its next due renewal", func(t *testing.T) {
		_, clock, dir := setup(t)
		loop := leaseLoop(dir, clock)
		clock.Add(loop.pass(ctx)) // the start's own pass: renewed
		transferAway(t)
		for i := 0; i < 13; i++ {
			clock.Add(loop.pass(ctx))
		}
		if _, err := os.Stat(filepath.Join(dir, licenseFileName)); !os.IsNotExist(err) {
			t.Fatalf("12 hours after the transfer the license is still installed (%v)", err)
		}
	})

	t.Run("a service out of reach at start keeps the license, and is asked again", func(t *testing.T) {
		s, clock, dir := setup(t)
		transferAway(t)
		s.Set(func(s *activationtest.Service) { s.Down = true })
		loop := leaseLoop(dir, clock)
		clock.Add(loop.pass(ctx))
		if _, valid := installedLease(t, dir, clock.Now()); !valid {
			t.Fatal("an unreachable service at start ended the license")
		}
		s.Set(func(s *activationtest.Service) { s.Down = false })
		clock.Add(loop.pass(ctx)) // a minute later, not due: still asked, since nothing answered yet
		if _, err := os.Stat(filepath.Join(dir, licenseFileName)); !os.IsNotExist(err) {
			t.Fatal("the retry after an unreachable start did not ask the service")
		}
	})

	t.Run("an answer that is not a final refusal at start keeps the license", func(t *testing.T) {
		s, clock, dir := setup(t)
		s.Set(func(s *activationtest.Service) {
			s.Answers = map[string]activationtest.Answer{"/connect/v2/refresh": {Status: 403, ContentType: "application/json", Body: `{"error":"forbidden"}`}}
		})
		clock.Add(time.Hour)
		_ = leaseLoop(dir, clock).pass(ctx)
		if _, valid := installedLease(t, dir, clock.Now()); !valid {
			t.Fatal("an unclassified 403 at start ended the license")
		}
	})
}

// A server activated with a key says that the license service renews its license and, as its
// expiry, the paid term the service reported, never the lease's end; with no term reported it
// gives no expiry at all.
func TestAKeyActivationSaysTheServiceRenewsItAndTheTermItPaid(t *testing.T) {
	for _, reported := range []bool{true, false} {
		clock := &renewalLeaseClock{now: time.Now().UTC().Truncate(time.Second)}
		s := leaseStandIn(t, clock)
		paid := s.PaidThrough
		if !reported {
			s.Set(func(s *activationtest.Service) { s.PaidThrough = time.Time{} })
		}
		dir := answersDataDir(t)
		origKind := licenseActivationInstallKind
		t.Cleanup(func() { licenseActivationInstallKind = origKind })
		licenseActivationInstallKind = func() string { return installUnknown }
		holder := newLicenseHolder(license.DefaultPublicKey(), licenseSource{Kind: licenseSourceNone}, time.Now, discardLogger())
		svc := newLicenseService(holder, nil, dir, "", osGetenv, thisEdition.name, discardLogger())
		res, err := svc.ActivateLicenseKey(context.Background(), answersKey, false)
		if err != nil || res.Result != "activated" {
			t.Fatalf("activate = %+v, %v", res, err)
		}
		st, err := svc.LicenseStatus(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		info := svc.LicenseDisplay()
		if st.RenewedBy != license.RenewedByService || info.RenewedBy != license.RenewedByService || !strings.Contains(st.RenewalNote, "renews this license itself") {
			t.Fatalf("reported %v: renewed_by = %q (server-info %q), note %q; want service", reported, st.RenewedBy, info.RenewedBy, st.RenewalNote)
		}
		if reported {
			if st.ExpiresAt == nil || !st.ExpiresAt.Equal(paid) || st.PaidThrough == nil || !st.PaidThrough.Equal(paid) ||
				info.ExpiresAt == nil || !info.ExpiresAt.Equal(paid) {
				t.Fatalf("expires_at = %v, paid_through = %v (server-info %v), want the paid term %s", st.ExpiresAt, st.PaidThrough, info.ExpiresAt, paid)
			}
		} else if st.ExpiresAt != nil || st.PaidThrough != nil || info.ExpiresAt != nil || info.PaidThrough != nil {
			t.Fatalf("with no term reported: expires_at = %v, paid_through = %v (server-info %v, %v); the lease's end is not an expiry",
				st.ExpiresAt, st.PaidThrough, info.ExpiresAt, info.PaidThrough)
		}
		// "unfinished" on the Community build, whose package switch is still to run.
		if ka := st.KeyActivation; ka == nil || (ka.State != "active" && ka.State != "unfinished") || ka.NextRefresh == nil {
			t.Fatalf("key_activation = %+v, want running with its next refresh", st.KeyActivation)
		}
		doc := licenseStatusDoc(t, dir)
		ka, _ := doc["key_activation"].(map[string]any)
		if doc["renewed_by"] != license.RenewedByService || ka["renewed_by"] != license.RenewedByService || ka["lease_until"] == nil {
			t.Fatalf("license status = %v", doc)
		}
		if p, _ := ka["paid_through"].(string); reported != !strings.HasPrefix(p, "unknown") {
			t.Fatalf("reported %v: license status paid_through = %v", reported, ka["paid_through"])
		}
	}
}

// A server whose activation the service ended, or that released it, asks the root switch to remove the package channel
// files while they are on the host: at each pass until they are gone, and never while it holds a license.
func TestAnEndedActivationAsksForItsPackageChannelToBeRemoved(t *testing.T) {
	channel := filepath.Join(t.TempDir(), "olivares-entitled.sources")
	prevPaths, prevPM := entitledChannelPaths, detectPackageManager
	t.Cleanup(func() { entitledChannelPaths, detectPackageManager = prevPaths, prevPM })
	detectPackageManager = func() string { return pkgManagerApt }
	entitledChannelPaths = func(manager string) []string {
		if manager != pkgManagerApt {
			t.Errorf("package manager %q, want %q", manager, pkgManagerApt)
		}
		return []string{channel}
	}
	for _, how := range []string{"refused", "released"} {
		t.Run(how, func(t *testing.T) {
			if err := os.WriteFile(channel, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			if how == "refused" {
				if err := activation.Update(dir, func(tx *activation.Tx) error {
					return tx.WriteState(&activation.RefreshState{State: activation.StateRefused, Reason: "license_inactive", InstanceID: "inst_0123456789abcdef01234567"})
				}); err != nil {
					t.Fatal(err)
				}
			}
			pass := func() bool {
				t.Helper()
				if err := os.RemoveAll(filepath.Join(dir, activation.PublicSubdir)); err != nil {
					t.Fatal(err)
				}
				_ = leaseLoop(dir, &renewalLeaseClock{now: time.Now().UTC()}).pass(context.Background())
				_, err := os.Stat(filepath.Join(dir, activation.PublicSubdir, activation.LicenseChangedFile))
				return err == nil
			}
			for i := range 2 {
				if !pass() {
					t.Fatalf("pass %d: the package channel is still on the host and the root switch was not asked to remove it", i+1)
				}
			}
			if err := activation.WriteEditionSwitchStatus(dir, activation.EditionSwitchStatus{Phase: activation.SwitchPhaseIdle}); err != nil {
				t.Fatal(err)
			}
			rung := filepath.Join(dir, activation.PublicSubdir, activation.LicenseChangedFile)
			if err := os.Remove(rung); err != nil { // the last pass left it
				t.Fatal(err)
			}
			_ = leaseLoop(dir, &renewalLeaseClock{now: time.Now().UTC()}).pass(context.Background())
			if _, err := os.Stat(rung); err == nil {
				t.Fatal("rung although the root switch turned the channel off, which leaves its file there")
			}
			// Another server on this data directory may have written that status: this one asks its own switch, once.
			shared := leaseLoop(dir, &renewalLeaseClock{now: time.Now().UTC()})
			shared.refresher.Shared = true
			_ = shared.pass(context.Background())
			if err := os.Remove(rung); err != nil {
				t.Fatalf("not rung on a data directory that another server's switch may have written to: %v", err)
			}
			_ = shared.pass(context.Background())
			if _, err := os.Stat(rung); err == nil {
				t.Fatal("rung at each pass of a server that already asked its own switch")
			}
			if err := os.WriteFile(filepath.Join(dir, licenseFileName), []byte("a license installed by hand"), 0o600); err != nil {
				t.Fatal(err)
			}
			if pass() {
				t.Fatal("rung on a server that holds a license")
			}
			if err := os.Remove(filepath.Join(dir, licenseFileName)); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(channel); err != nil {
				t.Fatal(err)
			}
			if pass() {
				t.Fatal("rung with no package channel on the host")
			}
		})
	}
}
