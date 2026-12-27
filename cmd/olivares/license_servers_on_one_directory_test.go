// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/activationtest"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
)

// The servers of a high availability deployment run on several machines and keep one data directory,
// with one license in it. The license service knows a machine by its machine id: it renews an
// activation for the one it was made on, and refuses every other as final.

const firstMachine, secondMachine = 0xa1, 0xb2

// onMachine makes this process run on the machine with the given id, until the next call or the end of
// the test, and returns the fingerprint the license service knows that machine by.
func onMachine(t *testing.T, id byte) string {
	t.Helper()
	raw := bytes.Repeat([]byte{id}, 16)
	path := filepath.Join(t.TempDir(), "machine-id")
	if err := os.WriteFile(path, []byte(hex.EncodeToString(raw)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(activation.SetTestMachineIDFiles([]string{path}))
	return activation.FingerprintOf(raw)
}

// oneIdentity gives every machine the same identity file from here on, and returns that identity.
func oneIdentity(t *testing.T) string {
	t.Helper()
	id := strings.Repeat("5e", 32)
	path := filepath.Join(t.TempDir(), "instance-id")
	if err := os.WriteFile(path, []byte(id+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(envInstanceIDFile, path)
	return id
}

// renewalsAs counts the renewals that the server the license service knows as fingerprint asked for.
func renewalsAs(s *activationtest.Service, fingerprint string) int {
	n := 0
	s.Set(func(s *activationtest.Service) {
		for _, r := range s.Requests {
			if r.Path == refreshRoute && r.Body["fingerprint"] == fingerprint {
				n++
			}
		}
	})
	return n
}

// activatedOnTheFirst is a data directory whose license was activated on the first machine.
func activatedOnTheFirst(t *testing.T) string {
	t.Helper()
	dir := answersDataDir(t)
	onMachine(t, firstMachine)
	if out, err := runLicenseCmd(t, false, false, dir, answersKey); err != nil {
		t.Fatalf("activate on the first machine: %v\n%s", err, out)
	}
	return dir
}

// askShared is one renewal pass of a server that shares dir, at a time the service is asked.
func askShared(dir string) (activation.RefreshResult, error) {
	r := askingRefresher(dir)
	r.Shared = true
	return r.RefreshOnce(context.Background(), true, 0)
}

func TestAServerLeavesTheRenewalToTheOneTheLicenseWasActivatedOn(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T) (*activationtest.Service, *renewalLeaseClock, string, *activationRefreshLoop) {
		t.Helper()
		clock := &renewalLeaseClock{now: time.Now().UTC().Truncate(time.Second)}
		s := leaseStandIn(t, clock)
		dir := activatedOnTheFirst(t)
		second := leaseLoop(dir, clock)
		second.refresher.Shared = true
		return s, clock, dir, second
	}
	// hours passes on the second machine once an hour, up to the given hour after the activation.
	hours := func(t *testing.T, clock *renewalLeaseClock, start time.Time, until int, loop *activationRefreshLoop, dir string) {
		t.Helper()
		onMachine(t, secondMachine)
		for clock.Now().Before(start.Add(time.Duration(until) * time.Hour)) {
			clock.Add(time.Hour)
			_ = loop.pass(ctx)
			if _, valid := installedLease(t, dir, clock.Now()); !valid {
				t.Fatalf("%s after the activation the data directory holds no valid license: the second server ended it", clock.Now().Sub(start))
			}
		}
	}

	t.Run("and says what to do when that server is gone", func(t *testing.T) {
		s, clock, dir, second := setup(t)
		start := clock.Now()
		// The renewal is due 12 hours after the activation, give or take a tenth.
		hours(t, clock, start, 12, second, dir)
		if r := keyActivationReport(dir); r["refresh_failing"] != nil {
			t.Fatalf("before the renewal is missed license status already says that it fails: %v", r)
		}
		hours(t, clock, start, 16, second, dir)
		lic, err := readInstalledLicense(dir)
		if err != nil {
			t.Fatal(err)
		}
		r := keyActivationReport(dir)
		msg, _ := r["message"].(string)
		if r["state"] != "active" || r["last_error"] != "other_server" ||
			!strings.Contains(msg, "activated on another server") || !strings.Contains(msg, "sudo olivares activate --transfer") ||
			!strings.Contains(msg, "it ends at "+lic.Term().UTC().Format(time.RFC3339)) {
			t.Fatalf("hours after the missed renewal license status says %v", r)
		}
		if n := renewalsAs(s, onMachine(t, secondMachine)); n != 0 {
			t.Fatalf("the second server asked the license service %d times for a license of the first", n)
		}

		// The first one comes back: it renews the license for both.
		onMachine(t, firstMachine)
		_ = leaseLoop(dir, clock).pass(ctx)
		if r := keyActivationReport(dir); r["refresh_failing"] != nil {
			t.Fatalf("after the first server renewed license status still says %v", r)
		}
		hours(t, clock, start, 16+72-4, second, dir)
	})

	t.Run("and keeps what that server said last for a day", func(t *testing.T) {
		s, clock, dir, second := setup(t)
		start := clock.Now()
		clock.Add(14 * time.Hour)
		s.Set(func(s *activationtest.Service) { s.Down = true })
		_ = leaseLoop(dir, clock).pass(ctx) // the first server's last pass before it is gone
		s.Set(func(s *activationtest.Service) { s.Down = false })
		hours(t, clock, start, 34, second, dir)
		if r := keyActivationReport(dir); r["last_error"] != "unreachable" {
			t.Fatalf("less than a day after the missed renewal license status says %v, want what the first server met", r)
		}
		hours(t, clock, start, 38, second, dir)
		if r := keyActivationReport(dir); r["last_error"] != "other_server" {
			t.Fatalf("more than a day after the missed renewal license status says %v", r)
		}
	})
}

// The state that Olivares AI 1.0.5 or earlier stored does not name the server. A second server that
// asks before the first has renewed is refused, and the license stays.
func TestAnActivationThatNamesNoServerOutlivesAnotherServersRenewal(t *testing.T) {
	s := answersStandIn(t)
	dir := activatedOnTheFirst(t)
	path := filepath.Join(dir, activation.RefreshStateFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	state := map[string]any{}
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}
	delete(state, "server")
	if raw, err = json.Marshal(state); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	second := onMachine(t, secondMachine)
	if res, err := askShared(dir); err != nil || res.Outcome != activation.RefreshOutcomeSkipped || res.Reason != "other_server" {
		t.Fatalf("the second server's renewal = %+v, %v; want it left to the first", res, err)
	}
	if n := renewalsAs(s, second); n != 1 {
		t.Fatalf("the second server asked %d times, want once: nothing told it whose the license is", n)
	}
	requireAllFiles(t, dir, true)

	onMachine(t, firstMachine)
	if res, err := askShared(dir); err != nil || res.Outcome != activation.RefreshOutcomeRenewed {
		t.Fatalf("the first server's renewal = %+v, %v; want renewed", res, err)
	}
	onMachine(t, secondMachine)
	if res, err := askShared(dir); err != nil || res.Reason != "other_server" || renewalsAs(s, second) != 1 {
		t.Fatalf("once the first server had renewed, the second asked again: %+v, %v", res, err)
	}
	requireAllFiles(t, dir, true)
}

// `olivares activate` on the second server without --transfer is refused and ends nothing; with it, the
// license is the second server's, and the first leaves it to that one.
func TestActivatingOnTheSecondServerMovesTheLicenseOnlyWhenAsked(t *testing.T) {
	for _, p := range []struct {
		name     string
		activate func(t *testing.T, dir string, transfer bool)
	}{
		{"olivares activate", func(t *testing.T, dir string, transfer bool) {
			out, err := runLicenseCmd(t, false, transfer, dir, answersKey)
			if !transfer {
				requireErr(t, err, exitcode.Usage, out, "activation_limit", "Nothing was changed")
			} else if err != nil {
				t.Fatalf("activate --transfer: %v\n%s", err, out)
			}
		}},
		{"Settings › Edition", func(t *testing.T, dir string, transfer bool) {
			holder := newDataDirLicenseHolder(dir, licenseSource{Kind: licenseSourceNone}, time.Now, discardLogger())
			res, err := newLicenseService(holder, nil, dir, "", osGetenv, license.EditionCommunity, discardLogger()).
				ActivateLicenseKey(context.Background(), answersKey, transfer)
			if want := map[bool]string{false: "in_use", true: "activated"}[transfer]; err != nil || res.Result != want {
				t.Fatalf("activation (transfer %v) = %+v, %v; want %s", transfer, res, err, want)
			}
		}},
	} {
		t.Run(p.name, func(t *testing.T) {
			s := answersStandIn(t)
			origKind := licenseActivationInstallKind
			t.Cleanup(func() { licenseActivationInstallKind = origKind })
			licenseActivationInstallKind = func() string { return installUnknown }
			dir := activatedOnTheFirst(t)

			onMachine(t, secondMachine)
			p.activate(t, dir, false)
			requireAllFiles(t, dir, true)
			first := onMachine(t, firstMachine)
			if res, err := askShared(dir); err != nil || res.Outcome != activation.RefreshOutcomeRenewed {
				t.Fatalf("after the attempt elsewhere the first server's renewal = %+v, %v", res, err)
			}

			onMachine(t, secondMachine)
			p.activate(t, dir, true)
			if res, err := askShared(dir); err != nil || res.Outcome != activation.RefreshOutcomeRenewed {
				t.Fatalf("the second server's renewal of the license moved to it = %+v, %v", res, err)
			}
			onMachine(t, firstMachine)
			before := renewalsAs(s, first)
			if res, err := askShared(dir); err != nil || res.Reason != "other_server" || renewalsAs(s, first) != before {
				t.Fatalf("the first server's renewal of a license moved to the second = %+v, %v", res, err)
			}
			requireAllFiles(t, dir, true)
		})
	}
}

// Servers on several machines with one identity file are one server to the license service: whichever of
// them asks, the license is renewed.
func TestServersWithOneIdentityFileRenewTheirLicenseInTurn(t *testing.T) {
	s := answersStandIn(t)
	id := oneIdentity(t)
	dir := activatedOnTheFirst(t)
	for i, machine := range []byte{secondMachine, firstMachine, secondMachine} {
		onMachine(t, machine)
		before := renewalsAs(s, id)
		res, err := askingRefresher(dir).RefreshOnce(context.Background(), true, 0)
		if err != nil || res.Outcome != activation.RefreshOutcomeRenewed || renewalsAs(s, id) != before+1 {
			t.Fatalf("renewal %d, on machine %x = %+v, %v; want renewed under the shared identity", i+1, machine, res, err)
		}
	}
	requireAllFiles(t, dir, true)
}

// A license activated before the identity file was set stays with the machine it was activated on, also
// when it is activated there again. --transfer moves it to the file's identity.
func TestAnActivationMovesToTheIdentityFileWithTransfer(t *testing.T) {
	s := answersStandIn(t)
	dir := activatedOnTheFirst(t)
	id := oneIdentity(t)
	if res, err := askShared(dir); err != nil || res.Outcome != activation.RefreshOutcomeRenewed {
		t.Fatalf("with the identity file set, the renewal of a license activated before = %+v, %v", res, err)
	}
	if out, err := runLicenseCmd(t, false, false, dir, answersKey); err != nil {
		t.Fatalf("activate again on the first machine: %v\n%s", err, out)
	}
	if n := renewalsAs(s, id); n != 0 {
		t.Fatalf("%d renewals under the identity file without a transfer to it", n)
	}
	if out, err := runLicenseCmd(t, false, true, dir, answersKey); err != nil {
		t.Fatalf("activate --transfer on the first machine: %v\n%s", err, out)
	}
	for _, machine := range []byte{secondMachine, firstMachine} {
		onMachine(t, machine)
		if res, err := askShared(dir); err != nil || res.Outcome != activation.RefreshOutcomeRenewed {
			t.Fatalf("after the transfer the renewal on machine %x = %+v, %v", machine, res, err)
		}
	}
}

// A server that keeps its data directory alone has no other to renew its license: it asks, and the
// license service says at once that the license is another machine's.
func TestAServerOnItsOwnOnAnotherMachineIsRefused(t *testing.T) {
	answersStandIn(t)
	dir := activatedOnTheFirst(t)
	onMachine(t, secondMachine)
	res, _ := askingRefresher(dir).RefreshOnce(context.Background(), true, 0)
	if res.Outcome != activation.RefreshOutcomeRefused || res.Reason != "fingerprint_mismatch" {
		t.Fatalf("renewal of a server on its own on another machine = %+v, want refused with fingerprint_mismatch", res)
	}
}

// A backup names the server its license was activated on, whichever of the servers made it: restored
// there, or on any server with the same identity file, the license comes back.
func TestABackupNamesTheServerItsLicenseWasActivatedOn(t *testing.T) {
	restoredOn := func(bundle *dr.Manifest, machine byte) bool {
		onMachine(t, machine)
		return planLicenseRestore(bundle, t.TempDir()).sameServer
	}
	backupOnTheSecond := func(dir string) *dr.Manifest {
		onMachine(t, secondMachine)
		return &dr.Manifest{License: &dr.LicenseCustody{Server: licenseServerID(dir)}}
	}
	answersStandIn(t)
	dir := activatedOnTheFirst(t)
	if bundle := backupOnTheSecond(dir); !restoredOn(bundle, firstMachine) || restoredOn(bundle, secondMachine) {
		t.Fatal("a backup made on the second server does not name the first, whose license it carries")
	}
	oneIdentity(t)
	if out, err := runLicenseCmd(t, false, true, dir, answersKey); err != nil {
		t.Fatalf("activate --transfer: %v\n%s", err, out)
	}
	if bundle := backupOnTheSecond(dir); !restoredOn(bundle, firstMachine) || !restoredOn(bundle, secondMachine) {
		t.Fatal("a backup of a license under the shared identity does not match the servers that have it")
	}
}
