// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package license

import "testing"

func TestARefusalAgreesWithTheNameOfItsFeature(t *testing.T) {
	for _, tc := range []struct{ feature, want string }{
		{"Model governance records", "Model governance records are part of Olivares AI Business"},
		{"Enterprise connectors", "Enterprise connectors are part of Olivares AI Business"},
		{"the selected features", "The selected features are part of Olivares AI Business"},
		{"Access requests", "Access requests are part of Olivares AI Business"},
		{"Routine policies", "Routine policies are part of Olivares AI Business"},
		{"Groups of people", "Groups of people are part of Olivares AI Business"},
		{"Several organizations", "Several organizations are part of Olivares AI Business"},
		{"The access map", "The access map is part of Olivares AI Business"},
		{"FinOps", "FinOps is part of Olivares AI Business"},
		{"FinOps spend analysis", "FinOps spend analysis is part of Olivares AI Business"},
		{"Usage of other people", "Usage of other people is part of Olivares AI Business"},
		{"Assigning providers to people", "Assigning providers to people is part of Olivares AI Business"},
		{"Granting a secret that agents use", "Granting a secret that agents use is part of Olivares AI Business"},
		{"A spend limit for other people", "A spend limit for other people is part of Olivares AI Business"},
		{"Keys held in your key service", "Keys held in your key service are part of Olivares AI Business"},
		{"MCP tool-pinning (rug-pull detection)", "MCP tool-pinning (rug-pull detection) is part of Olivares AI Business"},
		{"Alerting destinations", "Alerting destinations are part of Olivares AI Business"},
		{"Ask Olivares", "Ask Olivares is part of Olivares AI Business"},
		{"Evals", "Evals are part of Olivares AI Business"},
		{"", " is part of Olivares AI Business"},
	} {
		if got := PartOf(tc.feature, "Business"); got != tc.want {
			t.Errorf("PartOf(%q) = %q, want %q", tc.feature, got, tc.want)
		}
	}
}
