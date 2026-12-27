// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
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

// A service started with --license keeps the license of that file whatever an activation stores.
// `olivares activate` said «is active on this server» there. It asks the running server, and says
// which file the server uses and what to remove.
func TestActivateSaysWhenTheServerKeepsTheLicenseOfItsFlag(t *testing.T) {
	testKey := strings.Join([]string{"OAI", "FLG11", "FLG22", "FLG33", "FLG44", "FLG55"}, "-")
	service := httptest.NewServer(activationtest.New(map[string]string{testKey: license.EditionBusiness}))
	defer service.Close()
	origInstallKind, origGeteuid, origSwitch := activateInstallKind, activateGeteuid, runActivateEditionSwitch
	t.Cleanup(func() {
		activateInstallKind, activateGeteuid, runActivateEditionSwitch = origInstallKind, origGeteuid, origSwitch
	})
	activateInstallKind = func() string { return installPackage }
	activateGeteuid = func() int { return 0 }
	runActivateEditionSwitch = func(context.Context, string, bool) (editionswitch.Result, error) {
		return editionswitch.Result{Status: activation.EditionSwitchStatus{Phase: activation.SwitchPhaseDone, Edition: license.EditionBusiness}}, nil
	}
	t.Setenv(activation.EnvBaseURL, service.URL)
	const active = "Olivares AI Business is active on this server."

	for _, tc := range []struct {
		name   string
		paid   bool // this build is the licensed one already: no package switch follows
		source func(dataDir string) (kind, path string)
		down   bool
		file   string
		note   bool
	}{
		{name: "a file of its own", source: func(string) (string, string) { return licenseSourceFlag, "/etc/acme/old.key" }, file: "/etc/acme/old.key"},
		{name: "a file of its own, on the licensed build", paid: true, source: func(string) (string, string) { return licenseSourceFlag, "/etc/acme/old.key" }, file: "/etc/acme/old.key"},
		{name: "the data directory, on the licensed build", paid: true, source: func(dir string) (string, string) { return licenseSourceDataDir, licenseDataDirPath(dir) }},
		{name: "the flag names the file the activation writes", source: func(dir string) (string, string) { return licenseSourceFlag, licenseDataDirPath(dir) }},
		{name: "the data directory", source: func(dir string) (string, string) { return licenseSourceDataDir, licenseDataDirPath(dir) }},
		{name: "a file in the environment, which the activation supersedes", source: func(string) (string, string) { return licenseSourceEnvPath, "/etc/acme/old.key" }},
		{name: "a server that does not answer", source: func(string) (string, string) { return "", "" }, down: true, note: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.paid {
				origEdition, origKind := thisEdition, activateInstallKind
				t.Cleanup(func() { thisEdition, activateInstallKind = origEdition, origKind })
				thisEdition.name = license.EditionBusiness
				activateInstallKind = func() string { return installContainer }
			}
			dataDir := t.TempDir()
			if err := os.Chmod(dataDir, 0o700); err != nil {
				t.Fatal(err)
			}
			engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/console/license" || r.Header.Get("Authorization") != "Bearer local-test-credential" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				kind, path := tc.source(dataDir)
				_ = json.NewEncoder(w).Encode(map[string]string{"source": kind, "source_path": path})
			}))
			defer engine.Close()
			if err := writeConsoleState(dataDir, consoleState{
				Version: consoleStateVersion, Listen: strings.TrimPrefix(engine.URL, "http://"), Insecure: true,
			}); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dataDir, localOperatorTokenFile), []byte("local-test-credential\nt_first\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.down {
				engine.Close()
			}

			var stdout, stderr bytes.Buffer
			cmd := &cobra.Command{Use: "activate"}
			cmd.SetContext(context.Background())
			cmd.SetIn(strings.NewReader(testKey + "\n"))
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			err := runActivateCmd(cmd, []string{"-"}, false, dataDir, "")

			if tc.file != "" {
				if exitcode.From(err) != exitcode.Degraded || !strings.Contains(err.Error(), tc.file) || !strings.Contains(err.Error(), "Remove --license") {
					t.Fatalf("activate = %v (exit %d); want exit %d that names %s and the flag to remove", err, exitcode.From(err), exitcode.Degraded, tc.file)
				}
				if strings.Contains(stdout.String(), active) {
					t.Fatalf("it says the edition is active on a server that does not use it:\n%s", stdout.String())
				}
				return
			}
			if err != nil || !strings.Contains(stdout.String(), active) {
				t.Fatalf("activate = %v, stdout %q; want %q", err, stdout.String(), active)
			}
			if got := strings.Contains(stderr.String(), "could not ask the server which license it uses"); got != tc.note {
				t.Fatalf("note about a silent server = %v; want %v:\n%s", got, tc.note, stderr.String())
			}
		})
	}
}
