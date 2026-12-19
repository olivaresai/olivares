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

func TestDescriptorOpenCloseAndClockP31(t *testing.T) {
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
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "  /tmp/flux.yaml  "}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.path != "/tmp/flux.yaml" {
		t.Errorf("s.path = %q, want /tmp/flux.yaml", s.path)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close() = %v, want nil", err)
	}

	if s.clock().IsZero() {
		t.Error("default clock returned zero time")
	}
	fixed := time.Date(2026, 6, 25, 14, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return fixed }
	if !s.clock().Equal(fixed) {
		t.Errorf("injected clock = %v, want %v", s.clock(), fixed)
	}
}

func TestReadyDriftAndBuildFindingsBranchesP31(t *testing.T) {
	now := time.Date(2026, 6, 25, 14, 0, 0, 0, time.UTC)

	// Empty name yields nil.
	if got := buildFindings(document{Metadata: objectMeta{Name: "   "}}, now); got != nil {
		t.Fatalf("empty name yielded %+v, want nil", got)
	}

	// Ready=False with empty reason falls back to "unknown reason", and drift is NOT emitted.
	failNoReason := document{
		APIVersion: "kustomize.toolkit.fluxcd.io/v1",
		Kind:       kindKustomization,
		Metadata:   objectMeta{Name: "broken", Generation: 5},
		Status: fluxStatus{
			ObservedGeneration:    3,
			LastAppliedRevision:   "main@sha1:1111",
			LastAttemptedRevision: "main@sha1:2222",
			Conditions:            []condition{{Type: "ready", Status: condFalse, Reason: ""}},
		},
	}
	fs := buildFindings(failNoReason, now)
	if len(fs) != 1 {
		t.Fatalf("failing drifted object got %d findings, want 1", len(fs))
	}
	if fs[0].Severity != model.SeverityHigh || fs[0].SubjectRef != "flux-system/broken" || !strings.Contains(fs[0].Title, "unknown reason") {
		t.Errorf("unexpected failing finding: %+v", fs[0])
	}

	// Ready=Unknown with lag does NOT emit drift finding.
	unkDrifted := document{
		APIVersion: "source.toolkit.fluxcd.io/v1",
		Kind:       kindGitRepository,
		Metadata:   objectMeta{Name: "repo", Namespace: "apps", Generation: 4},
		Status: fluxStatus{
			ObservedGeneration: 2,
			Conditions:         []condition{{Type: "Ready", Status: "Unknown"}},
		},
	}
	fsUnk := buildFindings(unkDrifted, now)
	if len(fsUnk) != 1 || fsUnk[0].Severity != model.SeverityMedium || fsUnk[0].SubjectKind != subjectGitRepository {
		t.Errorf("unexpected unknown finding: %+v", fsUnk)
	}

	// Ready=True HelmRelease with chartVersion drift emits Ready (Info) + Drift (Medium).
	hrDrifted := document{
		APIVersion: "helm.toolkit.fluxcd.io/v2",
		Kind:       kindHelmRelease,
		Metadata:   objectMeta{Name: "cache", Namespace: "prod"},
		Status: fluxStatus{
			History:               []historyEntry{{ChartVersion: "1.0.0"}},
			LastAttemptedRevision: "1.1.0",
			Conditions:            []condition{{Type: "Ready", Status: condTrue}},
		},
	}
	fsHR := buildFindings(hrDrifted, now)
	if len(fsHR) != 2 {
		t.Fatalf("drifted HelmRelease got %d findings, want 2", len(fsHR))
	}
	if fsHR[0].Kind != kindReady || fsHR[0].Severity != model.SeverityInfo {
		t.Errorf("fsHR[0] = %+v", fsHR[0])
	}
	if fsHR[1].Kind != kindDrift || fsHR[1].Severity != model.SeverityMedium {
		t.Errorf("fsHR[1] = %+v", fsHR[1])
	}
	if strings.Contains(fsHR[1].Title, "1.0.0") || strings.Contains(fsHR[1].Title, "1.1.0") {
		t.Errorf("drift title leaked chart version: %q", fsHR[1].Title)
	}
}

func TestListFilesDecodeFileAndReadDocsP31(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sub.yaml"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("ignore"), 0o600); err != nil {
		t.Fatal(err)
	}
	f1 := filepath.Join(dir, "a.yml")
	f2 := filepath.Join(dir, "b.json")
	// Include a non-Flux Kustomization (kustomize.config.k8s.io) to verify group-prefix check.
	yamlDoc := "---\n\n---\napiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nmetadata:\n  name: kustomize-file\n---\n" +
		"apiVersion: kustomize.toolkit.fluxcd.io/v1\nkind: Kustomization\nmetadata:\n  name: stack-a\n" +
		"status:\n  conditions:\n    - type: Ready\n      status: \"True\"\n"
	jsonDoc := `{"apiVersion":"source.toolkit.fluxcd.io/v1","kind":"GitRepository","metadata":{"name":"repo-b","namespace":"infra"},"status":{"conditions":[{"type":"Ready","status":"False","reason":"GitOperationFailed"}]}}`
	if err := os.WriteFile(f1, []byte(yamlDoc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte(jsonDoc), 0o600); err != nil {
		t.Fatal(err)
	}

	s := New()
	s.path = dir
	files, err := s.listFiles()
	if err != nil || len(files) != 2 || files[0] != f1 || files[1] != f2 {
		t.Fatalf("listFiles = %v, err=%v", files, err)
	}
	docs, err := s.readDocs()
	if err != nil || len(docs) != 2 {
		t.Fatalf("readDocs = %d docs, err=%v", len(docs), err)
	}

	// Malformed YAML returns error.
	badFile := filepath.Join(dir, "c.yaml")
	if err := os.WriteFile(badFile, []byte("status: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := decodeFile(badFile); err == nil {
		t.Error("decodeFile malformed YAML = nil, want error")
	}
	if _, err := s.readDocs(); err == nil {
		t.Error("readDocs with malformed file = nil, want error")
	}
	if _, err := decodeFile(filepath.Join(dir, "missing.yaml")); err == nil {
		t.Error("decodeFile missing = nil, want error")
	}
}

func TestGatherCancelSinkErrorAndClockP31(t *testing.T) {
	dir := t.TempDir()
	doc := "apiVersion: kustomize.toolkit.fluxcd.io/v1\nkind: Kustomization\nmetadata:\n  name: ks1\n" +
		"status:\n  lastAppliedRevision: main@sha1:aaa\n  lastAttemptedRevision: main@sha1:bbb\n" +
		"  conditions:\n    - type: Ready\n      status: \"True\"\n"
	if err := os.WriteFile(filepath.Join(dir, "flux.yaml"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}

	fixed := time.Date(2026, 7, 4, 16, 0, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return fixed }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	sk := &p31Sink{}
	if err := s.Gather(context.Background(), sk); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sk.findings) != 2 {
		t.Fatalf("got %d findings, want 2", len(sk.findings))
	}
	if !sk.findings[0].OccurredAt.Equal(fixed) {
		t.Errorf("OccurredAt = %v, want %v", sk.findings[0].OccurredAt, fixed)
	}

	// Sink error propagation.
	wantErr := errors.New("sink error")
	if err := s.Gather(context.Background(), &p31Sink{err: wantErr, limit: 1}); !errors.Is(err, wantErr) {
		t.Errorf("Gather sink error = %v, want %v", err, wantErr)
	}

	// Context cancellation.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Gather(ctx, &p31Sink{}); !errors.Is(err, context.Canceled) {
		t.Errorf("Gather canceled = %v, want context.Canceled", err)
	}

	// Missing path error.
	s.path = filepath.Join(dir, "missing.yaml")
	if err := s.Gather(context.Background(), &p31Sink{}); err == nil {
		t.Error("Gather missing path = nil, want error")
	}
}
