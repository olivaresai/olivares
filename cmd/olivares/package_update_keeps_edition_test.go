// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/activationtest"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/license/editionswitch"
)

// A paid install survives a routine package update. On a package host the binary is the package's file: a licensed
// build swapped over it by `olivares upgrade --target` lasts only until the next routine update (unattended-upgrades,
// apt-get upgrade, dnf upgrade, zypper update) puts the Community package's build back over a paid store. The edition
// switch there is a package switch; the swap is refused before any download with the exact command; and a server
// already swapped comes out of it with that one command, `sudo olivares activate`.

// An explicit --target that a package owns is refused like the running binary is, for the licensed route and the
// public one, before anything is downloaded, and the file is left as it was.
func TestUpgradeRefusesATargetAPackageOwns(t *testing.T) {
	hermeticUpgradeEnv(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	pkg := filepath.Join(t.TempDir(), "olivares")
	if err := os.WriteFile(pkg, []byte("#!/bin/sh\necho olivares 1.0.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ownedPaths(t, exe, pkg)
	previousIn, previousPM, previousZypper := inContainer, detectPackageManager, zypperPresent
	t.Cleanup(func() { inContainer, detectPackageManager, zypperPresent = previousIn, previousPM, previousZypper })
	inContainer = func() bool { return false }
	dataDir := t.TempDir()
	installDevLicense(t, dataDir)

	for _, tc := range []struct {
		name, pm string
		zypper   bool
		args     []string
		want     []string
	}{
		{name: "licensed/apt", pm: pkgManagerApt, args: []string{"--edition=business"},
			want: []string{"the dpkg package olivares owns it", "For Olivares AI Business run:", "connect apt-refresh"}},
		{name: "licensed/dnf", pm: pkgManagerDnf, args: []string{"--edition=engineer"},
			want: []string{"For Olivares AI Engineer run:", "dnf swap -y olivares"}},
		{name: "licensed/zypper", zypper: true, args: []string{"--edition=business"},
			want: []string{"For Olivares AI Business run: sudo olivares activate", "zypper"}},
		{name: "licensed/apk", args: []string{"--edition=business"},
			want: []string{"packaged for deb, rpm and zypper systems only"}},
		{name: "public", pm: pkgManagerApt, args: nil, want: []string{"host's package manager"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			detectPackageManager = func() string { return tc.pm }
			zypperPresent = func() bool { return tc.zypper }
			args := append(append([]string{}, tc.args...), "--target", pkg, "--data-dir", dataDir,
				"--pubkey", ephemeralPubkey(t), "--yes", "--timeout", "3s")
			if len(tc.args) == 0 {
				args = append(args, "--endpoint", "http://127.0.0.1:1") // the public route, at an address that answers nothing
			} else {
				t.Setenv("OLIVARES_UPGRADE_TOKEN", "tkn-never-sent")
			}
			_, err := runUpgradeCmd(t, args...)
			if err == nil || exitcode.From(err) != exitcode.Usage {
				t.Fatalf("err = %v, want a usage refusal before any download", err)
			}
			for _, want := range append(tc.want, "refusing to replace "+pkg) {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the refusal %q does not say %q", err, want)
				}
			}
			if strings.Contains(err.Error(), "--target /usr/bin/olivares") {
				t.Errorf("the refusal %q offers the --target swap that the next package update undoes", err)
			}
			if b, _ := os.ReadFile(pkg); !strings.Contains(string(b), "olivares 1.0.0") {
				t.Fatalf("the package's file changed: %q", b)
			}
		})
	}

	// A --target no package owns stays the operator's file: the refusal is about the package's answer, not the path.
	t.Run("a target no package owns is not refused for it", func(t *testing.T) {
		other := filepath.Join(t.TempDir(), "olivares")
		if err := os.WriteFile(other, []byte("#!/bin/sh\necho olivares 1.0.0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		detectPackageManager = func() string { return pkgManagerApt }
		_, err := runUpgradeCmd(t, "--target", other, "--data-dir", dataDir, "--pubkey", ephemeralPubkey(t), "--yes",
			"--endpoint", "http://127.0.0.1:1", "--timeout", "3s")
		if err != nil && strings.Contains(err.Error(), "refusing to replace") {
			t.Fatalf("a target no package owns was refused as a package's file: %v", err)
		}
	})
}

// On openSUSE the switch step is `olivares activate` (zypper), with no download token and no --target swap; where no
// licensed package exists (apk, pacman) no command is offered for the package's file.
func TestPackageSwitchStepNeverSwapsThePackagesFile(t *testing.T) {
	previousPM, previousZypper := detectPackageManager, zypperPresent
	t.Cleanup(func() { detectPackageManager, zypperPresent = previousPM, previousZypper })
	detectPackageManager = func() string { return "" }
	unconnected := t.TempDir()
	t.Setenv("OLIVARES_UPGRADE_TOKEN", "")

	zypperPresent = func() bool { return true }
	step := switchStepFor(installPackage, unconnected)
	if step.Command != "sudo olivares activate" || step.ConsoleAction {
		t.Fatalf("zypper step = %+v, want `sudo olivares activate` and no button", step)
	}
	for _, never := range []string{"OLIVARES_UPGRADE_TOKEN", "--target", "license connect start"} {
		if strings.Contains(step.Then, never) {
			t.Errorf("zypper step %q says %q: `olivares activate` needs only the activation key", step.Then, never)
		}
	}

	zypperPresent = func() bool { return false }
	step = switchStepFor(installPackage, unconnected)
	if step.Command != "" || strings.Contains(step.Then, "--target") || !strings.Contains(step.Then, "binary archive") {
		t.Fatalf("apk/pacman step = %+v, want no command for the package's file and the archive route", step)
	}
}

// A licensed build running from the Community package's file (a server swapped before this release) is told the way
// out when it upgrades: the package switch, `sudo olivares activate`.
func TestLicensedBuildOnTheCommunityPackageIsToldTheWayOut(t *testing.T) {
	previousEdition := thisEdition
	t.Cleanup(func() { thisEdition = previousEdition })
	thisEdition.name = "enterprise"
	ownedPaths(t, "/usr/bin/olivares")

	err := refuseReplacingPackageFile("/usr/bin/olivares", &upgradeOptions{enterprise: true, edition: "business"}, true)
	if err == nil || exitcode.From(err) != exitcode.Usage {
		t.Fatalf("err = %v, want a usage refusal", err)
	}
	for _, want := range []string{"Community package's file", "next package update would put Olivares AI Community back", "Run: sudo olivares activate"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal %q does not say %q", err, want)
		}
	}
}

// `olivares activate` run by a licensed build swapped over the Community package's file switches the package, with a
// key and, from a stored activation, without one; a licensed build on its own package reloads as before.
func TestActivateSwitchesThePackageUnderALicensedBuildOnTheCommunityPackage(t *testing.T) {
	testKey := strings.Join([]string{"OAI", "SWP11", "SWP22", "SWP33", "SWP44", "SWP55"}, "-")
	srv := httptest.NewServer(activationtest.New(map[string]string{testKey: license.EditionBusiness}))
	defer srv.Close()

	previousEdition, origInstallKind, origGeteuid := thisEdition, activateInstallKind, activateGeteuid
	origSwitch, origSwapped := runActivateEditionSwitch, runsFromCommunityPackage
	t.Cleanup(func() {
		thisEdition, activateInstallKind, activateGeteuid = previousEdition, origInstallKind, origGeteuid
		runActivateEditionSwitch, runsFromCommunityPackage = origSwitch, origSwapped
	})
	thisEdition.name = "enterprise"
	activateInstallKind = func() string { return installPackage }
	activateGeteuid = func() int { return 0 }
	t.Setenv(activation.EnvBaseURL, srv.URL)

	run := func(t *testing.T, dataDir, stdin string, args []string) (bool, string, error) {
		t.Helper()
		switched := false
		runActivateEditionSwitch = func(context.Context, string, bool) (editionswitch.Result, error) {
			switched = true
			return editionswitch.Result{Status: activation.EditionSwitchStatus{
				Phase: activation.SwitchPhaseDone, Edition: license.EditionBusiness, Message: "Licensed package active on this server.",
			}}, nil
		}
		var stdout, stderr bytes.Buffer
		cmd := &cobra.Command{Use: "activate"}
		cmd.SetContext(context.Background())
		cmd.SetIn(strings.NewReader(stdin))
		cmd.SetOut(&stdout)
		cmd.SetErr(&stderr)
		err := runActivateCmd(cmd, args, false, dataDir, "")
		return switched, stdout.String() + stderr.String(), err
	}
	newDir := func(t *testing.T) string {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, activation.PublicSubdir), 0o755); err != nil {
			t.Fatal(err)
		}
		return dir
	}

	t.Run("swapped: the key activates and switches the package", func(t *testing.T) {
		runsFromCommunityPackage = func() bool { return true }
		dir := newDir(t)
		switched, out, err := run(t, dir, testKey+"\n", []string{"-"})
		if err != nil || !switched {
			t.Fatalf("activate on a swapped server: switched=%v err=%v\n%s", switched, err, out)
		}
		// Then, with the activation stored, the same command with no key finishes the switch again.
		switched, out, err = run(t, dir, "", nil)
		if err != nil || !switched || !strings.Contains(out, "no key needed") {
			t.Fatalf("activate with no key on a swapped, activated server: switched=%v err=%v\n%s", switched, err, out)
		}
	})

	t.Run("on its own package: no switch, a reload", func(t *testing.T) {
		runsFromCommunityPackage = func() bool { return false }
		switched, out, err := run(t, newDir(t), testKey+"\n", []string{"-"})
		if err != nil || switched {
			t.Fatalf("activate on olivares-business: switched=%v err=%v\n%s", switched, err, out)
		}
	})
}
