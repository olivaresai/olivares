// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gcpkms

import (
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestClassifyGCPMethods(t *testing.T) {
	tests := []struct {
		name     string
		service  string
		method   string
		wantKind string
		wantMode model.AccessMode
		wantOK   bool
	}{
		{
			name:     "kms full method read",
			service:  kmsServiceName,
			method:   kmsMethodPrefix + "AsymmetricSign",
			wantKind: resourceKMSKey,
			wantMode: model.ModeRead,
			wantOK:   true,
		},
		{
			name:     "kms short method write",
			service:  kmsServiceName,
			method:   "DestroyCryptoKeyVersion",
			wantKind: resourceKMSKey,
			wantMode: model.ModeWrite,
			wantOK:   true,
		},
		{
			name:     "kms unrecognized method returns ModeUnknown",
			service:  kmsServiceName,
			method:   kmsMethodPrefix + "FutureKMSMethod",
			wantKind: resourceKMSKey,
			wantMode: model.ModeUnknown,
			wantOK:   true,
		},
		{
			name:     "secretmanager full method read",
			service:  secretServiceName,
			method:   secretMethodPrefix + "AccessSecretVersion",
			wantKind: resourceSecret,
			wantMode: model.ModeRead,
			wantOK:   true,
		},
		{
			name:     "secretmanager full method write",
			service:  secretServiceName,
			method:   secretMethodPrefix + "AddSecretVersion",
			wantKind: resourceSecret,
			wantMode: model.ModeWrite,
			wantOK:   true,
		},
		{
			name:     "secretmanager unrecognized method returns ModeUnknown",
			service:  secretServiceName,
			method:   secretMethodPrefix + "FutureSecretMethod",
			wantKind: resourceSecret,
			wantMode: model.ModeUnknown,
			wantOK:   true,
		},
		{
			name:     "unrelated gcp service ignored",
			service:  "storage.googleapis.com",
			method:   "storage.objects.get",
			wantKind: "",
			wantMode: model.ModeUnknown,
			wantOK:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := entry{
				ProtoPayload: protoPayload{
					ServiceName: tt.service,
					MethodName:  tt.method,
				},
			}
			kind, mode, ok := classify(e)
			if kind != tt.wantKind || mode != tt.wantMode || ok != tt.wantOK {
				t.Errorf("classify() = (%q, %v, %v), want (%q, %v, %v)",
					kind, mode, ok, tt.wantKind, tt.wantMode, tt.wantOK)
			}
		})
	}
}

func TestProjectExtraction(t *testing.T) {
	tests := []struct {
		resource string
		wantProj string
		wantOK   bool
	}{
		{
			resource: "projects/prod-sec-01/locations/global/keyRings/kr1/cryptoKeys/k1",
			wantProj: "prod-sec-01",
			wantOK:   true,
		},
		{
			resource: "//secretmanager.googleapis.com/projects/billing-app/secrets/db/versions/1",
			wantProj: "billing-app",
			wantOK:   true,
		},
		{
			resource: "projects/bare-project",
			wantProj: "bare-project",
			wantOK:   true,
		},
		{
			resource: "projects/",
			wantProj: "",
			wantOK:   false,
		},
		{
			resource: "projects//secrets/foo",
			wantProj: "",
			wantOK:   false,
		},
		{
			resource: "organizations/123456/locations/global",
			wantProj: "",
			wantOK:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.resource, func(t *testing.T) {
			got, ok := project(tt.resource)
			if got != tt.wantProj || ok != tt.wantOK {
				t.Errorf("project(%q) = (%q, %v), want (%q, %v)",
					tt.resource, got, ok, tt.wantProj, tt.wantOK)
			}
		})
	}
}

func TestEntriesFromBytesShapes(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		wantLen int
	}{
		{
			name:    "entries wrapper object",
			payload: `{"entries":[{"protoPayload":{"serviceName":"cloudkms.googleapis.com"}},{"protoPayload":{"serviceName":"secretmanager.googleapis.com"}}]}`,
			wantLen: 2,
		},
		{
			name:    "json array",
			payload: `[{"protoPayload":{"serviceName":"cloudkms.googleapis.com"}}]`,
			wantLen: 1,
		},
		{
			name: "ndjson with blank and malformed lines",
			payload: "\n" +
				`{"protoPayload":{"serviceName":"cloudkms.googleapis.com"}}` + "\n" +
				`not-json` + "\n" +
				`{"protoPayload":{"serviceName":""}}` + "\n" +
				`{"protoPayload":{"serviceName":"secretmanager.googleapis.com"}}` + "\n",
			wantLen: 2,
		},
		{
			name:    "single multiline json entry",
			payload: "{\n  \"protoPayload\": {\n    \"serviceName\": \"cloudkms.googleapis.com\"\n  }\n}",
			wantLen: 1,
		},
		{
			name:    "empty object returns nil",
			payload: `{}`,
			wantLen: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := entriesFromBytes([]byte(tt.payload))
			if len(got) != tt.wantLen {
				t.Errorf("len(entriesFromBytes) = %d, want %d", len(got), tt.wantLen)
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
			in:     "2026-08-10T14:05:06.789Z",
			wantOK: true,
			want:   time.Date(2026, 8, 10, 14, 5, 6, 789000000, time.UTC),
		},
		{
			in:     " 2026-08-10T16:05:06+02:00 ",
			wantOK: true,
			want:   time.Date(2026, 8, 10, 14, 5, 6, 0, time.UTC),
		},
		{
			in:     "bad-ts",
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
