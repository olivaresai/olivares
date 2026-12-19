// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package azurekeyvault

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestRecordCallerPrecedence(t *testing.T) {
	tests := []struct {
		name     string
		identity string
		want     string
	}{
		{
			name:     "empty identity",
			identity: "",
			want:     "",
		},
		{
			name:     "malformed json",
			identity: "{not-json",
			want:     "",
		},
		{
			name:     "appid wins over oid and upn",
			identity: `{"claim":{"appid":"app-1","oid":"oid-1","upn":"alice@example.com"}}`,
			want:     "app-1",
		},
		{
			name:     "full objectidentifier schema claim",
			identity: `{"claim":{"http://schemas.microsoft.com/identity/claims/objectidentifier":"oid-full","oid":"oid-short"}}`,
			want:     "oid-full",
		},
		{
			name:     "short oid fallback",
			identity: `{"claim":{"oid":"oid-short","upn":"alice@example.com"}}`,
			want:     "oid-short",
		},
		{
			name:     "full upn schema claim",
			identity: `{"claim":{"http://schemas.xmlsoap.org/ws/2005/05/identity/claims/upn":"bob@example.com","upn":"short@example.com"}}`,
			want:     "bob@example.com",
		},
		{
			name:     "short upn fallback",
			identity: `{"claim":{"upn":"short@example.com"}}`,
			want:     "short@example.com",
		},
		{
			name:     "managed hsm stringified identity",
			identity: `"{\"claim\":{\"appid\":\"hsm-app-id\"}}"`,
			want:     "hsm-app-id",
		},
		{
			name:     "non-string claim ignored",
			identity: `{"claim":{"appid":12345,"upn":"fallback@example.com"}}`,
			want:     "fallback@example.com",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := record{Identity: json.RawMessage(tt.identity)}
			if got := r.caller(); got != tt.want {
				t.Errorf("caller() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestClassifyOperation(t *testing.T) {
	tests := []struct {
		op       string
		wantKind string
		wantMode model.AccessMode
		wantOK   bool
	}{
		{"VaultGet", resourceVlt, model.ModeRead, true},
		{"VaultPut", resourceVlt, model.ModeWrite, true},
		{"VaultFutureOp", resourceVlt, model.ModeUnknown, true},
		{"KeySign", resourceKey, model.ModeRead, true},
		{"KeyRotate", resourceKey, model.ModeWrite, true},
		{"KeyCustomOp", resourceKey, model.ModeUnknown, true},
		{"SecretGet", resourceSec, model.ModeRead, true},
		{"SecretSet", resourceSec, model.ModeWrite, true},
		{"SecretCustomOp", resourceSec, model.ModeUnknown, true},
		{"CertificateList", resourceCert, model.ModeRead, true},
		{"CertificateImport", resourceCert, model.ModeWrite, true},
		{"CertificateFutureOp", resourceCert, model.ModeUnknown, true},
		{"Authentication", "", model.ModeUnknown, false},
		{"", "", model.ModeUnknown, false},
	}

	for _, tt := range tests {
		t.Run(tt.op, func(t *testing.T) {
			kind, mode, ok := classify(record{OperationName: tt.op})
			if kind != tt.wantKind || mode != tt.wantMode || ok != tt.wantOK {
				t.Errorf("classify(%q) = (%q, %v, %v), want (%q, %v, %v)",
					tt.op, kind, mode, ok, tt.wantKind, tt.wantMode, tt.wantOK)
			}
		})
	}
}

func TestObjectRefAndStripQuery(t *testing.T) {
	tests := []struct {
		name string
		rec  record
		want string
	}{
		{
			name: "top-level id strips query string",
			rec: record{
				ID:         "https://v1.vault.azure.net/secrets/db-pass?api-version=7.4&sig=redacted",
				Properties: properties{ID: "https://v1.vault.azure.net/secrets/other"},
				ResourceID: "/SUBSCRIPTIONS/ABC/VAULTS/V1",
			},
			want: "https://v1.vault.azure.net/secrets/db-pass",
		},
		{
			name: "properties id strips fragment",
			rec: record{
				Properties: properties{ID: "https://v1.vault.azure.net/keys/signing#v1"},
				ResourceID: "/SUBSCRIPTIONS/ABC/VAULTS/V1",
			},
			want: "https://v1.vault.azure.net/keys/signing",
		},
		{
			name: "falls back to lowercased resourceId",
			rec: record{
				ResourceID: "  /SUBSCRIPTIONS/ABC/RESOURCEGROUPS/RG/VAULTS/V1  ",
			},
			want: "/subscriptions/abc/resourcegroups/rg/vaults/v1",
		},
		{
			name: "falls back to _ResourceId when resourceId empty",
			rec: record{
				ResourceIDAlt: "/SUBSCRIPTIONS/XYZ/VAULTS/V2",
			},
			want: "/subscriptions/xyz/vaults/v2",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.rec.objectRef(); got != tt.want {
				t.Errorf("objectRef() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRecordsFromBytesShapes(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		wantLen int
	}{
		{
			name:    "records wrapper object",
			payload: `{"records":[{"operationName":"SecretGet"},{"operationName":"KeySign"}]}`,
			wantLen: 2,
		},
		{
			name:    "json array",
			payload: `[{"operationName":"VaultGet"}]`,
			wantLen: 1,
		},
		{
			name: "ndjson with blank and invalid lines",
			payload: "\n" +
				`{"operationName":"SecretGet"}` + "\n" +
				`not-json` + "\n" +
				`{"operationName":""}` + "\n" +
				`{"operationName":"KeyCreate"}` + "\n",
			wantLen: 2,
		},
		{
			name:    "single multiline json object",
			payload: "{\n  \"operationName\": \"CertificateGet\"\n}",
			wantLen: 1,
		},
		{
			name:    "empty or invalid input",
			payload: `{}`,
			wantLen: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := recordsFromBytes([]byte(tt.payload))
			if len(got) != tt.wantLen {
				t.Errorf("len(recordsFromBytes) = %d, want %d", len(got), tt.wantLen)
			}
		})
	}
}

func TestParseTime(t *testing.T) {
	tests := []struct {
		in     string
		wantOK bool
		want   time.Time
	}{
		{
			in:     "2026-06-15T10:20:30.123456Z",
			wantOK: true,
			want:   time.Date(2026, 6, 15, 10, 20, 30, 123456000, time.UTC),
		},
		{
			in:     " 2026-06-15T12:20:30+02:00 ",
			wantOK: true,
			want:   time.Date(2026, 6, 15, 10, 20, 30, 0, time.UTC),
		},
		{
			in:     "not-a-timestamp",
			wantOK: false,
		},
		{
			in:     "",
			wantOK: false,
		},
	}

	for _, tt := range tests {
		got, ok := parseTime(tt.in)
		if ok != tt.wantOK {
			t.Errorf("parseTime(%q) ok = %v, want %v", tt.in, ok, tt.wantOK)
			continue
		}
		if ok && !got.Equal(tt.want) {
			t.Errorf("parseTime(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}
