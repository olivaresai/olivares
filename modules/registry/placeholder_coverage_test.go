// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package registry

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/modulespec"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/sdk"
)

func TestPlaceholderDescriptorAndLifecycleCoverage(t *testing.T) {
	cases := []struct {
		name         string
		spec         modulespec.Spec
		wantDescPart string
	}{
		{
			name: "engineer edition capitalized",
			spec: modulespec.Spec{
				Namespace: "demo-eng",
				Name:      "olivares.demo-eng",
				Edition:   "engineer",
				Title:     "Demo engineer module",
			},
			wantDescPart: "Demo engineer module is part of Olivares AI Engineer.",
		},
		{
			name: "business edition capitalized",
			spec: modulespec.Spec{
				Namespace: "demo-biz",
				Name:      "olivares.demo-biz",
				Edition:   "business",
				Title:     "Demo business module",
			},
			wantDescPart: "Demo business module is part of Olivares AI Business.",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &placeholder{spec: tc.spec}
			desc := p.Descriptor()
			if desc.Name != tc.spec.Name || desc.Title != tc.spec.Title || desc.APIVersion != sdk.APIVersion || desc.Type != sdk.TypeModule {
				t.Errorf("Descriptor() = %+v", desc)
			}
			if !strings.Contains(desc.Description, tc.wantDescPart) {
				t.Errorf("Descriptor().Description = %q, want substring %q", desc.Description, tc.wantDescPart)
			}
			if got := p.APINamespace(); got != tc.spec.Namespace {
				t.Errorf("APINamespace() = %q, want %q", got, tc.spec.Namespace)
			}
			if perms := p.Permissions(); perms != nil {
				t.Errorf("Permissions() = %v, want nil", perms)
			}
			var reg countingRegistrar
			p.APIRoutes(&reg)
			if reg.routes != 0 {
				t.Errorf("APIRoutes registered %d routes, want 0", reg.routes)
			}
			if err := p.Init(context.Background(), nil); err != nil {
				t.Errorf("Init() = %v, want nil", err)
			}
			if err := p.Start(context.Background()); err != nil {
				t.Errorf("Start() = %v, want nil", err)
			}
			if err := p.Stop(context.Background()); err != nil {
				t.Errorf("Stop() = %v, want nil", err)
			}
		})
	}
}

func TestPlaceholderNamespaceRefusalCoverage(t *testing.T) {
	cases := []struct {
		name       string
		refusal    *modulespec.Refusal
		wantStatus int
		wantCode   string
		wantMsg    string
		wantOK     bool
		wantFlat   bool
	}{
		{
			name:   "no refusal configured",
			wantOK: false,
		},
		{
			name: "structured refusal",
			refusal: &modulespec.Refusal{
				Status:  http.StatusForbidden,
				Code:    "edition_required",
				Message: "requires business edition",
				Flat:    false,
			},
			wantStatus: http.StatusForbidden,
			wantCode:   "edition_required",
			wantMsg:    "requires business edition",
			wantOK:     true,
			wantFlat:   false,
		},
		{
			name: "flat refusal",
			refusal: &modulespec.Refusal{
				Status:  http.StatusNotImplemented,
				Code:    "not_included",
				Message: "not in this build",
				Flat:    true,
			},
			wantStatus: http.StatusNotImplemented,
			wantCode:   "not_included",
			wantMsg:    "not in this build",
			wantOK:     true,
			wantFlat:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &placeholder{spec: modulespec.Spec{
				Namespace: "demo",
				Name:      "olivares.demo",
				Edition:   "business",
				Refusal:   tc.refusal,
			}}
			status, code, msg, ok := p.NamespaceRefusal()
			if status != tc.wantStatus || code != tc.wantCode || msg != tc.wantMsg || ok != tc.wantOK {
				t.Errorf("NamespaceRefusal() = (%d, %q, %q, %v), want (%d, %q, %q, %v)",
					status, code, msg, ok, tc.wantStatus, tc.wantCode, tc.wantMsg, tc.wantOK)
			}
			if flat := p.NamespaceRefusalFlat(); flat != tc.wantFlat {
				t.Errorf("NamespaceRefusalFlat() = %v, want %v", flat, tc.wantFlat)
			}
		})
	}
}

func TestWithheldAndTablePlaceholderCoverage(t *testing.T) {
	t.Run("unknown namespace refused", func(t *testing.T) {
		if _, err := withheld("nonexistent-module-namespace", nil); err == nil {
			t.Fatal("withheld() accepted unknown namespace, want error")
		}
	})

	t.Run("tablePlaceholder delegates RegisterSchema", func(t *testing.T) {
		called := false
		wantErr := errors.New("schema failure")
		tp := &tablePlaceholder{
			placeholder: &placeholder{spec: modulespec.Spec{Namespace: "demo", Name: "olivares.demo", Edition: "business"}},
			register: func(store.ExtensionRegistry) error {
				called = true
				return wantErr
			},
		}
		if err := tp.RegisterSchema(nil); !errors.Is(err, wantErr) {
			t.Errorf("RegisterSchema() = %v, want %v", err, wantErr)
		}
		if !called {
			t.Error("register callback was not invoked")
		}
	})

	t.Run("retiringPlaceholder stores and returns data handle", func(t *testing.T) {
		rp := &retiringPlaceholder{
			tablePlaceholder: &tablePlaceholder{
				placeholder: &placeholder{spec: modulespec.Spec{Namespace: "demo", Name: "olivares.demo", Edition: "business"}},
			},
		}
		if got := rp.currentData(); got != nil {
			t.Errorf("initial currentData() = %v, want nil", got)
		}
		var nilData api.ModuleData
		rp.UseData(nilData)
		if got := rp.currentData(); got != nil {
			t.Errorf("currentData() after nil UseData = %v, want nil", got)
		}
	})
}
