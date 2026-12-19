// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

// Package airgap implements the offline Air-Gap Kit v1 schema, safe archive
// handling, fail-closed cryptographic verification, and the OLIVARES_AIRGAP=1
// zero-egress mode and transport dial guard.
package airgap

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/release"
	"github.com/olivaresai/olivares/core/sigbundle"
)

const (
	// KitSchema is the required schema identifier for Air-Gap Kit v1 manifests.
	KitSchema = "olivares.airgap.kit.v1"
	// KitSchemaVersion is the current on-the-wire schema version.
	KitSchemaVersion = 1

	// Canonical top-level kit filenames.
	ManifestFilename     = "airgap-manifest.v1.json"
	ManifestSigFilename  = "airgap-manifest.v1.json.sig"
	ChecksumsFilename    = "checksums.sha256"
	ChecksumsSigFilename = "checksums.sha256.sig"

	// ToolsIndexSchema is the schema identifier for tools/tools-index.v1.json.
	ToolsIndexSchema = "olivares.airgap.tools-index.v1"
	// ToolsIndexSchemaVersion is the required schema_version for tools/tools-index.v1.json.
	ToolsIndexSchemaVersion = 1
	// ToolsIndexFilename is the default path for the offline AI tools index.
	ToolsIndexFilename = "tools/tools-index.v1.json"
)

// maxRevokedEntries bounds each revocation list inside a kit manifest.
const maxRevokedEntries = 1024

// KitManifest is the signed top-level descriptor for an Air-Gap Kit v1.
// Verifiers authenticate airgap-manifest.v1.json.sig over the exact verbatim
// file bytes BEFORE unmarshaling this struct with DisallowUnknownFields.
type KitManifest struct {
	Schema        string          `json:"schema"`
	SchemaVersion int             `json:"schema_version"`
	KitID         string          `json:"kit_id"`
	Version       string          `json:"version"`
	MinVersion    string          `json:"min_version,omitempty"`
	Channel       string          `json:"channel"`
	Edition       string          `json:"edition"`
	SetSlug       string          `json:"set_slug,omitempty"`
	CreatedAt     time.Time       `json:"created_at"`
	ExpiresAt     time.Time       `json:"expires_at"`
	Security      bool            `json:"security,omitempty"`
	Advisories    []string        `json:"advisories,omitempty"`
	TrustRoots    TrustRoots      `json:"trust_roots"`
	ChecksumsFile ChecksumsRef    `json:"checksums_file"`
	OTA           *OTARef         `json:"ota,omitempty"`
	Packages      *PackagesRef    `json:"packages,omitempty"`
	OCI           *OCIRef         `json:"oci,omitempty"`
	Chart         *ChartRef       `json:"chart,omitempty"`
	Tools         *ToolsRef       `json:"tools,omitempty"`
	SupplyChain   *SupplyChainRef `json:"supply_chain,omitempty"`
	Revoked       *KitRevokedSet  `json:"revoked,omitempty"`
}

// TrustRoots binds secondary offline verification keys (cosign, RPM/APT GPG)
// to the primary Ed25519 OTA trust root via their SHA-256 digests.
type TrustRoots struct {
	OTAKeyFingerprint string `json:"ota_key_fingerprint,omitempty"`
	CosignPubPath     string `json:"cosign_pub_path,omitempty"`
	CosignPubSHA256   string `json:"cosign_pub_sha256,omitempty"`
	RPMGPGPath        string `json:"rpm_gpg_path,omitempty"`
	RPMGPGSHA256      string `json:"rpm_gpg_sha256,omitempty"`
	APTGPGPath        string `json:"apt_gpg_path,omitempty"`
	APTGPGSHA256      string `json:"apt_gpg_sha256,omitempty"`
}

// ChecksumsRef binds the kit's full-tree checksums.sha256 file and detached signature.
type ChecksumsRef struct {
	Path    string `json:"path"`
	SHA256  string `json:"sha256"`
	SigPath string `json:"sig_path"`
}

// OTARef binds the embedded core/release OTA manifest inside ota/.
type OTARef struct {
	ManifestPath   string   `json:"manifest_path"`
	ManifestSHA256 string   `json:"manifest_sha256"`
	SigPath        string   `json:"sig_path"`
	Platforms      []string `json:"platforms,omitempty"`
}

// PackagesRef describes optional offline RPM and DEB repositories carried in the kit.
type PackagesRef struct {
	RPM *RPMRepoRef `json:"rpm,omitempty"`
	DEB *DEBRepoRef `json:"deb,omitempty"`
}

// RPMRepoRef describes a local DNF/RPM repository under packages/rpm/.
type RPMRepoRef struct {
	RepomdPath   string         `json:"repomd_path"`
	RepomdSHA256 string         `json:"repomd_sha256"`
	Packages     []PackageEntry `json:"packages"`
}

// DEBRepoRef describes a local APT/DEB repository under packages/deb/.
type DEBRepoRef struct {
	ReleasePath   string         `json:"release_path"`
	ReleaseSHA256 string         `json:"release_sha256"`
	Packages      []PackageEntry `json:"packages"`
}

// PackageEntry binds one OS package file in the kit.
type PackageEntry struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	Arch      string `json:"arch"`
	Path      string `json:"path"`
	SHA256    string `json:"sha256"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
}

// OCIRef describes offline OCI image layouts saved under oci/.
type OCIRef struct {
	DigestsPath   string          `json:"digests_path"`
	DigestsSHA256 string          `json:"digests_sha256"`
	Images        []OCIImageEntry `json:"images"`
}

// OCIImageEntry describes one digest-pinned OCI image layout directory in the kit.
type OCIImageEntry struct {
	Role                  string `json:"role"`
	Variant               string `json:"variant"`
	Arch                  string `json:"arch"`
	Ref                   string `json:"ref"`
	Digest                string `json:"digest"`
	LayoutDir             string `json:"layout_dir"`
	CosignVerifiedOffline bool   `json:"cosign_verified_offline,omitempty"`
}

// ChartRef binds a packaged Helm chart and its detached offline signature.
type ChartRef struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	Path     string `json:"path"`
	SHA256   string `json:"sha256"`
	SigPath  string `json:"sig_path"`
	ProvPath string `json:"prov_path,omitempty"`
}

// ToolsRef binds the offline AI tools mirror index under tools/.
type ToolsRef struct {
	IndexPath   string `json:"index_path"`
	IndexSHA256 string `json:"index_sha256"`
	Count       int    `json:"count"`
}

// ToolsIndex is the unified schema for tools/tools-index.v1.json inside a kit
// and inside a staged local AI tool mirror (OLIVARES_TOOL_MIRROR_DIR).
type ToolsIndex struct {
	Schema        string             `json:"schema"`
	SchemaVersion int                `json:"schema_version"`
	GeneratedAt   string             `json:"generated_at,omitempty"`
	Tools         []ToolArchiveEntry `json:"tools"`
}

// ToolArchiveEntry describes one pinned official AI tool archive in the local mirror.
type ToolArchiveEntry struct {
	ToolID        string `json:"tool_id"`
	Version       string `json:"version"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	Path          string `json:"path"`
	SHA256        string `json:"sha256"`
	SizeBytes     int64  `json:"size_bytes,omitempty"`
	BinaryRelPath string `json:"binary_relpath"`
	LicenseSPDX   string `json:"license_spdx,omitempty"`
}

// SupplyChainRef binds CycloneDX/SPDX SBOM, OpenVEX, and SLSA provenance files.
type SupplyChainRef struct {
	SBOM       []SupplyChainArtifact `json:"sbom,omitempty"`
	VEX        []SupplyChainArtifact `json:"vex,omitempty"`
	Provenance []SupplyChainArtifact `json:"provenance,omitempty"`
}

// SupplyChainArtifact binds one supply-chain document inside supply-chain/.
type SupplyChainArtifact struct {
	Format string `json:"format"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// KitRevokedSet carries offline license revocation entries inside the kit manifest.
type KitRevokedSet struct {
	Serials            []string `json:"serials,omitempty"`
	Holders            []string `json:"holders,omitempty"`
	MinLicenseKeyEpoch int64    `json:"min_license_key_epoch,omitempty"`
}

// ManifestSigningInput returns the domain-separated bytes signed for airgap-manifest.v1.json.
func ManifestSigningInput(raw []byte) []byte {
	return sigbundle.SigningInput(sigbundle.TagAirgapKitManifest, raw)
}

// SignManifest returns the detached Ed25519 signature over airgap-manifest.v1.json.
func SignManifest(raw []byte, priv ed25519.PrivateKey) []byte {
	return sigbundle.Sign(sigbundle.TagAirgapKitManifest, raw, priv)
}

// ChecksumsSigningInput returns the domain-separated bytes signed for checksums.sha256.
func ChecksumsSigningInput(raw []byte) []byte {
	return sigbundle.SigningInput(sigbundle.TagAirgapKitChecksums, raw)
}

// SignChecksums returns the detached Ed25519 signature over checksums.sha256.
func SignChecksums(raw []byte, priv ed25519.PrivateKey) []byte {
	return sigbundle.Sign(sigbundle.TagAirgapKitChecksums, raw, priv)
}

// ParseManifest strictly decodes and validates an airgap-manifest.v1.json document.
// Callers must authenticate the signature over raw before trusting the returned manifest.
func ParseManifest(raw []byte) (KitManifest, error) {
	var m KitManifest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return KitManifest{}, fmt.Errorf("airgap: decode manifest: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return KitManifest{}, errors.New("airgap: manifest contains trailing data after JSON object")
	}
	if err := m.Validate(); err != nil {
		return KitManifest{}, err
	}
	return m, nil
}

// ParseToolsIndex strictly decodes and validates a tools/tools-index.v1.json document.
func ParseToolsIndex(raw []byte) (ToolsIndex, error) {
	var idx ToolsIndex
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&idx); err != nil {
		return ToolsIndex{}, fmt.Errorf("airgap: decode tools index: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return ToolsIndex{}, errors.New("airgap: tools index contains trailing data after JSON object")
	}
	if idx.Schema != ToolsIndexSchema || idx.SchemaVersion != ToolsIndexSchemaVersion {
		return ToolsIndex{}, fmt.Errorf("airgap: unsupported tools index schema %q version %d (want %q version %d)", idx.Schema, idx.SchemaVersion, ToolsIndexSchema, ToolsIndexSchemaVersion)
	}
	for i, t := range idx.Tools {
		if strings.TrimSpace(t.ToolID) == "" || strings.TrimSpace(t.Version) == "" {
			return ToolsIndex{}, fmt.Errorf("airgap: tools index entry %d missing tool_id or version", i)
		}
		if strings.TrimSpace(t.OS) == "" || strings.TrimSpace(t.Arch) == "" {
			return ToolsIndex{}, fmt.Errorf("airgap: tools index entry %d missing os or arch", i)
		}
		if _, err := SafeRelPath(t.Path); err != nil {
			return ToolsIndex{}, fmt.Errorf("airgap: tools index entry %d path: %w", i, err)
		}
		if !isSHA256Hex(t.SHA256) {
			return ToolsIndex{}, fmt.Errorf("airgap: tools index entry %d has invalid sha256", i)
		}
		if t.SizeBytes < 0 {
			return ToolsIndex{}, fmt.Errorf("airgap: tools index entry %d has negative size_bytes", i)
		}
		if _, err := SafeRelPath(t.BinaryRelPath); err != nil {
			return ToolsIndex{}, fmt.Errorf("airgap: tools index entry %d binary_relpath: %w", i, err)
		}
	}
	return idx, nil
}

// Expired reports whether the kit manifest is past its anti-freeze expiry bound at now.
func (m KitManifest) Expired(now time.Time) bool {
	if m.ExpiresAt.IsZero() {
		return true
	}
	return !now.Before(m.ExpiresAt)
}

// Validate checks every structural invariant of a KitManifest.
func (m KitManifest) Validate() error {
	if m.Schema != KitSchema {
		return fmt.Errorf("airgap: unsupported kit schema %q (want %q)", m.Schema, KitSchema)
	}
	if m.SchemaVersion != KitSchemaVersion {
		return fmt.Errorf("airgap: unsupported kit schema_version %d (want %d)", m.SchemaVersion, KitSchemaVersion)
	}
	if strings.TrimSpace(m.KitID) == "" || hasControlChars(m.KitID) {
		return errors.New("airgap: kit_id is required and must not contain control characters")
	}
	if _, err := release.ParseVersion(m.Version); err != nil {
		return fmt.Errorf("airgap: invalid version %q: %w", m.Version, err)
	}
	if m.MinVersion != "" {
		if _, err := release.ParseVersion(m.MinVersion); err != nil {
			return fmt.Errorf("airgap: invalid min_version %q: %w", m.MinVersion, err)
		}
	}
	if !release.ValidChannel(m.Channel) {
		return fmt.Errorf("airgap: unrecognized channel %q", m.Channel)
	}
	switch m.Edition {
	case "community", "business", "enterprise":
	default:
		return fmt.Errorf("airgap: unrecognized edition %q", m.Edition)
	}
	if m.CreatedAt.IsZero() {
		return errors.New("airgap: created_at is required")
	}
	if m.ExpiresAt.IsZero() {
		return errors.New("airgap: expires_at is required (anti-freeze bound)")
	}
	if !m.ExpiresAt.After(m.CreatedAt) {
		return errors.New("airgap: expires_at must be after created_at")
	}
	if err := validatePathDigestPair("checksums_file.path", m.ChecksumsFile.Path, m.ChecksumsFile.SHA256, true); err != nil {
		return err
	}
	if _, err := SafeRelPath(m.ChecksumsFile.SigPath); err != nil {
		return fmt.Errorf("airgap: checksums_file.sig_path: %w", err)
	}
	if err := validatePathDigestPair("trust_roots.cosign_pub_path", m.TrustRoots.CosignPubPath, m.TrustRoots.CosignPubSHA256, false); err != nil {
		return err
	}
	if err := validatePathDigestPair("trust_roots.rpm_gpg_path", m.TrustRoots.RPMGPGPath, m.TrustRoots.RPMGPGSHA256, false); err != nil {
		return err
	}
	if err := validatePathDigestPair("trust_roots.apt_gpg_path", m.TrustRoots.APTGPGPath, m.TrustRoots.APTGPGSHA256, false); err != nil {
		return err
	}
	if m.OTA != nil {
		if err := validatePathDigestPair("ota.manifest_path", m.OTA.ManifestPath, m.OTA.ManifestSHA256, true); err != nil {
			return err
		}
		if _, err := SafeRelPath(m.OTA.SigPath); err != nil {
			return fmt.Errorf("airgap: ota.sig_path: %w", err)
		}
	}
	if m.Packages != nil {
		if m.Packages.RPM != nil {
			if err := validatePathDigestPair("packages.rpm.repomd_path", m.Packages.RPM.RepomdPath, m.Packages.RPM.RepomdSHA256, true); err != nil {
				return err
			}
			for i, p := range m.Packages.RPM.Packages {
				if err := validatePackageEntry("packages.rpm", i, p); err != nil {
					return err
				}
			}
		}
		if m.Packages.DEB != nil {
			if err := validatePathDigestPair("packages.deb.release_path", m.Packages.DEB.ReleasePath, m.Packages.DEB.ReleaseSHA256, true); err != nil {
				return err
			}
			for i, p := range m.Packages.DEB.Packages {
				if err := validatePackageEntry("packages.deb", i, p); err != nil {
					return err
				}
			}
		}
	}
	if m.OCI != nil {
		if err := validatePathDigestPair("oci.digests_path", m.OCI.DigestsPath, m.OCI.DigestsSHA256, true); err != nil {
			return err
		}
		for i, img := range m.OCI.Images {
			if strings.TrimSpace(img.Role) == "" || strings.TrimSpace(img.Variant) == "" || strings.TrimSpace(img.Arch) == "" {
				return fmt.Errorf("airgap: oci.images[%d] missing role, variant, or arch", i)
			}
			if !strings.HasPrefix(img.Digest, "sha256:") || !isSHA256Hex(strings.TrimPrefix(img.Digest, "sha256:")) {
				return fmt.Errorf("airgap: oci.images[%d] has invalid digest %q", i, img.Digest)
			}
			if _, err := SafeRelPath(img.LayoutDir); err != nil {
				return fmt.Errorf("airgap: oci.images[%d].layout_dir: %w", i, err)
			}
		}
	}
	if m.Chart != nil {
		if err := validatePathDigestPair("chart.path", m.Chart.Path, m.Chart.SHA256, true); err != nil {
			return err
		}
		if _, err := SafeRelPath(m.Chart.SigPath); err != nil {
			return fmt.Errorf("airgap: chart.sig_path: %w", err)
		}
		if m.Chart.ProvPath != "" {
			if _, err := SafeRelPath(m.Chart.ProvPath); err != nil {
				return fmt.Errorf("airgap: chart.prov_path: %w", err)
			}
		}
	}
	if m.Tools != nil {
		if err := validatePathDigestPair("tools.index_path", m.Tools.IndexPath, m.Tools.IndexSHA256, true); err != nil {
			return err
		}
		if m.Tools.Count < 0 {
			return errors.New("airgap: tools.count cannot be negative")
		}
	}
	if m.SupplyChain != nil {
		for i, a := range m.SupplyChain.SBOM {
			if err := validatePathDigestPair(fmt.Sprintf("supply_chain.sbom[%d]", i), a.Path, a.SHA256, true); err != nil {
				return err
			}
		}
		for i, a := range m.SupplyChain.VEX {
			if err := validatePathDigestPair(fmt.Sprintf("supply_chain.vex[%d]", i), a.Path, a.SHA256, true); err != nil {
				return err
			}
		}
		for i, a := range m.SupplyChain.Provenance {
			if err := validatePathDigestPair(fmt.Sprintf("supply_chain.provenance[%d]", i), a.Path, a.SHA256, true); err != nil {
				return err
			}
		}
	}
	if m.Revoked != nil {
		if len(m.Revoked.Serials) > maxRevokedEntries || len(m.Revoked.Holders) > maxRevokedEntries {
			return fmt.Errorf("airgap: revoked list exceeds maximum (%d)", maxRevokedEntries)
		}
		if m.Revoked.MinLicenseKeyEpoch < 0 {
			return errors.New("airgap: revoked.min_license_key_epoch cannot be negative")
		}
		for i, s := range m.Revoked.Serials {
			if strings.TrimSpace(s) == "" || hasControlChars(s) {
				return fmt.Errorf("airgap: revoked.serials[%d] is invalid", i)
			}
		}
		for i, h := range m.Revoked.Holders {
			if strings.TrimSpace(h) == "" || hasControlChars(h) {
				return fmt.Errorf("airgap: revoked.holders[%d] is invalid", i)
			}
		}
	}
	return nil
}

// SafeRelPath validates a relative POSIX path inside a kit, rejecting absolute
// paths, backslashes, control characters, and parent directory traversal.
func SafeRelPath(raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("%w: empty path", ErrUnsafePath)
	}
	if hasControlChars(raw) {
		return "", fmt.Errorf("%w: control character in %q", ErrUnsafePath, raw)
	}
	if strings.ContainsRune(raw, '\\') {
		return "", fmt.Errorf("%w: backslash in %q", ErrUnsafePath, raw)
	}
	if strings.HasPrefix(raw, "/") {
		return "", fmt.Errorf("%w: absolute path %q", ErrUnsafePath, raw)
	}
	for _, seg := range strings.Split(raw, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%w: parent traversal in %q", ErrUnsafePath, raw)
		}
	}
	clean := path.Clean(raw)
	if clean == "" || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return "", fmt.Errorf("%w: invalid path %q", ErrUnsafePath, raw)
	}
	return clean, nil
}

func validatePathDigestPair(field, p, digest string, required bool) error {
	if p == "" && digest == "" {
		if required {
			return fmt.Errorf("airgap: %s and sha256 are required", field)
		}
		return nil
	}
	if p == "" || digest == "" {
		return fmt.Errorf("airgap: %s and its sha256 must both be set", field)
	}
	if _, err := SafeRelPath(p); err != nil {
		return fmt.Errorf("airgap: %s: %w", field, err)
	}
	if !isSHA256Hex(digest) {
		return fmt.Errorf("airgap: %s has invalid sha256 %q", field, digest)
	}
	return nil
}

func validatePackageEntry(prefix string, idx int, p PackageEntry) error {
	if strings.TrimSpace(p.Name) == "" || strings.TrimSpace(p.Version) == "" || strings.TrimSpace(p.Arch) == "" {
		return fmt.Errorf("airgap: %s.packages[%d] missing name, version, or arch", prefix, idx)
	}
	if p.SizeBytes < 0 {
		return fmt.Errorf("airgap: %s.packages[%d] has negative size_bytes", prefix, idx)
	}
	return validatePathDigestPair(fmt.Sprintf("%s.packages[%d].path", prefix, idx), p.Path, p.SHA256, true)
}

func isSHA256Hex(s string) bool {
	if len(s) != 2*sha256.Size {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func hasControlChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}
