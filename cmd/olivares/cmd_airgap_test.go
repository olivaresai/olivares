// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/cmd/olivares/exitcode"
	"github.com/olivaresai/olivares/core/airgap"
	"github.com/olivaresai/olivares/core/release"
)

func buildCLISyntheticKit(t *testing.T) (dir string, pubB64 string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	dir = t.TempDir()
	now := time.Now().UTC().Add(-time.Minute)
	expires := now.Add(24 * time.Hour)

	payload := []byte("hello-airgap")
	payloadPath := filepath.Join(dir, "VERIFY.md")
	if err := os.WriteFile(payloadPath, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	pSum := sha256.Sum256(payload)
	checksumsBytes := []byte(hex.EncodeToString(pSum[:]) + "  VERIFY.md\n")
	if err := os.WriteFile(filepath.Join(dir, airgap.ChecksumsFilename), checksumsBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	cSig := airgap.SignChecksums(checksumsBytes, priv)
	if err := os.WriteFile(filepath.Join(dir, airgap.ChecksumsSigFilename), []byte(base64.StdEncoding.EncodeToString(cSig)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cSum := sha256.Sum256(checksumsBytes)

	km := airgap.KitManifest{
		Schema:        airgap.KitSchema,
		SchemaVersion: airgap.KitSchemaVersion,
		KitID:         "kit-cli-test-001",
		Version:       "1.1.0",
		Channel:       release.ChannelStable,
		Edition:       "enterprise",
		CreatedAt:     now,
		ExpiresAt:     expires,
		TrustRoots: airgap.TrustRoots{
			OTAKeyFingerprint: release.Fingerprint(pub),
		},
		ChecksumsFile: airgap.ChecksumsRef{
			Path:    airgap.ChecksumsFilename,
			SHA256:  hex.EncodeToString(cSum[:]),
			SigPath: airgap.ChecksumsSigFilename,
		},
	}
	mBytes, err := json.MarshalIndent(km, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, airgap.ManifestFilename), mBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	mSig := airgap.SignManifest(mBytes, priv)
	if err := os.WriteFile(filepath.Join(dir, airgap.ManifestSigFilename), []byte(base64.StdEncoding.EncodeToString(mSig)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, base64.StdEncoding.EncodeToString(pub)
}

func TestAirgapVerifyCLI(t *testing.T) {
	dir, pubB64 := buildCLISyntheticKit(t)

	root := newRootCmd()
	var stdout bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"airgap", "verify", "--bundle", dir, "--pubkey", pubB64, "-o", "json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("airgap verify failed: %v", err)
	}
	var res airgap.VerifyResult
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatalf("unmarshal verify json: %v (output=%q)", err, stdout.String())
	}
	if res.Status != "ok" || res.KitID != "kit-cli-test-001" || res.FilesVerified != 1 {
		t.Fatalf("unexpected verify output: %+v", res)
	}
}

func TestAirgapStatusCLI(t *testing.T) {
	t.Setenv(airgap.EnvAirgap, "1")
	t.Setenv(airgap.EnvAirgapAllowCIDRs, "10.99.0.0/24")

	root := newRootCmd()
	var stdout bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"airgap", "status", "--data-dir", t.TempDir(), "-o", "json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("airgap status failed: %v", err)
	}
	var rep airgapStatusReport
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal status json: %v", err)
	}
	if !rep.AirgapMode || len(rep.AllowCIDRs) != 1 || rep.AllowCIDRs[0] != "10.99.0.0/24" {
		t.Fatalf("unexpected status report: %+v", rep)
	}
}

func TestAirgapEnterpriseVerbsRefuseInCommunity(t *testing.T) {
	if thisEdition.name == "enterprise" {
		t.Skip("community refusal test")
	}
	cases := []struct {
		name string
		args []string
	}{
		{name: "bundle", args: []string{"airgap", "bundle"}},
		{name: "import", args: []string{"airgap", "import"}},
		{name: "mirror", args: []string{"airgap", "mirror"}},
		{name: "lease", args: []string{"airgap", "lease"}},
		{name: "lease_request", args: []string{"airgap", "lease", "request", "--out", "-"}},
		{name: "lease_install", args: []string{"airgap", "lease", "install", "--lease", "/tmp/lease.txt"}},
		{name: "lease_status", args: []string{"airgap", "lease", "status"}},
		// The flags that only the Enterprise command has are refused by the edition too, not as unknown.
		{name: "bundle_of_the_guide", args: []string{
			"airgap", "bundle", "--version", "1.1.0", "--min-version", "1.0.0", "--edition", "enterprise", "--force",
			"--rpm-dir", "rpm", "--deb-dir", "deb", "--collector-image", "registry.example.com/collector:1.1.0",
			"--chart-sig", "chart.sig", "--chart-prov", "chart.prov", "--sbom-dir", "sbom", "--vex-dir", "vex",
			"--provenance-dir", "slsa", "--cosign-pubkey", "cosign.pub", "--rpm-gpg", "rpm.asc", "--apt-gpg", "apt.asc",
			"--revoke-serial", "s1", "--revoke-holder", "h1", "--license-key-epoch", "2",
		}},
		{name: "import_of_the_guide", args: []string{
			"airgap", "import", "--repo-dir", "repo", "--cosign-pubkey", "cosign.pub", "--license", "license.key",
			"--installed-version", "1.0.0", "--require-fips", "--require-stig", "--require-tools", "--allow-downgrade",
		}},
		{name: "mirror_of_the_guide", args: []string{
			"airgap", "mirror", "--insecure", "--values-out", "values.yaml", "--require-fips", "--require-stig",
		}},
		{name: "lease_request_tpm", args: []string{"airgap", "lease", "request", "--tpm-ak-handle", "0x81010002"}},
		{name: "lease_install_file", args: []string{"airgap", "lease", "install", "--file", "-", "--tpm-ak-handle", "0x81010002"}},
		{name: "lease_status_tpm", args: []string{
			"airgap", "lease", "status", "--tpm-device", "/dev/tpmrm0", "--tpm-nv-index", "0x01800001",
			"--tpm-ak-handle", "0x81010002", "--pkcs11-socket", "hsm.sock", "--pkcs11-key-id", "k1", "-o", "json",
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := newRootCmd()
			root.SetOut(&bytes.Buffer{})
			root.SetErr(&bytes.Buffer{})
			root.SetArgs(tc.args)
			err := root.Execute()
			if err == nil {
				t.Fatalf("expected edition refusal for %v, got nil", tc.args)
			}
			if got := exitcode.From(err); got != exitcode.Edition {
				t.Fatalf("exit code = %d, want %d (err=%v)", got, exitcode.Edition, err)
			}
			if !strings.Contains(err.Error(), "Olivares AI Enterprise") {
				t.Fatalf("refusal %q does not name Olivares AI Enterprise", err.Error())
			}
		})
	}
}
