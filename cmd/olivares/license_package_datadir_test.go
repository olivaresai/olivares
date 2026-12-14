// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// customerLicense writes a license signed by the test key b and returns its path and the key, as
// --pubkey takes it.
func customerLicense(t *testing.T, b byte, deployment string) (path, pubB64 string) {
	t.Helper()
	pub, priv := trustTestKey(b)
	path = filepath.Join(t.TempDir(), "customer.license")
	if err := os.WriteFile(path, []byte(trustTestCredential(t, priv, deployment, 1, time.Now())+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, base64.StdEncoding.EncodeToString(pub)
}

// resolverLines are the lines resolveLicenseDataDir writes on stderr.
func resolverLines(stderr string) []string {
	var out []string
	for _, l := range strings.Split(stderr, "\n") {
		if strings.HasPrefix(l, "olivares: ") {
			out = append(out, l)
		}
	}
	return out
}

// A host where an earlier `license install` (the defect) left a license in root's
// ~/.local/share/olivares: the commands act on the service's directory, never on that file, and
// never move it. One line names it and the command that installs it for the service; once the
// service holds the same license, the line is gone.
func TestALicenseLeftInTheAccountDirectoryIsNamedNotUsedNorMoved(t *testing.T) {
	svc, own := packagedLicenseHost(t)
	left, pubB64 := customerLicense(t, 0xD6, "dep_left")
	if err := os.MkdirAll(own, 0o700); err != nil {
		t.Fatal(err)
	}
	blob, err := os.ReadFile(left)
	if err != nil {
		t.Fatal(err)
	}
	leftover := licenseDataDirPath(own)
	if err := os.WriteFile(leftover, blob, 0o600); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr, _ := runCLIExit(t, "license", "status", "--pubkey", pubB64)
	var rep map[string]any
	_ = json.Unmarshal([]byte(stdout), &rep)
	if code != exitcode.OK || rep["status"] != "none" {
		t.Fatalf("status = %d %v: the service has no license, whatever the account's directory holds\n%s", code, rep, stderr)
	}
	lines := resolverLines(stderr)
	want := "To install it for the service: sudo olivares license install " + shellQuote(leftover)
	if len(lines) != 1 || !strings.Contains(lines[0], leftover) || !strings.Contains(lines[0], svc) || !strings.HasSuffix(lines[0], want) {
		t.Fatalf("want one line naming %s, the service's %s and %q, got:\n%s", leftover, svc, want, stderr)
	}
	if got, err := os.ReadFile(leftover); err != nil || string(got) != string(blob) {
		t.Fatalf("the leftover license was changed or moved: %v", err)
	}

	// The command the line gives: installing that very file needs no line, and afterwards the
	// service holds it, so the line is gone; the account's copy stays where it was.
	if code, _, stderr, _ := runCLIExit(t, "license", "install", leftover, "--pubkey", pubB64); code != exitcode.OK || len(resolverLines(stderr)) != 0 {
		t.Fatalf("install of the leftover = %d, lines %v\n%s", code, resolverLines(stderr), stderr)
	}
	if !fileExistsAt(licenseDataDirPath(svc)) || !fileExistsAt(leftover) {
		t.Fatal("the license is not in the service's directory, or the account's copy was moved")
	}
	if code, _, stderr, _ := runCLIExit(t, "license", "status", "--pubkey", pubB64); code != exitcode.OK || len(resolverLines(stderr)) != 0 {
		t.Fatalf("status after the install = %d, lines %v", code, resolverLines(stderr))
	}
}

// An account that may not read the service's directory (not root, on a package install): status
// says the directory needs sudo and prints the command as typed under sudo. It never answers from
// the account's own directory, as if the service had no license.
func TestTheServiceDataDirNeedsSudoAndTheCommandIsPrinted(t *testing.T) {
	svc, own := packagedLicenseHost(t)
	old := packageDirDenied
	packageDirDenied = func(dir string) bool { return dir == svc }
	t.Cleanup(func() { packageDirDenied = old })

	for _, args := range [][]string{
		{"license", "status"},
		{"license", "trust", "status"},
		{"license", "connect", "status"},
		{"license", "uninstall", "--yes"},
	} {
		code, stdout, stderr, err := runCLIExit(t, args...)
		msg := stderr
		if err != nil {
			msg += err.Error()
		}
		if code != exitcode.Auth || !strings.Contains(msg, svc) || !strings.Contains(msg, "sudo olivares "+strings.Join(args, " ")) {
			t.Errorf("%v = %d, want %d naming %s and the command under sudo:\n%s%s", args, code, exitcode.Auth, svc, stdout, msg)
		}
		if strings.Contains(stdout, `"none"`) || dirExistsAt(own) {
			t.Errorf("%v answered from, or created, the account's own directory %s:\n%s", args, own, stdout)
		}
	}

	// A license named on the command line is read where it is: that run needs no service
	// directory and reads as it did before.
	path, pubB64 := customerLicense(t, 0xD7, "dep_named")
	code, stdout, stderr, _ := runCLIExit(t, "license", "status", "--license", path, "--pubkey", pubB64)
	var rep map[string]any
	_ = json.Unmarshal([]byte(stdout), &rep)
	if code != exitcode.OK || rep["source_path"] != path {
		t.Fatalf("status --license = %d %v\n%s", code, rep, stderr)
	}
}

// The same on a real unreadable directory, as an account that is not root finds a package install:
// /etc/olivares/olivares.env as the package ships it (root:olivares 0640, so this account cannot
// read it) and /var/lib/olivares (0750, the service's user's).
func TestAnUnreadableVarLibOlivaresNeedsSudo(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs an account that is not root to be refused a mode 0000 directory")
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
	env := filepath.Join(host, "olivares.env")
	if err := os.WriteFile(env, []byte("OLIVARES_EXTRA_ARGS=\nOLIVARES_PUBLIC_URL=\n"), 0o000); err != nil {
		t.Fatal(err)
	}
	stubPackageHostPaths(t, env, pkgDir, nil)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("OLIVARES_DATA_DIR", "")
	t.Setenv("OLIVARES_SERVER_URL", "")
	t.Chdir(t.TempDir())

	code, _, stderr, err := runCLIExit(t, "license", "status")
	msg := stderr
	if err != nil {
		msg += err.Error()
	}
	if code != exitcode.Auth || !strings.Contains(msg, pkgDir) || !strings.Contains(msg, "sudo olivares license status") {
		t.Fatalf("status = %d, want %d naming %s and `sudo olivares license status`:\n%s", code, exitcode.Auth, pkgDir, msg)
	}
}

// An archive install has no /etc/olivares/olivares.env: nothing changes. The commands act on the
// per-user directory, as defaultDataDir always gave, and say nothing more; also where
// /var/lib/olivares holds the store of the packaged unit the archive tutorial installs, whose
// commands name that directory with --data-dir.
func TestWithoutAServiceDataDirNothingChanges(t *testing.T) {
	for _, c := range []struct {
		name       string
		varLibHeld bool
	}{{"no /var/lib/olivares", false}, {"the tutorial's /var/lib/olivares", true}} {
		t.Run(c.name, func(t *testing.T) {
			host := t.TempDir()
			pkgDir := filepath.Join(host, "var-lib-olivares")
			if c.varLibHeld {
				if err := os.MkdirAll(pkgDir, 0o750); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(pkgDir, "olivares.db"), []byte("placeholder"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			stubPackageHostPaths(t, filepath.Join(host, "absent.env"), pkgDir, nil)
			t.Setenv("HOME", t.TempDir())
			t.Setenv("XDG_DATA_HOME", "")
			t.Setenv("OLIVARES_DATA_DIR", "")
			t.Setenv("OLIVARES_LICENSE", "")
			t.Setenv("OLIVARES_LICENSE_PATH", "")
			t.Setenv("OLIVARES_SERVER_URL", "")
			t.Chdir(t.TempDir())

			want, err := defaultDataDir()
			if err != nil {
				t.Fatal(err)
			}
			got, err := resolveLicenseDataDir(nil, "", "")
			if err != nil || got != want {
				t.Fatalf("resolveLicenseDataDir = %q %v, want defaultDataDir's %q", got, err, want)
			}
			path, pubB64 := customerLicense(t, 0xD8, "dep_archive")
			code, _, stderr, _ := runCLIExit(t, "license", "install", path, "--pubkey", pubB64)
			if code != exitcode.OK || !fileExistsAt(licenseDataDirPath(want)) || fileExistsAt(licenseDataDirPath(pkgDir)) || len(resolverLines(stderr)) != 0 {
				t.Fatalf("install = %d, license in %s: %v, lines %v\n%s", code, want, fileExistsAt(licenseDataDirPath(want)), resolverLines(stderr), stderr)
			}
		})
	}
}

// --data-dir and OLIVARES_DATA_DIR keep winning on a package install, so every command the pages
// print runs as before, byte for byte: same directory, no new line.
func TestTheFlagAndTheEnvironmentStillWin(t *testing.T) {
	svc, _ := packagedLicenseHost(t)
	for _, c := range []struct {
		name string
		env  string
		flag bool
	}{{"--data-dir", "", true}, {"OLIVARES_DATA_DIR", "x", false}} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			args := []string{"license", "install"}
			if c.env != "" {
				t.Setenv("OLIVARES_DATA_DIR", dir)
			}
			path, pubB64 := customerLicense(t, 0xD9, "dep_flag")
			args = append(args, path, "--pubkey", pubB64)
			if c.flag {
				args = append(args, "--data-dir", dir)
			}
			code, _, stderr, _ := runCLIExit(t, args...)
			if code != exitcode.OK || !fileExistsAt(licenseDataDirPath(dir)) || fileExistsAt(licenseDataDirPath(svc)) || len(resolverLines(stderr)) != 0 {
				t.Fatalf("%v = %d: license in %s %v, in the service's %v, lines %v\n%s", args, code, dir,
					fileExistsAt(licenseDataDirPath(dir)), fileExistsAt(licenseDataDirPath(svc)), resolverLines(stderr), stderr)
			}
		})
	}
}

// An engine this account runs (its own store in ~/.local/share/olivares) stays the commands'
// directory, as for every command that reads an installation; a line names the service's.
func TestAnEngineOfThisAccountIsKeptAndTheServiceIsNamed(t *testing.T) {
	svc, own := packagedLicenseHost(t)
	if err := os.MkdirAll(own, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(own, "olivares.db"), []byte("placeholder"), 0o600); err != nil {
		t.Fatal(err)
	}
	path, pubB64 := customerLicense(t, 0xDA, "dep_own")
	code, _, stderr, _ := runCLIExit(t, "license", "install", path, "--pubkey", pubB64)
	lines := resolverLines(stderr)
	if code != exitcode.OK || !fileExistsAt(licenseDataDirPath(own)) || fileExistsAt(licenseDataDirPath(svc)) {
		t.Fatalf("install = %d, want the account's engine %s\n%s", code, own, stderr)
	}
	if len(lines) != 1 || !strings.Contains(lines[0], own) || !strings.Contains(lines[0], "--data-dir "+svc) {
		t.Fatalf("want one line naming %s and --data-dir %s, got %v", own, svc, lines)
	}
}

// `license connect` resolves the same way: on a package install its state is the service's, and
// read-only `status` creates nothing in either directory.
func TestLicenseConnectUsesTheServiceDataDir(t *testing.T) {
	svc, own := packagedLicenseHost(t)
	code, _, _, err := runCLIExit(t, "license", "connect", "status")
	if code == exitcode.OK || err == nil || !strings.Contains(err.Error(), "no connected-client state") {
		t.Fatalf("connect status on an unconnected service = %d %v", code, err)
	}
	if dirExistsAt(connectDir(svc)) || dirExistsAt(own) {
		t.Fatalf("connect status created directories: service %s=%v, account %s=%v", connectDirName, dirExistsAt(connectDir(svc)), own, dirExistsAt(own))
	}
	writeConnectedState(t, svc, connectState{
		Endpoint: "https://licenses.example.invalid",
		Binding:  &connectBinding{DeploymentID: "dep_svc", BindingEpoch: 1, Status: "active"},
	})
	code, stdout, stderr, err := runCLIExit(t, "license", "connect", "status")
	if code != exitcode.OK || err != nil || !strings.Contains(stdout, `"dep_svc"`) || dirExistsAt(own) {
		t.Fatalf("connect status on a connected service = %d err=%v own=%v\nstdout=%s\nstderr=%s", code, err, dirExistsAt(own), stdout, stderr)
	}
}

// An account directory that holds only what a command run by root leaves there (a license, the
// upgrade's rollout id) is not an engine; one with a store or a key is.
func TestEngineInstallationIgnoresWhatCommandsLeave(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{licenseFileName, "install-id"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if engineInstallationAt(dir) || !installationExistsAt(dir) {
		t.Fatalf("engineInstallationAt = %v, installationExistsAt = %v: want false, true", engineInstallationAt(dir), installationExistsAt(dir))
	}
	if err := os.WriteFile(filepath.Join(dir, "audit-signing.key"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !engineInstallationAt(dir) {
		t.Fatal("a directory with a signing key is an engine's")
	}
}
