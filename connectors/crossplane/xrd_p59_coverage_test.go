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

func TestIsXRDDocAndCompositeAPIP59(t *testing.T) {
	if !isXRDDoc(document{APIVersion: "apiextensions.crossplane.io/v1", Kind: "CompositeResourceDefinition"}) {
		t.Error("expected v1 XRD to match")
	}
	if !isXRDDoc(document{APIVersion: "apiextensions.crossplane.io/v2", Kind: "CompositeResourceDefinition"}) {
		t.Error("expected v2 XRD to match")
	}
	if isXRDDoc(document{APIVersion: "apiextensions.crossplane.io/v1", Kind: "Composition"}) {
		t.Error("Composition should not match")
	}
	if isXRDDoc(document{APIVersion: "v1", Kind: "CompositeResourceDefinition"}) {
		t.Error("wrong apiVersion should not match")
	}

	cases := []struct {
		name string
		doc  document
		want string
	}{
		{
			name: "plural and group",
			doc:  document{Metadata: objectMeta{Name: "x.g"}, Spec: xrdSpec{Group: "g.example.org", Names: compositeNames{Plural: "xdbs"}}},
			want: "xdbs.g.example.org",
		},
		{
			name: "plural only",
			doc:  document{Metadata: objectMeta{Name: "x.g"}, Spec: xrdSpec{Names: compositeNames{Plural: "xdbs"}}},
			want: "xdbs",
		},
		{
			name: "group only",
			doc:  document{Metadata: objectMeta{Name: "x.g"}, Spec: xrdSpec{Group: "g.example.org"}},
			want: "g.example.org",
		},
		{
			name: "fallback to metadata name",
			doc:  document{Metadata: objectMeta{Name: "  xclusters.example.org  "}},
			want: "xclusters.example.org",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := compositeAPI(tc.doc); got != tc.want {
				t.Errorf("compositeAPI() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestVersionLabelsAndNamesOrderingP59(t *testing.T) {
	doc := document{
		Spec: xrdSpec{
			Versions: []xrdVersion{
				{Name: "v1beta1", Served: true, Referenceable: true},
				{Name: "v1alpha2", Served: true, Referenceable: false},
				{Name: "v1alpha1", Served: false, Referenceable: true},
				{Name: "v0", Served: false, Referenceable: false},
				{Name: "   ", Served: true, Referenceable: true},
			},
		},
	}

	labels := versionLabels(doc)
	wantLabels := []string{
		"v1beta1[served]",
		"v1alpha2[served,not-referenceable]",
		"v1alpha1[not served,referenceable]",
		"v0[not served]",
	}
	if len(labels) != len(wantLabels) {
		t.Fatalf("versionLabels len = %d, want %d: %v", len(labels), len(wantLabels), labels)
	}
	for i := range wantLabels {
		if labels[i] != wantLabels[i] {
			t.Errorf("labels[%d] = %q, want %q", i, labels[i], wantLabels[i])
		}
	}

	names := versionNames(doc)
	wantNames := []string{"v0", "v1alpha1", "v1alpha2", "v1beta1"}
	if len(names) != len(wantNames) {
		t.Fatalf("versionNames len = %d, want %d: %v", len(names), len(wantNames), names)
	}
	for i := range wantNames {
		if names[i] != wantNames[i] {
			t.Errorf("names[%d] = %q, want %q", i, names[i], wantNames[i])
		}
	}
}

func TestBuildFindingTitleAndStableHashP59(t *testing.T) {
	now := time.Date(2026, 8, 1, 9, 0, 0, 0, time.UTC)

	if _, ok := buildFinding(document{}, now); ok {
		t.Fatal("document without metadata.name should return ok=false")
	}

	docA := document{
		Metadata: objectMeta{Name: "xqueues.platform.example.org"},
		Spec: xrdSpec{
			Group: "platform.example.org",
			Names: compositeNames{Kind: "XQueue", Plural: "xqueues"},
			Versions: []xrdVersion{
				{Name: "v1beta1", Served: true, Referenceable: true},
				{Name: "v1alpha1", Served: false, Referenceable: false},
			},
		},
	}
	docB := docA
	docB.Spec.Versions = []xrdVersion{docA.Spec.Versions[1], docA.Spec.Versions[0]}

	fA, okA := buildFinding(docA, now)
	fB, okB := buildFinding(docB, now)
	if !okA || !okB {
		t.Fatal("expected findings for both orderings")
	}
	if fA.DetailHash != fB.DetailHash {
		t.Errorf("DetailHash should be order-independent: %q != %q", fA.DetailHash, fB.DetailHash)
	}
	if fA.Severity != model.SeverityInfo || fA.Kind != findingKind || fA.SubjectKind != subjectKind {
		t.Errorf("unexpected finding metadata: %+v", fA)
	}
	if !strings.Contains(fA.Title, "kind XQueue") || !strings.Contains(fA.Title, "v1beta1[served]") {
		t.Errorf("unexpected title: %q", fA.Title)
	}

	// No kind and no versions degrades gracefully.
	minimal := document{Metadata: objectMeta{Name: "xmin.example.org"}}
	fMin, okMin := buildFinding(minimal, now)
	if !okMin || !strings.Contains(fMin.Title, "no versions declared") {
		t.Fatalf("minimal finding = %+v, %v", fMin, okMin)
	}
}

func TestDecodeMultiDocAndDirectoryP59(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "nested.yaml"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "readme.txt"), []byte("ignored"), 0o600); err != nil {
		t.Fatal(err)
	}
	multiYAML := `---
apiVersion: v1
kind: ConfigMap
metadata:
  name: ignore-me
---
apiVersion: apiextensions.crossplane.io/v1
kind: CompositeResourceDefinition
metadata:
  name: xcaches.platform.example.org
spec:
  group: platform.example.org
  names:
    kind: XCache
    plural: xcaches
  versions:
    - name: v1alpha1
      served: true
      referenceable: true
`
	if err := os.WriteFile(filepath.Join(dir, "01.yaml"), []byte(multiYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	jsonDoc := `{"apiVersion":"apiextensions.crossplane.io/v1","kind":"CompositeResourceDefinition","metadata":{"name":"xbuckets.platform.example.org"},"spec":{"group":"platform.example.org","names":{"kind":"XBucket","plural":"xbuckets"}}}`
	if err := os.WriteFile(filepath.Join(dir, "02.json"), []byte(jsonDoc), 0o600); err != nil {
		t.Fatal(err)
	}

	s := New()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": dir}}); err != nil {
		t.Fatalf("Open(dir): %v", err)
	}
	docs, err := s.readDocs()
	if err != nil {
		t.Fatalf("readDocs: %v", err)
	}
	if len(docs) != 2 || docs[0].Metadata.Name != "xcaches.platform.example.org" || docs[1].Metadata.Name != "xbuckets.platform.example.org" {
		t.Fatalf("readDocs = %+v", docs)
	}

	badYAML := filepath.Join(dir, "bad.yml")
	if err := os.WriteFile(badYAML, []byte(":\t:bad:yaml: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := decodeFile(badYAML); err == nil {
		t.Fatal("decodeFile invalid yaml expected error")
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
	path := filepath.Join(dir, "xrd.yaml")
	if err := os.WriteFile(path, []byte("apiVersion: apiextensions.crossplane.io/v1\nkind: CompositeResourceDefinition\nmetadata:\n  name: xdb.example.org\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	fixed := time.Date(2026, 9, 2, 12, 30, 0, 0, time.UTC)
	s.now = func() time.Time { return fixed }
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"path": path}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	sk := &sinkP59{}
	if err := s.Gather(context.Background(), sk); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sk.findings) != 1 || !sk.findings[0].OccurredAt.Equal(fixed) {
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
