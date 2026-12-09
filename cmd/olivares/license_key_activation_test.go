// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/cmd/olivares/internal/activationtest"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
	"github.com/olivaresai/olivares/core/license/editionswitch"
)

func TestActivateLicenseKeyPackageWritesStatusBeforeSingleDoorbell(t *testing.T) {
	testKey := strings.Join([]string{"OAI", "TEST1", "TEST2", "TEST3", "TEST4", "TEST5"}, "-")
	srv := httptest.NewServer(activationtest.New(map[string]string{testKey: license.EditionBusiness}))
	defer srv.Close()

	dataDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dataDir, activation.PublicSubdir), 0o755); err != nil {
		t.Fatal(err)
	}

	origInstallKind := licenseActivationInstallKind
	origDetectPM := detectPackageManager
	origPathEnabled := isEditionSwitchPathEnabled
	origTouchReq := touchEditionSwitchRequest
	origTouchChanged := touchLicenseChangedNotify
	t.Cleanup(func() {
		licenseActivationInstallKind = origInstallKind
		detectPackageManager = origDetectPM
		isEditionSwitchPathEnabled = origPathEnabled
		touchEditionSwitchRequest = origTouchReq
		touchLicenseChangedNotify = origTouchChanged
	})

	licenseActivationInstallKind = func() string { return installPackage }
	detectPackageManager = func() string { return pkgManagerApt }
	isEditionSwitchPathEnabled = func() bool { return true }

	licenseChangedCalls := 0
	touchLicenseChangedNotify = func(string) error {
		licenseChangedCalls++
		return nil
	}

	reqCalls := 0
	var statusAtTrigger *activation.EditionSwitchStatus
	touchEditionSwitchRequest = func(dir string, now time.Time) error {
		reqCalls++
		// B2 invariant: initial edition-switch.status MUST already be written BEFORE ringing the doorbell,
		// and license.changed MUST NOT have been touched before it.
		statusAtTrigger = activation.ReadEditionSwitchStatus(dir)
		if licenseChangedCalls != 0 {
			t.Errorf("B2 violation: notifyLicenseChanged was called %d times before edition-switch.request", licenseChangedCalls)
		}
		return activation.TouchEditionSwitchRequest(dir, now)
	}

	holder := newLicenseHolder(license.DefaultPublicKey(), licenseSource{Kind: licenseSourceNone}, time.Now, discardLogger())
	svc := newLicenseService(holder, nil, dataDir, "", func(k string) string {
		if k == activation.EnvBaseURL {
			return srv.URL
		}
		return ""
	}, "community", discardLogger())

	res, err := svc.ActivateLicenseKey(context.Background(), testKey, false)
	if err != nil {
		t.Fatalf("ActivateLicenseKey failed: %v", err)
	}
	if res.Result != "activated" || !res.Switching || res.Finished {
		t.Fatalf("unexpected result: %+v", res)
	}
	if !strings.HasPrefix(res.InstanceID, "inst_") {
		t.Fatalf("expected inst_ InstanceID for SP-5 audit metadata, got %q", res.InstanceID)
	}
	if reqCalls != 1 {
		t.Fatalf("expected exactly 1 edition-switch.request doorbell, got %d", reqCalls)
	}
	if licenseChangedCalls != 0 {
		t.Fatalf("B2 violation: expected 0 license.changed touches on 1-click Community package switch, got %d", licenseChangedCalls)
	}
	if statusAtTrigger == nil || statusAtTrigger.Phase != activation.SwitchPhaseChecking || statusAtTrigger.Edition != license.EditionBusiness {
		t.Fatalf("B2 violation: edition-switch.status at doorbell time = %+v, want phase=checking edition=business", statusAtTrigger)
	}
}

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
				t.Errorf("B2 violation: license.changed exists before direct runLiveEditionSwitch (err=%v)", err)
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
			t.Fatal("B2 violation: runActivateCmd exited 0 when another switch held the lock (Skipped=true)")
		}
		if got := exitcode.From(err); got != exitcode.Conflict {
			t.Fatalf("exit code = %d, want Conflict (%d); err=%v", got, exitcode.Conflict, err)
		}
	})
}

func TestRunStage2BinaryOTALeavesRestartingUntilNewPaidBinaryBoots(t *testing.T) {
	dataDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dataDir, activation.PublicSubdir), 0o755); err != nil {
		t.Fatal(err)
	}

	origUpgrade := runBinaryOTAUpgrade
	origInstallKind := licenseActivationInstallKind
	t.Cleanup(func() {
		runBinaryOTAUpgrade = origUpgrade
		licenseActivationInstallKind = origInstallKind
	})

	runBinaryOTAUpgrade = func(context.Context, string) ([]byte, error) {
		return []byte("staged ok\n"), nil
	}
	licenseActivationInstallKind = func() string { return installBinary }

	restartCalled := false
	restartReason := ""
	svc := &licenseService{
		dataDir: dataDir,
		edition: "community",
		restart: func(reason string) error {
			restartCalled = true
			restartReason = reason
			return nil
		},
	}

	svc.runStage2BinaryOTA(license.EditionBusiness)
	if !restartCalled {
		t.Fatal("expected restart callback to be invoked")
	}
	if restartReason != "edition switch to "+license.EditionBusiness || strings.Contains(strings.ToLower(restartReason), "stage 2") {
		t.Fatalf("restart reason = %q, want %q without internal milestone wording", restartReason, "edition switch to "+license.EditionBusiness)
	}
	sw := activation.ReadEditionSwitchStatus(dataDir)
	if sw == nil || sw.Phase != activation.SwitchPhaseRestarting {
		t.Fatalf("B2 violation: after async s.restart(), status = %+v, want phase=%q (must not write done while old Community binary drains)", sw, activation.SwitchPhaseRestarting)
	}

	// Old Community binary booting/running must not finalize restarting -> done.
	finalizeBinaryOTASwitchStatus(dataDir, "community")
	if sw2 := activation.ReadEditionSwitchStatus(dataDir); sw2 == nil || sw2.Phase != activation.SwitchPhaseRestarting {
		t.Fatalf("Community build must not finalize OTA status: %+v", sw2)
	}

	// Newly started paid binary finalizes restarting -> done cleanly.
	finalizeBinaryOTASwitchStatus(dataDir, "enterprise")
	if sw3 := activation.ReadEditionSwitchStatus(dataDir); sw3 == nil || sw3.Phase != activation.SwitchPhaseDone || sw3.Edition != license.EditionBusiness {
		t.Fatalf("paid binary boot should finalize OTA status to done/business, got %+v", sw3)
	}
}
