// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package argocd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p31Sink struct {
	findings []model.FindingReport
	err      error
	limit    int
}

func (s *p31Sink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil && (s.limit == 0 || len(s.findings) >= s.limit) {
		return s.err
	}
	if f, ok := obs.(model.FindingReport); ok {
		s.findings = append(s.findings, f)
	}
	return nil
}

func TestDescriptorOpenCloseClockAndNonEmptyP31(t *testing.T) {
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
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "  /tmp/apps.yaml  "}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.path != "/tmp/apps.yaml" {
		t.Errorf("s.path = %q, want /tmp/apps.yaml", s.path)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close() = %v, want nil", err)
	}

	if s.clock().IsZero() {
		t.Error("default clock returned zero time")
	}
	fixed := time.Date(2026, 6, 15, 9, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return fixed }
	if !s.clock().Equal(fixed) {
		t.Errorf("injected clock = %v, want %v", s.clock(), fixed)
	}

	if got := nonEmpty("abc", "fallback"); got != "abc" {
		t.Errorf("nonEmpty(abc, fallback) = %q, want abc", got)
	}
	if got := nonEmpty("", "fallback"); got != "fallback" {
		t.Errorf("nonEmpty('', fallback) = %q, want fallback", got)
	}
}

func TestSyncHealthAndOpFindingsP31(t *testing.T) {
	now := time.Date(2026, 6, 15, 9, 0, 0, 0, time.UTC)
	subject := "argocd/orders"

	syncCases := []struct {
		status   string
		wantSev  model.Severity
		wantSubs string
	}{
		{syncSynced, model.SeverityInfo, "sync=Synced"},
		{syncOutOfSync, model.SeverityMedium, "OutOfSync"},
		{"Unknown", model.SeverityMedium, "sync=Unknown"},
		{"", model.SeverityMedium, "sync=Unknown"},
		{"CustomState", model.SeverityMedium, "sync=CustomState"},
	}
	for _, tc := range syncCases {
		f := syncFinding(subject, tc.status, now)
		if f.Kind != kindSync || f.Severity != tc.wantSev || !strings.Contains(f.Title, tc.wantSubs) {
			t.Errorf("syncFinding(%q) = %+v, want sev=%s substr=%q", tc.status, f, tc.wantSev, tc.wantSubs)
		}
	}

	healthCases := []struct {
		status   string
		wantSev  model.Severity
		wantSubs string
	}{
		{healthHealthy, model.SeverityInfo, "health=Healthy"},
		{healthProgressing, model.SeverityInfo, "health=Progressing"},
		{healthSuspended, model.SeverityInfo, "health=Suspended"},
		{healthMissing, model.SeverityMedium, "health=Missing"},
		{healthDegraded, model.SeverityHigh, "health=Degraded"},
		{"Unknown", model.SeverityMedium, "health=Unknown"},
		{"", model.SeverityMedium, "health=Unknown"},
		{"Other", model.SeverityMedium, "health=Other"},
	}
	for _, tc := range healthCases {
		f := healthFinding(subject, tc.status, now)
		if f.Kind != kindHealth || f.Severity != tc.wantSev || !strings.Contains(f.Title, tc.wantSubs) {
			t.Errorf("healthFinding(%q) = %+v, want sev=%s substr=%q", tc.status, f, tc.wantSev, tc.wantSubs)
		}
	}

	for _, phase := range []string{phaseError, phaseFailed, "  Error  "} {
		op := opFinding(subject, phase, now)
		if op == nil || op.Kind != kindOperation || op.Severity != model.SeverityHigh {
			t.Errorf("opFinding(%q) = %+v, want High operation finding", phase, op)
		}
	}
	for _, phase := range []string{"", "Succeeded", "Running", "Terminating"} {
		if op := opFinding(subject, phase, now); op != nil {
			t.Errorf("opFinding(%q) = %+v, want nil", phase, op)
		}
	}
}

func TestBuildFindingsBranchesP31(t *testing.T) {
	now := time.Date(2026, 6, 15, 9, 0, 0, 0, time.UTC)

	// Empty / whitespace name yields nil.
	if got := buildFindings(document{Metadata: objectMeta{Name: "   "}}, now); got != nil {
		t.Fatalf("empty name yielded %+v, want nil", got)
	}

	// Default namespace and Error operation produces 3 distinct findings.
	d := document{
		APIVersion: "argoproj.io/v1alpha1",
		Kind:       kindApplication,
		Metadata:   objectMeta{Name: "checkout"},
		Status: appStatus{
			Sync:           syncStatus{Status: syncOutOfSync},
			Health:         healthStatus{Status: healthDegraded},
			OperationState: operationState{Phase: phaseError},
		},
	}
	fs := buildFindings(d, now)
	if len(fs) != 3 {
		t.Fatalf("got %d findings, want 3", len(fs))
	}
	seenHash := map[string]bool{}
	for _, f := range fs {
		if f.SubjectRef != "argocd/checkout" || f.SubjectKind != subjectKind || !f.OccurredAt.Equal(now) {
			t.Errorf("unexpected finding metadata: %+v", f)
		}
		if seenHash[f.DetailHash] {
			t.Errorf("duplicate DetailHash across facets: %s", f.DetailHash)
		}
		seenHash[f.DetailHash] = true
	}
}

func TestListFilesDecodeFileAndGatherP31(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sub.yaml"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ignore.md"), []byte("skip"), 0o600); err != nil {
		t.Fatal(err)
	}
	f1 := filepath.Join(dir, "a.yml")
	f2 := filepath.Join(dir, "b.json")
	yamlDoc := "---\n\n---\napiVersion: v1\nkind: Service\nmetadata:\n  name: svc\n---\n" +
		"apiVersion: argoproj.io/v1alpha1\nkind: Application\nmetadata:\n  name: app-a\n  namespace: gitops\n" +
		"status:\n  sync:\n    status: Synced\n  health:\n    status: Healthy\n"
	jsonDoc := `{"apiVersion":"argoproj.io/v1alpha1","kind":"Application","metadata":{"name":"app-b"},"status":{"sync":{"status":"OutOfSync"},"health":{"status":"Missing"},"operationState":{"phase":"Error"}}}`
	if err := os.WriteFile(f1, []byte(yamlDoc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte(jsonDoc), 0o600); err != nil {
		t.Fatal(err)
	}

	fixed := time.Date(2026, 7, 2, 10, 0, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return fixed }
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
	// app-a: 2 findings, app-b: 3 findings => 5 total.
	if len(sk.findings) != 5 {
		t.Fatalf("got %d findings, want 5", len(sk.findings))
	}
	if !sk.findings[0].OccurredAt.Equal(fixed) {
		t.Errorf("OccurredAt = %v, want %v", sk.findings[0].OccurredAt, fixed)
	}

	// Sink error propagation.
	wantErr := errors.New("emit error")
	if err := s.Gather(context.Background(), &p31Sink{err: wantErr, limit: 2}); !errors.Is(err, wantErr) {
		t.Errorf("Gather sink error = %v, want %v", err, wantErr)
	}

	// Context cancellation.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, &p31Sink{}); !errors.Is(err, context.Canceled) {
		t.Errorf("Gather canceled = %v, want context.Canceled", err)
	}

	// Malformed YAML error.
	badFile := filepath.Join(dir, "c.yaml")
	if err := os.WriteFile(badFile, []byte("metadata: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Gather(context.Background(), &p31Sink{}); err == nil {
		t.Error("Gather malformed YAML = nil, want error")
	}

	// Missing file error.
	s.path = filepath.Join(dir, "missing.yaml")
	if err := s.Gather(context.Background(), &p31Sink{}); err == nil {
		t.Error("Gather missing path = nil, want error")
	}
}
