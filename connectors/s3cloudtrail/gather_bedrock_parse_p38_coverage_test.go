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

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p38TrailSink struct {
	edges []model.EdgeObservation
	err   error
}

func (s *p38TrailSink) Emit(_ context.Context, o model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if e, ok := o.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func p38WriteGzip(t *testing.T, path, content string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create gz %s: %v", path, err)
	}
	gz := gzip.NewWriter(f)
	if _, err := gz.Write([]byte(content)); err != nil {
		t.Fatalf("write gz: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gz: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close file: %v", err)
	}
}

func TestS3CloudTrailOpenAndDescriptorP38(t *testing.T) {
	if d := New().Descriptor(); d.Name != Name || d.Type != sdk.TypeSource || d.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected descriptor: %+v", d)
	}
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "  "}}); err == nil || !strings.Contains(err.Error(), "path is required") {
		t.Fatalf("expected path required error, got %v", err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestS3CloudTrailGatherDirectoryGzipAndBedrockP38(t *testing.T) {
	dir := t.TempDir()
	// Subdirectory and non-json file must be ignored by listFiles.
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("ignored"), 0o600); err != nil {
		t.Fatalf("write txt: %v", err)
	}

	// File 1 (.json): wrapper with S3 object read, S3 bucket write (via requestParameters), non-S3 skipped.
	f1 := `{
		"Records": [
			{
				"eventTime": "2026-07-01T12:00:00Z",
				"eventSource": "s3.amazonaws.com",
				"eventName": "GetObject",
				"readOnly": true,
				"userIdentity": {
					"type": "AssumedRole",
					"arn": "arn:aws:sts::123456789012:assumed-role/shared-role/sess-1",
					"sessionContext": {"sessionIssuer": {"arn": "arn:aws:iam::123456789012:role/shared-role"}}
				},
				"resources": [
					{"type": "AWS::S3::Bucket", "ARN": "arn:aws:s3:::data-bucket"},
					{"type": "AWS::S3::Object", "ARN": "arn:aws:s3:::data-bucket/report.csv"}
				]
			},
			{
				"eventTime": "2026-07-01T12:01:00Z",
				"eventSource": "s3.amazonaws.com",
				"eventName": "PutBucketPolicy",
				"readOnly": false,
				"userIdentity": {"type": "IAMUser", "arn": "arn:aws:iam::123456789012:user/alice"},
				"requestParameters": {"bucketName": "audit-bucket"}
			},
			{
				"eventTime": "2026-07-01T12:02:00Z",
				"eventSource": "ec2.amazonaws.com",
				"eventName": "DescribeInstances",
				"userIdentity": {"type": "IAMUser", "arn": "arn:aws:iam::123456789012:user/alice"}
			}
		]
	}`
	if err := os.WriteFile(filepath.Join(dir, "01-s3.json"), []byte(f1), 0o600); err != nil {
		t.Fatalf("write f1: %v", err)
	}

	// File 2 (.json.gz): NDJSON with Claude-on-Bedrock invocation + non-Claude Bedrock skipped.
	f2 := strings.Join([]string{
		`{"eventTime":"2026-07-01T12:03:00Z","eventSource":"bedrock.amazonaws.com","eventName":"InvokeModel","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/bob"},"requestParameters":{"modelId":"us.anthropic.claude-sonnet-4-5-20250929-v1:0"}}`,
		`{"eventTime":"2026-07-01T12:04:00Z","eventSource":"bedrock-runtime.amazonaws.com","eventName":"Converse","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/bob"},"requestParameters":{"modelId":"amazon.titan-text-express-v1"}}`,
	}, "\n") + "\n"
	p38WriteGzip(t, filepath.Join(dir, "02-bedrock.json.gz"), f2)

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":            dir,
		"shared_accounts": "arn:aws:iam::123456789012:role/shared-role",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p38TrailSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.edges) != 3 {
		t.Fatalf("edges = %d, want 3 (%+v)", len(sink.edges), sink.edges)
	}

	// Edge 0: S3 object read, shared assumed-role -> approximate confidence.
	if sink.edges[0].ResourceKind != "s3.object" || sink.edges[0].ResourceRef != "arn:aws:s3:::data-bucket/report.csv" || sink.edges[0].Mode != model.ModeRead || sink.edges[0].Confidence != model.ConfidenceApproximate {
		t.Errorf("edge[0] = %+v", sink.edges[0])
	}
	// Edge 1: S3 bucket write via requestParameters.
	if sink.edges[1].ResourceKind != "s3.bucket" || sink.edges[1].ResourceRef != "arn:aws:s3:::audit-bucket" || sink.edges[1].Mode != model.ModeWrite {
		t.Errorf("edge[1] = %+v", sink.edges[1])
	}
	// Edge 2: Bedrock Claude invocation -> claude.model, ModeUnknown.
	if sink.edges[2].ResourceKind != bedrockModelResource || sink.edges[2].Mode != model.ModeUnknown || !strings.HasSuffix(sink.edges[2].ResourceRef, "/us.anthropic.claude-sonnet-4-5-20250929-v1:0") {
		t.Errorf("edge[2] = %+v", sink.edges[2])
	}

	// Sink error propagation.
	wantErr := errors.New("sink err")
	if err := s.Gather(context.Background(), &p38TrailSink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Errorf("Gather err = %v, want %v", err, wantErr)
	}

	// Canceled context stops Gather.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, &p38TrailSink{}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled Gather err = %v, want context.Canceled", err)
	}
}

func TestS3CloudTrailParseAndIdentityEdgeCasesP38(t *testing.T) {
	// Single pretty-printed JSON record + garbage returns nil.
	single := []byte("{\n  \"eventSource\": \"s3.amazonaws.com\",\n  \"eventName\": \"GetObject\"\n}")
	if recs := recordsFromBytes(single); len(recs) != 1 {
		t.Fatalf("single pretty record len = %d, want 1", len(recs))
	}
	if recs := recordsFromBytes([]byte("not json")); len(recs) != 0 {
		t.Fatalf("invalid bytes len = %d, want 0", len(recs))
	}

	// classifyMode nil -> ModeUnknown.
	if got := classifyMode(nil); got != model.ModeUnknown {
		t.Errorf("classifyMode(nil) = %q, want unknown", got)
	}

	// resolveResource: requestParameters with key, and empty returns ok=false.
	k, ref, ok := resolveResource(record{RequestParameters: requestParameters{BucketName: "b1", Key: "k1/f.txt"}})
	if !ok || k != "s3.object" || ref != "arn:aws:s3:::b1/k1/f.txt" {
		t.Errorf("resolveResource(bucket+key) = (%q, %q, %v)", k, ref, ok)
	}
	if _, _, ok := resolveResource(record{}); ok {
		t.Error("expected ok=false for empty record")
	}

	// resolveIdentity variants: AWSService, AssumedRole without ref, IAMUser with PrincipalID fallback, default AWSAccount.
	s := New()
	if ref, conf, ok := s.resolveIdentity(userIdentity{Type: "AWSService", InvokedBy: "lambda.amazonaws.com"}); !ok || ref != "lambda.amazonaws.com" || conf != model.ConfidenceApproximate {
		t.Errorf("AWSService = (%q, %q, %v)", ref, conf, ok)
	}
	if _, _, ok := s.resolveIdentity(userIdentity{Type: "AWSService"}); ok {
		t.Error("expected ok=false for AWSService without InvokedBy")
	}
	if _, _, ok := s.resolveIdentity(userIdentity{Type: "AssumedRole"}); ok {
		t.Error("expected ok=false for AssumedRole without ARN/PrincipalID")
	}
	if ref, _, ok := s.resolveIdentity(userIdentity{Type: "IAMUser", PrincipalID: "AIDA123"}); !ok || ref != "AIDA123" {
		t.Errorf("IAMUser PrincipalID fallback = (%q, %v)", ref, ok)
	}
	if ref, conf, ok := s.resolveIdentity(userIdentity{Type: "AWSAccount", AccountID: "111122223333"}); !ok || ref != "111122223333" || conf != model.ConfidenceApproximate {
		t.Errorf("AWSAccount = (%q, %q, %v)", ref, conf, ok)
	}
	if _, _, ok := s.resolveIdentity(userIdentity{Type: "Unknown"}); ok {
		t.Error("expected ok=false for empty Unknown identity")
	}

	// Bedrock event with invalid timestamp or missing identity returns ok=false.
	if _, ok := s.buildBedrockEdge(record{EventTime: "bad", UserIdentity: userIdentity{Type: "IAMUser", ARN: "arn:aws:iam::1:user/u"}}); ok {
		t.Error("expected ok=false for invalid bedrock event time")
	}
	if _, ok := s.buildBedrockEdge(record{EventTime: "2026-07-01T00:00:00Z"}); ok {
		t.Error("expected ok=false for missing bedrock identity")
	}
	if firstNonEmpty("", "b", "c") != "b" || firstNonEmpty("", "") != "" {
		t.Error("firstNonEmpty check failed")
	}
}
