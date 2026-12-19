// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
)

func TestBusinessSourceKindsCatalogCoverage(t *testing.T) {
	if len(businessSourceKinds) == 0 {
		t.Fatal("businessSourceKinds must not be empty")
	}
	for kind, dir := range businessSourceKinds {
		if strings.TrimSpace(kind) == "" || strings.TrimSpace(dir) == "" {
			t.Errorf("businessSourceKinds has blank entry %q -> %q", kind, dir)
		}
	}
	for _, docKind := range businessDocumentKinds {
		if _, ok := businessSourceKinds[docKind]; !ok {
			t.Errorf("businessDocumentKinds entry %q is missing from businessSourceKinds", docKind)
		}
	}
}

func TestErrBusinessSourceKindCoverage(t *testing.T) {
	origName := thisEdition.name
	t.Cleanup(func() { thisEdition.name = origName })

	tests := []struct {
		name        string
		editionName string
		kind        string
		wantContain []string
	}{
		{
			name:        "community edition names Business capability",
			editionName: "community",
			kind:        "sharepoint",
			wantContain: []string{`"sharepoint"`, "Olivares AI Business capability"},
		},
		{
			name:        "commercial edition names Identity and Scale add-on",
			editionName: "business",
			kind:        "conjur",
			wantContain: []string{`"conjur"`, "Olivares AI Business Identity & Scale"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			thisEdition.name = tc.editionName
			err := errBusinessSourceKind(tc.kind)
			if !errors.Is(err, api.ErrConnectorUnavailable) {
				t.Fatalf("err = %v, want errors.Is(_, api.ErrConnectorUnavailable)", err)
			}
			for _, sub := range tc.wantContain {
				if !strings.Contains(err.Error(), sub) {
					t.Errorf("err = %q, want substring %q", err.Error(), sub)
				}
			}
		})
	}
}

func TestUnsupportedSourceKindReasonCoverage(t *testing.T) {
	tests := []struct {
		name string
		kind string
		want string
	}{
		{
			name: "non-business unknown kind",
			kind: "nonexistent-connector",
			want: `unknown or unsupported source kind "nonexistent-connector"`,
		},
		{
			name: "empty kind",
			kind: "",
			want: `unknown or unsupported source kind ""`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := unsupportedSourceKindReason(tc.kind); got != tc.want {
				t.Fatalf("unsupportedSourceKindReason(%q) = %q, want %q", tc.kind, got, tc.want)
			}
		})
	}

	t.Run("unavailable business kind uses business refusal sentence", func(t *testing.T) {
		if !businessKindUnavailable("conjur") {
			t.Skip("conjur is wired in this build")
		}
		got := unsupportedSourceKindReason("conjur")
		if got != errBusinessSourceKind("conjur").Error() {
			t.Fatalf("unsupportedSourceKindReason(conjur) = %q, want %q", got, errBusinessSourceKind("conjur").Error())
		}
	})
}

func TestValidateBusinessSourcesConfigCoverage(t *testing.T) {
	tests := []struct {
		name    string
		cfg     sourcesConfig
		wantErr bool
		require string
	}{
		{
			name:    "empty config is valid",
			cfg:     sourcesConfig{},
			wantErr: false,
		},
		{
			name: "non-business source and document kinds pass",
			cfg: sourcesConfig{
				Sources:   []sourceSpec{{Name: "s1", Kind: "custom-unknown"}},
				Documents: []documentSpec{{Name: "d1", Kind: "filesystem"}},
			},
			wantErr: false,
		},
		{
			name: "external plugin bypasses business kind check for sources and documents",
			cfg: sourcesConfig{
				Sources:   []sourceSpec{{Name: "p1", Kind: "conjur", Plugin: &externalPluginSpec{}}},
				Documents: []documentSpec{{Name: "p2", Kind: "sharepoint", Plugin: &externalPluginSpec{}}},
			},
			wantErr: false,
		},
		{
			name: "first-party unavailable business observation source rejected",
			cfg: sourcesConfig{
				Sources: []sourceSpec{{Name: "s-conjur", Kind: "conjur"}},
			},
			wantErr: true,
			require: "conjur",
		},
		{
			name: "first-party unavailable business document source rejected",
			cfg: sourcesConfig{
				Documents: []documentSpec{{Name: "d-conjur", Kind: "conjur"}},
			},
			wantErr: true,
			require: "conjur",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.require != "" && !businessKindUnavailable(tc.require) {
				t.Skipf("%s is wired in this build", tc.require)
			}
			err := validateBusinessSourcesConfig(tc.cfg)
			if tc.wantErr {
				if !errors.Is(err, api.ErrConnectorUnavailable) {
					t.Fatalf("err = %v, want api.ErrConnectorUnavailable", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}
