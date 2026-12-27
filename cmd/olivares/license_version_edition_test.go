// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/license"
)

// versionTestCredential signs a v3 credential for product whose paid term ends at paidThrough.
func versionTestCredential(t *testing.T, priv ed25519.PrivateKey, product string, paidThrough time.Time) string {
	t.Helper()
	kid, err := license.KeyID(priv.Public().(ed25519.PublicKey))
	if err != nil {
		t.Fatal(err)
	}
	iat := paidThrough.Add(-400 * 24 * time.Hour).UTC().Format(time.RFC3339)
	end := paidThrough.UTC().Format(time.RFC3339)
	payload := fmt.Sprintf(`{"schema":"olivares.commercial.credential.v3","serial":"cred_version","issue_seq":1,"key_id":%q,`+
		`"key_epoch":1,"issued_at":%q,"not_before":%q,"entity_id":"cus_1","deployment_id":"dep_version","purpose":"production",`+
		`"licensee":{"display_name":"Version Test S.L."},"grants":[{"grant_id":"gr_base","order_line_id":"ol_base",`+
		`"product_id":%q,"kind":"base","cadence":"year","paid_through":%q,`+
		`"expires_at":%q,"issuance_phase":"term","guarantee_deadline":null,`+
		`"promotion_hold_deadline":null,"lease_until":null}]}`, kid, iat, iat, product, end, end)
	enc := base64.RawURLEncoding
	return enc.EncodeToString([]byte(payload)) + "." + enc.EncodeToString(ed25519.Sign(priv, []byte(payload)))
}

// `olivares version` names the edition the license on this host entitles, in every license state
// of a licensed build, and says what `olivares license status`, the console's license read
// (GET /v1/console/license, server-info, Settings › Edition) say: the build's own name was printed
// whatever the license entitled, so an Engineer activation read "Business, license valid".
func TestVersionNamesTheLicensedEditionAsEverySurfaceDoes(t *testing.T) {
	priv := license.DevPrivateKey()
	if priv == nil || !license.HasDevKey {
		t.Skip("this build embeds no dev key")
	}
	previous := thisEdition
	previousUnit := unitLicenseDataDir
	t.Cleanup(func() { thisEdition, unitLicenseDataDir = previous, previousUnit })
	t.Setenv("OLIVARES_LICENSE", "")
	t.Setenv("OLIVARES_LICENSE_PATH", "")
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	unitLicenseDataDir = t.TempDir()

	year := time.Now().Add(365 * 24 * time.Hour)
	for _, tc := range []struct {
		name, blob, edition, status, want string
	}{
		{"no license on the licensed build", "", "community", "none", "Community, license none"},
		{"an Engineer activation", versionTestCredential(t, priv, "self_hosted.engineer", year), "engineer", "valid", "Engineer, license valid"},
		{"a Business license", versionTestCredential(t, priv, "self_hosted.business", year), "business", "valid", "Business, license valid"},
		{"an Enterprise license", versionTestCredential(t, priv, "self_hosted.enterprise", year), "enterprise", "valid", "Enterprise, license valid"},
		{"a flat Business license", signTestLicence(t, "Acme Ltd", year), "business", "valid", "Business, license valid"},
		{"a Business license in its renewal grace", trustTestGraceCredential(t, priv, "dep_version", 1, time.Now()), "business", "grace", "Business, license grace"},
		{"an expired Engineer license", versionTestCredential(t, priv, "self_hosted.engineer", time.Now().Add(-90*24*time.Hour)), "community", "expired", "Engineer, license expired"},
		{"a license that does not verify", "not-a-license", "community", "invalid", "Community, license invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			thisEdition = editionPorts{name: "enterprise"}
			dir := t.TempDir()
			t.Setenv("OLIVARES_DATA_DIR", dir)
			if tc.blob != "" {
				if err := os.WriteFile(licenseDataDirPath(dir), []byte(tc.blob+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			for _, args := range [][]string{{"version"}, {"--version"}} {
				out, err := runRootForTest(t, args...)
				if err != nil {
					t.Fatalf("%v: %v\n%s", args, err, out)
				}
				if !strings.Contains(out, version+" "+tc.want+" (commit ") {
					t.Errorf("%v printed %q; want %q", args, out, tc.want)
				}
			}

			code, stdout, stderr, err := runCLIExit(t, "license", "status", "--data-dir", dir, "-o", "json")
			if code != exitcode.OK || err != nil {
				t.Fatalf("license status: %d %v %s", code, err, stderr)
			}
			var st map[string]any
			if err := json.Unmarshal([]byte(stdout), &st); err != nil {
				t.Fatalf("license status JSON: %v\n%s", err, stdout)
			}
			if st["licensed_edition"] != tc.edition || st["status"] != tc.status {
				t.Fatalf("license status says %v %v; version says %q", st["licensed_edition"], st["status"], tc.want)
			}

			svc, _ := newDirLicenseService(t, dir)
			if got := svc.LicenseDisplay().LicensedEdition; got != tc.edition {
				t.Fatalf("server-info licensed_edition = %q; want %q", got, tc.edition)
			}
			api, err := svc.LicenseStatus(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if api.LicensedEdition != tc.edition || api.Status != tc.status {
				t.Fatalf("GET /v1/console/license = %q %q; want %q %q", api.LicensedEdition, api.Status, tc.edition, tc.status)
			}
		})
	}

	t.Run("--data-dir names the server that is meant, and only that one", func(t *testing.T) {
		thisEdition = editionPorts{name: "enterprise"}
		t.Setenv("OLIVARES_DATA_DIR", "")
		served, empty := t.TempDir(), t.TempDir()
		for dir, product := range map[string]string{served: "self_hosted.engineer", unitLicenseDataDir: "self_hosted.business"} {
			if err := os.WriteFile(licenseDataDirPath(dir), []byte(versionTestCredential(t, priv, product, year)+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		for dir, want := range map[string]string{served: "Engineer, license valid", empty: "Community, license none"} {
			out, err := runRootForTest(t, "version", "--data-dir", dir)
			if err != nil || !strings.Contains(out, version+" "+want+" (commit ") {
				t.Errorf("version --data-dir printed %q (%v); want %q", out, err, want)
			}
		}
	})

	t.Run("a license this shell cannot read names the build, not an edition", func(t *testing.T) {
		thisEdition = editionPorts{name: "enterprise"}
		dir := t.TempDir()
		t.Setenv("OLIVARES_DATA_DIR", dir)
		t.Setenv("OLIVARES_LICENSE_PATH", dir+"/missing.key")
		if s := editionSummary(""); s != "Olivares AI Engineer or Olivares AI Business (its license is not readable here), license unknown" {
			t.Fatalf("editionSummary() = %q", s)
		}
	})
}
