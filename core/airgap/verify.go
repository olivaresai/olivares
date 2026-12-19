// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package airgap

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/release"
	"github.com/olivaresai/olivares/core/sigbundle"
)

// Verification sentinel errors. All verification failures are fail-closed.
var (
	// ErrNoKey is returned when no OTA verification key is embedded or supplied.
	ErrNoKey = errors.New("airgap: no OTA verification key (pass --pubkey <base64|@file>)")
	// ErrBadSignature is returned when a detached Ed25519 signature fails verification.
	ErrBadSignature = errors.New("airgap: detached Ed25519 signature verification failed")
	// ErrExpired is returned when the kit manifest is past its expires_at anti-freeze bound.
	ErrExpired = errors.New("airgap: kit manifest is expired")
	// ErrChecksumMismatch is returned when a file's SHA-256 does not match its signed digest.
	ErrChecksumMismatch = errors.New("airgap: file SHA-256 mismatch")
	// ErrMissingFile is returned when a file listed in checksums.sha256 or the manifest is absent.
	ErrMissingFile = errors.New("airgap: expected kit file is missing")
	// ErrUnlistedFile is returned when an unexpected file exists in the kit outside checksums.sha256.
	ErrUnlistedFile = errors.New("airgap: unlisted file present in kit")
	// ErrUnsafePath is returned when an archive or manifest contains an unsafe path or disallowed file type.
	ErrUnsafePath = errors.New("airgap: unsafe path or disallowed file type")
	// ErrRequirementUnmet is returned when an operator requirement (--require-fips, --require-stig, --require-tools) is not satisfied.
	ErrRequirementUnmet = errors.New("airgap: required kit component not present")
	// ErrRollback is returned when anti-rollback checks fail against an installed version.
	ErrRollback = errors.New("airgap: installed version does not meet kit min_version requirement")
)

// CosignVerifyFunc is an optional offline cosign verifier callback for OCI layouts
// and Helm charts. cosignPubPath is the verified path to trust/cosign.pub or the
// operator's explicit --cosign-pubkey.
type CosignVerifyFunc func(ctx context.Context, kitDir string, m KitManifest, cosignPubPath string) error

// VerifyOptions configures offline Air-Gap Kit v1 verification.
type VerifyOptions struct {
	// PubKey is the trusted Ed25519 OTA public key. When nil, VerifyKit uses
	// release.EmbeddedKey() and fails closed with ErrNoKey if none is embedded.
	PubKey ed25519.PublicKey
	// CosignPubKeyPath optionally pins an external cosign public key file instead of
	// the kit's trust/cosign.pub.
	CosignPubKeyPath string
	// Now overrides the current UTC clock for expiry checks (test/audit seam).
	Now func() time.Time
	// InstalledVersion, when non-empty, checks min_version compatibility against the node.
	InstalledVersion string
	// RequireFIPS fails verification unless the kit includes at least one FIPS OCI image variant.
	RequireFIPS bool
	// RequireSTIG fails verification unless the kit includes at least one STIG OCI image variant.
	RequireSTIG bool
	// RequireTools fails verification unless the kit includes at least one verified AI tool tarball.
	RequireTools bool
	// VerifyCosign, when non-nil, runs offline cosign signature checks on OCI images and Helm chart.
	VerifyCosign CosignVerifyFunc
	// Archive configures archive extraction limits when bundlePath is an archive file.
	Archive ArchiveOptions
}

// VerifyResult is the machine-readable report emitted by VerifyKit.
type VerifyResult struct {
	Status           string    `json:"status"`
	KitID            string    `json:"kit_id"`
	Version          string    `json:"version"`
	MinVersion       string    `json:"min_version,omitempty"`
	Channel          string    `json:"channel"`
	Edition          string    `json:"edition"`
	SetSlug          string    `json:"set_slug,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
	ExpiresAt        time.Time `json:"expires_at"`
	KeyFingerprint   string    `json:"key_fingerprint"`
	FilesVerified    int       `json:"files_verified"`
	OTAVerified      bool      `json:"ota_verified"`
	PackagesCount    int       `json:"packages_count"`
	OCIImagesCount   int       `json:"oci_images_count"`
	HasFIPS          bool      `json:"has_fips"`
	HasSTIG          bool      `json:"has_stig"`
	ChartVerified    bool      `json:"chart_verified"`
	ToolsCount       int       `json:"tools_count"`
	SupplyChainCount int       `json:"supply_chain_count"`
	CosignPubSHA256  string    `json:"cosign_pub_sha256,omitempty"`
	VerifiedAt       time.Time `json:"verified_at"`
}

// VerifyKit performs fail-closed offline cryptographic verification of an Air-Gap Kit v1
// directory or archive (.tar.zst, .tar.gz, .tar). It never touches the network or mutates
// host state.
func VerifyKit(ctx context.Context, bundlePath string, opts VerifyOptions) (VerifyResult, error) {
	if err := ctx.Err(); err != nil {
		return VerifyResult{}, err
	}

	pub := opts.PubKey
	if len(pub) == 0 {
		pub = release.EmbeddedKey()
	}
	if len(pub) != ed25519.PublicKeySize {
		return VerifyResult{}, ErrNoKey
	}

	now := time.Now().UTC()
	if opts.Now != nil {
		now = opts.Now().UTC()
	}

	// Step 1: Path & archive safety.
	kitDir, cleanup, err := OpenKit(bundlePath, opts.Archive)
	if err != nil {
		return VerifyResult{}, err
	}
	if cleanup != nil {
		defer cleanup()
	}

	// Step 2: Primary trust root (Ed25519 OTA key over verbatim manifest bytes BEFORE parsing).
	manifestRaw, err := readRegularFile(filepath.Join(kitDir, ManifestFilename))
	if err != nil {
		return VerifyResult{}, fmt.Errorf("%w: %s: %v", ErrMissingFile, ManifestFilename, err)
	}
	manifestSigRaw, err := readRegularFile(filepath.Join(kitDir, ManifestSigFilename))
	if err != nil {
		return VerifyResult{}, fmt.Errorf("%w: %s: %v", ErrMissingFile, ManifestSigFilename, err)
	}
	if err := verifyDomainSignature(sigbundle.TagAirgapKitManifest, manifestRaw, manifestSigRaw, pub); err != nil {
		return VerifyResult{}, fmt.Errorf("%w: %s: %v", ErrBadSignature, ManifestFilename, err)
	}

	// Step 3: Strict parse, freshness (anti-freeze), and anti-rollback checks.
	m, err := ParseManifest(manifestRaw)
	if err != nil {
		return VerifyResult{}, err
	}
	if m.Expired(now) {
		return VerifyResult{}, fmt.Errorf("%w: expired at %s (now %s)", ErrExpired, m.ExpiresAt.UTC().Format(time.RFC3339), now.Format(time.RFC3339))
	}
	if opts.InstalledVersion != "" && m.MinVersion != "" {
		installedVer, err := release.ParseBuildVersion(opts.InstalledVersion)
		if err != nil {
			return VerifyResult{}, fmt.Errorf("airgap: invalid installed version %q: %w", opts.InstalledVersion, err)
		}
		minVer, err := release.ParseVersion(m.MinVersion)
		if err != nil {
			return VerifyResult{}, fmt.Errorf("airgap: invalid manifest min_version %q: %w", m.MinVersion, err)
		}
		if release.Compare(installedVer, minVer) < 0 {
			return VerifyResult{}, fmt.Errorf("%w: installed %s < required min_version %s", ErrRollback, opts.InstalledVersion, m.MinVersion)
		}
	}

	// Step 4: Full-tree checksum binding (signed checksums.sha256 + complete tree walk).
	checksumsRel, err := SafeRelPath(m.ChecksumsFile.Path)
	if err != nil {
		return VerifyResult{}, err
	}
	checksumsSigRel, err := SafeRelPath(m.ChecksumsFile.SigPath)
	if err != nil {
		return VerifyResult{}, err
	}
	checksumsRaw, err := readRegularFile(filepath.Join(kitDir, filepath.FromSlash(checksumsRel)))
	if err != nil {
		return VerifyResult{}, fmt.Errorf("%w: %s: %v", ErrMissingFile, checksumsRel, err)
	}
	checksumsSigRaw, err := readRegularFile(filepath.Join(kitDir, filepath.FromSlash(checksumsSigRel)))
	if err != nil {
		return VerifyResult{}, fmt.Errorf("%w: %s: %v", ErrMissingFile, checksumsSigRel, err)
	}
	if err := verifyDomainSignature(sigbundle.TagAirgapKitChecksums, checksumsRaw, checksumsSigRaw, pub); err != nil {
		return VerifyResult{}, fmt.Errorf("%w: %s: %v", ErrBadSignature, checksumsRel, err)
	}
	if err := verifyBytesSHA256(checksumsRaw, m.ChecksumsFile.SHA256, checksumsRel); err != nil {
		return VerifyResult{}, err
	}
	sums, err := release.ParseChecksums(checksumsRaw)
	if err != nil {
		return VerifyResult{}, fmt.Errorf("airgap: parse %s: %w", checksumsRel, err)
	}
	// Normalize and validate every path in checksums.sha256.
	normalizedSums := make(map[string]string, len(sums))
	for rawName, digest := range sums {
		cleanName, err := SafeRelPath(rawName)
		if err != nil {
			return VerifyResult{}, fmt.Errorf("airgap: checksums entry %q: %w", rawName, err)
		}
		if _, dup := normalizedSums[cleanName]; dup {
			return VerifyResult{}, fmt.Errorf("airgap: duplicate normalized checksums entry %q", cleanName)
		}
		normalizedSums[cleanName] = digest
	}

	// Walk the entire kit directory: reject symlinks/non-regular files, verify every payload file
	// is listed in checksums.sha256 with matching digest, and ensure no listed file is missing.
	metaFiles := map[string]struct{}{
		ManifestFilename:    {},
		ManifestSigFilename: {},
		checksumsRel:        {},
		checksumsSigRel:     {},
	}
	actualDigests := make(map[string]string, len(normalizedSums))
	err = filepath.WalkDir(kitDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if p == kitDir {
			return nil
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: symlink %q inside kit", ErrUnsafePath, p)
		}
		if info.IsDir() {
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%w: non-regular file %q inside kit", ErrUnsafePath, p)
		}
		relFS, err := filepath.Rel(kitDir, p)
		if err != nil {
			return err
		}
		rel := filepath.ToSlash(relFS)
		if _, isMeta := metaFiles[rel]; isMeta {
			return nil
		}
		want, listed := normalizedSums[rel]
		if !listed {
			return fmt.Errorf("%w: %s", ErrUnlistedFile, rel)
		}
		got, err := fileSHA256(p)
		if err != nil {
			return err
		}
		if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
			return fmt.Errorf("%w: %s (got %s, want %s)", ErrChecksumMismatch, rel, got, want)
		}
		actualDigests[rel] = got
		return nil
	})
	if err != nil {
		return VerifyResult{}, err
	}
	for listedPath := range normalizedSums {
		if _, isMeta := metaFiles[listedPath]; isMeta {
			continue
		}
		if _, seen := actualDigests[listedPath]; !seen {
			return VerifyResult{}, fmt.Errorf("%w: %s (listed in %s)", ErrMissingFile, listedPath, checksumsRel)
		}
	}

	res := VerifyResult{
		Status:         "ok",
		KitID:          m.KitID,
		Version:        m.Version,
		MinVersion:     m.MinVersion,
		Channel:        m.Channel,
		Edition:        m.Edition,
		SetSlug:        m.SetSlug,
		CreatedAt:      m.CreatedAt,
		ExpiresAt:      m.ExpiresAt,
		KeyFingerprint: release.Fingerprint(pub),
		FilesVerified:  len(actualDigests),
		VerifiedAt:     now,
	}

	// Step 5: OTA cross-check (if present).
	if m.OTA != nil {
		if err := verifyManifestFileDigest(actualDigests, m.OTA.ManifestPath, m.OTA.ManifestSHA256); err != nil {
			return VerifyResult{}, err
		}
		otaRaw, err := readRegularFile(filepath.Join(kitDir, filepath.FromSlash(m.OTA.ManifestPath)))
		if err != nil {
			return VerifyResult{}, fmt.Errorf("%w: %s: %v", ErrMissingFile, m.OTA.ManifestPath, err)
		}
		otaSigRaw, err := readRegularFile(filepath.Join(kitDir, filepath.FromSlash(m.OTA.SigPath)))
		if err != nil {
			return VerifyResult{}, fmt.Errorf("%w: %s: %v", ErrMissingFile, m.OTA.SigPath, err)
		}
		otaManifest, err := release.VerifyManifest(otaRaw, otaSigRaw, pub)
		if err != nil {
			return VerifyResult{}, fmt.Errorf("%w: ota manifest: %v", ErrBadSignature, err)
		}
		if otaManifest.Version != m.Version {
			return VerifyResult{}, fmt.Errorf("airgap: ota manifest version %q disagrees with kit version %q", otaManifest.Version, m.Version)
		}
		if otaManifest.Channel != m.Channel {
			return VerifyResult{}, fmt.Errorf("airgap: ota manifest channel %q disagrees with kit channel %q", otaManifest.Channel, m.Channel)
		}
		otaDir := path.Dir(m.OTA.ManifestPath)
		for _, art := range otaManifest.Artifacts {
			artPath := path.Join(otaDir, art.Filename)
			if otaDir == "." {
				artPath = art.Filename
			}
			if err := verifyManifestFileDigest(actualDigests, artPath, art.SHA256); err != nil {
				return VerifyResult{}, fmt.Errorf("airgap: ota artifact %s: %w", art.Filename, err)
			}
		}
		res.OTAVerified = true
	}

	// Step 6: Secondary trust root (cosign.pub) + OCI layouts + Helm chart verification.
	cosignPubPath := ""
	if opts.CosignPubKeyPath != "" {
		b, err := readRegularFile(opts.CosignPubKeyPath)
		if err != nil {
			return VerifyResult{}, fmt.Errorf("%w: --cosign-pubkey %q: %v", ErrMissingFile, opts.CosignPubKeyPath, err)
		}
		sum := sha256.Sum256(b)
		res.CosignPubSHA256 = hex.EncodeToString(sum[:])
		cosignPubPath = opts.CosignPubKeyPath
	} else if m.TrustRoots.CosignPubPath != "" {
		if err := verifyManifestFileDigest(actualDigests, m.TrustRoots.CosignPubPath, m.TrustRoots.CosignPubSHA256); err != nil {
			return VerifyResult{}, err
		}
		res.CosignPubSHA256 = m.TrustRoots.CosignPubSHA256
		cosignPubPath = filepath.Join(kitDir, filepath.FromSlash(m.TrustRoots.CosignPubPath))
	}

	if m.TrustRoots.RPMGPGPath != "" {
		if err := verifyManifestFileDigest(actualDigests, m.TrustRoots.RPMGPGPath, m.TrustRoots.RPMGPGSHA256); err != nil {
			return VerifyResult{}, err
		}
	}
	if m.TrustRoots.APTGPGPath != "" {
		if err := verifyManifestFileDigest(actualDigests, m.TrustRoots.APTGPGPath, m.TrustRoots.APTGPGSHA256); err != nil {
			return VerifyResult{}, err
		}
	}

	if m.OCI != nil {
		if err := verifyManifestFileDigest(actualDigests, m.OCI.DigestsPath, m.OCI.DigestsSHA256); err != nil {
			return VerifyResult{}, err
		}
		digestsRaw, err := readRegularFile(filepath.Join(kitDir, filepath.FromSlash(m.OCI.DigestsPath)))
		if err != nil {
			return VerifyResult{}, fmt.Errorf("%w: %s: %v", ErrMissingFile, m.OCI.DigestsPath, err)
		}
		digestLines := countNonEmptyLines(digestsRaw)
		if digestLines != len(m.OCI.Images) {
			return VerifyResult{}, fmt.Errorf("airgap: %s lists %d images but manifest declares %d", m.OCI.DigestsPath, digestLines, len(m.OCI.Images))
		}
		for _, img := range m.OCI.Images {
			layoutFull := filepath.Join(kitDir, filepath.FromSlash(img.LayoutDir))
			fi, err := os.Lstat(layoutFull)
			if err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
				return VerifyResult{}, fmt.Errorf("%w: oci layout directory %s", ErrMissingFile, img.LayoutDir)
			}
			switch strings.ToLower(strings.TrimSpace(img.Variant)) {
			case "fips":
				res.HasFIPS = true
			case "stig":
				res.HasSTIG = true
			}
		}
		res.OCIImagesCount = len(m.OCI.Images)
	}

	if m.Chart != nil {
		if err := verifyManifestFileDigest(actualDigests, m.Chart.Path, m.Chart.SHA256); err != nil {
			return VerifyResult{}, err
		}
		if _, ok := actualDigests[m.Chart.SigPath]; !ok {
			return VerifyResult{}, fmt.Errorf("%w: chart signature %s", ErrMissingFile, m.Chart.SigPath)
		}
		if m.Chart.ProvPath != "" {
			if _, ok := actualDigests[m.Chart.ProvPath]; !ok {
				return VerifyResult{}, fmt.Errorf("%w: chart provenance %s", ErrMissingFile, m.Chart.ProvPath)
			}
		}
		res.ChartVerified = true
	}

	if opts.VerifyCosign != nil && (m.OCI != nil || m.Chart != nil) {
		if cosignPubPath == "" {
			return VerifyResult{}, fmt.Errorf("%w: cosign verification requested but kit has no trust_roots.cosign_pub_path and --cosign-pubkey was not set", ErrMissingFile)
		}
		if err := opts.VerifyCosign(ctx, kitDir, m, cosignPubPath); err != nil {
			return VerifyResult{}, fmt.Errorf("%w: cosign offline verification: %v", ErrBadSignature, err)
		}
	}

	// Step 7: OS packages, AI tools mirror, supply-chain documents, and operator requirements.
	if m.Packages != nil {
		if m.Packages.RPM != nil {
			if err := verifyManifestFileDigest(actualDigests, m.Packages.RPM.RepomdPath, m.Packages.RPM.RepomdSHA256); err != nil {
				return VerifyResult{}, err
			}
			for _, p := range m.Packages.RPM.Packages {
				if err := verifyManifestFileDigest(actualDigests, p.Path, p.SHA256); err != nil {
					return VerifyResult{}, err
				}
				res.PackagesCount++
			}
		}
		if m.Packages.DEB != nil {
			if err := verifyManifestFileDigest(actualDigests, m.Packages.DEB.ReleasePath, m.Packages.DEB.ReleaseSHA256); err != nil {
				return VerifyResult{}, err
			}
			for _, p := range m.Packages.DEB.Packages {
				if err := verifyManifestFileDigest(actualDigests, p.Path, p.SHA256); err != nil {
					return VerifyResult{}, err
				}
				res.PackagesCount++
			}
		}
	}

	if m.Tools != nil {
		if err := verifyManifestFileDigest(actualDigests, m.Tools.IndexPath, m.Tools.IndexSHA256); err != nil {
			return VerifyResult{}, err
		}
		idxRaw, err := readRegularFile(filepath.Join(kitDir, filepath.FromSlash(m.Tools.IndexPath)))
		if err != nil {
			return VerifyResult{}, fmt.Errorf("%w: %s: %v", ErrMissingFile, m.Tools.IndexPath, err)
		}
		idx, err := ParseToolsIndex(idxRaw)
		if err != nil {
			return VerifyResult{}, err
		}
		if len(idx.Tools) != m.Tools.Count {
			return VerifyResult{}, fmt.Errorf("airgap: %s lists %d tools but manifest declares count %d", m.Tools.IndexPath, len(idx.Tools), m.Tools.Count)
		}
		toolsDir := path.Dir(m.Tools.IndexPath)
		for _, tool := range idx.Tools {
			toolPath, err := SafeRelPath(tool.Path)
			if err != nil {
				return VerifyResult{}, err
			}
			// Inside a kit, tools-index.v1.json entries are relative to tools/
			// (e.g. "claude/1.0.0/claude_1.0.0_linux_amd64.tar.gz"); also accept
			// kit-root-relative paths already prefixed with toolsDir + "/".
			if toolsDir != "." && toolsDir != "" && !strings.HasPrefix(toolPath, toolsDir+"/") {
				toolPath = path.Join(toolsDir, toolPath)
			}
			if err := verifyManifestFileDigest(actualDigests, toolPath, tool.SHA256); err != nil {
				return VerifyResult{}, err
			}
		}
		res.ToolsCount = len(idx.Tools)
	}

	if m.SupplyChain != nil {
		for _, a := range m.SupplyChain.SBOM {
			if err := verifyManifestFileDigest(actualDigests, a.Path, a.SHA256); err != nil {
				return VerifyResult{}, err
			}
			res.SupplyChainCount++
		}
		for _, a := range m.SupplyChain.VEX {
			if err := verifyManifestFileDigest(actualDigests, a.Path, a.SHA256); err != nil {
				return VerifyResult{}, err
			}
			res.SupplyChainCount++
		}
		for _, a := range m.SupplyChain.Provenance {
			if err := verifyManifestFileDigest(actualDigests, a.Path, a.SHA256); err != nil {
				return VerifyResult{}, err
			}
			res.SupplyChainCount++
		}
	}

	if opts.RequireFIPS && !res.HasFIPS {
		return VerifyResult{}, fmt.Errorf("%w: kit does not contain a FIPS OCI image variant (--require-fips)", ErrRequirementUnmet)
	}
	if opts.RequireSTIG && !res.HasSTIG {
		return VerifyResult{}, fmt.Errorf("%w: kit does not contain a STIG OCI image variant (--require-stig)", ErrRequirementUnmet)
	}
	if opts.RequireTools && res.ToolsCount == 0 {
		return VerifyResult{}, fmt.Errorf("%w: kit does not contain any verified AI tool tarballs (--require-tools)", ErrRequirementUnmet)
	}

	return res, nil
}

func verifyDomainSignature(tag string, payload, sigBytes []byte, pub ed25519.PublicKey) error {
	rawSig, err := decodeEd25519Sig(sigBytes)
	if err != nil {
		return err
	}
	return sigbundle.Verify(tag, payload, rawSig, pub)
}

func decodeEd25519Sig(sig []byte) ([]byte, error) {
	if len(sig) == ed25519.SignatureSize {
		return sig, nil
	}
	s := strings.TrimSpace(string(sig))
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		if raw, err = base64.RawURLEncoding.DecodeString(s); err != nil {
			return nil, fmt.Errorf("signature is neither %d raw bytes nor valid base64", ed25519.SignatureSize)
		}
	}
	if len(raw) != ed25519.SignatureSize {
		return nil, fmt.Errorf("decoded signature is %d bytes, want %d", len(raw), ed25519.SignatureSize)
	}
	return raw, nil
}

func verifyManifestFileDigest(actualDigests map[string]string, relPath, wantHex string) error {
	clean, err := SafeRelPath(relPath)
	if err != nil {
		return err
	}
	got, ok := actualDigests[clean]
	if !ok {
		return fmt.Errorf("%w: %s", ErrMissingFile, clean)
	}
	want := strings.ToLower(strings.TrimSpace(wantHex))
	if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
		return fmt.Errorf("%w: %s (got %s, want %s)", ErrChecksumMismatch, clean, got, want)
	}
	return nil
}

func verifyBytesSHA256(data []byte, wantHex, label string) error {
	sum := sha256.Sum256(data)
	got := hex.EncodeToString(sum[:])
	want := strings.ToLower(strings.TrimSpace(wantHex))
	if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
		return fmt.Errorf("%w: %s (got %s, want %s)", ErrChecksumMismatch, label, got, want)
	}
	return nil
}

func fileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func readRegularFile(p string) ([]byte, error) {
	fi, err := os.Lstat(p)
	if err != nil {
		return nil, err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: %q is a symlink", ErrUnsafePath, p)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %q is not a regular file", ErrUnsafePath, p)
	}
	return os.ReadFile(p)
}

func countNonEmptyLines(b []byte) int {
	n := 0
	for _, line := range strings.Split(string(b), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		n++
	}
	return n
}
