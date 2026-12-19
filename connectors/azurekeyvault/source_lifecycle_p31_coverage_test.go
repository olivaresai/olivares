// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package azurekeyvault

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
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
	if d.Version == "" || d.Title == "" || d.Description == "" {
		t.Errorf("descriptor missing metadata: %+v", d)
	}
	if len(d.ConfigFields) != 1 || d.ConfigFields[0].Key != "path" || !d.ConfigFields[0].Required {
		t.Errorf("unexpected config fields: %+v", d.ConfigFields)
	}

	for _, bad := range []string{"", "   ", "\t\n"} {
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": bad}}); err == nil {
			t.Errorf("Open(%q) = nil, want error", bad)
		}
	}

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "  /tmp/audit.json  "}}); err != nil {
		t.Fatalf("Open valid path: %v", err)
	}
	if s.path != "/tmp/audit.json" {
		t.Errorf("s.path = %q, want /tmp/audit.json", s.path)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close() = %v, want nil", err)
	}
}

func TestBuildEdgeAllBranchesP31(t *testing.T) {
	s := New()
	validTime := "2026-05-01T12:30:45.123Z"
	wantTime, _ := time.Parse(time.RFC3339Nano, validTime)
	nestedID := json.RawMessage(`{"claim":{"appid":"app-1111"}}`)
	hsmID := json.RawMessage(`"{\"claim\":{\"oid\":\"oid-2222\"}}"`)

	tests := []struct {
		name     string
		rec      record
		wantOK   bool
		wantKind string
		wantMode model.AccessMode
		wantRef  string
		wantOrig string
	}{
		{
			name: "non-AuditEvent category skipped",
			rec: record{
				Time:          validTime,
				Category:      "AzurePolicyEvaluationDetails",
				OperationName: "SecretGet",
				ID:            "https://v.vault.azure.net/secrets/s1",
				Identity:      nestedID,
			},
			wantOK: false,
		},
		{
			name: "authentication operation skipped",
			rec: record{
				Time:          validTime,
				Category:      categoryAuditEvent,
				OperationName: "Authentication",
				ID:            "https://v.vault.azure.net/",
				Identity:      nestedID,
			},
			wantOK: false,
		},
		{
			name: "missing caller skipped",
			rec: record{
				Time:          validTime,
				Category:      categoryAuditEvent,
				OperationName: "SecretGet",
				ID:            "https://v.vault.azure.net/secrets/s1",
			},
			wantOK: false,
		},
		{
			name: "missing objectRef skipped",
			rec: record{
				Time:          validTime,
				Category:      categoryAuditEvent,
				OperationName: "SecretGet",
				Identity:      nestedID,
			},
			wantOK: false,
		},
		{
			name: "unparseable timestamp skipped",
			rec: record{
				Time:          "not-a-timestamp",
				Category:      categoryAuditEvent,
				OperationName: "SecretGet",
				ID:            "https://v.vault.azure.net/secrets/s1",
				Identity:      nestedID,
			},
			wantOK: false,
		},
		{
			name: "empty category accepted with query string stripped",
			rec: record{
				Time:          validTime,
				Category:      "",
				OperationName: "SecretSet",
				ID:            "https://v.vault.azure.net/secrets/db-pass?api-version=7.4&sig=SECRET",
				Identity:      nestedID,
			},
			wantOK:   true,
			wantKind: resourceSec,
			wantMode: model.ModeWrite,
			wantRef:  "https://v.vault.azure.net/secrets/db-pass",
			wantOrig: "app-1111",
		},
		{
			name: "managed HSM stringified identity with properties.id",
			rec: record{
				Time:          validTime,
				Category:      categoryAuditEvent,
				OperationName: "KeySign",
				Properties:    properties{ID: "https://hsm.managedhsm.azure.net/keys/k1/v1#frag"},
				Identity:      hsmID,
			},
			wantOK:   true,
			wantKind: resourceKey,
			wantMode: model.ModeRead,
			wantRef:  "https://hsm.managedhsm.azure.net/keys/k1/v1",
			wantOrig: "oid-2222",
		},
		{
			name: "certificate unknown op falls back to resourceId",
			rec: record{
				Time:          validTime,
				Category:      categoryAuditEvent,
				OperationName: "CertificateCustomOp",
				ResourceIDAlt: "  /SUBSCRIPTIONS/123/RESOURCEGROUPS/RG/PROVIDERS/MICROSOFT.KEYVAULT/VAULTS/V1  ",
				Identity:      nestedID,
			},
			wantOK:   true,
			wantKind: resourceCert,
			wantMode: model.ModeUnknown,
			wantRef:  "/subscriptions/123/resourcegroups/rg/providers/microsoft.keyvault/vaults/v1",
			wantOrig: "app-1111",
		},
		{
			name: "vault write operation",
			rec: record{
				Time:          validTime,
				Category:      categoryAuditEvent,
				OperationName: "VaultPatch",
				ResourceID:    "/Subscriptions/1/Vaults/MyVault",
				Identity:      nestedID,
			},
			wantOK:   true,
			wantKind: resourceVlt,
			wantMode: model.ModeWrite,
			wantRef:  "/subscriptions/1/vaults/myvault",
			wantOrig: "app-1111",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			edge, ok := s.buildEdge(tc.rec)
			if ok != tc.wantOK {
				t.Fatalf("buildEdge ok = %v, want %v (edge=%+v)", ok, tc.wantOK, edge)
			}
			if !ok {
				return
			}
			if edge.OriginKind != identity.OriginKind || edge.OriginRef != tc.wantOrig {
				t.Errorf("origin = (%q, %q), want (%q, %q)", edge.OriginKind, edge.OriginRef, identity.OriginKind, tc.wantOrig)
			}
			if edge.ResourceKind != tc.wantKind || edge.ResourceRef != tc.wantRef {
				t.Errorf("resource = (%q, %q), want (%q, %q)", edge.ResourceKind, edge.ResourceRef, tc.wantKind, tc.wantRef)
			}
			if edge.Mode != tc.wantMode {
				t.Errorf("mode = %q, want %q", edge.Mode, tc.wantMode)
			}
			if edge.Source != signalAzureDiag || edge.Confidence != model.ConfidenceAttributed {
				t.Errorf("source/conf = (%q, %q)", edge.Source, edge.Confidence)
			}
			if edge.ToolRef != tc.rec.OperationName || !edge.ObservedAt.Equal(wantTime) {
				t.Errorf("tool/time = (%q, %v), want (%q, %v)", edge.ToolRef, edge.ObservedAt, tc.rec.OperationName, wantTime)
			}
		})
	}
}

func TestListFilesAndReadRecordsGzipP31(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "nested.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ignore.txt"), []byte("ignored"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec1 := `{"records":[{"time":"2026-05-01T10:00:00Z","category":"AuditEvent","operationName":"SecretGet","id":"https://v.vault.azure.net/secrets/a","identity":{"claim":{"appid":"app-a"}}}]}`
	rec2 := `{"time":"2026-05-01T10:05:00Z","category":"AuditEvent","operationName":"KeyCreate","id":"https://v.vault.azure.net/keys/b","identity":{"claim":{"appid":"app-b"}}}` + "\n"

	f1 := filepath.Join(dir, "b.json")
	f2 := filepath.Join(dir, "a.json.gz")
	if err := os.WriteFile(f1, []byte(rec1), 0o600); err != nil {
		t.Fatal(err)
	}
	p31WriteGzip(t, f2, []byte(rec2))

	s := New()
	s.path = dir
	files, err := s.listFiles()
	if err != nil {
		t.Fatalf("listFiles dir: %v", err)
	}
	if len(files) != 2 || files[0] != f2 || files[1] != f1 {
		t.Fatalf("listFiles = %v, want [%s %s]", files, f2, f1)
	}

	// Single file path.
	s.path = f1
	single, err := s.listFiles()
	if err != nil || len(single) != 1 || single[0] != f1 {
		t.Fatalf("listFiles single = %v, err=%v", single, err)
	}

	// Nonexistent path.
	s.path = filepath.Join(dir, "does-not-exist.json")
	if _, err := s.listFiles(); err == nil {
		t.Error("listFiles nonexistent = nil, want error")
	}

	// readRecords on .json and .json.gz.
	r1, err := readRecords(f1)
	if err != nil || len(r1) != 1 {
		t.Fatalf("readRecords json: len=%d err=%v", len(r1), err)
	}
	r2, err := readRecords(f2)
	if err != nil || len(r2) != 1 {
		t.Fatalf("readRecords gz: len=%d err=%v", len(r2), err)
	}

	// Corrupt gzip file.
	badGZ := filepath.Join(dir, "corrupt.json.gz")
	if err := os.WriteFile(badGZ, []byte("not-gzip-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readRecords(badGZ); err == nil {
		t.Error("readRecords corrupt gz = nil, want error")
	}
	if _, err := readRecords(filepath.Join(dir, "missing.json")); err == nil {
		t.Error("readRecords missing = nil, want error")
	}
}

func TestGatherDirectoryGzipCancelAndSinkErrorP31(t *testing.T) {
	dir := t.TempDir()
	rec1 := `{"records":[{"time":"2026-05-01T10:00:00Z","category":"AuditEvent","operationName":"SecretGet","id":"https://v.vault.azure.net/secrets/a","identity":{"claim":{"appid":"app-a"}}}]}`
	rec2 := `{"time":"2026-05-01T10:05:00Z","category":"AuditEvent","operationName":"KeyCreate","id":"https://v.vault.azure.net/keys/b","identity":{"claim":{"appid":"app-b"}}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "01.json"), []byte(rec1), 0o600); err != nil {
		t.Fatal(err)
	}
	p31WriteGzip(t, filepath.Join(dir, "02.json.gz"), []byte(rec2))

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sk := &p31Sink{}
	if err := s.Gather(context.Background(), sk); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sk.edges) != 2 {
		t.Fatalf("got %d edges, want 2: %+v", len(sk.edges), sk.edges)
	}
	if sk.edges[0].OriginRef != "app-a" || sk.edges[1].OriginRef != "app-b" {
		t.Errorf("unexpected edge order: %+v", sk.edges)
	}

	// Sink error propagation.
	wantErr := errors.New("sink boom")
	errSink := &p31Sink{err: wantErr, limit: 1}
	if err := s.Gather(context.Background(), errSink); !errors.Is(err, wantErr) {
		t.Errorf("Gather sink error = %v, want %v", err, wantErr)
	}

	// Context cancellation.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, &p31Sink{}); !errors.Is(err, context.Canceled) {
		t.Errorf("Gather canceled = %v, want context.Canceled", err)
	}

	// Missing path error from Gather.
	sMissing := New()
	sMissing.path = filepath.Join(dir, "no-such-file.json")
	if err := sMissing.Gather(context.Background(), &p31Sink{}); err == nil {
		t.Error("Gather missing path = nil, want error")
	}

	// Corrupt gzip error from Gather.
	badDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(badDir, "bad.json.gz"), []byte("invalid"), 0o600); err != nil {
		t.Fatal(err)
	}
	sBad := New()
	sBad.path = badDir
	if err := sBad.Gather(context.Background(), &p31Sink{}); err == nil {
		t.Error("Gather corrupt gz = nil, want error")
	} else if !strings.Contains(err.Error(), "gzip") {
		t.Logf("corrupt gz returned non-gzip error string: %v", err)
	}
}
