// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/activationtest"
	"github.com/olivaresai/olivares/cmd/olivares/internal/dataowner"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
)

// These tests read and write the activation manifest as Olivares AI Business 1.0.0 and 1.0.1
// wrote it, with nothing but what those releases knew, so they run unchanged on the code from
// before the way back to Community was fixed: there they fail, here they pass.

// wayBackManifest writes the manifest a Business server left: the add-ons the license turned on
// by itself (written by the licensed defaults, as 1.0.0 did) and, with byHand, one an operator
// turned on afterwards with `olivares enterprise enable hook-firewall`.
func wayBackManifest(t *testing.T, dir string, byHand bool) {
	t.Helper()
	cfg := filepath.Join(dir, "enterprise-activation.d")
	entries := []map[string]any{
		{"addon": "server-tool-egress", "env": "OLIVARES_SERVERTOOL_EGRESS_CONFIG", "value": filepath.Join(cfg, "server-tool-egress.json"), "state": "active"},
		{"addon": "tool-pinning", "env": "OLIVARES_TOOL_PIN_CONFIG", "value": filepath.Join(cfg, "tool-pinning.json"), "state": "active"},
		{"addon": "retention-governor", "env": "OLIVARES_RETENTION_GOVERNOR_CONFIG", "value": filepath.Join(cfg, "retention-governor.json"), "state": "active"},
	}
	preset, by := "licensed-defaults", "system:licensed-defaults"
	if byHand {
		entries = append(entries, map[string]any{"addon": "hook-firewall", "env": "OLIVARES_HOOK_FIREWALL_CONFIG", "value": filepath.Join(cfg, "hook-firewall.json"), "state": "active"})
		preset, by = "hook-firewall", "root"
	}
	b, err := json.MarshalIndent(map[string]any{"version": "olivares.enterprise.activation.v1", "preset": preset, "updated_by": by, "updated_at": "2026-12-01T10:00:00Z", "entries": entries}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "enterprise-activation.json"), append(b, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func wayBackLicenseOff(t *testing.T) {
	t.Helper()
	clearBusinessProtectionEnv(t)
	for _, k := range []string{"OLIVARES_LICENSE", "OLIVARES_LICENSE_PATH", "OLIVARES_PDP_ENGINE"} {
		t.Setenv(k, "")
	}
}

// A Community start on the data a Business server left after its license is gone starts: the
// add-ons the license turned on by itself are not the operator's, and they go with the license.
func TestWayBackCommunityStartsOnTheDataALicenseLeft(t *testing.T) {
	wayBackLicenseOff(t)
	dir := t.TempDir()
	wayBackManifest(t, dir, false)
	if _, err := bootAsEdition(t, "community", true, dir); err != nil {
		t.Fatalf("Community start on the data a released license left = %v (exit %d), want it to start", err, exitcode.From(err))
	}
	m, err := LoadActivationManifest(dir)
	if err != nil || len(m.Entries) != 0 {
		t.Fatalf("manifest after the start = %+v (%v), want what the license turned on off", m, err)
	}
}

// An operator's own add-on stays, and the refusal names it with the command that turns it off,
// never a placeholder.
func TestWayBackRefusalNamesTheOperatorsAddonAndItsCommand(t *testing.T) {
	wayBackLicenseOff(t)
	dir := t.TempDir()
	wayBackManifest(t, dir, true)
	_, err := bootAsEdition(t, "community", true, dir)
	if err == nil || exitcode.From(err) != exitcode.Edition {
		t.Fatalf("Community start with an operator's add-on = %v (exit %d), want the Edition refusal", err, exitcode.From(err))
	}
	if strings.Contains(err.Error(), "<preset>") {
		t.Errorf("the refusal names a placeholder instead of a command: %v", err)
	}
	// A manifest 1.0.0 or 1.0.1 wrote does not say which entries the license added once an
	// operator changed it: every add-on in it is the operator's, and the command names them all.
	for _, want := range []string{"`sudo olivares enterprise disable ", "hook-firewall", "server-tool-egress", " --data-dir " + shellQuote(dir) + " --yes`"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal %q does not name %q", err, want)
		}
	}
}

// `olivares deactivate` says, in one sentence, which add-ons the license had turned on and are now
// off, and turns them off.
func TestWayBackDeactivateTurnsOffWhatTheLicenseTurnedOn(t *testing.T) {
	wayBackLicenseOff(t)
	key := strings.Join([]string{"OAI", "WAY11", "WAY22", "WAY33", "WAY44", "WAY55"}, "-")
	srv := httptest.NewServer(activationtest.New(map[string]string{key: license.EditionBusiness}))
	defer srv.Close()
	t.Setenv(activation.EnvBaseURL, srv.URL)
	dir := t.TempDir()
	act, err := activation.NewClient(srv.URL, "1.0.2").Activate(context.Background(), activation.ActivateRequest{
		Key:         key,
		Fingerprint: "fp-wayback-1",
		Hostname:    "host",
		Version:     "1.0.2",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := activation.WriteRefreshState(dir, &activation.RefreshState{InstanceID: act.InstanceID, RefreshToken: act.RefreshToken, Edition: license.EditionBusiness, State: activation.StateActive}); err != nil {
		t.Fatal(err)
	}
	wayBackManifest(t, dir, false)
	var stdout bytes.Buffer
	cmd := &cobra.Command{Use: "deactivate"}
	cmd.SetContext(context.Background())
	cmd.SetIn(strings.NewReader(key + "\n"))
	cmd.SetOut(&stdout)
	cmd.SetErr(&bytes.Buffer{})
	if err := runDeactivateCmd(cmd, []string{"-"}, dir, ""); err != nil {
		t.Fatalf("deactivate = %v", err)
	}
	if want := "now off: retention-governor, server-tool-egress, tool-pinning"; !strings.Contains(stdout.String(), want) {
		t.Errorf("deactivate said %q, want %q", stdout.String(), want)
	}
	if m, err := LoadActivationManifest(dir); err != nil || len(m.Entries) != 0 {
		t.Fatalf("manifest after deactivate = %+v (%v), want what the license turned on off", m, err)
	}
}

// A root command that cannot give the new manifest to the service's account leaves the previous
// manifest in place, which the service reads: before the fix, the new file was renamed into place
// first and given at the end, so a failure (or a kill) in between left a file of root's, mode
// 0600, and the Community start refused with «permission denied».
func TestWayBackManifestNotGivenIsNotPublished(t *testing.T) {
	dir := t.TempDir()
	wayBackManifest(t, dir, true)
	before, err := os.ReadFile(filepath.Join(dir, "enterprise-activation.json"))
	if err != nil {
		t.Fatal(err)
	}
	refused := errors.New("chown refused")
	t.Cleanup(dataowner.SetTestHost(dataowner.Host{
		AsRoot:   func() bool { return true },
		DirOwner: func(string) (int, int, error) { return 64042, 64043, nil },
		Give:     func(*os.Root, string, int, int) error { return refused },
	}))
	m, err := LoadActivationManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	m.Preset = "full"
	err = SaveActivationManifest(dir, m, time.Now())
	after, rerr := os.ReadFile(filepath.Join(dir, "enterprise-activation.json"))
	if rerr != nil {
		t.Fatal(rerr)
	}
	if err != nil && !bytes.Equal(before, after) {
		t.Fatalf("the write failed (%v) but its manifest, which the service's account was not given, is in place", err)
	}
}
