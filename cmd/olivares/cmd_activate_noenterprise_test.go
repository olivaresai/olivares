// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"bytes"
	"context"
	"errors"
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

// The package switch that `olivares activate` chains runs only from a Community build
// (cmd_activate.go: willDirectSwitch); a licensed build is already the licensed package and
// reloads the service instead, so these cases are compiled into the Community build alone.

func TestRunActivateCmdPackageDoesNotTouchLicenseChangedBeforeSwitchAndHandlesSkipped(t *testing.T) {
	testKey := strings.Join([]string{"OAI", "CLI11", "CLI22", "CLI33", "CLI44", "CLI55"}, "-")
	srv := httptest.NewServer(activationtest.New(map[string]string{testKey: license.EditionBusiness}))
	defer srv.Close()

	origInstallKind := activateInstallKind
	origGeteuid := activateGeteuid
	origSwitch := runActivateEditionSwitch
	t.Cleanup(func() {
		activateInstallKind = origInstallKind
		activateGeteuid = origGeteuid
		runActivateEditionSwitch = origSwitch
	})

	activateInstallKind = func() string { return installPackage }
	activateGeteuid = func() int { return 0 }
	t.Setenv(activation.EnvBaseURL, srv.URL)

	t.Run("success does not pre-touch license.changed and prints active message", func(t *testing.T) {
		dataDir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dataDir, activation.PublicSubdir), 0o755); err != nil {
			t.Fatal(err)
		}
		switchCalled := false
		runActivateEditionSwitch = func(_ context.Context, dir string, _ bool) (editionswitch.Result, error) {
			switchCalled = true
			if _, err := os.Stat(filepath.Join(dir, activation.PublicSubdir, activation.LicenseChangedFile)); !os.IsNotExist(err) {
				t.Errorf("license.changed exists before direct runLiveEditionSwitch (err=%v)", err)
			}
			return editionswitch.Result{
				Status: activation.EditionSwitchStatus{
					Phase:   activation.SwitchPhaseDone,
					Edition: license.EditionBusiness,
					Message: "Licensed package active on this server.",
				},
			}, nil
		}

		var stdout, stderr bytes.Buffer
		cmd := &cobra.Command{Use: "activate"}
		cmd.SetContext(context.Background())
		cmd.SetIn(strings.NewReader(testKey + "\n"))
		cmd.SetOut(&stdout)
		cmd.SetErr(&stderr)

		if err := runActivateCmd(cmd, []string{"-"}, false, dataDir, ""); err != nil {
			t.Fatalf("runActivateCmd failed: %v", err)
		}
		if !switchCalled {
			t.Fatal("expected runActivateEditionSwitch to be called")
		}
		if !strings.Contains(stdout.String(), "Olivares AI Business is active on this server.") {
			t.Fatalf("stdout = %q, want active sentence", stdout.String())
		}
	})

	t.Run("contended lock (Skipped=true) fails non-zero instead of silent exit 0", func(t *testing.T) {
		dataDir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dataDir, activation.PublicSubdir), 0o755); err != nil {
			t.Fatal(err)
		}
		runActivateEditionSwitch = func(context.Context, string, bool) (editionswitch.Result, error) {
			return editionswitch.Result{Skipped: true}, nil
		}

		var stdout, stderr bytes.Buffer
		cmd := &cobra.Command{Use: "activate"}
		cmd.SetContext(context.Background())
		cmd.SetIn(strings.NewReader(testKey + "\n"))
		cmd.SetOut(&stdout)
		cmd.SetErr(&stderr)

		err := runActivateCmd(cmd, []string{"-"}, false, dataDir, "")
		if err == nil {
			t.Fatal("runActivateCmd exited 0 when another switch held the lock (Skipped=true)")
		}
		if got := exitcode.From(err); got != exitcode.Conflict {
			t.Fatalf("exit code = %d, want Conflict (%d); err=%v", got, exitcode.Conflict, err)
		}
	})

	t.Run("a channel with only an older paid package fails with the switch's sentence and keeps the activation", func(t *testing.T) {
		dataDir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dataDir, activation.PublicSubdir), 0o755); err != nil {
			t.Fatal(err)
		}
		refusal := "The entitled package channel offers olivares-business 1.0.0, older than the Olivares AI Community 1.0.2 this server runs. Nothing was changed."
		runActivateEditionSwitch = func(context.Context, string, bool) (editionswitch.Result, error) {
			return editionswitch.Result{Status: activation.EditionSwitchStatus{
				Phase:     activation.SwitchPhaseFailed,
				Edition:   license.EditionBusiness,
				ErrorCode: activation.SwitchErrPaidPackageOlder,
				Message:   refusal,
			}}, errors.New(refusal)
		}

		var stdout, stderr bytes.Buffer
		cmd := &cobra.Command{Use: "activate"}
		cmd.SetContext(context.Background())
		cmd.SetIn(strings.NewReader(testKey + "\n"))
		cmd.SetOut(&stdout)
		cmd.SetErr(&stderr)

		err := runActivateCmd(cmd, []string{"-"}, false, dataDir, "")
		if err == nil || !strings.Contains(err.Error(), refusal) || strings.Contains(err.Error(), "Next step") || !strings.Contains(err.Error(), "once that release is published, and not before") {
			t.Fatalf("runActivateCmd = %v, want the switch's refusal and no next step: repeating it cannot help yet", err)
		}
		if got := exitcode.From(err); got != 1 {
			t.Fatalf("exit code = %d, want 1 as for any switch failure", got)
		}
		if strings.Contains(stdout.String(), "is active on this server") {
			t.Fatalf("stdout claims the edition is active after a refusal: %q", stdout.String())
		}
		// The activation stays: a later `sudo olivares activate` (no key) or the path unit completes it.
		for _, name := range []string{"license.key", activation.ChannelCredentialFile, activation.RefreshStateFile} {
			if _, err := os.Stat(filepath.Join(dataDir, name)); err != nil {
				t.Fatalf("%s not kept after the refusal: %v", name, err)
			}
		}
	})
}
