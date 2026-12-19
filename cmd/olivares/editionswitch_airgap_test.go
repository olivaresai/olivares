// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"strings"
	"testing"
)

func TestSwitchStepForAirgapEmitsOfflineGuidance(t *testing.T) {
	t.Setenv(airgapEnvKey, "1")

	cases := []struct {
		kind        string
		wantCommand string
	}{
		{installAppliance, "sudo olivares airgap import --bundle <kit.tar.zst> --switch-edition"},
		{installPackage, "sudo olivares airgap import --bundle <kit.tar.zst> --switch-edition"},
		{installWSL, "wsl.exe -d Olivares -u root -- olivares airgap import --bundle <kit.tar.zst> --switch-edition"},
		{installContainer, "olivares airgap mirror --bundle <kit.tar.zst> --registry <private-registry>"},
		{installKubernetes, "olivares airgap mirror --bundle <kit.tar.zst> --registry <private-registry>"},
		{installBinary, "olivares airgap import --bundle <kit.tar.zst> --apply"},
	}

	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			got := switchStepFor(tc.kind, t.TempDir())
			if got.Command != tc.wantCommand {
				t.Errorf("Command = %q, want %q", got.Command, tc.wantCommand)
			}
			if got.ConsoleAction {
				t.Errorf("ConsoleAction = true, want false in air-gap mode")
			}
			if strings.Contains(got.Then, "license connect start") || strings.Contains(got.Command, "license connect") {
				t.Errorf("air-gap guidance must not direct operator to online license connect: cmd=%q then=%q", got.Command, got.Then)
			}
			if strings.Contains(got.Then, "\u2014") || strings.Contains(got.Command, "\u2014") {
				t.Errorf("air-gap guidance must not contain em-dashes: cmd=%q then=%q", got.Command, got.Then)
			}
		})
	}
}

func TestSwitchStepForOnlineAppliancePreservesDefault(t *testing.T) {
	t.Setenv(airgapEnvKey, "")
	t.Setenv("OLIVARES_UPGRADE_TOKEN", "")

	got := switchStepFor(installAppliance, t.TempDir())
	if !strings.Contains(got.Then, "olivares license connect start") {
		t.Errorf("online unconnected appliance guidance should keep connect hint, got %q", got.Then)
	}
}
