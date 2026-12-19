// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sigbundle

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
	"time"
)

// Signed ZIP bundle envelope for deterministic, offline-verifiable compliance and
// evidence exports (DORA ESA-ZIP, NIS 2 CSIRT packs, GDPR RoPA/DPIA/DSAR, EU AI Act
// Annex IV):
//
//	<sorted payload paths...>
//	manifest.json   canonical indented JSON control record listing every payload's path, size and SHA-256
//	manifest.sig    detached Ed25519 signature over SigningInput(tag, manifest.json bytes)
//
// A producer with no signing key writes the same archive without manifest.sig
// (BuildUnsignedZIP); VerifySignedZIP refuses it with ErrZIPUnsigned.
//
// Verification is OFFLINE and fail-closed:
//  1. Enforce entry count and total decompressed byte ceilings before parsing anything.
//  2. Reject duplicate entry names, path traversal, and missing manifest/signature files.
//  3. Verify the Ed25519 signature over SigningInput(tag, manifest.json) BEFORE unmarshalling.
//  4. Validate manifest schema version and exact 1-to-1 bijection between manifest entries and ZIP payloads.
//  5. Re-hash every payload and compare SHA-256 digests in constant time.

const (
	// ZIPManifestName is the canonical manifest filename inside a signed ZIP bundle.
	ZIPManifestName = "manifest.json"
	// ZIPManifestSigName is the detached Ed25519 signature filename inside a signed ZIP bundle.
	ZIPManifestSigName = "manifest.sig"
	// ZIPManifestSchemaVersion is the current signed ZIP manifest schema version.
	ZIPManifestSchemaVersion = 1

	maxZIPBundleBytes   = 64 << 20 // 64 MiB total decompressed across all entries
	maxZIPBundleEntries = 4096     // maximum distinct ZIP entries
)

// ErrZIPUnsigned is returned by VerifySignedZIP for a bundle that carries a manifest
// but no manifest.sig: its producer had no signing key, so nothing proves who made it.
var ErrZIPUnsigned = errors.New("sigbundle: zip bundle is unsigned (it has no manifest.sig); its producer had no signing key configured")

// ZIPSigner signs the domain-separated manifest bytes of a signed ZIP bundle.
type ZIPSigner interface {
	KeyID() string
	SignManifest(tag string, manifestBytes []byte) ([]byte, error)
}

// Ed25519ZIPSigner implements ZIPSigner using a local Ed25519 private key.
type Ed25519ZIPSigner struct {
	keyID string
	priv  ed25519.PrivateKey
}

// NewEd25519ZIPSigner returns a ZIPSigner backed by priv. When keyID is empty, a
// deterministic 16-hex SHA-256 fingerprint of the public key is derived.
func NewEd25519ZIPSigner(priv ed25519.PrivateKey, keyID string) (*Ed25519ZIPSigner, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return nil, bundleErr("sigbundle: invalid Ed25519 private key length %d", len(priv))
	}
	id := strings.TrimSpace(keyID)
	if id == "" {
		pub := priv.Public().(ed25519.PublicKey)
		sum := sha256.Sum256(pub)
		id = hex.EncodeToString(sum[:8])
	}
	cp := make(ed25519.PrivateKey, len(priv))
	copy(cp, priv)
	return &Ed25519ZIPSigner{keyID: id, priv: cp}, nil
}

// KeyID returns the signer's key identifier recorded in manifest.json.
func (s *Ed25519ZIPSigner) KeyID() string { return s.keyID }

// SignManifest produces a detached Ed25519 signature over SigningInput(tag, manifestBytes).
func (s *Ed25519ZIPSigner) SignManifest(tag string, manifestBytes []byte) ([]byte, error) {
	if !validTag(tag) {
		return nil, ErrUnknownTag
	}
	return Sign(tag, manifestBytes, s.priv), nil
}

// ZIPLedgerAnchor binds a compliance bundle to an append-only audit ledger head.
type ZIPLedgerAnchor struct {
	Seq        int64  `json:"seq"`
	Hash       string `json:"hash"`
	VerifiedAt string `json:"verified_at,omitempty"`
}

// ZIPManifestEntry binds one payload file inside the ZIP archive by size and SHA-256.
type ZIPManifestEntry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// ZIPManifest is the signed control record stored at manifest.json inside the ZIP archive.
type ZIPManifest struct {
	SchemaVersion int                `json:"schema_version"`
	Kind          string             `json:"kind"`
	CreatedAt     string             `json:"created_at"`
	KeyID         string             `json:"key_id,omitempty"`
	Disclaimer    string             `json:"disclaimer,omitempty"`
	LedgerAnchor  *ZIPLedgerAnchor   `json:"ledger_anchor,omitempty"`
	Entries       []ZIPManifestEntry `json:"entries"`
}

// ZIPOptions configures the metadata of a signed ZIP bundle.
type ZIPOptions struct {
	Tag          string
	Kind         string
	CreatedAt    time.Time
	Disclaimer   string
	LedgerAnchor *ZIPLedgerAnchor
}

// OpenedZIP is the verified result of VerifySignedZIP: the authenticated manifest, its
// exact signed bytes, and every digest-verified payload keyed by archive path.
type OpenedZIP struct {
	Manifest      ZIPManifest
	ManifestBytes []byte
	Payloads      map[string][]byte
}

// BuildSignedZIP builds a deterministic signed ZIP bundle in memory and returns the ZIP
// bytes alongside the canonical manifest.json bytes that were signed.
func BuildSignedZIP(opts ZIPOptions, payloads []Payload, signer ZIPSigner) ([]byte, []byte, error) {
	var buf bytes.Buffer
	manifestBytes, err := WriteSignedZIP(&buf, opts, payloads, signer)
	if err != nil {
		return nil, nil, err
	}
	return buf.Bytes(), manifestBytes, nil
}

// WriteSignedZIP streams a deterministic, Ed25519-signed ZIP archive to w and returns
// the canonical manifest.json bytes that were signed. Identical inputs always produce
// byte-identical ZIP archives.
func WriteSignedZIP(w io.Writer, opts ZIPOptions, payloads []Payload, signer ZIPSigner) ([]byte, error) {
	if signer == nil {
		return nil, bundleErr("sigbundle: signer is required")
	}
	return writeZIP(w, opts, payloads, signer)
}

// BuildUnsignedZIP builds the same deterministic archive as BuildSignedZIP for a
// producer that has no signing key: payloads and manifest.json, no key_id and no
// manifest.sig. The caller states why in opts.Disclaimer. VerifySignedZIP refuses
// the result with ErrZIPUnsigned.
func BuildUnsignedZIP(opts ZIPOptions, payloads []Payload) ([]byte, []byte, error) {
	var buf bytes.Buffer
	manifestBytes, err := writeZIP(&buf, opts, payloads, nil)
	if err != nil {
		return nil, nil, err
	}
	return buf.Bytes(), manifestBytes, nil
}

// writeZIP writes the archive; a nil signer leaves manifest.sig out.
func writeZIP(w io.Writer, opts ZIPOptions, payloads []Payload, signer ZIPSigner) ([]byte, error) {
	if !validTag(opts.Tag) {
		return nil, ErrUnknownTag
	}
	if strings.TrimSpace(opts.Kind) == "" {
		return nil, bundleErr("sigbundle: bundle kind is required")
	}

	ts := opts.CreatedAt.UTC()
	if ts.IsZero() {
		ts = time.Unix(0, 0).UTC()
	}

	sorted := append([]Payload(nil), payloads...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })

	var keyID string
	if signer != nil {
		keyID = strings.TrimSpace(signer.KeyID())
	}
	manifest := ZIPManifest{
		SchemaVersion: ZIPManifestSchemaVersion,
		Kind:          strings.TrimSpace(opts.Kind),
		CreatedAt:     ts.Format(time.RFC3339),
		KeyID:         keyID,
		Disclaimer:    strings.TrimSpace(opts.Disclaimer),
		LedgerAnchor:  opts.LedgerAnchor,
		Entries:       make([]ZIPManifestEntry, 0, len(sorted)),
	}

	seen := make(map[string]bool, len(sorted))
	for _, p := range sorted {
		if err := validZIPEntryName(p.Name); err != nil {
			return nil, err
		}
		if seen[p.Name] {
			return nil, bundleErr("sigbundle: duplicate payload name %q", p.Name)
		}
		seen[p.Name] = true
		sum := sha256.Sum256(p.Body)
		manifest.Entries = append(manifest.Entries, ZIPManifestEntry{
			Path:   p.Name,
			Size:   int64(len(p.Body)),
			SHA256: hex.EncodeToString(sum[:]),
		})
	}

	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	manifestBytes = append(manifestBytes, '\n')

	var sig []byte
	if signer != nil {
		sig, err = signer.SignManifest(opts.Tag, manifestBytes)
		if err != nil {
			return nil, err
		}
		if len(sig) != ed25519.SignatureSize {
			return nil, bundleErr("sigbundle: signer produced %d-byte signature, want %d", len(sig), ed25519.SignatureSize)
		}
	}

	zw := zip.NewWriter(w)
	for _, p := range sorted {
		if err := writeDeterministicZIPFile(zw, p.Name, p.Body, ts); err != nil {
			_ = zw.Close()
			return nil, err
		}
	}
	if err := writeDeterministicZIPFile(zw, ZIPManifestName, manifestBytes, ts); err != nil {
		_ = zw.Close()
		return nil, err
	}
	if sig != nil {
		if err := writeDeterministicZIPFile(zw, ZIPManifestSigName, sig, ts); err != nil {
			_ = zw.Close()
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return manifestBytes, nil
}

// VerifySignedZIP verifies an offline signed ZIP bundle against pub under domain tag.
// It fails closed on missing keys, bad signatures, zip-slip paths, duplicate entries,
// missing/extra entries, size mismatches, or 1-byte payload mutations.
func VerifySignedZIP(data []byte, tag string, pub ed25519.PublicKey) (OpenedZIP, error) {
	if !validTag(tag) {
		return OpenedZIP{}, ErrUnknownTag
	}
	if len(pub) != ed25519.PublicKeySize {
		return OpenedZIP{}, ErrNoKey
	}

	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return OpenedZIP{}, bundleErr("sigbundle: invalid zip archive: %v", err)
	}
	if len(zr.File) > maxZIPBundleEntries {
		return OpenedZIP{}, bundleErr("sigbundle: zip archive has %d entries, exceeding limit %d", len(zr.File), maxZIPBundleEntries)
	}

	var (
		manifestBytes []byte
		hasManifest   bool
		sigBytes      []byte
		hasSig        bool
		totalBytes    int64
	)
	seen := make(map[string]bool, len(zr.File))
	payloads := make(map[string][]byte, len(zr.File))

	for _, f := range zr.File {
		name := f.Name
		if seen[name] {
			return OpenedZIP{}, bundleErr("sigbundle: duplicate zip entry %q", name)
		}
		seen[name] = true

		if name != ZIPManifestName && name != ZIPManifestSigName {
			if err := validZIPEntryName(name); err != nil {
				return OpenedZIP{}, err
			}
		}

		rc, err := f.Open()
		if err != nil {
			return OpenedZIP{}, bundleErr("sigbundle: open zip entry %q: %v", name, err)
		}
		limit := int64(maxZIPBundleBytes) - totalBytes + 1
		if name == ZIPManifestName && limit > maxManifestBytes+1 {
			limit = maxManifestBytes + 1
		}
		body, readErr := io.ReadAll(io.LimitReader(rc, limit))
		_ = rc.Close()
		if readErr != nil {
			return OpenedZIP{}, bundleErr("sigbundle: read zip entry %q: %v", name, readErr)
		}
		if name == ZIPManifestName && len(body) > maxManifestBytes {
			return OpenedZIP{}, bundleErr("sigbundle: manifest.json exceeds %d-byte limit", maxManifestBytes)
		}
		totalBytes += int64(len(body))
		if totalBytes > maxZIPBundleBytes {
			return OpenedZIP{}, bundleErr("sigbundle: zip decompressed size exceeds %d-byte limit", maxZIPBundleBytes)
		}

		switch name {
		case ZIPManifestName:
			manifestBytes = body
			hasManifest = true
		case ZIPManifestSigName:
			sigBytes = body
			hasSig = true
		default:
			payloads[name] = body
		}
	}

	if !hasManifest {
		return OpenedZIP{}, bundleErr("sigbundle: zip bundle is missing %s", ZIPManifestName)
	}
	if !hasSig {
		return OpenedZIP{}, ErrZIPUnsigned
	}

	sig, err := decodeEd25519Signature(sigBytes)
	if err != nil {
		return OpenedZIP{}, err
	}

	// Step 1: Authenticate the verbatim manifest.json bytes BEFORE unmarshalling.
	if err := Verify(tag, manifestBytes, sig, pub); err != nil {
		return OpenedZIP{}, err
	}

	// Step 2: Parse and validate the authenticated manifest.
	var manifest ZIPManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return OpenedZIP{}, bundleErr("sigbundle: parse manifest.json: %v", err)
	}
	if manifest.SchemaVersion != ZIPManifestSchemaVersion {
		return OpenedZIP{}, bundleErr("sigbundle: unsupported manifest schema_version %d (want %d)", manifest.SchemaVersion, ZIPManifestSchemaVersion)
	}
	if strings.TrimSpace(manifest.Kind) == "" {
		return OpenedZIP{}, bundleErr("sigbundle: manifest.json has empty kind")
	}

	// Step 3: Verify exact 1-to-1 bijection and constant-time SHA-256 digests.
	manifestSeen := make(map[string]bool, len(manifest.Entries))
	for _, e := range manifest.Entries {
		if err := validZIPEntryName(e.Path); err != nil {
			return OpenedZIP{}, bundleErr("sigbundle: manifest entry %q invalid: %v", e.Path, err)
		}
		if manifestSeen[e.Path] {
			return OpenedZIP{}, bundleErr("sigbundle: duplicate manifest entry %q", e.Path)
		}
		manifestSeen[e.Path] = true

		body, ok := payloads[e.Path]
		if !ok {
			return OpenedZIP{}, bundleErr("sigbundle: manifest entry %q is missing from zip archive", e.Path)
		}
		if int64(len(body)) != e.Size {
			return OpenedZIP{}, bundleErr("sigbundle: entry %q size mismatch (got %d, manifest %d)", e.Path, len(body), e.Size)
		}
		sum := sha256.Sum256(body)
		gotHex := hex.EncodeToString(sum[:])
		wantHex := strings.ToLower(strings.TrimSpace(e.SHA256))
		if len(wantHex) != sha256.Size*2 || subtle.ConstantTimeCompare([]byte(gotHex), []byte(wantHex)) != 1 {
			return OpenedZIP{}, bundleErr("sigbundle: entry %q sha256 digest mismatch", e.Path)
		}
	}

	for name := range payloads {
		if !manifestSeen[name] {
			return OpenedZIP{}, bundleErr("sigbundle: unmanifested zip entry %q", name)
		}
	}

	return OpenedZIP{
		Manifest:      manifest,
		ManifestBytes: manifestBytes,
		Payloads:      payloads,
	}, nil
}

// ParseEd25519PublicKey decodes an Ed25519 public key from PEM (PKIX PUBLIC KEY), raw
// 32-byte binary, 64-char hex, or standard/raw base64 (either 32-byte raw or PKIX DER).
func ParseEd25519PublicKey(raw []byte) (ed25519.PublicKey, error) {
	if len(raw) == ed25519.PublicKeySize {
		cp := make(ed25519.PublicKey, ed25519.PublicKeySize)
		copy(cp, raw)
		return cp, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, ErrNoKey
	}
	if block, _ := pem.Decode(trimmed); block != nil {
		return parseEd25519DER(block.Bytes)
	}
	s := string(trimmed)
	if len(s) == ed25519.PublicKeySize*2 {
		if decoded, err := hex.DecodeString(s); err == nil && len(decoded) == ed25519.PublicKeySize {
			return ed25519.PublicKey(decoded), nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
		decoded, err := enc.DecodeString(s)
		if err != nil {
			continue
		}
		if len(decoded) == ed25519.PublicKeySize {
			return ed25519.PublicKey(decoded), nil
		}
		if pub, err := parseEd25519DER(decoded); err == nil {
			return pub, nil
		}
	}
	return nil, fmt.Errorf("sigbundle: unsupported Ed25519 public key format")
}

// oidEd25519 is id-Ed25519 (RFC 8410). Parsed with encoding/asn1 instead of
// crypto/x509 so packages importing core/sigbundle (via core/release) do not
// link the stdlib net package.
var oidEd25519 = asn1.ObjectIdentifier{1, 3, 101, 112}

type spkiRaw struct {
	Algorithm asn1.RawValue
	PublicKey asn1.BitString
}

func parseEd25519DER(der []byte) (ed25519.PublicKey, error) {
	var spki spkiRaw
	rest, err := asn1.Unmarshal(der, &spki)
	if err != nil {
		return nil, fmt.Errorf("sigbundle: parse PKIX public key: %w", err)
	}
	if len(rest) != 0 {
		return nil, fmt.Errorf("sigbundle: parse PKIX public key: trailing data")
	}
	if spki.Algorithm.Class != asn1.ClassUniversal || spki.Algorithm.Tag != asn1.TagSequence || !spki.Algorithm.IsCompound {
		return nil, fmt.Errorf("sigbundle: parse PKIX public key: invalid algorithm identifier")
	}
	var algOID asn1.ObjectIdentifier
	algRest, err := asn1.Unmarshal(spki.Algorithm.Bytes, &algOID)
	if err != nil {
		return nil, fmt.Errorf("sigbundle: parse PKIX public key: %w", err)
	}
	if len(algRest) != 0 || !algOID.Equal(oidEd25519) {
		return nil, fmt.Errorf("sigbundle: public key is not Ed25519")
	}
	if spki.PublicKey.BitLength != ed25519.PublicKeySize*8 || len(spki.PublicKey.Bytes) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("sigbundle: public key is not Ed25519")
	}
	cp := make(ed25519.PublicKey, ed25519.PublicKeySize)
	copy(cp, spki.PublicKey.Bytes)
	return cp, nil
}

func decodeEd25519Signature(raw []byte) ([]byte, error) {
	if len(raw) == ed25519.SignatureSize {
		return raw, nil
	}
	s := strings.TrimSpace(string(raw))
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
		if decoded, err := enc.DecodeString(s); err == nil && len(decoded) == ed25519.SignatureSize {
			return decoded, nil
		}
	}
	return nil, ErrBadSignature
}

func writeDeterministicZIPFile(zw *zip.Writer, name string, body []byte, ts time.Time) error {
	hdr := &zip.FileHeader{
		Name:     name,
		Method:   zip.Deflate,
		Modified: ts,
	}
	hdr.SetMode(0o644)
	fw, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	_, err = fw.Write(body)
	return err
}

func validZIPEntryName(name string) error {
	if name == "" {
		return bundleErr("sigbundle: empty zip entry name")
	}
	if name == ZIPManifestName || name == ZIPManifestSigName {
		return bundleErr("sigbundle: %q is reserved for the bundle envelope", name)
	}
	if strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") || strings.Contains(name, "\\") {
		return bundleErr("sigbundle: invalid zip entry path %q", name)
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return bundleErr("sigbundle: control character in zip entry path %q", name)
		}
	}
	cleaned := path.Clean(name)
	if cleaned != name || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return bundleErr("sigbundle: non-canonical zip entry path %q", name)
	}
	return nil
}
