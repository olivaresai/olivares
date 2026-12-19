// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package airgap

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/release"
	"github.com/olivaresai/olivares/core/sigbundle"
)

func sha256Of(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func testKeyPair(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519 key: %v", err)
	}
	return pub, priv
}

type syntheticKit struct {
	dir     string
	pub     ed25519.PublicKey
	priv    ed25519.PrivateKey
	now     time.Time
	expires time.Time
}

func buildSyntheticKit(t *testing.T, includeFIPS bool) syntheticKit {
	t.Helper()
	pub, priv := testKeyPair(t)
	dir := t.TempDir()
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	expires := now.Add(90 * 24 * time.Hour)

	writeFile := func(rel string, data []byte) string {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
		return sha256Of(data)
	}

	// Trust roots
	cosignPubBytes := []byte("-----BEGIN PUBLIC KEY-----\nTESTCOSIGNKEY\n-----END PUBLIC KEY-----\n")
	cosignPubSHA := writeFile("trust/cosign.pub", cosignPubBytes)
	rpmGPGSHA := writeFile("trust/rpm-gpg.asc", []byte("-----BEGIN PGP PUBLIC KEY BLOCK-----\nTESTGPG\n-----END PGP PUBLIC KEY BLOCK-----\n"))

	// OTA artifact + manifest
	otaArtifactBytes := []byte("fake-olivares-tar-gz-payload")
	otaArtifactSHA := writeFile("ota/olivares_1.1.0_linux_amd64.tar.gz", otaArtifactBytes)
	pct := 100
	otaManifest := release.Manifest{
		SchemaVersion: release.ManifestSchemaVersion,
		Channel:       release.ChannelStable,
		Version:       "1.1.0",
		MinVersion:    "1.0.0",
		ReleasedAt:    now,
		Expires:       &expires,
		Rollout:       release.Rollout{Percentage: &pct},
		Artifacts: []release.Artifact{
			{
				OS:       "linux",
				Arch:     "amd64",
				Filename: "olivares_1.1.0_linux_amd64.tar.gz",
				SHA256:   otaArtifactSHA,
				Size:     int64(len(otaArtifactBytes)),
			},
		},
	}
	otaManifestBytes, err := json.MarshalIndent(otaManifest, "", "  ")
	if err != nil {
		t.Fatalf("marshal ota manifest: %v", err)
	}
	otaManifestSHA := writeFile("ota/manifest.json", otaManifestBytes)
	otaSig := release.SignManifest(otaManifestBytes, priv)
	writeFile("ota/manifest.json.sig", []byte(base64.StdEncoding.EncodeToString(otaSig)+"\n"))

	// Packages (RPM)
	repomdSHA := writeFile("packages/rpm/repodata/repomd.xml", []byte("<repomd/>"))
	rpmBytes := []byte("fake-rpm-bytes")
	rpmSHA := writeFile("packages/rpm/olivares-server-1.1.0-1.x86_64.rpm", rpmBytes)

	// OCI layouts
	stdDigest := "sha256:" + sha256Of([]byte("oci-std"))
	writeFile("oci/engine-standard-amd64/index.json", []byte(`{"schemaVersion":2}`))
	images := []OCIImageEntry{
		{
			Role:                  "engine",
			Variant:               "standard",
			Arch:                  "amd64",
			Ref:                   "docker.io/olivaresai/olivares@" + stdDigest,
			Digest:                stdDigest,
			LayoutDir:             "oci/engine-standard-amd64",
			CosignVerifiedOffline: true,
		},
	}
	digestLines := []string{images[0].Ref}
	if includeFIPS {
		fipsDigest := "sha256:" + sha256Of([]byte("oci-fips"))
		writeFile("oci/engine-fips-amd64/index.json", []byte(`{"schemaVersion":2}`))
		images = append(images, OCIImageEntry{
			Role:                  "engine",
			Variant:               "fips",
			Arch:                  "amd64",
			Ref:                   "docker.io/olivaresai/olivares-fips@" + fipsDigest,
			Digest:                fipsDigest,
			LayoutDir:             "oci/engine-fips-amd64",
			CosignVerifiedOffline: true,
		})
		digestLines = append(digestLines, images[1].Ref)
	}
	digestsSHA := writeFile("oci/digests.txt", []byte(strings.Join(digestLines, "\n")+"\n"))

	// Chart
	chartSHA := writeFile("chart/olivares-1.1.0.tgz", []byte("fake-helm-chart"))
	writeFile("chart/olivares-1.1.0.tgz.sig", []byte("fake-cosign-sig"))

	// Tools mirror
	toolTarBytes := []byte("fake-tool-archive")
	toolTarSHA := writeFile("tools/claude/1.0.0/claude_1.0.0_linux_amd64.tar.gz", toolTarBytes)
	toolsIdx := ToolsIndex{
		Schema:        ToolsIndexSchema,
		SchemaVersion: ToolsIndexSchemaVersion,
		GeneratedAt:   now.UTC().Format(time.RFC3339),
		Tools: []ToolArchiveEntry{
			{
				ToolID:        "claude",
				Version:       "1.0.0",
				OS:            "linux",
				Arch:          "amd64",
				Path:          "claude/1.0.0/claude_1.0.0_linux_amd64.tar.gz",
				SHA256:        toolTarSHA,
				SizeBytes:     int64(len(toolTarBytes)),
				BinaryRelPath: "bin/claude",
				LicenseSPDX:   "Proprietary",
			},
		},
	}
	toolsIdxBytes, _ := json.MarshalIndent(toolsIdx, "", "  ")
	toolsIdxSHA := writeFile(ToolsIndexFilename, toolsIdxBytes)

	// Supply chain
	sbomSHA := writeFile("supply-chain/sbom/olivares-1.1.0.cdx.json", []byte(`{"bomFormat":"CycloneDX"}`))
	vexSHA := writeFile("supply-chain/vex/olivares-1.1.0.openvex.json", []byte(`{"@context":"https://openvex.dev/ns/v0.2.0"}`))
	provSHA := writeFile("supply-chain/provenance/olivares-1.1.0.intoto.jsonl", []byte(`{"_type":"https://in-toto.io/Statement/v1"}`))

	// Build checksums.sha256 over all payload files
	var rels []string
	if err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rels = append(rels, filepath.ToSlash(rel))
		return nil
	}); err != nil {
		t.Fatalf("walk kit: %v", err)
	}
	sort.Strings(rels)
	var sumLines []string
	for _, rel := range rels {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		sumLines = append(sumLines, sha256Of(b)+"  "+rel)
	}
	checksumsBytes := []byte(strings.Join(sumLines, "\n") + "\n")
	checksumsSHA := writeFile(ChecksumsFilename, checksumsBytes)
	checksumsSig := SignChecksums(checksumsBytes, priv)
	writeFile(ChecksumsSigFilename, []byte(base64.StdEncoding.EncodeToString(checksumsSig)+"\n"))

	// Build and sign airgap-manifest.v1.json
	km := KitManifest{
		Schema:        KitSchema,
		SchemaVersion: KitSchemaVersion,
		KitID:         "kit-unit-001",
		Version:       "1.1.0",
		MinVersion:    "1.0.0",
		Channel:       release.ChannelStable,
		Edition:       "enterprise",
		SetSlug:       "ent",
		CreatedAt:     now,
		ExpiresAt:     expires,
		TrustRoots: TrustRoots{
			OTAKeyFingerprint: release.Fingerprint(pub),
			CosignPubPath:     "trust/cosign.pub",
			CosignPubSHA256:   cosignPubSHA,
			RPMGPGPath:        "trust/rpm-gpg.asc",
			RPMGPGSHA256:      rpmGPGSHA,
		},
		ChecksumsFile: ChecksumsRef{
			Path:    ChecksumsFilename,
			SHA256:  checksumsSHA,
			SigPath: ChecksumsSigFilename,
		},
		OTA: &OTARef{
			ManifestPath:   "ota/manifest.json",
			ManifestSHA256: otaManifestSHA,
			SigPath:        "ota/manifest.json.sig",
			Platforms:      []string{"linux/amd64"},
		},
		Packages: &PackagesRef{
			RPM: &RPMRepoRef{
				RepomdPath:   "packages/rpm/repodata/repomd.xml",
				RepomdSHA256: repomdSHA,
				Packages: []PackageEntry{
					{
						Name:      "olivares-server",
						Version:   "1.1.0-1",
						Arch:      "x86_64",
						Path:      "packages/rpm/olivares-server-1.1.0-1.x86_64.rpm",
						SHA256:    rpmSHA,
						SizeBytes: int64(len(rpmBytes)),
					},
				},
			},
		},
		OCI: &OCIRef{
			DigestsPath:   "oci/digests.txt",
			DigestsSHA256: digestsSHA,
			Images:        images,
		},
		Chart: &ChartRef{
			Name:    "olivares",
			Version: "1.1.0",
			Path:    "chart/olivares-1.1.0.tgz",
			SHA256:  chartSHA,
			SigPath: "chart/olivares-1.1.0.tgz.sig",
		},
		Tools: &ToolsRef{
			IndexPath:   ToolsIndexFilename,
			IndexSHA256: toolsIdxSHA,
			Count:       1,
		},
		SupplyChain: &SupplyChainRef{
			SBOM:       []SupplyChainArtifact{{Format: "cyclonedx-1.6", Path: "supply-chain/sbom/olivares-1.1.0.cdx.json", SHA256: sbomSHA}},
			VEX:        []SupplyChainArtifact{{Format: "openvex", Path: "supply-chain/vex/olivares-1.1.0.openvex.json", SHA256: vexSHA}},
			Provenance: []SupplyChainArtifact{{Format: "slsa-v1.0", Path: "supply-chain/provenance/olivares-1.1.0.intoto.jsonl", SHA256: provSHA}},
		},
	}
	manifestBytes, err := json.MarshalIndent(km, "", "  ")
	if err != nil {
		t.Fatalf("marshal kit manifest: %v", err)
	}
	writeFile(ManifestFilename, manifestBytes)
	manifestSig := SignManifest(manifestBytes, priv)
	writeFile(ManifestSigFilename, []byte(base64.StdEncoding.EncodeToString(manifestSig)+"\n"))

	return syntheticKit{dir: dir, pub: pub, priv: priv, now: now, expires: expires}
}

func packDirToTarGz(t *testing.T, srcDir, topPrefix string) string {
	t.Helper()
	outPath := filepath.Join(t.TempDir(), "kit.tar.gz")
	f, err := os.Create(outPath)
	if err != nil {
		t.Fatalf("create tar.gz: %v", err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)

	err = filepath.WalkDir(srcDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(srcDir, p)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		if topPrefix != "" {
			name = topPrefix + "/" + name
		}
		if err := tw.WriteHeader(&tar.Header{
			Name:     name,
			Mode:     0o644,
			Size:     int64(len(b)),
			Typeflag: tar.TypeReg,
		}); err != nil {
			return err
		}
		_, err = tw.Write(b)
		return err
	})
	if err != nil {
		t.Fatalf("pack tar.gz: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close file: %v", err)
	}
	return outPath
}

func TestVerifyKitDirectoryAndTarGz(t *testing.T) {
	kit := buildSyntheticKit(t, true)
	opts := VerifyOptions{
		PubKey:       kit.pub,
		Now:          func() time.Time { return kit.now.Add(time.Hour) },
		RequireFIPS:  true,
		RequireTools: true,
	}

	res, err := VerifyKit(context.Background(), kit.dir, opts)
	if err != nil {
		t.Fatalf("VerifyKit(dir) failed: %v", err)
	}
	if res.Status != "ok" || !res.OTAVerified || !res.HasFIPS || !res.ChartVerified || res.ToolsCount != 1 || res.PackagesCount != 1 || res.SupplyChainCount != 3 {
		t.Fatalf("unexpected verify result: %+v", res)
	}

	tgz := packDirToTarGz(t, kit.dir, "olivares-airgap-1.1.0-ent")
	resTar, err := VerifyKit(context.Background(), tgz, opts)
	if err != nil {
		t.Fatalf("VerifyKit(tar.gz) failed: %v", err)
	}
	if resTar.KitID != res.KitID || resTar.FilesVerified != res.FilesVerified {
		t.Fatalf("tar.gz result differs from dir result: %+v vs %+v", resTar, res)
	}
}

func TestVerifyKitFailClosedNegativeCases(t *testing.T) {
	t.Run("no key fails closed", func(t *testing.T) {
		kit := buildSyntheticKit(t, false)
		_, err := VerifyKit(context.Background(), kit.dir, VerifyOptions{
			Now: func() time.Time { return kit.now.Add(time.Hour) },
		})
		if !errors.Is(err, ErrNoKey) {
			t.Fatalf("err = %v, want ErrNoKey", err)
		}
	})

	t.Run("tampered manifest fails signature", func(t *testing.T) {
		kit := buildSyntheticKit(t, false)
		p := filepath.Join(kit.dir, ManifestFilename)
		b, _ := os.ReadFile(p)
		b = append(b, ' ')
		_ = os.WriteFile(p, b, 0o644)
		_, err := VerifyKit(context.Background(), kit.dir, VerifyOptions{
			PubKey: kit.pub,
			Now:    func() time.Time { return kit.now.Add(time.Hour) },
		})
		if !errors.Is(err, ErrBadSignature) {
			t.Fatalf("err = %v, want ErrBadSignature", err)
		}
	})

	t.Run("cross-domain signature replay refused", func(t *testing.T) {
		kit := buildSyntheticKit(t, false)
		manifestRaw, _ := os.ReadFile(filepath.Join(kit.dir, ManifestFilename))
		wrongDomainSig := sigbundle.Sign(sigbundle.TagUpdateManifest, manifestRaw, kit.priv)
		_ = os.WriteFile(filepath.Join(kit.dir, ManifestSigFilename), wrongDomainSig, 0o644)
		_, err := VerifyKit(context.Background(), kit.dir, VerifyOptions{
			PubKey: kit.pub,
			Now:    func() time.Time { return kit.now.Add(time.Hour) },
		})
		if !errors.Is(err, ErrBadSignature) {
			t.Fatalf("err = %v, want ErrBadSignature", err)
		}
	})

	t.Run("expired kit refused (anti-freeze)", func(t *testing.T) {
		kit := buildSyntheticKit(t, false)
		_, err := VerifyKit(context.Background(), kit.dir, VerifyOptions{
			PubKey: kit.pub,
			Now:    func() time.Time { return kit.expires.Add(time.Second) },
		})
		if !errors.Is(err, ErrExpired) {
			t.Fatalf("err = %v, want ErrExpired", err)
		}
	})

	t.Run("min_version anti-rollback refused", func(t *testing.T) {
		kit := buildSyntheticKit(t, false)
		_, err := VerifyKit(context.Background(), kit.dir, VerifyOptions{
			PubKey:           kit.pub,
			Now:              func() time.Time { return kit.now.Add(time.Hour) },
			InstalledVersion: "0.9",
		})
		if !errors.Is(err, ErrRollback) {
			t.Fatalf("err = %v, want ErrRollback", err)
		}
	})

	t.Run("tampered cosign.pub fails checksum", func(t *testing.T) {
		kit := buildSyntheticKit(t, false)
		p := filepath.Join(kit.dir, "trust", "cosign.pub")
		_ = os.WriteFile(p, []byte("TAMPERED"), 0o644)
		_, err := VerifyKit(context.Background(), kit.dir, VerifyOptions{
			PubKey: kit.pub,
			Now:    func() time.Time { return kit.now.Add(time.Hour) },
		})
		if !errors.Is(err, ErrChecksumMismatch) {
			t.Fatalf("err = %v, want ErrChecksumMismatch", err)
		}
	})

	t.Run("tampered RPM fails checksum", func(t *testing.T) {
		kit := buildSyntheticKit(t, false)
		p := filepath.Join(kit.dir, "packages", "rpm", "olivares-server-1.1.0-1.x86_64.rpm")
		_ = os.WriteFile(p, []byte("corrupted-rpm"), 0o644)
		_, err := VerifyKit(context.Background(), kit.dir, VerifyOptions{
			PubKey: kit.pub,
			Now:    func() time.Time { return kit.now.Add(time.Hour) },
		})
		if !errors.Is(err, ErrChecksumMismatch) {
			t.Fatalf("err = %v, want ErrChecksumMismatch", err)
		}
	})

	t.Run("smuggled unlisted file refused", func(t *testing.T) {
		kit := buildSyntheticKit(t, false)
		_ = os.WriteFile(filepath.Join(kit.dir, "smuggled.sh"), []byte("#!/bin/sh\n"), 0o644)
		_, err := VerifyKit(context.Background(), kit.dir, VerifyOptions{
			PubKey: kit.pub,
			Now:    func() time.Time { return kit.now.Add(time.Hour) },
		})
		if !errors.Is(err, ErrUnlistedFile) {
			t.Fatalf("err = %v, want ErrUnlistedFile", err)
		}
	})

	t.Run("missing listed file refused", func(t *testing.T) {
		kit := buildSyntheticKit(t, false)
		_ = os.Remove(filepath.Join(kit.dir, "supply-chain", "vex", "olivares-1.1.0.openvex.json"))
		_, err := VerifyKit(context.Background(), kit.dir, VerifyOptions{
			PubKey: kit.pub,
			Now:    func() time.Time { return kit.now.Add(time.Hour) },
		})
		if !errors.Is(err, ErrMissingFile) {
			t.Fatalf("err = %v, want ErrMissingFile", err)
		}
	})

	t.Run("require-fips enforced", func(t *testing.T) {
		kit := buildSyntheticKit(t, false)
		_, err := VerifyKit(context.Background(), kit.dir, VerifyOptions{
			PubKey:      kit.pub,
			Now:         func() time.Time { return kit.now.Add(time.Hour) },
			RequireFIPS: true,
		})
		if !errors.Is(err, ErrRequirementUnmet) {
			t.Fatalf("err = %v, want ErrRequirementUnmet", err)
		}
	})
}

func TestOpenKitRejectsPathTraversalAndSymlinkArchives(t *testing.T) {
	makeArchive := func(hdr *tar.Header, body []byte) string {
		p := filepath.Join(t.TempDir(), "evil.tar.gz")
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		gz := gzip.NewWriter(f)
		tw := tar.NewWriter(gz)
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if len(body) > 0 {
			if _, err := tw.Write(body); err != nil {
				t.Fatal(err)
			}
		}
		_ = tw.Close()
		_ = gz.Close()
		_ = f.Close()
		return p
	}

	traversal := makeArchive(&tar.Header{
		Name:     "../escape.txt",
		Mode:     0o644,
		Size:     4,
		Typeflag: tar.TypeReg,
	}, []byte("evil"))
	if _, _, err := OpenKit(traversal, ArchiveOptions{}); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("traversal archive err = %v, want ErrUnsafePath", err)
	}

	symlink := makeArchive(&tar.Header{
		Name:     "link",
		Linkname: "/etc/passwd",
		Typeflag: tar.TypeSymlink,
	}, nil)
	if _, _, err := OpenKit(symlink, ArchiveOptions{}); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("symlink archive err = %v, want ErrUnsafePath", err)
	}
}
