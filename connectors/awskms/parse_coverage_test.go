// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package awskms

import (
	"reflect"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk/model"
)

func boolPtr(v bool) *bool { return &v }

func TestRecordsFromBytesShapes(t *testing.T) {
	tests := []struct {
		name    string
		payload string
		wantLen int
	}{
		{
			name:    "cloudtrail Records wrapper",
			payload: `{"Records":[{"eventSource":"kms.amazonaws.com","eventName":"Decrypt"},{"eventSource":"secretsmanager.amazonaws.com","eventName":"GetSecretValue"}]}`,
			wantLen: 2,
		},
		{
			name: "ndjson with blank and malformed lines",
			payload: "\n" +
				`{"eventSource":"kms.amazonaws.com","eventName":"Encrypt"}` + "\n" +
				`not-json` + "\n" +
				`{"eventSource":"","eventName":"Ignored"}` + "\n" +
				`{"eventSource":"secretsmanager.amazonaws.com","eventName":"PutSecretValue"}` + "\n",
			wantLen: 2,
		},
		{
			name:    "single multiline record object",
			payload: "{\n  \"eventSource\": \"kms.amazonaws.com\",\n  \"eventName\": \"GenerateDataKey\"\n}",
			wantLen: 1,
		},
		{
			name:    "empty object yields nil",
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

func TestClassifyMode(t *testing.T) {
	tests := []struct {
		name string
		rec  record
		want model.AccessMode
	}{
		{
			name: "explicit readOnly true overrides verb",
			rec:  record{EventSource: secretsEventSource, EventName: "PutSecretValue", ReadOnly: boolPtr(true)},
			want: model.ModeRead,
		},
		{
			name: "explicit readOnly false overrides verb",
			rec:  record{EventSource: kmsEventSource, EventName: "Decrypt", ReadOnly: boolPtr(false)},
			want: model.ModeWrite,
		},
		{
			name: "secretsmanager read verb when readOnly absent",
			rec:  record{EventSource: secretsEventSource, EventName: "GetSecretValue"},
			want: model.ModeRead,
		},
		{
			name: "secretsmanager describe verb when readOnly absent",
			rec:  record{EventSource: secretsEventSource, EventName: "DescribeSecret"},
			want: model.ModeRead,
		},
		{
			name: "secretsmanager write verb when readOnly absent",
			rec:  record{EventSource: secretsEventSource, EventName: "RotateSecret"},
			want: model.ModeWrite,
		},
		{
			name: "kms without readOnly returns unknown",
			rec:  record{EventSource: kmsEventSource, EventName: "Decrypt"},
			want: model.ModeUnknown,
		},
		{
			name: "other event source without readOnly returns unknown",
			rec:  record{EventSource: "sts.amazonaws.com", EventName: "AssumeRole"},
			want: model.ModeUnknown,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifyMode(tt.rec); got != tt.want {
				t.Errorf("classifyMode() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestResolveResources(t *testing.T) {
	const (
		keyARN1 = "arn:aws:kms:us-east-1:111122223333:key/11111111-2222-3333-4444-555555555555"
		keyARN2 = "arn:aws:kms:us-east-1:111122223333:key/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
		secARN  = "arn:aws:secretsmanager:us-east-1:111122223333:secret:prod/db-AbCdEf"
	)

	tests := []struct {
		name string
		rec  record
		want []resource
	}{
		{
			name: "kms deduplicates multiple key resources",
			rec: record{
				EventSource: kmsEventSource,
				Resources: []resourceRef{
					{Type: resourceTypeKMSKey, ARN: keyARN1},
					{Type: resourceTypeKMSKey, ARN: keyARN1},
					{Type: "AWS::IAM::Role", ARN: "arn:aws:iam::111122223333:role/app"},
					{Type: resourceTypeKMSKey, ARN: keyARN2},
				},
				RequestParameters: requestParameters{KeyID: "alias/ignored-when-resources-present"},
			},
			want: []resource{
				{kind: resourceKMSKey, ref: keyARN1},
				{kind: resourceKMSKey, ref: keyARN2},
			},
		},
		{
			name: "kms falls back to trimmed requestParameters.keyId",
			rec: record{
				EventSource:       kmsEventSource,
				RequestParameters: requestParameters{KeyID: "  alias/payments-cmk  "},
			},
			want: []resource{{kind: resourceKMSKey, ref: "alias/payments-cmk"}},
		},
		{
			name: "kms with no key returns nil",
			rec:  record{EventSource: kmsEventSource},
			want: nil,
		},
		{
			name: "secretsmanager typed resource wins",
			rec: record{
				EventSource: secretsEventSource,
				Resources:   []resourceRef{{Type: resourceTypeSecret, ARN: secARN}},
			},
			want: []resource{{kind: resourceSecret, ref: secARN}},
		},
		{
			name: "secretsmanager untyped arn containing :secretsmanager:",
			rec: record{
				EventSource: secretsEventSource,
				Resources:   []resourceRef{{ARN: secARN}},
			},
			want: []resource{{kind: resourceSecret, ref: secARN}},
		},
		{
			name: "secretsmanager falls back to requestParameters.secretId",
			rec: record{
				EventSource:       secretsEventSource,
				RequestParameters: requestParameters{SecretID: " prod/api-config "},
			},
			want: []resource{{kind: resourceSecret, ref: "prod/api-config"}},
		},
		{
			name: "unknown eventSource returns nil",
			rec: record{
				EventSource:       "s3.amazonaws.com",
				RequestParameters: requestParameters{KeyID: keyARN1},
			},
			want: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveResources(tt.rec)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("resolveResources() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestParseTimeAndFirstNonEmpty(t *testing.T) {
	timeTests := []struct {
		in     string
		wantOK bool
		want   time.Time
	}{
		{
			in:     "2026-07-01T08:30:00Z",
			wantOK: true,
			want:   time.Date(2026, 7, 1, 8, 30, 0, 0, time.UTC),
		},
		{
			in:     " 2026-07-01T08:30:00.500Z ",
			wantOK: true,
			want:   time.Date(2026, 7, 1, 8, 30, 0, 500000000, time.UTC),
		},
		{
			in:     "invalid",
			wantOK: false,
		},
	}
	for _, tt := range timeTests {
		got, ok := parseTime(tt.in)
		if ok != tt.wantOK {
			t.Errorf("parseTime(%q) ok = %v, want %v", tt.in, ok, tt.wantOK)
			continue
		}
		if ok && !got.Equal(tt.want) {
			t.Errorf("parseTime(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}

	if got := firstNonEmpty("", "", "third", "fourth"); got != "third" {
		t.Errorf("firstNonEmpty = %q, want %q", got, "third")
	}
	if got := firstNonEmpty("", ""); got != "" {
		t.Errorf("firstNonEmpty all empty = %q, want empty", got)
	}
}
