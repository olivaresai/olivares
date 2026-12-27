// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// `sudo olivares activate` runs without the service's environment: it takes the identity file from the
// environment file of the service whose data directory it works on, and from no other.
func TestACommandReadsTheIdentityFileOfThePackagedService(t *testing.T) {
	id := strings.Repeat("5e", 32)
	conf := t.TempDir()
	idFile, envFile := filepath.Join(conf, "instance-id"), filepath.Join(conf, "olivares.env")
	if err := os.WriteFile(idFile, []byte(id+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(envFile, []byte("# settings of the service\n"+envInstanceIDFile+"="+idFile+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	stubPackageHostPaths(t, envFile, dir, nil)
	t.Setenv(envInstanceIDFile, "")

	if fp, given, err := instanceIDFromEnv(dir); err != nil || !given || fp != id {
		t.Fatalf("identity of the packaged service = %q, %v, %v; want the one its environment file names", fp, given, err)
	}
	if _, given, err := instanceIDFromEnv(t.TempDir()); err != nil || given {
		t.Fatalf("another data directory took the packaged service's identity (%v, %v)", given, err)
	}
	if err := os.Chmod(envFile, 0o666); err != nil { //nolint:gosec // the test makes the file untrusted on purpose
		t.Fatal(err)
	}
	if _, given, err := instanceIDFromEnv(dir); err != nil || given {
		t.Fatalf("an environment file that anyone may write named the identity (%v, %v)", given, err)
	}
}

// doctor says that the license is another server's to renew, and how to end that dependence.
func TestDoctorSaysThatAnotherServerRenewsTheLicense(t *testing.T) {
	answersStandIn(t)
	dir := activatedOnTheFirst(t)
	if c, ok := doctorLicenseServerCheck(dir); ok {
		t.Fatalf("on the server the license was activated on doctor says %+v", c)
	}
	onMachine(t, secondMachine)
	c, ok := doctorLicenseServerCheck(dir)
	if !ok || c.Status != "warn" || c.Required || !strings.Contains(c.Detail, "another server") ||
		!strings.Contains(c.Remediation, envInstanceIDFile) || !strings.Contains(c.Remediation, "sudo olivares activate --transfer") {
		t.Fatalf("on the second server doctor says %+v (%v)", c, ok)
	}
	oneIdentity(t)
	if out, err := runLicenseCmd(t, false, true, dir, answersKey); err != nil {
		t.Fatalf("activate --transfer: %v\n%s", err, out)
	}
	for _, machine := range []byte{firstMachine, secondMachine} {
		onMachine(t, machine)
		if c, ok := doctorLicenseServerCheck(dir); ok {
			t.Fatalf("with one identity on every server doctor still says %+v", c)
		}
	}
}
