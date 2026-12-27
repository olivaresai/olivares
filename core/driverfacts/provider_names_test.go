// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package driverfacts

import (
	"slices"
	"testing"
)

// A tool and its company are one provider under either name, no two providers share a name,
// and a name of neither stands alone.
func TestProviderNames(t *testing.T) {
	for name, want := range map[string][]string{
		"claude":     {"anthropic", "claude"},
		"anthropic":  {"anthropic", "claude"},
		"codex":      {"codex", "openai"},
		"openai":     {"codex", "openai"},
		"gemini-cli": {"gemini", "gemini-cli", "google"},
		"google":     {"gemini", "gemini-cli", "google"},
		"ollama":     {"ollama"},
		"our-models": {"our-models"},
		"":           {""},
	} {
		if got := ProviderNames(name); !slices.Equal(got, want) {
			t.Errorf("ProviderNames(%q) = %v, want %v", name, got, want)
		}
	}
	owner := map[string]string{}
	for _, f := range All() {
		for _, name := range ProviderNames(f.Key) {
			if other, taken := owner[name]; taken {
				t.Errorf("%q names both %s and %s", name, other, f.Key)
			}
			owner[name] = f.Key
		}
	}
}
