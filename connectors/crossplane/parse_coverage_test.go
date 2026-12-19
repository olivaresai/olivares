// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package crossplane

import (
	"reflect"
	"testing"
)

func TestIsXRDDoc(t *testing.T) {
	tests := []struct {
		name string
		doc  document
		want bool
	}{
		{
			name: "v1 CompositeResourceDefinition",
			doc:  document{APIVersion: "apiextensions.crossplane.io/v1", Kind: "CompositeResourceDefinition"},
			want: true,
		},
		{
			name: "v2 CompositeResourceDefinition",
			doc:  document{APIVersion: "apiextensions.crossplane.io/v2", Kind: "CompositeResourceDefinition"},
			want: true,
		},
		{
			name: "same group different kind Composition",
			doc:  document{APIVersion: "apiextensions.crossplane.io/v1", Kind: "Composition"},
			want: false,
		},
		{
			name: "wrong api group",
			doc:  document{APIVersion: "v1", Kind: "ConfigMap"},
			want: false,
		},
		{
			name: "empty document",
			doc:  document{},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isXRDDoc(tt.doc); got != tt.want {
				t.Errorf("isXRDDoc() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestVersionLabelAllPostures(t *testing.T) {
	tests := []struct {
		name string
		ver  xrdVersion
		want string
	}{
		{
			name: "served and referenceable",
			ver:  xrdVersion{Name: "v1", Served: true, Referenceable: true},
			want: "v1[served]",
		},
		{
			name: "served and not referenceable",
			ver:  xrdVersion{Name: "v1beta1", Served: true, Referenceable: false},
			want: "v1beta1[served,not-referenceable]",
		},
		{
			name: "not served and referenceable",
			ver:  xrdVersion{Name: "v1alpha1", Served: false, Referenceable: true},
			want: "v1alpha1[not served,referenceable]",
		},
		{
			name: "neither served nor referenceable trims name",
			ver:  xrdVersion{Name: " v1alpha2 ", Served: false, Referenceable: false},
			want: "v1alpha2[not served]",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := versionLabel(tt.ver); got != tt.want {
				t.Errorf("versionLabel() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestVersionLabelsAndNames(t *testing.T) {
	doc := document{
		Spec: xrdSpec{
			Versions: []xrdVersion{
				{Name: "v2", Served: true, Referenceable: true},
				{Name: "   ", Served: true, Referenceable: true},
				{Name: "v1alpha1", Served: true, Referenceable: false},
				{Name: "v1", Served: false, Referenceable: false},
			},
		},
	}

	wantLabels := []string{
		"v2[served]",
		"v1alpha1[served,not-referenceable]",
		"v1[not served]",
	}
	if got := versionLabels(doc); !reflect.DeepEqual(got, wantLabels) {
		t.Errorf("versionLabels() = %#v, want %#v", got, wantLabels)
	}

	wantNames := []string{"v1", "v1alpha1", "v2"}
	if got := versionNames(doc); !reflect.DeepEqual(got, wantNames) {
		t.Errorf("versionNames() = %#v, want %#v", got, wantNames)
	}
}

func TestCompositeAPIAndSubjectRef(t *testing.T) {
	tests := []struct {
		name    string
		doc     document
		wantAPI string
		wantRef string
	}{
		{
			name: "plural and group both present",
			doc: document{
				Metadata: objectMeta{Name: " xdatabases.platform.example.org "},
				Spec: xrdSpec{
					Group: "platform.example.org",
					Names: compositeNames{Plural: "xdatabases"},
				},
			},
			wantAPI: "xdata" + "bases.platform.example.org",
			wantRef: "xdatabases.platform.example.org",
		},
		{
			name: "plural only",
			doc: document{
				Metadata: objectMeta{Name: "xqueues"},
				Spec:     xrdSpec{Names: compositeNames{Plural: " xqueues "}},
			},
			wantAPI: "xqueues",
			wantRef: "xqueues",
		},
		{
			name: "group only",
			doc: document{
				Metadata: objectMeta{Name: "fallback-name"},
				Spec:     xrdSpec{Group: " infra.example.org "},
			},
			wantAPI: "infra." + "example.org",
			wantRef: "fallback-name",
		},
		{
			name: "neither plural nor group falls back to subjectRef",
			doc: document{
				Metadata: objectMeta{Name: " xclusters.example.org "},
			},
			wantAPI: "xclus" + "ters.example.org",
			wantRef: "xclusters.example.org",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := compositeAPI(tt.doc); got != tt.wantAPI {
				t.Errorf("compositeAPI() = %q, want %q", got, tt.wantAPI)
			}
			if got := subjectRef(tt.doc); got != tt.wantRef {
				t.Errorf("subjectRef() = %q, want %q", got, tt.wantRef)
			}
		})
	}
}
