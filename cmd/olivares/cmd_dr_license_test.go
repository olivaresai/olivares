// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/dr"
)

// A backup carries the server's license; restored on the same server it keeps working, restored
// on another one the server comes back without an active license and the restore says so, before
// and at the end, with the one command that activates it. Before 1.0.2 a backup left the license
// out and a restored server came back unlicensed with nothing saying so.

const (
	drLicenseBody   = "LICENSE-BODY-3f9d2a-not-a-real-license"
	drTrustBody     = `{"keys":["TRUST-KEY-8b77c1"]}`
	drRefreshBody   = `{"refresh_token":"REFRESH-SECRET-41d0e6"}`
	drChannelBody   = "CHANNEL-SECRET-0a6c5e"
	drIdentityBody  = "CONNECT-IDENTITY-SECRET-9e2b71"
	drStateBody     = `{"deployment":"CONNECT-STATE-5c3d08"}`
	drSourceServer  = "1111111111111111111111111111111111111111111111111111111111111111"
	drAnotherServer = "2222222222222222222222222222222222222222222222222222222222222222"
)

// onServer makes every data directory read as server fp for the license service.
func onServer(t *testing.T, fp string) {
	t.Helper()
	prev := licenseServerFingerprint
	licenseServerFingerprint = func(string) (string, error) { return fp, nil }
	t.Cleanup(func() { licenseServerFingerprint = prev })
}

// licensedSource is a seeded data directory licensed by an activation key: its license, the
// trust document, the renewal credential, the channel credential and the connection to the
// license service (connect/, with its lock).
func licensedSource(t *testing.T) string {
	t.Helper()
	src := t.TempDir()
	seedDataDir(t, src)
	for name, body := range map[string]string{
		dr.LicenseFileName: drLicenseBody, dr.LicenseTrustFileName: drTrustBody,
		dr.LicenseRefreshFileName: drRefreshBody, dr.LicenseChannelFileName: drChannelBody,
	} {
		if err := os.WriteFile(filepath.Join(src, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	connect := filepath.Join(src, dr.LicenseConnectDir)
	if err := os.Mkdir(connect, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"identity.key": drIdentityBody, "state.json": drStateBody, dr.LicenseConnectLock: "held"} {
		if err := os.WriteFile(filepath.Join(connect, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return src
}

func drLicenseSetup(t *testing.T) string {
	t.Helper()
	prevVersion := version
	version = "1.9.0"
	t.Cleanup(func() { version = prevVersion })
	clearSealerKeyEnv(t)
	t.Setenv("OLIVARES_LICENSE_PATH", "")
	t.Setenv("OLIVARES_LICENSE", "")
	return l3Passphrase(t)
}

func backupLicensed(t *testing.T, pf string) (bundle, out string) {
	t.Helper()
	onServer(t, drSourceServer)
	src := licensedSource(t)
	bundle = filepath.Join(t.TempDir(), "estate.drbundle")
	out, err := runDR(t, "backup", "--data-dir", src, "--out", bundle, "--passphrase-file", pf)
	if err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	return bundle, out
}

func restoreOn(t *testing.T, fp, bundle, dst, pf string) string {
	t.Helper()
	onServer(t, fp)
	out, err := runDR(t, "restore", "--in", bundle, "--data-dir", dst, "--engine", "sqlite", "--passphrase-file", pf, "--force")
	if err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}
	return out
}

func readOrEmpty(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestDRBackupCarriesTheLicenseSealed(t *testing.T) {
	pf := drLicenseSetup(t)
	bundle, out := backupLicensed(t, pf)
	if !strings.Contains(out, "license: sealed in the bundle (") || !strings.Contains(out, "sudo olivares activate --transfer") {
		t.Fatalf("the backup does not say what it does with the license:\n%s", out)
	}
	// Nothing of the license travels outside the bundle's protection: not one secret byte in the
	// decompressed bundle, the manifest included.
	f, err := os.Open(bundle)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	members := map[string]bool{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		members[hdr.Name] = true
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{drLicenseBody, "TRUST-KEY-8b77c1", "REFRESH-SECRET-41d0e6", drChannelBody, drIdentityBody, "CONNECT-STATE-5c3d08", drSourceServer} {
			if bytes.Contains(body, []byte(secret)) {
				t.Fatalf("bundle member %s carries %q in the clear", hdr.Name, secret)
			}
		}
	}
	for _, name := range append(slices.Clone(dr.LicenseCustodyNames), "connect/identity.key", "connect/state.json") {
		if !members[dr.LicenseBundlePath(name)] {
			t.Errorf("the bundle has no sealed %s", name)
		}
	}
	if members[dr.LicenseBundlePath("connect/"+dr.LicenseConnectLock)] {
		t.Error("the bundle carries the connection's lock")
	}
	inspect, err := runDR(t, "inspect", "--in", bundle)
	if err != nil {
		t.Fatalf("inspect: %v\n%s", err, inspect)
	}
	if !strings.Contains(inspect, `"license"`) || !strings.Contains(inspect, dr.LicenseServerID(drSourceServer)) {
		t.Fatalf("the manifest does not record the license section:\n%s", inspect)
	}
	// The connection folder travels in the license section, so it is not among what is left out.
	if strings.Contains(inspect, "the connected service's state") {
		t.Fatalf("the manifest says the connection it carries is left out:\n%s", inspect)
	}
}

func TestDRRestoreOnTheSameServerBringsTheLicenseBack(t *testing.T) {
	pf := drLicenseSetup(t)
	bundle, _ := backupLicensed(t, pf)
	dst := t.TempDir()
	out := restoreOn(t, drSourceServer, bundle, dst, pf)
	for name, want := range map[string]string{
		dr.LicenseFileName: drLicenseBody, dr.LicenseTrustFileName: drTrustBody,
		dr.LicenseRefreshFileName: drRefreshBody, dr.LicenseChannelFileName: drChannelBody,
	} {
		path := filepath.Join(dst, name)
		if got := readOrEmpty(t, path); got != want {
			t.Errorf("%s after the restore = %q, want the server's", name, got)
			continue
		}
		if info, err := os.Lstat(path); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s mode = %v, %v; want 0600", name, info.Mode(), err)
		}
	}
	for name, want := range map[string]string{"identity.key": drIdentityBody, "state.json": drStateBody} {
		if got := readOrEmpty(t, filepath.Join(dst, dr.LicenseConnectDir, name)); got != want {
			t.Errorf("connect/%s after the restore = %q, want the server's", name, got)
		}
	}
	if info, err := os.Lstat(filepath.Join(dst, dr.LicenseConnectDir)); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("connect/ after the restore: %v, %v; want a 0700 folder", info, err)
	}
	if _, err := os.Lstat(filepath.Join(dst, dr.LicenseConnectDir, dr.LicenseConnectLock)); err == nil {
		t.Error("the restore wrote the connection's lock")
	}
	before := strings.Index(out, "license: this bundle was made on this server")
	after := strings.Index(out, "license: restored from the bundle (")
	if before < 0 || after < before {
		t.Fatalf("the restore does not say, before and at the end, that the license comes back:\n%s", out)
	}
	if strings.Contains(out, "without an active license") {
		t.Fatalf("a same-server restore says the server has no license:\n%s", out)
	}
}

func TestDRRestoreOnAnotherServerSaysItComesBackWithoutALicense(t *testing.T) {
	pf := drLicenseSetup(t)
	bundle, _ := backupLicensed(t, pf)
	dst := t.TempDir()
	out := restoreOn(t, drAnotherServer, bundle, dst, pf)
	for _, name := range []string{dr.LicenseFileName, dr.LicenseRefreshFileName, dr.LicenseChannelFileName, "connect/identity.key", "connect/state.json"} {
		if got := readOrEmpty(t, filepath.Join(dst, name)); got != "" {
			t.Errorf("another server got the source's %s", name)
		}
	}
	// The trust document verifies a license; it is public and travels wherever the target has none.
	if got := readOrEmpty(t, filepath.Join(dst, dr.LicenseTrustFileName)); got != drTrustBody {
		t.Errorf("license-trust.json after the restore = %q", got)
	}
	before := strings.Index(out, "license: this bundle was made on another server.")
	after := strings.LastIndex(out, "license: this server comes back without an active license")
	if before < 0 || after < before {
		t.Fatalf("the restore does not say, before and at the end, that the server comes back without an active license:\n%s", out)
	}
	if n := strings.Count(out, "sudo olivares activate --transfer"); n < 2 {
		t.Fatalf("the activation command is said %d times, want before and at the end:\n%s", n, out)
	}
}

func TestDRRestoreKeepsTheLicenseTheTargetHolds(t *testing.T) {
	pf := drLicenseSetup(t)
	bundle, _ := backupLicensed(t, pf)
	dst := t.TempDir()
	const newer = "LICENSE-THE-SERVER-HOLDS-NOW"
	if err := os.WriteFile(filepath.Join(dst, dr.LicenseFileName), []byte(newer), 0o600); err != nil {
		t.Fatal(err)
	}
	out := restoreOn(t, drSourceServer, bundle, dst, pf)
	if got := readOrEmpty(t, filepath.Join(dst, dr.LicenseFileName)); got != newer {
		t.Fatalf("the restore replaced the license the server holds: %q", got)
	}
	if !strings.Contains(out, "license: this server keeps its own license.") {
		t.Fatalf("the restore does not say the server keeps its license:\n%s", out)
	}
}

func TestDRBackupLeavesAnOverriddenLicenseOutAndSaysSo(t *testing.T) {
	pf := drLicenseSetup(t)
	deployed := filepath.Join(t.TempDir(), "license.key")
	if err := os.WriteFile(deployed, []byte(drLicenseBody), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OLIVARES_LICENSE_PATH", deployed)
	bundle, out := backupLicensed(t, pf)
	if !strings.Contains(out, deployed) {
		t.Fatalf("the backup does not name the license it leaves out:\n%s", out)
	}
	inspect, err := runDR(t, "inspect", "--in", bundle)
	if err != nil {
		t.Fatalf("inspect: %v\n%s", err, inspect)
	}
	if !strings.Contains(inspect, "is the deployment's; a backup does not carry it") {
		t.Fatalf("the manifest does not list the overridden license among what it leaves out:\n%s", inspect)
	}
}

// What the restore says when the bundle carries no license (made before 1.0.2, or on a server
// without one): nothing on Community, which has no license; on a paid build that ends without
// one, that it ends without one and the command.
func TestDRRestoreOfABundleWithoutALicense(t *testing.T) {
	none := func(string) string { return "" }
	dir := t.TempDir()
	p := planLicenseRestore(&dr.Manifest{}, dir)
	if line := p.before(); line != "" {
		t.Fatalf("before = %q", line)
	}
	if wrote, kept, failed := p.apply(t.TempDir(), dir, nil); wrote != nil || kept != nil || failed != nil {
		t.Fatalf("apply wrote %v kept %v failed %v", wrote, kept, failed)
	}
	if line := p.after(dir, nil, nil, false, none); line != "" {
		t.Fatalf("Community says %q", line)
	}
	if line := p.after(dir, nil, nil, true, none); !strings.Contains(line, "carries no license") || !strings.HasSuffix(line, "sudo olivares activate --transfer") {
		t.Fatalf("a paid build says %q", line)
	}
	if err := os.WriteFile(filepath.Join(dir, dr.LicenseFileName), []byte("L"), 0o600); err != nil {
		t.Fatal(err)
	}
	if line := p.after(dir, nil, nil, true, none); line != "license: this server keeps its own license." {
		t.Fatalf("a licensed paid target says %q", line)
	}
}

// A bundle made from a license file (no activation key) names the command that installs a file.
func TestDRLicenseRemedyFollowsHowTheServerWasLicensed(t *testing.T) {
	file := &dr.LicenseCustody{Files: []dr.KeyRef{{Name: dr.LicenseFileName, File: dr.LicenseBundlePath(dr.LicenseFileName)}}}
	if got := licenseActivateCommand(file); got != "sudo olivares license install <your license file>" {
		t.Fatalf("file license: %q", got)
	}
	file.Activation = true
	if got := licenseActivateCommand(file); got != "sudo olivares activate --transfer" {
		t.Fatalf("activation key: %q", got)
	}
}

// Every remedy the license lines print is a command and a flag this binary has.
func TestDRLicenseRemediesAreCommandsThisBinaryHas(t *testing.T) {
	root := newRootCmd()
	activate, _, err := root.Find([]string{"activate"})
	if err != nil || activate.Name() != "activate" || activate.Flags().Lookup("transfer") == nil {
		t.Fatalf("olivares activate --transfer: %v", err)
	}
	install, _, err := root.Find([]string{"license", "install"})
	if err != nil || install.Name() != "install" {
		t.Fatalf("olivares license install: %v", err)
	}
}
