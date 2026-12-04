// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// presenceCensus is a census whose one contribution declares a module this build links
// no step for, by the presence of the store it owns.
type presenceCensus struct{ c store.CompositionContribution }

func (presenceCensus) CensusDescriptors() []model.EntityDescriptor { return nil }
func (presenceCensus) CompositionReadiness() store.Readiness {
	return store.Readiness{Computed: true}
}
func (presenceCensus) CompositionReaders() map[string][]string { return nil }
func (p presenceCensus) CompositionContributions() []store.CompositionContribution {
	return []store.CompositionContribution{p.c}
}

// A module a contribution declares by the presence of its outside store, and that this
// build links no step for, is missing only where that store exists: absent proves it holds
// nothing, present or unreadable keeps the census incomplete, naming the module.
func TestAMissingStepIsProvenAbsentOnlyByItsStoresAbsence(t *testing.T) {
	where := store.OutsidePresence{Module: "outside-module", SQLiteFile: "outside/outside.db", PostgresSchema: "olivares_outside"}
	census := presenceCensus{c: store.CompositionContribution{Edition: "synthetic", Modules: []string{"outside-module"},
		Presence: []store.OutsidePresence{where}}}
	for _, tc := range []struct {
		name  string
		probe store.OutsidePresenceProbe
		want  string
	}{
		{"absent", func(context.Context, store.OutsidePresence) (bool, error) { return false, nil }, ""},
		{"present", func(context.Context, store.OutsidePresence) (bool, error) { return true, nil },
			"census_incomplete:outside-module: its store is present in this installation and this build links no reader"},
		{"unreadable", func(context.Context, store.OutsidePresence) (bool, error) { return false, errors.New("io") },
			"census_incomplete:outside-module: its store's presence could not be read"},
		{"no probe", nil, "census_incomplete:outside-module: its store's presence could not be read"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &Authenticator{census: census}
			a.UseOutsidePresence(tc.probe)
			var asked []store.OutsidePresence
			if tc.probe != nil {
				probe := tc.probe
				a.UseOutsidePresence(func(ctx context.Context, p store.OutsidePresence) (bool, error) {
					asked = append(asked, p)
					return probe(ctx, p)
				})
			}
			if got := a.missingSteps(context.Background(), nil); got != tc.want {
				t.Errorf("missing steps = %q, want %q", got, tc.want)
			}
			if tc.probe != nil && (len(asked) != 1 || asked[0] != where) {
				t.Errorf("the probe was asked %v, want once for %v", asked, where)
			}
		})
	}
	// A module declared without a presence stays missing whatever its store: the census
	// never proves absence it was not told how to look for.
	a := &Authenticator{census: presenceCensus{c: store.CompositionContribution{Edition: "synthetic", Modules: []string{"plain-module"}}}}
	a.UseOutsidePresence(func(context.Context, store.OutsidePresence) (bool, error) { return false, nil })
	if got := a.missingSteps(context.Background(), nil); !strings.HasPrefix(got, "census_incomplete:plain-module") {
		t.Errorf("a module declared without presence = %q, want it missing", got)
	}
}

// OutsideStorePresence is the census's own answer, asked by module: the declared presence of
// the module's store, read by the bound probe. Only a store proven absent answers absent;
// present is present; an unreadable presence, no probe or a module declared without a
// presence is an error, never absence.
func TestOutsideStorePresenceIsTheCensusAnswer(t *testing.T) {
	ctx := context.Background()
	where := store.OutsidePresence{Module: "outside-module", SQLiteFile: "outside/outside.db", PostgresSchema: "olivares_outside"}
	census := presenceCensus{c: store.CompositionContribution{Edition: "synthetic", Modules: []string{"outside-module"},
		Presence: []store.OutsidePresence{where}}}
	for _, tc := range []struct {
		name    string
		probe   store.OutsidePresenceProbe
		present bool
		fails   bool
	}{
		{"absent", func(context.Context, store.OutsidePresence) (bool, error) { return false, nil }, false, false},
		{"present", func(context.Context, store.OutsidePresence) (bool, error) { return true, nil }, true, false},
		{"unreadable", func(context.Context, store.OutsidePresence) (bool, error) { return false, errors.New("io") }, false, true},
		{"no probe", nil, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &Authenticator{census: census}
			var asked []store.OutsidePresence
			if tc.probe != nil {
				probe := tc.probe
				a.UseOutsidePresence(func(ctx context.Context, p store.OutsidePresence) (bool, error) {
					asked = append(asked, p)
					return probe(ctx, p)
				})
			}
			present, err := a.OutsideStorePresence(ctx, "outside-module")
			if (err != nil) != tc.fails || present != tc.present {
				t.Fatalf("presence = %v, %v; want present=%v failing=%v", present, err, tc.present, tc.fails)
			}
			if tc.probe != nil && (len(asked) != 1 || asked[0] != where) {
				t.Errorf("the probe was asked %v, want once for %v", asked, where)
			}
		})
	}
	a := &Authenticator{census: census}
	a.UseOutsidePresence(func(context.Context, store.OutsidePresence) (bool, error) { return false, nil })
	if present, err := a.OutsideStorePresence(ctx, "plain-module"); !errors.Is(err, ErrNoDeclaredPresence) || present {
		t.Errorf("a module declared without a presence = %v, %v; want ErrNoDeclaredPresence", present, err)
	}
}
