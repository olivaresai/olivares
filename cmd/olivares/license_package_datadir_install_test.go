// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
)

// packagedLicenseHost stands in a host where a package (or the Server image) runs the service:
// /etc/olivares/olivares.env names the service's data directory, which holds its store. The
// account's home is empty and nothing names a data directory. It returns the service's directory
// and the account's per-user one.
func packagedLicenseHost(t *testing.T) (svc, own string) {
	t.Helper()
	host := t.TempDir()
	svc = filepath.Join(host, "var-lib-olivares")
	if err := os.MkdirAll(svc, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(svc, "olivares.db"), []byte("placeholder"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := filepath.Join(host, "olivares.env")
	if err := os.WriteFile(env, []byte("OLIVARES_DATA_DIR="+svc+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stubPackageHostPaths(t, env, filepath.Join(host, "absent"), nil)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("OLIVARES_DATA_DIR", "")
	t.Setenv("OLIVARES_LICENSE", "")
	t.Setenv("OLIVARES_LICENSE_PATH", "")
	t.Setenv("OLIVARES_SERVER_URL", "")
	t.Chdir(t.TempDir())
	return svc, filepath.Join(home, ".local", "share", "olivares")
}

// SRV-INSTALL-DATADIR, as the customer types it: on a package install the service reads the data
// directory /etc/olivares/olivares.env names (/var/lib/olivares). `sudo olivares license install
// ./customer.license`, with no --data-dir and no OLIVARES_DATA_DIR, wrote the account's
// ~/.local/share/olivares instead, said the license was installed, and the edition never changed;
// status, uninstall and trust looked in the same wrong place. They act on the service's directory.
// The test compiles unchanged on a tree without the fix, where it is red.
func TestTheLicenseCommandsActOnTheServiceDataDirOfAPackageInstall(t *testing.T) {
	svc, own := packagedLicenseHost(t)
	pub, priv := trustTestKey(0xD5)
	pubB64 := base64.StdEncoding.EncodeToString(pub)
	src := filepath.Join(t.TempDir(), "customer.license")
	if err := os.WriteFile(src, []byte(trustTestCredential(t, priv, "dep_service", 1, time.Now())+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if code, _, stderr, err := runCLIExit(t, "license", "install", src, "--pubkey", pubB64); code != exitcode.OK {
		t.Fatalf("license install = %d %v\n%s", code, err, stderr)
	}
	if !fileExistsAt(licenseDataDirPath(svc)) {
		t.Fatalf("license install did not write the service's data directory %s", svc)
	}
	if fileExistsAt(licenseDataDirPath(own)) {
		t.Fatalf("license install wrote the account's %s, which the service never reads", own)
	}

	code, stdout, stderr, err := runCLIExit(t, "license", "status", "--pubkey", pubB64)
	var rep map[string]any
	_ = json.Unmarshal([]byte(stdout), &rep)
	if code != exitcode.OK || rep["source_path"] != licenseDataDirPath(svc) || rep["status"] == "none" {
		t.Fatalf("license status = %d %v, %v\n%s", code, err, rep, stderr)
	}

	if code, _, stderr, err := runCLIExit(t, "license", "trust", "set", "--public-key", pubB64, "--state", "current", "--epoch", "1"); code != exitcode.OK {
		t.Fatalf("license trust set = %d %v\n%s", code, err, stderr)
	}
	if !fileExistsAt(filepath.Join(svc, licenseTrustFileName)) || fileExistsAt(filepath.Join(own, licenseTrustFileName)) {
		t.Fatalf("license trust set did not write the service's %s", licenseTrustFileName)
	}

	if code, _, stderr, err := runCLIExit(t, "license", "uninstall", "--yes"); code != exitcode.OK {
		t.Fatalf("license uninstall = %d %v\n%s", code, err, stderr)
	}
	if fileExistsAt(licenseDataDirPath(svc)) {
		t.Fatal("license uninstall left the service's license in place")
	}
}
