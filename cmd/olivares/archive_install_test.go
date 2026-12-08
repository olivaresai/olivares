// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/license"
)

// ARCH-PKG-MISDETECT, the walk's reproducer: the tutorial's archive install places the binary at
// the package path (/usr/bin/olivares) and no package owns it (`dpkg -S` exit 1). `license install`
// and `license status` called it a package install and gave the apt step; it is an archive
// install, whose step is `olivares upgrade --edition <asked>`, and the upgrade is not refused.
func TestAnArchiveInstallAtThePackagePathIsAnArchiveInstall(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	oldPath, oldIn, oldAppliance, oldWSL := installedPackageBinary, inContainer, isApplianceInstall, isWSLInstall
	t.Cleanup(func() {
		installedPackageBinary, inContainer, isApplianceInstall, isWSLInstall = oldPath, oldIn, oldAppliance, oldWSL
	})
	installedPackageBinary = exe // the binary sits exactly where the packages put theirs
	inContainer = func() bool { return false }
	isApplianceInstall = func() bool { return false }
	isWSLInstall = func() bool { return false }
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	// No fake of the package manager: this host's own dpkg, rpm, apk or pacman is asked about the
	// test binary, which no package owns (none present answers the same). The test therefore
	// compiles and runs unchanged on a tree without the fix, where it is red.

	if got := installKind(); got != installBinary {
		t.Fatalf("installKind() = %q, want %q: no package owns the binary", got, installBinary)
	}
	step := withEdition(switchStepFor(installKind(), t.TempDir()), license.EditionEngineer)
	if step.Install != installBinary || step.Command != "olivares upgrade --edition engineer" {
		t.Fatalf("step = %+v, want the archive install's `olivares upgrade --edition engineer`", step)
	}
	if strings.Contains(step.Command, "apt") || strings.Contains(step.Then, "Business") {
		t.Fatalf("step = %+v names the package route or Business to an Engineer archive install", step)
	}

	hermeticUpgradeEnv(t)
	dataDir := t.TempDir()
	installDevLicense(t, dataDir)
	_, err = runUpgradeCmd(t, "--edition=engineer", "--data-dir", dataDir, "--pubkey", ephemeralPubkey(t), "--yes", "--timeout", "3s")
	if err != nil && strings.Contains(err.Error(), "refusing to replace") {
		t.Fatalf("the archive install's upgrade was refused as a package's: %v", err)
	}
}
