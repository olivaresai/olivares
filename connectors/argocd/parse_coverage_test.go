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

type stubSink struct {
	findings []model.FindingReport
	err      error
}

func (s *stubSink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	if f, ok := obs.(model.FindingReport); ok {
		s.findings = append(s.findings, f)
	}
	return nil
}

func TestIsApplicationDocCoverage(t *testing.T) {
	tests := []struct {
		name string
		doc  document
		want bool
	}{
		{
			name: "v1alpha1 application",
			doc:  document{APIVersion: "argoproj.io/v1alpha1", Kind: "Application"},
			want: true,
		},
		{
			name: "future argoproj version",
			doc:  document{APIVersion: "argoproj.io/v1", Kind: "Application"},
			want: true,
		},
		{
			name: "wrong kind in argoproj group",
			doc:  document{APIVersion: "argoproj.io/v1alpha1", Kind: "AppProject"},
			want: false,
		},
		{
			name: "wrong api group",
			doc:  document{APIVersion: "v1", Kind: "Application"},
			want: false,
		},
		{
			name: "missing slash in api group",
			doc:  document{APIVersion: "argoproj.io", Kind: "Application"},
			want: false,
		},
		{
			name: "empty document",
			doc:  document{},
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isApplicationDoc(tc.doc); got != tc.want {
				t.Fatalf("isApplicationDoc(%+v) = %v, want %v", tc.doc, got, tc.want)
			}
		})
	}
}

func TestNamespaceOfAndSubjectRefCoverage(t *testing.T) {
	tests := []struct {
		name    string
		meta    objectMeta
		wantNS  string
		wantRef string
	}{
		{
			name:    "explicit namespace",
			meta:    objectMeta{Name: "payments", Namespace: "platform"},
			wantNS:  "platform",
			wantRef: "platform/payments",
		},
		{
			name:    "omitted namespace defaults to argocd",
			meta:    objectMeta{Name: "orders"},
			wantNS:  defaultNamespace,
			wantRef: "argocd/orders",
		},
		{
			name:    "whitespace trimmed",
			meta:    objectMeta{Name: "  billing  ", Namespace: "  team-a  "},
			wantNS:  "team-a",
			wantRef: "team-a/billing",
		},
		{
			name:    "whitespace-only namespace defaults",
			meta:    objectMeta{Name: "search", Namespace: "   "},
			wantNS:  defaultNamespace,
			wantRef: "argocd/search",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			doc := document{Metadata: tc.meta}
			if got := namespaceOf(doc); got != tc.wantNS {
				t.Errorf("namespaceOf = %q, want %q", got, tc.wantNS)
			}
			if got := subjectRef(doc); got != tc.wantRef {
				t.Errorf("subjectRef = %q, want %q", got, tc.wantRef)
			}
		})
	}
}

func TestSyncFindingCoverage(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name      string
		status    string
		wantSev   model.Severity
		wantTitle string
	}{
		{
			name:      "synced",
			status:    "Synced",
			wantSev:   model.SeverityInfo,
			wantTitle: "sync=Synced",
		},
		{
			name:      "synced with whitespace",
			status:    "  Synced  ",
			wantSev:   model.SeverityInfo,
			wantTitle: "sync=Synced",
		},
		{
			name:      "out of sync",
			status:    "OutOfSync",
			wantSev:   model.SeverityMedium,
			wantTitle: "OutOfSync",
		},
		{
			name:      "empty status becomes Unknown",
			status:    "",
			wantSev:   model.SeverityMedium,
			wantTitle: "sync=Unknown",
		},
		{
			name:      "unrecognized status is medium",
			status:    "Pending",
			wantSev:   model.SeverityMedium,
			wantTitle: "sync=Pending",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := syncFinding("argocd/app", tc.status, now)
			if f.Kind != kindSync || f.SubjectKind != subjectKind || f.SubjectRef != "argocd/app" {
				t.Errorf("unexpected metadata: %+v", f)
			}
			if f.Severity != tc.wantSev {
				t.Errorf("severity = %q, want %q", f.Severity, tc.wantSev)
			}
			if !strings.Contains(f.Title, tc.wantTitle) {
				t.Errorf("title = %q, want substring %q", f.Title, tc.wantTitle)
			}
			if len(f.DetailHash) != 64 {
				t.Errorf("DetailHash len = %d, want 64", len(f.DetailHash))
			}
			if !f.OccurredAt.Equal(now) {
				t.Errorf("OccurredAt = %v, want %v", f.OccurredAt, now)
			}
		})
	}
}

func TestHealthFindingCoverage(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name      string
		status    string
		wantSev   model.Severity
		wantTitle string
	}{
		{name: "healthy", status: healthHealthy, wantSev: model.SeverityInfo, wantTitle: "health=Healthy"},
		{name: "progressing", status: healthProgressing, wantSev: model.SeverityInfo, wantTitle: "health=Progressing"},
		{name: "suspended", status: healthSuspended, wantSev: model.SeverityInfo, wantTitle: "health=Suspended"},
		{name: "missing", status: healthMissing, wantSev: model.SeverityMedium, wantTitle: "health=Missing"},
		{name: "degraded", status: healthDegraded, wantSev: model.SeverityHigh, wantTitle: "health=Degraded"},
		{name: "empty defaults unknown", status: "", wantSev: model.SeverityMedium, wantTitle: "health=Unknown"},
		{name: "unrecognized", status: "Stale", wantSev: model.SeverityMedium, wantTitle: "health=Stale"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := healthFinding("argocd/app", tc.status, now)
			if f.Kind != kindHealth {
				t.Errorf("kind = %q, want %q", f.Kind, kindHealth)
			}
			if f.Severity != tc.wantSev {
				t.Errorf("severity = %q, want %q", f.Severity, tc.wantSev)
			}
			if !strings.Contains(f.Title, tc.wantTitle) {
				t.Errorf("title = %q, want substring %q", f.Title, tc.wantTitle)
			}
		})
	}
}

func TestOpFindingCoverage(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name    string
		phase   string
		wantNil bool
		wantSub string
	}{
		{name: "error phase", phase: phaseError, wantNil: false, wantSub: "operation Error"},
		{name: "failed phase", phase: phaseFailed, wantNil: false, wantSub: "operation Failed"},
		{name: "failed with spaces", phase: "  Failed  ", wantNil: false, wantSub: "operation Failed"},
		{name: "succeeded yields nil", phase: "Succeeded", wantNil: true},
		{name: "running yields nil", phase: "Running", wantNil: true},
		{name: "empty yields nil", phase: "", wantNil: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := opFinding("argocd/app", tc.phase, now)
			if tc.wantNil {
				if got != nil {
					t.Fatalf("opFinding(%q) = %+v, want nil", tc.phase, got)
				}
				return
			}
			if got == nil {
				t.Fatalf("opFinding(%q) = nil, want finding", tc.phase)
			}
			if got.Kind != kindOperation || got.Severity != model.SeverityHigh {
				t.Errorf("unexpected kind/severity: %+v", got)
			}
			if !strings.Contains(got.Title, tc.wantSub) {
				t.Errorf("title = %q, want substring %q", got.Title, tc.wantSub)
			}
		})
	}
}

func TestBuildFindingsAndHelpersCoverage(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	if got := buildFindings(document{Metadata: objectMeta{Name: "   "}}, now); got != nil {
		t.Fatalf("unnamed doc findings = %+v, want nil", got)
	}

	doc := document{
		APIVersion: "argoproj.io/v1alpha1",
		Kind:       "Application",
		Metadata:   objectMeta{Name: "api", Namespace: "prod"},
		Status: appStatus{
			Sync:           syncStatus{Status: syncOutOfSync},
			Health:         healthStatus{Status: healthDegraded},
			OperationState: operationState{Phase: phaseError},
		},
	}
	first := buildFindings(doc, now)
	second := buildFindings(doc, now)
	if len(first) != 3 {
		t.Fatalf("len(buildFindings) = %d, want 3", len(first))
	}
	for i := range first {
		if first[i].DetailHash != second[i].DetailHash {
			t.Errorf("non-deterministic DetailHash at %d: %q vs %q", i, first[i].DetailHash, second[i].DetailHash)
		}
	}

	if got := nonEmpty("a", "b"); got != "a" {
		t.Errorf("nonEmpty(a,b) = %q, want a", got)
	}
	if got := nonEmpty("", "b"); got != "b" {
		t.Errorf("nonEmpty('',b) = %q, want b", got)
	}

	s := New()
	s.now = func() time.Time { return now }
	if !s.clock().Equal(now) {
		t.Errorf("clock = %v, want %v", s.clock(), now)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close = %v, want nil", err)
	}
}

func TestFileListingDecodingAndGatherErrorsCoverage(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "subdir"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ignore.txt"), []byte("not a manifest"), 0o600); err != nil {
		t.Fatal(err)
	}
	jsonApp := `{"apiVersion":"argoproj.io/v1alpha1","kind":"Application","metadata":{"name":"json-app"},"status":{"sync":{"status":"Synced"},"health":{"status":"Healthy"}}}`
	if err := os.WriteFile(filepath.Join(dir, "b.json"), []byte(jsonApp), 0o600); err != nil {
		t.Fatal(err)
	}
	ymlApp := "---\n\n---\napiVersion: argoproj.io/v1alpha1\nkind: Application\nmetadata:\n  name: yml-app\n"
	if err := os.WriteFile(filepath.Join(dir, "a.yml"), []byte(ymlApp), 0o600); err != nil {
		t.Fatal(err)
	}

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatal(err)
	}
	files, err := s.listFiles()
	if err != nil {
		t.Fatalf("listFiles: %v", err)
	}
	if len(files) != 2 || filepath.Base(files[0]) != "a.yml" || filepath.Base(files[1]) != "b.json" {
		t.Fatalf("listFiles = %v, want [a.yml b.json]", files)
	}

	sink := &stubSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.findings) != 4 {
		t.Fatalf("got %d findings, want 4", len(sink.findings))
	}

	// Sink emit error propagates.
	wantErr := errors.New("sink failed")
	if err := s.Gather(context.Background(), &stubSink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather sink err = %v, want %v", err, wantErr)
	}

	// Canceled context propagates.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, &stubSink{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather canceled = %v, want context.Canceled", err)
	}

	// Malformed YAML returns error.
	badPath := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(badPath, []byte(":\n  - [unterminated"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := decodeFile(badPath); err == nil {
		t.Fatal("decodeFile on malformed YAML = nil, want error")
	}

	// Missing path returns error.
	missing := New()
	_ = missing.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": filepath.Join(dir, "nonexistent.yaml")}})
	if err := missing.Gather(context.Background(), &stubSink{}); err == nil {
		t.Fatal("Gather on missing path = nil, want error")
	}
}
