// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mcpb

import (
	"archive/zip"
	"bytes"
	"crypto"
	"crypto/sha256"
	"crypto/x509"
	"encoding/asn1"
	"encoding/binary"
	"math/big"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func buildTestZipP55(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %q: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %q: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func TestPKCS7HashAndContentDigestHelpersP55(t *testing.T) {
	oidCases := []struct {
		oid  asn1.ObjectIdentifier
		want crypto.Hash
	}{
		{oidSHA256, crypto.SHA256},
		{oidSHA384, crypto.SHA384},
		{oidSHA512, crypto.SHA512},
	}
	for _, tc := range oidCases {
		got, err := hashForOID(tc.oid)
		if err != nil || got != tc.want {
			t.Errorf("hashForOID(%v) = (%v, %v), want (%v, nil)", tc.oid, got, err, tc.want)
		}
	}
	if _, err := hashForOID(asn1.ObjectIdentifier{1, 3, 14, 3, 2, 26}); err == nil {
		t.Fatal("expected error for unsupported SHA-1 OID")
	}

	if !bytesEqual([]byte{1, 2, 3}, []byte{1, 2, 3}) {
		t.Fatal("expected equal slices to match")
	}
	if bytesEqual([]byte{1, 2}, []byte{1, 2, 3}) || bytesEqual([]byte{1, 2, 4}, []byte{1, 2, 3}) {
		t.Fatal("expected mismatched slices to return false")
	}

	if unbumpEOCDComment([]byte("no-eocd-here"), 16) != nil {
		t.Fatal("expected nil when no ZIP EOCD signature is present")
	}

	origZip := buildTestZipP55(t, map[string]string{"manifest.json": `{"name":"ext-a","manifest_version":"0.2"}`})
	origSum := sha256.Sum256(origZip)
	if !digestEqual(crypto.SHA256, origZip, origSum[:]) {
		t.Fatal("expected digestEqual to match original zip")
	}
	if !contentDigestMatches(crypto.SHA256, origSum[:], origZip, 40) {
		t.Fatal("expected direct contentDigestMatches to succeed")
	}

	// Simulate canonical mcpb EOCD comment_length bump before verifying unbump path.
	bumped := append([]byte(nil), origZip...)
	eocdIdx := bytes.LastIndex(bumped, []byte{0x50, 0x4b, 0x05, 0x06})
	if eocdIdx < 0 {
		t.Fatal("expected EOCD in generated zip")
	}
	curLen := binary.LittleEndian.Uint16(bumped[eocdIdx+20:])
	binary.LittleEndian.PutUint16(bumped[eocdIdx+20:], curLen+42)

	if !contentDigestMatches(crypto.SHA256, origSum[:], bumped, 42) {
		t.Fatal("expected contentDigestMatches to succeed via EOCD unbump")
	}
	if contentDigestMatches(crypto.SHA256, origSum[:], bumped, 99) {
		t.Fatal("expected contentDigestMatches to fail for wrong blockLen")
	}
}

func TestParseDetachedSignedDataErrorsAndSignerCertP55(t *testing.T) {
	if _, _, _, _, _, _, _, err := parseDetachedSignedData([]byte{0xff, 0x00}); err == nil {
		t.Fatal("expected error for malformed ContentInfo DER")
	}

	wrongType, err := asn1.Marshal(asnContentInfo{ContentType: oidData})
	if err != nil {
		t.Fatalf("marshal wrongType: %v", err)
	}
	if _, _, _, _, _, _, _, err := parseDetachedSignedData(wrongType); err == nil {
		t.Fatal("expected error for non-signedData ContentType")
	}

	emptySD, err := asn1.Marshal(asnSignedData{Version: 1})
	if err != nil {
		t.Fatalf("marshal emptySD: %v", err)
	}
	ciEmpty, err := asn1.Marshal(asnContentInfo{
		ContentType: oidSignedData,
		Content:     asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 0, IsCompound: true, Bytes: emptySD},
	})
	if err != nil {
		t.Fatalf("marshal ciEmpty: %v", err)
	}
	if _, _, _, _, _, _, _, err := parseDetachedSignedData(ciEmpty); err == nil {
		t.Fatal("expected error when SignerInfos is empty")
	}

	c1 := &x509.Certificate{SerialNumber: big.NewInt(10), RawIssuer: []byte("issuer-a")}
	c2 := &x509.Certificate{SerialNumber: big.NewInt(20), RawIssuer: []byte("issuer-b")}
	ias := asnIssuerAndSerial{
		SerialNumber: big.NewInt(20),
		Issuer:       asn1.RawValue{FullBytes: []byte("issuer-b")},
	}
	if got := signerCertificate([]*x509.Certificate{c1, c2}, ias); got != c2 {
		t.Fatalf("signerCertificate() = %v, want c2", got)
	}
	iasMiss := asnIssuerAndSerial{
		SerialNumber: big.NewInt(99),
		Issuer:       asn1.RawValue{FullBytes: []byte("issuer-b")},
	}
	if got := signerCertificate([]*x509.Certificate{c1, c2}, iasMiss); got != nil {
		t.Fatalf("expected nil for missing signerCertificate, got %v", got)
	}
}

func TestReadManifestZipAndFromZipP55(t *testing.T) {
	if _, ok := readManifestZip([]byte("not-a-zip")); ok {
		t.Fatal("expected false for invalid zip")
	}
	noManifest := buildTestZipP55(t, map[string]string{"README.md": "hello"})
	if _, ok := readManifestZip(noManifest); ok {
		t.Fatal("expected false when manifest.json is missing")
	}
	badJSON := buildTestZipP55(t, map[string]string{"manifest.json": "{invalid"})
	if _, ok := readManifestZip(badJSON); ok {
		t.Fatal("expected false when manifest.json is malformed")
	}

	validZip := buildTestZipP55(t, map[string]string{"manifest.json": `{"name":"demo-ext","manifest_version":"0.2"}`})
	m, ok := readManifestZip(validZip)
	if !ok || m.name() != "demo-ext" {
		t.Fatalf("readManifestZip() = (%+v, %v), want demo-ext", m, ok)
	}

	// Stage-then-sign layout: valid zip followed by appended signature block.
	signed := append(append([]byte(nil), validZip...), []byte(sigMarkerStart+"\x01\x00\x00\x00x"+sigMarkerEnd)...)
	m2, parseErr := readManifestFromZip(signed, len(validZip), true)
	if parseErr || m2.name() != "demo-ext" {
		t.Fatalf("readManifestFromZip() = (%+v, %v), want demo-ext/false", m2, parseErr)
	}
	if _, parseErr := readManifestFromZip([]byte("garbage"), -1, false); !parseErr {
		t.Fatal("expected parseErr=true for non-zip input")
	}
}

func TestManifestPostureDriftAndSignatureFindingsP55(t *testing.T) {
	at := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

	unparseable := manifestPostureFindings("machine", observedExtension{dirName: "broken", parseErr: true}, at)
	if len(unparseable) != 1 || unparseable[0].Severity != model.SeverityMedium {
		t.Fatalf("unexpected parseErr findings: %+v", unparseable)
	}

	ext := observedExtension{
		dirName:   "ext-dir",
		legacyDXT: true,
		manifest: manifest{
			Name:           "demo\u200bext",
			DXTVersion:     "0.1",
			Version:        "2.0.0",
			ToolsGenerated: true,
			Server: struct {
				Type       string `json:"type"`
				EntryPoint string `json:"entry_point"`
			}{Type: "binary"},
		},
	}
	posture := manifestPostureFindings("machine", ext, at)
	if len(posture) < 4 {
		t.Fatalf("expected >=4 posture findings (invisible name, legacy dxt_version, tools_generated, binary), got %d", len(posture))
	}

	if got := driftFindings("machine", nil, ext, at); len(got) != 0 {
		t.Fatalf("expected nil policy to emit no drift, got %d", len(got))
	}

	pol := &Policy{
		AllowlistEnabled: true,
		Allowed:          []AllowedExtension{{Name: "approved-ext", Version: "1.0.0"}},
		RequireSigned:    true,
	}
	driftVersion := driftFindings("machine", pol, observedExtension{
		manifest: manifest{Name: "approved-ext", Version: "1.1.0"},
	}, at)
	if len(driftVersion) != 1 || driftVersion[0].Severity != model.SeverityMedium {
		t.Fatalf("expected 1 medium version-drift finding, got %+v", driftVersion)
	}
	driftUnident := driftFindings("machine", pol, observedExtension{dirName: "anon"}, at)
	if len(driftUnident) != 1 || driftUnident[0].Severity != model.SeverityHigh {
		t.Fatalf("expected 1 high unidentifiable drift finding, got %+v", driftUnident)
	}

	sigCases := []struct {
		state   signatureState
		req     bool
		wantLen int
		wantSev model.Severity
	}{
		{sigValid, false, 1, model.SeverityInfo},
		{sigInvalid, false, 1, model.SeverityHigh},
		{sigUnverified, true, 1, model.SeverityMedium},
		{sigUnverified, false, 0, ""},
		{sigAbsent, true, 1, model.SeverityHigh},
		{sigNotApplicable, true, 1, model.SeverityInfo},
	}
	for _, tc := range sigCases {
		p := &Policy{RequireSigned: tc.req}
		got := signatureFindings("machine", p, observedExtension{
			manifest:  manifest{Name: "ext"},
			sig:       tc.state,
			sigSigner: "Publisher CN",
			sigReason: "bad sig",
		}, at)
		if len(got) != tc.wantLen {
			t.Errorf("state=%v req=%v: len=%d, want %d", tc.state, tc.req, len(got), tc.wantLen)
			continue
		}
		if tc.wantLen > 0 && got[0].Severity != tc.wantSev {
			t.Errorf("state=%v req=%v: sev=%v, want %v", tc.state, tc.req, got[0].Severity, tc.wantSev)
		}
	}
}
