// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/license"
	"github.com/olivaresai/olivares/core/license/activation"
)

func TestNewRepairLicenseOwnerCmdAndAllowlistInvariants(t *testing.T) {
	cmd := newRepairLicenseOwnerCmd()
	if cmd.Use != "__repair-license-owner" {
		t.Errorf("Use = %q, want __repair-license-owner", cmd.Use)
	}
	if !cmd.Hidden {
		t.Error("Hidden = false, want true")
	}
	if cmd.Flags().Lookup("data-dir") == nil {
		t.Error("missing --data-dir flag")
	}
	cmd.SetArgs([]string{"extra"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("expected positional argument to be rejected")
	}

	if len(repairLicenseEntries) == 0 {
		t.Fatal("repairLicenseEntries must not be empty")
	}
	for _, entry := range repairLicenseEntries {
		if entry.name == "" {
			t.Errorf("entry %+v has empty name", entry)
		}
		if entry.emptyOnly {
			if entry.maxBytes != 0 {
				t.Errorf("emptyOnly entry %q has non-zero maxBytes=%d", entry.name, entry.maxBytes)
			}
		} else {
			if entry.maxBytes <= 0 {
				t.Errorf("non-empty entry %q has non-positive maxBytes=%d", entry.name, entry.maxBytes)
			}
			if entry.validate == nil {
				t.Errorf("non-empty entry %q has nil validator", entry.name)
			}
		}
	}
}

func makeRepairTestEnvelope(t *testing.T, payload []byte, sigLen int) []byte {
	t.Helper()
	sig := bytes.Repeat([]byte{0x42}, sigLen)
	return []byte(base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(sig))
}

func TestValidateLicenseKeyEnvelopeCoverage(t *testing.T) {
	v3Payload, err := json.Marshal(map[string]any{
		"schema": license.CredentialSchemaV3,
		"sub":    "org-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	v1Payload, err := json.Marshal(map[string]any{
		"licensee":  "Acme Corp",
		"issued_at": "2026-01-01T00:00:00Z",
	})
	if err != nil {
		t.Fatal(err)
	}
	wrongSchemaPayload, err := json.Marshal(map[string]any{
		"schema": "olivares.other.schema.v1",
	})
	if err != nil {
		t.Fatal(err)
	}
	blankLicenseePayload, err := json.Marshal(map[string]any{
		"licensee":  "   ",
		"issued_at": "2026-01-01T00:00:00Z",
	})
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		data []byte
		want bool
	}{
		{
			name: "valid v3 credential envelope with surrounding newline",
			data: append(append([]byte(" "), makeRepairTestEnvelope(t, v3Payload, ed25519.SignatureSize)...), '\n'),
			want: true,
		},
		{
			name: "valid flat v1/v2 envelope",
			data: makeRepairTestEnvelope(t, v1Payload, ed25519.SignatureSize),
			want: true,
		},
		{
			name: "empty input",
			data: []byte("   "),
			want: false,
		},
		{
			name: "plain json install manifest is rejected",
			data: []byte(`{"licensee":"Acme","issued_at":"2026-01-01T00:00:00Z"}`),
			want: false,
		},
		{
			name: "extra dot separator is rejected",
			data: append(makeRepairTestEnvelope(t, v3Payload, ed25519.SignatureSize), []byte(".extra")...),
			want: false,
		},
		{
			name: "signature wrong length is rejected",
			data: makeRepairTestEnvelope(t, v3Payload, ed25519.SignatureSize-1),
			want: false,
		},
		{
			name: "invalid base64 signature is rejected",
			data: []byte(base64.RawURLEncoding.EncodeToString(v3Payload) + ".***invalid***"),
			want: false,
		},
		{
			name: "invalid base64 payload is rejected",
			data: []byte("***invalid***." + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, ed25519.SignatureSize))),
			want: false,
		},
		{
			name: "empty json object is rejected",
			data: makeRepairTestEnvelope(t, []byte(`{}`), ed25519.SignatureSize),
			want: false,
		},
		{
			name: "non-object json payload is rejected",
			data: makeRepairTestEnvelope(t, []byte(`["a","b"]`), ed25519.SignatureSize),
			want: false,
		},
		{
			name: "unrelated schema field is rejected",
			data: makeRepairTestEnvelope(t, wrongSchemaPayload, ed25519.SignatureSize),
			want: false,
		},
		{
			name: "flat envelope with blank licensee is rejected",
			data: makeRepairTestEnvelope(t, blankLicenseePayload, ed25519.SignatureSize),
			want: false,
		},
		{
			name: "flat envelope missing issued_at is rejected",
			data: makeRepairTestEnvelope(t, []byte(`{"licensee":"Acme"}`), ed25519.SignatureSize),
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := validateLicenseKeyEnvelope(tc.data); got != tc.want {
				t.Errorf("validateLicenseKeyEnvelope() = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestValidateJSONSchemaAndActivationManifest(t *testing.T) {
	schemaCases := []struct {
		name       string
		data       string
		wantSchema string
		want       bool
	}{
		{name: "matching schema", data: `{"schema":"olivares.test.v1","extra":1}`, wantSchema: "olivares.test.v1", want: true},
		{name: "mismatched schema", data: `{"schema":"olivares.test.v2"}`, wantSchema: "olivares.test.v1", want: false},
		{name: "missing schema", data: `{"version":"1"}`, wantSchema: "olivares.test.v1", want: false},
		{name: "malformed json", data: `{bad`, wantSchema: "olivares.test.v1", want: false},
	}
	for _, tc := range schemaCases {
		t.Run("schema/"+tc.name, func(t *testing.T) {
			if got := validateJSONSchema([]byte(tc.data), tc.wantSchema); got != tc.want {
				t.Errorf("validateJSONSchema() = %t, want %t", got, tc.want)
			}
		})
	}

	manifestCases := []struct {
		name string
		data string
		want bool
	}{
		{name: "valid activation manifest", data: `{"version":"` + activationManifestVersion + `","entries":[]}`, want: true},
		{name: "rejects unexpected schema field", data: `{"schema":"other","version":"` + activationManifestVersion + `"}`, want: false},
		{name: "rejects wrong version", data: `{"version":"wrong.v1"}`, want: false},
		{name: "rejects invalid json", data: `not-json`, want: false},
	}
	for _, tc := range manifestCases {
		t.Run("manifest/"+tc.name, func(t *testing.T) {
			if got := validateActivationManifestJSON([]byte(tc.data)); got != tc.want {
				t.Errorf("validateActivationManifestJSON() = %t, want %t", got, tc.want)
			}
		})
	}
}

func makeRepairChannelToken(t *testing.T, claims activation.ChannelTokenClaims, sigLen int) []byte {
	t.Helper()
	raw, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	sig := bytes.Repeat([]byte{0x11}, sigLen)
	return []byte(activation.ChannelTokenPrefix + base64.RawURLEncoding.EncodeToString(raw) + "." + base64.RawURLEncoding.EncodeToString(sig))
}

func TestValidateChannelCredentialTokenCoverage(t *testing.T) {
	validClaims := activation.ChannelTokenClaims{
		Version:   2,
		Subject:   "inst_abc123",
		LicenseID: "lic_xyz789",
	}

	cases := []struct {
		name string
		data []byte
		want bool
	}{
		{
			name: "valid och2 channel token with trailing newline",
			data: append(makeRepairChannelToken(t, validClaims, ed25519.SignatureSize), '\n'),
			want: true,
		},
		{
			name: "empty token",
			data: []byte(""),
			want: false,
		},
		{
			name: "missing prefix",
			data: []byte("other." + string(makeRepairTestEnvelope(t, []byte(`{"v":2,"sub":"inst_1","lic":"l1"}`), ed25519.SignatureSize))),
			want: false,
		},
		{
			name: "exceeds 2048 bytes",
			data: []byte(activation.ChannelTokenPrefix + strings.Repeat("a", 2050)),
			want: false,
		},
		{
			name: "wrong signature size",
			data: makeRepairChannelToken(t, validClaims, 32),
			want: false,
		},
		{
			name: "extra dot in signature",
			data: append(makeRepairChannelToken(t, validClaims, ed25519.SignatureSize), []byte(".extra")...),
			want: false,
		},
		{
			name: "wrong claims version",
			data: makeRepairChannelToken(t, activation.ChannelTokenClaims{Version: 1, Subject: "inst_1", LicenseID: "lic_1"}, ed25519.SignatureSize),
			want: false,
		},
		{
			name: "subject without inst_ prefix",
			data: makeRepairChannelToken(t, activation.ChannelTokenClaims{Version: 2, Subject: "user_1", LicenseID: "lic_1"}, ed25519.SignatureSize),
			want: false,
		},
		{
			name: "blank license id",
			data: makeRepairChannelToken(t, activation.ChannelTokenClaims{Version: 2, Subject: "inst_1", LicenseID: "  "}, ed25519.SignatureSize),
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := validateChannelCredentialToken(tc.data); got != tc.want {
				t.Errorf("validateChannelCredentialToken() = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestValidateFingerprintTimestampTokenAndBoundedRead(t *testing.T) {
	t.Run("validateHexFingerprint", func(t *testing.T) {
		cases := []struct {
			name string
			in   string
			want bool
		}{
			{name: "valid 64 lowercase hex chars", in: strings.Repeat("a", 64) + "\n", want: true},
			{name: "valid 64 uppercase hex chars", in: strings.Repeat("F", 64), want: true},
			{name: "63 chars too short", in: strings.Repeat("a", 63), want: false},
			{name: "65 chars too long", in: strings.Repeat("a", 65), want: false},
			{name: "non-hex character", in: strings.Repeat("a", 63) + "g", want: false},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := validateHexFingerprint([]byte(tc.in)); got != tc.want {
					t.Errorf("validateHexFingerprint() = %t, want %t", got, tc.want)
				}
			})
		}
	})

	t.Run("validateDoorbellTimestamp", func(t *testing.T) {
		cases := []struct {
			name string
			in   string
			want bool
		}{
			{name: "empty file is valid", in: "", want: true},
			{name: "whitespace only is valid", in: " \n\t ", want: true},
			{name: "valid RFC3339Nano timestamp", in: "2026-06-15T12:34:56.789012345Z\n", want: true},
			{name: "invalid date format", in: "2026/06/15 12:34:56", want: false},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := validateDoorbellTimestamp([]byte(tc.in)); got != tc.want {
					t.Errorf("validateDoorbellTimestamp(%q) = %t, want %t", tc.in, got, tc.want)
				}
			})
		}
	})

	t.Run("validateOpaqueToken", func(t *testing.T) {
		cases := []struct {
			name string
			in   string
			want bool
		}{
			{name: "valid 16-byte token", in: "AbCdEf0123456789", want: true},
			{name: "valid token with url/base64 symbols and trailing padding", in: "tok_abc-123.xyz~+/==", want: true},
			{name: "15 bytes too short", in: "AbCdEf012345678", want: false},
			{name: "over 4096 bytes", in: strings.Repeat("x", 4097), want: false},
			{name: "padding in middle rejected", in: "AbCdEf01=23456789", want: false},
			{name: "space inside token rejected", in: "AbCdEf01 23456789", want: false},
			{name: "json braces rejected", in: `{"token":"abcdefghijklmnop"}`, want: false},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := validateOpaqueToken([]byte(tc.in)); got != tc.want {
					t.Errorf("validateOpaqueToken() = %t, want %t", got, tc.want)
				}
			})
		}
	})

	t.Run("readBoundedFD", func(t *testing.T) {
		got, ok := readBoundedFD(strings.NewReader("12345"), 5)
		if !ok || string(got) != "12345" {
			t.Errorf("exact bound: got (%q, %t), want (\"12345\", true)", string(got), ok)
		}
		if _, ok := readBoundedFD(strings.NewReader("123456"), 5); ok {
			t.Error("over bound returned ok=true, want false")
		}
		if _, ok := readBoundedFD(repairTestErrReader{err: errors.New("io fail")}, 16); ok {
			t.Error("reader error returned ok=true, want false")
		}
	})
}

type repairTestErrReader struct{ err error }

func (r repairTestErrReader) Read([]byte) (int, error) { return 0, r.err }
