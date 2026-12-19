// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package toolinstall

import (
	"context"
	"io"
	"reflect"
	"strings"
	"testing"
)

type providerCoverageStub struct {
	key string
}

func (p *providerCoverageStub) Key() string { return p.key }

func (p *providerCoverageStub) Resolve(context.Context, Request) (*Plan, *Material, error) {
	return nil, nil, nil
}

func (p *providerCoverageStub) VerifyMaterial(context.Context, *Material) (*VerifiedManifest, error) {
	return nil, nil
}

func (p *providerCoverageStub) FetchArtifact(context.Context, *Plan, io.Writer) (Artifact, error) {
	return Artifact{}, nil
}

func (p *providerCoverageStub) Probe(context.Context, string, string, string) (ProbeReport, error) {
	return ProbeReport{}, nil
}

func (p *providerCoverageStub) DefaultPaths(string) []string { return nil }

func TestCatalogKeysCoverage(t *testing.T) {
	tests := []struct {
		name      string
		providers []Provider
		want      []string
	}{
		{
			name:      "empty catalog",
			providers: nil,
			want:      []string{},
		},
		{
			name:      "single provider",
			providers: []Provider{&providerCoverageStub{key: "claude"}},
			want:      []string{"claude"},
		},
		{
			name: "sorted order",
			providers: []Provider{
				&providerCoverageStub{key: "grok"},
				&providerCoverageStub{key: "claude"},
				&providerCoverageStub{key: "codex"},
			},
			want: []string{"claude", "codex", "grok"},
		},
		{
			name: "duplicate key deduplicated",
			providers: []Provider{
				&providerCoverageStub{key: "claude"},
				&providerCoverageStub{key: "claude"},
			},
			want: []string{"claude"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cat := NewCatalog(tc.providers...)
			got := cat.Keys()
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Keys() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCatalogLookupCoverage(t *testing.T) {
	claude := &providerCoverageStub{key: "claude"}
	codex := &providerCoverageStub{key: "codex"}
	cat := NewCatalog(codex, claude)

	tests := []struct {
		name     string
		catalog  *Catalog
		driver   string
		want     Provider
		wantKind string
		wantMsg  string
	}{
		{
			name:    "found claude",
			catalog: cat,
			driver:  "claude",
			want:    claude,
		},
		{
			name:    "found codex",
			catalog: cat,
			driver:  "codex",
			want:    codex,
		},
		{
			name:     "missing driver lists registered keys",
			catalog:  cat,
			driver:   "grok",
			wantKind: KindUnsupportedProvider,
			wantMsg:  "[claude codex]",
		},
		{
			name:     "empty catalog missing driver",
			catalog:  NewCatalog(),
			driver:   "claude",
			wantKind: KindUnsupportedProvider,
			wantMsg:  "[]",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.catalog.Lookup(tc.driver)
			if tc.wantKind != "" {
				if err == nil {
					t.Fatalf("Lookup(%q) = %v, want refusal %q", tc.driver, got, tc.wantKind)
				}
				if kind := KindOf(err); kind != tc.wantKind {
					t.Fatalf("KindOf(%v) = %q, want %q", err, kind, tc.wantKind)
				}
				if !strings.Contains(err.Error(), tc.wantMsg) {
					t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantMsg)
				}
				return
			}
			if err != nil {
				t.Fatalf("Lookup(%q) error = %v", tc.driver, err)
			}
			if got != tc.want {
				t.Fatalf("Lookup(%q) = %p, want %p", tc.driver, got, tc.want)
			}
		})
	}
}
