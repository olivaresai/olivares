// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package crossplane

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

	for _, bad := range []string{"", "   ", "\t\n"} {
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": bad}}); err == nil {
			t.Errorf("Open(%q) = nil, want error", bad)
		}
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": "  /tmp/xrd.yaml  "}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s.path != "/tmp/xrd.yaml" {
		t.Errorf("s.path = %q, want /tmp/xrd.yaml", s.path)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close() = %v, want nil", err)
	}

	// Default clock returns non-zero time; injected clock overrides it.
	if s.clock().IsZero() {
		t.Error("default clock returned zero time")
	}
	fixed := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return fixed }
	if !s.clock().Equal(fixed) {
		t.Errorf("injected clock = %v, want %v", s.clock(), fixed)
	}
}

func TestBuildFindingAllBranchesP31(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	// Empty name yields ok=false.
	if _, ok := buildFinding(document{}, now); ok {
		t.Fatal("empty metadata.name should yield ok=false")
	}

	// XRD with kind and all 4 version served/referenceable combinations + blank version skipped.
	d1 := document{
		APIVersion: "apiextensions.crossplane.io/v1",
		Kind:       kindXRD,
		Metadata:   objectMeta{Name: "xqueues.platform.example.org"},
		Spec: xrdSpec{
			Group: "platform.example.org",
			Names: compositeNames{Kind: "XQueue", Plural: "xqueues"},
			Versions: []xrdVersion{
				{Name: "v1", Served: true, Referenceable: true},
				{Name: "v1beta1", Served: true, Referenceable: false},
				{Name: "v1alpha2", Served: false, Referenceable: true},
				{Name: "v1alpha1", Served: false, Referenceable: false},
				{Name: "   ", Served: true, Referenceable: true},
			},
		},
	}
	f1, ok := buildFinding(d1, now)
	if !ok {
		t.Fatal("expected finding for d1")
	}
	if f1.Kind != findingKind || f1.SubjectKind != subjectKind || f1.Severity != model.SeverityInfo || !f1.OccurredAt.Equal(now) {
		t.Errorf("unexpected finding metadata: %+v", f1)
	}
	for _, want := range []string{
		"xqueues.platform.example.org",
		"(kind XQueue",
		"v1[served]",
		"v1beta1[served,not-referenceable]",
		"v1alpha2[not served,referenceable]",
		"v1alpha1[not served]",
	} {
		if !strings.Contains(f1.Title, want) {
			t.Errorf("Title %q missing %q", f1.Title, want)
		}
	}

	// Reordering versions produces the exact same DetailHash.
	d1Reordered := d1
	d1Reordered.Spec.Versions = []xrdVersion{
		{Name: "v1alpha1", Served: false, Referenceable: false},
		{Name: "v1", Served: true, Referenceable: true},
		{Name: "v1alpha2", Served: false, Referenceable: true},
		{Name: "v1beta1", Served: true, Referenceable: false},
	}
	f1Reordered, ok := buildFinding(d1Reordered, now)
	if !ok || f1Reordered.DetailHash != f1.DetailHash {
		t.Errorf("DetailHash not order-independent: %q vs %q", f1Reordered.DetailHash, f1.DetailHash)
	}

	// XRD with no kind and no versions declared.
	d2 := document{
		APIVersion: "apiextensions.crossplane.io/v1",
		Kind:       kindXRD,
		Metadata:   objectMeta{Name: "xminimal.example.org"},
	}
	f2, ok := buildFinding(d2, now)
	if !ok {
		t.Fatal("expected finding for d2")
	}
	if !strings.Contains(f2.Title, "xminimal.example.org") || !strings.Contains(f2.Title, "no versions declared") {
		t.Errorf("unexpected minimal Title: %q", f2.Title)
	}
}

func TestListFilesDecodeFileAndReadDocsP31(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "nested.yaml"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ignore.txt"), []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	yamlDoc := "---\n# empty doc\n---\n" +
		"apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: ignored\n---\n" +
		"apiVersion: apiextensions.crossplane.io/v1\nkind: CompositeResourceDefinition\n" +
		"metadata:\n  name: xcaches.platform.example.org\nspec:\n  group: platform.example.org\n" +
		"  names:\n    kind: XCache\n    plural: xcaches\n  versions:\n    - name: v1\n      served: true\n      referenceable: true\n"
	jsonDoc := `{"apiVersion":"apiextensions.crossplane.io/v1","kind":"CompositeResourceDefinition","metadata":{"name":"xtopics.platform.example.org"},"spec":{"group":"platform.example.org","names":{"kind":"XTopic","plural":"xtopics"},"versions":[{"name":"v1alpha1","served":true,"referenceable":true}]}}`

	f1 := filepath.Join(dir, "a.yml")
	f2 := filepath.Join(dir, "b.json")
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
	if err := os.WriteFile(badFile, []byte("apiVersion: [\n"), 0o600); err != nil {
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
	doc := "apiVersion: apiextensions.crossplane.io/v1\nkind: CompositeResourceDefinition\n" +
		"metadata:\n  name: x1.example.org\nspec:\n  group: example.org\n  names:\n    kind: X1\n    plural: x1\n---\n" +
		"apiVersion: apiextensions.crossplane.io/v1\nkind: CompositeResourceDefinition\n" +
		"metadata:\n  name: x2.example.org\nspec:\n  group: example.org\n  names:\n    kind: X2\n    plural: x2\n"
	if err := os.WriteFile(filepath.Join(dir, "xrds.yaml"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}

	fixed := time.Date(2026, 7, 1, 8, 30, 0, 0, time.UTC)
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
	wantErr := errors.New("sink err")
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
	s.path = filepath.Join(dir, "nope.yaml")
	if err := s.Gather(context.Background(), &p31Sink{}); err == nil {
		t.Error("Gather missing path = nil, want error")
	}
}
