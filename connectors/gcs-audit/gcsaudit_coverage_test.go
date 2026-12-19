// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gcsaudit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type covSink struct {
	edges []model.EdgeObservation
	err   error
}

func (s *covSink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if e, ok := obs.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func TestCoverageClose(t *testing.T) {
	if err := New().Close(context.Background()); err != nil {
		t.Fatalf("Close returned unexpected error: %v", err)
	}
}

func TestCoverageOpenValidationAndOptions(t *testing.T) {
	ctx := context.Background()
	if err := New().Open(ctx, sdk.Config{Settings: map[string]string{"path": "  \t "}}); err == nil {
		t.Fatal("Open with whitespace-only path should fail")
	}

	s := New()
	if err := s.Open(ctx, sdk.Config{Settings: map[string]string{
		"path":            "  /tmp/gcs.ndjson  ",
		"follow":          "true",
		"shared_accounts": "etl@proj.iam.gserviceaccount.com",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.path != "/tmp/gcs.ndjson" || !s.follow {
		t.Errorf("got path=%q follow=%v, want /tmp/gcs.ndjson true", s.path, s.follow)
	}
	if got := s.shared.ConfidenceFor("etl@proj.iam.gserviceaccount.com"); got != model.ConfidenceApproximate {
		t.Errorf("shared confidence = %q, want approximate", got)
	}
}

func TestCoverageEntryFromLine(t *testing.T) {
	raw := []byte(`{"timestamp":"2026-06-03T10:00:00Z","protoPayload":{"serviceName":"storage.googleapis.com","methodName":"storage.objects.get","resourceName":"projects/_/buckets/b/objects/o","authenticationInfo":{"principalEmail":"a@b"}}}`)
	e, ok := entryFromLine(raw)
	if !ok {
		t.Fatal("entryFromLine returned ok=false for valid JSON")
	}
	if e.ProtoPayload.ServiceName != gcsServiceName || e.ProtoPayload.MethodName != "storage.objects.get" {
		t.Errorf("unexpected entry: %+v", e)
	}
	if _, ok := entryFromLine([]byte(`{not json`)); ok {
		t.Error("entryFromLine should reject invalid JSON")
	}
	if _, ok := entryFromLine(nil); ok {
		t.Error("entryFromLine should reject empty input")
	}
}

func TestCoverageBuildEdgeRejectionsAndSuccess(t *testing.T) {
	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path":            "unused",
		"shared_accounts": "pool@proj.iam.gserviceaccount.com",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	// Bucket-level read.
	bucketEdge, ok := s.buildEdge(entry{
		Timestamp: "2026-06-03T10:00:00Z",
		ProtoPayload: protoPayload{
			ServiceName:        gcsServiceName,
			MethodName:         "storage.buckets.get",
			ResourceName:       "projects/_/buckets/analytics",
			AuthenticationInfo: authenticationInfo{PrincipalEmail: "user@acme.com"},
		},
	})
	if !ok {
		t.Fatal("buildEdge(bucket) returned ok=false")
	}
	if bucketEdge.ResourceKind != "gcs.bucket" || bucketEdge.ResourceRef != "gs://analytics" ||
		bucketEdge.Mode != model.ModeRead || bucketEdge.Source != signalGCSAudit ||
		bucketEdge.Confidence != model.ConfidenceAttributed || bucketEdge.OriginKind != originKind {
		t.Errorf("unexpected bucket edge: %+v", bucketEdge)
	}

	// Object-level write with shared account and non-UTC offset.
	objEdge, ok := s.buildEdge(entry{
		Timestamp: "2026-06-03T12:30:00+02:00",
		ProtoPayload: protoPayload{
			ServiceName:        gcsServiceName,
			MethodName:         "storage.objects.create",
			ResourceName:       "projects/_/buckets/raw/objects/2026/06/data.parquet",
			AuthenticationInfo: authenticationInfo{PrincipalEmail: "  pool@proj.iam.gserviceaccount.com  "},
		},
	})
	if !ok {
		t.Fatal("buildEdge(object) returned ok=false")
	}
	wantTS := time.Date(2026, 6, 3, 10, 30, 0, 0, time.UTC)
	if objEdge.ResourceKind != "gcs.object" || objEdge.ResourceRef != "gs://raw/2026/06/data.parquet" ||
		objEdge.Mode != model.ModeWrite || objEdge.Confidence != model.ConfidenceApproximate ||
		objEdge.OriginRef != "pool@proj.iam.gserviceaccount.com" || !objEdge.ObservedAt.Equal(wantTS) {
		t.Errorf("unexpected object edge: %+v", objEdge)
	}

	// Unmapped method produces ModeUnknown.
	unkEdge, ok := s.buildEdge(entry{
		Timestamp: "2026-06-03T10:00:00Z",
		ProtoPayload: protoPayload{
			ServiceName:        gcsServiceName,
			MethodName:         "storage.objects.getIamPolicy",
			ResourceName:       "projects/_/buckets/raw/objects/a.txt",
			AuthenticationInfo: authenticationInfo{PrincipalEmail: "user@acme.com"},
		},
	})
	if !ok || unkEdge.Mode != model.ModeUnknown {
		t.Errorf("buildEdge(unmapped method) = (%+v, %v), want ModeUnknown and true", unkEdge, ok)
	}

	rejections := []struct {
		name string
		e    entry
	}{
		{
			name: "wrong service",
			e: entry{
				Timestamp: "2026-06-03T10:00:00Z",
				ProtoPayload: protoPayload{
					ServiceName:        "bigquery.googleapis.com",
					MethodName:         "storage.objects.get",
					ResourceName:       "projects/_/buckets/b/objects/o",
					AuthenticationInfo: authenticationInfo{PrincipalEmail: "a@b"},
				},
			},
		},
		{
			name: "bad timestamp",
			e: entry{
				Timestamp: "nope",
				ProtoPayload: protoPayload{
					ServiceName:        gcsServiceName,
					MethodName:         "storage.objects.get",
					ResourceName:       "projects/_/buckets/b/objects/o",
					AuthenticationInfo: authenticationInfo{PrincipalEmail: "a@b"},
				},
			},
		},
		{
			name: "unresolvable resource",
			e: entry{
				Timestamp: "2026-06-03T10:00:00Z",
				ProtoPayload: protoPayload{
					ServiceName:        gcsServiceName,
					MethodName:         "storage.objects.get",
					ResourceName:       "projects/_/datasets/d",
					AuthenticationInfo: authenticationInfo{PrincipalEmail: "a@b"},
				},
			},
		},
		{
			name: "blank principal",
			e: entry{
				Timestamp: "2026-06-03T10:00:00Z",
				ProtoPayload: protoPayload{
					ServiceName:        gcsServiceName,
					MethodName:         "storage.objects.get",
					ResourceName:       "projects/_/buckets/b/objects/o",
					AuthenticationInfo: authenticationInfo{PrincipalEmail: "   "},
				},
			},
		},
	}
	for _, tc := range rejections {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := s.buildEdge(tc.e); ok {
				t.Errorf("buildEdge(%s) = ok=true, want false", tc.name)
			}
		})
	}
}

func TestCoverageResolveResourceEdgeCases(t *testing.T) {
	if _, _, ok := resolveResource("projects/_/buckets//objects/file.csv"); ok {
		t.Error("empty bucket before /objects/ should return ok=false")
	}
	if _, _, ok := resolveResource("projects/_/buckets//"); ok {
		t.Error("slash-only bucket should return ok=false")
	}
	kind, ref, ok := resolveResource("projects/_/buckets/b/objects/a/b/c.parquet")
	if !ok || kind != "gcs.object" || ref != "gs://b/a/b/c.parquet" {
		t.Errorf("resolveResource(nested) = (%q, %q, %v)", kind, ref, ok)
	}
}

func TestCoverageGatherEdgeCases(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "gcs.ndjson")
	content := "{bad json\n" +
		`{"timestamp":"2026-06-03T10:00:00Z","protoPayload":{"serviceName":"iam.googleapis.com","methodName":"x","resourceName":"projects/_/buckets/b","authenticationInfo":{"principalEmail":"a@b"}}}` + "\n" +
		`{"timestamp":"2026-06-03T10:01:00Z","protoPayload":{"serviceName":"storage.googleapis.com","methodName":"storage.objects.delete","resourceName":"projects/_/buckets/b/objects/k","authenticationInfo":{"principalEmail":"a@b"}}}` + "\n"
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": p}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	sink := &covSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.edges) != 1 || sink.edges[0].ResourceRef != "gs://b/k" || sink.edges[0].Mode != model.ModeWrite {
		t.Fatalf("unexpected edges: %+v", sink.edges)
	}

	wantErr := errors.New("sink failed")
	if err := s.Gather(context.Background(), &covSink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Errorf("Gather sink error = %v, want %v", err, wantErr)
	}

	sMissing := New()
	if err := sMissing.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"path": filepath.Join(dir, "missing.ndjson"),
	}}); err != nil {
		t.Fatalf("Open missing: %v", err)
	}
	if err := sMissing.Gather(context.Background(), &covSink{}); err == nil {
		t.Error("Gather on missing file should return error")
	}
}
