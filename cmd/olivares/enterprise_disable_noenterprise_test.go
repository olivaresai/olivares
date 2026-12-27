// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A server moved to Olivares AI Community (`dnf swap`, `apt install` of the Community package)
// whose operator had turned on Business add-ons does not start, by design, and its refusal names
// the command that turns them off. That command must run with the binary the server now has: the
// Business binary the move removed is not there any more. The Community binary turns the add-ons
// off (it never turns one on), records it for the audit log, and the next start serves.
func TestCommunityTurnsOffTheAddOnsAnOperatorTurnedOnInBusiness(t *testing.T) {
	dir := t.TempDir()
	manifest := ActivationManifest{
		Version: activationManifestVersion,
		Entries: []ActivationEntry{
			{Addon: "threatintel", Env: "OLIVARES_THREATINTEL_CONFIG", Value: filepath.Join(dir, "threatintel.json"), State: ActivationActive},
			{Addon: "incident-loop", Env: "OLIVARES_INCIDENTLOOP_CONFIG", Value: filepath.Join(dir, "incident.json"), State: ActivationActive},
		},
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ActivationManifestPath(dir), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	refusal := func() error {
		m, err := LoadActivationManifest(dir)
		if err != nil {
			t.Fatal(err)
		}
		getenv, err := environmentWithActivationManifest(dir)
		if err != nil {
			t.Fatal(err)
		}
		return businessActivationRefusal(getenv, func(string) string { return "" }, m, dir)
	}
	before := refusal()
	if before == nil {
		t.Fatal("a Community start over operator-enabled Business add-ons did not refuse")
	}
	remedy := enterpriseDisableCommand([]string{"incident-loop", "threatintel"}, dir)
	if !strings.Contains(before.Error(), "incident-loop") || !strings.Contains(before.Error(), "olivares enterprise disable") {
		t.Fatalf("the refusal does not name the add-ons and the command: %v", before)
	}

	// The remedy, as the refusal prints it, run by this (Community) binary.
	args := strings.Fields(strings.Trim(strings.TrimPrefix(remedy, "`sudo olivares "), "`"))
	stdout, stderr, err := runLeafCLI(t, args...)
	if err != nil {
		t.Fatalf("olivares %s in Community: %v\nstdout: %s\nstderr: %s", strings.Join(args, " "), err, stdout, stderr)
	}
	if !strings.Contains(stdout, "incident-loop") || !strings.Contains(stdout, "threatintel") {
		t.Errorf("the command does not say what it turned off: %s", stdout)
	}
	if err := refusal(); err != nil {
		t.Fatalf("the next Community start still refuses: %v", err)
	}
	journal, err := os.ReadFile(filepath.Join(dir, activationAuditJournalFile))
	if err != nil || !strings.Contains(string(journal), "enterprise.activation.disabled") {
		t.Fatalf("the change was not recorded for the audit log: %q %v", journal, err)
	}

	// It only turns add-ons off: a name that is not on is said, and nothing is turned on.
	if _, _, err := runLeafCLI(t, "enterprise", "enable", "threatintel", "--data-dir", dir, "--yes"); err == nil {
		t.Fatal("the Community binary turned a Business add-on on")
	}
}
