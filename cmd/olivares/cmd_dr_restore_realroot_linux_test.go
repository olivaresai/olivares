// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/secure"
)

const (
	realRootRestoreStageEnv  = "OLIVARES_TEST_REAL_ROOT_DR_RESTORE_STAGE"
	realRootRestoreDirEnv    = "OLIVARES_TEST_REAL_ROOT_DR_RESTORE_DIR"
	realRootServiceAccountID = 64042
	realRootServiceGroupID   = 64043
)

func init() {
	switch os.Getenv(realRootRestoreStageEnv) {
	case "service-verify":
		os.Exit(runRealRootServiceVerifyChild(os.Getenv(realRootRestoreDirEnv)))
	}
}

func runRealRootServiceVerifyChild(dataDir string) int {
	if os.Geteuid() != realRootServiceAccountID || os.Getegid() != realRootServiceGroupID {
		fmt.Fprintf(os.Stderr, "unexpected credentials uid=%d gid=%d\n", os.Geteuid(), os.Getegid())
		return 2
	}
	// Negative control: a 0600 file still owned by root:root must be unreadable by uid 64042.
	if _, err := os.ReadFile(filepath.Join(dataDir, "root-only-sentinel")); !errors.Is(err, os.ErrPermission) {
		fmt.Fprintf(os.Stderr, "expected EACCES on root-only-sentinel, got %v\n", err)
		return 3
	}
	// Positive check 1: LoadActivationManifest opens and parses enterprise-activation.json (mode 0600).
	m, err := LoadActivationManifest(dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "LoadActivationManifest as service user failed: %v\n", err)
		return 4
	}
	if m.Preset != "regulated" || len(m.Entries) == 0 {
		fmt.Fprintf(os.Stderr, "unexpected manifest loaded by service user: %+v\n", m)
		return 5
	}
	// Positive check 2: drBoot opens the restored SQLite store and ledger cleanly as service user.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	st, err := drBoot(ctx, drFlags{engineKind: "sqlite", dataDir: dataDir})
	if err != nil {
		fmt.Fprintf(os.Stderr, "drBoot as service user failed: %v\n", err)
		return 6
	}
	_ = st.Close()
	fmt.Println("SERVICE-ACCOUNT-READ-OK")
	return 0
}

func parseSubIDRange(file, username, numericUID string) (start, count int, ok bool) {
	f, err := os.Open(file)
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, ":")
		if len(parts) != 3 {
			continue
		}
		if parts[0] != username && parts[0] != numericUID {
			continue
		}
		s, err1 := strconv.Atoi(parts[1])
		c, err2 := strconv.Atoi(parts[2])
		if err1 == nil && err2 == nil && c >= 65000 {
			return s, c, true
		}
	}
	return 0, 0, false
}

func runRealRootDRRestoreSubtest(t *testing.T) {
	t.Run("real kernel root handover and unprivileged service read", func(t *testing.T) {
		if os.Getenv(realRootRestoreStageEnv) == "root-runner" {
			// Ensure uid 0 / gid 0 inside the namespace or sudo context.
			if os.Geteuid() != 0 {
				if err := syscall.Setresgid(0, 0, 0); err != nil {
					t.Fatalf("setresgid(0): %v", err)
				}
				if err := syscall.Setresuid(0, 0, 0); err != nil {
					t.Fatalf("setresuid(0): %v", err)
				}
			}
			executeRealRootDRRestoreAssertions(t)
			return
		}
		if os.Geteuid() == 0 {
			executeRealRootDRRestoreAssertions(t)
			return
		}

		testPattern := "^TestDRRestoreAsRootGivesWhatItWritesWhereRootsOwnFilesWere$/^real_kernel_root_handover_and_unprivileged_service_read$"
		// Path 1: passwordless sudo when available on the runner.
		if exec.Command("sudo", "-n", "true").Run() == nil {
			cmd := exec.Command("sudo", "-n",
				"env", realRootRestoreStageEnv+"=root-runner",
				os.Args[0], "-test.run="+testPattern, "-test.v", "-test.count=1",
			)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("sudo real-root restore test failed: %v\n%s", err, out)
			}
			if !bytes.Contains(out, []byte("REAL-ROOT-RESTORE-OK")) {
				t.Fatalf("sudo real-root restore test did not complete assertions:\n%s", out)
			}
			return
		}

		// Path 2: unprivileged user namespace with newuidmap/newgidmap subordinate range >= 65000,
		// giving real kernel uid 0 + real mapped uid 64042 / gid 64043 with zero SetTestHost mocks.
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
			if os.Getenv("OLIVARES_TEST_REQUIRE_CONFINEMENT") == "1" {
				t.Fatalf("real-root restore test requires sudo -n or newuidmap/subuid (errU=%v errG=%v okU=%v okG=%v)", errU, errG, okU, okG)
			}
			t.Skip("neither sudo -n nor newuidmap subordinate IDs available on this host")
		}

		syncR, syncW, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer syncR.Close()

		// Wait on sync fd 3 in a tiny wrapper shell or run via /bin/sh reading fd 3 before execing test binary.
		shPath, err := exec.LookPath("sh")
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(shPath, "-c", `read _ <&3; exec "$0" "$@"`,
			os.Args[0], "-test.run="+testPattern, "-test.v", "-test.count=1",
		)
		cmd.Env = append(os.Environ(), realRootRestoreStageEnv+"=root-runner")
		cmd.ExtraFiles = []*os.File{syncR}
		cmd.SysProcAttr = &syscall.SysProcAttr{
			Cloneflags: syscall.CLONE_NEWUSER,
		}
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
			t.Fatalf("real-root restore child failed: %v\n%s", err, out.String())
		}
		if !bytes.Contains(out.Bytes(), []byte("REAL-ROOT-RESTORE-OK")) {
			t.Fatalf("real-root restore child did not complete assertions:\n%s", out.String())
		}
	})
}

func executeRealRootDRRestoreAssertions(t *testing.T) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Fatalf("expected euid 0, got %d", os.Geteuid())
	}
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	clearSealerKeyEnv(t)
	t.Setenv(envExecutionEnvironmentID, "")

	// Create a traversable workspace so uid 64042 can enter targetDataDir without hitting a 0700 parent.
	workRoot, err := os.MkdirTemp("/tmp", "olivares-realroot-dr-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(workRoot) })
	if err := os.Chmod(workRoot, 0o755); err != nil {
		t.Fatal(err)
	}

	srcDir := filepath.Join(workRoot, "src")
	if err := os.MkdirAll(srcDir, 0o700); err != nil {
		t.Fatal(err)
	}
	estateWithAdministrator(t, srcDir)
	if err := SaveActivationManifest(srcDir, &ActivationManifest{
		Preset: "regulated",
		Entries: []ActivationEntry{
			{Addon: "reporting", Env: "OLIVARES_REPORTING_CONFIG", Value: filepath.Join(srcDir, "reporting.json"), State: ActivationActive},
		},
	}, time.Unix(1_800_000_000, 0)); err != nil {
		t.Fatalf("seed source activation manifest: %v", err)
	}

	bundlePath := filepath.Join(workRoot, "olivares-dr.drbundle")
	passPath := filepath.Join(workRoot, "dr.pass")
	if err := os.WriteFile(passPath, []byte("a strong DR passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := runDR(t, "backup", "--data-dir", srcDir, "--engine", "sqlite", "--out", bundlePath, "--passphrase-file", passPath); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}

	targetDir := filepath.Join(workRoot, "var-lib-olivares")
	if err := os.MkdirAll(targetDir, 0o750); err != nil {
		t.Fatal(err)
	}
	seedDataDir(t, targetDir)
	recordConsole(t, targetDir)
	// Hand the initial package data directory to the olivares service account (64042:64043).
	if err := filepath.Walk(targetDir, func(p string, _ os.FileInfo, werr error) error {
		if werr != nil {
			return werr
		}
		return os.Lchown(p, realRootServiceAccountID, realRootServiceGroupID)
	}); err != nil {
		t.Fatalf("chown initial targetDir to service account: %v", err)
	}
	// Plant root-owned package files and a stale root-owned enterprise-activation.json + .tmp,
	// plus public/setup.complete from `sudo olivares first-boot --new-token`.
	if err := os.MkdirAll(filepath.Join(targetDir, "public"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, rootFile := range []string{
		filepath.Join(targetDir, "install-manifest.json"),
		filepath.Join(targetDir, "root-only-sentinel"),
		ActivationManifestPath(targetDir),
		ActivationManifestPath(targetDir) + ".tmp",
	} {
		if err := os.WriteFile(rootFile, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := secure.NewSetupToken(filepath.Join(targetDir, "setup.token")).Consume(); err != nil {
		t.Fatal(err)
	}
	mintLeftoverToken(t, targetDir)

	e := restoreEstate{bundle: bundlePath, pass: passPath, target: targetDir}
	// Run `olivares dr restore` as REAL uid 0 with zero dataowner.SetTestHost mocks!
	out, err := runDR(t, e.howToRestore(t)...)
	if err != nil {
		t.Fatalf("real-root dr restore failed: %v\n%s", err, out)
	}

	// Verify real kernel ownership and mode 0600 on enterprise-activation.json.
	actPath := ActivationManifestPath(targetDir)
	actInfo, err := os.Lstat(actPath)
	if err != nil {
		t.Fatalf("lstat restored enterprise-activation.json: %v", err)
	}
	actStat := actInfo.Sys().(*syscall.Stat_t)
	if actStat.Uid != realRootServiceAccountID || actStat.Gid != realRootServiceGroupID {
		t.Fatalf("enterprise-activation.json kernel owner = %d:%d, want %d:%d", actStat.Uid, actStat.Gid, realRootServiceAccountID, realRootServiceGroupID)
	}
	if actInfo.Mode().Perm() != 0o600 {
		t.Fatalf("enterprise-activation.json mode = %v, want 0600", actInfo.Mode().Perm())
	}

	// Verify standalone SaveActivationManifest as real uid 0 over the same service-owned dataDir
	// also hands the new 0600 file to 64042:64043 (covering `olivares enterprise enable` as root).
	if err := SaveActivationManifest(targetDir, &ActivationManifest{
		Preset: "regulated",
		Entries: []ActivationEntry{
			{Addon: "reporting", Env: "OLIVARES_REPORTING_CONFIG", Value: filepath.Join(targetDir, "reporting.json"), State: ActivationActive},
		},
	}, time.Unix(1_800_000_500, 0)); err != nil {
		t.Fatalf("standalone SaveActivationManifest as real root: %v", err)
	}
	actInfo2, err := os.Lstat(actPath)
	if err != nil {
		t.Fatal(err)
	}
	actStat2 := actInfo2.Sys().(*syscall.Stat_t)
	if actStat2.Uid != realRootServiceAccountID || actStat2.Gid != realRootServiceGroupID || actInfo2.Mode().Perm() != 0o600 {
		t.Fatalf("after standalone SaveActivationManifest as root: owner=%d:%d mode=%v, want %d:%d 0600",
			actStat2.Uid, actStat2.Gid, actInfo2.Mode().Perm(), realRootServiceAccountID, realRootServiceGroupID)
	}

	// Verify root's install-manifest.json stayed owned by uid 0.
	instInfo, err := os.Lstat(filepath.Join(targetDir, "install-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if instStat := instInfo.Sys().(*syscall.Stat_t); instStat.Uid != 0 {
		t.Fatalf("install-manifest.json uid = %d, want 0", instStat.Uid)
	}

	// Copy selfExe into the world-traversable workRoot so uid 64042 can exec it even when GOTMPDIR
	// lives under a 0700 home directory (/home/<user>).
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
	svcCmd := exec.Command(svcBin, "-test.run=^$")
	svcCmd.Dir = workRoot
	svcCmd.Env = append(os.Environ(),
		"TMPDIR="+svcTmp,
		"HOME="+svcHome,
		realRootRestoreStageEnv+"=service-verify",
		realRootRestoreDirEnv+"="+targetDir,
	)
	svcCmd.SysProcAttr = &syscall.SysProcAttr{
		Credential: &syscall.Credential{
			Uid:    realRootServiceAccountID,
			Gid:    realRootServiceGroupID,
			Groups: []uint32{realRootServiceGroupID},
		},
	}
	svcOut, err := svcCmd.CombinedOutput()
	if err != nil || !bytes.Contains(svcOut, []byte("SERVICE-ACCOUNT-READ-OK")) {
		t.Fatalf("service user (uid %d) failed to read restored manifest or boot store: %v\n%s", realRootServiceAccountID, err, svcOut)
	}
	fmt.Println("REAL-ROOT-RESTORE-OK")
}
