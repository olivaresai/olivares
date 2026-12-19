// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessioncockpit

import (
	"context"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/sdk"
)

func TestPlaceholderDescriptorAndNamespaceCoverage(t *testing.T) {
	p := NewPlaceholder()
	if p == nil {
		t.Fatal("NewPlaceholder returned nil")
	}
	if got := p.APINamespace(); got != Namespace {
		t.Errorf("APINamespace() = %q, want %q", got, Namespace)
	}

	desc := p.Descriptor()
	cases := []struct {
		name string
		got  string
		want string
	}{
		{"name", desc.Name, "olivares.session-cockpit"},
		{"version", desc.Version, "0.1.0"},
		{"api_version", desc.APIVersion, sdk.APIVersion},
		{"type", string(desc.Type), string(sdk.TypeModule)},
		{"title", desc.Title, "Session cockpit (availability)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Errorf("Descriptor().%s = %q, want %q", tc.name, tc.got, tc.want)
			}
		})
	}
	if !strings.Contains(desc.Description, "/v1/m/sessions/cockpit") {
		t.Errorf("Descriptor().Description = %q, want mention of /v1/m/sessions/cockpit", desc.Description)
	}
}

func TestPlaceholderLifecycleNoOpsCoverage(t *testing.T) {
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	cases := []struct {
		name string
		ctx  context.Context
	}{
		{"background", context.Background()},
		{"canceled", canceledCtx},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := NewPlaceholder()
			if err := p.Init(tc.ctx, nil); err != nil {
				t.Errorf("Init() error = %v, want nil", err)
			}
			if err := p.Start(tc.ctx); err != nil {
				t.Errorf("Start() error = %v, want nil", err)
			}
			if err := p.Stop(tc.ctx); err != nil {
				t.Errorf("Stop() error = %v, want nil", err)
			}
		})
	}
}
