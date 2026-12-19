// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package azurekeyvault

import (
	"compress/gzip"
	"context"
	"encoding/json"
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

func TestCallerClaimsAndManagedHSMP59(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"empty identity", "", ""},
		{"invalid json", "{not-json", ""},
		{"appid preferred over oid and upn", `{"claim":{"appid":"app-1","oid":"oid-1","upn":"u@example.com"}}`, "app-1"},
		{"full oid claim", `{"claim":{"http://schemas.microsoft.com/identity/claims/objectidentifier":"oid-full","upn":"u@example.com"}}`, "oid-full"},
		{"short oid claim", `{"claim":{"oid":"oid-short"}}`, "oid-short"},
		{"full upn claim", `{"claim":{"http://schemas.xmlsoap.org/ws/2005/05/identity/claims/upn":"user@example.com"}}`, "user@example.com"},
		{"short upn claim", `{"claim":{"upn":"short@example.com"}}`, "short@example.com"},
		{"non-string claim skipped", `{"claim":{"appid":12345,"upn":"fallback@example.com"}}`, "fallback@example.com"},
		{"managed hsm stringified json", `"{\"claim\":{\"appid\":\"hsm-app-1\"}}"`, "hsm-app-1"},
		{"no matching claims", `{"claim":{"other":"val"}}`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := record{Identity: json.RawMessage(tc.raw)}
			if got := r.caller(); got != tc.want {
				t.Errorf("caller() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestClassifyOperationsAndObjectRefP59(t *testing.T) {
	cases := []struct {
		op       string
		wantKind string
		wantMode model.AccessMode
		wantOK   bool
	}{
		{"VaultGet", resourceVlt, model.ModeRead, true},
		{"VaultPut", resourceVlt, model.ModeWrite, true},
		{"VaultCustomOp", resourceVlt, model.ModeUnknown, true},
		{"KeyDecrypt", resourceKey, model.ModeRead, true},
		{"KeyRotate", resourceKey, model.ModeWrite, true},
		{"KeyCustomOp", resourceKey, model.ModeUnknown, true},
		{"SecretList", resourceSec, model.ModeRead, true},
		{"SecretSet", resourceSec, model.ModeWrite, true},
		{"CertificateGet", resourceCert, model.ModeRead, true},
		{"CertificateImport", resourceCert, model.ModeWrite, true},
		{"Authentication", "", model.ModeUnknown, false},
		{"", "", model.ModeUnknown, false},
	}
	for _, tc := range cases {
		kind, mode, ok := classify(record{OperationName: tc.op})
		if kind != tc.wantKind || mode != tc.wantMode || ok != tc.wantOK {
			t.Errorf("classify(%q) = (%q, %v, %v), want (%q, %v, %v)", tc.op, kind, mode, ok, tc.wantKind, tc.wantMode, tc.wantOK)
		}
	}

	r1 := record{ID: "https://v.vault.azure.net/secrets/s1?sig=SECRET#frag"}
	if got := r1.objectRef(); got != "https://v.vault.azure.net/secrets/s1" {
		t.Errorf("objectRef(ID) = %q", got)
	}
	r2 := record{Properties: properties{ID: "https://v.vault.azure.net/keys/k1?api-version=7.4"}}
	if got := r2.objectRef(); got != "https://v.vault.azure.net/keys/k1" {
		t.Errorf("objectRef(Properties.ID) = %q", got)
	}
	r3 := record{ResourceIDAlt: "  /SUBSCRIPTIONS/123/RESOURCEGROUPS/RG/VAULTS/V1  "}
	if got := r3.objectRef(); got != "/subscriptions/123/resourcegroups/rg/vaults/v1" {
		t.Errorf("objectRef(ResourceIDAlt) = %q", got)
	}
	if got := stripQuery("https://v.vault.azure.net/keys/k1"); got != "https://v.vault.azure.net/keys/k1" {
		t.Errorf("stripQuery(plain) = %q", got)
	}
}

func TestRecordsFromBytesAndParseTimeP59(t *testing.T) {
	wrapped := []byte(`{"records":[{"operationName":"SecretGet"}]}`)
	if recs := recordsFromBytes(wrapped); len(recs) != 1 || recs[0].OperationName != "SecretGet" {
		t.Fatalf("wrapped records = %+v", recs)
	}

	arr := []byte(`[{"operationName":"KeyGet"},{"operationName":"KeySign"}]`)
	if recs := recordsFromBytes(arr); len(recs) != 2 {
		t.Fatalf("array records = %+v", recs)
	}

	ndjson := []byte("\n{\"operationName\":\"VaultGet\"}\nnot-json\n{\"operationName\":\"SecretSet\"}\n")
	if recs := recordsFromBytes(ndjson); len(recs) != 2 {
		t.Fatalf("ndjson records = %+v", recs)
	}

	singlePretty := []byte("{\n  \"operationName\": \"CertificateGet\"\n}")
	if recs := recordsFromBytes(singlePretty); len(recs) != 1 || recs[0].OperationName != "CertificateGet" {
		t.Fatalf("single pretty record = %+v", recs)
	}

	if recs := recordsFromBytes([]byte(`{"unrelated":true}`)); len(recs) != 0 {
		t.Fatalf("unrelated = %+v, want nil", recs)
	}

	ts, ok := parseTime(" 2026-05-01T10:20:30.123456Z ")
	if !ok || ts.Location() != time.UTC || ts.Year() != 2026 {
		t.Fatalf("parseTime RFC3339Nano = %v, %v", ts, ok)
	}
	ts2, ok2 := parseTime("2026-05-01T12:00:00+02:00")
	if !ok2 || ts2.Hour() != 10 {
		t.Fatalf("parseTime RFC3339 = %v, %v", ts2, ok2)
	}
	if _, ok := parseTime("not-a-time"); ok {
		t.Fatal("parseTime invalid expected false")
	}
}

func TestBuildEdgeFilteringP59(t *testing.T) {
	s := New()
	valid := record{
		Time:          "2026-05-01T10:00:00Z",
		Category:      categoryAuditEvent,
		OperationName: "SecretGet",
		ResourceID:    "/SUBS/1/VAULTS/V1",
		Identity:      json.RawMessage(`{"claim":{"appid":"sp-1"}}`),
	}

	edge, ok := s.buildEdge(valid)
	if !ok || edge.ResourceKind != resourceSec || edge.Mode != model.ModeRead || edge.OriginRef != "sp-1" {
		t.Fatalf("buildEdge valid = %+v, %v", edge, ok)
	}

	badCat := valid
	badCat.Category = "AzurePolicyEvaluationDetails"
	if _, ok := s.buildEdge(badCat); ok {
		t.Error("non-AuditEvent category should be skipped")
	}

	noCaller := valid
	noCaller.Identity = nil
	if _, ok := s.buildEdge(noCaller); ok {
		t.Error("missing caller should be skipped")
	}

	noRef := valid
	noRef.ResourceID = ""
	if _, ok := s.buildEdge(noRef); ok {
		t.Error("missing objectRef should be skipped")
	}

	badTime := valid
	badTime.Time = "bad"
	if _, ok := s.buildEdge(badTime); ok {
		t.Error("bad time should be skipped")
	}
}

func TestGatherDirectoryGzipAndCancelP59(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 1 {
		t.Fatalf("Descriptor() = %+v", desc)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err == nil {
		t.Fatal("Open with empty path expected error")
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "subdir.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ignore.txt"), []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}

	recJSON := `{"time":"2026-05-01T10:00:00Z","category":"AuditEvent","operationName":"KeySign","resourceId":"/subs/1/vaults/v1","identity":{"claim":{"oid":"oid-1"}}}`
	gzPath := filepath.Join(dir, "01.json.gz")
	f, err := os.Create(gzPath)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(f)
	if _, err := gw.Write([]byte(recJSON)); err != nil {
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
	if len(sk.edges) != 1 || sk.edges[0].OriginRef != "oid-1" {
		t.Fatalf("Gather(dir) edges = %+v", sk.edges)
	}

	// Sink error propagates.
	wantErr := errors.New("sink boom")
	if err := s.Gather(context.Background(), &sinkP59{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather sink err = %v, want %v", err, wantErr)
	}

	// Canceled context propagates.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, &sinkP59{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather canceled = %v, want context.Canceled", err)
	}
}
