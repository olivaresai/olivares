// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mcpb

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/asn1"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/olivaresai/olivares/sdk"
)

func TestManifestSpecVersionAndRefTable(t *testing.T) {
	specCases := []struct {
		name    string
		m       manifest
		wantVal string
		wantKey string
	}{
		{
			name:    "manifest_version takes precedence",
			m:       manifest{ManifestVersion: "0.3", MCPBVersion: "0.2", DXTVersion: "0.1"},
			wantVal: "0.3",
			wantKey: "mani" + "fest_version",
		},
		{
			name:    "mcpb_version fallback",
			m:       manifest{MCPBVersion: "0.2", DXTVersion: "0.1"},
			wantVal: "0.2",
			wantKey: "mcpb_" + "version",
		},
		{
			name:    "dxt_version legacy fallback",
			m:       manifest{DXTVersion: "0.1"},
			wantVal: "0.1",
			wantKey: "dxt_" + "version",
		},
		{
			name:    "none set returns empty",
			m:       manifest{ManifestVersion: "   "},
			wantVal: "",
			wantKey: "",
		},
	}
	for _, tc := range specCases {
		t.Run("spec/"+tc.name, func(t *testing.T) {
			val, key := tc.m.specVersion()
			if val != tc.wantVal || key != tc.wantKey {
				t.Fatalf("specVersion() = (%q, %q), want (%q, %q)", val, key, tc.wantVal, tc.wantKey)
			}
		})
	}

	refCases := []struct {
		name string
		ext  observedExtension
		want string
	}{
		{name: "manifest name wins", ext: observedExtension{manifest: manifest{Name: "  ext-a  "}, dirName: "dir-a", fileName: "a.mcpb"}, want: "ext-a"},
		{name: "dirName fallback", ext: observedExtension{dirName: "dir-a", fileName: "a.mcpb"}, want: "dir-a"},
		{name: "fileName fallback", ext: observedExtension{fileName: "a.mcpb"}, want: "a.mcpb"},
	}
	for _, tc := range refCases {
		t.Run("ref/"+tc.name, func(t *testing.T) {
			if got := tc.ext.ref(); got != tc.want {
				t.Fatalf("ref() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAllowedEntryLookupTable(t *testing.T) {
	allowlist := []AllowedExtension{
		{Name: "docs-ext", Version: "1.2.0"},
		{Name: "search-ext"},
	}

	cases := []struct {
		name    string
		query   string
		wantOK  bool
		wantVer string
	}{
		{name: "exact match with version", query: "docs-ext", wantOK: true, wantVer: "1.2.0"},
		{name: "exact match unpinned", query: "search-ext", wantOK: true, wantVer: ""},
		{name: "missing name", query: "unknown-ext", wantOK: false},
		{name: "case mismatch not matched", query: "Docs-Ext", wantOK: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := allowedEntry(allowlist, tc.query)
			if ok != tc.wantOK || got.Version != tc.wantVer {
				t.Fatalf("allowedEntry(%q) = (%#v, %v), want (ver=%q, ok=%v)", tc.query, got, ok, tc.wantVer, tc.wantOK)
			}
		})
	}
}

func TestHashForOIDAndBytesEqualTable(t *testing.T) {
	oidCases := []struct {
		name    string
		oid     asn1.ObjectIdentifier
		want    crypto.Hash
		wantErr bool
	}{
		{name: "SHA-256", oid: oidSHA256, want: crypto.SHA256},
		{name: "SHA-384", oid: oidSHA384, want: crypto.SHA384},
		{name: "SHA-512", oid: oidSHA512, want: crypto.SHA512},
		{name: "unsupported MD5 OID", oid: asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 5}, wantErr: true},
	}
	for _, tc := range oidCases {
		t.Run("oid/"+tc.name, func(t *testing.T) {
			got, err := hashForOID(tc.oid)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %v", got)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("hashForOID(%v) = (%v, %v), want (%v, nil)", tc.oid, got, err, tc.want)
			}
		})
	}

	eqCases := []struct {
		name string
		a, b []byte
		want bool
	}{
		{name: "equal slices", a: []byte{1, 2, 3}, b: []byte{1, 2, 3}, want: true},
		{name: "both empty", a: nil, b: []byte{}, want: true},
		{name: "different lengths", a: []byte{1, 2}, b: []byte{1, 2, 3}, want: false},
		{name: "different bytes", a: []byte{1, 2, 3}, b: []byte{1, 2, 4}, want: false},
	}
	for _, tc := range eqCases {
		t.Run("bytesEqual/"+tc.name, func(t *testing.T) {
			if got := bytesEqual(tc.a, tc.b); got != tc.want {
				t.Fatalf("bytesEqual(%v, %v) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

func TestUnbumpEOCDCommentTable(t *testing.T) {
	// Build a minimal 22-byte EOCD record with comment length = 50.
	buf := make([]byte, 26)
	copy(buf[:4], []byte("DATA"))
	binary.LittleEndian.PutUint32(buf[4:], 0x06054b50)
	binary.LittleEndian.PutUint16(buf[24:], 50)

	got := unbumpEOCDComment(buf, 12)
	if got == nil {
		t.Fatal("expected non-nil unbumped buffer")
	}
	if commentLen := binary.LittleEndian.Uint16(got[24:]); commentLen != 38 {
		t.Fatalf("unbumped comment length = %d, want 38", commentLen)
	}
	// Original buffer must remain untouched.
	if origLen := binary.LittleEndian.Uint16(buf[24:]); origLen != 50 {
		t.Fatalf("original buffer mutated: comment length = %d, want 50", origLen)
	}

	if none := unbumpEOCDComment([]byte("no-eocd-here"), 10); none != nil {
		t.Fatalf("expected nil when EOCD absent, got %v", none)
	}
}

func TestVerifyRawSignatureECDSAAndUnsupported(t *testing.T) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	preimage := []byte("mcpb signed attributes preimage")
	sum := sha256.Sum256(preimage)
	sig, err := ecdsa.SignASN1(rand.Reader, priv, sum[:])
	if err != nil {
		t.Fatalf("SignASN1: %v", err)
	}

	if err := verifyRawSignature(&priv.PublicKey, crypto.SHA256, preimage, sig); err != nil {
		t.Fatalf("valid ECDSA signature rejected: %v", err)
	}
	if err := verifyRawSignature(&priv.PublicKey, crypto.SHA256, []byte("tampered"), sig); err == nil {
		t.Fatal("tampered preimage should fail ECDSA verification")
	}
	if err := verifyRawSignature(struct{}{}, crypto.SHA256, preimage, sig); err == nil {
		t.Fatal("unsupported public key type should return error")
	}
}

func TestObserveInstalledMissingAndDescriptor(t *testing.T) {
	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	exts, err := observeInstalled(missingDir)
	if err != nil || len(exts) != 0 {
		t.Fatalf("observeInstalled(missing) = (%v, %v), want (nil, nil)", exts, err)
	}

	f := filepath.Join(t.TempDir(), "sample.txt")
	if err := os.WriteFile(f, []byte("0123456789"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	capped, err := readFileCapped(f, 5)
	if err != nil || string(capped) != "01234" {
		t.Fatalf("readFileCapped(5) = (%q, %v), want (\"01234\", nil)", string(capped), err)
	}

	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) == 0 {
		t.Fatalf("unexpected Descriptor: %#v", desc)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
