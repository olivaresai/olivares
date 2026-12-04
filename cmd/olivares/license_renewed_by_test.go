// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/license"
)

// A server that does not renew its license with the
// license service keeps the installed file only until its term ends; the next term is a new
// license file. The console, server-info and `license status` say so before the date
// (renewed_by "file"). A server that renews the license itself says there is nothing to do
// (renewed_by "service"). The commercial build renews exactly what its credential renewal
// worker renews (cmd-overlay/olivares/credential_renewal_enterprise.go, renewCredential): a v3
// credential installed at <data-dir>/license.key whose deployment the directory's connect
// binding holds active. Community renews nothing.

// signTestCredentialV3Policy signs the frozen cross-language vector (deployment dep_prod_01,
// clock_policy hwm-v1, base term to 2026-08-31) with its clock policy replaced by policy, with
// the test key. Only that one value changes.
func signTestCredentialV3Policy(t *testing.T, policy string) string {
	t.Helper()
	payload, err := os.ReadFile(filepath.Clean("../../core/license/testdata/credential_v3_ts_vector.json"))
	if err != nil {
		t.Fatalf("the cross-language vector is missing: %v", err)
	}
	priv := license.DevPrivateKey()
	if len(priv) != ed25519.PrivateKeySize {
		t.Fatal("this build embeds no dev key: the license answers below cannot be measured")
	}
	payload = withDevKeyID(t, payload)
	const vectorPolicy = `"clock_policy":"hwm-v1"`
	if bytes.Count(payload, []byte(vectorPolicy)) != 1 {
		t.Fatalf("the vector no longer carries exactly one %s; update signTestCredentialV3Policy with it", vectorPolicy)
	}
	payload = bytes.Replace(payload, []byte(vectorPolicy), []byte(`"clock_policy":"`+policy+`"`), 1)
	enc := base64.RawURLEncoding
	return enc.EncodeToString(payload) + "." + enc.EncodeToString(ed25519.Sign(priv, payload))
}

func verifiedTestLicense(t *testing.T, blob string) license.Verified {
	t.Helper()
	v, err := license.VerifyEnvelope(blob, license.DefaultPublicKey())
	if err != nil {
		t.Fatalf("the test license does not verify: %v", err)
	}
	return v
}

func TestLicenseRenewedBySaysWhatRenewsTheLicenceOnThisServer(t *testing.T) {
	previous := thisEdition
	t.Cleanup(func() { thisEdition = previous })

	now := time.Now().UTC().Truncate(time.Second)
	flat := verifiedTestLicense(t, signTestLicense(t, license.Claims{Licensee: "File fixture", IssuedAt: now, ExpiresAt: now.Add(25 * 24 * time.Hour)}))
	fileV3 := verifiedTestLicense(t, signTestCredentialV3Policy(t, "hwm-v1"))
	leaseV3 := verifiedTestLicense(t, signTestCredentialV3Policy(t, license.InstanceLeasePolicy))
	if fileV3.Credential.Deployment != "dep_prod_01" || leaseV3.Credential.ClockPolicy != "instance-lease-v1" {
		t.Fatalf("fixture: deployment %q, policy %q", fileV3.Credential.Deployment, leaseV3.Credential.ClockPolicy)
	}

	dataDir := func(t *testing.T, binding *connectBinding) string {
		t.Helper()
		dir := t.TempDir()
		if binding != nil {
			writeConnectedState(t, dir, connectState{Binding: binding})
		}
		return dir
	}
	inDataDir := func(dir string) licenseSource {
		return licenseSource{Kind: licenseSourceDataDir, Path: licenseDataDirPath(dir)}
	}
	active := &connectBinding{DeploymentID: "dep_prod_01", Status: "active"}

	for _, tc := range []struct {
		name    string
		edition string
		lic     license.Verified
		status  string
		binding *connectBinding
		source  func(dir string) licenseSource
		want    string
	}{
		{"community: a flat license is renewed by file", "community", flat, "valid", nil, inDataDir, license.RenewedByFile},
		{"community: nothing renews a bound credential either", "community", fileV3, "valid", active, inDataDir, license.RenewedByFile},
		{"community: an instance-lease license is never told to install a file", "community", leaseV3, "valid", active, inDataDir, ""},
		{"commercial: a bound deployment renews by service", "enterprise", fileV3, "valid", active, inDataDir, license.RenewedByService},
		{"commercial: an activated instance-lease license renews by service", "enterprise", leaseV3, "valid", active, inDataDir, license.RenewedByService},
		{"commercial: a grace credential still renews by service", "enterprise", fileV3, "grace", active, inDataDir, license.RenewedByService},
		{"commercial: no connect record is renewed by file", "enterprise", fileV3, "valid", nil, inDataDir, license.RenewedByFile},
		{"commercial: a deleted binding is renewed by file", "enterprise", fileV3, "valid", &connectBinding{DeploymentID: "dep_prod_01", Status: "deleted"}, inDataDir, license.RenewedByFile},
		{"commercial: a binding for another deployment is renewed by file", "enterprise", fileV3, "valid", &connectBinding{DeploymentID: "dep_other", Status: "active"}, inDataDir, license.RenewedByFile},
		{"commercial: a flat license is renewed by file", "enterprise", flat, "valid", active, inDataDir, license.RenewedByFile},
		{"commercial: an override outside the data directory is renewed by file", "enterprise", fileV3, "valid", active,
			func(string) licenseSource {
				return licenseSource{Kind: licenseSourceEnvPath, Path: "/etc/olivares/license.key"}
			}, license.RenewedByFile},
		{"commercial: an instance-lease license not activated here says nothing", "enterprise", leaseV3, "valid", nil, inDataDir, ""},
		{"an expired license says nothing", "enterprise", fileV3, "expired", active, inDataDir, ""},
		{"an invalid license says nothing", "community", flat, "invalid", nil, inDataDir, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			thisEdition.name = tc.edition
			dir := dataDir(t, tc.binding)
			if got := licenseRenewedBy(tc.lic, tc.status, tc.source(dir), dir); got != tc.want {
				t.Fatalf("renewed_by = %q, want %q", got, tc.want)
			}
		})
	}

	t.Run("a license with no term end says nothing", func(t *testing.T) {
		thisEdition.name = "community"
		perpetual := verifiedTestLicense(t, signTestLicense(t, license.Claims{Licensee: "No term", IssuedAt: now}))
		dir := t.TempDir()
		if got := licenseRenewedBy(perpetual, "perpetual", inDataDir(dir), dir); got != "" {
			t.Fatalf("renewed_by = %q, want none", got)
		}
	})

	t.Run("a connect record this server cannot read claims nothing", func(t *testing.T) {
		thisEdition.name = "enterprise"
		dir := t.TempDir()
		if err := os.MkdirAll(connectDir(dir), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(connectDir(dir), connectStateFileName), []byte(`{"schema":"unknown"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := licenseRenewedBy(fileV3, "valid", inDataDir(dir), dir); got != "" {
			t.Fatalf("renewed_by = %q, want none", got)
		}
	})
}

// The note `license status` prints names the action and the date, and only for the two values.
func TestRenewedByNoteNamesTheActionAndTheDate(t *testing.T) {
	end := time.Date(2027, 1, 14, 10, 0, 0, 0, time.UTC)
	file := license.RenewedByNote(license.RenewedByFile, end)
	for _, want := range []string{"install the license file for the next term before 2027-01-14T10:00:00Z", "olivares license install", "no restart"} {
		if !strings.Contains(file, want) {
			t.Fatalf("file note %q does not say %q", file, want)
		}
	}
	if service := license.RenewedByNote(license.RenewedByService, end); !strings.Contains(service, "nothing to do") || strings.Contains(service, "install") {
		t.Fatalf("service note = %q, want «nothing to do» and no install step", service)
	}
	if other := license.RenewedByNote("", end); other != "" {
		t.Fatalf("no value gives no note, got %q", other)
	}
}

// The console's license answer and server-info carry the same value, and the console answer
// carries the sentence `license status` prints. A Community engine holding a flat license
// installed from a file renews it by file.
func TestLicenseStatusAndServerInfoCarryRenewedBy(t *testing.T) {
	previous := thisEdition
	t.Cleanup(func() { thisEdition = previous })
	thisEdition.name = "community"
	svc, _, _ := newTestLicenseService(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	end := now.Add(25 * 24 * time.Hour)

	st, err := svc.LicenseStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.RenewedBy != "" || st.RenewalNote != "" || svc.LicenseDisplay().RenewedBy != "" {
		t.Fatalf("no license: renewed_by %q, note %q, server-info %q; want none", st.RenewedBy, st.RenewalNote, svc.LicenseDisplay().RenewedBy)
	}

	blob := signTestLicense(t, license.Claims{Licensee: "File fixture", IssuedAt: now, ExpiresAt: end})
	st, err = svc.InstallLicense(ctx, blob, false)
	if err != nil {
		t.Fatal(err)
	}
	if st.RenewedBy != license.RenewedByFile || st.RenewalNote != license.RenewedByNote(license.RenewedByFile, end) {
		t.Fatalf("installed from a file: renewed_by %q, note %q", st.RenewedBy, st.RenewalNote)
	}
	if got := svc.LicenseDisplay().RenewedBy; got != license.RenewedByFile {
		t.Fatalf("server-info renewed_by = %q, want file", got)
	}
	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	if wire["renewed_by"] != "file" || wire["renewal_note"] != st.RenewalNote {
		t.Fatalf("wire renewed_by = %v, renewal_note = %v", wire["renewed_by"], wire["renewal_note"])
	}
}

// `olivares license status` read offline from the data directory prints the same two fields.
func TestOfflineLicenseStatusPrintsRenewedBy(t *testing.T) {
	previous := thisEdition
	t.Cleanup(func() { thisEdition = previous })
	thisEdition.name = "community"
	dir := t.TempDir()
	now := time.Now().UTC().Truncate(time.Second)
	end := now.Add(25 * 24 * time.Hour)
	blob := signTestLicense(t, license.Claims{Licensee: "File fixture", IssuedAt: now, ExpiresAt: end})
	if err := os.WriteFile(licenseDataDirPath(dir), []byte(blob+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr, err := runCLIExit(t, "license", "status", "--data-dir", dir, "-o", "json")
	if code != 0 || err != nil {
		t.Fatalf("status: %d %v %s", code, err, stderr)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("status JSON: %v\n%s", err, stdout)
	}
	if got["status"] != "valid" || got["renewed_by"] != "file" || got["renewal_note"] != license.RenewedByNote(license.RenewedByFile, end) {
		t.Fatalf("status %v, renewed_by %v, renewal_note %v", got["status"], got["renewed_by"], got["renewal_note"])
	}
}
