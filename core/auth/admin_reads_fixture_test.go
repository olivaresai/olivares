// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
)

// The console's tests take an editor's permission set by removing the administrator's
// reads from it (web/src/features/navigation/admin-reads.fixture.ts). That list must be
// adminReadPerms, entry for entry: a read listed there and not here hides from a test
// editor what a real editor holds, and the reverse offers what a real editor is refused.
func TestAdminReadsFixtureFollowsCore(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "web", "src", "features", "navigation", "admin-reads.fixture.ts"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture []string
	for _, m := range regexp.MustCompile(`(?m)^\s+'([^']+)',$`).FindAllStringSubmatch(string(raw), -1) {
		fixture = append(fixture, m[1])
	}
	if len(fixture) == 0 {
		t.Fatal("admin-reads.fixture.ts: no permission read")
	}
	for _, p := range fixture {
		if _, ok := adminReadPerms[Permission(p)]; !ok {
			t.Errorf("admin-reads.fixture.ts lists %s, which is not in adminReadPerms (core/auth/permission.go)", p)
		}
	}
	for p := range adminReadPerms {
		if !slices.Contains(fixture, string(p)) {
			t.Errorf("adminReadPerms holds %s, which admin-reads.fixture.ts does not list", p)
		}
	}
	if len(fixture) != len(slices.Compact(slices.Sorted(slices.Values(fixture)))) {
		t.Error("admin-reads.fixture.ts lists a permission twice")
	}
}
