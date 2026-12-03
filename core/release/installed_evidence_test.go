// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package release

import (
	"crypto/ed25519"
	"crypto/sha1" //nolint:gosec // SPDX 2.3 requires a file SHA-1 beside the SHA-256 the verifier checks.
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/sigbundle"
)

// evidenceFixture is the installed layout of scripts/release/installed-evidence/fixture.py,
// written by the test: one engine executable, its signed evidence and the installation's
// signed receipt and pin, under a rehearsal key; other is a second key.
type evidenceFixture struct {
	root       string
	subject    string
	bundle     string
	trust      string
	key, other ed25519.PublicKey
	priv       ed25519.PrivateKey
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func writeJSON(t *testing.T, path string, v any) []byte {
	t.Helper()
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	b = append(b, '\n')
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return b
}

func newEvidenceFixture(t *testing.T) evidenceFixture {
	t.Helper()
	root := t.TempDir()
	f := evidenceFixture{
		root:    root,
		subject: filepath.Join(root, "installation/usr/bin/olivares"),
		bundle:  filepath.Join(root, "installation/usr/share/olivares/evidence/v1/olivares"),
		trust:   filepath.Join(root, "installation/etc/olivares/trust"),
	}
	for _, d := range []string{filepath.Dir(f.subject), f.bundle, f.trust} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f.key, f.priv, _ = ed25519.GenerateKey(nil)
	f.other, _, _ = ed25519.GenerateKey(nil)
	subject := []byte("installed-evidence reader fixture\n")
	if err := os.WriteFile(f.subject, subject, 0o755); err != nil {
		t.Fatal(err)
	}
	hashed := sha256Hex(subject)
	sum1 := sha1.Sum(subject) //nolint:gosec // format metadata, not a trust decision
	release := map[string]string{"edition": "community", "version": "1.0-rc.1", "source_commit": strings.Repeat("a", 40),
		"core_commit": strings.Repeat("a", 40), "platform": "linux/amd64", "channel": "rehearsal"}
	component := map[string]string{"id": "olivares", "version": release["version"], "origin": "https://example.invalid/community"}
	docs := map[string]struct {
		file string
		body any
	}{
		"provenance": {"provenance.json", map[string]any{
			"_type": "https://in-toto.io/Statement/v1", "subject": []any{map[string]any{"name": "olivares", "digest": map[string]string{"sha256": hashed}}},
			"predicateType": "https://slsa.dev/provenance/v1", "predicate": map[string]any{
				"buildDefinition": map[string]any{"buildType": "https://example.invalid/fixture-build", "externalParameters": map[string]any{"release": release}},
				"runDetails": map[string]any{"builder": map[string]string{"id": "https://example.invalid/fixture-builder"},
					"metadata": map[string]string{"invocationId": "https://example.invalid/actions/runs/42/attempts/1"}}}}},
		"sbom": {"sbom.spdx.json", map[string]any{"spdxVersion": "SPDX-2.3", "SPDXID": "SPDXRef-DOCUMENT", "documentDescribes": []string{"SPDXRef-Engine"},
			"files": []any{map[string]any{"SPDXID": "SPDXRef-Engine", "fileName": "./olivares", "checksums": []any{
				map[string]string{"algorithm": "SHA1", "checksumValue": hex.EncodeToString(sum1[:])},
				map[string]string{"algorithm": "SHA256", "checksumValue": hashed}}}},
			"packages": []any{map[string]any{"SPDXID": "SPDXRef-Stdlib", "name": "stdlib", "versionInfo": "go1.26"}}}},
		"scan": {"scan.json", map[string]any{"subject_sha256": hashed, "scanner": map[string]string{"name": "fixture", "version": "1.0"},
			"observed_at": "2026-11-17T00:00:00Z", "database": map[string]string{"source": "https://example.invalid/fixture-db", "revision": "fixture-db-20261117"},
			"coverage": map[string]any{"mode": "fixture", "ecosystems": []string{"Go"}},
			"severity": map[string]int{"critical": 0, "high": 1, "medium": 0, "low": 0, "unknown": 0}}},
	}
	documents := map[string]map[string]string{}
	for kind, d := range docs {
		b := writeJSON(t, filepath.Join(f.bundle, d.file), d.body)
		documents[kind] = map[string]string{"file": d.file, "sha256": sha256Hex(b)}
	}
	signer := map[string]string{"spki_sha256": SPKISHA256(f.key)}
	candidate := sha256Hex([]byte("independent synthetic candidate artifact manifest\n"))
	writeJSON(t, filepath.Join(f.trust, TrustPinFile), map[string]any{"release": release, "signer": signer, "candidate_manifest_sha256": candidate})
	sign := func(dir, name, tag string, doc any) {
		b := writeJSON(t, filepath.Join(dir, name+".json"), doc)
		sig := base64.StdEncoding.EncodeToString(sigbundle.Sign(tag, b, f.priv)) + "\n"
		if err := os.WriteFile(filepath.Join(dir, name+".sig"), []byte(sig), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sign(f.bundle, "manifest", sigbundle.TagInstalledEvidence, map[string]any{
		"schema": evidenceSchema, "component": component, "release": release,
		"subject": map[string]string{"name": "olivares", "sha256": hashed}, "signer": signer, "documents": documents,
		"producer": map[string]any{"candidate_manifest_sha256": candidate, "invocation": "https://example.invalid/actions/runs/42/attempts/1"},
	})
	sign(f.trust, "installed-release", sigbundle.TagInstalledRelease, map[string]any{
		"schema": receiptSchema, "release": release, "signer": signer, "candidate_manifest_sha256": candidate,
	})
	return f
}

// verify runs the reader over the fixture as the engine does: the subject opened by the
// caller, the evidence directory and the trust directory opened as roots.
func (f evidenceFixture) verify(t *testing.T, key ed25519.PublicKey, component string, withEvidence bool) InstalledEvidenceResult {
	t.Helper()
	subject, err := os.Open(f.subject)
	if err != nil {
		t.Fatal(err)
	}
	defer subject.Close()
	trustRoot, err := os.OpenRoot(f.trust)
	if err != nil {
		t.Fatal(err)
	}
	defer trustRoot.Close()
	var dir *os.Root
	if withEvidence {
		if dir, err = os.OpenRoot(f.bundle); err != nil {
			t.Fatal(err)
		}
		defer dir.Close()
	}
	return VerifyInstalledEvidence(subject, component, dir, LoadInstalledReleaseTrust(trustRoot, key))
}

// rewrite changes one JSON file of the fixture in place, keeping it unsigned again.
func rewrite(t *testing.T, path string, change func(map[string]any)) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	change(doc)
	writeJSON(t, path, doc)
}

// The ten cases of fixture.py's cases.json, each on its own copy: the verified record, and
// every single change the contract names with the status and reason it must give.
func TestInstalledEvidenceFixtureCases(t *testing.T) {
	pinChange := func(field string, value any) func(evidenceFixture) {
		return func(f evidenceFixture) {
			rewrite(t, filepath.Join(f.trust, TrustPinFile), func(pin map[string]any) {
				if field == "candidate_manifest_sha256" {
					pin[field] = value
					return
				}
				pin["release"].(map[string]any)[field] = value
			})
		}
	}
	cases := []struct {
		name           string
		change         func(evidenceFixture)
		otherKey       bool
		noEvidence     bool
		status, reason string
		high           int
	}{
		{name: "none", status: EvidenceVerifiedRehearsal, reason: ReasonOK, high: 1},
		{name: "replace subject bytes", change: func(f evidenceFixture) {
			if err := os.WriteFile(f.subject, []byte("substituted executable\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, status: EvidenceMismatch, reason: ReasonSubjectMismatch},
		{name: "supply other.pub as expected key", otherKey: true, status: EvidenceMismatch, reason: ReasonSignatureMismatch},
		{name: "expect production channel", change: pinChange("channel", "production"), status: EvidenceMismatch, reason: ReasonIdentityMismatch},
		{name: "expect a different candidate number", change: pinChange("version", "1.0-rc.2"), status: EvidenceMismatch, reason: ReasonIdentityMismatch},
		{name: "expect another candidate artifact manifest", change: pinChange("candidate_manifest_sha256", strings.Repeat("b", 64)), status: EvidenceMismatch, reason: ReasonIdentityMismatch},
		{name: "replace scan.json", change: func(f evidenceFixture) {
			rewrite(t, filepath.Join(f.bundle, EvidenceScanFile), func(scan map[string]any) {
				scan["severity"].(map[string]any)["high"] = 0
			})
		}, status: EvidenceMismatch, reason: ReasonDocumentMismatch},
		{name: "remove manifest.json", change: func(f evidenceFixture) {
			if err := os.Remove(filepath.Join(f.bundle, EvidenceManifestFile)); err != nil {
				t.Fatal(err)
			}
		}, status: EvidenceNotRead, reason: ReasonUnreadable},
		{name: "remove installed-release.pin.json", change: func(f evidenceFixture) {
			if err := os.Remove(filepath.Join(f.trust, TrustPinFile)); err != nil {
				t.Fatal(err)
			}
		}, status: EvidenceNotVerifiable, reason: ReasonTrustUnavailable},
		{name: "third-party component with no scan", noEvidence: true, status: EvidenceNotRead, reason: ReasonUnreadable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newEvidenceFixture(t)
			if tc.change != nil {
				tc.change(f)
			}
			key := f.key
			if tc.otherKey {
				key = f.other
			}
			got := f.verify(t, key, "olivares", !tc.noEvidence)
			if got.Status != tc.status || got.Reason != tc.reason {
				t.Fatalf("%s: got %s/%s, want %s/%s", tc.name, got.Status, got.Reason, tc.status, tc.reason)
			}
			if tc.status == EvidenceVerifiedRehearsal {
				if got.Observations == nil || got.Observations.Severity.High != tc.high || got.Observations.Scanner != "fixture" ||
					got.Observations.Builder == "" || got.Observations.SBOMFormat != "SPDX-2.3" {
					t.Fatalf("verified record observations = %+v", got.Observations)
				}
				return
			}
			if got.Observations != nil {
				t.Fatalf("%s gave observations: %+v", tc.name, got.Observations)
			}
		})
	}
}

// What the contract refuses besides the ten cases: a symbolic link, an extra file, a
// duplicate key, another component's record, a scan without counts, no key in the build.
func TestInstalledEvidenceRefusals(t *testing.T) {
	cases := []struct {
		name           string
		change         func(t *testing.T, f evidenceFixture)
		component      string
		noKey          bool
		status, reason string
	}{
		{name: "a document is a symbolic link", change: func(t *testing.T, f evidenceFixture) {
			p := filepath.Join(f.bundle, EvidenceSBOMFile)
			moved := filepath.Join(f.bundle, "sbom.real")
			if err := os.Rename(p, moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("sbom.real", p); err != nil {
				t.Fatal(err)
			}
		}, status: EvidenceNotRead, reason: ReasonUnreadable},
		{name: "an unexpected file in the directory", change: func(t *testing.T, f evidenceFixture) {
			if err := os.WriteFile(filepath.Join(f.bundle, "extra.json"), []byte("{}"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, status: EvidenceNotVerifiable, reason: ReasonInvalidRecord},
		{name: "a duplicate key in the pin", change: func(t *testing.T, f evidenceFixture) {
			p := filepath.Join(f.trust, TrustPinFile)
			raw, _ := os.ReadFile(p)
			dup := strings.Replace(string(raw), "{", `{"candidate_manifest_sha256": "x",`, 1)
			if err := os.WriteFile(p, []byte(dup), 0o644); err != nil {
				t.Fatal(err)
			}
		}, status: EvidenceNotVerifiable, reason: ReasonInvalidRecord},
		{name: "another component's record", component: "claude", status: EvidenceMismatch, reason: ReasonIdentityMismatch},
		{name: "a build without the installation key", noKey: true, status: EvidenceNotVerifiable, reason: ReasonTrustUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newEvidenceFixture(t)
			if tc.change != nil {
				tc.change(t, f)
			}
			component := tc.component
			if component == "" {
				component = "olivares"
			}
			key := f.key
			if tc.noKey {
				key = nil
			}
			if got := f.verify(t, key, component, true); got.Status != tc.status || got.Reason != tc.reason || got.Observations != nil {
				t.Fatalf("got %s/%s %+v, want %s/%s", got.Status, got.Reason, got.Observations, tc.status, tc.reason)
			}
		})
	}
	// A scan that never ran gives no count: incomplete evidence, re-signed so only the scan's
	// content is wrong.
	f := newEvidenceFixture(t)
	rewrite(t, filepath.Join(f.bundle, EvidenceScanFile), func(scan map[string]any) { delete(scan, "severity") })
	resignDocuments(t, f)
	if got := f.verify(t, f.key, "olivares", true); got.Status != EvidenceNotVerifiable || got.Reason != ReasonIncompleteEvidence {
		t.Fatalf("scan without counts = %s/%s, want not_verifiable/incomplete_evidence", got.Status, got.Reason)
	}
}

// resignDocuments rewrites the manifest's document digests and signs it again with the
// fixture's key, so a test reaches the documents' own checks.
func resignDocuments(t *testing.T, f evidenceFixture) {
	t.Helper()
	p := filepath.Join(f.bundle, EvidenceManifestFile)
	rewrite(t, p, func(m map[string]any) {
		for _, d := range m["documents"].(map[string]any) {
			doc := d.(map[string]any)
			raw, err := os.ReadFile(filepath.Join(f.bundle, doc["file"].(string)))
			if err != nil {
				t.Fatal(err)
			}
			doc["sha256"] = sha256Hex(raw)
		}
	})
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	sig := base64.StdEncoding.EncodeToString(sigbundle.Sign(sigbundle.TagInstalledEvidence, raw, f.priv)) + "\n"
	if err := os.WriteFile(filepath.Join(f.bundle, EvidenceSignatureFile), []byte(sig), 0o644); err != nil {
		t.Fatal(err)
	}
}
