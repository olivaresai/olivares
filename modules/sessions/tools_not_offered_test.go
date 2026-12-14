// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"testing"
)

// A tool this release offers no more (driverfacts NotOffered, Gemini CLI) is not named by
// readiness where it is not installed: AI tools offers no install of it, so "install it
// first" would send the reader nowhere. Where it is installed it is answered as before,
// and a resolve for it says why it is not offered instead of where to install it.
func TestToolsReadiness_NamesAToolNotOfferedOnlyWhereItIsInstalled(t *testing.T) {
	ctx := context.Background()
	// Spelled out, not read from driverfacts, so the test says what a person reads.
	const why = "Google's official tool is Antigravity."
	named := func(all []ToolReadiness) (ToolReadiness, bool) {
		for _, a := range all {
			if a.Driver == providerDriverGemini {
				return a, true
			}
		}
		return ToolReadiness{}, false
	}

	m, tenant, stub := resolveHarness(t)
	m.ToolLogin = stub.status
	all, err := m.ToolsReadiness(ctx, tenant)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := named(all); ok {
		t.Fatalf("readiness names Gemini CLI though it is not installed and not offered: %+v", got)
	}
	one, err := m.toolReadiness(ctx, tenant, providerDriverGemini)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Gemini CLI is not installed here, and this release does not offer it: " + why; one.Message != want || one.Code != resolveCodeToolNotInstalled {
		t.Fatalf("one tool's readiness = %+v, want code %s message %q", one, resolveCodeToolNotInstalled, want)
	}

	stub.installed[providerDriverGemini] = true
	all, err = m.ToolsReadiness(ctx, tenant)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := named(all); !ok || got.Code == resolveCodeToolNotInstalled {
		t.Fatalf("an installed Gemini CLI is not answered as installed: %+v (listed %v)", got, ok)
	}
}
