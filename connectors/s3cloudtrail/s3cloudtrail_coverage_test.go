// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package s3cloudtrail

import (
	"compress/gzip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/connectors/internal/identity"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type covCloudTrailSink struct {
	edges []model.EdgeObservation
	err   error
}

func (s *covCloudTrailSink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if e, ok := obs.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func TestS3CloudTrailDescriptorOpenCloseCoverage(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || desc.APIVersion != sdk.APIVersion {
		t.Errorf("unexpected descriptor: %+v", desc)
	}
	if len(desc.ConfigFields) != 2 {
		t.Errorf("ConfigFields len = %d, want 2", len(desc.ConfigFields))
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close() = %v, want nil", err)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "   "}}); err == nil || !strings.Contains(err.Error(), "path is required") {
		t.Fatalf("Open(blank path) = %v, want path is required", err)
	}
}

func TestS3CloudTrailRecordsFromBytesEdgeCasesCoverage(t *testing.T) {
	t.Run("pretty-printed single record object", func(t *testing.T) {
		pretty := []byte("{\n  \"eventSource\": \"s3.amazonaws.com\",\n  \"eventName\": \"GetObject\"\n}")
		recs := recordsFromBytes(pretty)
		if len(recs) != 1 || recs[0].EventName != "GetObject" {
			t.Fatalf("recordsFromBytes(pretty) = %+v, want 1 GetObject record", recs)
		}
	})

	t.Run("ndjson with blank and malformed lines", func(t *testing.T) {
		raw := []byte("\n  \n{not-json}\n{\"eventSource\":\"s3.amazonaws.com\",\"eventName\":\"PutObject\"}\n{\"eventName\":\"NoSource\"}\n")
		recs := recordsFromBytes(raw)
		if len(recs) != 1 || recs[0].EventName != "PutObject" {
			t.Fatalf("recordsFromBytes(mixed ndjson) = %+v, want 1 PutObject record", recs)
		}
	})

	t.Run("completely invalid input returns nil", func(t *testing.T) {
		if recs := recordsFromBytes([]byte("not json at all")); recs != nil {
			t.Fatalf("recordsFromBytes(invalid) = %+v, want nil", recs)
		}
	})
}

func TestS3CloudTrailResolveIdentityBranchesCoverage(t *testing.T) {
	s := &Source{shared: identity.ParseSharedAccounts("arn:aws:iam::111:user/shared")}
	cases := []struct {
		name     string
		ui       userIdentity
		wantRef  string
		wantConf model.Confidence
		wantOK   bool
	}{
		{
			name:   "AWSService without InvokedBy",
			ui:     userIdentity{Type: "AWSService"},
			wantOK: false,
		},
		{
			name:   "AssumedRole without ARN or PrincipalID",
			ui:     userIdentity{Type: "AssumedRole"},
			wantOK: false,
		},
		{
			name:     "AssumedRole falls back to PrincipalID",
			ui:       userIdentity{Type: "AssumedRole", PrincipalID: "AROA123:session"},
			wantRef:  "AROA123:session",
			wantConf: model.ConfidenceAttributed,
			wantOK:   true,
		},
		{
			name:     "Root attributed",
			ui:       userIdentity{Type: "Root", ARN: "arn:aws:iam::111:root"},
			wantRef:  "arn:aws:iam::111:root",
			wantConf: model.ConfidenceAttributed,
			wantOK:   true,
		},
		{
			name:     "FederatedUser shared",
			ui:       userIdentity{Type: "FederatedUser", ARN: "arn:aws:iam::111:user/shared"},
			wantRef:  "arn:aws:iam::111:user/shared",
			wantConf: model.ConfidenceApproximate,
			wantOK:   true,
		},
		{
			name:     "IdentityCenterUser falls back to PrincipalID",
			ui:       userIdentity{Type: "IdentityCenterUser", PrincipalID: "idc-user-1"},
			wantRef:  "idc-user-1",
			wantConf: model.ConfidenceAttributed,
			wantOK:   true,
		},
		{
			name:     "default type falls back to AccountID",
			ui:       userIdentity{Type: "Unknown", AccountID: "123456789012"},
			wantRef:  "123456789012",
			wantConf: model.ConfidenceApproximate,
			wantOK:   true,
		},
		{
			name:   "default type with nothing present",
			ui:     userIdentity{Type: "Unknown"},
			wantOK: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ref, conf, ok := s.resolveIdentity(tc.ui)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if ok && (ref != tc.wantRef || conf != tc.wantConf) {
				t.Errorf("got (%q, %q), want (%q, %q)", ref, conf, tc.wantRef, tc.wantConf)
			}
		})
	}
}

func TestS3CloudTrailBuildEdgeAndBedrockCoverage(t *testing.T) {
	s := New()
	readTrue := true

	t.Run("non-s3 non-bedrock skipped", func(t *testing.T) {
		if _, ok := s.buildEdge(record{EventSource: "ec2.amazonaws.com", EventName: "RunInstances"}); ok {
			t.Error("expected ok=false for ec2 event")
		}
	})

	t.Run("s3 missing time, resource, or identity skipped", func(t *testing.T) {
		skips := []record{
			{EventSource: s3EventSource, EventName: "GetObject", EventTime: "bad", ReadOnly: &readTrue, RequestParameters: requestParameters{BucketName: "b"}, UserIdentity: userIdentity{Type: "IAMUser", ARN: "arn:u"}},
			{EventSource: s3EventSource, EventName: "GetObject", EventTime: "2026-06-03T10:00:00Z", ReadOnly: &readTrue, UserIdentity: userIdentity{Type: "IAMUser", ARN: "arn:u"}},
			{EventSource: s3EventSource, EventName: "GetObject", EventTime: "2026-06-03T10:00:00Z", ReadOnly: &readTrue, RequestParameters: requestParameters{BucketName: "b"}},
		}
		for i, r := range skips {
			if _, ok := s.buildEdge(r); ok {
				t.Errorf("case %d: expected ok=false", i)
			}
		}
	})

	t.Run("bedrock invocation edge cases", func(t *testing.T) {
		// Future bedrock-* prefix with ConverseStream and Mantle model ID.
		rec := record{
			EventTime:         "2026-06-03T10:00:00Z",
			EventSource:       "bedrock-mantle.amazonaws.com",
			EventName:         "ConverseStream",
			RequestParameters: requestParameters{ModelID: "anthropic.claude-sonnet-4-6"},
			UserIdentity:      userIdentity{Type: "IAMUser", ARN: "arn:aws:iam::1:user/dev"},
		}
		edge, ok := s.buildEdge(rec)
		if !ok {
			t.Fatal("expected ok=true for bedrock-mantle ConverseStream")
		}
		if edge.ResourceKind != bedrockModelResource || edge.ResourceRef != "bedrock-mantle/anthropic.claude-sonnet-4-6" || edge.Mode != model.ModeUnknown {
			t.Errorf("unexpected bedrock edge: %+v", edge)
		}

		// Bad timestamp or missing identity on bedrock returns false.
		recBadTS := rec
		recBadTS.EventTime = "not-a-time"
		if _, ok := s.buildBedrockEdge(recBadTS); ok {
			t.Error("expected ok=false for bad bedrock timestamp")
		}
		recNoID := rec
		recNoID.UserIdentity = userIdentity{}
		if _, ok := s.buildBedrockEdge(recNoID); ok {
			t.Error("expected ok=false for missing bedrock identity")
		}
	})
}

func TestS3CloudTrailListFilesAndGatherErrorsCoverage(t *testing.T) {
	dir := t.TempDir()
	// Create a subdirectory, an ignored file, a valid .json, and a valid .json.gz.
	if err := os.Mkdir(filepath.Join(dir, "subdir"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ignore.txt"), []byte("ignore"), 0o600); err != nil {
		t.Fatal(err)
	}
	validJSON := `{"Records":[{"eventTime":"2026-06-03T10:00:00Z","eventSource":"s3.amazonaws.com","eventName":"GetObject","readOnly":true,"userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::1:user/a"},"requestParameters":{"bucketName":"b","key":"k"}}]}`
	if err := os.WriteFile(filepath.Join(dir, "01.json"), []byte(validJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	gzPath := filepath.Join(dir, "02.json.gz")
	f, err := os.Create(gzPath)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	if _, err := gz.Write([]byte(validJSON)); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatal(err)
	}
	files, err := s.listFiles()
	if err != nil {
		t.Fatalf("listFiles() = %v", err)
	}
	if len(files) != 2 || !strings.HasSuffix(files[0], "01.json") || !strings.HasSuffix(files[1], "02.json.gz") {
		t.Fatalf("listFiles() = %v, want [01.json, 02.json.gz]", files)
	}

	// Sink error propagates from Gather.
	wantErr := errors.New("sink boom")
	if err := s.Gather(context.Background(), &covCloudTrailSink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather(err sink) = %v, want %v", err, wantErr)
	}

	// Canceled context aborts Gather.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, &covCloudTrailSink{}); err == nil {
		t.Fatal("Gather(canceled) = nil, want error")
	}

	// Corrupt .gz file returns error.
	badGZ := filepath.Join(t.TempDir(), "corrupt.json.gz")
	if err := os.WriteFile(badGZ, []byte("not-gzip-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	sBad := New()
	if err := sBad.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": badGZ}}); err != nil {
		t.Fatal(err)
	}
	if err := sBad.Gather(context.Background(), &covCloudTrailSink{}); err == nil {
		t.Fatal("Gather(corrupt gz) = nil, want error")
	}

	// Nonexistent path returns error from Gather.
	sMissing := New()
	if err := sMissing.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": filepath.Join(t.TempDir(), "missing.json")}}); err != nil {
		t.Fatal(err)
	}
	if err := sMissing.Gather(context.Background(), &covCloudTrailSink{}); err == nil {
		t.Fatal("Gather(missing) = nil, want error")
	}
}
