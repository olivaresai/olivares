// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package gcpkms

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

func TestClassifyServicesAndMethodsP59(t *testing.T) {
	cases := []struct {
		service  string
		method   string
		wantKind string
		wantMode model.AccessMode
		wantOK   bool
	}{
		{kmsServiceName, kmsMethodPrefix + "Decrypt", resourceKMSKey, model.ModeRead, true},
		{kmsServiceName, kmsMethodPrefix + "CreateCryptoKey", resourceKMSKey, model.ModeWrite, true},
		{kmsServiceName, kmsMethodPrefix + "UnknownKmsMethod", resourceKMSKey, model.ModeUnknown, true},
		{secretServiceName, string(secretMethodPrefix) + "AccessSecretVersion", resourceSecret, model.ModeRead, true},
		{secretServiceName, string(secretMethodPrefix) + "AddSecretVersion", resourceSecret, model.ModeWrite, true},
		{secretServiceName, string(secretMethodPrefix) + "UnknownSecretMethod", resourceSecret, model.ModeUnknown, true},
		{"storage.googleapis.com", "storage.objects.get", "", model.ModeUnknown, false},
	}
	for _, tc := range cases {
		e := entry{ProtoPayload: protoPayload{ServiceName: tc.service, MethodName: tc.method}}
		kind, mode, ok := classify(e)
		if kind != tc.wantKind || mode != tc.wantMode || ok != tc.wantOK {
			t.Errorf("classify(%q, %q) = (%q, %v, %v), want (%q, %v, %v)", tc.service, tc.method, kind, mode, ok, tc.wantKind, tc.wantMode, tc.wantOK)
		}
	}
}

func TestProjectExtractionAndParseTimeP59(t *testing.T) {
	if p, ok := project("projects/prod-proj/locations/global/keyRings/r1/cryptoKeys/k1"); !ok || p != "prod-proj" {
		t.Errorf("project(full) = %q, %v", p, ok)
	}
	if p, ok := project("projects/only-proj"); !ok || p != "only-proj" {
		t.Errorf("project(tail) = %q, %v", p, ok)
	}
	if _, ok := project("projects/"); ok {
		t.Error("project(empty after slash) expected false")
	}
	if _, ok := project("locations/global/keyRings/r1"); ok {
		t.Error("project(missing segment) expected false")
	}

	ts, ok := parseTime(" 2026-07-01T15:04:05.999Z ")
	if !ok || ts.Location() != time.UTC || ts.Year() != 2026 {
		t.Fatalf("parseTime nano = %v, %v", ts, ok)
	}
	ts2, ok2 := parseTime("2026-07-01T17:04:05+02:00")
	if !ok2 || ts2.Hour() != 15 {
		t.Fatalf("parseTime offset = %v, %v", ts2, ok2)
	}
	if _, ok := parseTime("not-a-timestamp"); ok {
		t.Fatal("parseTime invalid expected false")
	}
}

func TestEntriesFromBytesFormatsP59(t *testing.T) {
	wrapped := []byte(`{"entries":[{"protoPayload":{"serviceName":"cloudkms.googleapis.com"}}]}`)
	if got := entriesFromBytes(wrapped); len(got) != 1 {
		t.Fatalf("wrapped entries = %+v", got)
	}

	arr := []byte(`[{"protoPayload":{"serviceName":"cloudkms.googleapis.com"}},{"protoPayload":{"serviceName":"secretmanager.googleapis.com"}}]`)
	if got := entriesFromBytes(arr); len(got) != 2 {
		t.Fatalf("array entries = %+v", got)
	}

	ndjson := []byte("\n{\"protoPayload\":{\"serviceName\":\"cloudkms.googleapis.com\"}}\nbad-line\n{\"protoPayload\":{\"serviceName\":\"secretmanager.googleapis.com\"}}\n")
	if got := entriesFromBytes(ndjson); len(got) != 2 {
		t.Fatalf("ndjson entries = %+v", got)
	}

	singlePretty := []byte("{\n  \"protoPayload\": {\n    \"serviceName\": \"cloudkms.googleapis.com\"\n  }\n}")
	if got := entriesFromBytes(singlePretty); len(got) != 1 {
		t.Fatalf("single pretty entry = %+v", got)
	}

	if got := entriesFromBytes([]byte(`{"other":1}`)); len(got) != 0 {
		t.Fatalf("unrelated = %+v, want nil", got)
	}
}

func TestBuildEdgeFilteringP59(t *testing.T) {
	s := New()
	valid := entry{
		Timestamp: "2026-07-01T15:04:05Z",
		ProtoPayload: protoPayload{
			ServiceName:        kmsServiceName,
			MethodName:         kmsMethodPrefix + "AsymmetricSign",
			ResourceName:       "projects/p1/locations/global/keyRings/r1/cryptoKeys/k1",
			AuthenticationInfo: authenticationInfo{PrincipalEmail: "svc@p1.iam.gserviceaccount.com"},
		},
	}
	edge, ok := s.buildEdge(valid)
	if !ok || edge.Source != signalGCPAudit || edge.Mode != model.ModeRead || edge.OriginRef != "svc@p1.iam.gserviceaccount.com" {
		t.Fatalf("buildEdge valid = %+v, %v", edge, ok)
	}

	badSvc := valid
	badSvc.ProtoPayload.ServiceName = "compute.googleapis.com"
	if _, ok := s.buildEdge(badSvc); ok {
		t.Error("non-KMS/Secret service should be skipped")
	}

	noRes := valid
	noRes.ProtoPayload.ResourceName = "   "
	if _, ok := s.buildEdge(noRes); ok {
		t.Error("empty resourceName should be skipped")
	}

	noPrincipal := valid
	noPrincipal.ProtoPayload.AuthenticationInfo.PrincipalEmail = ""
	if _, ok := s.buildEdge(noPrincipal); ok {
		t.Error("empty principalEmail should be skipped")
	}

	badTime := valid
	badTime.Timestamp = "bad"
	if _, ok := s.buildEdge(badTime); ok {
		t.Error("bad timestamp should be skipped")
	}
}

func TestGatherDirectoryGzipAndCancelP59(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 1 {
		t.Fatalf("Descriptor() = %+v", desc)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err == nil {
		t.Fatal("Open empty path expected error")
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "nested.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	gzPath := filepath.Join(dir, "audit.json.gz")
	f, err := os.Create(gzPath)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(f)
	payload := `{"timestamp":"2026-07-01T15:04:05Z","protoPayload":{"serviceName":"secretmanager.googleapis.com","methodName":"google.cloud.secretmanager.v1.SecretManagerService.AccessSecretVersion","resourceName":"projects/p1/secrets/s1/versions/1","authenticationInfo":{"principalEmail":"app@p1.iam.gserviceaccount.com"}}}`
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
	if len(sk.edges) != 1 || sk.edges[0].ResourceKind != resourceSecret || sk.edges[0].Mode != model.ModeRead {
		t.Fatalf("Gather(dir) edges = %+v", sk.edges)
	}

	wantErr := errors.New("emit failed")
	if err := s.Gather(context.Background(), &sinkP59{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather sink err = %v, want %v", err, wantErr)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, &sinkP59{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather canceled = %v, want context.Canceled", err)
	}
}
