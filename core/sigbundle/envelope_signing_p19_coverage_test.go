// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sigbundle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func p19Keypair(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("keygen: %v", err)
	}
	return pub, priv
}

func p19TarGz(t *testing.T, entries []struct {
	name     string
	body     []byte
	typeflag byte
}) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		tf := e.typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		hdr := &tar.Header{Name: e.name, Mode: 0o600, Size: int64(len(e.body)), Typeflag: tf}
		if tf == tar.TypeDir {
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("WriteHeader %q: %v", e.name, err)
		}
		if tf == tar.TypeReg {
			if _, err := tw.Write(e.body); err != nil {
				t.Fatalf("Write %q: %v", e.name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("tar close: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func TestSigningAndVerifyErrorsP19(t *testing.T) {
	t.Parallel()

	pub, priv := p19Keypair(t)
	otherPub, _ := p19Keypair(t)
	payload := []byte("hello-sigbundle")

	in := SigningInput(TagReporting, payload)
	if !bytes.HasPrefix(in, []byte(TagReporting)) || !bytes.HasSuffix(in, payload) {
		t.Fatalf("unexpected SigningInput: %q", in)
	}

	t.Run("SigningInput panics on unregistered tag", func(t *testing.T) {
		t.Parallel()
		defer func() {
			if r := recover(); r == nil {
				t.Fatal("expected panic for unregistered tag")
			}
		}()
		_ = SigningInput("unregistered.v1\n", payload)
	})

	sig := Sign(TagReporting, payload, priv)
	if err := Verify(TagReporting, payload, sig, pub); err != nil {
		t.Fatalf("Verify valid: %v", err)
	}

	verifyCases := []struct {
		name    string
		tag     string
		payload []byte
		sig     []byte
		pub     ed25519.PublicKey
		want    error
	}{
		{"unknown tag", "unknown.v1\n", payload, sig, pub, ErrUnknownTag},
		{"nil public key", TagReporting, payload, sig, nil, ErrNoKey},
		{"short public key", TagReporting, payload, sig, ed25519.PublicKey("short"), ErrNoKey},
		{"short signature", TagReporting, payload, []byte("short"), pub, ErrBadSignature},
		{"wrong key", TagReporting, payload, sig, otherPub, ErrBadSignature},
		{"tampered payload", TagReporting, []byte("tampered"), sig, pub, ErrBadSignature},
		{"wrong domain tag", TagDDILBundle, payload, sig, pub, ErrBadSignature},
	}
	for _, tc := range verifyCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := Verify(tc.tag, tc.payload, tc.sig, tc.pub)
			if !errors.Is(err, tc.want) {
				t.Fatalf("Verify(%s) = %v, want %v", tc.name, err, tc.want)
			}
		})
	}

	if a, b := TagPrefixCollision(Tags); a != "" || b != "" {
		t.Fatalf("registered Tags have prefix collision: %q vs %q", a, b)
	}
	if a, b := TagPrefixCollision([]string{"a.v1", "a.v1.extra"}); a != "a.v1" || b != "a.v1.extra" {
		t.Fatalf("expected prefix collision, got (%q, %q)", a, b)
	}
}

func TestWriteAndReadRoundTripP19(t *testing.T) {
	t.Parallel()

	pub, priv := p19Keypair(t)
	created := time.Date(2026, 8, 10, 9, 0, 0, 0, time.UTC)
	expires := created.Add(2 * time.Hour)

	var buf bytes.Buffer
	err := Write(&buf, TagReporting, "report", created, &expires, "release notes", []Payload{
		{Name: "b.txt", Body: []byte("second")},
		{Name: "a.txt", Body: []byte("first")},
	}, priv)
	if err != nil {
		t.Fatalf("Write: %v", err)
	}

	opened, err := Read(bytes.NewReader(buf.Bytes()), TagReporting, pub, created.Add(time.Hour))
	if err != nil {
		t.Fatalf("Read before expiry: %v", err)
	}
	if opened.Manifest.Kind != "report" || opened.Manifest.Notes != "release notes" {
		t.Fatalf("unexpected manifest: %+v", opened.Manifest)
	}
	if len(opened.Manifest.Entries) != 2 || opened.Manifest.Entries[0].Name != "a.txt" || opened.Manifest.Entries[1].Name != "b.txt" {
		t.Fatalf("entries not sorted: %+v", opened.Manifest.Entries)
	}
	if string(opened.Payloads["a.txt"]) != "first" || string(opened.Payloads["b.txt"]) != "second" {
		t.Fatalf("unexpected payloads: %v", opened.Payloads)
	}

	if _, err := Read(bytes.NewReader(buf.Bytes()), TagReporting, pub, expires.Add(time.Second)); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("expected expired error, got %v", err)
	}
}

func TestWriteValidationErrorsP19(t *testing.T) {
	t.Parallel()

	_, priv := p19Keypair(t)
	created := time.Date(2026, 8, 10, 9, 0, 0, 0, time.UTC)

	cases := []struct {
		name     string
		tag      string
		priv     ed25519.PrivateKey
		payloads []Payload
		wantErr  error
	}{
		{"unknown tag", "bad.tag\n", priv, nil, ErrUnknownTag},
		{"invalid private key", TagReporting, ed25519.PrivateKey("bad"), nil, nil},
		{"duplicate payload name", TagReporting, priv, []Payload{{Name: "a.txt"}, {Name: "a.txt"}}, nil},
		{"empty entry name", TagReporting, priv, []Payload{{Name: ""}}, nil},
		{"reserved manifest.json", TagReporting, priv, []Payload{{Name: "manifest.json"}}, nil},
		{"reserved manifest.json.sig", TagReporting, priv, []Payload{{Name: "manifest.json.sig"}}, nil},
		{"backslash entry", TagReporting, priv, []Payload{{Name: `dir\file.txt`}}, nil},
		{"absolute entry", TagReporting, priv, []Payload{{Name: "/etc/passwd"}}, nil},
		{"unclean entry", TagReporting, priv, []Payload{{Name: "a//b.txt"}}, nil},
		{"traversal entry", TagReporting, priv, []Payload{{Name: "../escape.txt"}}, nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			err := Write(&buf, tc.tag, "report", created, nil, "", tc.payloads, tc.priv)
			if err == nil {
				t.Fatalf("expected Write error for %s", tc.name)
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("Write(%s) err = %v, want %v", tc.name, err, tc.wantErr)
			}
		})
	}
}

func TestReadTamperingAndMalformedTarP19(t *testing.T) {
	t.Parallel()

	pub, priv := p19Keypair(t)
	now := time.Date(2026, 8, 10, 9, 0, 0, 0, time.UTC)

	if _, err := Read(bytes.NewReader(nil), "unknown\n", pub, now); !errors.Is(err, ErrUnknownTag) {
		t.Fatalf("Read unknown tag = %v, want ErrUnknownTag", err)
	}
	if _, err := Read(bytes.NewReader([]byte("not gzip")), TagReporting, pub, now); err == nil {
		t.Fatal("expected error for non-gzip input")
	}

	t.Run("non-regular tar entry rejected", func(t *testing.T) {
		t.Parallel()
		raw := p19TarGz(t, []struct {
			name     string
			body     []byte
			typeflag byte
		}{
			{name: "dir/", typeflag: tar.TypeDir},
		})
		if _, err := Read(bytes.NewReader(raw), TagReporting, pub, now); err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("expected non-regular file error, got %v", err)
		}
	})

	t.Run("missing signature rejected", func(t *testing.T) {
		t.Parallel()
		raw := p19TarGz(t, []struct {
			name     string
			body     []byte
			typeflag byte
		}{
			{name: "manifest.json", body: []byte(`{}`)},
		})
		if _, err := Read(bytes.NewReader(raw), TagReporting, pub, now); err == nil || !strings.Contains(err.Error(), "missing") {
			t.Fatalf("expected missing manifest/sig error, got %v", err)
		}
	})

	t.Run("undeclared payload rejected", func(t *testing.T) {
		t.Parallel()
		mBytes, _ := json.Marshal(Manifest{
			SchemaVersion: ManifestSchemaVersion,
			Kind:          "report",
			CreatedAt:     now.Format(time.RFC3339),
			Entries:       []Entry{},
		})
		sig := Sign(TagReporting, mBytes, priv)
		raw := p19TarGz(t, []struct {
			name     string
			body     []byte
			typeflag byte
		}{
			{name: "manifest.json", body: mBytes},
			{name: "manifest.json.sig", body: sig},
			{name: "extra.bin", body: []byte("smuggled")},
		})
		if _, err := Read(bytes.NewReader(raw), TagReporting, pub, now); err == nil || !strings.Contains(err.Error(), "undeclared") {
			t.Fatalf("expected undeclared payload error, got %v", err)
		}
	})

	t.Run("digest mismatch rejected", func(t *testing.T) {
		t.Parallel()
		body := []byte("original")
		sum := sha256.Sum256(body)
		mBytes, _ := json.Marshal(Manifest{
			SchemaVersion: ManifestSchemaVersion,
			Kind:          "report",
			CreatedAt:     now.Format(time.RFC3339),
			Entries: []Entry{{
				Name:   "data.txt",
				SHA256: hex.EncodeToString(sum[:]),
				Size:   int64(len(body)),
			}},
		})
		sig := Sign(TagReporting, mBytes, priv)
		raw := p19TarGz(t, []struct {
			name     string
			body     []byte
			typeflag byte
		}{
			{name: "manifest.json", body: mBytes},
			{name: "manifest.json.sig", body: sig},
			{name: "data.txt", body: []byte("tampered")},
		})
		if _, err := Read(bytes.NewReader(raw), TagReporting, pub, now); err == nil || !strings.Contains(err.Error(), "digest mismatch") {
			t.Fatalf("expected digest mismatch error, got %v", err)
		}
	})
}

func TestParseManifestAndHelpersP19(t *testing.T) {
	t.Parallel()

	validDigest := strings.Repeat("A", 64)
	validJSON := `{"schema_version":1,"kind":"report","created_at":"2026-08-10T09:00:00Z","entries":[{"name":"a.txt","sha256":"` + validDigest + `","size":0}]}`
	m, err := parseManifest([]byte(validJSON))
	if err != nil {
		t.Fatalf("parseManifest valid: %v", err)
	}
	if m.Entries[0].SHA256 != strings.ToLower(validDigest) {
		t.Fatalf("SHA256 not normalized to lowercase: %q", m.Entries[0].SHA256)
	}

	badCases := []struct {
		name string
		raw  string
	}{
		{"invalid json", `{`},
		{"unknown field", `{"schema_version":1,"kind":"r","created_at":"2026-08-10T09:00:00Z","extra":1}`},
		{"unsupported version", `{"schema_version":2,"kind":"r","created_at":"2026-08-10T09:00:00Z"}`},
		{"blank kind", `{"schema_version":1,"kind":" ","created_at":"2026-08-10T09:00:00Z"}`},
		{"bad created_at", `{"schema_version":1,"kind":"r","created_at":"yesterday"}`},
		{"duplicate entry", `{"schema_version":1,"kind":"r","created_at":"2026-08-10T09:00:00Z","entries":[{"name":"a","sha256":"` + strings.Repeat("a", 64) + `","size":1},{"name":"a","sha256":"` + strings.Repeat("a", 64) + `","size":1}]}`},
		{"bad digest length", `{"schema_version":1,"kind":"r","created_at":"2026-08-10T09:00:00Z","entries":[{"name":"a","sha256":"abcd","size":1}]}`},
		{"non-hex digest", `{"schema_version":1,"kind":"r","created_at":"2026-08-10T09:00:00Z","entries":[{"name":"a","sha256":"` + strings.Repeat("z", 64) + `","size":1}]}`},
		{"negative size", `{"schema_version":1,"kind":"r","created_at":"2026-08-10T09:00:00Z","entries":[{"name":"a","sha256":"` + strings.Repeat("a", 64) + `","size":-1}]}`},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := parseManifest([]byte(tc.raw)); err == nil {
				t.Fatalf("parseManifest(%s) expected error", tc.name)
			}
		})
	}

	if isHex("") || isHex("xyz") || !isHex("0123456789abcdef") {
		t.Fatal("unexpected isHex result")
	}
}
