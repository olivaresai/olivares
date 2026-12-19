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

func TestSubjectKindAndNamespaceRefP59(t *testing.T) {
	cases := []struct {
		api  string
		kind string
		want string
	}{
		{"source.toolkit.fluxcd.io/v1", "GitRepository", subjectGitRepository},
		{"kustomize.toolkit.fluxcd.io/v1", "Kustomization", subjectKustomization},
		{"helm.toolkit.fluxcd.io/v2", "HelmRelease", subjectHelmRelease},
		{"kustomize.config.k8s.io/v1beta1", "Kustomization", ""},
		{"source.toolkit.fluxcd.io/v1", "Bucket", ""},
	}
	for _, tc := range cases {
		d := document{APIVersion: tc.api, Kind: tc.kind}
		if got := subjectKindOf(d); got != tc.want {
			t.Errorf("subjectKindOf(%q, %q) = %q, want %q", tc.api, tc.kind, got, tc.want)
		}
		if isFluxDoc(d) != (tc.want != "") {
			t.Errorf("isFluxDoc(%q, %q) mismatch", tc.api, tc.kind)
		}
	}

	if got := subjectRef(document{Metadata: objectMeta{Name: " infra "}}); got != "flux-system/infra" {
		t.Errorf("subjectRef(default ns) = %q", got)
	}
	if got := subjectRef(document{Metadata: objectMeta{Namespace: " apps ", Name: " web "}}); got != "apps/web" {
		t.Errorf("subjectRef(custom ns) = %q", got)
	}
}

func TestReadyOfConditionStatesP59(t *testing.T) {
	cases := []struct {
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
			name:      "other conditions only",
			conds:     []condition{{Type: "Stalled", Status: "False"}},
			wantState: readyUnknown,
		},
		{
			name:      "ready true case-insensitive",
			conds:     []condition{{Type: "Reconciling", Status: "True"}, {Type: "ready", Status: " True ", Reason: "Ignored"}},
			wantState: readyTrue,
		},
		{
			name:       "ready false with reason",
			conds:      []condition{{Type: "Ready", Status: "False", Reason: " ArtifactFailed "}},
			wantState:  readyFalse,
			wantReason: "ArtifactFailed",
		},
		{
			name:      "ready unknown status",
			conds:     []condition{{Type: "Ready", Status: "Unknown"}},
			wantState: readyUnknown,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, reason := readyOf(document{Status: fluxStatus{Conditions: tc.conds}})
			if st != tc.wantState || reason != tc.wantReason {
				t.Errorf("readyOf() = (%v, %q), want (%v, %q)", st, reason, tc.wantState, tc.wantReason)
			}
		})
	}
}

func TestDriftDetectionAcrossKindsP59(t *testing.T) {
	// Kustomization drifted by revision mismatch.
	kDrifted := document{
		APIVersion: "kustomize.toolkit.fluxcd.io/v1",
		Kind:       "Kustomization",
		Status: fluxStatus{
			LastAppliedRevision:   "main@sha1:aaa",
			LastAttemptedRevision: "main@sha1:bbb",
		},
	}
	if !isDrifted(kDrifted) {
		t.Error("Kustomization revision mismatch should be drifted")
	}

	// Kustomization missing one side is NOT drifted.
	kPartial := document{
		APIVersion: "kustomize.toolkit.fluxcd.io/v1",
		Kind:       "Kustomization",
		Status:     fluxStatus{LastAppliedRevision: "main@sha1:aaa"},
	}
	if isDrifted(kPartial) {
		t.Error("missing attempted revision should not be drifted")
	}

	// HelmRelease drifted via history[0].chartVersion vs lastAttemptedRevision.
	hrDrifted := document{
		APIVersion: "helm.toolkit.fluxcd.io/v2",
		Kind:       "HelmRelease",
		Status: fluxStatus{
			History:               []historyEntry{{ChartVersion: "1.2.0"}},
			LastAttemptedRevision: "1.3.0",
		},
	}
	if !isDrifted(hrDrifted) {
		t.Error("HelmRelease chartVersion mismatch should be drifted")
	}

	// GitRepository drifted via observedGeneration lag.
	gitDrifted := document{
		APIVersion: "source.toolkit.fluxcd.io/v1",
		Kind:       "GitRepository",
		Metadata:   objectMeta{Generation: 5},
		Status:     fluxStatus{ObservedGeneration: 4},
	}
	if !isDrifted(gitDrifted) {
		t.Error("observedGeneration lag should be drifted")
	}

	// Generation 0 skipped.
	gitNoGen := document{
		APIVersion: "source.toolkit.fluxcd.io/v1",
		Kind:       "GitRepository",
		Metadata:   objectMeta{Generation: 0},
		Status:     fluxStatus{ObservedGeneration: 4},
	}
	if isDrifted(gitNoGen) {
		t.Error("generation==0 should not report drift")
	}
}

func TestBuildFindingsReadyAndDriftP59(t *testing.T) {
	now := time.Date(2026, 8, 15, 10, 0, 0, 0, time.UTC)

	if got := buildFindings(document{}, now); len(got) != 0 {
		t.Fatalf("empty name should yield nil, got %+v", got)
	}

	// Reconciled + drifted emits 2 findings (Info Ready + Medium Drift).
	reconciledDrifted := document{
		APIVersion: "kustomize.toolkit.fluxcd.io/v1",
		Kind:       "Kustomization",
		Metadata:   objectMeta{Name: "apps", Generation: 3},
		Status: fluxStatus{
			Conditions:         []condition{{Type: "Ready", Status: "True"}},
			ObservedGeneration: 2,
		},
	}
	findings := buildFindings(reconciledDrifted, now)
	if len(findings) != 2 || findings[0].Kind != kindReady || findings[0].Severity != model.SeverityInfo || findings[1].Kind != kindDrift || findings[1].Severity != model.SeverityMedium {
		t.Fatalf("reconciled+drifted findings = %+v", findings)
	}

	// Failing + drifted emits only 1 High Ready finding (drift subsumed), and blank reason falls back to "unknown reason".
	failingNoReason := document{
		APIVersion: "helm.toolkit.fluxcd.io/v2",
		Kind:       "HelmRelease",
		Metadata:   objectMeta{Name: "payments", Namespace: "prod", Generation: 2},
		Status: fluxStatus{
			Conditions:         []condition{{Type: "Ready", Status: "False"}},
			ObservedGeneration: 1,
		},
	}
	failFindings := buildFindings(failingNoReason, now)
	if len(failFindings) != 1 || failFindings[0].Severity != model.SeverityHigh || !strings.Contains(failFindings[0].Title, "unknown reason") {
		t.Fatalf("failing findings = %+v", failFindings)
	}

	// Unknown Ready emits 1 Medium Ready finding.
	unknownDoc := document{
		APIVersion: "source.toolkit.fluxcd.io/v1",
		Kind:       "GitRepository",
		Metadata:   objectMeta{Name: "repo"},
	}
	unkFindings := buildFindings(unknownDoc, now)
	if len(unkFindings) != 1 || unkFindings[0].Severity != model.SeverityMedium || !strings.Contains(unkFindings[0].Title, "Ready=Unknown") {
		t.Fatalf("unknown findings = %+v", unkFindings)
	}
}

func TestGatherDirectoryMultiDocAndErrorsP59(t *testing.T) {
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
	if err := os.Mkdir(filepath.Join(dir, "sub.yaml"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ignore.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest := `---
apiVersion: source.toolkit.fluxcd.io/v1
kind: GitRepository
metadata:
  name: main-repo
status:
  conditions:
    - type: Ready
      status: "True"
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: skip-me
`
	if err := os.WriteFile(filepath.Join(dir, "01.yaml"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	fixed := time.Date(2026, 9, 4, 16, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return fixed }

	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatalf("Open(dir): %v", err)
	}
	sk := &sinkP59{}
	if err := s.Gather(context.Background(), sk); err != nil {
		t.Fatalf("Gather(dir): %v", err)
	}
	if len(sk.findings) != 1 || sk.findings[0].SubjectKind != subjectGitRepository || !sk.findings[0].OccurredAt.Equal(fixed) {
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

	badFile := filepath.Join(dir, "bad.yml")
	if err := os.WriteFile(badFile, []byte(":\t[broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := decodeFile(badFile); err == nil {
		t.Fatal("decodeFile invalid yaml expected error")
	}
}
