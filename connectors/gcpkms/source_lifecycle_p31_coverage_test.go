// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gcpkms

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
	if len(d.ConfigFields) != 1 || d.ConfigFields[0].Key != "path" || !d.ConfigFields[0].Required {
		t.Errorf("unexpected config fields: %+v", d.ConfigFields)
	}

	for _, bad := range []string{"", "   ", "\t"} {
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": bad}}); err == nil {
			t.Errorf("Open(%q) = nil, want error", bad)
		}
	}

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "  /tmp/gcp.json  "}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.path != "/tmp/gcp.json" {
		t.Errorf("s.path = %q, want /tmp/gcp.json", s.path)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close() = %v, want nil", err)
	}
}

func TestBuildEdgeAllBranchesP31(t *testing.T) {
	s := New()
	ts := "2026-05-01T15:00:00.500Z"
	wantTime, _ := time.Parse(time.RFC3339Nano, ts)

	tests := []struct {
		name     string
		e        entry
		wantOK   bool
		wantKind string
		wantMode model.AccessMode
		wantRef  string
		wantOrig string
	}{
		{
			name: "non-KMS service skipped",
			e: entry{
				Timestamp: ts,
				ProtoPayload: protoPayload{
					ServiceName:        "compute.googleapis.com",
					MethodName:         "v1.compute.instances.insert",
					ResourceName:       "projects/p1/zones/us-central1-a/instances/vm1",
					AuthenticationInfo: authenticationInfo{PrincipalEmail: "sa@p1.iam.gserviceaccount.com"},
				},
			},
			wantOK: false,
		},
		{
			name: "empty resourceName skipped",
			e: entry{
				Timestamp: ts,
				ProtoPayload: protoPayload{
					ServiceName:        kmsServiceName,
					MethodName:         kmsMethodPrefix + "Decrypt",
					ResourceName:       "   ",
					AuthenticationInfo: authenticationInfo{PrincipalEmail: "sa@p1.iam.gserviceaccount.com"},
				},
			},
			wantOK: false,
		},
		{
			name: "empty principalEmail skipped",
			e: entry{
				Timestamp: ts,
				ProtoPayload: protoPayload{
					ServiceName:        kmsServiceName,
					MethodName:         kmsMethodPrefix + "Decrypt",
					ResourceName:       "projects/p1/locations/global/keyRings/r1/cryptoKeys/k1",
					AuthenticationInfo: authenticationInfo{PrincipalEmail: ""},
				},
			},
			wantOK: false,
		},
		{
			name: "invalid timestamp skipped",
			e: entry{
				Timestamp: "not-a-time",
				ProtoPayload: protoPayload{
					ServiceName:        kmsServiceName,
					MethodName:         kmsMethodPrefix + "Decrypt",
					ResourceName:       "projects/p1/locations/global/keyRings/r1/cryptoKeys/k1",
					AuthenticationInfo: authenticationInfo{PrincipalEmail: "sa@p1.iam.gserviceaccount.com"},
				},
			},
			wantOK: false,
		},
		{
			name: "KMS read with whitespace trimming",
			e: entry{
				Timestamp: ts,
				ProtoPayload: protoPayload{
					ServiceName:        kmsServiceName,
					MethodName:         kmsMethodPrefix + "AsymmetricSign",
					ResourceName:       "  projects/p1/locations/global/keyRings/r1/cryptoKeys/k1  ",
					AuthenticationInfo: authenticationInfo{PrincipalEmail: "  signer@p1.iam.gserviceaccount.com  "},
				},
			},
			wantOK:   true,
			wantKind: resourceKMSKey,
			wantMode: model.ModeRead,
			wantRef:  "projects/p1/locations/global/keyRings/r1/cryptoKeys/k1",
			wantOrig: "signer@p1.iam.gserviceaccount.com",
		},
		{
			name: "KMS unknown method yields ModeUnknown",
			e: entry{
				Timestamp: ts,
				ProtoPayload: protoPayload{
					ServiceName:        kmsServiceName,
					MethodName:         kmsMethodPrefix + "CustomFutureOp",
					ResourceName:       "projects/p1/locations/global/keyRings/r1/cryptoKeys/k1",
					AuthenticationInfo: authenticationInfo{PrincipalEmail: "sa@p1.iam.gserviceaccount.com"},
				},
			},
			wantOK:   true,
			wantKind: resourceKMSKey,
			wantMode: model.ModeUnknown,
			wantRef:  "projects/p1/locations/global/keyRings/r1/cryptoKeys/k1",
			wantOrig: "sa@p1.iam.gserviceaccount.com",
		},
		{
			name: "Secret Manager write",
			e: entry{
				Timestamp: ts,
				ProtoPayload: protoPayload{
					ServiceName:        secretServiceName,
					MethodName:         secretMethodPrefix + "AddSecretVersion",
					ResourceName:       "projects/p1/secrets/db-pass",
					AuthenticationInfo: authenticationInfo{PrincipalEmail: "admin@example.com"},
				},
			},
			wantOK:   true,
			wantKind: resourceSecret,
			wantMode: model.ModeWrite,
			wantRef:  "projects/p1/secrets/db-pass",
			wantOrig: "admin@example.com",
		},
		{
			name: "Secret Manager unknown method yields ModeUnknown",
			e: entry{
				Timestamp: ts,
				ProtoPayload: protoPayload{
					ServiceName:        secretServiceName,
					MethodName:         secretMethodPrefix + "FutureSecretOp",
					ResourceName:       "projects/p1/secrets/db-pass",
					AuthenticationInfo: authenticationInfo{PrincipalEmail: "admin@example.com"},
				},
			},
			wantOK:   true,
			wantKind: resourceSecret,
			wantMode: model.ModeUnknown,
			wantRef:  "projects/p1/secrets/db-pass",
			wantOrig: "admin@example.com",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			edge, ok := s.buildEdge(tc.e)
			if ok != tc.wantOK {
				t.Fatalf("buildEdge ok = %v, want %v (edge=%+v)", ok, tc.wantOK, edge)
			}
			if !ok {
				return
			}
			if edge.OriginKind != identity.OriginKind || edge.OriginRef != tc.wantOrig {
				t.Errorf("origin = (%q, %q), want (%q, %q)", edge.OriginKind, edge.OriginRef, identity.OriginKind, tc.wantOrig)
			}
			if edge.ResourceKind != tc.wantKind || edge.ResourceRef != tc.wantRef || edge.Mode != tc.wantMode {
				t.Errorf("resource/mode = (%q, %q, %q), want (%q, %q, %q)", edge.ResourceKind, edge.ResourceRef, edge.Mode, tc.wantKind, tc.wantRef, tc.wantMode)
			}
			if edge.Source != signalGCPAudit || edge.Confidence != model.ConfidenceAttributed || !edge.ObservedAt.Equal(wantTime) {
				t.Errorf("unexpected metadata: %+v", edge)
			}
		})
	}
}

func TestProjectHelperP31(t *testing.T) {
	tests := []struct {
		in     string
		want   string
		wantOK bool
	}{
		{"projects/my-proj/locations/global/keyRings/r1", "my-proj", true},
		{"projects/solo-proj", "solo-proj", true},
		{"//cloudkms.googleapis.com/projects/prefixed-proj/locations/us", "prefixed-proj", true},
		{"projects/", "", false},
		{"locations/global/keyRings/r1", "", false},
		{"", "", false},
	}
	for _, tc := range tests {
		got, ok := project(tc.in)
		if ok != tc.wantOK || got != tc.want {
			t.Errorf("project(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.wantOK)
		}
	}
}

func TestListFilesReadEntriesAndGatherP31(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sub.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.log"), []byte("skip"), 0o600); err != nil {
		t.Fatal(err)
	}
	f1 := filepath.Join(dir, "01.json")
	f2 := filepath.Join(dir, "02.json.gz")
	e1 := `{"entries":[{"timestamp":"2026-05-01T10:00:00Z","protoPayload":{"serviceName":"cloudkms.googleapis.com","methodName":"google.cloud.kms.v1.KeyManagementService.Decrypt","resourceName":"projects/p1/locations/global/keyRings/r1/cryptoKeys/k1","authenticationInfo":{"principalEmail":"a@p1.iam.gserviceaccount.com"}}}]}`
	e2 := `{"timestamp":"2026-05-01T10:01:00Z","protoPayload":{"serviceName":"secretmanager.googleapis.com","methodName":"google.cloud.secretmanager.v1.SecretManagerService.AccessSecretVersion","resourceName":"projects/p1/secrets/s1/versions/1","authenticationInfo":{"principalEmail":"b@p1.iam.gserviceaccount.com"}}}` + "\n"
	if err := os.WriteFile(f1, []byte(e1), 0o600); err != nil {
		t.Fatal(err)
	}
	p31WriteGzip(t, f2, []byte(e2))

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
	wantErr := errors.New("sink failed")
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
	if err := os.WriteFile(badGZ, []byte("bad-gz"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readEntries(badGZ); err == nil {
		t.Error("readEntries corrupt gz = nil, want error")
	}
	if err := s.Gather(context.Background(), &p31Sink{}); err == nil {
		t.Error("Gather corrupt gz = nil, want error")
	}
	s.path = filepath.Join(dir, "missing.json")
	if err := s.Gather(context.Background(), &p31Sink{}); err == nil {
		t.Error("Gather missing path = nil, want error")
	}
}
