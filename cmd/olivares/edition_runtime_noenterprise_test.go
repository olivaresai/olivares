// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"reflect"
	"slices"
	"testing"

	"github.com/olivaresai/olivares/modules/agentroles"
	"github.com/olivaresai/olivares/modules/aiterms"
	"github.com/olivaresai/olivares/modules/sessioncockpit"
)

// Community is the zero value of editionPorts plus its real behaviors. A port filled
// here is a behavior Community has, or one that announces an absent Business capability
// (sessionDecoys names a set key at boot; routeGate answers 403 edition_required for a
// capability placed above Community; withoutSingleSignOn ends at start the sessions single
// sign-on minted and names the accounts that sign in only through an identity provider;
// httpRoutes, withShareLinkRefusal, answers a share link with 403 edition_required naming
// Olivares AI Business, since sharing a folder by link is not in this build);
// a behavior dropped here would leave a caller with a nil it never handled.
func TestCommunityEditionIsTheZeroValuePlusItsBehaviors(t *testing.T) {
	want := []string{"name", "seatPolicy", "upstreamCredentialProvider", "durableBus",
		"moduleRegistrars", "circuitBreakerDeclarations", "sessionDecoys", "routeGate",
		"withoutSingleSignOn", "httpRoutes"}
	ports := reflect.ValueOf(editionPortsForBuild())
	var filled []string
	for i := range ports.NumField() {
		if !ports.Field(i).IsZero() {
			filled = append(filled, ports.Type().Field(i).Name)
		}
	}
	slices.Sort(filled)
	slices.Sort(want)
	if !slices.Equal(filled, want) {
		t.Fatalf("Community fills %v, want exactly %v", filled, want)
	}
	if thisEdition.name != "community" {
		t.Fatalf("edition name %q, want community", thisEdition.name)
	}
	mods := thisEdition.moduleRegistrars(EditionConfig{})
	if len(mods) != 3 {
		t.Fatalf("Community mounts %d edition modules, want all three schema placeholders", len(mods))
	}
	if _, ok := mods[0].(*sessioncockpit.Placeholder); !ok {
		t.Fatalf("Community edition module is %T, want the session-cockpit placeholder", mods[0])
	}
	if _, ok := mods[1].(*aiterms.Placeholder); !ok {
		t.Fatalf("Community edition module is %T, want the AI terms schema placeholder", mods[1])
	}
	if _, ok := mods[2].(*agentroles.Placeholder); !ok {
		t.Fatalf("Community edition module is %T, want the agent roles schema placeholder", mods[2])
	}
	if limit, ok := thisEdition.seatPolicy(nil, nil).MaxActiveUsers(); ok || limit > 0 {
		t.Fatalf("Community seat policy reports %d (ok=%v), want unlimited", limit, ok)
	}
	provider, ok := thisEdition.upstreamCredentialProvider("Bearer static").(*staticCredentialProvider)
	if !ok || provider.authHeader != "Bearer static" {
		t.Fatalf("Community upstream credential provider %#v, want the static header", provider)
	}
	if reflect.ValueOf(thisEdition.withoutSingleSignOn).Pointer() != reflect.ValueOf(endSingleSignOnAtStart).Pointer() {
		t.Fatal("Community does not end single sign-on at start")
	}
	if reflect.ValueOf(thisEdition.httpRoutes).Pointer() != reflect.ValueOf(withShareLinkRefusal).Pointer() {
		t.Fatal("Community does not refuse share links")
	}
}
