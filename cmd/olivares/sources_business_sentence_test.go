// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// The one Business source refusal names what the running build is actually missing:
// Community names the Business edition, and a commercial build that cannot construct the
// kind (base Business without identity-scale, which builds conjur) names the add-on
// instead of telling an operator who already runs Business to run it. This file carries
// no build tag so every build pins both sentences through the paths that share
// errBusinessSourceKind: the config validation, the unsupported-kind reason and the
// refusal itself.
func TestBusinessSourceRefusalNamesWhatTheBuildLacks(t *testing.T) {
	previous := thisEdition
	t.Cleanup(func() { thisEdition = previous })

	cases := []struct {
		edition editionPorts
		refusal string
	}{
		{
			edition: editionPorts{name: "community"},
			refusal: `connector unavailable in this edition: the "conjur" connector is an Olivares AI Business capability; run the Olivares AI Business edition or remove it from the configuration`,
		},
		{
			// The base Business build, and any commercial build without the add-on.
			edition: editionPorts{name: "enterprise"},
			refusal: `connector unavailable in this edition: the "conjur" connector requires Olivares AI Business Identity & Scale, which this build does not include; remove it from the configuration`,
		},
	}
	for _, c := range cases {
		thisEdition = c.edition
		got := errBusinessSourceKind("conjur")
		if !errors.Is(got, api.ErrConnectorUnavailable) {
			t.Errorf("edition %q: refusal %v is not ErrConnectorUnavailable", c.edition.name, got)
		}
		if got.Error() != c.refusal {
			t.Errorf("edition %q: refusal = %q, want %q", c.edition.name, got.Error(), c.refusal)
		}
		// The shared paths carry the same sentence: there is no second copy of it.
		if reason := unsupportedSourceKindReason("conjur"); reason != c.refusal {
			t.Errorf("edition %q: unsupportedSourceKindReason = %q, want the one refusal %q", c.edition.name, reason, c.refusal)
		}
		err := validateBusinessSourcesConfig(sourcesConfig{Sources: []sourceSpec{{Name: "a", Kind: "conjur", Tenant: "acme"}}})
		if !errors.Is(err, api.ErrConnectorUnavailable) || err.Error() != c.refusal {
			t.Errorf("edition %q: config refusal = %v, want %q", c.edition.name, err, c.refusal)
		}
	}
}

// A kind that only the identity roster reads (claude-wif) is refused among the sources with
// the list it belongs in, in the build that has it, and stays unknown where nothing has it.
// Every build runs this, as above: Community has no identity roster.
func TestASourceThatIsAnIdentitySourceNamesItsList(t *testing.T) {
	const kind = "claude-wif"
	want := `unknown or unsupported source kind "claude-wif"`
	wantOnboard := `unknown connector kind "claude-wif" (not offered by this build)`
	if _, _, here := buildRosterProvider(kind); here {
		want = `"claude-wif" is an identity source: write it in the "identity" list of the file OLIVARES_SOURCES_CONFIG names`
		wantOnboard = want
	}
	if got := unsupportedSourceKindReason(kind); got != want {
		t.Errorf("reason = %q, want %q", got, want)
	}
	if got := checkSourceKind(model.SourceDef{Kind: kind}); len(got) != 1 || got[0] != want {
		t.Errorf("sources plan = %q, want only %q", got, want)
	}
	if _, _, got := (&sourceReconciler{}).defaultPrepare(context.Background(), model.SourceDef{Kind: kind}); got != want {
		t.Errorf("apply = %q, want %q", got, want)
	}
	if err := requireKnownOnboardKind(kind); !errors.Is(err, auth.ErrBadSourceDef) || !strings.Contains(err.Error(), wantOnboard) {
		t.Errorf("onboarding = %v, want a bad definition that says %q", err, wantOnboard)
	}
	// A typo is no identity source in any build.
	if got, want := unsupportedSourceKindReason("claude-wiff"), `unknown or unsupported source kind "claude-wiff"`; got != want {
		t.Errorf("reason of a typo = %q, want %q", got, want)
	}
}
