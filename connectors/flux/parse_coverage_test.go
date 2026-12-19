// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package flux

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

func TestSubjectKindOfAndIsFluxDocCoverage(t *testing.T) {
	tests := []struct {
		name     string
		doc      document
		wantKind string
		wantFlux bool
	}{
		{
			name:     "GitRepository v1",
			doc:      document{APIVersion: "source.toolkit.fluxcd.io/v1", Kind: "GitRepository"},
			wantKind: subjectGitRepository,
			wantFlux: true,
		},
		{
			name:     "Kustomization v1beta2",
			doc:      document{APIVersion: "kustomize.toolkit.fluxcd.io/v1beta2", Kind: "Kustomization"},
			wantKind: subjectKustomization,
			wantFlux: true,
		},
		{
			name:     "HelmRelease v2",
			doc:      document{APIVersion: "helm.toolkit.fluxcd.io/v2", Kind: "HelmRelease"},
			wantKind: subjectHelmRelease,
			wantFlux: true,
		},
		{
			name:     "non-flux kustomize.config.k8s.io Kustomization",
			doc:      document{APIVersion: "kustomize.config.k8s.io/v1beta1", Kind: "Kustomization"},
			wantKind: "",
			wantFlux: false,
		},
		{
			name:     "wrong kind for source group",
			doc:      document{APIVersion: "source.toolkit.fluxcd.io/v1", Kind: "Bucket"},
			wantKind: "",
			wantFlux: false,
		},
		{
			name:     "mismatched group and kind",
			doc:      document{APIVersion: "helm.toolkit.fluxcd.io/v2", Kind: "GitRepository"},
			wantKind: "",
			wantFlux: false,
		},
		{
			name:     "empty doc",
			doc:      document{},
			wantKind: "",
			wantFlux: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := subjectKindOf(tc.doc); got != tc.wantKind {
				t.Errorf("subjectKindOf = %q, want %q", got, tc.wantKind)
			}
			if got := isFluxDoc(tc.doc); got != tc.wantFlux {
				t.Errorf("isFluxDoc = %v, want %v", got, tc.wantFlux)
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
			meta:    objectMeta{Name: "apps", Namespace: "platform"},
			wantNS:  "platform",
			wantRef: "platform/apps",
		},
		{
			name:    "default namespace when omitted",
			meta:    objectMeta{Name: "infra"},
			wantNS:  defaultNamespace,
			wantRef: "flux-system/infra",
		},
		{
			name:    "whitespace trimmed",
			meta:    objectMeta{Name: "  chart  ", Namespace: "  ns1  "},
			wantNS:  "ns1",
			wantRef: "ns1/chart",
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

func TestReadyOfCoverage(t *testing.T) {
	tests := []struct {
		name       string
		conds      []condition
		wantState  readyState
		wantReason string
	}{
		{
			name:      "no conditions",
			conds:     nil,
			wantState: readyUnknown,
		},
		{
			name:      "other condition types only",
			conds:     []condition{{Type: "Reconciling", Status: "True", Reason: "Progressing"}},
			wantState: readyUnknown,
		},
		{
			name:      "ready true",
			conds:     []condition{{Type: "Ready", Status: "True", Reason: "ReconciliationSucceeded"}},
			wantState: readyTrue,
		},
		{
			name:       "ready false with reason",
			conds:      []condition{{Type: "Ready", Status: "False", Reason: "  ArtifactFailed  "}},
			wantState:  readyFalse,
			wantReason: "ArtifactFailed",
		},
		{
			name:       "case-insensitive ready type",
			conds:      []condition{{Type: "  ready  ", Status: " False ", Reason: "BuildFailed"}},
			wantState:  readyFalse,
			wantReason: "BuildFailed",
		},
		{
			name:      "ready unknown status",
			conds:     []condition{{Type: "Ready", Status: "Unknown", Reason: "Progressing"}},
			wantState: readyUnknown,
		},
		{
			name: "first Ready entry wins",
			conds: []condition{
				{Type: "Stalled", Status: "True"},
				{Type: "Ready", Status: "True"},
				{Type: "Ready", Status: "False", Reason: "Later"},
			},
			wantState: readyTrue,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			doc := document{Status: fluxStatus{Conditions: tc.conds}}
			state, reason := readyOf(doc)
			if state != tc.wantState || reason != tc.wantReason {
				t.Fatalf("readyOf = (%v, %q), want (%v, %q)", state, reason, tc.wantState, tc.wantReason)
			}
		})
	}
}

func TestRevisionsAndIsDriftedCoverage(t *testing.T) {
	tests := []struct {
		name          string
		doc           document
		wantApplied   string
		wantAttempted string
		wantDrifted   bool
	}{
		{
			name: "kustomization converged",
			doc: document{
				APIVersion: "kustomize.toolkit.fluxcd.io/v1",
				Kind:       kindKustomization,
				Metadata:   objectMeta{Generation: 4},
				Status: fluxStatus{
					ObservedGeneration:    4,
					LastAppliedRevision:   "main@sha1:1111",
					LastAttemptedRevision: "main@sha1:1111",
				},
			},
			wantApplied:   "main@sha1:1111",
			wantAttempted: "main@sha1:1111",
			wantDrifted:   false,
		},
		{
			name: "kustomization revision drift",
			doc: document{
				APIVersion: "kustomize.toolkit.fluxcd.io/v1",
				Kind:       kindKustomization,
				Status: fluxStatus{
					LastAppliedRevision:   "main@sha1:1111",
					LastAttemptedRevision: "main@sha1:2222",
				},
			},
			wantApplied:   "main@sha1:1111",
			wantAttempted: "main@sha1:2222",
			wantDrifted:   true,
		},
		{
			name: "kustomization missing attempted is not drifted",
			doc: document{
				APIVersion: "kustomize.toolkit.fluxcd.io/v1",
				Kind:       kindKustomization,
				Status:     fluxStatus{LastAppliedRevision: "main@sha1:1111"},
			},
			wantApplied:   "main@sha1:1111",
			wantAttempted: "",
			wantDrifted:   false,
		},
		{
			name: "helmrelease history drift",
			doc: document{
				APIVersion: "helm.toolkit.fluxcd.io/v2",
				Kind:       kindHelmRelease,
				Status: fluxStatus{
					History:               []historyEntry{{ChartVersion: "1.2.0"}, {ChartVersion: "1.1.0"}},
					LastAttemptedRevision: "1.3.0",
				},
			},
			wantApplied:   "1.2.0",
			wantAttempted: "1.3.0",
			wantDrifted:   true,
		},
		{
			name: "helmrelease empty history not drifted",
			doc: document{
				APIVersion: "helm.toolkit.fluxcd.io/v2",
				Kind:       kindHelmRelease,
				Status:     fluxStatus{LastAttemptedRevision: "1.3.0"},
			},
			wantApplied:   "",
			wantAttempted: "1.3.0",
			wantDrifted:   false,
		},
		{
			name: "gitrepository generation lag",
			doc: document{
				APIVersion: "source.toolkit.fluxcd.io/v1",
				Kind:       kindGitRepository,
				Metadata:   objectMeta{Generation: 5},
				Status:     fluxStatus{ObservedGeneration: 3},
			},
			wantApplied:   "",
			wantAttempted: "",
			wantDrifted:   true,
		},
		{
			name: "zero observedGeneration skipped",
			doc: document{
				APIVersion: "source.toolkit.fluxcd.io/v1",
				Kind:       kindGitRepository,
				Metadata:   objectMeta{Generation: 5},
				Status:     fluxStatus{ObservedGeneration: 0},
			},
			wantApplied:   "",
			wantAttempted: "",
			wantDrifted:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := appliedRevision(tc.doc); got != tc.wantApplied {
				t.Errorf("appliedRevision = %q, want %q", got, tc.wantApplied)
			}
			if got := attemptedRevision(tc.doc); got != tc.wantAttempted {
				t.Errorf("attemptedRevision = %q, want %q", got, tc.wantAttempted)
			}
			if got := isDrifted(tc.doc); got != tc.wantDrifted {
				t.Errorf("isDrifted = %v, want %v", got, tc.wantDrifted)
			}
		})
	}
}

func TestBuildFindingsAndReadyFindingCoverage(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	if got := buildFindings(document{Metadata: objectMeta{Name: "  "}}, now); got != nil {
		t.Fatalf("unnamed doc findings = %+v, want nil", got)
	}

	// Ready=False with empty reason falls back to "unknown reason" and suppresses drift.
	failing := document{
		APIVersion: "kustomize.toolkit.fluxcd.io/v1",
		Kind:       kindKustomization,
		Metadata:   objectMeta{Name: "payments", Generation: 4},
		Status: fluxStatus{
			ObservedGeneration: 2,
			Conditions:         []condition{{Type: "Ready", Status: "False", Reason: ""}},
		},
	}
	fs := buildFindings(failing, now)
	if len(fs) != 1 {
		t.Fatalf("failing doc finding count = %d, want 1", len(fs))
	}
	if fs[0].Severity != model.SeverityHigh || !strings.Contains(fs[0].Title, "unknown reason") {
		t.Errorf("unexpected failing finding: %+v", fs[0])
	}
	if !fs[0].OccurredAt.Equal(now) {
		t.Errorf("OccurredAt = %v, want %v", fs[0].OccurredAt, now)
	}
}

func TestFileHelpersAndGatherErrorsCoverage(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("ignore"), 0o600); err != nil {
		t.Fatal(err)
	}
	jsonDoc := `{"apiVersion":"source.toolkit.fluxcd.io/v1","kind":"GitRepository","metadata":{"name":"repo-json"},"status":{"conditions":[{"type":"Ready","status":"True"}]}}`
	if err := os.WriteFile(filepath.Join(dir, "b.json"), []byte(jsonDoc), 0o600); err != nil {
		t.Fatal(err)
	}
	ymlDoc := "apiVersion: helm.toolkit.fluxcd.io/v2\nkind: HelmRelease\nmetadata:\n  name: rel-yml\n"
	if err := os.WriteFile(filepath.Join(dir, "a.yml"), []byte(ymlDoc), 0o600); err != nil {
		t.Fatal(err)
	}

	s := New()
	s.now = func() time.Time { return now }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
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
	if len(sink.findings) != 2 {
		t.Fatalf("got %d findings, want 2", len(sink.findings))
	}

	wantErr := errors.New("emit failed")
	if err := s.Gather(context.Background(), &stubSink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather sink err = %v, want %v", err, wantErr)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, &stubSink{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Gather canceled = %v, want context.Canceled", err)
	}

	badPath := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(badPath, []byte(":\n  - [broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := decodeFile(badPath); err == nil {
		t.Fatal("decodeFile on malformed YAML = nil, want error")
	}

	missing := New()
	_ = missing.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": filepath.Join(dir, "missing.yaml")}})
	if err := missing.Gather(context.Background(), &stubSink{}); err == nil {
		t.Fatal("Gather on missing path = nil, want error")
	}
}
