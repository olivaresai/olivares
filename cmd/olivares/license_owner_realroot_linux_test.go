// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
)

const (
	realRootLicenseStageEnv = "OLIVARES_TEST_REAL_ROOT_LICENSE_STAGE"
	realRootLicenseDirEnv   = "OLIVARES_TEST_REAL_ROOT_LICENSE_DIR"
	realRootLicenseUmaskEnv = "OLIVARES_TEST_REAL_ROOT_LICENSE_UMASK"
	realRootLicenseReadyEnv = "OLIVARES_TEST_REAL_ROOT_LICENSE_READY"
)

func init() {
	switch os.Getenv(realRootLicenseStageEnv) {
	case "root-hold-lock":
		os.Exit(runRealRootLicenseHoldLockChild())
	case "service-renew":
		os.Exit(runRealRootLicenseServiceRenewChild(os.Getenv(realRootLicenseDirEnv)))
	case "service-expect-eacces":
		os.Exit(runRealRootLicenseServiceExpectEACCESChild(os.Getenv(realRootLicenseDirEnv)))
	case "service-read-license":
		os.Exit(runRealRootLicenseServiceReadLicenseChild(os.Getenv(realRootLicenseDirEnv)))
	case "repair-cli":
		root := newRootCmd()
		root.SetArgs(os.Args[1:])
		if err := root.Execute(); err != nil {
			fmt.Fprintf(os.Stderr, "repair-cli failed: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
}

func runRealRootLicenseHoldLockChild() int {
	dir := os.Getenv(realRootLicenseDirEnv)
	ready := os.Getenv(realRootLicenseReadyEnv)
	mask, err := strconv.ParseInt(os.Getenv(realRootLicenseUmaskEnv), 8, 32)
	if err != nil {
		fmt.Fprintf(os.Stderr, "bad umask: %v\n", err)
		return 2
	}
	syscall.Umask(int(mask))
	rel, err := activation.Serialize(context.Background(), dir, nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Serialize: %v\n", err)
		return 3
	}
	defer rel()
	err = activation.Update(dir, func(tx *activation.Tx) error {
		if err := tx.WriteLicense("real-root-license-blob\n"); err != nil {
			return err
		}
		return tx.WriteState(&activation.RefreshState{
			Schema:       activation.RefreshStateSchema,
			InstanceID:   "inst_realroot_01",
			RefreshToken: "ort_realroot_01",
			RefreshAfter: time.Now().UTC().Add(12 * time.Hour),
			Edition:      "business",
			State:        activation.StateActive,
		})
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Update: %v\n", err)
		return 4
	}
	// Signal parent that we hold the lock and have written the files; wait to be SIGKILLed.
	if err := os.WriteFile(ready, []byte("held\n"), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "ready write: %v\n", err)
		return 5
	}
	time.Sleep(30 * time.Second)
	return 0
}

func runRealRootLicenseServiceRenewChild(dir string) int {
	if os.Geteuid() != realRootServiceAccountID || os.Getegid() != realRootServiceGroupID {
		fmt.Fprintf(os.Stderr, "unexpected creds uid=%d gid=%d\n", os.Geteuid(), os.Getegid())
		return 2
	}
	rel, err := activation.Serialize(context.Background(), dir, nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "service Serialize failed: %v\n", err)
		return 3
	}
	defer rel()
	if err := activation.Update(dir, func(tx *activation.Tx) error {
		if tx.ReadErr != nil || tx.State == nil || tx.State.RefreshToken != "ort_realroot_01" {
			return fmt.Errorf("unexpected state err=%v st=%+v", tx.ReadErr, tx.State)
		}
		st := *tx.State
		st.RefreshToken = "ort_realroot_02"
		return tx.WriteState(&st)
	}); err != nil {
		fmt.Fprintf(os.Stderr, "service Update failed: %v\n", err)
		return 4
	}
	fmt.Println("SERVICE-RENEW-OK")
	return 0
}

func runRealRootLicenseServiceExpectEACCESChild(dir string) int {
	if os.Geteuid() != realRootServiceAccountID || os.Getegid() != realRootServiceGroupID {
		fmt.Fprintf(os.Stderr, "unexpected creds uid=%d gid=%d\n", os.Geteuid(), os.Getegid())
		return 2
	}
	_, err := activation.Serialize(context.Background(), dir, nil)
	if err == nil {
		fmt.Fprintln(os.Stderr, "expected Serialize EACCES on root-owned 0600 lock, got nil")
		return 3
	}
	if !errors.Is(err, fs.ErrPermission) || !strings.Contains(err.Error(), "chown") {
		fmt.Fprintf(os.Stderr, "expected permission error with chown diagnostic, got: %v\n", err)
		return 4
	}
	fmt.Println("SERVICE-EACCES-DIAG-OK")
	return 0
}

func runRealRootLicenseServiceReadLicenseChild(dir string) int {
	if os.Geteuid() != realRootServiceAccountID || os.Getegid() != realRootServiceGroupID {
		fmt.Fprintf(os.Stderr, "unexpected creds uid=%d gid=%d\n", os.Geteuid(), os.Getegid())
		return 2
	}
	src, err := resolveLicense("", dir, func(string) string { return "" })
	if err != nil {
		fmt.Fprintf(os.Stderr, "service resolveLicense failed: %v\n", err)
		return 3
	}
	if !strings.Contains(strings.TrimSpace(src.Blob), ".") || len(strings.TrimSpace(src.Blob)) < 80 {
		fmt.Fprintf(os.Stderr, "unexpected license blob %q\n", src.Blob)
		return 4
	}
	fmt.Println("SERVICE-READ-LICENSE-OK")
	return 0
}

func makeRealRootValidChannelToken(t *testing.T, priv ed25519.PrivateKey) string {
	t.Helper()
	now := time.Now().UTC().Unix()
	claims, err := json.Marshal(activation.ChannelTokenClaims{
		Version:   2,
		Subject:   "inst_realroot_01",
		LicenseID: "lic_realroot_01",
		Set:       "business",
		IssuedAt:  now - 60,
		ExpiresAt: now + 3600,
	})
	if err != nil {
		t.Fatal(err)
	}
	sig := ed25519.Sign(priv, claims)
	enc := base64.RawURLEncoding
	return activation.ChannelTokenPrefix + enc.EncodeToString(claims) + "." + enc.EncodeToString(sig)
}

func makeRealRootValidTrustDoc(t *testing.T, pub ed25519.PublicKey) []byte {
	t.Helper()
	kid, err := license.KeyID(pub)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{
		"schema": license.TrustDocumentSchema,
		"keys": []map[string]any{{
			"kid":        kid,
			"public_key": base64.StdEncoding.EncodeToString(pub),
			"state":      string(license.KeyStateCurrent),
			"epoch":      1,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return append(raw, '\n')
}

// TestRealRootLicenseLockAndPreStartOwnershipRepair verifies B1 and A1 with real kernel UID 0 and
// unprivileged service account 64042:64043 inside a user namespace (zero ownership mocks):
//   - Under umask 0027 and 0077, a root holder SIGKILLed mid-activation leaves lock files owned by
//     the engine account with mode 0644, and the engine account's renewal succeeds.
//   - Pre-existing root-owned 0600 lock files fail with an actionable chown diagnostic for the
//     engine account and heal on the next root command.
//   - The systemd ExecStartPre=+ repair script fixes root-owned product license/lock files without
//     touching install-manifest.json, symlinks, hard-linked files, or unrelated files.
func TestRealRootLicenseLockAndPreStartOwnershipRepair(t *testing.T) {
	if os.Getenv(realRootLicenseStageEnv) == "root-runner" {
		if os.Geteuid() != 0 {
			if err := syscall.Setresgid(0, 0, 0); err != nil {
				t.Fatalf("setresgid(0): %v", err)
			}
			if err := syscall.Setresuid(0, 0, 0); err != nil {
				t.Fatalf("setresuid(0): %v", err)
			}
		}
		executeRealRootLicenseAssertions(t)
		return
	}
	if os.Geteuid() == 0 {
		executeRealRootLicenseAssertions(t)
		return
	}

	testPattern := "^TestRealRootLicenseLockAndPreStartOwnershipRepair$"
	if exec.Command("sudo", "-n", "true").Run() == nil {
		cmd := exec.Command("sudo", "-n",
			"env", realRootLicenseStageEnv+"=root-runner",
			os.Args[0], "-test.run="+testPattern, "-test.v", "-test.count=1",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("sudo real-root license test failed: %v\n%s", err, out)
		}
		if !bytes.Contains(out, []byte("REAL-ROOT-LICENSE-OK")) {
			t.Fatalf("sudo real-root license test did not complete:\n%s", out)
		}
		return
	}

	newuidmap, errU := exec.LookPath("newuidmap")
	newgidmap, errG := exec.LookPath("newgidmap")
	u, errUsr := user.Current()
	uidStr := strconv.Itoa(os.Getuid())
	uname := uidStr
	if errUsr == nil && u.Username != "" {
		uname = u.Username
	}
	subUStart, subUCount, okU := parseSubIDRange("/etc/subuid", uname, uidStr)
	subGStart, subGCount, okG := parseSubIDRange("/etc/subgid", uname, strconv.Itoa(os.Getgid()))
	if errU != nil || errG != nil || !okU || !okG {
		t.Skip("neither sudo -n nor newuidmap subordinate IDs available on this host")
	}

	syncR, syncW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer syncR.Close()

	shPath, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(shPath, "-c", `read _ <&3; exec "$0" "$@"`,
		os.Args[0], "-test.run="+testPattern, "-test.v", "-test.count=1",
	)
	cmd.Env = append(os.Environ(), realRootLicenseStageEnv+"=root-runner")
	cmd.ExtraFiles = []*os.File{syncR}
	cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWUSER}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		syncW.Close()
		t.Fatalf("start CLONE_NEWUSER root-runner: %v", err)
	}
	pidStr := strconv.Itoa(cmd.Process.Pid)
	if mapOut, err := exec.Command(newuidmap, pidStr,
		"0", strconv.Itoa(os.Getuid()), "1",
		"1", strconv.Itoa(subUStart), strconv.Itoa(subUCount),
	).CombinedOutput(); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		syncW.Close()
		t.Fatalf("newuidmap: %v (%s)", err, mapOut)
	}
	if mapOut, err := exec.Command(newgidmap, pidStr,
		"0", strconv.Itoa(os.Getgid()), "1",
		"1", strconv.Itoa(subGStart), strconv.Itoa(subGCount),
	).CombinedOutput(); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		syncW.Close()
		t.Fatalf("newgidmap: %v (%s)", err, mapOut)
	}
	_, _ = syncW.Write([]byte("\n"))
	syncW.Close()

	if err := cmd.Wait(); err != nil {
		t.Fatalf("real-root license child failed: %v\n%s", err, out.String())
	}
	if !bytes.Contains(out.Bytes(), []byte("REAL-ROOT-LICENSE-OK")) {
		t.Fatalf("real-root license child did not complete:\n%s", out.String())
	}
}

func runAsServiceAccount(t *testing.T, workRoot, svcBin, svcTmp, svcHome, stage, dir string) string {
	t.Helper()
	cmd := exec.Command(svcBin, "-test.run=^$")
	cmd.Dir = workRoot
	cmd.Env = append(os.Environ(),
		"TMPDIR="+svcTmp,
		"HOME="+svcHome,
		realRootLicenseStageEnv+"="+stage,
		realRootLicenseDirEnv+"="+dir,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Credential: &syscall.Credential{
			Uid:    realRootServiceAccountID,
			Gid:    realRootServiceGroupID,
			Groups: []uint32{realRootServiceGroupID},
		},
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("service-account stage %s failed: %v\n%s", stage, err, out)
	}
	return string(out)
}

func executeRealRootLicenseAssertions(t *testing.T) {
	t.Helper()
	workRoot, err := os.MkdirTemp("/tmp", "olivares-realroot-lic-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(workRoot) })
	if err := os.Chmod(workRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	selfExe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	svcBin := filepath.Join(workRoot, "olivares-svc.bin")
	srcExe, err := os.Open(selfExe)
	if err != nil {
		t.Fatal(err)
	}
	dstExe, err := os.OpenFile(svcBin, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		_ = srcExe.Close()
		t.Fatal(err)
	}
	_, copyErr := io.Copy(dstExe, srcExe)
	_ = srcExe.Close()
	if cerr := dstExe.Close(); copyErr != nil || cerr != nil {
		t.Fatalf("copy test binary to %s: %v / %v", svcBin, copyErr, cerr)
	}
	svcTmp := filepath.Join(workRoot, "svc-tmp")
	svcHome := filepath.Join(workRoot, "svc-home")
	for _, d := range []string{svcTmp, svcHome} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(d, realRootServiceAccountID, realRootServiceGroupID); err != nil {
			t.Fatal(err)
		}
	}

	// 1. B1: root killed with SIGKILL under umask 0027 and 0077 leaves lock files owned by engine
	//    account with mode 0644; engine account then renews cleanly.
	for _, umaskStr := range []string{"0027", "0077"} {
		dir := filepath.Join(workRoot, "data-umask-"+umaskStr)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(dir, realRootServiceAccountID, realRootServiceGroupID); err != nil {
			t.Fatal(err)
		}
		ready := filepath.Join(workRoot, "ready-"+umaskStr)
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(),
			realRootLicenseStageEnv+"=root-hold-lock",
			realRootLicenseDirEnv+"="+dir,
			realRootLicenseUmaskEnv+"="+umaskStr,
			realRootLicenseReadyEnv+"="+ready,
		)
		var childOut bytes.Buffer
		child.Stdout = &childOut
		child.Stderr = &childOut
		if err := child.Start(); err != nil {
			t.Fatalf("start root-hold-lock: %v", err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(ready); err == nil {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if _, err := os.Stat(ready); err != nil {
			_ = child.Process.Kill()
			_ = child.Wait()
			t.Fatalf("root-hold-lock did not become ready under umask %s: %s", umaskStr, childOut.String())
		}
		// Kill abruptly with SIGKILL while holding the lock.
		_ = child.Process.Kill()
		_ = child.Wait()

		for _, name := range []string{activation.RequestLockFile, activation.ActivationLockFile} {
			info, err := os.Lstat(filepath.Join(dir, name))
			if err != nil {
				t.Fatalf("umask %s lstat %s: %v", umaskStr, name, err)
			}
			st := info.Sys().(*syscall.Stat_t)
			if st.Uid != realRootServiceAccountID || st.Gid != realRootServiceGroupID {
				t.Fatalf("umask %s %s owner = %d:%d, want %d:%d", umaskStr, name, st.Uid, st.Gid, realRootServiceAccountID, realRootServiceGroupID)
			}
			if info.Mode().Perm() != 0o644 {
				t.Fatalf("umask %s %s mode = %04o, want 0644", umaskStr, name, info.Mode().Perm())
			}
		}
		if out := runAsServiceAccount(t, workRoot, svcBin, svcTmp, svcHome, "service-renew", dir); !strings.Contains(out, "SERVICE-RENEW-OK") {
			t.Fatalf("umask %s service renewal unexpected output: %s", umaskStr, out)
		}
	}

	// 2. B1: pre-existing root-owned 0600 lock files fail with diagnostic for engine account,
	//    then heal automatically on next root command.
	healDir := filepath.Join(workRoot, "data-heal")
	if err := os.MkdirAll(healDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(healDir, realRootServiceAccountID, realRootServiceGroupID); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{activation.RequestLockFile, activation.ActivationLockFile} {
		if err := os.WriteFile(filepath.Join(healDir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if out := runAsServiceAccount(t, workRoot, svcBin, svcTmp, svcHome, "service-expect-eacces", healDir); !strings.Contains(out, "SERVICE-EACCES-DIAG-OK") {
		t.Fatalf("expected EACCES diagnostic before heal: %s", out)
	}
	rel, err := activation.Serialize(context.Background(), healDir, nil)
	if err != nil {
		t.Fatalf("root Serialize heal: %v", err)
	}
	if err := activation.Update(healDir, func(tx *activation.Tx) error {
		return tx.WriteState(&activation.RefreshState{
			Schema:       activation.RefreshStateSchema,
			InstanceID:   "inst_realroot_01",
			RefreshToken: "ort_realroot_01",
			RefreshAfter: time.Now().UTC().Add(12 * time.Hour),
			Edition:      "business",
			State:        activation.StateActive,
		})
	}); err != nil {
		rel()
		t.Fatalf("root Update heal: %v", err)
	}
	rel()
	if out := runAsServiceAccount(t, workRoot, svcBin, svcTmp, svcHome, "service-renew", healDir); !strings.Contains(out, "SERVICE-RENEW-OK") {
		t.Fatalf("expected service renewal to succeed after root heal: %s", out)
	}

	// 3. B2: openLockFile as real root MUST refuse hard-linked files (nlink != 1) and non-empty
	//    files (e.g. a renamed root-owned install-manifest.json) BEFORE chown/chmod.
	{
		// PROBE2A_OPENLOCK_HARDLINK
		b2HardDir := filepath.Join(workRoot, "data-b2-hardlink")
		if err := os.MkdirAll(b2HardDir, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(b2HardDir, realRootServiceAccountID, realRootServiceGroupID); err != nil {
			t.Fatal(err)
		}
		secretReq := filepath.Join(workRoot, "b2-root-secret-req")
		secretAct := filepath.Join(workRoot, "b2-root-secret-act")
		for _, p := range []string{secretReq, secretAct} {
			if err := os.WriteFile(p, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Link(secretReq, filepath.Join(b2HardDir, activation.RequestLockFile)); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(secretAct, filepath.Join(b2HardDir, activation.ActivationLockFile)); err != nil {
			t.Fatal(err)
		}
		if rel, err := activation.Serialize(context.Background(), b2HardDir, nil); err == nil {
			rel()
			t.Fatal("B2 PROBE2A: Serialize succeeded on hard-linked activation.request.lock")
		}
		if err := activation.Update(b2HardDir, func(*activation.Tx) error { return nil }); err == nil {
			t.Fatal("B2 PROBE2A: Update succeeded on hard-linked activation.lock")
		}
		for _, p := range []string{secretReq, secretAct} {
			info, err := os.Lstat(p)
			if err != nil {
				t.Fatal(err)
			}
			st := info.Sys().(*syscall.Stat_t)
			if st.Uid != 0 || st.Gid != 0 || info.Mode().Perm() != 0o600 {
				t.Fatalf("B2 PROBE2A: hardlink target %s changed to %d:%d %04o, want 0:0 0600", p, st.Uid, st.Gid, info.Mode().Perm())
			}
		}

		// PROBE2B_OPENLOCK_MANIFEST
		b2ManDir := filepath.Join(workRoot, "data-b2-manifest")
		if err := os.MkdirAll(b2ManDir, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(b2ManDir, realRootServiceAccountID, realRootServiceGroupID); err != nil {
			t.Fatal(err)
		}
		manifestBody := []byte(`{"schema":"olivares.ai/local-install/v2","package":"olivares"}` + "\n")
		reqVictim := filepath.Join(b2ManDir, activation.RequestLockFile)
		actVictim := filepath.Join(b2ManDir, activation.ActivationLockFile)
		for _, p := range []string{reqVictim, actVictim} {
			if err := os.WriteFile(p, manifestBody, 0o640); err != nil {
				t.Fatal(err)
			}
		}
		if rel, err := activation.Serialize(context.Background(), b2ManDir, nil); err == nil {
			rel()
			t.Fatal("B2 PROBE2B: Serialize succeeded on non-empty renamed install-manifest.json")
		}
		if err := activation.Update(b2ManDir, func(*activation.Tx) error { return nil }); err == nil {
			t.Fatal("B2 PROBE2B: Update succeeded on non-empty renamed install-manifest.json")
		}
		for _, p := range []string{reqVictim, actVictim} {
			info, err := os.Lstat(p)
			if err != nil {
				t.Fatal(err)
			}
			st := info.Sys().(*syscall.Stat_t)
			if st.Uid != 0 || st.Gid != 0 || info.Mode().Perm() != 0o640 {
				t.Fatalf("B2 PROBE2B: renamed manifest %s changed to %d:%d %04o, want 0:0 0640", p, st.Uid, st.Gid, info.Mode().Perm())
			}
		}
	}

	// 4. A1/B1: systemd ExecStartPre=+ invocation (`/usr/bin/env <binary> __repair-license-owner
	//    --data-dir=<dir>`) fixes valid root-owned product license/state/lock files and defeats ALL
	//    privilege-escalation attacks: renamed install-manifest.json (to lock or license or any
	//    listed name), leaf symlinks at listed names (N5), intermediate directory symlinks
	//    (public/connect), hardlinks (nlink=2) even with valid content, and unrelated root files.
	unitRaw, err := os.ReadFile(filepath.Join("..", "..", "packaging", "service", "systemd.service"))
	if err != nil {
		t.Fatalf("read systemd.service: %v", err)
	}
	var preStartLine string
	for _, line := range strings.Split(string(unitRaw), "\n") {
		if strings.HasPrefix(line, "ExecStartPre=+/usr/bin/env ") {
			preStartLine = strings.TrimPrefix(line, "ExecStartPre=+")
			break
		}
	}
	preFields := strings.Fields(preStartLine)
	if len(preFields) != 4 || preFields[0] != "/usr/bin/env" || preFields[1] != "@BINARY@" ||
		preFields[2] != "__repair-license-owner" || preFields[3] != "--data-dir=@DATA_DIR@" {
		t.Fatalf("could not extract /usr/bin/env ExecStartPre from packaging/service/systemd.service: %q", preStartLine)
	}
	// Create a tiny executable shim that invokes our test binary in repair-cli stage, so we run
	// the exact ExecStartPre=+ `/usr/bin/env` invocation verbatim.
	repairShim := filepath.Join(workRoot, "olivares-repair-shim")
	shimBody := fmt.Sprintf("#!/bin/sh\nexport %s=repair-cli\nexec %q \"$@\"\n", realRootLicenseStageEnv, os.Args[0])
	if err := os.WriteFile(repairShim, []byte(shimBody), 0o755); err != nil {
		t.Fatal(err)
	}
	runPreStart := func(targetDir string) {
		t.Helper()
		args := make([]string, 0, len(preFields)-1)
		for _, f := range preFields[1:] {
			f = strings.ReplaceAll(f, "@BINARY@", repairShim)
			f = strings.ReplaceAll(f, "@DATA_DIR@", targetDir)
			args = append(args, f)
		}
		if out, err := exec.Command(preFields[0], args...).CombinedOutput(); err != nil {
			t.Fatalf("ExecStartPre %q failed on %s: %v\n%s", preStartLine, targetDir, err, out)
		}
	}

	pub, priv := trustTestKey(0xB1)
	validLicBlob := trustTestCredential(t, priv, "dep_prestart", 1, time.Now()) + "\n"
	validRefresh, err := json.Marshal(activation.RefreshState{
		Schema:       activation.RefreshStateSchema,
		InstanceID:   "inst_realroot_01",
		RefreshToken: "ort_realroot_01",
		RefreshAfter: time.Now().UTC().Add(12 * time.Hour),
		Edition:      "business",
		State:        activation.StateActive,
	})
	if err != nil {
		t.Fatal(err)
	}
	validChannel := makeRealRootValidChannelToken(t, priv) + "\n"
	validTrust := makeRealRootValidTrustDoc(t, pub)
	validFP := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\n"
	validEntManifest := `{"version":"` + activationManifestVersion + `","entries":[]}` + "\n"
	validDoorbell := time.Now().UTC().Format(time.RFC3339Nano) + "\n"
	validConnectState := `{"schema":"` + connectStateSchema + `","endpoint":"https://example.invalid"}` + "\n"
	validConnectID := `{"schema":"` + connectIdentitySchema + `","kid":"k1","public_key":"pk","seed":"sd"}` + "\n"
	validOTAToken := "ota_bearer_token_abc123.def456\n"

	// 4a. Valid root-owned product files are repaired to 64042:64043; install-manifest.json and
	//     unrelated root files remain 0:0.
	preDir := filepath.Join(workRoot, "data-prestart")
	for _, d := range []string{preDir, filepath.Join(preDir, activation.PublicSubdir), filepath.Join(preDir, connectDirName)} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(d, realRootServiceAccountID, realRootServiceGroupID); err != nil {
			t.Fatal(err)
		}
	}
	validFixtures := map[string][]byte{
		activation.LicenseFile:             []byte(validLicBlob),
		activation.RefreshStateFile:        append(validRefresh, '\n'),
		activation.ChannelCredentialFile:   []byte(validChannel),
		activation.RequestLockFile:         nil,
		activation.ActivationLockFile:      nil,
		activation.InstanceFingerprintFile: []byte(validFP),
		licenseTrustFileName:               validTrust,
		activationManifestFile:             []byte(validEntManifest),
		filepath.Join(activation.PublicSubdir, activation.LicenseChangedFile): []byte(validDoorbell),
		filepath.Join(connectDirName, connectStateFileName):                   []byte(validConnectState),
		filepath.Join(connectDirName, connectIdentityFileName):                []byte(validConnectID),
		filepath.Join(connectDirName, connectTokenFileName):                   []byte(validOTAToken),
		filepath.Join(connectDirName, connectLockFileName):                    nil,
	}
	for rel, body := range validFixtures {
		if err := os.WriteFile(filepath.Join(preDir, rel), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, untouched := range []string{"install-manifest.json", "unrelated-root-file"} {
		if err := os.WriteFile(filepath.Join(preDir, untouched), []byte(`{"schema":"olivares.ai/local-install/v2"}`+"\n"), 0o640); err != nil {
			t.Fatal(err)
		}
	}

	runPreStart(preDir)

	for rel := range validFixtures {
		info, err := os.Lstat(filepath.Join(preDir, rel))
		if err != nil {
			t.Fatalf("lstat %s after prestart: %v", rel, err)
		}
		st := info.Sys().(*syscall.Stat_t)
		if st.Uid != realRootServiceAccountID || st.Gid != realRootServiceGroupID {
			t.Fatalf("%s owner after ExecStartPre = %d:%d, want %d:%d", rel, st.Uid, st.Gid, realRootServiceAccountID, realRootServiceGroupID)
		}
		if (rel == activation.RequestLockFile || rel == activation.ActivationLockFile) && info.Mode().Perm() != 0o644 {
			t.Fatalf("%s mode after ExecStartPre = %04o, want 0644", rel, info.Mode().Perm())
		}
		if rel == filepath.Join(connectDirName, connectLockFileName) && info.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode after ExecStartPre = %04o, want 0600", rel, info.Mode().Perm())
		}
	}
	for _, untouched := range []string{"install-manifest.json", "unrelated-root-file"} {
		info, err := os.Lstat(filepath.Join(preDir, untouched))
		if err != nil {
			t.Fatal(err)
		}
		st := info.Sys().(*syscall.Stat_t)
		if st.Uid != 0 || st.Gid != 0 || info.Mode().Perm() != 0o640 {
			t.Fatalf("%s changed to %d:%d %04o, must remain 0:0 0640", untouched, st.Uid, st.Gid, info.Mode().Perm())
		}
	}
	if out := runAsServiceAccount(t, workRoot, svcBin, svcTmp, svcHome, "service-read-license", preDir); !strings.Contains(out, "SERVICE-READ-LICENSE-OK") {
		t.Fatalf("engine account could not read license.key after ExecStartPre: %s", out)
	}

	// 4b. PROBE3_EXECSTARTPRE_MANIFEST: renaming root-owned install-manifest.json to ANY of the
	//     15 listed filenames (activation.lock, license.key, activation-refresh.json, etc.) MUST
	//     NOT chown or chmod it.
	manifestAttackDir := filepath.Join(workRoot, "data-attack-manifest")
	for _, d := range []string{manifestAttackDir, filepath.Join(manifestAttackDir, activation.PublicSubdir), filepath.Join(manifestAttackDir, connectDirName)} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(d, realRootServiceAccountID, realRootServiceGroupID); err != nil {
			t.Fatal(err)
		}
	}
	manifestBytes := []byte(`{"schema":"olivares.ai/local-install/v2","package":"olivares","version":"1.0.2"}` + "\n")
	for _, entry := range repairLicenseEntries {
		p := filepath.Join(manifestAttackDir, entry.subdir, entry.name)
		if err := os.WriteFile(p, manifestBytes, 0o640); err != nil {
			t.Fatal(err)
		}
	}
	runPreStart(manifestAttackDir)
	for _, entry := range repairLicenseEntries {
		p := filepath.Join(manifestAttackDir, entry.subdir, entry.name)
		info, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		st := info.Sys().(*syscall.Stat_t)
		if st.Uid != 0 || st.Gid != 0 || info.Mode().Perm() != 0o640 {
			t.Fatalf("B1 PROBE3: renamed install-manifest.json at %s/%s changed to %d:%d %04o, must remain 0:0 0640",
				entry.subdir, entry.name, st.Uid, st.Gid, info.Mode().Perm())
		}
	}

	// 4c. N5 + B1: leaf symlinks at listed names, hardlinks (nlink=2) with valid content, and
	//     intermediate directory symlinks (public, connect) pointing outside dataDir MUST NEVER
	//     chown or chmod outside root targets.
	linkAttackDir := filepath.Join(workRoot, "data-attack-links")
	if err := os.MkdirAll(linkAttackDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(linkAttackDir, realRootServiceAccountID, realRootServiceGroupID); err != nil {
		t.Fatal(err)
	}
	outsideDir := filepath.Join(workRoot, "outside-root-dir")
	if err := os.MkdirAll(outsideDir, 0o700); err != nil {
		t.Fatal(err)
	}
	outsideLic := filepath.Join(outsideDir, "secret-license")
	outsideLock := filepath.Join(outsideDir, "secret-empty")
	outsideTrust := filepath.Join(outsideDir, "secret-trust")
	outsideDoorbell := filepath.Join(outsideDir, activation.LicenseChangedFile)
	outsideConnState := filepath.Join(outsideDir, connectStateFileName)
	outsideConnLock := filepath.Join(outsideDir, connectLockFileName)
	for p, body := range map[string][]byte{
		outsideLic:       []byte(validLicBlob),
		outsideLock:      nil,
		outsideTrust:     validTrust,
		outsideDoorbell:  []byte(validDoorbell),
		outsideConnState: []byte(validConnectState),
		outsideConnLock:  nil,
	} {
		if err := os.WriteFile(p, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Leaf symlinks at actual listed names (N5).
	if err := os.Symlink(outsideLic, filepath.Join(linkAttackDir, activation.LicenseFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideLock, filepath.Join(linkAttackDir, activation.ActivationLockFile)); err != nil {
		t.Fatal(err)
	}
	// Hardlinks (nlink=2) at listed names with valid content.
	if err := os.Link(outsideTrust, filepath.Join(linkAttackDir, licenseTrustFileName)); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outsideLock, filepath.Join(linkAttackDir, activation.RequestLockFile)); err != nil {
		t.Fatal(err)
	}
	// Intermediate directory symlinks for public/ and connect/ (B1 vector 3).
	if err := os.Symlink(outsideDir, filepath.Join(linkAttackDir, activation.PublicSubdir)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(linkAttackDir, connectDirName)); err != nil {
		t.Fatal(err)
	}

	runPreStart(linkAttackDir)

	for _, target := range []string{outsideLic, outsideLock, outsideTrust, outsideDoorbell, outsideConnState, outsideConnLock} {
		info, err := os.Lstat(target)
		if err != nil {
			t.Fatal(err)
		}
		st := info.Sys().(*syscall.Stat_t)
		if st.Uid != 0 || st.Gid != 0 || info.Mode().Perm() != 0o600 {
			t.Fatalf("B1 link/dir-symlink attack: %s changed to %d:%d %04o, must remain 0:0 0600", target, st.Uid, st.Gid, info.Mode().Perm())
		}
	}

	fmt.Println("REAL-ROOT-LICENSE-OK")
}
