// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package main

import (
	"context"
	"encoding/base64"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
)

// TestRefreshFailureOnUnreadableLockIsRecordedAndShown verifies B1/N3:
// when the engine cannot open activation.request.lock (e.g. left root-owned 0600),
// RefreshOnce records the diagnostic (path, owner, repair command) and license status
// and Settings › Edition both show it.
func TestRefreshFailureOnUnreadableLockIsRecordedAndShown(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can open 0000 files; needs a non-root account")
	}
	_ = answersStandIn(t)
	dir := answersDataDir(t)
	if out, err := runLicenseCmd(t, false, false, dir, answersKey); err != nil {
		t.Fatalf("first activation: %v\n%s", err, out)
	}
	lockPath := filepath.Join(dir, activation.RequestLockFile)
	if err := os.Chmod(lockPath, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(lockPath, 0o644) })

	res, err := askingRefresher(dir).RefreshOnce(context.Background(), true, 0)
	if res.Outcome != activation.RefreshOutcomeUnreachable || res.Reason != "persist_failed" || err == nil {
		t.Fatalf("RefreshOnce = %+v, %v; want unreachable/persist_failed", res, err)
	}
	for _, want := range []string{lockPath, "chown", "chmod 0644"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("RefreshOnce error %q does not contain %q", err.Error(), want)
		}
	}
	if n := strings.Count(err.Error(), "Repair with:"); n != 1 {
		t.Errorf("RefreshOnce error nested LockFailureDiagnostic %d times (want 1): %q", n, err.Error())
	}

	st, ok, rerr := activation.ReadRefreshState(dir)
	if rerr != nil || !ok || st.LastError == "" || !strings.Contains(st.LastErrorDetail, lockPath) {
		t.Fatalf("state did not record lock failure: ok=%v err=%v last_error=%q detail=%q", ok, rerr, st.LastError, st.LastErrorDetail)
	}
	if n := strings.Count(st.LastErrorDetail, "Repair with:"); n != 1 {
		t.Errorf("LastErrorDetail nested LockFailureDiagnostic %d times (want 1): %q", n, st.LastErrorDetail)
	}

	rep := keyActivationReport(dir)
	if failing, _ := rep["refresh_failing"].(bool); !failing {
		t.Fatalf("license status key_activation.refresh_failing = %v, want true (report=%v)", rep["refresh_failing"], rep)
	}
	if msg, _ := rep["message"].(string); !strings.Contains(msg, lockPath) || !strings.Contains(msg, "chown") {
		t.Fatalf("license status message = %q, want path %q and chown repair command", msg, lockPath)
	}

	holder := newDataDirLicenseHolder(dir, licenseSource{Kind: licenseSourceDataDir, Path: licenseDataDirPath(dir)}, time.Now, discardLogger())
	svc := newLicenseService(holder, nil, dir, "", osGetenv, "enterprise", discardLogger())
	status, serr := svc.LicenseStatus(context.Background())
	if serr != nil {
		t.Fatalf("LicenseStatus: %v", serr)
	}
	if status.KeyActivation == nil || !status.KeyActivation.RefreshFailing {
		t.Fatalf("console key_activation = %+v, want RefreshFailing=true", status.KeyActivation)
	}
	if !strings.Contains(status.RenewalDiagnostic, lockPath) || !strings.Contains(status.RenewalDiagnostic, "chown") {
		t.Fatalf("console RenewalDiagnostic = %q, want path %q and chown repair command", status.RenewalDiagnostic, lockPath)
	}

	// N3: a stale prior transient error ("unreachable") in activation-refresh.json must never mask
	// a live unreadable lock file in either CLI `license status` or Settings › Edition.
	t.Run("stale_unreachable_does_not_mask_live_lock_diagnostic", func(t *testing.T) {
		if err := os.Chmod(lockPath, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := activation.Update(dir, func(tx *activation.Tx) error {
			if tx.State == nil {
				return errors.New("missing state")
			}
			next := *tx.State
			next.LastError = "unreachable"
			next.LastErrorDetail = "license service temporarily unreachable"
			return tx.WriteState(&next)
		}); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(lockPath, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(lockPath, 0o644) })

		rep := keyActivationReport(dir)
		if msg, _ := rep["message"].(string); !strings.Contains(msg, lockPath) || !strings.Contains(msg, "chown") {
			t.Fatalf("CLI keyActivationReport masked live lock diagnostic with stale error: %v", rep)
		}
		status, serr := svc.LicenseStatus(context.Background())
		if serr != nil {
			t.Fatalf("LicenseStatus: %v", serr)
		}
		if !strings.Contains(status.RenewalDiagnostic, lockPath) || !strings.Contains(status.RenewalDiagnostic, "chown") {
			t.Fatalf("console RenewalDiagnostic masked live lock diagnostic: %q", status.RenewalDiagnostic)
		}
	})
}

// TestDoctorChecksLicenseAndLockFileOwnership verifies B1: olivares doctor checks that license and
// activation lock files belong to the data directory's account and are readable by it.
func TestDoctorChecksLicenseAndLockFileOwnership(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can open 0000 files")
	}
	o, deps := doctorFixture(t)
	lockPath := filepath.Join(o.dataDir, activation.RequestLockFile)
	if err := os.WriteFile(lockPath, nil, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(lockPath, 0o644) })

	rep, _, err := runDoctor(context.Background(), o, deps)
	if err != nil {
		t.Fatalf("runDoctor: %v", err)
	}
	var found *doctorCheck
	for i := range rep.Checks {
		if rep.Checks[i].Name == "license-files-ownership" {
			found = &rep.Checks[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("doctor report has no license-files-ownership check")
	}
	if found.Status != "fail" || !strings.Contains(found.Detail, activation.RequestLockFile) {
		t.Fatalf("license-files-ownership = %+v, want fail naming %s", *found, activation.RequestLockFile)
	}

	// N4: doctor also checks 0400 readability on license.key and GID matching.
	t.Run("unreadable_license_key_and_gid", func(t *testing.T) {
		if err := os.Chmod(lockPath, 0o644); err != nil {
			t.Fatal(err)
		}
		licPath := filepath.Join(o.dataDir, licenseFileName)
		if err := os.WriteFile(licPath, []byte("blob\n"), 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(licPath, 0o600) })

		chk := doctorLicenseFilesOwnershipCheck(deps, *o, os.Getuid())
		if chk.Status != "fail" || !strings.Contains(chk.Detail, licenseFileName) || !strings.Contains(chk.Remediation, "chmod 0600") {
			t.Fatalf("unreadable license.key check = %+v, want fail with chmod 0600 remediation", chk)
		}

		// Verify doctorFileGID catches a mismatched data-directory GID.
		if err := os.Chmod(licPath, 0o600); err != nil {
			t.Fatal(err)
		}
		mismatchDeps := deps
		mismatchDeps.stat = func(p string) (fs.FileInfo, error) {
			fi, err := os.Stat(p)
			if err != nil {
				return nil, err
			}
			if p == o.dataDir {
				return fakeDoctorUIDGIDInfo{FileInfo: fi, uid: uint32(os.Getuid()), gid: uint32(os.Getgid() + 77)}, nil
			}
			return fi, nil
		}
		gidChk := doctorLicenseFilesOwnershipCheck(mismatchDeps, *o, os.Getuid())
		if gidChk.Status != "fail" || !strings.Contains(gidChk.Detail, "gid=") {
			t.Fatalf("mismatched GID check = %+v, want fail reporting gid mismatch", gidChk)
		}
	})
}

type fakeDoctorUIDGIDInfo struct {
	fs.FileInfo
	uid, gid uint32
}

func (f fakeDoctorUIDGIDInfo) Sys() any {
	return &syscall.Stat_t{Uid: f.uid, Gid: f.gid}
}

// TestSystemdUnitHasPreStartOwnershipRepair verifies A1/B1: both packaging/service/systemd.service
// and packaging/systemd/olivares.service invoke the fd-safe internal `__repair-license-owner`
// helper via `/usr/bin/env <binary> __repair-license-owner --data-dir=<data-dir>` (keeping SELinux
// in `unconfined_service_t` across `execve`, never recursively, never pathname chmod/chown, never
// invoking `/bin/sh`, and rejecting install-manifest.json across every content validator).
func TestSystemdUnitHasPreStartOwnershipRepair(t *testing.T) {
	wantByUnit := []struct {
		rel  string
		line string
	}{
		{
			rel:  filepath.Join("..", "..", "packaging", "service", "systemd.service"),
			line: "ExecStartPre=+/usr/bin/env @BINARY@ __repair-license-owner --data-dir=@DATA_DIR@",
		},
		{
			rel:  filepath.Join("..", "..", "packaging", "systemd", "olivares.service"),
			line: "ExecStartPre=+/usr/bin/env /usr/bin/olivares __repair-license-owner --data-dir=/var/lib/olivares",
		},
	}
	if _, err := os.Stat("/usr/bin/env"); err != nil {
		t.Fatalf("/usr/bin/env unavailable: %v", err)
	}
	for _, tc := range wantByUnit {
		raw, err := os.ReadFile(tc.rel)
		if err != nil {
			t.Fatalf("read %s: %v", tc.rel, err)
		}
		text := string(raw)
		if strings.Contains(text, "ExecStartPre=+/bin/sh") {
			t.Errorf("%s still invokes /bin/sh in ExecStartPre (transitions into confined olivares_t)", tc.rel)
		}
		if strings.Contains(text, "chown -R") || strings.Contains(text, "chmod 0644") {
			t.Errorf("%s uses forbidden shell chown -R or pathname chmod 0644", tc.rel)
		}
		var found string
		for _, line := range strings.Split(text, "\n") {
			if strings.HasPrefix(line, "ExecStartPre=+/usr/bin/env ") {
				found = line
				break
			}
		}
		if found != tc.line {
			t.Errorf("%s ExecStartPre = %q, want %q", tc.rel, found, tc.line)
		}
		fields := strings.Fields(strings.TrimPrefix(found, "ExecStartPre=+"))
		if len(fields) != 4 || fields[0] != "/usr/bin/env" || fields[2] != "__repair-license-owner" ||
			!strings.HasPrefix(fields[3], "--data-dir=") {
			t.Errorf("%s unexpected ExecStartPre fields: %q", tc.rel, fields)
		}
	}
	// Running `__repair-license-owner` as non-root exits 0 safely without changing anything.
	root := newRootCmd()
	root.SetArgs([]string{"__repair-license-owner", "--data-dir", t.TempDir()})
	if err := root.Execute(); err != nil {
		t.Fatalf("__repair-license-owner as non-root failed: %v", err)
	}

	// Content validators must reject install-manifest.json on EVERY non-lock file in the fixed list.
	manifest := []byte(`{"schema":"olivares.ai/local-install/v2","package":"olivares","version":"1.0.2"}` + "\n")
	for _, entry := range repairLicenseEntries {
		if entry.emptyOnly {
			continue
		}
		if entry.validate == nil || entry.validate(manifest) {
			t.Errorf("validator for %s/%s accepted install-manifest.json; must reject", entry.subdir, entry.name)
		}
	}

	// Defense-in-depth: validateOpaqueToken requires at least 16 bytes.
	if validateOpaqueToken([]byte("short-token\n")) || validateOpaqueToken([]byte("123456789012345\n")) {
		t.Errorf("validateOpaqueToken accepted token shorter than 16 bytes")
	}
	if !validateOpaqueToken([]byte("ota_bearer_token_abc123.def456\n")) {
		t.Errorf("validateOpaqueToken rejected valid 30-byte token")
	}
}

// TestResolveLicensePermissionDeniedNamesOwnerAndRepairCommand verifies A1: when the engine still
// cannot read license.key, resolveLicense returns an error naming the file, its owner, and the
// one chown repair command.
func TestResolveLicensePermissionDeniedNamesOwnerAndRepairCommand(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads 0000 files")
	}
	dir := t.TempDir()
	path := licenseDataDirPath(dir)
	if err := os.WriteFile(path, []byte("blob\n"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	_, err := resolveLicense("", dir, func(string) string { return "" })
	if err == nil {
		t.Fatal("expected permission error, got nil")
	}
	if !errors.Is(err, fs.ErrPermission) {
		t.Errorf("error %v does not wrap fs.ErrPermission", err)
	}
	for _, want := range []string{path, "uid", "sudo chown"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("resolveLicense error %q does not contain %q", err.Error(), want)
		}
	}
}

// TestConsoleActivationReturnsLockSentenceInsteadOfInternalError verifies N4: a non-wait lock error
// (e.g. a symlink or unreadable lock file) returns an unreachable result with the CLI's sentence
// instead of a raw error (which the API maps to 500 internal error).
func TestConsoleActivationReturnsLockSentenceInsteadOfInternalError(t *testing.T) {
	_ = answersStandIn(t)
	dir := answersDataDir(t)
	if err := os.Symlink(filepath.Join(dir, "elsewhere"), filepath.Join(dir, activation.RequestLockFile)); err != nil {
		t.Fatal(err)
	}
	holder := newDataDirLicenseHolder(dir, licenseSource{Kind: licenseSourceNone}, time.Now, discardLogger())
	svc := newLicenseService(holder, nil, dir, "", osGetenv, "community", discardLogger())
	res, err := svc.ActivateLicenseKey(context.Background(), answersKey, false)
	if err != nil {
		t.Fatalf("ActivateLicenseKey returned raw error %v (API would answer 500 internal error), want structured result", err)
	}
	if res.Result != "unreachable" || res.ErrorCode != "activation_lock_failed" {
		t.Fatalf("res = %+v, want result=unreachable error_code=activation_lock_failed", res)
	}
	for _, want := range []string{"Could not take this server's activation lock", "Nothing was sent and nothing was changed"} {
		if !strings.Contains(res.Message, want) {
			t.Errorf("res.Message = %q, want %q", res.Message, want)
		}
	}
}

// TestEnterpriseLeaseMutexAndRequestLockNeverInvert verifies N6:
// Enterprise's refreshConnectedCredential holds engineInstanceLease.mu and calls
// changeInstalledLicense (taking activation.request.lock). Meanwhile RefreshOnce and
// InstallLicense take activation.request.lock and then reconcile (which calls into enterprise's
// licenseActiveHere, taking engineInstanceLease.mu). Holding activation.request.lock across
// reconcile/OnReload causes a lock-order inversion (2-minute stall / ErrActivationInProgress).
// Releasing activation.request.lock before reconcile eliminates the inversion completely.
func TestEnterpriseLeaseMutexAndRequestLockNeverInvert(t *testing.T) {
	origWait := activation.RequestWait
	t.Cleanup(func() { activation.RequestWait = origWait })
	activation.RequestWait = 400 * time.Millisecond

	_ = answersStandIn(t)
	dir := answersDataDir(t)
	pub, priv := trustTestKey(0xE6)
	if code, _, out := trustCLI(t, "license", "trust", "set", "--data-dir", dir, "--public-key", base64.StdEncoding.EncodeToString(pub), "--state", "current", "--epoch", "1"); code != exitcode.OK {
		t.Fatalf("trust set: %d %s", code, out)
	}
	blob := trustTestCredential(t, priv, "dep_n6", 1, time.Now())

	var leaseMu sync.Mutex
	origActiveHere := thisEdition.licenseActiveHere
	t.Cleanup(func() { thisEdition.licenseActiveHere = origActiveHere })
	reconcileEntered := make(chan struct{}, 1)
	thisEdition.licenseActiveHere = func(license.Verified, string) bool {
		select {
		case reconcileEntered <- struct{}{}:
		default:
		}
		// Simulate enterprise instanceLeaseState.allowedVerified taking m.mu.
		leaseMu.Lock()
		defer leaseMu.Unlock()
		return true
	}

	holder := newDataDirLicenseHolder(dir, licenseSource{Kind: licenseSourceNone}, time.Now, discardLogger())
	svc := newLicenseService(holder, nil, dir, "", osGetenv, "enterprise", discardLogger())

	// Hold leaseMu as enterprise refreshConnectedCredential does, then let InstallLicense run and
	// enter Reconcile, then call changeInstalledLicense under leaseMu.
	leaseMu.Lock()
	installDone := make(chan error, 1)
	go func() {
		_, err := svc.InstallLicense(context.Background(), blob, true)
		installDone <- err
	}()

	select {
	case <-reconcileEntered:
	case err := <-installDone:
		leaseMu.Unlock()
		t.Fatalf("InstallLicense finished before entering lease check: %v", err)
	case <-time.After(2 * time.Second):
		leaseMu.Unlock()
		t.Fatal("timed out waiting for InstallLicense to reach lease check")
	}

	// Now refreshConnectedCredential (holding leaseMu) calls changeInstalledLicense -> Serialize.
	changeErr := changeInstalledLicense(context.Background(), dir, blob, nil)
	leaseMu.Unlock()

	if changeErr != nil {
		t.Fatalf("lock-order inversion: changeInstalledLicense under leaseMu failed while InstallLicense was reconciling: %v", changeErr)
	}
	if err := <-installDone; err != nil {
		t.Fatalf("InstallLicense failed: %v", err)
	}
}

// TestHelpExitCodesMatchesExit7Contract verifies N7: `olivares help exit-codes` matches exitcode.go
// and the CLI reference for exit 7.
func TestHelpExitCodesMatchesExit7Contract(t *testing.T) {
	got := strings.ReplaceAll(newExitCodesTopic().Long, "\n     ", " ")
	for _, want := range []string{
		"or has already ended at it",
		"`license uninstall` when the license is removed and the add-ons it turned on could not be turned off",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("`olivares help exit-codes` omits %q:\n%s", want, got)
		}
	}
}

// TestConnectStartRepeatsPendingPastThreePollsAndPicksUpApproval verifies A2:
// `olivares license connect start` has no 3-poll cutoff; repeating it 5 times while pending
// (including a transient lost answer on poll 3) keeps the pending request and binds as soon as the
// approval is given in the portal.
func TestConnectStartRepeatsPendingPastThreePollsAndPicksUpApproval(t *testing.T) {
	stub := newConnectStub(t)
	c := newConnectCLI(t, stub)

	code, rep := c.start()
	if code != exitcode.OK || rep["status"] != "approval_pending" {
		t.Fatalf("initial start = %d %v", code, rep)
	}
	reqID := requestIDOf(t, rep)
	idem := c.state().Pending.IdempotencyKey

	// Repeat 4 more times (polls 2..5) to verify there is no 3-poll cutoff.
	for poll := 2; poll <= 5; poll++ {
		code, rep = c.start()
		if code != exitcode.OK || rep["status"] != "approval_pending" || requestIDOf(t, rep) != reqID {
			t.Fatalf("poll %d = %d %v, want approval_pending for %s", poll, code, rep, reqID)
		}
		if got := c.state().Pending; got == nil || got.IdempotencyKey != idem || got.Attempts != poll {
			t.Fatalf("poll %d pending = %+v, want idem %s attempts %d", poll, got, idem, poll)
		}
	}

	// Owner approves after 5 polls; even if the first poll after approval loses the response
	// mid-flight (exit 8 indeterminate), the approval is not lost and the next run binds.
	stub.approve(reqID)
	stub.mu.Lock()
	stub.lose["approved"] = 1
	stub.mu.Unlock()
	code, _ = c.start()
	if code != exitcode.Indeterminate {
		t.Fatalf("poll 6 (transient lost approval answer): exit %d, want %d", code, exitcode.Indeterminate)
	}
	code, rep = c.start()
	if code != exitcode.OK || rep["status"] != "bound" {
		t.Fatalf("after approval following 5 polls + lost answer: exit %d %v, want bound", code, rep)
	}
}

// TestTerminationSignalsIncludeSIGHUP verifies B1/N2: CLI activation/license commands catch SIGHUP
// alongside SIGINT and SIGTERM so a dropped SSH session exits cleanly and releases the lock.
func TestTerminationSignalsIncludeSIGHUP(t *testing.T) {
	sigs := terminationSignals()
	has := func(want os.Signal) bool {
		for _, s := range sigs {
			if s == want {
				return true
			}
		}
		return false
	}
	for _, want := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		if !has(want) {
			t.Errorf("terminationSignals() = %v, missing %v", sigs, want)
		}
	}
}

// TestFirstActivationComputesFingerprintUnderRequestLock verifies N1: on a host without
// /etc/machine-id (a container), neither `olivares activate` nor Settings › Edition creates
// instance-fingerprint before taking activation.request.lock, and two concurrent first
// activations both compute and send the exact same fallback fingerprint.
func TestFirstActivationComputesFingerprintUnderRequestLock(t *testing.T) {
	t.Cleanup(activation.SetTestMachineIDFiles(nil))
	s := answersStandIn(t)
	dir := answersDataDir(t)

	// While another holder owns the request lock, a blocked activation must NOT create
	// instance-fingerprint outside the lock.
	origWait := activation.RequestWait
	t.Cleanup(func() { activation.RequestWait = origWait })
	activation.RequestWait = 50 * time.Millisecond

	release, err := activation.Serialize(context.Background(), dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = runLicenseCmd(t, false, false, dir, answersKey)
	holder := newDataDirLicenseHolder(dir, licenseSource{Kind: licenseSourceNone}, time.Now, discardLogger())
	svc := newLicenseService(holder, nil, dir, "", osGetenv, "community", discardLogger())
	_, _ = svc.ActivateLicenseKey(context.Background(), answersKey, false)
	release()

	fpPath := filepath.Join(dir, activation.InstanceFingerprintFile)
	if _, serr := os.Stat(fpPath); !errors.Is(serr, fs.ErrNotExist) {
		t.Fatalf("instance-fingerprint was created outside activation.Serialize (stat err=%v)", serr)
	}

	// Now run two concurrent first activations (CLI + console) and assert both use the same
	// fingerprint and end with a valid active renewal.
	activation.RequestWait = 5 * time.Second
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = runLicenseCmd(t, false, false, dir, answersKey)
	}()
	go func() {
		defer wg.Done()
		_, _ = svc.ActivateLicenseKey(context.Background(), answersKey, false)
	}()
	wg.Wait()

	fpRaw, err := os.ReadFile(fpPath)
	if err != nil {
		t.Fatalf("instance-fingerprint missing after activations: %v", err)
	}
	wantFP := strings.TrimSpace(string(fpRaw))
	actCount := 0
	for _, r := range s.Requests {
		if r.Path == "/connect/v2/activate" {
			actCount++
			gotFP, _ := r.Body["fingerprint"].(string)
			if gotFP != wantFP {
				t.Errorf("activate request #%d sent fingerprint %q, want %q", actCount, gotFP, wantFP)
			}
		}
	}
	if actCount != 2 {
		t.Fatalf("expected 2 activate requests, got %d", actCount)
	}
	renewsWithItsToken(t, dir)
}
