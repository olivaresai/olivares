// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/internal/activationtest"
	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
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
		// The initial edition-switch.status MUST already be written BEFORE ringing the doorbell,
		// and license.changed MUST NOT have been touched before it.
		statusAtTrigger = activation.ReadEditionSwitchStatus(dir)
		if licenseChangedCalls != 0 {
			t.Errorf("notifyLicenseChanged was called %d times before edition-switch.request", licenseChangedCalls)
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
		t.Fatalf("expected inst_ InstanceID for audit metadata, got %q", res.InstanceID)
	}
	if reqCalls != 1 {
		t.Fatalf("expected exactly 1 edition-switch.request doorbell, got %d", reqCalls)
	}
	if licenseChangedCalls != 0 {
		t.Fatalf("expected 0 license.changed touches on 1-click Community package switch, got %d", licenseChangedCalls)
	}
	if statusAtTrigger == nil || statusAtTrigger.Phase != activation.SwitchPhaseChecking || statusAtTrigger.Edition != license.EditionBusiness {
		t.Fatalf("edition-switch.status at doorbell time = %+v, want phase=checking edition=business", statusAtTrigger)
	}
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
		t.Fatalf("after async s.restart(), status = %+v, want phase=%q (must not write done while old Community binary drains)", sw, activation.SwitchPhaseRestarting)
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

func TestReadEditionSwitchStatusSearchOnlyPublicDirAndSymlinkRefusal(t *testing.T) {
	t.Run("reads status when public directory allows search without read", func(t *testing.T) {
		dataDir := t.TempDir()
		pubDir := filepath.Join(dataDir, activation.PublicSubdir)
		if err := os.MkdirAll(pubDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := activation.WriteEditionSwitchStatus(dataDir, activation.EditionSwitchStatus{
			Phase:     activation.SwitchPhaseFailed,
			Edition:   license.EditionBusiness,
			Message:   "this host stores its data in PostgreSQL without --admin-dsn",
			ErrorCode: "pg_snapshot_prereq",
		}); err != nil {
			t.Fatal(err)
		}
		// Mode 0111 models SELinux olivares_engine_public_t:dir { search } without { read }.
		if err := os.Chmod(pubDir, 0o111); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(pubDir, 0o755) })

		got := readEditionSwitchStatus(dataDir)
		if got == nil {
			t.Fatal("readEditionSwitchStatus returned nil on search-only public dir")
		}
		if got.Phase != activation.SwitchPhaseFailed || !strings.Contains(got.Message, "--admin-dsn") {
			t.Fatalf("got status %+v, want failed with --admin-dsn message", got)
		}
	})

	t.Run("refuses symlinked public directory and symlinked status file", func(t *testing.T) {
		outside := t.TempDir()
		realStatus := filepath.Join(outside, activation.EditionSwitchStatusFile)
		if err := os.WriteFile(realStatus, []byte(`{"phase":"done","edition":"business"}`), 0o644); err != nil {
			t.Fatal(err)
		}

		// Symlinked public directory.
		d1 := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(d1, activation.PublicSubdir)); err != nil {
			t.Fatal(err)
		}
		if got := readEditionSwitchStatus(d1); got != nil {
			t.Fatalf("symlinked public/ returned %+v, want nil", got)
		}

		// Symlinked status file inside real public directory.
		d2 := t.TempDir()
		pub2 := filepath.Join(d2, activation.PublicSubdir)
		if err := os.MkdirAll(pub2, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(realStatus, filepath.Join(pub2, activation.EditionSwitchStatusFile)); err != nil {
			t.Fatal(err)
		}
		if got := readEditionSwitchStatus(d2); got != nil {
			t.Fatalf("symlinked edition-switch.status returned %+v, want nil", got)
		}
	})
}

// ActivateLicenseKey supersedes OLIVARES_LICENSE_PATH and OLIVARES_LICENSE seeds (matching
// resolveLicense) while still refusing when an explicit --license flag outranks the data dir.
func TestActivateLicenseKeyAllowedUnderEnvSeedRefusedUnderFlag(t *testing.T) {
	testKey := strings.Join([]string{"OAI", "ENV01", "ENV02", "ENV03", "ENV04", "ENV05"}, "-")
	srv := httptest.NewServer(activationtest.New(map[string]string{testKey: license.EditionBusiness}))
	defer srv.Close()

	origInstallKind := licenseActivationInstallKind
	origTouchChanged := touchLicenseChangedNotify
	t.Cleanup(func() {
		licenseActivationInstallKind = origInstallKind
		touchLicenseChangedNotify = origTouchChanged
	})
	licenseActivationInstallKind = func() string { return installContainer }
	touchLicenseChangedNotify = func(string) error { return nil }

	seedFile := filepath.Join(t.TempDir(), "seed.lic")
	if err := os.WriteFile(seedFile, []byte("seed-blob\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Explicit --license flag still refuses with ErrLicenseManagedExternally.
	flagDir := t.TempDir()
	flagHolder := newLicenseHolder(license.DefaultPublicKey(), licenseSource{Kind: licenseSourceFlag, Path: seedFile}, time.Now, discardLogger())
	flagSvc := newLicenseService(flagHolder, nil, flagDir, seedFile, func(k string) string {
		if k == activation.EnvBaseURL {
			return srv.URL
		}
		return ""
	}, "enterprise", discardLogger())
	if _, err := flagSvc.ActivateLicenseKey(context.Background(), testKey, false); !errors.Is(err, api.ErrLicenseManagedExternally) {
		t.Fatalf("ActivateLicenseKey with --license flag err = %v, want ErrLicenseManagedExternally", err)
	}

	// OLIVARES_LICENSE_PATH seed allows key activation and resolves to the renewed data-dir file.
	envDir := t.TempDir()
	getenv := func(k string) string {
		switch k {
		case activation.EnvBaseURL:
			return srv.URL
		case "OLIVARES_LICENSE_PATH":
			return seedFile
		default:
			return ""
		}
	}
	envHolder := newLicenseHolder(license.DefaultPublicKey(), licenseSource{Kind: licenseSourceEnvPath, Path: seedFile}, time.Now, discardLogger())
	envSvc := newLicenseService(envHolder, nil, envDir, "", getenv, "enterprise", discardLogger())
	res, err := envSvc.ActivateLicenseKey(context.Background(), testKey, false)
	if err != nil {
		t.Fatalf("ActivateLicenseKey with OLIVARES_LICENSE_PATH failed: %v", err)
	}
	if res.Result != "activated" || !res.Finished {
		t.Fatalf("unexpected result under OLIVARES_LICENSE_PATH: %+v", res)
	}
	src, err := resolveLicense("", envDir, getenv)
	if err != nil || src.Kind != licenseSourceDataDir {
		t.Fatalf("after activation resolveLicense = %+v, %v; want data-dir", src, err)
	}
}
