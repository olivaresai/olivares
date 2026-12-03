// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/model"
)

type dirEntrySnapshot struct {
	mode fs.FileMode
	size int64
}

func snapshotDirEntries(t *testing.T, root string) map[string]dirEntrySnapshot {
	t.Helper()
	out := map[string]dirEntrySnapshot{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == root {
			return err
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		rel, rerr := filepath.Rel(root, path)
		if rerr != nil {
			return rerr
		}
		out[rel] = dirEntrySnapshot{mode: info.Mode(), size: info.Size()}
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot %s: %v", root, err)
	}
	return out
}

func assertDirUnchanged(t *testing.T, root string, before map[string]dirEntrySnapshot) {
	t.Helper()
	after := snapshotDirEntries(t, root)
	for rel, afterSnap := range after {
		beforeSnap, ok := before[rel]
		if !ok {
			// Opening a WAL-mode SQLite file read-only creates empty -wal/-shm
			// read-index sidecars when the server is stopped; auditVerifyBoot hands
			// those to the data-directory owner via dataowner.Handover. No other
			// file (keys, manifests, temp files, non-empty WAL) may appear.
			if rel == coreStoreFile+"-shm" || (rel == coreStoreFile+"-wal" && afterSnap.size == 0) {
				continue
			}
			t.Errorf("read-only command created unexpected file %q in %s (mode %v, size %d)", rel, root, afterSnap.mode, afterSnap.size)
			continue
		}
		if beforeSnap != afterSnap {
			t.Errorf("read-only command modified %q in %s: before=%+v after=%+v", rel, root, beforeSnap, afterSnap)
		}
	}
	for rel := range before {
		if _, ok := after[rel]; !ok {
			t.Errorf("read-only command removed %q from %s", rel, root)
		}
	}
}

func stubPackageHostPaths(t *testing.T, envFile, dataDir string, units []string) {
	t.Helper()
	origEnv, origData, origUnits := packageEnvFilePath, packageDataDirPath, packageServiceUnitPaths
	packageEnvFilePath = envFile
	packageDataDirPath = dataDir
	packageServiceUnitPaths = units
	t.Cleanup(func() {
		packageEnvFilePath = origEnv
		packageDataDirPath = origData
		packageServiceUnitPaths = origUnits
	})
}

var (
	seededAuditInstallOnce   sync.Once
	seededAuditInstallDir    string
	seededAuditInstallTenant model.TenantID
	seededAuditInstallErr    error
)

func copySeededInstallDir(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == src {
			return err
		}
		rel, rerr := filepath.Rel(src, path)
		if rerr != nil {
			return rerr
		}
		target := filepath.Join(dst, rel)
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		if d.IsDir() {
			return os.MkdirAll(target, info.Mode().Perm())
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		return os.WriteFile(target, data, info.Mode().Perm())
	})
	if err != nil {
		t.Fatalf("copy seeded install %s -> %s: %v", src, dst, err)
	}
}

func seedVerifiedAuditInstall(t *testing.T, dir string) model.TenantID {
	t.Helper()
	seededAuditInstallOnce.Do(func() {
		tmpl, err := os.MkdirTemp("", "olivares-audit-verify-pkg-seed-*")
		if err != nil {
			seededAuditInstallErr = err
			return
		}
		ctx := context.Background()
		prepareCompositionTestBoot(t)
		eng, err := boot(ctx, bootConfig{
			DataDir:  tmpl,
			Engine:   "sqlite",
			Version:  "test",
			Logger:   discardLog(),
			DemoSeed: true,
		})
		if err != nil {
			seededAuditInstallErr = err
			return
		}
		tenant := eng.demoTenant
		if _, ok, err := eng.signer.Checkpoint(ctx, eng.store, tenant); err != nil || !ok {
			_ = eng.Close()
			if err != nil {
				seededAuditInstallErr = err
			} else {
				seededAuditInstallErr = fs.ErrInvalid
			}
			return
		}
		if err := eng.Close(); err != nil {
			seededAuditInstallErr = err
			return
		}
		seededAuditInstallDir = tmpl
		seededAuditInstallTenant = tenant
	})
	if seededAuditInstallErr != nil {
		t.Fatalf("seed install template: %v", seededAuditInstallErr)
	}
	copySeededInstallDir(t, seededAuditInstallDir, dir)
	return seededAuditInstallTenant
}

func runAuditVerifyCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := newAuditCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	cmd.SetArgs(append([]string{"verify"}, args...))
	err := cmd.Execute()
	return out.String(), err
}

func assertAuditVerifyOK(t *testing.T, raw string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("olivares audit verify failed (exit %d): %v\noutput:\n%s", exitcode.From(err), err, raw)
	}
	var rep struct {
		Status string `json:"status"`
		Chain  struct {
			OK      bool  `json:"ok"`
			Checked int64 `json:"checked"`
		} `json:"chain"`
		Checkpoints struct {
			OK    bool `json:"OK"`
			Count int  `json:"Checkpoints"`
		} `json:"checkpoints"`
		EventSigs struct {
			OK     bool  `json:"ok"`
			Events int64 `json:"events"`
			Signed int64 `json:"signed"`
		} `json:"event_sigs"`
	}
	if jerr := json.Unmarshal([]byte(raw), &rep); jerr != nil {
		t.Fatalf("invalid verify JSON: %v\n%s", jerr, raw)
	}
	if rep.Status != "ok" || !rep.Chain.OK || rep.Chain.Checked == 0 || !rep.Checkpoints.OK || rep.Checkpoints.Count == 0 || !rep.EventSigs.OK || rep.EventSigs.Signed == 0 {
		t.Fatalf("unexpected verify report: %+v\nraw:\n%s", rep, raw)
	}
}

func TestAuditVerifyFindsPackageDataDirFromDefaultPath(t *testing.T) {
	host := t.TempDir()
	pkgDir := filepath.Join(host, "var-lib-olivares")
	if err := os.MkdirAll(pkgDir, 0o750); err != nil {
		t.Fatal(err)
	}
	tenant := seedVerifiedAuditInstall(t, pkgDir)

	envFile := filepath.Join(host, "olivares.env")
	if err := os.WriteFile(envFile, []byte("# package defaults\nOLIVARES_EXTRA_ARGS=\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	unitFile := filepath.Join(host, "olivares.service")
	if err := os.WriteFile(unitFile, []byte("[Service]\nExecStart=/usr/bin/olivares serve --data-dir=/var/lib/olivares\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stubPackageHostPaths(t, envFile, pkgDir, []string{unitFile})

	// Empty $HOME/.local/share/olivares, simulating both `sudo -u olivares`
	// (HOME=/var/lib/olivares) and `sudo` (HOME=/root).
	for _, tc := range []struct {
		name string
		home string
	}{
		{name: "service-user-home", home: pkgDir},
		{name: "root-home", home: filepath.Join(host, "root-home")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.MkdirAll(tc.home, 0o700); err != nil {
				t.Fatal(err)
			}
			t.Chdir(t.TempDir())
			t.Setenv("HOME", tc.home)
			t.Setenv("XDG_DATA_HOME", "")
			t.Setenv("OLIVARES_DATA_DIR", "")

			before := snapshotDirEntries(t, pkgDir)
			out, err := runAuditVerifyCLI(t, "--tenant", tenant.String(), "--strict")
			assertAuditVerifyOK(t, out, err)
			assertDirUnchanged(t, pkgDir, before)
		})
	}
}

func TestAuditVerifyFindsPackageDataDirFromEnvFile(t *testing.T) {
	host := t.TempDir()
	customDir := filepath.Join(host, "srv-olivares")
	if err := os.MkdirAll(customDir, 0o750); err != nil {
		t.Fatal(err)
	}
	tenant := seedVerifiedAuditInstall(t, customDir)

	for _, tc := range []struct {
		name    string
		content string
	}{
		{name: "olivares-data-dir", content: "OLIVARES_DATA_DIR=" + customDir + "\n"},
		{name: "extra-args-data-dir", content: "OLIVARES_EXTRA_ARGS=\"--listen=127.0.0.1:8443 --data-dir=" + customDir + "\"\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			envFile := filepath.Join(host, tc.name+".env")
			if err := os.WriteFile(envFile, []byte(tc.content), 0o640); err != nil {
				t.Fatal(err)
			}
			stubPackageHostPaths(t, envFile, filepath.Join(host, "absent-var-lib-olivares"), nil)

			t.Chdir(t.TempDir())
			t.Setenv("HOME", t.TempDir())
			t.Setenv("XDG_DATA_HOME", "")
			t.Setenv("OLIVARES_DATA_DIR", "")

			before := snapshotDirEntries(t, customDir)
			out, err := runAuditVerifyCLI(t, "--tenant", tenant.String(), "--strict")
			assertAuditVerifyOK(t, out, err)
			assertDirUnchanged(t, customDir, before)
		})
	}
}

func TestAuditVerifyExplicitFlagsAndEnvOverridePackageInstall(t *testing.T) {
	host := t.TempDir()
	pkgDir := filepath.Join(host, "pkg-dir")
	envDir := filepath.Join(host, "env-dir")
	flagDir := filepath.Join(host, "flag-dir")
	for _, d := range []string{pkgDir, envDir, flagDir} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	tenant := seedVerifiedAuditInstall(t, pkgDir)
	_ = seedVerifiedAuditInstall(t, envDir)
	_ = seedVerifiedAuditInstall(t, flagDir)

	// Corrupt the package dir's signing key so verification against pkgDir
	// fails; passing verifies that OLIVARES_DATA_DIR and --data-dir actually
	// overrode the packaged installation.
	if err := os.WriteFile(filepath.Join(pkgDir, "audit-signing.key"), []byte("invalid-key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runAuditVerifyCLI(t, "--data-dir", pkgDir, "--tenant", tenant.String(), "--strict"); err == nil {
		t.Fatal("expected trap pkgDir to fail audit verify")
	}

	envFile := filepath.Join(host, "olivares.env")
	if err := os.WriteFile(envFile, []byte("OLIVARES_DATA_DIR="+pkgDir+"\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	stubPackageHostPaths(t, envFile, pkgDir, nil)

	t.Chdir(t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", "")

	t.Setenv("OLIVARES_DATA_DIR", envDir)
	out, err := runAuditVerifyCLI(t, "--tenant", tenant.String(), "--strict")
	assertAuditVerifyOK(t, out, err)

	// Point OLIVARES_DATA_DIR at the broken trap pkgDir to prove --data-dir
	// overrides both OLIVARES_DATA_DIR and the package env file.
	t.Setenv("OLIVARES_DATA_DIR", pkgDir)
	out, err = runAuditVerifyCLI(t, "--data-dir", flagDir, "--tenant", tenant.String(), "--strict")
	assertAuditVerifyOK(t, out, err)
}

func TestAuditVerifyIgnoresUntrustedPackageEnvFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions and symlinks")
	}
	host := t.TempDir()
	targetDir := filepath.Join(host, "target")
	if err := os.MkdirAll(targetDir, 0o750); err != nil {
		t.Fatal(err)
	}
	tenant := seedVerifiedAuditInstall(t, targetDir)

	t.Run("world-writable-env-file", func(t *testing.T) {
		envFile := filepath.Join(host, "writable.env")
		if err := os.WriteFile(envFile, []byte("OLIVARES_DATA_DIR="+targetDir+"\n"), 0o666); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(envFile, 0o666); err != nil {
			t.Fatal(err)
		}
		stubPackageHostPaths(t, envFile, filepath.Join(host, "absent"), nil)
		t.Chdir(t.TempDir())
		t.Setenv("HOME", t.TempDir())
		t.Setenv("XDG_DATA_HOME", "")
		t.Setenv("OLIVARES_DATA_DIR", "")

		_, err := runAuditVerifyCLI(t, "--tenant", tenant.String())
		if err == nil {
			t.Fatal("audit verify accepted a world-writable package env file; it must ignore untrusted env files")
		}
	})

	t.Run("symlink-env-file", func(t *testing.T) {
		realEnv := filepath.Join(host, "real.env")
		if err := os.WriteFile(realEnv, []byte("OLIVARES_DATA_DIR="+targetDir+"\n"), 0o640); err != nil {
			t.Fatal(err)
		}
		linkEnv := filepath.Join(host, "link.env")
		if err := os.Symlink(realEnv, linkEnv); err != nil {
			t.Fatal(err)
		}
		stubPackageHostPaths(t, linkEnv, filepath.Join(host, "absent"), nil)
		t.Chdir(t.TempDir())
		t.Setenv("HOME", t.TempDir())
		t.Setenv("XDG_DATA_HOME", "")
		t.Setenv("OLIVARES_DATA_DIR", "")

		_, err := runAuditVerifyCLI(t, "--tenant", tenant.String())
		if err == nil {
			t.Fatal("audit verify followed a symlink package env file; it must refuse symlinks")
		}
	})
}

func TestMissingDataDirSuppressesInitHintWhenPackageInstallExists(t *testing.T) {
	host := t.TempDir()
	unitFile := filepath.Join(host, "olivares.service")
	if err := os.WriteFile(unitFile, []byte("[Service]\nExecStart=/usr/bin/olivares serve --data-dir=/var/lib/olivares\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stubPackageHostPaths(t, filepath.Join(host, "absent.env"), filepath.Join(host, "absent-var-lib"), []string{unitFile})

	t.Chdir(t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("OLIVARES_DATA_DIR", "")

	check := func(t *testing.T, err error) {
		t.Helper()
		if err == nil {
			t.Fatal("expected an error, got nil")
		}
		if got := exitcode.From(err); got != exitcode.NotFound {
			t.Errorf("exit = %d, want %d (NotFound): %v", got, exitcode.NotFound, err)
		}
		if strings.Contains(strings.ToLower(err.Error()), "quickstart") {
			t.Errorf("error must never suggest quickstart when a package install exists on the host, got: %v", err)
		}
	}

	t.Run("requireDataDir", func(t *testing.T) {
		check(t, requireDataDir(filepath.Join(host, "missing-dir")))
	})

	t.Run("audit-verify-missing-dir", func(t *testing.T) {
		_, err := runAuditVerifyCLI(t, "--tenant", "00000000-0000-0000-0000-000000000000")
		check(t, err)
	})

	t.Run("readonly-boot-missing-store", func(t *testing.T) {
		emptyDir := t.TempDir()
		_, err := boot(context.Background(), bootConfig{
			DataDir:  emptyDir,
			ReadOnly: true,
			Version:  "test",
			Logger:   discardLog(),
		})
		check(t, err)
	})

	t.Run("no-implicit-install-boot", func(t *testing.T) {
		_, err := boot(context.Background(), bootConfig{
			NoImplicitInstall: true,
			Version:           "test",
			Logger:            discardLog(),
		})
		check(t, err)
	})

	t.Run("errNoMint", func(t *testing.T) {
		check(t, errNoMint("audit", filepath.Join(host, "missing-key")))
	})
}

func TestAuditVerifyPermissionDeniedPackageDirNamesServiceUser(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires non-root POSIX user to observe permission denied on mode 0000 directory")
	}
	host := t.TempDir()
	pkgDir := filepath.Join(host, "var-lib-olivares")
	if err := os.MkdirAll(pkgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "olivares.db"), []byte("placeholder"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(pkgDir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(pkgDir, 0o700) })

	unitFile := filepath.Join(host, "olivares.service")
	if err := os.WriteFile(unitFile, []byte("[Service]\nExecStart=/usr/bin/olivares serve --data-dir=/var/lib/olivares\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stubPackageHostPaths(t, filepath.Join(host, "absent.env"), pkgDir, []string{unitFile})

	t.Chdir(t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("OLIVARES_DATA_DIR", "")

	_, err := runAuditVerifyCLI(t, "--tenant", "00000000-0000-0000-0000-000000000000")
	if err == nil {
		t.Fatal("expected permission error on unreadable package data dir")
	}
	msg := err.Error()
	if strings.Contains(strings.ToLower(msg), "quickstart") {
		t.Errorf("error must never suggest quickstart on a packaged host, got: %v", err)
	}
	if !strings.Contains(msg, pkgDir) {
		t.Errorf("error must name the packaged data directory %q, got: %v", pkgDir, err)
	}
	if !strings.Contains(msg, "sudo -u olivares") {
		t.Errorf("error must tell the operator to run as the service user (sudo -u olivares), got: %v", err)
	}
}

func TestCLIBootDataDirMatchesPackageDiscovery(t *testing.T) {
	host := t.TempDir()
	pkgDir := filepath.Join(host, "var-lib-olivares")
	if err := os.MkdirAll(pkgDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "olivares.db"), []byte("placeholder"), 0o600); err != nil {
		t.Fatal(err)
	}
	stubPackageHostPaths(t, filepath.Join(host, "absent.env"), pkgDir, nil)

	t.Chdir(t.TempDir())
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("OLIVARES_DATA_DIR", "")

	if got := cliBootDataDir(bootConfig{ReadOnly: true}); got != pkgDir {
		t.Errorf("cliBootDataDir(ReadOnly) = %q, want %q", got, pkgDir)
	}
	if got := cliBootDataDir(bootConfig{NoImplicitInstall: true}); got != pkgDir {
		t.Errorf("cliBootDataDir(NoImplicitInstall) = %q, want %q", got, pkgDir)
	}
	wantHome := filepath.Join(home, ".local", "share", "olivares")
	if got := cliBootDataDir(bootConfig{}); got != wantHome {
		t.Errorf("cliBootDataDir(default) = %q, want %q", got, wantHome)
	}
}
