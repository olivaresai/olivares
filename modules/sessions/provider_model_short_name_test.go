// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"encoding/json"
	"strings"
	"testing"
)

// short_name is the model's name without the vendor word the tool's own mark already says.
// It is absent when there is nothing to take off, and the console then reads display_name.
func TestShortModelName(t *testing.T) {
	for _, c := range []struct {
		driver, display, want string
	}{
		{providerDriverClaude, "Claude Opus 5.5", "Opus 5.5"},
		{providerDriverClaude, "Claude Sonnet 5.5 (1M context)", "Sonnet 5.5 (1M context)"},
		{providerDriverClaude, "Claude Haiku 5.5", "Haiku 5.5"},
		{providerDriverClaude, "Opus 5.5", ""},        // nothing to take off
		{providerDriverClaude, "Claude", ""},          // nothing would be left
		{providerDriverClaude, "Claude ", ""},         // only the vendor word
		{providerDriverClaude, "Claudette 2", ""},     // not the vendor word
		{providerDriverClaude, "claude opus 5.5", ""}, // the vendor's own spelling only
		{providerDriverClaude, "", ""},
		{providerDriverCodex, "Claude Opus 5.5", ""}, // another tool's mark says another word
		{providerDriverCodex, "GPT-5.5", ""},
	} {
		if got := shortModelName(c.driver, c.display); got != c.want {
			t.Errorf("shortModelName(%q, %q) = %q, want %q", c.driver, c.display, got, c.want)
		}
	}
}

func TestShortNamesAreSetOnTheCatalogOnly(t *testing.T) {
	models := withShortNames(providerDriverClaude, []CatalogModel{
		{ID: "opus", DisplayName: "Claude Opus 5.5"},
		{ID: "x", DisplayName: "Opus 5.5"},
		{ID: "raw-id-only"},
	})
	if models[0].ShortName != "Opus 5.5" || models[1].ShortName != "" || models[2].ShortName != "" {
		t.Fatalf("short names = %q %q %q", models[0].ShortName, models[1].ShortName, models[2].ShortName)
	}
	raw, err := json.Marshal(models)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(raw), `"short_name"`); got != 1 {
		t.Errorf("%d short_name keys in %s, want one (absent when empty)", got, raw)
	}
	if models[0].DisplayName != "Claude Opus 5.5" {
		t.Errorf("display_name was changed: %q", models[0].DisplayName)
	}
}

func TestShortNameIsPublishedInTheCatalogSchema(t *testing.T) {
	raw, err := json.Marshal(sessionsModelCatalogSchema())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"short_name"`) {
		t.Fatalf("the model entry schema does not publish short_name: %s", raw)
	}
}
