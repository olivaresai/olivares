// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/activationtest"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/license/editionswitch"
)

// One server, one next step. Every surface that tells the owner of a Community server holding a paid license how to
// reach the paid build (the failure of `olivares activate`, `olivares license status`, the console's update status and
// its license answer) reads the step from switchStepFor. This table walks the states a server can be in and pins the
// step each surface prints, so they cannot drift apart: a server activated with a key finishes with `olivares
// activate` (no key, no connection), and a server on the license-file route keeps the step it had.

// keyActivationWorld is one server: how it was installed, as the engine and the activation saw it.
type keyActivationWorld struct {
	kind       string // what installKind answers in this process (unknown: the engine confined by SELinux)
	stored     string // the install the activation recorded
	manager    string // detectPackageManager: apt, dnf, or "" (zypper, Arch Linux, Alpine)
	noSwitcher bool   // no apt, dnf or zypper at all (Arch Linux, Alpine)
}

func TestKeyActivatedServerHasOneNextStepEverywhere(t *testing.T) {
	hermeticUpgradeEnv(t)
	asEdition(t, "community")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	const activate = "sudo olivares activate"
	const wslActivate = "wsl.exe -d Olivares -u root -- olivares activate"
	noKey := "The command finishes the switch from the activation stored on this server: no key is needed."

	floor := "The entitled package channel offers olivares-business 1.0.0, older than the Olivares AI Community 1.0.2 this server runs. " +
		"Nothing was changed, and nothing is needed now: once Olivares AI Business 1.0.2 is published there, this server switches by itself when its license renews, about twice a day. " +
		"To switch sooner then, run sudo olivares activate (it needs no key) or use Settings › Edition."
	failed := func(code, message string) *activation.EditionSwitchStatus {
		return &activation.EditionSwitchStatus{Phase: activation.SwitchPhaseFailed, Edition: license.EditionBusiness, ErrorCode: code, Message: message}
	}

	worlds := map[string]keyActivationWorld{
		"apt package":           {kind: installPackage, stored: installPackage, manager: pkgManagerApt},
		"dnf package":           {kind: installPackage, stored: installPackage, manager: pkgManagerDnf},
		"zypper package":        {kind: installPackage, stored: installPackage, manager: ""},
		"engine confined, rpm":  {kind: installUnknown, stored: installPackage, manager: pkgManagerDnf},
		"engine confined twice": {kind: installUnknown, stored: installUnknown, manager: pkgManagerDnf},
		"windows wsl 2":         {kind: installWSL, stored: installWSL, manager: pkgManagerApt},
		"olivares ai server":    {kind: installAppliance, stored: installAppliance, manager: pkgManagerDnf},
		// The activation of a binary would download the licensed build; the stand-in records installUnknown, which switches nothing.
		"binary keeps its route": {kind: installBinary, stored: installUnknown},
		"arch or alpine package": {kind: installPackage, stored: installPackage, noSwitcher: true},
	}
	switches := []struct {
		name   string
		status *activation.EditionSwitchStatus
		says   []string
	}{
		{name: "the switch never ran", says: []string{"has not completed", noKey}},
		{name: "repository unreachable", status: failed(activation.SwitchErrNetworkUnreachable, "dnf swap failed: exit status 1 (Curl error (7): Couldn't connect to server)"),
			says: []string{"could not reach the private package repository", "network, proxy and firewall", "The package manager said: dnf swap failed: exit status 1 (Curl error (7): Couldn't connect to server).", noKey}},
		{name: "signature refused", status: failed(activation.SwitchErrSignatureVerificationFailed, "dnf swap failed: exit status 1 (repomd.xml GPG signature verification error: Signing key not found)"),
			says: []string{"could not verify the signature of the private package repository", "Signing key not found", noKey}},
		{name: "paid package older than the engine", status: failed(activation.SwitchErrPaidPackageOlder, floor), says: []string{floor, "no key is needed", "once that release is published, and not before"}},
		{name: "package manager busy", status: failed(activation.SwitchErrPackageManagerBusy, "zypper refresh failed: exit status 7 (System management is locked by the application with pid 812 (zypper).)"),
			says: []string{"busy with another operation", "System management is locked", noKey}},
		{name: "a switch running now", status: &activation.EditionSwitchStatus{Phase: activation.SwitchPhaseInstalling, Edition: license.EditionBusiness, Message: "Installing olivares-business from the signed package channel."},
			says: []string{"A switch is running now", noKey}},
	}

	for wname, w := range worlds {
		for _, sw := range switches {
			t.Run(wname+"/"+sw.name, func(t *testing.T) {
				dir := keyActivatedServer(t, w)
				if sw.status != nil {
					if err := activation.WriteEditionSwitchStatus(dir, *sw.status); err != nil {
						t.Fatal(err)
					}
				}
				hostLike(t, w, exe)

				got := surfacesOf(t, w, dir, sw.status)
				if w.kind == installBinary || w.noSwitcher {
					// A binary, and a package with no switcher (Arch Linux, Alpine), need nothing but the activation's
					// credential: their own step, unchanged, with no connect or token note.
					want := withEdition(editionSwitchStep(w.kind, false), license.EditionBusiness)
					got.allAre(t, want.Command)
					if got.status.Route != "" || strings.Contains(got.status.Then, "connect") {
						t.Fatalf("binary step = %+v", got.status)
					}
					return
				}
				want := activate
				if w.kind == installWSL {
					want = wslActivate
				}
				step := got
				if waitsForPaidRelease(sw.status) {
					// Repeating the command cannot help before that release: its failure names no next step.
					if strings.Contains(got.activateErr, "Next step:") {
						t.Errorf("olivares activate names a next step that cannot help: %s", got.activateErr)
					}
					step.activateErr = ""
				}
				step.allAre(t, want)
				if got.status.Route != switchRouteActivate || got.updates.Route != switchRouteActivate {
					t.Fatalf("route = %q / %q, want %q", got.status.Route, got.updates.Route, switchRouteActivate)
				}
				for _, s := range append(sw.says, "has not completed") {
					if !strings.Contains(got.status.Then, s) {
						t.Errorf("license status then does not say %q:\n%s", s, got.status.Then)
					}
				}
				for _, never := range []string{"license connect", "--business-id", "OLIVARES_UPGRADE_TOKEN", "could not ask the package manager", "--target"} {
					if strings.Contains(got.status.Command+got.status.Then, never) {
						t.Errorf("the step of a key activation names %q: %+v", never, got.status)
					}
				}
				if got.status.Then != got.updates.Then {
					t.Errorf("license status and the console's update status disagree:\n%s\n%s", got.status.Then, got.updates.Then)
				}
				switch {
				case got.activateErr == "":
				case sw.status != nil && sw.status.Phase == activation.SwitchPhaseFailed:
					// The same failure again: the same sentence, from the same builder.
					if !strings.Contains(got.activateErr, got.status.Then) {
						t.Errorf("the failure of olivares activate does not carry the step's sentence:\n%s\nwant %s", got.activateErr, got.status.Then)
					}
				case !strings.Contains(got.activateErr, "The last attempt stopped: stopped again. "+noKey):
					t.Errorf("the failure of olivares activate does not say why it stopped:\n%s", got.activateErr)
				}
			})
		}
	}

	// The license-file route keeps exactly the step it had: the license file only (connect first), and a server
	// connected by `license connect`.
	for wname, w := range map[string]keyActivationWorld{
		"apt package":    {kind: installPackage, manager: pkgManagerApt},
		"dnf package":    {kind: installPackage, manager: pkgManagerDnf},
		"zypper package": {kind: installPackage, manager: ""},
		"windows wsl 2":  {kind: installWSL, manager: pkgManagerApt},
	} {
		for _, connected := range []bool{false, true} {
			name := wname + "/license file only"
			if connected {
				name = wname + "/connected by license connect"
			}
			t.Run(name, func(t *testing.T) {
				dir := t.TempDir()
				if connected {
					writeConnectedState(t, dir, connectState{Binding: &connectBinding{DeploymentID: "dep_1", Status: "active"}})
				}
				if out, err := installLicence(t, signTestLicence(t, "Acme Ltd", time.Now().Add(365*24*time.Hour)), "--data-dir", dir); err != nil {
					t.Fatalf("install: %v\n%s", err, out)
				}
				hostLike(t, w, exe)
				needsConnect := !connected
				if !usesEntitledPackageChannel(w.kind) {
					needsConnect = downloadTokenNeeded(dir)
				}
				want := withEdition(editionSwitchStep(w.kind, needsConnect), license.EditionBusiness)
				st := licenseStatusStep(t, dir)
				if st.Command != want.Command || st.Then != want.Then || st.Route != "" {
					t.Fatalf("license status step = %+v\nwant %+v", st, *want)
				}
				if !connected && usesEntitledPackageChannel(w.kind) && !strings.Contains(st.Then, "license connect start") {
					t.Fatalf("the license-file route lost its connect sentence: %s", st.Then)
				}
			})
		}
	}

	// Switched: a paid build offers no switch, and the console's activation is active with no step.
	t.Run("switched to the paid build", func(t *testing.T) {
		w := worlds["dnf package"]
		dir := keyActivatedServer(t, w)
		hostLike(t, w, exe)
		asEdition(t, "enterprise")
		if st := licenseStatusRaw(t, dir); st.EditionSwitch != nil {
			t.Fatalf("a paid build offers a switch: %+v", st.EditionSwitch)
		}
		if err := activation.WriteEditionSwitchStatus(dir, activation.EditionSwitchStatus{
			Phase: activation.SwitchPhaseDone, Edition: license.EditionBusiness, Message: "Licensed package active; package channel credential synced.",
		}); err != nil {
			t.Fatal(err)
		}
		svc := keyActivatedService(t, dir, "enterprise")
		got, _ := svc.LicenseStatus(context.Background())
		if got.KeyActivation == nil || got.KeyActivation.State != "active" || got.KeyActivation.Command != "" {
			t.Fatalf("key_activation = %+v", got.KeyActivation)
		}
		if got.EditionSwitchStatus == nil || got.EditionSwitchStatus.Phase != activation.SwitchPhaseDone {
			t.Fatalf("edition_switch_status = %+v, want the switch that finished", got.EditionSwitchStatus)
		}

		// The license service ended the activation: «Licensed package active» is no longer true beside it.
		st, _, err := activation.ReadRefreshState(dir)
		if err != nil {
			t.Fatal(err)
		}
		st.State, st.Reason = activation.StateRefused, "instance_deactivated"
		if err := activation.WriteRefreshState(dir, st); err != nil {
			t.Fatal(err)
		}
		got, _ = keyActivatedService(t, dir, "enterprise").LicenseStatus(context.Background())
		if got.KeyActivation == nil || got.KeyActivation.State != "stopped" || got.EditionSwitchStatus != nil {
			t.Fatalf("key_activation = %+v, edition_switch_status = %+v, want stopped and no finished switch", got.KeyActivation, got.EditionSwitchStatus)
		}
		// Nor does a switch the console asked for before the activation ended («Switching…») go on. One that failed, to end
		// the package channel, is the person's to see.
		for phase, told := range map[string]bool{activation.SwitchPhaseChecking: false, activation.SwitchPhaseFailed: true} {
			if err := activation.WriteEditionSwitchStatus(dir, activation.EditionSwitchStatus{Phase: phase, Message: "The package channel could not be turned off."}); err != nil {
				t.Fatal(err)
			}
			got, _ = keyActivatedService(t, dir, "enterprise").LicenseStatus(context.Background())
			if (got.EditionSwitchStatus != nil) != told {
				t.Errorf("a stopped activation tells a switch in phase %s: %+v, want told %v", phase, got.EditionSwitchStatus, told)
			}
		}
	})

	// `sudo olivares activate` on the server wrote the license, and the running Community engine has not loaded it (it
	// reads its license at start and on reload; measured on Debian 13: GET /v1/console/license answered status none).
	// The stored activation still finishes with no key, so the console names the same step, not «enter the key».
	t.Run("engine has not loaded the license the activation wrote", func(t *testing.T) {
		w := worlds["apt package"]
		dir := keyActivatedServer(t, w)
		hostLike(t, w, exe)
		holder := newLicenseHolder(license.DefaultPublicKey(), licenseSource{Kind: licenseSourceNone}, time.Now, discardLogger())
		svc := newLicenseService(holder, nil, dir, "", func(string) string { return "" }, "community", discardLogger())
		got, _ := svc.LicenseStatus(context.Background())
		if got.LicensedEdition == license.EditionBusiness {
			t.Fatal("the engine holds the license: this case is the one where it does not")
		}
		ka := got.KeyActivation
		if ka == nil || ka.State != "unfinished" || ka.Reason != "" || ka.Command != activate {
			t.Fatalf("key_activation = %+v, want the step %q with no reason", ka, activate)
		}
		// GET /v1/console/updates names the same step from the same engine, and keeps its public channel.
		upd := updateService{edition: "community", dataDir: dir, getenv: os.Getenv,
			licensed: func() string { return "" }, installKind: func() string { return w.kind }}
		if sw := upd.editionSwitch(); sw == nil || sw.Command != activate || sw.Route != switchRouteActivate || sw.ConsoleAction {
			t.Fatalf("updates edition_switch = %+v, want the step %q with no console action", sw, activate)
		}
		if upd.licensedRoute() {
			t.Fatal("the update left the public channel for a switch the console cannot take")
		}
	})

	// The license expired or was removed: no switch to offer, and the console says to activate again with the key.
	for _, lapse := range []string{"license removed", "license expired"} {
		t.Run(lapse, func(t *testing.T) {
			w := worlds["apt package"]
			dir := keyActivatedServer(t, w)
			hostLike(t, w, exe)
			if lapse == "license removed" {
				if err := os.Remove(licenseDataDirPath(dir)); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(licenseDataDirPath(dir), []byte(signTestLicence(t, "Acme Ltd", time.Now().Add(-48*time.Hour))+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if lapse == "license expired" {
				if st := licenseStatusRaw(t, dir); st.EditionSwitch != nil {
					t.Fatalf("an expired license offers a switch: %+v", st.EditionSwitch)
				}
			}
			got, _ := keyActivatedService(t, dir, "community").LicenseStatus(context.Background())
			ka := got.KeyActivation
			if ka == nil || ka.State != "unfinished" || ka.Reason != keyActivationNotInEffect || ka.Command != activate {
				t.Fatalf("key_activation = %+v", ka)
			}
			// And `olivares activate` with no key asks for one: nothing stored can finish a lapsed activation.
			if _, _, ok := storedActivationToFinish(dir); ok {
				t.Fatal("a lapsed activation is finished without the key")
			}
		})
	}

	// Settings › Edition names the same step when it cannot start the switch itself: the path unit disabled, or an
	// engine confined by SELinux that cannot ask rpm how it was installed.
	for _, kind := range []string{installPackage, installUnknown} {
		t.Run("console activation, "+kind+", switch not started", func(t *testing.T) {
			key := strings.Join([]string{"OAI", "CON11", "CON22", "CON33", "CON44", "CON55"}, "-")
			srv := httptest.NewServer(activationtest.New(map[string]string{key: license.EditionBusiness}))
			t.Cleanup(srv.Close)
			hostLike(t, keyActivationWorld{kind: kind, manager: pkgManagerDnf}, exe)
			prevPath, prevChanged := isEditionSwitchPathEnabled, touchLicenseChangedNotify
			t.Cleanup(func() { isEditionSwitchPathEnabled, touchLicenseChangedNotify = prevPath, prevChanged })
			isEditionSwitchPathEnabled = func() bool { return false }
			touchLicenseChangedNotify = func(string) error { return nil }
			dir := t.TempDir()
			holder := newLicenseHolder(license.DefaultPublicKey(), licenseSource{Kind: licenseSourceNone}, time.Now, discardLogger())
			svc := newLicenseService(holder, nil, dir, "", func(k string) string {
				if k == activation.EnvBaseURL {
					return srv.URL
				}
				return ""
			}, "community", discardLogger())
			res, err := svc.ActivateLicenseKey(context.Background(), key, false)
			if err != nil {
				t.Fatal(err)
			}
			st, _ := svc.LicenseStatus(context.Background())
			if res.Command != activate || st.KeyActivation == nil || st.KeyActivation.Command != activate || licenseStatusStep(t, dir).Command != activate {
				t.Fatalf("result command %q, key_activation %+v", res.Command, st.KeyActivation)
			}
		})
	}

	// The license service refused the activation: the same command, which then asks for the key.
	t.Run("activation refused by the license service", func(t *testing.T) {
		w := worlds["dnf package"]
		dir := keyActivatedServer(t, w)
		hostLike(t, w, exe)
		st, _, err := activation.ReadRefreshState(dir)
		if err != nil {
			t.Fatal(err)
		}
		st.State, st.Reason = activation.StateRefused, "license_inactive"
		if err := activation.WriteRefreshState(dir, st); err != nil {
			t.Fatal(err)
		}
		step := licenseStatusStep(t, dir)
		if step.Command != activate || !strings.Contains(step.Then, "enter the activation key") || strings.Contains(step.Then, "no key is needed") {
			t.Fatalf("refused step = %+v", step)
		}
		if _, _, ok := storedActivationToFinish(dir); ok {
			t.Fatal("a refused activation is finished without the key")
		}
	})
}

// The license is in place and the licensed build is not. Each way `olivares activate` can end like that says both, and
// what to do next: a failure keeps its exit code, and an install this command cannot switch keeps exit code 0. (A switch
// that a package manager stopped is in the table above; Olivares AI Server has its own test.)
func TestActivateSaysTheLicenseIsInPlaceWhenTheLicensedBuildIsNot(t *testing.T) {
	hermeticUpgradeEnv(t)
	asEdition(t, "community")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const inPlace = "the license for Olivares AI Business is installed, but this server still "
	const noManager = "No supported package manager (apt, dnf, zypper) detected."
	for name, tc := range map[string]struct {
		world     keyActivationWorld
		status    activation.EditionSwitchStatus // of the package switch
		switchErr error
		probeErr  error // of the data volume a binary install puts the licensed build in
		wantErr   string
		wantOut   string
	}{
		"a package with no apt, dnf or zypper": {
			world:     keyActivationWorld{kind: installPackage, noSwitcher: true},
			status:    activation.EditionSwitchStatus{Phase: activation.SwitchPhaseFailed, ErrorCode: activation.SwitchErrUnsupportedPackageManager, Message: noManager},
			switchErr: errors.New(noManager),
			wantErr:   inPlace + "has the Olivares AI Community package: " + noManager + " The licensed build is packaged for deb, rpm and zypper systems only.",
		},
		"the package switch could not start": {
			world:     keyActivationWorld{kind: installPackage, manager: pkgManagerApt},
			switchErr: errors.New("acquire lock /run/olivares-edition-switch.lock: read-only file system"),
			wantErr: inPlace + "has the Olivares AI Community package: acquire lock /run/olivares-edition-switch.lock: read-only file system. " +
				"Once that is fixed, run `sudo olivares activate` again: it needs no key",
		},
		"a binary on a noexec volume": {
			world:    keyActivationWorld{kind: installBinary},
			probeErr: fmt.Errorf("%w: data volume /srv/olivares/ota is mounted noexec", errOTAVolumeNoexec),
			wantErr: inPlace + "runs Olivares AI Community: ota_volume_noexec: data volume /srv/olivares/ota is mounted noexec. " +
				"Once that is fixed, run `olivares activate` again: it needs no key",
		},
		"an install this command cannot switch": {
			world:   keyActivationWorld{kind: installUnknown},
			wantOut: "License installed for Olivares AI Business. This server still runs Olivares AI Community: roll your deployment image to the licensed build to complete the switch.\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			hostLike(t, tc.world, exe)
			prevSwitch, prevProbe := runActivateEditionSwitch, probeVolumeExec
			t.Cleanup(func() { runActivateEditionSwitch, probeVolumeExec = prevSwitch, prevProbe })
			runActivateEditionSwitch = func(context.Context, string, bool) (editionswitch.Result, error) {
				return editionswitch.Result{Status: tc.status}, tc.switchErr
			}
			probeVolumeExec = func(string) error { return tc.probeErr }

			var stdout bytes.Buffer
			cmd := &cobra.Command{Use: "activate"}
			cmd.SetContext(context.Background())
			cmd.SetOut(&stdout)
			cmd.SetErr(&bytes.Buffer{})
			stored := &activation.RefreshState{State: activation.StateActive, Install: tc.world.kind}
			err := switchToLicensedBuild(cmd, tc.world.kind, t.TempDir(), license.EditionBusiness, stored)
			if stdout.String() != tc.wantOut {
				t.Errorf("stdout = %q, want %q", stdout.String(), tc.wantOut)
			}
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("error %v, want exit code 0", err)
				}
				return
			}
			if err == nil || exitcode.From(err) != exitcode.Err || !strings.HasPrefix(err.Error(), tc.wantErr) {
				t.Fatalf("error %v\nwant exit code %d and %s", err, exitcode.Err, tc.wantErr)
			}
		})
	}
}

// keyActivatedServer is a data directory activated by `olivares activate` against the stand-in license service, its
// switch stopped: license.key, channel-credential.tok and activation-refresh.json as the activation writes them.
func keyActivatedServer(t *testing.T, w keyActivationWorld) string {
	t.Helper()
	key := strings.Join([]string{"OAI", "ONE11", "ONE22", "ONE33", "ONE44", "ONE55"}, "-")
	srv := httptest.NewServer(activationtest.New(map[string]string{key: license.EditionBusiness}))
	t.Cleanup(srv.Close)
	t.Setenv(activation.EnvBaseURL, srv.URL)

	prevKind, prevEUID, prevSwitch := activateInstallKind, activateGeteuid, runActivateEditionSwitch
	t.Cleanup(func() {
		activateInstallKind, activateGeteuid, runActivateEditionSwitch = prevKind, prevEUID, prevSwitch
	})
	activateInstallKind = func() string { return w.stored }
	activateGeteuid = func() int { return 0 }
	runActivateEditionSwitch = func(context.Context, string, bool) (editionswitch.Result, error) {
		st := activation.EditionSwitchStatus{Phase: activation.SwitchPhaseFailed, Edition: license.EditionBusiness, ErrorCode: activation.SwitchErrPackageSwapFailed, Message: "stopped"}
		return editionswitch.Result{Status: st}, errors.New("stopped")
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, activation.PublicSubdir), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := &cobra.Command{Use: "activate"}
	cmd.SetContext(context.Background())
	cmd.SetIn(strings.NewReader(key + "\n"))
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	_ = runActivateCmd(cmd, []string{"-"}, false, dir, "")
	if _, ok, err := activation.ReadRefreshState(dir); err != nil || !ok {
		t.Fatalf("the activation stored nothing: %v", err)
	}
	return dir
}

// hostLike makes this process see the host of w: how its binary is owned, and which package manager it has.
func hostLike(t *testing.T, w keyActivationWorld, exe string) {
	t.Helper()
	prevContainer, prevAppliance, prevWSL, prevPM := inContainer, isApplianceInstall, isWSLInstall, detectPackageManager
	prevLicKind, prevActPM := licenseActivationInstallKind, detectActivationPackageManager
	t.Cleanup(func() {
		inContainer, isApplianceInstall, isWSLInstall, detectPackageManager = prevContainer, prevAppliance, prevWSL, prevPM
		licenseActivationInstallKind, detectActivationPackageManager = prevLicKind, prevActPM
	})
	inContainer = func() bool { return false }
	isApplianceInstall = func() bool { return w.kind == installAppliance }
	isWSLInstall = func() bool { return w.kind == installWSL }
	detectPackageManager = func() string { return w.manager }
	// The activation's switcher also knows zypper, which detectPackageManager does not name (its --target route).
	detectActivationPackageManager = func() string {
		if w.manager == "" && !w.noSwitcher {
			return "zypper"
		}
		return w.manager
	}
	licenseActivationInstallKind = func() string { return w.kind }
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	switch w.kind {
	case installUnknown:
		unknownOwnership(t, "this process runs confined in SELinux olivares_t, which may not run rpm")
	case installBinary:
		ownedPaths(t)
	default:
		ownedPaths(t, exe)
	}
	if got := installKind(); got != w.kind {
		t.Fatalf("installKind() = %q, want %q", got, w.kind)
	}
}

// keySurfaces is the step as each surface prints it.
type keySurfaces struct {
	status      api.EditionSwitchDTO // olivares license status -o json, edition_switch
	updates     api.EditionSwitchDTO // GET /v1/console/updates, edition_switch
	console     string               // GET /v1/console/license, key_activation.command
	activateErr string               // the failure of `sudo olivares activate` with no key, where it switches here
}

func (s keySurfaces) allAre(t *testing.T, command string) {
	t.Helper()
	if s.status.Command != command || s.updates.Command != command || s.console != command {
		t.Fatalf("the surfaces disagree, want %q:\n license status: %q\n updates:        %q\n console:        %q", command, s.status.Command, s.updates.Command, s.console)
	}
	if s.activateErr != "" && !strings.HasSuffix(s.activateErr, "\nNext step: "+command) {
		t.Fatalf("olivares activate ends %q, want the next step %q", s.activateErr, command)
	}
}

func surfacesOf(t *testing.T, w keyActivationWorld, dir string, status *activation.EditionSwitchStatus) keySurfaces {
	t.Helper()
	var s keySurfaces
	s.status = licenseStatusStep(t, dir)
	upd := updateService{edition: "community", dataDir: dir, getenv: os.Getenv,
		licensed: func() string { return license.EditionBusiness }, installKind: func() string { return w.kind }}
	if sw := upd.editionSwitch(); sw != nil {
		s.updates = *sw
	}
	got, err := keyActivatedService(t, dir, "community").LicenseStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.KeyActivation == nil || got.KeyActivation.State != "unfinished" {
		t.Fatalf("key_activation = %+v", got.KeyActivation)
	}
	s.console = got.KeyActivation.Command

	// `sudo olivares activate` with no key, run as root where it switches a package itself: it finishes from the
	// stored activation, and when the switch stops again it says why and names the same step.
	if (w.kind == installPackage || w.kind == installWSL) && !w.noSwitcher {
		prevKind, prevEUID, prevSwitch := activateInstallKind, activateGeteuid, runActivateEditionSwitch
		t.Cleanup(func() {
			activateInstallKind, activateGeteuid, runActivateEditionSwitch = prevKind, prevEUID, prevSwitch
		})
		activateInstallKind = func() string { return w.kind }
		activateGeteuid = func() int { return 0 }
		t.Setenv(activation.EnvBaseURL, "http://127.0.0.1:1") // a key activation would fail: none is made
		ran := false
		runActivateEditionSwitch = func(_ context.Context, d string, _ bool) (editionswitch.Result, error) {
			ran = true
			st := activation.EditionSwitchStatus{Phase: activation.SwitchPhaseFailed, Edition: license.EditionBusiness, ErrorCode: activation.SwitchErrPackageSwapFailed, Message: "stopped again"}
			if status != nil && status.Phase == activation.SwitchPhaseFailed {
				st = *status
			}
			return editionswitch.Result{Status: st}, errors.New(st.Message)
		}
		var stderr bytes.Buffer
		cmd := &cobra.Command{Use: "activate"}
		cmd.SetContext(context.Background())
		cmd.SetIn(strings.NewReader(""))
		cmd.SetOut(&bytes.Buffer{})
		cmd.SetErr(&stderr)
		err := runActivateCmd(cmd, nil, false, dir, "")
		if !ran || err == nil {
			t.Fatalf("olivares activate with no key: switch ran %v, err %v\n%s", ran, err, stderr.String())
		}
		if !strings.Contains(stderr.String(), "finishing the switch from the stored activation, no key needed") {
			t.Fatalf("olivares activate does not say it uses the stored activation:\n%s", stderr.String())
		}
		s.activateErr = err.Error()
	}
	return s
}

func licenseStatusRaw(t *testing.T, dir string) struct {
	EditionSwitch *api.EditionSwitchDTO `json:"edition_switch"`
} {
	t.Helper()
	root := newRootCmd()
	var out strings.Builder
	root.SetOut(&out)
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"license", "status", "--data-dir", dir, "-o", "json"})
	if _, err := root.ExecuteC(); err != nil {
		t.Fatalf("license status: %v", err)
	}
	var got struct {
		EditionSwitch *api.EditionSwitchDTO `json:"edition_switch"`
	}
	if err := json.Unmarshal([]byte(out.String()), &got); err != nil {
		t.Fatalf("status is not JSON: %v\n%s", err, out.String())
	}
	return got
}

func licenseStatusStep(t *testing.T, dir string) api.EditionSwitchDTO {
	t.Helper()
	got := licenseStatusRaw(t, dir)
	if got.EditionSwitch == nil {
		t.Fatal("license status offers no switch")
	}
	return *got.EditionSwitch
}

func keyActivatedService(t *testing.T, dir, edition string) *licenseService {
	t.Helper()
	holder := newLicenseHolder(license.DefaultPublicKey(), licenseSource{Kind: licenseSourceNone}, time.Now, discardLogger())
	svc := newLicenseService(holder, nil, dir, "", func(string) string { return "" }, edition, discardLogger())
	svc.Reconcile(context.Background())
	return svc
}
