// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package awskms

import (
	"compress/gzip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type sinkP59 struct {
	edges []model.EdgeObservation
	err   error
}

func (s *sinkP59) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if e, ok := obs.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func TestResolveIdentityAndSharedAccountsP59(t *testing.T) {
	s := New()
	sharedRole := "arn:aws:iam::111122223333:role/shared-runner"
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":            "testdata/trail.json",
		"shared_accounts": sharedRole,
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	cases := []struct {
		name     string
		ui       userIdentity
		wantRef  string
		wantConf model.Confidence
		wantOK   bool
	}{
		{
			name:     "AWSService with invokedBy",
			ui:       userIdentity{Type: "AWSService", InvokedBy: "s3.amazonaws.com"},
			wantRef:  "s3.amazonaws.com",
			wantConf: model.ConfidenceApproximate,
			wantOK:   true,
		},
		{
			name:   "AWSService missing invokedBy",
			ui:     userIdentity{Type: "AWSService"},
			wantOK: false,
		},
		{
			name: "AssumedRole shared issuer",
			ui: userIdentity{
				Type:           "AssumedRole",
				ARN:            "arn:aws:sts::111122223333:assumed-role/shared-runner/sess",
				SessionContext: sessionContext{SessionIssuer: sessionIssuer{ARN: sharedRole}},
			},
			wantRef:  "arn:aws:sts::111122223333:assumed-role/shared-runner/sess",
			wantConf: model.ConfidenceApproximate,
			wantOK:   true,
		},
		{
			name: "AssumedRole non-shared issuer",
			ui: userIdentity{
				Type:           "AssumedRole",
				PrincipalID:    "AROA123:sess",
				SessionContext: sessionContext{SessionIssuer: sessionIssuer{ARN: "arn:aws:iam::111122223333:role/dedicated"}},
			},
			wantRef:  "AROA123:sess",
			wantConf: model.ConfidenceAttributed,
			wantOK:   true,
		},
		{
			name:   "AssumedRole empty",
			ui:     userIdentity{Type: "AssumedRole"},
			wantOK: false,
		},
		{
			name:     "IAMUser attributed",
			ui:       userIdentity{Type: "IAMUser", ARN: "arn:aws:iam::111122223333:user/alice"},
			wantRef:  "arn:aws:iam::111122223333:user/alice",
			wantConf: model.ConfidenceAttributed,
			wantOK:   true,
		},
		{
			name:   "IAMUser empty",
			ui:     userIdentity{Type: "IAMUser"},
			wantOK: false,
		},
		{
			name:     "default fallback to accountId",
			ui:       userIdentity{Type: "AWSAccount", AccountID: "111122223333"},
			wantRef:  "111122223333",
			wantConf: model.ConfidenceApproximate,
			wantOK:   true,
		},
		{
			name:   "default empty",
			ui:     userIdentity{Type: "Unknown"},
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ref, conf, ok := s.resolveIdentity(tc.ui)
			if ref != tc.wantRef || conf != tc.wantConf || ok != tc.wantOK {
				t.Errorf("resolveIdentity() = (%q, %q, %v), want (%q, %q, %v)", ref, conf, ok, tc.wantRef, tc.wantConf, tc.wantOK)
			}
		})
	}
}

func TestClassifyModeAndResolveResourcesP59(t *testing.T) {
	tr, fl := true, false
	if got := classifyMode(record{ReadOnly: &tr}); got != model.ModeRead {
		t.Errorf("readOnly=true => %v, want read", got)
	}
	if got := classifyMode(record{ReadOnly: &fl}); got != model.ModeWrite {
		t.Errorf("readOnly=false => %v, want write", got)
	}
	if got := classifyMode(record{EventSource: secretsEventSource, EventName: "GetSecretValue"}); got != model.ModeRead {
		t.Errorf("secrets GetSecretValue => %v, want read", got)
	}
	if got := classifyMode(record{EventSource: secretsEventSource, EventName: "RotateSecret"}); got != model.ModeWrite {
		t.Errorf("secrets RotateSecret => %v, want write", got)
	}
	if got := classifyMode(record{EventSource: kmsEventSource, EventName: "Decrypt"}); got != model.ModeUnknown {
		t.Errorf("kms without readOnly => %v, want unknown", got)
	}

	// KMS deduplication and fallback to keyId.
	kmsRec := record{
		EventSource: kmsEventSource,
		Resources: []resourceRef{
			{Type: resourceTypeKMSKey, ARN: "arn:aws:kms:us-east-1:1:key/k1"},
			{Type: resourceTypeKMSKey, ARN: "arn:aws:kms:us-east-1:1:key/k1"},
			{Type: resourceTypeKMSKey, ARN: "arn:aws:kms:us-east-1:1:key/k2"},
		},
	}
	res := resolveResources(kmsRec)
	if len(res) != 2 || res[0].ref != "arn:aws:kms:us-east-1:1:key/k1" || res[1].ref != "arn:aws:kms:us-east-1:1:key/k2" {
		t.Fatalf("resolveResources(kms dedup) = %+v", res)
	}

	kmsFallback := record{EventSource: kmsEventSource, RequestParameters: requestParameters{KeyID: " alias/app-key "}}
	if got := resolveResources(kmsFallback); len(got) != 1 || got[0].ref != "alias/app-key" {
		t.Fatalf("resolveResources(kms alias) = %+v", got)
	}

	// Secrets Manager ARN without type, and fallback to secretId.
	secNoType := record{
		EventSource: secretsEventSource,
		Resources:   []resourceRef{{ARN: "arn:aws:secretsmanager:us-east-1:1:secret:db-123"}},
	}
	if got := resolveResources(secNoType); len(got) != 1 || got[0].kind != resourceSecret {
		t.Fatalf("resolveResources(secret no type) = %+v", got)
	}

	secFallback := record{EventSource: secretsEventSource, RequestParameters: requestParameters{SecretID: " prod/db "}}
	if got := resolveResources(secFallback); len(got) != 1 || got[0].ref != "prod/db" {
		t.Fatalf("resolveResources(secret fallback) = %+v", got)
	}

	if got := resolveResources(record{EventSource: "s3.amazonaws.com"}); len(got) != 0 {
		t.Fatalf("resolveResources(s3) = %+v, want nil", got)
	}
}

func TestRecordsFromBytesAndParseTimeP59(t *testing.T) {
	ndjson := []byte("\n{\"eventSource\":\"kms.amazonaws.com\",\"eventName\":\"Decrypt\"}\ninvalid\n{\"eventSource\":\"secretsmanager.amazonaws.com\",\"eventName\":\"GetSecretValue\"}\n")
	if recs := recordsFromBytes(ndjson); len(recs) != 2 {
		t.Fatalf("ndjson recs = %+v", recs)
	}

	single := []byte("{\n  \"eventSource\": \"kms.amazonaws.com\",\n  \"eventName\": \"Encrypt\"\n}")
	if recs := recordsFromBytes(single); len(recs) != 1 || recs[0].EventName != "Encrypt" {
		t.Fatalf("single rec = %+v", recs)
	}

	if recs := recordsFromBytes([]byte(`{"foo":"bar"}`)); len(recs) != 0 {
		t.Fatalf("unrelated = %+v, want nil", recs)
	}

	ts, ok := parseTime(" 2026-04-10T08:15:00Z ")
	if !ok || ts.Location() != time.UTC || ts.Hour() != 8 {
		t.Fatalf("parseTime RFC3339 = %v, %v", ts, ok)
	}
	if _, ok := parseTime("bad-time"); ok {
		t.Fatal("parseTime invalid expected false")
	}
	if got := firstNonEmpty("", "second", "third"); got != "second" {
		t.Errorf("firstNonEmpty = %q, want second", got)
	}
	if got := firstNonEmpty("", ""); got != "" {
		t.Errorf("firstNonEmpty(empty) = %q, want empty", got)
	}
}

func TestBuildEdgesFilteringAndReEncryptP59(t *testing.T) {
	s := New()
	tr := true
	base := record{
		EventTime:   "2026-04-10T08:15:00Z",
		EventSource: kmsEventSource,
		EventName:   "ReEncrypt",
		ReadOnly:    &tr,
		UserIdentity: userIdentity{
			Type: "IAMUser",
			ARN:  "arn:aws:iam::111122223333:user/bob",
		},
		Resources: []resourceRef{
			{Type: resourceTypeKMSKey, ARN: "arn:aws:kms:us-east-1:1:key/src"},
			{Type: resourceTypeKMSKey, ARN: "arn:aws:kms:us-east-1:1:key/dst"},
		},
	}

	edges := s.buildEdges(base)
	if len(edges) != 2 || edges[0].Source != model.SignalCloudTrail || edges[1].ResourceRef != "arn:aws:kms:us-east-1:1:key/dst" {
		t.Fatalf("buildEdges(ReEncrypt) = %+v", edges)
	}

	badSource := base
	badSource.EventSource = "ec2.amazonaws.com"
	if got := s.buildEdges(badSource); len(got) != 0 {
		t.Error("non-KMS/Secrets event should return nil")
	}

	badTime := base
	badTime.EventTime = "invalid"
	if got := s.buildEdges(badTime); len(got) != 0 {
		t.Error("invalid timestamp should return nil")
	}

	noIdentity := base
	noIdentity.UserIdentity = userIdentity{}
	if got := s.buildEdges(noIdentity); len(got) != 0 {
		t.Error("empty identity should return nil")
	}
}

func TestGatherDirectoryGzipAndErrorsP59(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 2 {
		t.Fatalf("Descriptor() = %+v", desc)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err == nil {
		t.Fatal("Open empty path expected error")
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "dir.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	gzPath := filepath.Join(dir, "trail.json.gz")
	f, err := os.Create(gzPath)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(f)
	payload := `{"Records":[{"eventTime":"2026-04-10T08:15:00Z","eventSource":"secretsmanager.amazonaws.com","eventName":"GetSecretValue","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::1:user/a"},"requestParameters":{"secretId":"app/db"}}]}`
	if _, err := gw.Write([]byte(payload)); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatalf("Open(dir): %v", err)
	}
	sk := &sinkP59{}
	if err := s.Gather(context.Background(), sk); err != nil {
		t.Fatalf("Gather(dir): %v", err)
	}
	if len(sk.edges) != 1 || sk.edges[0].ResourceRef != "app/db" || sk.edges[0].Mode != model.ModeRead {
		t.Fatalf("Gather(dir) edges = %+v", sk.edges)
	}

	wantErr := errors.New("emit failure")
	if err := s.Gather(context.Background(), &sinkP59{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather sink err = %v, want %v", err, wantErr)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, &sinkP59{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather canceled = %v, want context.Canceled", err)
	}
}
