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

type sinkP59 struct {
	findings []model.FindingReport
	err      error
}

func (s *sinkP59) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if f, ok := obs.(model.FindingReport); ok {
		s.findings = append(s.findings, f)
	}
	return nil
}

func TestIsApplicationDocAndSubjectRefP59(t *testing.T) {
	if !isApplicationDoc(document{APIVersion: "argoproj.io/v1alpha1", Kind: "Application"}) {
		t.Error("expected argoproj.io/v1alpha1 Application to match")
	}
	if isApplicationDoc(document{APIVersion: "argoproj.io/v1alpha1", Kind: "ApplicationSet"}) {
		t.Error("ApplicationSet should not match")
	}
	if isApplicationDoc(document{APIVersion: "v1", Kind: "Application"}) {
		t.Error("non-argoproj apiVersion should not match")
	}

	defaultNS := document{Metadata: objectMeta{Name: " payments "}}
	if got := subjectRef(defaultNS); got != "argocd/payments" {
		t.Errorf("subjectRef(default ns) = %q, want argocd/payments", got)
	}
	customNS := document{Metadata: objectMeta{Namespace: " platform ", Name: " billing "}}
	if got := subjectRef(customNS); got != "platform/billing" {
		t.Errorf("subjectRef(custom ns) = %q, want platform/billing", got)
	}
	if got := nonEmpty("", "fallback"); got != "fallback" {
		t.Errorf("nonEmpty(empty) = %q", got)
	}
	if got := nonEmpty("val", "fallback"); got != "val" {
		t.Errorf("nonEmpty(val) = %q", got)
	}
}

func TestSyncAndHealthSeveritiesP59(t *testing.T) {
	now := time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC)

	fSynced := syncFinding("argocd/app", syncSynced, now)
	if fSynced.Severity != model.SeverityInfo || fSynced.Kind != kindSync {
		t.Errorf("sync Synced = %+v", fSynced)
	}
	fDrift := syncFinding("argocd/app", syncOutOfSync, now)
	if fDrift.Severity != model.SeverityMedium || !strings.Contains(fDrift.Title, "OutOfSync") {
		t.Errorf("sync OutOfSync = %+v", fDrift)
	}
	fUnknown := syncFinding("argocd/app", "   ", now)
	if fUnknown.Severity != model.SeverityMedium || !strings.Contains(fUnknown.Title, "sync=Unknown") {
		t.Errorf("sync empty = %+v", fUnknown)
	}

	healthCases := []struct {
		status string
		want   model.Severity
	}{
		{healthHealthy, model.SeverityInfo},
		{healthProgressing, model.SeverityInfo},
		{healthSuspended, model.SeverityInfo},
		{healthMissing, model.SeverityMedium},
		{healthDegraded, model.SeverityHigh},
		{"", model.SeverityMedium},
		{"CustomUnknown", model.SeverityMedium},
	}
	for _, tc := range healthCases {
		f := healthFinding("argocd/app", tc.status, now)
		if f.Severity != tc.want || f.Kind != kindHealth {
			t.Errorf("healthFinding(%q) severity = %v, want %v", tc.status, f.Severity, tc.want)
		}
	}
}

func TestOpFindingAndBuildFindingsP59(t *testing.T) {
	now := time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC)

	if op := opFinding("argocd/app", "Succeeded", now); op != nil {
		t.Errorf("Succeeded op should be nil, got %+v", op)
	}
	if op := opFinding("argocd/app", "", now); op != nil {
		t.Errorf("empty op should be nil, got %+v", op)
	}
	for _, ph := range []string{phaseError, phaseFailed} {
		op := opFinding("argocd/app", ph, now)
		if op == nil || op.Severity != model.SeverityHigh || op.Kind != kindOperation {
			t.Errorf("opFinding(%q) = %+v", ph, op)
		}
	}

	if got := buildFindings(document{}, now); len(got) != 0 {
		t.Fatalf("empty name should yield nil, got %+v", got)
	}

	doc := document{
		Metadata: objectMeta{Name: "api", Namespace: "prod"},
		Status: appStatus{
			Sync:           syncStatus{Status: syncOutOfSync},
			Health:         healthStatus{Status: healthDegraded},
			OperationState: operationState{Phase: phaseFailed},
		},
	}
	findings := buildFindings(doc, now)
	if len(findings) != 3 {
		t.Fatalf("buildFindings len = %d, want 3", len(findings))
	}
	if findings[0].SubjectRef != "prod/api" || findings[2].Kind != kindOperation {
		t.Errorf("buildFindings = %+v", findings)
	}
}

func TestDecodeMultiDocAndDirectoryP59(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sub.yaml"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("skip"), 0o600); err != nil {
		t.Fatal(err)
	}
	yamlContent := `---
apiVersion: v1
kind: Service
metadata:
  name: ignore-svc
---
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
  name: web
status:
  sync:
    status: Synced
  health:
    status: Healthy
`
	if err := os.WriteFile(filepath.Join(dir, "a.yml"), []byte(yamlContent), 0o600); err != nil {
		t.Fatal(err)
	}
	jsonContent := `{"apiVersion":"argoproj.io/v1alpha1","kind":"Application","metadata":{"name":"worker","namespace":"ops"},"status":{"sync":{"status":"OutOfSync"},"health":{"status":"Missing"}}}`
	if err := os.WriteFile(filepath.Join(dir, "b.json"), []byte(jsonContent), 0o600); err != nil {
		t.Fatal(err)
	}

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	docs, err := s.readDocs()
	if err != nil {
		t.Fatalf("readDocs: %v", err)
	}
	if len(docs) != 2 || docs[0].Metadata.Name != "web" || docs[1].Metadata.Name != "worker" {
		t.Fatalf("readDocs = %+v", docs)
	}

	badPath := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(badPath, []byte(":\t[unclosed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := decodeFile(badPath); err == nil {
		t.Fatal("decodeFile bad yaml expected error")
	}
}

func TestGatherClockSinkErrorAndCancelP59(t *testing.T) {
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
	path := filepath.Join(dir, "app.yaml")
	if err := os.WriteFile(path, []byte("apiVersion: argoproj.io/v1alpha1\nkind: Application\nmetadata:\n  name: demo\nstatus:\n  sync:\n    status: Synced\n  health:\n    status: Healthy\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	fixed := time.Date(2026, 9, 3, 14, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return fixed }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": path}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	sk := &sinkP59{}
	if err := s.Gather(context.Background(), sk); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sk.findings) != 2 || !sk.findings[0].OccurredAt.Equal(fixed) {
		t.Fatalf("Gather findings = %+v", sk.findings)
	}

	wantErr := errors.New("sink err")
	if err := s.Gather(context.Background(), &sinkP59{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather sink err = %v, want %v", err, wantErr)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, &sinkP59{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather canceled = %v, want context.Canceled", err)
	}
}
