// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/internal/store/sqlstore"
	"github.com/olivaresai/olivares/core/store"
)

// A console backup carries the license as the CLI's does: the files SealLicense seals travel in
// the bundle's license section, authenticated and sealed, and the connection folder they carry
// is no longer named among what the backup leaves out.
func TestDRConsoleBackupCarriesTheLicense(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := audit.NewSigner(key)
	if err != nil {
		t.Fatal(err)
	}
	st, err := sqlstore.Open(ctx, store.Config{Engine: store.EngineSQLite, DSN: filepath.Join(dir, "olivares.db"), SignEvent: signer.SignEvent}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.System(ctx, func(sys store.SystemScope) error { _, err := sys.EnsureSystemTenant(ctx); return err }); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "audit-signing.key"), []byte(base64.StdEncoding.EncodeToString(key)), 0o600); err != nil {
		t.Fatal(err)
	}
	const licenseBody = "CONSOLE-LICENSE-BODY-3f9a"
	const identityBody = "CONSOLE-CONNECT-IDENTITY-81c2"
	connectLeft := dr.NotIncluded{Kind: dr.TreeKindData, Name: dr.LicenseConnectDir, Path: filepath.Join(dir, dr.LicenseConnectDir), Reason: "skipped"}
	overridden := dr.NotIncluded{Kind: dr.TreeKindData, Name: "license-override", Path: "/etc/olivares/license.key", Reason: "supplied outside the data directory"}
	sealedLicense := false
	h := newHarnessOptsFromStoreSource(t, harnessStoreSource{borrowed: st}, func(o *api.Options) {
		o.Signer = signer
		o.Version = "1.10.2"
		o.DR = &api.DRConfig{
			DataDir:    dir,
			EngineKind: "sqlite",
			SealLicense: func(c *dr.KeyCipher) (map[string][]byte, *dr.LicenseCustody, []dr.NotIncluded, error) {
				sealedLicense = true
				sealed := map[string][]byte{}
				lc := &dr.LicenseCustody{Server: dr.LicenseServerID("console-source"), Activation: true}
				for name, body := range map[string]string{dr.LicenseFileName: licenseBody, dr.LicenseConnectName("identity.key"): identityBody} {
					blob, err := c.Seal([]byte(body))
					if err != nil {
						return nil, nil, nil, err
					}
					sealed[dr.LicenseBundlePath(name)] = blob
					lc.Files = append(lc.Files, dr.KeyRef{File: dr.LicenseBundlePath(name), Name: name, Role: dr.RoleOther})
				}
				return sealed, lc, []dr.NotIncluded{overridden}, nil
			},
			HostTrees: func(context.Context, string) ([]dr.TreeSource, []dr.NotIncluded, error) {
				return nil, []dr.NotIncluded{connectLeft}, nil
			},
		}
	})
	admin := h.adminLogin()
	const passphrase = "console-license-passphrase"
	r := h.do("POST", "/v1/console/dr/backup", admin, map[string]any{"passphrase": passphrase}, nil)
	if r.code != http.StatusAccepted {
		t.Fatalf("backup: %d %s", r.code, r.raw)
	}
	waitForDRJob(t, h, admin, r)
	bundles, err := filepath.Glob(filepath.Join(dir, "backups", "*.drbundle"))
	if err != nil || len(bundles) != 1 {
		jobs := h.do("GET", "/v1/console/dr/jobs", admin, nil, nil)
		t.Fatalf("bundles = %v (%v); jobs %s", bundles, err, jobs.raw)
	}
	if !sealedLicense {
		t.Fatal("the console backup never asked for the license")
	}
	bundle := mustRead(t, bundles[0])
	raw := bundle
	if zr, err := gzip.NewReader(bytes.NewReader(bundle)); err == nil {
		if plain, err := io.ReadAll(zr); err == nil {
			raw = plain
		}
	}
	for _, secret := range []string{licenseBody, identityBody} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatalf("%q travels in the clear in the console's bundle", secret)
		}
	}
	extracted := t.TempDir()
	manifest, params, err := dr.ExtractBundle(bytes.NewReader(bundle), extracted)
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := dr.OpenCipher([]byte(passphrase), params)
	if err != nil {
		t.Fatal(err)
	}
	if err := dr.VerifyBundleIntegrity(extracted, manifest, params, cipher, false); err != nil {
		t.Fatal(err)
	}
	if !manifest.License.CarriesLicense() || len(manifest.License.ConnectFiles()) != 1 {
		t.Fatalf("the console bundle's license section = %+v", manifest.License)
	}
	blob, err := os.ReadFile(filepath.Join(extracted, filepath.FromSlash(dr.LicenseBundlePath(dr.LicenseFileName))))
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := cipher.Open(blob); err != nil || string(plain) != licenseBody {
		t.Fatalf("the carried license opens to %q, %v", plain, err)
	}
	listedOverride := false
	for _, n := range manifest.NotIncluded {
		if n.Kind == dr.TreeKindData && n.Name == dr.LicenseConnectDir {
			t.Fatalf("the console bundle carries the connection folder and still says it leaves it out: %+v", manifest.NotIncluded)
		}
		if n == overridden {
			listedOverride = true
		}
	}
	if !listedOverride {
		t.Fatalf("the console bundle does not name the license it left out: %+v", manifest.NotIncluded)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
