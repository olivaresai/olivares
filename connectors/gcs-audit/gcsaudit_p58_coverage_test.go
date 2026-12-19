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

	"github.com/olivaresai/olivares/connectors/internal/identity"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p58Sink struct {
	edges []model.EdgeObservation
	err   error
}

func (s *p58Sink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if e, ok := obs.(model.EdgeObservation); ok {
		s.edges = append(s.edges, e)
	}
	return nil
}

func TestClassifyMethodAllAndUnknownP58(t *testing.T) {
	reads := []string{
		"storage.objects.get",
		"storage.objects.list",
		"storage.buckets.get",
		"storage.buckets.list",
	}
	for _, m := range reads {
		if got := classifyMethod(m); got != model.ModeRead {
			t.Errorf("classifyMethod(%q) = %q, want %q", m, got, model.ModeRead)
		}
	}

	writes := []string{
		"storage.objects.create",
		"storage.objects.delete",
		"storage.objects.update",
	}
	for _, m := range writes {
		if got := classifyMethod(m); got != model.ModeWrite {
			t.Errorf("classifyMethod(%q) = %q, want %q", m, got, model.ModeWrite)
		}
	}

	for _, m := range []string{"", "storage.buckets.setIamPolicy", "storage.objects.getIamPolicy"} {
		if got := classifyMethod(m); got != model.ModeUnknown {
			t.Errorf("classifyMethod(%q) = %q, want %q", m, got, model.ModeUnknown)
		}
	}
}

func TestResolveResourceEdgeCasesP58(t *testing.T) {
	cases := []struct {
		name     string
		in       string
		wantKind string
		wantRef  string
		wantOK   bool
	}{
		{
			name:     "nested_object",
			in:       "projects/_/buckets/data-lake/objects/year=2026/month=06/part-0.parquet",
			wantKind: "gcs.object",
			wantRef:  "gs://data-lake/year=2026/month=06/part-0.parquet",
			wantOK:   true,
		},
		{
			name:     "bucket_clean",
			in:       "projects/_/buckets/data-lake",
			wantKind: "gcs.bucket",
			wantRef:  "gs://data-lake",
			wantOK:   true,
		},
		{
			name:     "bucket_trailing_slash",
			in:       "projects/_/buckets/data-lake/",
			wantKind: "gcs.bucket",
			wantRef:  "gs://data-lake",
			wantOK:   true,
		},
		{name: "no_buckets_segment", in: "projects/_/datasets/ds1", wantOK: false},
		{name: "empty_after_buckets", in: "projects/_/buckets/", wantOK: false},
		{name: "empty_bucket_before_objects", in: "projects/_/buckets//objects/file.txt", wantOK: false},
		{name: "empty_object_after_objects", in: "projects/_/buckets/data-lake/objects/", wantOK: false},
		{name: "slash_only_bucket", in: "projects/_/buckets//", wantOK: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kind, ref, ok := resolveResource(tc.in)
			if ok != tc.wantOK || kind != tc.wantKind || ref != tc.wantRef {
				t.Fatalf("resolveResource(%q) = (%q, %q, %v), want (%q, %q, %v)",
					tc.in, kind, ref, ok, tc.wantKind, tc.wantRef, tc.wantOK)
			}
		})
	}
}

func TestEntryFromLineAndParseTimeP58(t *testing.T) {
	if _, ok := entryFromLine([]byte("{bad-json")); ok {
		t.Fatal("entryFromLine accepted malformed JSON")
	}

	e, ok := entryFromLine([]byte(`{"timestamp":"2026-06-03T10:23:45.123456Z","protoPayload":{"serviceName":"storage.googleapis.com","methodName":"storage.objects.get","resourceName":"projects/_/buckets/b/objects/o","authenticationInfo":{"principalEmail":"svc@proj.iam.gserviceaccount.com"},"request":{"ignored":true}}}`))
	if !ok || e.ProtoPayload.ServiceName != gcsServiceName || e.ProtoPayload.MethodName != "storage.objects.get" {
		t.Fatalf("unexpected entry: %+v (ok=%v)", e, ok)
	}

	want := time.Date(2026, 6, 3, 10, 23, 45, 0, time.UTC)
	got, ok := parseTime(" 2026-06-03T06:23:45-04:00 ")
	if !ok || !got.Equal(want) || got.Location() != time.UTC {
		t.Fatalf("parseTime offset = (%v, %v), want %v UTC", got, ok, want)
	}
	if _, ok := parseTime("2026-06-03 10:23:45"); ok {
		t.Fatal("parseTime accepted non-RFC3339 timestamp")
	}
}

func TestBuildEdgeRejectionsAndSharedAccountsP58(t *testing.T) {
	src := New()
	src.shared = identity.ParseSharedAccounts("shared-sa@proj.iam.gserviceaccount.com")

	rejects := []entry{
		{
			Timestamp: "2026-06-03T10:23:45Z",
			ProtoPayload: protoPayload{
				ServiceName:        "bigquery.googleapis.com",
				MethodName:         "storage.objects.get",
				ResourceName:       "projects/_/buckets/b/objects/k",
				AuthenticationInfo: authenticationInfo{PrincipalEmail: "u@corp.internal"},
			},
		},
		{
			Timestamp: "bad-time",
			ProtoPayload: protoPayload{
				ServiceName:        gcsServiceName,
				MethodName:         "storage.objects.get",
				ResourceName:       "projects/_/buckets/b/objects/k",
				AuthenticationInfo: authenticationInfo{PrincipalEmail: "u@corp.internal"},
			},
		},
		{
			Timestamp: "2026-06-03T10:23:45Z",
			ProtoPayload: protoPayload{
				ServiceName:        gcsServiceName,
				MethodName:         "storage.objects.get",
				ResourceName:       "projects/_/notabucket/x",
				AuthenticationInfo: authenticationInfo{PrincipalEmail: "u@corp.internal"},
			},
		},
		{
			Timestamp: "2026-06-03T10:23:45Z",
			ProtoPayload: protoPayload{
				ServiceName:        gcsServiceName,
				MethodName:         "storage.objects.get",
				ResourceName:       "projects/_/buckets/b/objects/k",
				AuthenticationInfo: authenticationInfo{PrincipalEmail: "   "},
			},
		},
	}
	for i, e := range rejects {
		if _, ok := src.buildEdge(e); ok {
			t.Errorf("reject case %d unexpectedly emitted edge", i)
		}
	}

	edge, ok := src.buildEdge(entry{
		Timestamp: "2026-06-03T10:23:45Z",
		ProtoPayload: protoPayload{
			ServiceName:        gcsServiceName,
			MethodName:         "storage.objects.delete",
			ResourceName:       "projects/_/buckets/archive/objects/old.csv",
			AuthenticationInfo: authenticationInfo{PrincipalEmail: " shared-sa@proj.iam.gserviceaccount.com "},
		},
	})
	if !ok {
		t.Fatal("expected buildEdge to succeed")
	}
	if edge.OriginRef != "shared-sa@proj.iam.gserviceaccount.com" ||
		edge.Confidence != model.ConfidenceApproximate ||
		edge.Mode != model.ModeWrite ||
		edge.ResourceKind != "gcs.object" ||
		edge.ResourceRef != "gs://archive/old.csv" ||
		edge.Source != signalGCSAudit {
		t.Fatalf("unexpected edge: %+v", edge)
	}
}

func TestGatherBatchSinkErrorAndMissingFileP58(t *testing.T) {
	src := New()
	desc := src.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 3 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "  "}}); err == nil {
		t.Fatal("expected Open to reject blank path")
	}
	if err := src.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	dir := t.TempDir()
	logPath := filepath.Join(dir, "gcs.ndjson")
	content := "not-json\n" +
		`{"timestamp":"2026-06-03T10:23:45Z","protoPayload":{"serviceName":"compute.googleapis.com","methodName":"v1.compute.instances.get","resourceName":"projects/_/buckets/b","authenticationInfo":{"principalEmail":"a@corp.internal"}}}` + "\n" +
		`{"timestamp":"2026-06-03T10:23:46Z","protoPayload":{"serviceName":"storage.googleapis.com","methodName":"storage.buckets.get","resourceName":"projects/_/buckets/metrics","authenticationInfo":{"principalEmail":"a@corp.internal"}}}` + "\n"
	if err := os.WriteFile(logPath, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": logPath}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sink := &p58Sink{}
	if err := src.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.edges) != 1 || sink.edges[0].ResourceKind != "gcs.bucket" || sink.edges[0].ResourceRef != "gs://metrics" {
		t.Fatalf("unexpected gathered edges: %+v", sink.edges)
	}

	wantErr := errors.New("sink boom")
	if err := src.Gather(context.Background(), &p58Sink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather error = %v, want %v", err, wantErr)
	}

	if err := src.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": filepath.Join(dir, "missing.ndjson")}}); err != nil {
		t.Fatalf("Open missing: %v", err)
	}
	if err := src.Gather(context.Background(), &p58Sink{}); err == nil {
		t.Fatal("expected Gather to fail on missing file")
	}
}
