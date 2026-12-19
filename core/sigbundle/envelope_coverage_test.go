// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sigbundle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

type tarEntrySpec struct {
	name     string
	body     []byte
	typeflag byte
}

func buildRawTarGz(t *testing.T, entries []tarEntrySpec) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		tf := e.typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		hdr := &tar.Header{
			Name:     e.name,
			Mode:     0o600,
			Size:     int64(len(e.body)),
			Typeflag: tf,
		}
		if tf != tar.TypeReg {
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("WriteHeader(%q): %v", e.name, err)
		}
		if tf == tar.TypeReg && len(e.body) > 0 {
			if _, err := tw.Write(e.body); err != nil {
				t.Fatalf("Write(%q): %v", e.name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar Close: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip Close: %v", err)
	}
	return buf.Bytes()
}

func TestWriteValidationErrors(t *testing.T) {
	_, priv := testKey(t)

	cases := []struct {
		name      string
		tag       string
		priv      ed25519.PrivateKey
		payloads  []Payload
		wantIsErr error
		wantSub   string
	}{
		{
			name:      "unregistered tag",
			tag:       "olivares.unknown.v1\n",
			priv:      priv,
			wantIsErr: ErrUnknownTag,
		},
		{
			name:    "nil signing key",
			tag:     TagDDILBundle,
			priv:    nil,
			wantSub: "invalid signing key",
		},
		{
			name:    "short signing key",
			tag:     TagDDILBundle,
			priv:    ed25519.PrivateKey{1, 2, 3},
			wantSub: "invalid signing key",
		},
		{
			name:     "empty payload name",
			tag:      TagDDILBundle,
			priv:     priv,
			payloads: []Payload{{Name: "", Body: []byte("a")}},
			wantSub:  "empty entry name",
		},
		{
			name:     "reserved manifest.json.sig",
			tag:      TagDDILBundle,
			priv:     priv,
			payloads: []Payload{{Name: "manifest.json.sig", Body: []byte("a")}},
			wantSub:  "reserved control-file name",
		},
		{
			name:     "uncleaned relative path with dot-slash",
			tag:      TagDDILBundle,
			priv:     priv,
			payloads: []Payload{{Name: "./a.txt", Body: []byte("a")}},
			wantSub:  "not clean",
		},
		{
			name:     "uncleaned path with double slash",
			tag:      TagDDILBundle,
			priv:     priv,
			payloads: []Payload{{Name: "dir//a.txt", Body: []byte("a")}},
			wantSub:  "not clean",
		},
		{
			name: "duplicate payload name",
			tag:  TagDDILBundle,
			priv: priv,
			payloads: []Payload{
				{Name: "dup.txt", Body: []byte("1")},
				{Name: "dup.txt", Body: []byte("2")},
			},
			wantSub: "duplicate payload name",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			err := Write(&buf, tc.tag, "ddil", testTime, nil, "", tc.payloads, tc.priv)
			if err == nil {
				t.Fatal("expected Write error, got nil")
			}
			if tc.wantIsErr != nil && !errors.Is(err, tc.wantIsErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantIsErr)
			}
			if tc.wantSub != "" && !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("err = %q, want substring %q", err.Error(), tc.wantSub)
			}
		})
	}
}

func TestReadErrorPathsAndTampering(t *testing.T) {
	pub, priv := testKey(t)

	signedManifest := func(m Manifest) ([]byte, []byte) {
		mb, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return mb, Sign(TagDDILBundle, mb, priv)
	}

	goodBody := []byte("hello-payload")
	goodSum := sha256.Sum256(goodBody)
	goodHex := hex.EncodeToString(goodSum[:])

	baseManifest := Manifest{
		SchemaVersion: ManifestSchemaVersion,
		Kind:          "ddil",
		CreatedAt:     testTime.UTC().Format(time.RFC3339),
		Entries: []Entry{{
			Name:   "a.txt",
			SHA256: goodHex,
			Size:   int64(len(goodBody)),
		}},
	}
	mb, sig := signedManifest(baseManifest)

	badExp := "not-an-rfc3339-time"
	badExpManifest := baseManifest
	badExpManifest.Expires = &badExp
	badExpMB, badExpSig := signedManifest(badExpManifest)

	cases := []struct {
		name      string
		tag       string
		raw       []byte
		wantIsErr error
		wantSub   string
	}{
		{
			name:      "unregistered tag",
			tag:       "olivares.unknown.v1\n",
			raw:       []byte("irrelevant"),
			wantIsErr: ErrUnknownTag,
		},
		{
			name:    "non-gzip stream",
			tag:     TagDDILBundle,
			raw:     []byte("not gzip bytes"),
			wantSub: "not a gzip bundle",
		},
		{
			name: "missing manifest.json",
			tag:  TagDDILBundle,
			raw: buildRawTarGz(t, []tarEntrySpec{
				{name: "manifest.json.sig", body: sig},
			}),
			wantSub: "missing manifest.json",
		},
		{
			name: "missing manifest.json.sig",
			tag:  TagDDILBundle,
			raw: buildRawTarGz(t, []tarEntrySpec{
				{name: "manifest.json", body: mb},
			}),
			wantSub: "missing manifest.json",
		},
		{
			name: "non-regular tar entry rejected",
			tag:  TagDDILBundle,
			raw: buildRawTarGz(t, []tarEntrySpec{
				{name: "subdir", typeflag: tar.TypeDir},
			}),
			wantSub: "not a regular file",
		},
		{
			name: "duplicate tar payload entry rejected",
			tag:  TagDDILBundle,
			raw: buildRawTarGz(t, []tarEntrySpec{
				{name: "manifest.json", body: mb},
				{name: "manifest.json.sig", body: sig},
				{name: "a.txt", body: goodBody},
				{name: "a.txt", body: goodBody},
			}),
			wantSub: "duplicate entry",
		},
		{
			name: "undeclared smuggled payload rejected",
			tag:  TagDDILBundle,
			raw: buildRawTarGz(t, []tarEntrySpec{
				{name: "manifest.json", body: mb},
				{name: "manifest.json.sig", body: sig},
				{name: "a.txt", body: goodBody},
				{name: "extra.txt", body: []byte("smuggled")},
			}),
			wantSub: "undeclared payload",
		},
		{
			name: "declared payload omitted from tar rejected",
			tag:  TagDDILBundle,
			raw: buildRawTarGz(t, []tarEntrySpec{
				{name: "manifest.json", body: mb},
				{name: "manifest.json.sig", body: sig},
			}),
			wantSub: "omits it",
		},
		{
			name: "payload size mismatch rejected",
			tag:  TagDDILBundle,
			raw: buildRawTarGz(t, []tarEntrySpec{
				{name: "manifest.json", body: mb},
				{name: "manifest.json.sig", body: sig},
				{name: "a.txt", body: []byte("short")},
			}),
			wantSub: "size",
		},
		{
			name: "payload digest mismatch with identical size rejected",
			tag:  TagDDILBundle,
			raw: buildRawTarGz(t, []tarEntrySpec{
				{name: "manifest.json", body: mb},
				{name: "manifest.json.sig", body: sig},
				{name: "a.txt", body: []byte("HELLO-payload")},
			}),
			wantSub: "digest mismatch",
		},
		{
			name: "malformed expires timestamp rejected",
			tag:  TagDDILBundle,
			raw: buildRawTarGz(t, []tarEntrySpec{
				{name: "manifest.json", body: badExpMB},
				{name: "manifest.json.sig", body: badExpSig},
				{name: "a.txt", body: goodBody},
			}),
			wantSub: "not an RFC3339 time",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Read(bytes.NewReader(tc.raw), tc.tag, pub, testTime)
			if err == nil {
				t.Fatal("expected Read error, got nil")
			}
			if tc.wantIsErr != nil && !errors.Is(err, tc.wantIsErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantIsErr)
			}
			if tc.wantSub != "" && !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("err = %q, want substring %q", err.Error(), tc.wantSub)
			}
		})
	}
}

func TestParseManifestValidation(t *testing.T) {
	validHex := strings.Repeat("a", 64)
	upperHex := strings.Repeat("A", 64)

	cases := []struct {
		name    string
		raw     string
		wantErr string
	}{
		{
			name:    "invalid JSON",
			raw:     `{bad`,
			wantErr: "not valid JSON",
		},
		{
			name:    "unknown field disallowed",
			raw:     `{"schema_version":1,"kind":"ddil","created_at":"2026-07-09T12:00:00Z","extra":true,"entries":[]}`,
			wantErr: "not valid JSON",
		},
		{
			name:    "unsupported schema version",
			raw:     `{"schema_version":2,"kind":"ddil","created_at":"2026-07-09T12:00:00Z","entries":[]}`,
			wantErr: "unsupported",
		},
		{
			name:    "blank kind",
			raw:     `{"schema_version":1,"kind":"   ","created_at":"2026-07-09T12:00:00Z","entries":[]}`,
			wantErr: "no kind",
		},
		{
			name:    "invalid created_at",
			raw:     `{"schema_version":1,"kind":"ddil","created_at":"yesterday","entries":[]}`,
			wantErr: "not an RFC3339 time",
		},
		{
			name:    "duplicate manifest entry",
			raw:     `{"schema_version":1,"kind":"ddil","created_at":"2026-07-09T12:00:00Z","entries":[{"name":"a.txt","sha256":"` + validHex + `","size":1},{"name":"a.txt","sha256":"` + validHex + `","size":1}]}`,
			wantErr: "duplicated",
		},
		{
			name:    "non-hex sha256",
			raw:     `{"schema_version":1,"kind":"ddil","created_at":"2026-07-09T12:00:00Z","entries":[{"name":"a.txt","sha256":"` + strings.Repeat("z", 64) + `","size":1}]}`,
			wantErr: "non-SHA-256",
		},
		{
			name:    "short sha256",
			raw:     `{"schema_version":1,"kind":"ddil","created_at":"2026-07-09T12:00:00Z","entries":[{"name":"a.txt","sha256":"abcd","size":1}]}`,
			wantErr: "non-SHA-256",
		},
		{
			name:    "negative entry size",
			raw:     `{"schema_version":1,"kind":"ddil","created_at":"2026-07-09T12:00:00Z","entries":[{"name":"a.txt","sha256":"` + validHex + `","size":-1}]}`,
			wantErr: "negative size",
		},
		{
			name: "uppercase sha256 normalized to lowercase",
			raw:  `{"schema_version":1,"kind":"ddil","created_at":"2026-07-09T12:00:00Z","entries":[{"name":"a.txt","sha256":"` + upperHex + `","size":0}]}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, err := parseManifest([]byte(tc.raw))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("parseManifest err = %v, want substring %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseManifest unexpected err: %v", err)
			}
			if len(m.Entries) == 1 && m.Entries[0].SHA256 != validHex {
				t.Fatalf("SHA256 = %q, want lowercase %q", m.Entries[0].SHA256, validHex)
			}
		})
	}
}

func TestVerifyAndTagPrefixCollisionEdgeCases(t *testing.T) {
	pub, _ := testKey(t)
	if err := Verify(TagDDILBundle, []byte("x"), []byte("short-sig"), pub); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("short sig err = %v, want ErrBadSignature", err)
	}

	collisionCases := []struct {
		name  string
		tags  []string
		wantA string
		wantB string
	}{
		{name: "empty", tags: nil},
		{name: "single", tags: []string{"a\n"}},
		{name: "disjoint", tags: []string{"a\n", "b\n", "ab\n"}},
		{name: "prefix collision", tags: []string{"olivares.v1", "olivares.v1.extra"}, wantA: "olivares.v1", wantB: "olivares.v1.extra"},
		{name: "duplicate collision", tags: []string{"dup\n", "dup\n"}, wantA: "dup\n", wantB: "dup\n"},
	}
	for _, tc := range collisionCases {
		t.Run(tc.name, func(t *testing.T) {
			gotA, gotB := TagPrefixCollision(tc.tags)
			if gotA != tc.wantA || gotB != tc.wantB {
				t.Fatalf("TagPrefixCollision(%v) = (%q, %q), want (%q, %q)", tc.tags, gotA, gotB, tc.wantA, tc.wantB)
			}
		})
	}

	hexCases := []struct {
		in   string
		want bool
	}{
		{"", false},
		{"0123456789abcdef", true},
		{"0123456789ABCDEF", false},
		{"0123g", false},
	}
	for _, tc := range hexCases {
		if got := isHex(tc.in); got != tc.want {
			t.Errorf("isHex(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
