// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package auth_test

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A non-test program calls SetTestHashParams and still hashes at the production
// cost in every build: built as the release is built (-tags release) the setter
// has no code that lowers the cost, and built without the tag it refuses with a
// panic because the program is not a `go test` binary. The explicit -tags
// replaces any tags in GOFLAGS.
func TestReleaseBuildKeepsProductionHashCost(t *testing.T) {
	for _, c := range []struct{ tags, panic string }{
		{"release", ""},
		{"", "panic: auth.SetTestHashParams is test-only"},
	} {
		binary := filepath.Join(t.TempDir(), "release-cost")
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		out, err := exec.CommandContext(ctx, "go", "build", "-tags="+c.tags, "-o", binary, "./testdata/release_cost").CombinedOutput()
		cancel()
		if err != nil {
			t.Fatalf("build the probe with -tags=%q: %v\n%s", c.tags, err, out)
		}
		out, err = exec.Command(binary).Output()
		if err != nil {
			t.Fatalf("run the probe built with -tags=%q: %v", c.tags, err)
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		gotPanic := ""
		if len(lines) == 2 {
			gotPanic = lines[0]
		}
		if gotPanic != c.panic {
			t.Errorf("probe built with -tags=%q printed %q before its hash, want %q", c.tags, gotPanic, c.panic)
		}
		mem, timeCost, threads := mustParseArgonParams(t, lines[len(lines)-1])
		if mem != 65536 || timeCost != 3 || threads != 1 {
			t.Errorf("probe built with -tags=%q hashed at m=%d,t=%d,p=%d after SetTestHashParams, want the production m=65536,t=3,p=1",
				c.tags, mem, timeCost, threads)
		}
	}
}
