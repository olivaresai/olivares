// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package release

// INSTALLED EVIDENCE: the reader of scripts/release/installed-evidence/CONTRACT.md. An
// installed component's evidence directory holds a signed manifest that binds the
// executable's SHA-256 to the release, and the provenance, SBOM and scan documents by their
// own digests. The installation's trust is a signed release receipt and an independently
// provisioned pin under /etc/olivares/trust, checked with the OTA key this binary embeds.
// The reader shows only what it verified: anything absent, unreadable, malformed or in
// disagreement is a status and a reason, never a count.

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/asn1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/olivaresai/olivares/core/sigbundle"
)

// The statuses of an installed component's evidence (CONTRACT.md, «Engine entry point»).
const (
	EvidenceVerifiedRehearsal  = "verified_rehearsal"
	EvidenceVerifiedProduction = "verified_production"
	EvidenceNotRead            = "not_read"
	EvidenceNotVerifiable      = "not_verifiable"
	EvidenceMismatch           = "mismatch"
)

// The reasons that go with a status.
const (
	ReasonOK                 = "ok"
	ReasonUnreadable         = "unreadable"
	ReasonTrustUnavailable   = "trust_unavailable"
	ReasonInvalidRecord      = "invalid_record"
	ReasonIncompleteEvidence = "incomplete_evidence"
	ReasonUnsupported        = "unsupported"
	ReasonSignatureMismatch  = "signature_mismatch"
	ReasonIdentityMismatch   = "identity_mismatch"
	ReasonSubjectMismatch    = "subject_mismatch"
	ReasonDocumentMismatch   = "document_mismatch"
)

// The fixed names of an evidence directory and of the installation's trust directory.
const (
	EvidenceManifestFile   = "manifest.json"
	EvidenceSignatureFile  = "manifest.sig"
	EvidenceProvenanceFile = "provenance.json"
	EvidenceSBOMFile       = "sbom.spdx.json"
	EvidenceScanFile       = "scan.json"
	TrustReceiptFile       = "installed-release.json"
	TrustReceiptSigFile    = "installed-release.sig"
	TrustPinFile           = "installed-release.pin.json"

	evidenceSchema = "olivares.installed-evidence/v1"
	receiptSchema  = "olivares.installed-release/v1"
	// maxEvidenceFile bounds every evidence and trust file read into memory.
	maxEvidenceFile = 16 << 20
)

// InstalledRelease is the release a component belongs to: the six coordinates every
// record and the installation's trust must agree on.
type InstalledRelease struct {
	Edition      string `json:"edition"`
	Version      string `json:"version"`
	SourceCommit string `json:"source_commit"`
	CoreCommit   string `json:"core_commit"`
	Platform     string `json:"platform"`
	Channel      string `json:"channel"`
}

func (r InstalledRelease) complete() bool {
	return r.Edition != "" && r.Version != "" && len(r.SourceCommit) == 40 && len(r.CoreCommit) == 40 &&
		r.Platform != "" && (r.Channel == "rehearsal" || r.Channel == "production")
}

// InstalledReleaseTrust is the installation's authenticated identity: the release its
// signed receipt names and its independently provisioned pin agrees with, the signing key
// and, for a candidate, the original artifact manifest's digest. A trust that could not be
// established carries the status and reason every component then reads.
type InstalledReleaseTrust struct {
	Release                 InstalledRelease
	SignerSPKI              string
	CandidateManifestSHA256 string
	key                     ed25519.PublicKey
	status, reason          string
}

// Established reports whether the trust was authenticated.
func (t InstalledReleaseTrust) Established() bool { return t.status == "" && t.key != nil }

// Status and Reason say why the trust was not established; empty when it was.
func (t InstalledReleaseTrust) Status() string { return t.status }
func (t InstalledReleaseTrust) Reason() string { return t.reason }

// EvidenceObservations are what a verified record says, each checked against the subject.
type EvidenceObservations struct {
	ComponentVersion string           `json:"component_version"`
	Origin           string           `json:"origin"`
	Release          InstalledRelease `json:"release"`
	SubjectSHA256    string           `json:"subject_sha256"`
	Builder          string           `json:"builder"`
	Invocation       string           `json:"invocation"`
	SBOMFormat       string           `json:"sbom_format"`
	SBOMPackages     int              `json:"sbom_packages"`
	Scanner          string           `json:"scanner"`
	ScannerVersion   string           `json:"scanner_version"`
	ScannedAt        time.Time        `json:"scanned_at"`
	Database         string           `json:"database"`
	DatabaseRevision string           `json:"database_revision"`
	Severity         EvidenceSeverity `json:"severity"`
}

// EvidenceSeverity is the scan's observed advisory counts by severity.
type EvidenceSeverity struct {
	Critical int `json:"critical"`
	High     int `json:"high"`
	Medium   int `json:"medium"`
	Low      int `json:"low"`
	Unknown  int `json:"unknown"`
}

// InstalledEvidenceResult is the verdict on one component. Observations are present only
// for a verified status.
type InstalledEvidenceResult struct {
	Status       string
	Reason       string
	Observations *EvidenceObservations
}

func evidenceResult(status, reason string) InstalledEvidenceResult {
	return InstalledEvidenceResult{Status: status, Reason: reason}
}

// oidEd25519 is id-Ed25519 (RFC 8410), the only algorithm a SubjectPublicKeyInfo here names.
var oidEd25519 = asn1.ObjectIdentifier{1, 3, 101, 112}

// spkiEd25519 is RFC 8410's SubjectPublicKeyInfo of an Ed25519 key: an AlgorithmIdentifier
// with no parameters, then the key as a BIT STRING.
type spkiEd25519 struct {
	Algorithm struct{ Algorithm asn1.ObjectIdentifier }
	PublicKey asn1.BitString
}

// SPKISHA256 is the lower-case hex SHA-256 of the key's DER SubjectPublicKeyInfo: the key
// ID every record names its signer by. The DER is the bytes x509.MarshalPKIXPublicKey writes
// for an ed25519.PublicKey (spki_test.go holds them equal), made with encoding/asn1: this
// package does not link crypto/x509, which would bring the net package into every command
// that imports it.
func SPKISHA256(pub ed25519.PublicKey) string {
	var info spkiEd25519
	info.Algorithm.Algorithm = oidEd25519
	info.PublicKey = asn1.BitString{Bytes: pub, BitLength: 8 * len(pub)}
	der, err := asn1.Marshal(info)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

// LoadInstalledReleaseTrust authenticates the installation's identity from trustDir (the
// root-owned /etc/olivares/trust) with key, the OTA key this binary embeds
// (EmbeddedKey). The receipt's signature must verify under key; the receipt and the pin
// must name the same release, signer and candidate manifest, and that signer must be key.
// A candidate version must be pinned to the rehearsal channel and a stable one to
// production. Without a key, a directory or any of the three files there is no trust:
// not_verifiable/trust_unavailable.
func LoadInstalledReleaseTrust(trustDir *os.Root, key ed25519.PublicKey) InstalledReleaseTrust {
	fail := func(status, reason string) InstalledReleaseTrust {
		return InstalledReleaseTrust{status: status, reason: reason}
	}
	if trustDir == nil || len(key) != ed25519.PublicKeySize {
		return fail(EvidenceNotVerifiable, ReasonTrustUnavailable)
	}
	files := map[string][]byte{}
	for _, name := range []string{TrustReceiptFile, TrustReceiptSigFile, TrustPinFile} {
		b, err := readEvidenceFile(trustDir, name)
		if err != nil {
			return fail(EvidenceNotVerifiable, ReasonTrustUnavailable)
		}
		files[name] = b
	}
	sig, err := decodeEvidenceSignature(files[TrustReceiptSigFile])
	if err != nil {
		return fail(EvidenceNotVerifiable, ReasonInvalidRecord)
	}
	if sigbundle.Verify(sigbundle.TagInstalledRelease, files[TrustReceiptFile], sig, key) != nil {
		return fail(EvidenceMismatch, ReasonSignatureMismatch)
	}
	type signer struct {
		SPKI string `json:"spki_sha256"`
	}
	var receipt struct {
		Schema    string           `json:"schema"`
		Release   InstalledRelease `json:"release"`
		Signer    signer           `json:"signer"`
		Candidate string           `json:"candidate_manifest_sha256"`
	}
	var pin struct {
		Release   InstalledRelease `json:"release"`
		Signer    signer           `json:"signer"`
		Candidate string           `json:"candidate_manifest_sha256"`
	}
	if strictUnmarshal(files[TrustReceiptFile], &receipt) != nil || strictUnmarshal(files[TrustPinFile], &pin) != nil {
		return fail(EvidenceNotVerifiable, ReasonInvalidRecord)
	}
	if receipt.Schema != receiptSchema {
		return fail(EvidenceNotVerifiable, ReasonUnsupported)
	}
	if !receipt.Release.complete() || !isSHA256Hex(receipt.Signer.SPKI) {
		return fail(EvidenceNotVerifiable, ReasonInvalidRecord)
	}
	spki := SPKISHA256(key)
	if receipt.Signer.SPKI != spki || pin.Signer.SPKI != spki {
		return fail(EvidenceMismatch, ReasonSignatureMismatch)
	}
	candidate := strings.Contains(receipt.Release.Version, "-rc.")
	if receipt.Release != pin.Release || receipt.Candidate != pin.Candidate ||
		candidate != (receipt.Release.Channel == "rehearsal") ||
		candidate && !isSHA256Hex(receipt.Candidate) {
		return fail(EvidenceMismatch, ReasonIdentityMismatch)
	}
	return InstalledReleaseTrust{Release: receipt.Release, SignerSPKI: spki, CandidateManifestSHA256: receipt.Candidate, key: key}
}

// VerifyInstalledEvidence verifies the evidence of componentID in evidenceDir against the
// executable the caller already opened (subject) and the installation's trust. The subject,
// the directory and the trust come from the caller: a manifest supplies none of them. A nil
// subject or directory is evidence not read. The checks run in CONTRACT.md's order, and the
// first that fails is the answer.
func VerifyInstalledEvidence(subject *os.File, componentID string, evidenceDir *os.Root, trust InstalledReleaseTrust) InstalledEvidenceResult {
	if !trust.Established() {
		if trust.status == "" {
			return evidenceResult(EvidenceNotVerifiable, ReasonTrustUnavailable)
		}
		return evidenceResult(trust.status, trust.reason)
	}
	if subject == nil || evidenceDir == nil {
		return evidenceResult(EvidenceNotRead, ReasonUnreadable)
	}
	names := []string{EvidenceManifestFile, EvidenceSignatureFile, EvidenceProvenanceFile, EvidenceSBOMFile, EvidenceScanFile}
	files := map[string][]byte{}
	for _, name := range names {
		b, err := readEvidenceFile(evidenceDir, name)
		if err != nil {
			return evidenceResult(EvidenceNotRead, ReasonUnreadable)
		}
		files[name] = b
	}
	// Exactly the five files: anything else in the directory is not this record.
	if entries, err := fs.ReadDir(evidenceDir.FS(), "."); err != nil {
		return evidenceResult(EvidenceNotRead, ReasonUnreadable)
	} else if len(entries) != len(names) {
		return evidenceResult(EvidenceNotVerifiable, ReasonInvalidRecord)
	}
	sig, err := decodeEvidenceSignature(files[EvidenceSignatureFile])
	if err != nil {
		return evidenceResult(EvidenceNotVerifiable, ReasonInvalidRecord)
	}
	if sigbundle.Verify(sigbundle.TagInstalledEvidence, files[EvidenceManifestFile], sig, trust.key) != nil {
		return evidenceResult(EvidenceMismatch, ReasonSignatureMismatch)
	}
	type document struct {
		File   string `json:"file"`
		SHA256 string `json:"sha256"`
	}
	var manifest struct {
		Schema    string `json:"schema"`
		Component struct {
			ID      string `json:"id"`
			Version string `json:"version"`
			Origin  string `json:"origin"`
		} `json:"component"`
		Subject struct {
			Name   string `json:"name"`
			SHA256 string `json:"sha256"`
		} `json:"subject"`
		Release InstalledRelease `json:"release"`
		Signer  struct {
			SPKI string `json:"spki_sha256"`
		} `json:"signer"`
		Documents struct {
			Provenance document `json:"provenance"`
			SBOM       document `json:"sbom"`
			Scan       document `json:"scan"`
		} `json:"documents"`
		Producer struct {
			Candidate string `json:"candidate_manifest_sha256"`
		} `json:"producer"`
	}
	if strictUnmarshal(files[EvidenceManifestFile], &manifest) != nil {
		return evidenceResult(EvidenceNotVerifiable, ReasonInvalidRecord)
	}
	if manifest.Schema != evidenceSchema {
		return evidenceResult(EvidenceNotVerifiable, ReasonUnsupported)
	}
	if manifest.Component.ID == "" || manifest.Subject.Name == "" || !isSHA256Hex(manifest.Subject.SHA256) {
		return evidenceResult(EvidenceNotVerifiable, ReasonInvalidRecord)
	}
	if manifest.Component.ID != componentID || manifest.Release != trust.Release ||
		manifest.Signer.SPKI != trust.SignerSPKI || manifest.Producer.Candidate != trust.CandidateManifestSHA256 {
		return evidenceResult(EvidenceMismatch, ReasonIdentityMismatch)
	}
	subjectSHA, err := hashOpenFile(subject)
	if err != nil {
		return evidenceResult(EvidenceNotRead, ReasonUnreadable)
	}
	if subjectSHA != manifest.Subject.SHA256 {
		return evidenceResult(EvidenceMismatch, ReasonSubjectMismatch)
	}
	for _, d := range []struct {
		doc  document
		name string
	}{{manifest.Documents.Provenance, EvidenceProvenanceFile}, {manifest.Documents.SBOM, EvidenceSBOMFile}, {manifest.Documents.Scan, EvidenceScanFile}} {
		if d.doc.File != d.name || !isSHA256Hex(d.doc.SHA256) {
			return evidenceResult(EvidenceNotVerifiable, ReasonInvalidRecord)
		}
		if sum := sha256.Sum256(files[d.name]); hex.EncodeToString(sum[:]) != d.doc.SHA256 {
			return evidenceResult(EvidenceMismatch, ReasonDocumentMismatch)
		}
	}
	obs := EvidenceObservations{
		ComponentVersion: manifest.Component.Version, Origin: manifest.Component.Origin,
		Release: manifest.Release, SubjectSHA256: subjectSHA,
	}
	// Each authenticated document must itself name the executable.
	if status, reason := checkProvenance(files[EvidenceProvenanceFile], manifest.Subject.Name, subjectSHA, &obs); status != "" {
		return evidenceResult(status, reason)
	}
	if status, reason := checkSBOM(files[EvidenceSBOMFile], subjectSHA, &obs); status != "" {
		return evidenceResult(status, reason)
	}
	if status, reason := checkScan(files[EvidenceScanFile], subjectSHA, &obs); status != "" {
		return evidenceResult(status, reason)
	}
	status := EvidenceVerifiedProduction
	if trust.Release.Channel == "rehearsal" {
		status = EvidenceVerifiedRehearsal
	}
	return InstalledEvidenceResult{Status: status, Reason: ReasonOK, Observations: &obs}
}

// checkProvenance reads an in-toto Statement v1 with a SLSA provenance v1 predicate whose
// subject is the executable, its builder and its run.
func checkProvenance(b []byte, name, sha string, obs *EvidenceObservations) (string, string) {
	var st struct {
		Type          string `json:"_type"`
		PredicateType string `json:"predicateType"`
		Subject       []struct {
			Name   string            `json:"name"`
			Digest map[string]string `json:"digest"`
		} `json:"subject"`
		Predicate struct {
			BuildDefinition struct {
				BuildType string `json:"buildType"`
			} `json:"buildDefinition"`
			RunDetails struct {
				Builder struct {
					ID string `json:"id"`
				} `json:"builder"`
				Metadata struct {
					InvocationID string `json:"invocationId"`
				} `json:"metadata"`
			} `json:"runDetails"`
		} `json:"predicate"`
	}
	if strictUnmarshal(b, &st) != nil {
		return EvidenceNotVerifiable, ReasonInvalidRecord
	}
	if st.Type != "https://in-toto.io/Statement/v1" || st.PredicateType != "https://slsa.dev/provenance/v1" {
		return EvidenceNotVerifiable, ReasonUnsupported
	}
	if st.Predicate.BuildDefinition.BuildType == "" || st.Predicate.RunDetails.Builder.ID == "" || st.Predicate.RunDetails.Metadata.InvocationID == "" {
		return EvidenceNotVerifiable, ReasonIncompleteEvidence
	}
	if !slices.ContainsFunc(st.Subject, func(s struct {
		Name   string            `json:"name"`
		Digest map[string]string `json:"digest"`
	}) bool {
		return s.Name == name && s.Digest["sha256"] == sha
	}) {
		return EvidenceMismatch, ReasonDocumentMismatch
	}
	obs.Builder, obs.Invocation = st.Predicate.RunDetails.Builder.ID, st.Predicate.RunDetails.Metadata.InvocationID
	return "", ""
}

// checkSBOM reads an SPDX 2.3 JSON document that describes a file whose SHA-256 is the
// executable's, with its required SHA-1.
func checkSBOM(b []byte, sha string, obs *EvidenceObservations) (string, string) {
	var doc struct {
		SPDXVersion       string   `json:"spdxVersion"`
		DocumentDescribes []string `json:"documentDescribes"`
		Files             []struct {
			SPDXID    string `json:"SPDXID"`
			Checksums []struct {
				Algorithm string `json:"algorithm"`
				Value     string `json:"checksumValue"`
			} `json:"checksums"`
		} `json:"files"`
		Packages []json.RawMessage `json:"packages"`
	}
	if strictUnmarshal(b, &doc) != nil {
		return EvidenceNotVerifiable, ReasonInvalidRecord
	}
	if doc.SPDXVersion != "SPDX-2.3" {
		return EvidenceNotVerifiable, ReasonUnsupported
	}
	described := false
	for _, f := range doc.Files {
		if !slices.Contains(doc.DocumentDescribes, f.SPDXID) {
			continue
		}
		var withSHA1, withSHA256 string
		for _, c := range f.Checksums {
			switch c.Algorithm {
			case "SHA1":
				withSHA1 = c.Value
			case "SHA256":
				withSHA256 = c.Value
			}
		}
		if withSHA1 == "" {
			return EvidenceNotVerifiable, ReasonIncompleteEvidence
		}
		if withSHA256 == sha {
			described = true
		}
	}
	if !described {
		return EvidenceMismatch, ReasonDocumentMismatch
	}
	obs.SBOMFormat, obs.SBOMPackages = doc.SPDXVersion, len(doc.Packages)
	return "", ""
}

// checkScan reads the scan report of the executable: scanner, time, database and coverage,
// and the five severity counts. Missing coverage or a count is no observation: incomplete
// evidence, never zero.
func checkScan(b []byte, sha string, obs *EvidenceObservations) (string, string) {
	var scan struct {
		Subject string `json:"subject_sha256"`
		Scanner struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"scanner"`
		ObservedAt string `json:"observed_at"`
		Database   struct {
			Source   string `json:"source"`
			Revision string `json:"revision"`
		} `json:"database"`
		Coverage *struct {
			Mode string `json:"mode"`
		} `json:"coverage"`
		Severity map[string]*int `json:"severity"`
	}
	if strictUnmarshal(b, &scan) != nil {
		return EvidenceNotVerifiable, ReasonInvalidRecord
	}
	if scan.Subject != sha {
		return EvidenceMismatch, ReasonDocumentMismatch
	}
	at, err := time.Parse(time.RFC3339, scan.ObservedAt)
	if err != nil || scan.Scanner.Name == "" || scan.Scanner.Version == "" || scan.Database.Source == "" ||
		scan.Database.Revision == "" || scan.Coverage == nil || scan.Coverage.Mode == "" {
		return EvidenceNotVerifiable, ReasonIncompleteEvidence
	}
	var counts [5]int
	for i, level := range []string{"critical", "high", "medium", "low", "unknown"} {
		n := scan.Severity[level]
		if n == nil || *n < 0 {
			return EvidenceNotVerifiable, ReasonIncompleteEvidence
		}
		counts[i] = *n
	}
	obs.Scanner, obs.ScannerVersion, obs.ScannedAt = scan.Scanner.Name, scan.Scanner.Version, at.UTC()
	obs.Database, obs.DatabaseRevision = scan.Database.Source, scan.Database.Revision
	obs.Severity = EvidenceSeverity{Critical: counts[0], High: counts[1], Medium: counts[2], Low: counts[3], Unknown: counts[4]}
	return "", ""
}

// readEvidenceFile reads name from dir through one open handle, refusing a symbolic link,
// anything but a regular file, and a file larger than maxEvidenceFile.
func readEvidenceFile(dir *os.Root, name string) ([]byte, error) {
	info, err := dir.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("release: %s is not a regular file", name)
	}
	f, err := dir.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, fmt.Errorf("release: %s changed while it was opened", name)
	}
	b, err := io.ReadAll(io.LimitReader(f, maxEvidenceFile+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxEvidenceFile {
		return nil, fmt.Errorf("release: %s is larger than %d bytes", name, maxEvidenceFile)
	}
	return b, nil
}

// hashOpenFile hashes the whole file from its start through the caller's handle.
func hashOpenFile(f *os.File) (string, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// decodeEvidenceSignature reads a detached signature: standard base64 of the 64 raw bytes,
// with an optional trailing newline.
func decodeEvidenceSignature(b []byte) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSuffix(string(b), "\n"))
	if err != nil || len(raw) != ed25519.SignatureSize {
		return nil, errors.New("release: signature is not base64 of 64 bytes")
	}
	return raw, nil
}

func isSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil && strings.ToLower(s) == s
}

// strictUnmarshal decodes b into v after refusing a duplicate key in any object at any
// depth: two readers of one record must never see two different values.
func strictUnmarshal(b []byte, v any) error {
	if err := strictJSON(b); err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// strictJSON refuses a document that is not one JSON value or repeats a key in an object.
func strictJSON(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := strictValue(dec); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("release: trailing data after the JSON value")
	}
	return nil
}

func strictValue(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return err
			}
			k, _ := key.(string)
			if seen[k] {
				return fmt.Errorf("release: duplicate key %q", k)
			}
			seen[k] = true
			if err := strictValue(dec); err != nil {
				return err
			}
		}
	case '[':
		for dec.More() {
			if err := strictValue(dec); err != nil {
				return err
			}
		}
	}
	_, err = dec.Token() // the closing delimiter
	return err
}
