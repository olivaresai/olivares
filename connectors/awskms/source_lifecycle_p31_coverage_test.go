// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package awskms

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/identity"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p31Sink struct {
	edges []model.EdgeObservation
	err   error
	limit int
}

func (s *p31Sink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil && (s.limit == 0 || len(s.edges) >= s.limit) {
		return s.err
	}
	if e, ok := obs.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func p31BoolPtr(v bool) *bool { return &v }

func p31WriteGzip(t *testing.T, path string, data []byte) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(data); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestDescriptorOpenCloseP31(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name || d.Type != sdk.TypeSource || d.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected descriptor: %+v", d)
	}
	if len(d.ConfigFields) != 2 || d.ConfigFields[0].Key != "path" || !d.ConfigFields[0].Required || d.ConfigFields[1].Key != "shared_accounts" {
		t.Errorf("unexpected config fields: %+v", d.ConfigFields)
	}

	for _, bad := range []string{"", "   ", "\n"} {
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": bad}}); err == nil {
			t.Errorf("Open(%q) = nil, want error", bad)
		}
	}

	cfg := sdk.Config{Settings: map[string]string{
		"path":            "  /tmp/trail.json  ",
		"shared_accounts": "arn:aws:iam::111122223333:role/shared-bot",
	}}
	if err := s.Open(context.Background(), cfg); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.path != "/tmp/trail.json" {
		t.Errorf("s.path = %q, want /tmp/trail.json", s.path)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close() = %v, want nil", err)
	}
}

func TestResolveIdentityP31(t *testing.T) {
	sharedRole := "arn:aws:iam::111122223333:role/shared-runner"
	sharedUser := "arn:aws:iam::111122223333:user/shared-ops"
	s := New()
	s.shared = identity.ParseSharedAccounts(sharedRole + "," + sharedUser)

	tests := []struct {
		name     string
		ui       userIdentity
		wantRef  string
		wantConf model.Confidence
		wantOK   bool
	}{
		{
			name:     "AWSService with InvokedBy",
			ui:       userIdentity{Type: "AWSService", InvokedBy: "s3.amazonaws.com"},
			wantRef:  "s3.amazonaws.com",
			wantConf: model.ConfidenceApproximate,
			wantOK:   true,
		},
		{
			name:   "AWSService without InvokedBy",
			ui:     userIdentity{Type: "AWSService"},
			wantOK: false,
		},
		{
			name: "AssumedRole non-shared uses ARN",
			ui: userIdentity{
				Type: "AssumedRole",
				ARN:  "arn:aws:sts::111122223333:assumed-role/app/sess1",
				SessionContext: sessionContext{
					SessionIssuer: sessionIssuer{ARN: "arn:aws:iam::111122223333:role/app"},
				},
			},
			wantRef:  "arn:aws:sts::111122223333:assumed-role/app/sess1",
			wantConf: model.ConfidenceAttributed,
			wantOK:   true,
		},
		{
			name: "AssumedRole shared drops to approximate and falls back to PrincipalID",
			ui: userIdentity{
				Type:        "AssumedRole",
				PrincipalID: "AROAEXAMPLE:sess2",
				SessionContext: sessionContext{
					SessionIssuer: sessionIssuer{ARN: sharedRole},
				},
			},
			wantRef:  "AROAEXAMPLE:sess2",
			wantConf: model.ConfidenceApproximate,
			wantOK:   true,
		},
		{
			name:   "AssumedRole empty ref",
			ui:     userIdentity{Type: "AssumedRole"},
			wantOK: false,
		},
		{
			name:     "IAMUser non-shared",
			ui:       userIdentity{Type: "IAMUser", ARN: "arn:aws:iam::111122223333:user/alice"},
			wantRef:  "arn:aws:iam::111122223333:user/alice",
			wantConf: model.ConfidenceAttributed,
			wantOK:   true,
		},
		{
			name:     "IAMUser shared",
			ui:       userIdentity{Type: "IAMUser", ARN: sharedUser},
			wantRef:  sharedUser,
			wantConf: model.ConfidenceApproximate,
			wantOK:   true,
		},
		{
			name:     "IdentityCenterUser PrincipalID fallback",
			ui:       userIdentity{Type: "IdentityCenterUser", PrincipalID: "pid-123"},
			wantRef:  "pid-123",
			wantConf: model.ConfidenceAttributed,
			wantOK:   true,
		},
		{
			name:   "Root empty ref",
			ui:     userIdentity{Type: "Root"},
			wantOK: false,
		},
		{
			name:     "default type falls back to AccountID",
			ui:       userIdentity{Type: "AWSAccount", AccountID: "111122223333"},
			wantRef:  "111122223333",
			wantConf: model.ConfidenceApproximate,
			wantOK:   true,
		},
		{
			name:   "default type completely empty",
			ui:     userIdentity{Type: "Unknown"},
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ref, conf, ok := s.resolveIdentity(tc.ui)
			if ok != tc.wantOK || ref != tc.wantRef || conf != tc.wantConf {
				t.Fatalf("resolveIdentity = (%q, %q, %v), want (%q, %q, %v)", ref, conf, ok, tc.wantRef, tc.wantConf, tc.wantOK)
			}
		})
	}
}

func TestBuildEdgesBranchesP31(t *testing.T) {
	sharedRole := "arn:aws:iam::111122223333:role/shared-bot"
	s := New()
	s.shared = identity.ParseSharedAccounts(sharedRole)

	ts := "2026-05-01T14:00:00Z"
	wantTime, _ := time.Parse(time.RFC3339, ts)
	validUI := userIdentity{
		Type: "IAMUser",
		ARN:  "arn:aws:iam::111122223333:user/bob",
	}

	// Non-KMS/non-Secrets eventSource yields nil.
	if got := s.buildEdges(record{EventSource: "s3.amazonaws.com", EventTime: ts, UserIdentity: validUI}); len(got) != 0 {
		t.Errorf("non-KMS eventSource returned %d edges, want 0", len(got))
	}

	// Bad timestamp yields nil.
	if got := s.buildEdges(record{EventSource: kmsEventSource, EventTime: "bad", UserIdentity: validUI}); len(got) != 0 {
		t.Errorf("bad timestamp returned %d edges, want 0", len(got))
	}

	// Unattributable identity yields nil.
	if got := s.buildEdges(record{EventSource: kmsEventSource, EventTime: ts, UserIdentity: userIdentity{Type: "AWSService"}}); len(got) != 0 {
		t.Errorf("unattributable identity returned %d edges, want 0", len(got))
	}

	// No resources yields empty slice.
	if got := s.buildEdges(record{EventSource: kmsEventSource, EventTime: ts, EventName: "GenerateRandom", UserIdentity: validUI}); len(got) != 0 {
		t.Errorf("no resources returned %d edges, want 0", len(got))
	}

	// ReEncrypt with 2 keys produces 2 edges.
	reEnc := record{
		EventSource:  kmsEventSource,
		EventTime:    ts,
		EventName:    "ReEncrypt",
		ReadOnly:     p31BoolPtr(true),
		UserIdentity: validUI,
		Resources: []resourceRef{
			{Type: resourceTypeKMSKey, ARN: "arn:aws:kms:us-east-1:111122223333:key/k1"},
			{Type: resourceTypeKMSKey, ARN: "arn:aws:kms:us-east-1:111122223333:key/k2"},
		},
	}
	edges := s.buildEdges(reEnc)
	if len(edges) != 2 {
		t.Fatalf("ReEncrypt edges = %d, want 2", len(edges))
	}
	if edges[0].ResourceRef != "arn:aws:kms:us-east-1:111122223333:key/k1" || edges[1].ResourceRef != "arn:aws:kms:us-east-1:111122223333:key/k2" {
		t.Errorf("unexpected ReEncrypt refs: %+v", edges)
	}
	if !edges[0].ObservedAt.Equal(wantTime) || edges[0].Mode != model.ModeRead || edges[0].Source != model.SignalCloudTrail {
		t.Errorf("unexpected edge fields: %+v", edges[0])
	}

	// Secrets Manager write with nil ReadOnly + shared assumed role.
	secRec := record{
		EventSource: secretsEventSource,
		EventTime:   ts,
		EventName:   "RotateSecret",
		UserIdentity: userIdentity{
			Type: "AssumedRole",
			ARN:  "arn:aws:sts::111122223333:assumed-role/shared-bot/s1",
			SessionContext: sessionContext{
				SessionIssuer: sessionIssuer{ARN: sharedRole},
			},
		},
		RequestParameters: requestParameters{SecretID: "prod/db/creds"},
	}
	secEdges := s.buildEdges(secRec)
	if len(secEdges) != 1 {
		t.Fatalf("RotateSecret edges = %d, want 1", len(secEdges))
	}
	if secEdges[0].ResourceKind != resourceSecret || secEdges[0].Mode != model.ModeWrite || secEdges[0].Confidence != model.ConfidenceApproximate {
		t.Errorf("unexpected secret edge: %+v", secEdges[0])
	}
}

func TestListFilesReadRecordsAndGatherP31(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "subdir.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "readme.txt"), []byte("ignore"), 0o600); err != nil {
		t.Fatal(err)
	}
	f1 := filepath.Join(dir, "01.json")
	f2 := filepath.Join(dir, "02.json.gz")
	rec1 := `{"Records":[{"eventTime":"2026-05-01T10:00:00Z","eventSource":"kms.amazonaws.com","eventName":"Decrypt","readOnly":true,"userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::111122223333:user/u1"},"requestParameters":{"keyId":"alias/app"}}]}`
	rec2 := `{"eventTime":"2026-05-01T10:01:00Z","eventSource":"secretsmanager.amazonaws.com","eventName":"GetSecretValue","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::111122223333:user/u2"},"requestParameters":{"secretId":"app/secret"}}` + "\n"
	if err := os.WriteFile(f1, []byte(rec1), 0o600); err != nil {
		t.Fatal(err)
	}
	p31WriteGzip(t, f2, []byte(rec2))

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	files, err := s.listFiles()
	if err != nil || len(files) != 2 || files[0] != f1 || files[1] != f2 {
		t.Fatalf("listFiles = %v, err=%v", files, err)
	}

	sk := &p31Sink{}
	if err := s.Gather(context.Background(), sk); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sk.edges) != 2 {
		t.Fatalf("got %d edges, want 2", len(sk.edges))
	}
	if sk.edges[0].ResourceKind != resourceKMSKey || sk.edges[1].ResourceKind != resourceSecret {
		t.Errorf("unexpected edge kinds: %+v", sk.edges)
	}

	// Sink error propagation.
	wantErr := errors.New("emit failed")
	if err := s.Gather(context.Background(), &p31Sink{err: wantErr, limit: 1}); !errors.Is(err, wantErr) {
		t.Errorf("Gather sink error = %v, want %v", err, wantErr)
	}

	// Context cancellation.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, &p31Sink{}); !errors.Is(err, context.Canceled) {
		t.Errorf("Gather canceled = %v, want context.Canceled", err)
	}

	// Corrupt gzip and missing file errors.
	badGZ := filepath.Join(dir, "03.json.gz")
	if err := os.WriteFile(badGZ, []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readRecords(badGZ); err == nil {
		t.Error("readRecords corrupt gz = nil, want error")
	}
	if err := s.Gather(context.Background(), &p31Sink{}); err == nil {
		t.Error("Gather with corrupt gz = nil, want error")
	}
	s.path = filepath.Join(dir, "missing.json")
	if err := s.Gather(context.Background(), &p31Sink{}); err == nil {
		t.Error("Gather missing path = nil, want error")
	}
}
