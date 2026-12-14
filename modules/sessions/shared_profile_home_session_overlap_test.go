// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"errors"
	"testing"
)

// Two profiles an administrator pointed at one HOME, or at one login, are two homes to the rule
// of sessions handed the same, but one place for the tool's files: a session handed a value of
// its own in one holds the other as it holds its own, and a home elsewhere is not held.
func TestASessionHandedAValueHoldsEveryHomeThatMeetsItsOwn(t *testing.T) {
	handed := ProviderHomeSnapshot{UserHome: "/srv/tools/home", ConfigHome: "/srv/tools/home/.claude"}
	for _, c := range []struct {
		name string
		snap ProviderHomeSnapshot
		want error
	}{
		{"the same HOME, another configuration home", ProviderHomeSnapshot{UserHome: "/srv/tools/home", ConfigHome: "/srv/tools/home/.codex"}, errHomeHeldForOwnValue},
		{"the same configuration home, another HOME", ProviderHomeSnapshot{UserHome: "/srv/other", ConfigHome: "/srv/tools/home/.claude"}, errHomeHeldForOwnValue},
		{"a HOME that holds the other's", ProviderHomeSnapshot{UserHome: "/srv/tools", ConfigHome: "/srv/tools/.claude"}, errHomeHeldForOwnValue},
		{"a configuration home inside the other's HOME", ProviderHomeSnapshot{UserHome: "/srv/elsewhere", ConfigHome: "/srv/tools/home/.config/opencode"}, errHomeHeldForOwnValue},
		{"a home elsewhere", ProviderHomeSnapshot{UserHome: "/srv/tools/homes", ConfigHome: "/srv/tools/homes/.claude"}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			var uses homeUses
			held, err := uses.enter(handed, "run-a", "environment\x00DEPLOY_TOKEN")
			if err != nil || held == nil {
				t.Fatalf("the first session: %v", err)
			}
			plain, err := uses.enter(c.snap, "run-b", "")
			if !errors.Is(err, c.want) {
				t.Fatalf("a session handed nothing in %+v: %v, want %v", c.snap, err, c.want)
			}
			plain.release()
			same, err := uses.enter(c.snap, "run-c", "environment\x00DEPLOY_TOKEN")
			if err != nil {
				t.Fatalf("a session handed the same: %v, want it admitted", err)
			}
			held.release()
			same.release()
			if _, err := uses.enter(c.snap, "run-d", ""); err != nil {
				t.Fatalf("once both ended, a session handed nothing: %v, want it admitted", err)
			}
		})
	}
}
